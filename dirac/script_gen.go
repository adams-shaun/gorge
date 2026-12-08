package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// Scripted plays (Bloom Tender). gorge's payment-planner census cannot
// price a "one mana of each colour among permanents you control" ability,
// so with one untapped the census is incomplete: a potential play the
// planner proves insufficient gets a prefix search (rules
// PotentialPaymentPlans -> potentialPrefixScript) that activates those
// sources first; the play is offered when the planner then pays it, and the
// oracle plays the prefix, then the play (prScript). gorge searches only the
// first potentialScriptPlays insufficient plays of its potential walk, and
// under the autopay surface the oracle drops a scripted plain cast from the
// hand (Config.GorgeAutopaySurface). The kernel mirrors it: the plays
// listed with any mana available but not with the sources available are the
// insufficient ones, in priority-walk order; the first potentialScriptPlays are searched; a
// searched play the sources plus the gaps' mana pay is offered, and at the
// play the gaps are tapped into the pool in battlefield order, an any-colour
// counter ability branched on its colour ask (mana_countercost.go ctrScript),
// until the plain walk lists it.

//lockstep:const engine/rules.potentialScriptPlays
const potentialScriptPlays = 16 // gorge rules/potential_script.go

// availFor modes (genState.availX): the gaps' mana added, any mana, or the
// plain walk without the script hook.
const (
	availGaps  uint16 = 1
	availAny   uint16 = 2
	availPlain uint16 = 4
	availWalk  uint16 = 8    // the real mana, no offer surface (grantCap)
	availHyp   uint16 = 128  // with availWalk: gorge's PotentialMana bound, a choice source counting every colour it can make (mana_owncolours.go)
	availOwn   uint16 = 1024 // with availGaps: an activation's own {T} source stays in the census, as gorge's PotentialMana bound counts it (mana_ownwalk.go)
)

// availNoAnyGrant: the census holds an any-colour grant out (availGrant), as
// gorge's payment planner prices no granted mana ability; set only by
// mayPlayJoinCensusPays.
const availNoAnyGrant uint16 = 8192

// scriptGaps: p's activatable each-colour sources, a slot mask.
func (s *State) scriptGaps(k *prep, p uint8) slotMask {
	if !k.gen.anyEachCol {
		return slotMask{}
	}
	return s.gapMask(k, p, gfEachCol)
}

// liveGrantGap reports whether p controls an activatable granted mana
// ability: the grant search then lists the board's filters among its
// candidates (grantSrch.candidates), so one search activates both gaps in
// battlefield order.
func (s *State) liveGrantGap(k *prep, p uint8) bool {
	if k.gen == nil || len(k.gen.grantPC) == 0 || !s.grantsLive(k) {
		return false
	}
	for m := s.ctrlM[SeatIx(p)].and(s.occ); m.any(); m = m.rest() {
		sl := m.first()
		if s.grantGapUsable(k, sl) {
			return true
		}
	}
	return false
}

// scriptRestr: p's activatable restricted-mana sources (Giada) that are
// census gaps, a slot mask. None: gorge's census lists a fixed RestrictValid$
// source since (85fddcb68), so a potential play's prefix search no
// longer activates it; the manual mana window still does (windowRestr).
func (s *State) scriptRestr(k *prep, p uint8) slotMask {
	if !k.gen.anyRestrScript {
		return slotMask{}
	}
	return s.gapMask(k, p, gfRestrScript|gfDeferred)
}

// windowRestr: p's activatable restricted-mana sources (Giada), the ward /
// unless window's: it activates every one in battlefield order, planner
// unit or not (gorge's windowManaUnits keeps no restriction).
func (s *State) windowRestr(k *prep, p uint8) slotMask {
	if !k.gen.anyRestr {
		return slotMask{}
	}
	return s.gapMask(k, p, gfRestr)
}

// scriptAny reports whether a scripted prefix is possible: an each-colour,
// restricted or any-colour gap, a filter-only gap, a counter-cost source, or
// a Taps-deferred one (mana_tapsdefer.go).
func (s *State) scriptAny(k *prep) bool {
	return k.gen != nil && (k.gen.anyScriptGap || s.sacOnlyLive(k) || k.ctrMana || k.gen.anyTapsDefer || k.gen.anyDiscHand || k.gen.anyComboAny || k.gen.uses.has(useLifeGap) || k.gen.uses.has(useAnyDifferent))
}

// gapMask: p's untapped permanents whose card carries the sparse mana
// ability bit (gfEachCol, gfRestr, gfAnyR, gfFilt, gfGapOther) and can be
// activated now.
func (s *State) gapMask(k *prep, p uint8, bit uint32) slotMask {
	var m slotMask
	for b := s.ctrlM[SeatIx(p)]; b.any(); b = b.rest() {
		sl := b.first()
		if !k.gen.has(s.cardAt(sl), bit) {
			continue
		}
		if s.gapLive(k, p, sl) {
			m = m.with(sl)
		}
	}
	return m
}

// gapLive reports whether the census-gap source at sl (p's) can be activated
// for mana now: gapMask's per-slot test, and the one a gap source's potential
// fold reads (canTapForManaPC rejects every gap source, its manaAb is < 0).
func (s *State) gapLive(k *prep, p uint8, sl Slot) bool {
	pm := &s.perms[sl]
	if s.pickedForMana(pm.obj) {
		return false // a Convoke/Waterbend pick is tapped for that cast, not for mana
	}
	return !(pm.flags&pfTapped != 0 || s.activationSick(k, sl) || s.genLost(k, sl) ||
		k.gen.anyCantAct && s.actForbidden(k, sl, true) || // a CantBeActivated lock (cast_cantactivate.go)
		k.gen.anyDeferred && k.gen.has(s.cardAt(sl), gfDeferred) && (!s.deferLifeSurvives(k, p, sl) || s.deferNoMana(k, sl)))
}

// eachColorOut is the mana gap sl adds: one of each colour among p's
// permanents matching its filter (effects eachColorAmongValid).
func (s *State) eachColorOut(k *prep, p uint8, sl Slot) kop.ColorMask {
	a := &k.t.Cards[s.cardAt(sl)].Abilities[k.gen.eachCol(s.cardAt(sl))]
	var m kop.ColorMask
	for b := s.ctrlM[SeatIx(p)]; b.any(); b = b.rest() {
		o := b.first()
		if s.matchPerm(k, a.ManaAmong, o, p, sl) {
			m |= s.colorsAt(k, o)
		}
	}
	return m & kop.ColAny
}

// availScript adds the availFor mode's extra mana.
func (s *State) availScript(k *prep, p uint8, a *avail) {
	if s.g.availX&availAny != 0 {
		a.addUnits(0x3f, 99)
		return
	}
	if k.gen.anyDiscHand && s.dhBoard(k, p) {
		s.availDH(k, p, a) // a Lion's Eye Diamond's relaxed units (mana_discardhand.go)
	}
	if k.gen.anyComboAny && (s.caBoard(k, p) || s.caFiltBoard(k, p)) {
		s.availCA(k, p, a) // a Combo Any source's any-colour units (mana_comboany.go)
		s.availForageCA(k, p, a)
	}
	for b := s.scriptGaps(k, p); b.any(); b = b.rest() {
		s.eachGapUnits(k, p, b.first(), a)
	}
	// a life-only source (Treasonous Ogre): the prefix search's gap unit, one
	// of its fixed colour or of any. Only the gaps walk counts it (availGaps;
	// availScript is called for no availWalk mode), never the plain walk. It
	// counts each source's unit independently of the shared life total, an
	// over-count a potential walk may make: scriptDFS fails an activation a
	// path has made unpayable and backtracks, so no offer survives it.
	s.availLifeGap(k, p, a)
	// a restricted source (Giada): the prefix search prices with its mana
	// as with any gap's (the restriction is not read there), and an Angel
	// spell may then spend it (scriptDeadEnd decides)
	for b := s.scriptRestr(k, p); b.any(); b = b.rest() {
		c := s.cardAt(b.first())
		if k.gen.has(c, gfDeferred) {
			a.addUnits(s.deferMask(k, b.first()), 1) // the deferred source's plain mana (mana_deferred.go)
			continue
		}
		ab := &k.t.Cards[c].Abilities[k.gen.restr(c)]
		a.addUnits(1<<bits.TrailingZeros8(uint8(ab.ManaColors)), max(ab.ManaN, 1))
	}
	// a Taps-deferred source (Firdoch Core): its relaxed census unit, the
	// one-mana any/fixed-colour tap it adds (availFor's, which the plain walk
	// leaves out: mana_tapsdefer.go)
	for b := s.scriptTapsDefer(k, p); b.any(); b = b.rest() {
		if a.capped && !s.tapsDeferGapOwn(k, b.first()) {
			continue // availForCapped's loop counted this tap already: once per source, at its largest production
		}
		s.addTapsDeferUnits(k, b.first(), a)
	}
	if k.ctrMana {
		s.availCtr(k, p, a) // a counter-cost source (mana_countercost.go)
	}
	if k.tapMana {
		s.availTapX(k, p, a) // a tap-another-permanent source (mana_tapanother.go)
	}
	if k.gen.anyAnyR {
		s.availAnyR(k, p, a)
	}
	// a Firemind Vessel (AnyDifferent) is a census gap the prefix search
	// pays: its N mana, each any of the five colours here (the distinct-colour
	// rule is the search's, scriptDeadEndAny), an over-bound like the census's
	// (mana_distinctcolours.go)
	for b := s.anyDifferentGaps(k, p); b.any(); b = b.rest() {
		a.addUnits(0x1f, anyDifferentUnits(s.anyDifferentAbilityAt(k, b.first())))
	}
	if k.gen.anyFilt && s.g.availX&availNoFilt == 0 && (s.filtOnly(k, p) || s.mixBoard(k, p)) {
		s.availFilt(k, p, a) // (beside another gap kind the filter stays unmodelled: mana_filter.go)
	}
}

// plainOptions is p's priority walk without the script hook, under
// availFor mode m. The availPlain mark is the probe's: the walks that model
// gorge's planner (the Phyrexian offer gate's storage-battery read,
// mana_phyrexian.go phyActAffords) read without the batteries' counters,
// which the planner reaches only through the script route (pair 149).
func (s *State) plainOptions(k *prep, d *Decision, m uint16) {
	d.N = 0
	s.g.availX = availPlain | m
	s.priorityOptions(k, d)
	s.g.availX = 0
}

func hasOption(d *Decision, a Action) bool {
	for i := 0; i < int(d.N); i++ {
		if d.Options[i] == a {
			return true
		}
	}
	return false
}

// scriptRelax reports whether gorge's census is relaxable on p's board.
// unrelax holds the live sources that make it unrelaxable on their own: a
// two-permanent source (Baylen), a Combo Any gap, a sacrifice-any one
// (Krark-Clan Ironworks: tapXSacAnyBound). So does a fourth filter, or a
// dynamic one out of bounds (mana_filter.go filtRelaxable).
func (s *State) scriptRelax(k *prep, p uint8, filt slotMask, unrelax bool) bool {
	return !unrelax && !s.scriptGaps(k, p).any() && s.filtRelaxable(k, filt)
}

// addCostShapeUnscripted reports whether the plain cast of card c carries a
// mandatory additional-cost shape gorge prices only on its census: the cast
// planner declines it ("shape:additional_cost", paymentPlanCastShapeDetail's
// PlanNonManaAdmissible arms) and the composition is its only witness, an
// insufficient one dropped with no prefix search for it
// (potentialPlayVerdictShared). The scriptable exceptions keep their plays:
// an either-or part (AlternateAdditionalCost), fixed-count tapXType extras
// (spellExtrasAreFixedTaps) and an announced PayLife<X> alone
// (spellExtrasAreAnnouncedLife); the announced Sac<X> keeps its pool arm
// (cost_sacx.go).
func addCostShapeUnscripted(k *prep, c CardID) bool {
	ac := spellAddCost(k, c)
	if sacXCost(ac) || !planDeclinesAddCost(k, c) {
		return false
	}
	cd := &k.t.Cards[c]
	if cd.Cost.X != 0 {
		// a printed {X}: gorge's potential verdict for a plain {X} cast is the
		// composition's whatever other shape the cost carries (rules
		// potentialPlayVerdictShared, G4: "cost:x" is its witness), so the
		// census and the prefix search price it (Skeletal Scrying's exile X)
		return false
	}
	return !cd.HasAltAdd && !spellFixedTapsOnly(k, c) &&
		!(lifeXCost(ac) && ac.Flags == kop.CostPayLife && manaEmpty(&ac.Mana)) &&
		!discardXOnlyShape(k, c)
}

// discardXOnlyShape reports a card with no printed {X} whose spell ability adds
// nothing to its mana but an announced Discard<X/Spec> (Vengeful, Restless and
// Nostalgic Dreams). gorge's potential planner keeps the composition's verdict
// for it (potential_plan.go spellExtrasAreAnnouncedDiscardX), so an insufficient
// composition goes on to the census and the prefix search like any cast's:
// X = 0 pays nothing extra and a source a prefix floats pays the mana (CR
// 601.2b, 601.2g). With a printed {X} the shape stays census-only (Abandon Hope).
func discardXOnlyShape(k *prep, c CardID) bool {
	ac := spellAddCost(k, c)
	return k.t.Cards[c].Cost.X == 0 && discardXCost(ac) &&
		ac.Flags&^(kop.CostDiscard|kop.CostDiscardFiltered) == 0 && !ac.ExileBf
}

// plainCastUnsearched is the script walk's two plain-cast drops: the printed
// sources pay the cast but its largest-X witness eats a target (gorge's
// verdict is "witness_unreachable", mana_sacsource.go), and the spell's own
// Cost$ carries an additional-cost shape gorge prices only on its census, an
// insufficient one dropped and never scripted (potentialPlayVerdictShared);
// the announced Sac<X> keeps its pool arm (cost_sacx.go).
func (s *State) plainCastUnsearched(k *prep, p uint8, a Action) bool {
	if a.Kind() != AkCast || a.Mode()&3 != 0 || a.Mode()&(castMayPlay|castFace|castWarp) != 0 {
		return false
	}
	if s.xWitnessUnreachable(k, p, Obj(a.Source())) {
		return true
	}
	c := s.objs[Obj(a.Source())].card
	return addCostShapeUnscripted(k, c)
}

// offerSkip is the script walk loop's drop state: the loop-invariant masks
// scriptOfferDrops prices a play against.
type offerSkip struct {
	d, capSpent, gaps, noWide, noWideNF       *Decision
	sacAny, sacRepeat, wide, mixWide, anyWalk bool
	reflFilt                                  bool // a filter beside a reflected Amount$ source (reflFiltBoard)
	anyR                                      slotMask
}

// scriptOfferDrops reports whether the walk loop's play a is not offered in
// the decision: already on it or on the spent cap, dropped by the sacrifice-
// any / repeat arms, unfundable by a wide source (the relaxed proof's drop,
// and the mixed-board noWide arm), or — on the any-mana walk — a play the
// payment bound built with its restrictions applied cannot afford
// (restrBoundDrops: a cast, or a plain battlefield activation).
func (s *State) scriptOfferDrops(k *prep, p uint8, a Action, o *offerSkip) bool {
	return !isScriptPlayKind(a.Kind()) || hasOption(o.d, a) || o.capSpent != nil && hasOption(o.capSpent, a) ||
		s.sacDrops(k, p, o.sacAny, o.sacRepeat, o.gaps, a) ||
		o.wide && !s.wideAdmits(k, a, p, o.anyR) ||
		o.mixWide && !hasOption(o.noWide, a) && !hasOption(o.noWideNF, a) && !s.wideAdmits(k, a, p, s.scriptWide(k, p)) ||
		o.anyWalk && s.restrBoundDrops(k, p, a) ||
		o.reflFilt && s.reflAmtBoundFails(k, p, a) // gorge's bound gate refuses it before any search
}

// pricedByPrintedSources reports a plain, untargeted cast the printed-source census pays: gorge's planner finds it
// sufficient and runs no prefix search for it. A Phyrexian cost is no such play: the planner prices its mana half alone
// (CR 601.2b), so the walk census paying the whole cost, Taps-deferred Islands under Scald counted, proves nothing
// about the plain offer; the prefix search decides it, as gorge's potential walk does.
func (s *State) pricedByPrintedSources(k *prep, real *Decision, a Action) bool {
	return plainCastMode(a) && a.Target() == 0 && hasOption(real, a) && !k.cards[s.objs[Obj(a.Source())].card].cost.Phyrexian()
}

// unionGapsWalk adds to the any-mana walk the plays only the gaps walk lists,
// on a closed sacrifice-any bound (sacDrops keeps the gaps walk's plays there,
// and gorge's potential walk lists them): the any walk's plain-cast pain guard
// (plainCastPainOK) withholds a cast at 1 life under a TapsForMana watcher the
// gaps walk exempts, and gorge still searches it (Ashnod's Altar's second
// sacrifice pays Drana, Kalastria Bloodchief beside a Burning-Earth-deferred
// land). A search budget that reaches the play makes the omission a divergence.
func (s *State) unionGapsWalk(any, gaps *Decision) {
	for i := 0; i < int(gaps.N) && int(any.N) < MaxOptions; i++ {
		if a := gaps.Options[i]; !hasOption(any, a) {
			any.add(a)
		}
	}
}

// scriptOffers adds to d the plays a scripted prefix pays.
// plainCastMode reports a cast of the card's printed spell: no mode number,
// and no may-play, face or warp mode (autopayDropsPlainCast's and
// plainCastUnsearched's shape).
func plainCastMode(a Action) bool {
	return a.Kind() == AkCast && a.Mode()&3 == 0 && a.Mode()&(castMayPlay|castFace|castWarp) == 0
}

// modalPricedAtPrinted reports a cast whose Spree or Tiered mode costs gorge's
// potential planner leaves out: a may-play or a flashback cast, composed at
// its printed cost by potentialModeCastPlan (the "shape:modal_cost" decline
// is the plain cast's), so its prefix search runs whatever the cheapest
// mode adds (Great Train Heist's flashback beside a Conduit Pylons).
func modalPricedAtPrinted(a Action) bool {
	return a.Mode()&castMayPlay != 0 || a.Mode()&3 == 2
}

// ctrGapCastMode reports whether a is the printed-cost cast a live
// counter-cost gap can be load-bearing for beside a filter: not an overload
// cast (mode 0, target castOverloadTgt), whose cost gorge's offer gates price.
func ctrGapCastMode(a Action) bool {
	return plainCastMode(a) && a.Target() != castOverloadTgt
}

// filtSecondQuery is the filt branch's second query for a play the filter
// route found no script for: the extended-gap-set search keeps the play when
// a Taps-deferred source's census pays it, or, for a printed-cost cast, when a
// live counter-cost gap is load-bearing: the second query answers for the cast
// only when the census without the gap cannot pay it and the one with it can
// (tail-02 pair 91: Cauldron's Gift's {4}{B} through Energy Refractor and
// Vivid Meadow's counter tap, the cast offered by gorge's potential census,
// dropped here). An alternative-cost cast (Bash to Bits's {4}{R}{R} flashback
// beside the same Refractor, Fangs of Kalonia's overload) keeps gorge's own
// offer gates, not the second query. The counter-gap queries run on a fork: a
// kept play takes no stall from them, and a search's side state must not leak
// into the offer walk's later candidates.
func (s *State) filtSecondQuery(k *prep, a Action, p uint8, restr, anyR, tapsDef, anyDiff slotMask) bool {
	if tapsDef.any() {
		// Only where gorge's phased run is in scope (phasedRunInScope): its
		// script counts for no other play.
		return s.phasedRunInScope(k, p, a) && !s.scriptDeadEndAny(k, a, p, restr, anyR, tapsDef, s.scriptCtr(k, p), anyDiff)
	}
	ctr := s.scriptCtr(k, p)
	if !ctrGapCastMode(a) || !ctr.any() {
		return false
	}
	r := s.fork()
	live := !r.scriptDeadEndAny(k, a, p, restr, anyR, tapsDef, ctr, anyDiff)
	r.unfork()
	if !live {
		return false
	}
	r2 := s.fork()
	live = r2.scriptDeadEndAny(k, a, p, restr, anyR, tapsDef, slotMask{}, anyDiff) // the counter gap is load-bearing
	r2.unfork()
	return live
}

// scriptOfferFilt is scriptOffers' filter census (filtOnly): the filter
// sources the walks admit (scriptFilt), kept only when a play beside it can
// reach the filter route — a mixed board, or no restricted gapOther whose mana
// no play the walk lists can spend (mana_filter.go restrGapOthers).
func (s *State) scriptOfferFilt(k *prep, p uint8, mix bool) slotMask {
	if !k.gen.anyFilt {
		return slotMask{}
	}
	if f := s.scriptFilt(k, p); f.any() && (mix || !s.gapOthers(k, p).andNot(s.restrGapOthers(k, p)).any()) {
		return f
	}
	return slotMask{}
}

// caGapMask is the ca search's candidate mask (mana_comboany.go caGaps) when p
// takes the ca route at all; empty otherwise (the mask is then never read).
func (s *State) caGapMask(k *prep, p uint8, ca bool) slotMask {
	if ca {
		return s.caGaps(k, p)
	}
	return slotMask{}
}

// offerWalksUnread: scriptOffers' candidate loop reads none of its nested
// walks (no kept play), and no eager reference run builds them anyway.
func offerWalksUnread(play bool) bool { return !play && !nestedWalkEager }

// realWalkRead: scriptOffers' real walk runs on the auto-pay surface when a
// kept plain untargeted cast can read it, or for the eager reference run.
func (s *State) realWalkRead(plainCast bool) bool {
	return s.cfg&cfgGorgeAutopay != 0 && (plainCast || nestedWalkEager)
}

// scriptOfferReads reports whether src holds a play the candidate loop of
// scriptOffers keeps past scriptOfferDrops' first three clauses (a script
// play kind, on neither d nor the spent cap), and whether one of them is a
// plain untargeted cast (pricedByPrintedSources' first clauses, the only
// reader of the real walk).
func scriptOfferReads(src, d, capSpent *Decision) (play, plainCast bool) {
	for i := 0; i < int(src.N); i++ {
		a := src.Options[i]
		if !isScriptPlayKind(a.Kind()) || hasOption(d, a) || capSpent != nil && hasOption(capSpent, a) {
			continue
		}
		play = true
		if plainCastMode(a) && a.Target() == 0 {
			return true, true
		}
	}
	return play, false
}

// scriptOffers adds to d the plays a scripted prefix pays. Under
// nestedWalkEager (the shadow tests' reference run, cast_lazywalks.go) it
// builds every nested walk where the candidate loop might read it, as the
// body did before the walks waited for a reader.
func (s *State) scriptOffers(k *prep, d *Decision, capSpent *Decision, p uint8) (searched int) {
	restr, anyR := s.scriptRestr(k, p), s.scriptAnyR(k, p)
	tapsDef := s.scriptTapsDefer(k, p)
	mix := s.mixBoard(k, p)
	filt := s.scriptOfferFilt(k, p, mix)
	tx := s.scriptTapXModelled(k, p).or(s.scriptCtrModelled(k, p))
	dh := k.gen.anyDiscHand && s.dhBoard(k, p) // Lion's Eye Diamonds the only gaps (mana_discardhand.go)
	ca := k.gen.anyComboAny && s.caBoard(k, p) // a Combo Any source among the gaps (mana_comboany.go)
	caM := s.caGapMask(k, p, ca)
	// a Combo Any source beside a filter (the filter search's otherComboAny
	// step): gorge's census is as unrelaxable as with the source alone
	caAny := s.caOffersBoard(k, p, ca)
	anyDiff := s.anyDifferentGaps(k, p) // a Firemind Vessel among the gaps (mana_distinctcolours.go)
	life := s.lifeGapMask(k, p)         // a life-only mana ability among the gaps (mana_lifegap.go)
	// raBoard: a live reflected Amount$ source is the board's only modelled
	// census gap (no filter, no other gap kind beside it). gorge's census is
	// unrelaxable there (mana_reflamt.go reflAmtBoundPlay), so the candidates
	// are the any-mana walk and the bound arm admits them (reflAmtBoundPlay).
	raBoard := !ca && !dh && !filt.any() && !mix && !restr.any() && !anyR.any() &&
		!tapsDef.any() && !s.scriptCtr(k, p).any() && !tx.any() && !anyDiff.any() && !life.any() &&
		s.reflAmtLive(k, p)
	if !dh && !ca && !s.caBesideGrant(k, p) && !s.scriptGaps(k, p).or(restr).or(anyR).or(tapsDef).or(filt).or(s.scriptCtr(k, p)).or(tx).or(anyDiff).or(life).any() {
		return
	}
	// With only restricted gaps (Giada, a Courtyard) gorge's census is
	// relaxable (each has a fixed relaxed alternative; a Tender's has
	// none): a play the relaxed proof cannot pay, the gaps walk's, is
	// insufficient and no search, so it takes none of the searches
	// (potential_plan.go paymentPlanRelaxProof), and the candidates are
	// the gaps walk's alone (one walk, not two).
	// A live Baylen makes the census unrelaxable (gorge paymentPlanRelaxedAlternatives,
	// no once-only cost): every walk play is searched; so is every play beside a live
	// Krark-Clan Ironworks when the potential bound is open. On a closed bound the
	// Ironworks' plays are the gaps walk's and those gorge's PotentialMana bound
	// pays on its own (sacAny; tapXSacAnyBound; sacPotPays). A closed-bound
	// sacrifice-any one whose cost sacrifices dedicated tokens (Jungle Patrol's
	// "Sacrifice a token named Wood: Add {R}") is the Baylen shape, not this one:
	// once is false there too, gorge runs no bounded proof, and every
	// census-incomplete play takes a search slot (sacRepeatLive). One that
	// sacrifices a permanent type (Krark-Clan Ironworks' artifact) is not: its
	// fodder can be a mana source the bound already prices.
	sacAny, sacOpen := s.tapXSacAnyBound(k, p)
	sacRepeat, twoLive := s.sacRepeatBoard(k, p, sacOpen)
	relax := s.scriptRelax(k, p, filt, caAny && !s.caRelaxable(k, p, ca) || twoLive || sacAny || raBoard)
	// A live repeatable fee-only filter (Nomadic Elf) has no relaxed or bounded
	// proof in gorge either: it searches every insufficient play, and the gaps
	// walk (one conversion per filter) cannot say which a many-times-activated
	// one pays (mana_filterrepeat.go).
	repeatLive := s.filtRepeatIn(k, filt)
	var any, gaps Decision
	s.plainGapsOptions(k, &gaps, filt)
	s.mergeBareGaps(k, &gaps, filt)
	src := &gaps
	if s.scriptAnyWalk(k, p, filt, relax, caAny || twoLive) {
		s.plainOptions(k, &any, availAny)
		src = &any
		if sacAny {
			s.unionGapsWalk(&any, &gaps)
		}
	}
	// the insufficient plays in gorge's walk order (potentialWalkOf: the
	// hand walk, the permission and graveyard casts, then the battlefield's
	// activations in entry order): the kernel's walk lists activations in
	// slot order
	// Every walk below (real, noWide and noWideNF, and the lazy lifeWalk and
	// ownWalk) and gaps' later reads are reached only through a play of src
	// that scriptOfferDrops keeps, and its first three clauses drop every play
	// that is no script play kind, already on d, or on the spent cap: pure
	// reads of three Decisions neither loop below changes before its second
	// (d.add runs in the second loop, capSpent is only read here). With no
	// such play the first loop drops every option, nc stays 0 and the second
	// loop runs no iteration: searched is 0, as the eager run returns, and
	// no walk built here would have been read.
	play, plainCast := scriptOfferReads(src, d, capSpent)
	if offerWalksUnread(play) {
		return 0
	}
	var cand [MaxOptions]Action
	var key [MaxOptions]uint64
	nc := 0
	wide := !mix && !tapsDef.any() && !ca && s.wideGapsOnly(k, p, restr, anyR) // (gorge's relaxed proof reads a wide source against each play; a Taps-deferred gap is none of them)
	// The drop of a play no wide source may fund is the relaxed proof's
	// (potentialRestrictionAdmits): an unrelaxable census (a live
	// two-permanent source, Supportive Parents) runs no proof, so gorge
	// searches every play the walk lists, a wide source's mana counted.
	mixWide := mix && relax && s.scriptWide(k, p).any()
	var real Decision // the plays the printed sources pay, plain casts the autopay surface drops included
	if s.realWalkRead(plainCast) {
		// real is read only by pricedByPrintedSources, whose first clauses
		// (plainCastMode, no target) come before hasOption(real): with no
		// plain untargeted cast among src's kept plays (plainCast) the walk
		// is never read. It is built here, where the eager path built it, so
		// it sees the same State when it is.
		s.plainOptions(k, &real, availWalk)
	}
	var noWide, noWideNF Decision
	if mixWide {
		s.plainOptions(k, &noWide, availGaps|availNoWide) // (gorge's potential walk counts a wide source only for what its restriction admits)
		// The held-out walk is the fee-charged gaps walk, but the relaxed
		// proof accepts any subset of the paid gaps, the empty filter subset
		// included (availNoFilt): a play that subset pays with the wide
		// source's mana held out is not proven insufficient (tail-42 pair
		// 49: Subterranean Hangar's storage counters paid Liliana's Contract
		// beside the School of the Unseen's {2},{T} fee and Gwenna's
		// creature-only mana, the cast unoffered).
		s.plainOptions(k, &noWideNF, availGaps|availNoWide|availNoFilt)
	}
	skip := offerSkip{
		d: d, capSpent: capSpent, gaps: &gaps,
		sacAny: sacAny, sacRepeat: sacRepeat,
		wide: wide, anyR: anyR, mixWide: mixWide, noWide: &noWide, noWideNF: &noWideNF,
		anyWalk: src == &any, reflFilt: s.reflFiltBoard(k, p, ca, filt),
	}
	for i := 0; i < int(src.N); i++ {
		a := src.Options[i]
		if s.scriptOfferDrops(k, p, a, &skip) {
			continue
		}
		if s.pricedByPrintedSources(k, &real, a) {
			continue // priced by the printed sources: gorge's planner finds it sufficient and runs no prefix search for it
		}
		if plainCastMode(a) && s.plainCastUnsearched(k, p, a) {
			continue // gorge runs no prefix search for it: the printed sources pay it but the witness eats a target (witness_unreachable, mana_sacsource.go), or the shape is additional_cost and the composition is its only witness, an insufficient one dropped (potentialPlayVerdictShared)
		}
		if cd := &k.t.Cards[s.objs[Obj(a.Source())].card]; isCastKind(a.Kind()) && (s.spellTgtDep(k, p, s.objs[Obj(a.Source())].card, Obj(a.Source())) || cd.HasModeCost && !modalPricedAtPrinted(a) && !s.modalFloorFree(k, p, s.objs[Obj(a.Source())].card)) {
			continue // gorge searches no prefix for a target-priced cost, nor for a modal one whose cheapest mode still costs mana (a may-play or flashback cast is priced at its printed cost: potentialPlayVerdictShared's mayplay arm, and potentialModeCastPlan for a "flashback" mode)
		}
		if isCastKind(a.Kind()) && a.Mode()&castMayPlay == 0 && k.gen.anyOptCost && optCostCard(k, s.objs[Obj(a.Source())].card) {
			continue // nor for an OptionalCost card: the planner declines it (shape:optional_cost, cost_optional.go); a may-play cast it composes (potentialModeCastPlan)
		}
		if a.Kind() == AkCast && a.Mode()&3 == 0 && a.Mode()&castMayPlay == 0 && k.t.Cards[s.objs[Obj(a.Source())].card].HasMultikicker {
			continue // nor for a Multikicker card's plain cast: gorge's planner declines the face (payment_plan.go "shape:optional_cost"), so a plain cast only a census gap pays is not offered (Gnarlid Pack beside Jaspera Sentinel); the multikicked cast keeps its own offer gate (legal_walk_hand.go phMultikicker)
		}
		if s.scriptShapeSkip(k, p, a) {
			continue // nor for an exile, forage, return, blight or evidence part (shape:additional_cost; objPartCast), nor a contribution (shape:contribution); a forage-or-pay either-or (Feed the Cycle) stays with gorge's offer gate, which searches the filter script for its paid part (payment_plan.go altAdd)
		}
		kk := s.walkKey(a, p, i)
		j := nc
		for ; j > 0 && key[j-1] > kk; j-- {
			cand[j], key[j] = cand[j-1], key[j-1]
		}
		cand[j], key[j] = a, kk
		nc++
	}
	var lifeWalk, ownWalk Decision
	lifeBuilt, ownBuilt := false, false
	boundLive := filtDeferBoundLive(sacAny, filt, tapsDef)
	rt := scriptRoute{
		dh: dh, ca: ca, caM: caM, filt: filt, mix: mix,
		tapsDef: tapsDef, restr: restr, anyR: anyR, anyDiff: anyDiff,
		tx: tx, life: life, gaps: &gaps,
		twoLive: twoLive, repeatLive: repeatLive,
	}
	var bound Decision
	if s.tapXBoundWalk(k, p, &rt, sacAny, sacOpen, sacRepeat, &bound) {
		rt.bound = &bound
	}
	for i := 0; i < nc && searched < potentialScriptPlays; i++ { // the first potentialScriptPlays: searched
		a := cand[i]
		if !s.gapsOrBoundPlay(k, p, boundLive, &gaps, a) && !twoLive && !repeatLive && !((caAny || raBoard) && s.reflAmtBoundPlay(k, p, a)) && !s.ownTapWalkPlay(k, p, a, &ownWalk, &ownBuilt) {
			if !relax {
				searched++
			}
			continue
		}
		searched++
		if s.autopayDropsPlainCast(a) && !s.lifePlanned(k, p, life, &lifeWalk, &lifeBuilt, a) && !s.phyHalfPlanned(k, p, a) {
			continue // a plain cast: dropped by the autopay surface unless gorge's planner prices it with a life-only source (mana_lifeplan.go)
		}
		if s.scriptCandDrop(k, &rt, a, p) {
			continue
		}
		d.add(a)
	}
	return searched
}

// filtDeferBoundLive: whether gapsOrBoundPlay reads gorge's potential bound: on
// a sacrifice-any bound, and beside a filter and a Taps-deferred gap (Rikala's
// Island, Mystic Gate), where gorge's relaxed proof prices the play against its potential
// bound, which counts a filter's own ability and its fee-making ability both
// (potentialManaFor's over-bound), while the gaps walk charges the filter's
// fee and lists less. A play that bound pays is searched all the same, and the
// gap's tap brings the gated extra mana the planner never prices
// (Altar Golem's {7} from three Islands under three tide counters, a Forest
// and a Mystic Gate; tail-02 pair 7).
func filtDeferBoundLive(sacAny bool, filt, tapsDef slotMask) bool {
	return sacAny || filt.any() && tapsDef.any()
}

// scriptRoute carries scriptOffers' search-route inputs to scriptRouteDrop:
// the board's gap shapes, fixed for the whole candidate loop.
type scriptRoute struct {
	dh, ca, mix, twoLive, repeatLive                   bool
	caM, filt, tapsDef, restr, anyR, anyDiff, tx, life slotMask
	gaps                                               *Decision
	bound                                              *Decision // tapXBoundWalk's plays, nil off its boards
}

// scriptRouteDrop runs scriptOffers' search-route chain for one candidate
// play: each arm is gorge's one prefix search on that board shape, and a play
// the search prices past is dropped. It reports the drop; the latched stalls
// it declares are the searches', which declare nothing themselves.
func (s *State) scriptRouteDrop(k *prep, rt *scriptRoute, a Action, p uint8) bool {
	if rt.dh {
		if !s.dhScript(k, a, p, false) {
			return true // no script: the discarded hand held the play, or three mana of one colour do not pay it (mana_discardhand.go)
		}
	} else if rt.ca {
		if !s.caSearch(k, a, p, rt.restr, rt.anyR, rt.tapsDef, rt.caM) {
			return true // no script within gorge's search: no colour answers pay the play (mana_comboany.go)
		}
	} else if (rt.filt.any() || rt.mix) && s.liveGrantGap(k, p) {
		// a cast beside a filter and a live grant needs both: the grant
		// search's filter step funds the filter's fee from a granted
		// sacrifice ability (Rain of Filth's lands; grantSearch's
		// stepFilt), which the filter-only script skips (grantHasCost).
		if a.Kind() == AkActivate && s.objs[Obj(a.Source())].zone == kop.ZoneBattlefield {
			// An activation's line the grant search prices may fund the
			// filter's fee from a granted tap — and gorge's menu arm
			// prices an activation from the floating pool or the payment
			// planner, whose census of sources holds printed abilities
			// only (pay/board.go PaymentAbility). A line that floats a
			// grant's mana before the fee prices a set gorge's planner
			// never sees, so the grant search prices no activation here:
			// the filter-only script prices the lines the planner does
			// (its floats are the printed sources', CR 601.2b; tail-26
			// pair 35: the Merfolk's {1}{U} through Henge of Ramos's
			// "{2},{T}: one mana of any color", whose fee the grant
			// search funded with two granted Elf taps). A graveyard or
			// exile activation (Encore's {7}{U}{U}) is no battlefield
			// menu arm: gorge's graveyard walk prices it as a cast, the
			// grants' mana counted, so it takes the grant search below.
			if !s.filtScript(k, a, p, false) {
				return true // no script within gorge's search budget (filtScript)
			}
		} else if ga, gstall := s.grantActScript(k, a, p); !ga {
			if isCastKind(a.Kind()) && s.filtScript(k, a, p, false) {
				// the filter-only script prices it (grantHasCost)
			} else {
				// the drop is final — grantCap ran before scriptOffers
				// (legal.go) — and one of the grant search's lines ran
				// into a rule gap the kernel stalls by name: declare
				// it, not a dropped offer (the search declares
				// nothing, mana_grantedoffers.go grantSearch)
				s.capStall(gstall)
				return true // no script within gorge's one search's budget (grantActScript)
			}
		}
	} else if rt.filt.any() || rt.mix {
		// Beside a filter, gorge still runs its second query over the
		// census that keeps the Taps-deferred sources out (their extras
		// ride the taps, addGatedExtra): the same play, the extended gap
		// set. The filter route's branches spend the first search's budget
		// on the fee-carrying gap's colour answers (Energy Refractor's
		// "{2}: Add one mana of any color") before the deferred sources,
		// so the play is also searched over them when the filter route
		// found no script for it (the Trapjaw Kelpie lockstep: decision
		// 402's cast, the second walk's phased run's two island taps).
		// A live counter-cost gap a plain cast cannot pay without takes the
		// second query too: the plain census keeps the counter-tap ability
		// out (prepCensusGap's ctrAb read, availCtr's units), so a cast
		// only that gap's unit pays is priced over the extended census,
		// and the filter search's fee branches exhaust the budget before
		// its answer (tail-02 pair 91: Cauldron's Gift's {4}{B} through
		// Energy Refractor and Vivid Meadow's counter tap, the cast
		// offered by gorge's potential census, dropped here). The second
		// query answers for the cast only when the census without the
		// counter gap cannot pay it and the one with it can -- the gap is
		// load-bearing -- and only for the printed-cost cast the potential
		// census prices: an alternative-cost one (Bash to Bits's
		// {4}{R}{R} flashback beside the same Refractor) keeps gorge's own
		// offer gates, not the second query.
		fs := s.filtScript(k, a, p, false)
		keep := !fs && s.filtSecondQuery(k, a, p, rt.restr, rt.anyR, rt.tapsDef, rt.anyDiff)
		if !fs && !keep && !(isCastKind(a.Kind()) && rt.mix && s.tapXFallbackScript(k, a, p)) {
			return true // no script within gorge's search budget
		}
	} else if rt.tapsDef.any() && s.liveGrantGap(k, p) {
		if ga, gstall := s.grantActScript(k, a, p); !ga {
			// the drop is final and one of the grant search's lines
			// ran into a rule gap the kernel stalls by name: declare
			// it, not a dropped offer (the search declares nothing)
			s.capStall(gstall)
			return true // the grant search is gorge's one search over the deferred gap and the grants (mana_granttapsdefer.go); a cast too: Quest for Renewal's Taps watcher defers Gold Myr, so five mana from two Mountains, the Myr and two Saprolings under Brightcap Badger pays Quakebringer only by that search
		}
	} else if rt.tx.any() && !s.tapXDeadEndRoute(k, p, rt.tx, rt.tapsDef) && s.tapXBoard(k, p) {
		if offered, stall := s.tapXScriptOffered(k, a, p); !offered {
			// every route gave the play up and one of the search's lines
			// ran into a rule gap the kernel stalls by name: declare it,
			// not a dropped offer. The drop is final — grantCap ran
			// before scriptOffers (legal.go) — and the search itself
			// declares nothing (mana_tapanother.go tapXScript).
			s.capStall(stall)
			return true // no script within gorge's budget (mana_tapanother.go), nor in the one search beside the grants (mana_granttapx.go, mana_grantsacx.go)
		}
	} else if k.gen.anyRefl && s.reflBoard(k, p, rt.restr, rt.anyR) {
		if found, dead := s.reflScript(k, a, p, false); !found || dead {
			return true // no script within gorge's budget, or one the pool cannot complete (mana_reflected.go)
		}
	} else if rt.anyR.any() || rt.tapsDef.any() || rt.anyDiff.any() || rt.life.any() {
		if s.scriptDeadEndAny(k, a, p, rt.restr, rt.anyR, rt.tapsDef, s.scriptCtr(k, p), rt.anyDiff) {
			return true // no script within gorge's budget (mana_window.go scriptDeadEndAny)
		}
	} else if !rt.restr.any() && !s.scriptCtr(k, p).any() && s.eachFeeBoard(k, p) {
		if !s.eachScript(k, a, p, false) {
			return true // no script within gorge's search budget (mana_eachfee.go)
		}
	} else if rt.restr.any() || s.scriptCtr(k, p).any() || s.eachOnlyOwnTapPlay(k, p, a, rt.gaps, rt.twoLive || rt.repeatLive) {
		if dead, stall := s.scriptDeadEnd(k, a, p, rt.restr); dead {
			// the drop is final and one of the counter-cost search's
			// lines ran into a rule gap the kernel stalls by name:
			// declare it, not a dropped offer (the search itself
			// declares nothing: scriptDeadEnd runs ctrScript on a fork,
			// and unfork discards a declaration made there; tapXScript's
			// shape)
			s.capStall(stall)
			return true // no script within gorge's budget (mana_countercost.go ctrScript; a counter-cost gap alone, no restricted source beside it)
		}
	} else if s.caBesideGrant(k, p) {
		// a Combo Any / reflected Amount$ gap beside a live granted mana
		// ability is one search in gorge (scriptSearch.visit activates
		// every census gap together), and the grant search is that search
		// (grantFirstGaps, mana_grantcomboany.go): it prices the play
		// exactly, so the gaps walk keeping the play's own {T} source
		// (ownTapBoundKept) over-offers nothing. grantCap never ran it:
		// the play the grant walk's census cannot pay (the reflected
		// Amount$ fold is {C} alone) is off the walk, and gorge reaches it
		// only through its prefix search.
		if ga, gstall := s.grantActScript(k, a, p); !ga {
			// the drop is final and one of the grant search's lines ran
			// into a rule gap the kernel stalls by name: declare it, not
			// a dropped offer (the search declares nothing, mana_grantedoffers.go)
			s.capStall(gstall)
			return true // no script within gorge's one search's budget (mana_grantcomboany.go)
		}
	}
	return false
}

// mergeBareGaps adds to gaps the plays of the gaps walk with the filters left
// unactivated: a play the other sources pay once the gaps are tapped is in
// gorge's relaxed proof, whose subsets include the empty one (availNoFilt).
func (s *State) mergeBareGaps(k *prep, gaps *Decision, filt slotMask) {
	if !filt.any() {
		return
	}
	var bare Decision
	s.plainOptions(k, &bare, availGaps|availNoFilt)
	for i := 0; i < int(bare.N); i++ {
		if !hasOption(gaps, bare.Options[i]) && int(gaps.N) < MaxOptions {
			gaps.add(bare.Options[i])
		}
	}
}

// tapXScriptOffered searches play a for the tap-another script, and when that
// finds none, for the grant search beside the grants it covers: a
// second-ability tap-another source's (tapXSecondLive) or a counter-cost gap
// (grantBesideTapXGaps), and a sacrifice-another source's (sacXBesideGrant) —
// gorge's one prefix search activates every gap of the board, the grants
// beside its census gaps (rules scriptSearch.visit; mana_granttapx.go,
// mana_countercost.go, mana_grantsacx.go). It reports the tap-another search's
// latched stall (tapXScript) only when every route failed: a stall a later
// route priced past must not reach the real state (the caller declares it
// where it drops the play).
func (s *State) tapXScriptOffered(k *prep, a Action, p uint8) (bool, uint8) {
	found, stall := s.tapXScript(k, a, p, false)
	if found {
		return true, 0
	}
	if g, gstall := s.grantBesideTapXGaps(k, a, p); g {
		return true, 0
	} else if stall == 0 {
		stall = gstall // every route failed and the grant search's line latched
	}
	if s.sacXBesideGrant(k, p) {
		f, gstall := s.grantActScript(k, a, p)
		if f {
			return true, 0
		}
		if stall == 0 {
			stall = gstall
		}
	}
	return false, stall
}

// tapXFallbackScript reports a cast a mix board's filter search dropped
// payable by the tapX search, as scriptPrefix's mix arm plays it: the plain
// route declines the cast first (plainListedPays — one it lists the plain
// plan prices or leaves unoffered, never a search), then the filter script,
// then the tapX prefix beside a live no-{T} tap-another source (Relic of
// Legends's legendary taps beside an Overflowing Basin pay Death Cloud's
// {B}{B}{B}). Only a cast: gorge's search prices a play at a node by the
// planner, and while a cast's planner pays from the floating pool the steps
// float, an activation's planner prices the mana part from the untapped
// sources the steps only consume — the Domesticated Watercourse animate
// beside its tapped self and the Basin stayed unpriced at every node, pool
// paid or not. A filter-only board gets no fallback: scriptPrefix's mix arm
// guards the prefix the same way, and gorge's filter route runs no
// tap-another step there.
func (s *State) tapXFallbackScript(k *prep, a Action, p uint8) bool {
	var d Decision
	s.plainOptions(k, &d, availNoActScript)
	if s.plainListedPays(k, a, p, &d) {
		return false // the plain route owns the play: gorge offers it by its plan, or not at all
	}
	if !s.tapXTwoLiveSource(k, p) {
		return false
	}
	found, _ := s.tapXScript(k, a, p, false)
	return found
}

// autopayDropsPlainCast reports a plain cast the autopay surface leaves out of
// a potential play's list: gorge's planner prices it or the floating pool pays
// it, else the oracle drops it (gorge.go, "a plain cast the planner does not
// price"), whatever prefix a storage battery's or a grant's activation makes
// of it.
func (s *State) autopayDropsPlainCast(a Action) bool {
	return s.cfg&cfgGorgeAutopay != 0 && plainCastMode(a) && a.Target() == 0
}

// walkKey orders insufficient play a (the kernel walk's option i) as
// gorge's potential walk lists it.
func (s *State) walkKey(a Action, p uint8, i int) uint64 {
	ob := &s.objs[Obj(a.Source())]
	switch {
	case (isCastKind(a.Kind()) || a.Kind() == AkPlot || a.Kind() == AkSneak || a.Kind() == AkBestow || a.Kind() == AkMutate) && ob.zone == kop.ZoneHand:
		for h := 0; h < int(s.pl[SeatIx(p)].handN); h++ {
			if s.pl[SeatIx(p)].hand[h] == Obj(a.Source()) {
				k := uint64(h)<<16 | uint64(i)
				if a.Mode() == 0 && a.Target() != 0 || a.Kind() == AkPlot || a.Kind() == AkSneak || a.Kind() == AkBestow || a.Kind() == AkMutate || a.Kind() == AkCast && a.Mode()&castWarp != 0 {
					k |= 1 << 15 // an alternative cost's cast follows the card's plain one, though the kernel offers it first
				}
				return k
			}
		}
		return 1<<48 | uint64(i)
	case isCastKind(a.Kind()) && ob.zone != kop.ZoneGraveyard:
		return 1<<48 | uint64(i)
	case isCastKind(a.Kind()):
		// the graveyard casts in graveyard order, a flashback among the
		// permission casts (gorge's walk; pair 45914)
		return 2<<48 | uint64(s.zoneIndex(Obj(a.Source())))<<16 | uint64(i)
	case ob.zone == kop.ZoneBattlefield:
		return 3<<48 | uint64(s.perms[ob.slot].ts)<<16 | uint64(i)
	}
	return 4<<48 | uint64(i)
}

// scriptDeadEnd reports whether gorge's prefix search for play a ends in a
// script the oracle cannot complete, and the first rule-gap stall a failed
// line's fork latched (StallNone none). The search (scriptSearch.visit)
// activates the census gaps depth first in priority-option order, which is
// battlefield order: Bloom Tenders and restricted sources (Giada) alike.
// The planner prices the play from the floating pool without reading the
// restriction (Giada's Angel-only {W} counts toward Squad Rallier's
// {2}{W}), so the script is the battlefield-order chain cut where the walk
// lists a. Played, the planner reads the pool through the restriction, so the
// oracle offers a only when the walk lists it with the chain's mana floating,
// else "script dead end" (oracle gorge.go). Evaluated on a copy, so a stall
// ctrScript latches there is returned for the caller to declare where its drop
// is final, not declared on the copy.
func (s *State) scriptDeadEnd(k *prep, a Action, p uint8, restr slotMask) (bool, uint8) {
	t := s.fork()
	defer s.unfork()
	// An activation's granted mana is the grant search's (grantCap's walk),
	// but availFor does not read a grant's spend rule: count the unit here
	// only when every live grant is unrestricted. A deferred source
	// (Pyromancer's Goggles) is no census unit, so a play the deferred gap
	// and an unrestricted grant together pay is absent from that walk and
	// must be priced here (restrictedGrantLive).
	noGrant := a.Kind() == AkActivate && s.restrictedGrantLive(k, p)
	t.g.noGrant = noGrant
	var order [MaxPerm]Slot
	ctr := t.scriptCtr(k, p) // a counter-cost gap (Ramos) among them, as scriptPrefix plays it
	n := t.battlefieldOrder(p, t.scriptGaps(k, p).or(restr).or(ctr), order[:], 0)
	var chain [potentialScriptNodes]Slot
	cn := t.ctrRepeatChain(k, order[:n], ctr, chain[:]) // a repeatable counter gap once per activation (mana_ctrrepeat.go)
	var path [potentialScriptNodes]uint8
	_, found, dead := t.ctrScript(k, a, p, chain[:cn], ctr, restr, path[:], noGrant)
	stall := t.g.stalled // the failed search declared on this fork; read before the deferred unfork
	return !found || dead, stall
}

// restrictedGrantLive: p controls a source whose granted mana ability carries
// a spend restriction (Mm'menon's spell-only blue). availFor counts granted
// units without reading that rule, so a prefix search must keep them out
// (noGrant) unless every live grant is unrestricted.
func (s *State) restrictedGrantLive(k *prep, p uint8) bool {
	if k.gen == nil || len(k.gen.grantRestr) == 0 {
		return false
	}
	for m := s.ctrlM[SeatIx(p)].and(s.occ); m.any(); m = m.rest() {
		var gi [maxGrants]int16
		for i, n := 0, s.grantIdxs(k, m.first(), &gi); i < n; i++ {
			if k.gen.grantRestr[gi[i]] != 0 {
				return true
			}
		}
	}
	return false
}

// scriptCompletes reports whether play a is on p's plain walk with a script's
// restricted mana floating: gorge's planner reads the pool through the
// restriction (pay.PlanPool), so what the restriction admits counts.
func (s *State) scriptCompletes(k *prep, p uint8, a Action) bool {
	var d Decision
	s.plainOptions(k, &d, 0)
	return hasOption(&d, a)
}

// tapGap taps gap sl into p's pool: a Bloom Tender's colours, or a
// restricted source's mana (restr), added to held too.
func (s *State) tapGap(k *prep, p uint8, sl Slot, restr slotMask, held *[kop.NumManaKinds]uint8) {
	s.perms[sl].flags |= pfTapped
	s.touchSl(sl)
	s.manaTapped(k, sl)
	if k.gen.has(s.cardAt(sl), gfDeferred) {
		if a := k.deferAb(s.cardAt(sl)); a != nil && a.Cost.Flags&kop.CostPayLife != 0 {
			s.payLifeCost(k, p, &a.Cost, 0) // Boseiju's "Pay 2 life" (mana_deferred.go deferLifeSurvives)
		}
		s.floatDeferred(k, p, sl) // (the window's gap too: restr is empty there)
		return
	}
	if restr.has(sl) {
		c := s.cardAt(sl)
		ab := &k.t.Cards[c].Abilities[k.gen.restr(c)]
		col := bits.TrailingZeros8(uint8(ab.ManaColors))
		n := s.restrAbN(k, sl, ab) // an evaluated amount (Vhal's toughness), not kgen's placeholder 1
		if !s.floatRestrAb(k, p, sl, ab, col, n) {
			s.capFull(StallRestrSrc) // never a silent spill
		}
		held[col] += n
		return
	}
	s.eachProduce(k, p, sl, s.eachDefaultAns(k, p, sl)) // (a fee-paid each-colour gap: mana_eachfee.go)
}

// plainListedPays reports whether the plain walk's listing of a is one the
// planner can price: the walk's relaxed census counts a filter as a free unit
// (availFilt), so a play only the filter script pays is listed there too. A
// listing with no plan would leave the play's mana step no witness (the
// autopay planner's panic), so scriptPrefix applies the filter script instead.
// Only a plain activation's printed cost is probed; an X, hybrid, power-up,
// waterbend or tap-X cost keeps the walk's answer (its plan needs the asks the
// build poses first).
func (s *State) plainListedPays(k *prep, a Action, p uint8, d *Decision) bool {
	if !hasOption(d, a) {
		return false
	}
	if a.Kind() != AkActivate {
		return true
	}
	o := Obj(a.Source())
	if o == 0 || int(o) >= len(s.objs) {
		return true
	}
	ob := &s.objs[o]
	c := ob.card
	sl := NoSlot
	if ob.zone == kop.ZoneBattlefield {
		sl = ob.slot
		c = s.cardAt(sl) // a copy's abilities are the copied card's (CR 707.2), not the printed card's
	}
	ai := int(a.Mode())
	if int(c) >= len(k.t.Cards) || ai >= len(k.t.Cards[c].Abilities) {
		return true
	}
	ab := &k.t.Cards[c].Abilities[ai]
	if !plainPricedCost(ab) {
		return true
	}
	cost := s.abPlannedCost(k, ab, sl, p)
	var pk planner
	pk.dry, pk.noGrant = true, true
	// the play's own payment descriptor: the walk probes the play before its
	// build begins, so payDescNow is not yet the play's, and a restricted
	// alternative the play admits (a creature-ability source beside a
	// creature's ability) would drop from the census and send the play to the
	// script prefix, whose taps gorge's plain plan never makes (gorge's
	// potential planner prices the play with its own descriptor)
	pk.rd, pk.rdSet = s.grantPayDescOf(k, a), !DebugPlannerFlexCensus
	s.tapPlanNeed(k, p, &cost, 0, NoObj, false, false, &pk)
	return !(pk.needT > 0 && !pk.found)
}

// plainPricedCost reports whether ab's printed cost is one the plain planner
// prices without the asks a build poses first: no X, hybrid, snow, Phyrexian,
// own-reduce, power-up, waterbend, tap-X or sacrifice part (plainListedPays,
// actScriptPays); an announced Sac<X/Spec> is priced at its cheapest announcement
// (actSourcesAfford: X = 0), so it reads as plain mana.
func plainPricedCost(ab *kop.Ability) bool {
	return pricedCostBits(ab, kop.CostPowerUp|kop.CostWaterbend|kop.CostTapX|kop.CostSacSelf) &&
		!(ab.Cost.Flags&kop.CostSac != 0 && !sacXCost(&ab.Cost))
}

// sacPricedCost is plainPricedCost for a cost whose only non-plain part is its
// sacrifice-others part ("{1}, Sac<2/Land>"): the prefix search funds its mana
// part like any activation's (CR 602.2b), hand guides included (actScriptPays).
func sacPricedCost(ab *kop.Ability) bool {
	return ab.Cost.Flags&kop.CostSac != 0 &&
		pricedCostBits(ab, kop.CostPowerUp|kop.CostWaterbend|kop.CostTapX|kop.CostSacSelf)
}

// sacSelfPricedCost is plainPricedCost for a cost whose only non-plain part is
// the source's own sacrifice ("{1}{W}, {T}, Sacrifice this land"): it asks
// nothing, so the prefix search funds its mana part like any activation's
// (CR 602.2b, 605.3a), the source's {T} among the cost's taps (actScriptPays).
func sacSelfPricedCost(ab *kop.Ability) bool {
	return ab.Cost.Flags&kop.CostSacSelf != 0 && ab.Cost.Flags&kop.CostSac == 0 &&
		pricedCostBits(ab, kop.CostPowerUp|kop.CostWaterbend|kop.CostTapX)
}

// pricedCostBits is the plain-cost test with bad the flag bits the caller
// refuses.
func pricedCostBits(ab *kop.Ability, bad kop.CostFlags) bool {
	return !(ab.Cost.Mana.X != 0 || ab.Cost.XMin != 0 || ab.Cost.Mana.Hyb[0] != 0 ||
		ab.Cost.Mana.Snow != 0 || ab.Cost.Mana.Phyrexian() || ab.OwnReduce != (kop.ValueRef{}) ||
		ab.Cost.Flags&bad != 0)
}

// scriptPrefix plays gorge's script for play a: the search's script, played
// (ctrScript) -- p's gaps tapped in battlefield (entry) order, a restricted
// source among them (Giada), an any-colour counter ability branched on its
// colour ask, until the plain walk lists a (nothing when it already does,
// and nothing new when no branch lists it: the chain's taps as the linear
// walk played them). The restricted mana floats beside the pool (State.rb),
// priced by the search's walk as gorge's prefix search does (restrOptions).
func (s *State) scriptPrefix(k *prep, a Action, p uint8) {
	// An activation on a board with a live granted mana ability prices without
	// the grant (otherGaps): its filter prefix would apply a funding-first
	// path gorge's search only reaches after the grant's branches. The grant
	// search (grantPrefix) owns the prefix on such a board; a cast keeps the
	// filter route (otherGaps counts a cast's grants, noGrant off). The
	// filter-only arm below yields to land's liveGrantGap for every play
	// (CR 601.2g-h); this guard keeps the mix board's filter route off such
	// an activation too.
	if k.gen.anyDiscHand && s.dhBoard(k, p) {
		var d Decision
		s.plainOptions(k, &d, availNoActScript)
		if !hasOption(&d, a) {
			s.dhScript(k, a, p, true) // Lion's Eye Diamonds the only gaps (mana_discardhand.go)
		}
		return
	}
	if k.gen.anyComboAny && s.caBoard(k, p) {
		s.caPrefix(k, a, p) // a Combo Any source among the gaps (mana_comboany.go)
		return
	}
	act := a.Kind() == AkActivate && s.liveGrantGap(k, p)
	if s.mixBoard(k, p) {
		if !act {
			var d Decision
			s.plainOptions(k, &d, availNoActScript)
			if !s.plainListedPays(k, a, p, &d) {
				// The filter prefix owns the play when it prices one. A no-{T}
				// tap-another source beside it leaves the filter search
				// unpayable (filtFundable), so the tapX search's prefix is the
				// fallback (mana_tapanother.go). Trying the filter first keeps
				// its trigger order when it is the play's payer (a filter
				// answer may tap a creature and stack its trigger before the
				// play is priced, CR 603.3). A live counter-cost gap beside the
				// filter is the offer side's second query (scriptOffers' filt
				// branch) for the printed-cost cast the gap is load-bearing
				// for: the filter search's fee branches spend its budget before
				// the counter-tap answer, and the play was kept by the
				// extended-gap-set search, so the prefix is its script.
				if !s.filtScript(k, a, p, true) {
					if s.tapXTwoLiveSource(k, p) && s.tapXPrefix(k, a, p) {
						return
					}
					if s.scriptCtr(k, p).any() && ctrGapCastMode(a) {
						s.scriptPrefixAny(k, a, p, s.scriptRestr(k, p), s.scriptAnyR(k, p),
							s.scriptTapsDefer(k, p), s.scriptCtr(k, p), s.anyDifferentGaps(k, p))
					}
				}
			}
		}
		return
	}
	// The tapX route owns the prefix only when a real tap-another source is
	// on the board, or no Taps-deferred gap is: beside a depletion land the
	// DFS search's replay (scriptPrefixAny) taps both gaps in battlefield
	// order, and the tapX search's gaps (rs.gaps) hold no Taps-deferred one.
	if (k.tapMana || k.ctrMana) && (s.scriptTapXModelled(k, p).any() || !s.scriptTapsDefer(k, p).any()) && s.tapXPrefix(k, a, p) {
		return // a tap-another-permanent board (mana_tapanother.go)
	}
	gaps, restr, anyR := s.scriptGaps(k, p), s.scriptRestr(k, p), s.scriptAnyR(k, p)
	tapsDef := s.scriptTapsDefer(k, p)
	ctr := s.scriptCtr(k, p)
	anyDiff := s.anyDifferentGaps(k, p)
	life := s.lifeGapMask(k, p)
	// A Taps-deferred source (Rikala's Island) beside the filters and no other
	// gap kind is the filter search's own otherGap step (mana_filtertapsdefer.go):
	// gorge's one prefix search taps it and the filter in battlefield order
	// (Energy Refractor's {2} paid by the Island's extra {U}), which the
	// Taps-deferred search below never funds (CR 605.3a, 601.2g-h).
	tdFilt := tapsDef.any() && !gaps.or(restr).or(anyR).or(ctr).or(anyDiff).or(life).any() &&
		k.gen.anyFilt && s.filtOnly(k, p) && !s.liveGrantGap(k, p)
	if tdFilt || !gaps.or(restr).or(anyR).or(tapsDef).or(ctr).or(anyDiff).or(life).any() {
		// A live grant makes the grant search's candidates the board's
		// filters too, activated with the grants in battlefield order
		// (grantSrch.candidates): one search taps both gaps, so a filter
		// whose fee a granted {C} pays is not pre-empted here by a
		// filter-only script that would fund the fee from a land instead.
		if k.gen.anyFilt && s.filtOnly(k, p) && !s.liveGrantGap(k, p) {
			var d Decision
			s.plainOptions(k, &d, availNoActScript)
			// A live granted mana gap (a Humble Merchant) beside the filter:
			// gorge's one prefix search covers the board's filters with its
			// grants (mana_grantedoffers.go) and taps the granted gap first
			// (gaps before funding, scriptSearch.visit), its mana paying the
			// filter's fee — the filter script's funding would tap a printed
			// land the search leaves untapped, so grantPrefix applies it
			// instead (CR 601.2g-h)
			// A Phyrexian plain cast whose pip-free half the planner prices
			// runs no prefix: gorge announces the pips first (CR 601.2b) and
			// its CR 601.2g window then activates the filter with the plan's
			// mana (Moltensteel Dragon beside a Selesnya Signet), so a script
			// tapped ahead of the pip ask parts at the first tap flag.
			if !s.plainListedPays(k, a, p, &d) && !s.grantGapLive(k, p) && !(s.autopayDropsPlainCast(a) && s.phyHalfPlanned(k, p, a)) {
				s.filtScript(k, a, p, true)
			}
		}
		return
	}
	if k.gen.anyRefl && s.reflBoard(k, p, restr, anyR) {
		var d Decision
		s.plainOptions(k, &d, availNoActScript)
		if !hasOption(&d, a) {
			s.reflScript(k, a, p, true) // (mana_reflected.go)
		}
		return
	}
	if anyR.any() || tapsDef.any() || anyDiff.any() || life.any() {
		s.scriptPrefixAny(k, a, p, restr, anyR, tapsDef, ctr, anyDiff)
		return
	}
	if !restr.any() && !ctr.any() && s.eachFeeBoard(k, p) {
		s.eachScript(k, a, p, true) // a fee-paid each-colour gap (Tarnation Vista): gorge's search, mana_eachfee.go
		return
	}
	var d Decision
	s.plainOptions(k, &d, availNoActScript)
	var order [MaxPerm]Slot
	n := s.battlefieldOrder(p, gaps.or(restr).or(ctr).or(anyDiff), order[:], 0) // gorge's option order (two Tenders)
	if hasOption(&d, a) {
		return
	}
	var chain [potentialScriptNodes]Slot
	cn := s.ctrRepeatChain(k, order[:n], ctr, chain[:]) // a repeatable counter gap once per activation (mana_ctrrepeat.go)
	var path [potentialScriptNodes]uint8
	m, found, _ := s.ctrScript(k, a, p, chain[:cn], ctr, restr, path[:], false)
	if found { // the script gorge's search found: its taps, played
		var held [kop.NumManaKinds]uint8
		for j := 0; j < m; j++ {
			s.ctrChainTap(k, p, a, chain[j], ctr, restr, int(path[j]), &held)
		}
		return
	}
	// no script within gorge's search: the chain's taps as the linear walk
	// played them, each gap's first answer (the play stays on the offer unfunded)
	var held [kop.NumManaKinds]uint8
	for j := 0; j < n; j++ {
		s.ctrChainTap(k, p, a, order[j], ctr, restr, 0, &held)
	}
}

// FeatScripted reports whether p's priority option a is a scripted play:
// one only a gap's prefix pays, which gorge's net list (the planned
// payment actions and the decision's own options) does not hold.
func (s *State) FeatScripted(p uint8, a Action) bool {
	k := s.k()
	if !s.scriptAny(k) || !isScriptPlayKind(a.Kind()) || !s.scriptGaps(k, p).or(s.scriptRestr(k, p)).or(s.scriptAnyR(k, p)).or(s.scriptTapsDefer(k, p)).or(s.scriptCtr(k, p)).or(s.scriptTapXModelled(k, p)).or(s.lifeGapMask(k, p)).any() && !(k.gen.anyFilt && s.filtOnly(k, p)) && !(k.gen.anyDiscHand && s.dhBoard(k, p)) && !(k.gen.anyComboAny && (s.caBoard(k, p) || s.caFiltBoard(k, p))) {
		return false
	}
	var d Decision
	s.plainOptions(k, &d, 0)
	return !hasOption(&d, a)
}

// filterFunds reports whether the payment d of the play costing cost can be
// met by the censuses grantCap's walk leaves out -- a controlled or
// first-and-only filter's mana, a tap-another source, a restricted source --
// once every granted ability the payment refuses is dropped. It is the read
// that decides whether a play absent from the walk may stay on the offer.
func (s *State) filterFunds(k *prep, p uint8, cost *kop.ManaCost, ex Slot, d payDesc) bool {
	var av avail
	s.walkHandAvail(k, p, d, &av)
	if k.tapMana {
		s.availTapX(k, p, &av)
	}
	return s.faceReachable(k, p, &av, cost, 0)
}

// grantCap applies gorge's prefix-search cap to the plays only a granted
// mana ability pays (Imprisoned in the Moon's land): gorge searches a
// prefix for the first potentialScriptPlays plays of its potential walk
// that its printed sources cannot pay (rules PotentialPaymentPlans'
// scripts counter), so a later one is never offered even when the granted
// source would pay it (Squad Rallier's {2}{W} after potentialScriptPlays such casts, pair
// 5618). gorge's potential walk lists the plays p's potential mana pays,
// granted sources included, before any offer surface (availWalk).
// grantGapLive: p still has a granted mana ability (Honest Work's Humble
// Merchant) whose source can tap — the grant search's gap (grantCap), and
// the arm that owns the play's prefix then (mana_grantedoffers.go).
func (s *State) grantGapLive(k *prep, p uint8) bool {
	if !s.grantsLive(k) {
		return false
	}
	for m := s.ctrlM[SeatIx(p)].and(s.occ); m.any(); m = m.rest() {
		sl := m.first()
		if s.grantGapUsable(k, sl) {
			return true
		}
	}
	return false
}

// capGrantOvercounts is a filter-search gap node's cut of the root offer's
// grant cap (legal.go grantCap call): a granted mana ability counts beside its
// source's printed or restricted one in the walk (one tap makes one of them,
// CR 605.1a), so the restricted options the node's census overcounts are
// pruned with the same grant search the root's offer runs.
func (s *State) capGrantOvercounts(k *prep, d *Decision, p uint8) {
	if k.gen == nil || !k.gen.anyContGrant {
		return
	}
	var capSpent Decision // (the node keeps no capSpent: its options reprice at the deeper nodes)
	s.grantCap(k, d, p, &capSpent)
}

// untappedTapGapLive reports whether one of p's untapped, unsick sources fires
// a Taps watcher gorge's planner defers when it is tapped for mana -- another
// object's (tapsDeferred) or its own, which only a granted mana ability can
// reach (Mechan Navigator's "whenever this creature becomes tapped, draw a
// card, then discard a card" beside Mm'menon's granted mana, selfTapsDefer).
// The planner's own verdict never pays through such a source
// (paymentPlanSourceInterference: insufficient); only its prefix search does,
// and a draw there moves the library top a may-play cast is cast from (CR 400.7).
func (s *State) untappedTapGapLive(k *prep, p uint8) bool {
	if k.gen == nil || !(k.gen.anyTapsDefer || k.gen.anySelfTaps) {
		return false
	}
	for m := s.ctrlM[SeatIx(p)].and(s.occ); m.any(); m = m.rest() {
		sl := m.first()
		if s.perms[sl].flags&pfTapped != 0 || s.activationSick(k, sl) {
			continue
		}
		if k.gen.anyTapsDefer && s.tapsDeferred(k, p, sl) || k.gen.anySelfTaps && s.selfTapsDefer(k, sl) {
			return true
		}
	}
	return false
}

// mayPlayJoinCensusPays reports whether a non-free may-play cast's composed
// cost is payable from the join census grantCap's walk reads -- the census
// that mirrors gorge's planner census, granted mana abilities included.
// gorge's may-play arm prices the composed cost from that census
// (potentialModeCastPlan -> planComposedCost over pay.PlanPaymentCostWithout),
// not from the plain cast's ungranted one, so the ungranted prune and its
// prefix search do not price it.
func (s *State) mayPlayJoinCensusPays(k *prep, p uint8, a Action, cost *kop.ManaCost) bool {
	if a.Mode()&castMayPlay == 0 || a.Mode()&castFree != 0 {
		return false
	}
	if s.untappedTapGapLive(k, p) {
		return false // gorge's prefix search prices it, not the census (untappedTapGapLive)
	}
	var mav avail
	// a restricted granted ability this cast's payment may not spend is no unit
	// of gorge's planner census (pay/plancost.go restrictedRefused, CR 106.6):
	// Marvin's copy of Overgrown Zealot's turn-face-up-only {T}: Add two mana
	// funds no spell
	mav.xd, mav.xdOn = s.grantPayDesc(k, a), true
	wasX := s.g.availX
	s.g.availX |= availNoAnyGrant
	s.availFor(k, p, &mav)
	s.g.availX = wasX
	mav.xdOn = false
	if !mav.affords(cost, pipMaskOf(cost), 0) {
		return false
	}
	return !s.ownSacTapNeeded(k, p, cost)
}

// ownSacTapNeeded reports whether the join census pays cost only by counting
// the granted {T} of an untapped printed sacrifice-only source (an Eldrazi
// Spawn under Elven Chorus) beside its printed sacrifice: two units of one
// permanent (CR 602.2b, 605.1a). gorge's composed planner counts the source's
// sacrifice alone and never its granted tap, so the cast is priced by its
// prefix search, which a Spawn's sacrifice-first walk starves (the potentialScriptNodes
// budget): the offer falls to grantSearch's mirror of that budget, not the
// census's.
func (s *State) ownSacTapNeeded(k *prep, p uint8, cost *kop.ManaCost) bool {
	if k.gen == nil || !s.sacOnlyLive(k) || !k.gen.anyContGrant {
		return false
	}
	var gap slotMask
	var base avail
	for m := s.ctrlM[SeatIx(p)].and(s.occ); m.any(); m = m.rest() {
		sl := m.first()
		if pc := s.manaPCGen(k, sl); pc.manaSacOnly && s.ownSacGrantTap(k, sl) != nil {
			gap.set(sl)
		}
	}
	if !gap.any() {
		return false
	}
	s.availForExcluding(k, p, &base, gap)
	for m := gap; m.any(); m = m.rest() {
		sl := m.first()
		pc := s.manaPCGen(k, sl)
		base.addUnits(s.srcMaskAt(pc, sl), pc.manaN) // its printed sacrifice stays one unit
	}
	return !base.affords(cost, pipMaskOf(cost), 0)
}

// mayPlayJoinSearch is grantCap's may-play arm for a play mayPlayJoinCensusPays lists: the offer
// stays when the printed sources pay it, and otherwise holds to gorge's one budgeted prefix search.
func (s *State) mayPlayJoinSearch(k *prep, p uint8, a Action, cost *kop.ManaCost, ex Slot, need [kop.NumManaKinds]bool, g *grantSrch, n *int, d *Decision, capSpent *Decision) {
	if s.affordsUngrantedPlay(k, p, a, cost, ex, s.grantPayDesc(k, a)) {
		// the may-play arm's cost is the join census's (the helper
		// above), not the plain cast's ungranted read below: keep the
		// offer without the prefix search (Elven Chorus's "{T}: Add one
		// mana of any color" creatures beside a top-of-library Grazing
		// Whiptail; CR 601.2g, 118.9)
		return
	}
	// Only the granted units pay it: gorge's potential walk lists the
	// play, but its planner census -- the pool and the printed and
	// intrinsic sources (pay PaymentAbility) -- cannot, so the play is
	// still a potential one and takes gorge's one budgeted prefix
	// search. The offer holds to that search's verdict, and the play
	// counts toward the script cap as any play the printed sources
	// cannot pay (potentialScriptPlays): The World Tree's "As long as
	// you control six or more lands, lands you control have "{T}: Add
	// one mana of any color"" beside four printed sources leaves Age of
	// Ultron's 4{B} may-play cast on the walk when the search's budget
	// expires before the fifth land's granted ability is reached
	// (tail-08 pair 54, decision 573), while Elven Chorus's three
	// any-colour creatures fund Wormwood Treefolk's five-mana cast
	// there and the search finds it (tail-51-c001, decision 565).
	if *n++; *n > potentialScriptPlays {
		d.remove(a) // never searched: unpriced
		return
	}
	if s.grantSearch(k, p, cost, ex, s.grantPayDesc(k, a), need, g) {
		return
	}
	if g.stall != 0 {
		// the drop is final and one of the search's lines ran into a
		// rule gap the kernel stalls by name: declare it, not a
		// dropped offer (the search declares nothing;
		// mana_grantedoffers.go grantSearch)
		s.capFull(g.stall)
	}
	d.remove(a) // no prefix within gorge's node budget (mana_grantedoffers.go)
	capSpent.add(a)
}

func (s *State) grantCap(k *prep, d *Decision, p uint8, capSpent *Decision) {
	if !s.grantGapLive(k, p) {
		return
	}
	var walk Decision
	m := s.grantWalkMode(k, p)
	s.plainOptions(k, &walk, m)
	// in gorge's potential walk order (walkKey: the hand, the permission
	// casts, the graveyard in graveyard order with its flashbacks, the
	// activations), not the kernel walk's (pair 45914)
	var key [MaxOptions]uint64
	for i := 0; i < int(walk.N); i++ {
		kk := s.walkKey(walk.Options[i], p, i)
		a := walk.Options[i]
		j := i
		for ; j > 0 && key[j-1] > kk; j-- {
			walk.Options[j], key[j] = walk.Options[j-1], key[j-1]
		}
		walk.Options[j], key[j] = a, kk
	}
	// gorge's offer set on an unrelaxable census (a live sacrifice-any or
	// two-permanent tap-another source, a Combo Any gap) is the bound's and
	// gaps walk's plays (mana_tapanother.go tapXSacAnyBound, script_gen.go
	// potentialBoundLists), which the searches below mirror; a play only the
	// separate gap units pay is searched and offered beside a relaxable
	// census and a live tap-another source alone (gorge runs its prefix
	// search only on an incomplete census, potential_plan.go
	// potentialPlayVerdict; a granted ability beside none is priced by the
	// census, Joraga Treespeaker's own level ability).
	relaxCensus := s.grantRelaxCensus(k, p)
	n := 0
	var g grantSrch
	// A play the offer lists on the join of a source's own and granted
	// abilities (one unit of the larger amount, availGrant) that the walk's
	// relaxed census does not list pays only through a mana the source cannot
	// make in one tap (Xenobotanist's one mana of any colour beside a granted
	// {G}{G} cannot fund {U}{U}): gorge's potential walk never lists it.
	for i := int(d.N) - 1; i >= 0; i-- {
		a := d.Options[i]
		if ak := a.Kind(); ak != AkActivate && !isCastKind(ak) || hasOption(&walk, a) {
			continue
		}
		if ak := a.Kind(); isCastKind(ak) && a.Mode()&3 == 1 && s.kickedArmOffer(k, a) {
			// the kicked cast the potential arm's census paid: the walk's
			// plainOptions prices no kicked cast there (the arm runs only at
			// availX == 0, its census the real one, the walk's relaxed), so
			// the walk's lack of it is no gorge refusal -- gorge's planner
			// prices the mode cast itself (potentialModeCastPlan,
			// kw_multikicker.go)
			continue
		}
		if s.tapExtraLive(k) {
			continue // a tap's extra is no part of the walk's units here, yet gorge's relaxed census counts it (mana_tapextra.go)
		}
		cost, ex, need, ok := s.grantPlayCost(k, p, a, true)
		if !ok || s.affordsUngrantedFor(k, p, &cost, ex, s.grantPayDesc(k, a)) {
			continue
		}
		if (k.multiMana && s.filterSource(k, p) || k.gen.anyFiltFirst && s.scriptFilt(k, p).any()) &&
			s.filterFunds(k, p, &cost, ex, s.grantPayDesc(k, a)) {
			// a controlled filter (Rumble Arena's {1},{T}: any colour) or a
			// first-and-only filter (Prophetic Prism's {1},{T}) is no unit of
			// the census here, yet it can fund the play (CR 605.1a, 106.1):
			// keep it only when this play's own payment reaches it, so a
			// filter on the board cannot keep a hand-barred grant's overcount
			// (Starwinder's warp beside Mm'menon; CR 106.6, 702.185a)
			continue
		}
		d.remove(a)
		if !s.grantSearch(k, p, &cost, ex, s.grantPayDesc(k, a), need, &g) {
			// gorge's one prefix search gave the play up (its granted gaps
			// spent the node budget before the tap-another line): the
			// tap-another search alone, which skips the grants, must not
			// offer it again (scriptOffers)
			if g.stall != 0 {
				// the drop is final (capSpent) and one of the search's lines
				// ran into a rule gap the kernel stalls by name: declare it,
				// not a dropped offer. The search itself declares nothing
				// (mana_grantedoffers.go grantSearch, tapXScript's shape).
				s.capFull(g.stall)
			}
			capSpent.add(a)
		}
	}
	for i := 0; i < int(walk.N); i++ {
		a := walk.Options[i]
		if isEscapeCastAction(a) {
			continue // gorge's planner prices no escape mode ("unsupported shape", kw_escape.go): no prefix search, so no storage-battery step offers it
		}
		if s.objPartCast(k, a) {
			// gorge's potential planner refuses the shape before any prefix
			// search (potentialPlayVerdictShared, "shape:additional_cost"), so
			// only the printed sources price it (Fear of Abduction's exile
			// beside Enduring Vitality's creatures; CR 601.2g-h)
			if !s.objPartPrinted(k, p, a) {
				d.remove(a)
				capSpent.add(a)
			}
			continue
		}
		cost, ex, need, ok := s.grantPlayCost(k, p, a, true)
		if !ok {
			continue
		}
		if s.mayPlayJoinCensusPays(k, p, a, &cost) {
			s.mayPlayJoinSearch(k, p, a, &cost, ex, need, &g, &n, d, capSpent)
			continue
		}
		if s.affordsUngrantedPlay(k, p, a, &cost, ex, s.grantPayDesc(k, a)) {
			continue // priced by the printed sources, restricted ones the play may spend included
		}
		if s.contribCast(k, p, a) && !s.improviseAloneCast(k, p, a) {
			// a convoke, improvise or delve cast (Dazzling Theater's granted
			// convoke): gorge's potential planner refuses the shape
			// ("shape:contribution") before any prefix search, so the printed
			// sources did not price it and it is not offered (CR 702.51a). An
			// improvise cast that credits no artifact is no contribution
			// (improviseAloneCast): gorge plans it plainly and its prefix
			// search taps the granted source (Organic Extinction beside
			// Brightcap Badger's Saprolings). A twobrid cast is no longer
			// dropped here: gorge's planner resolves its pips (planTwobridCost)
			// and the prefix search prices it like any other mana cost.
			// The refusal is the offer verdict only for a base the credit
			// leaves unpayable: gorge's offer gate prices the credited base
			// itself (castOfferBase, mana.go: convokeCost then improviseCost),
			// so a hand cast whose credited base the printed census pays --
			// the creatures paying the coloured pips with every land tapped
			// (CR 702.51a) -- is still offered, as the credited re-price below
			// reads (a delve cast credits nothing: castOfferBase is the raw base)
			//
			// An alternative-cost keyword cast (impending, evoke, dash,
			// overload) is the exception: gorge's potential planner prices it
			// at its raw keyword cost with no credit and, when the printed
			// sources fall short, answers "unsupported cost:credit" with no
			// prefix search (potentialModeCastPlan, potentialModeCredit). The
			// credited re-price would keep an Overlord of the Mistmoors that
			// only the granted-mana creatures, tapped as sources and as
			// convoke, could pay (CR 702.51a, 702.176a).
			if o := Obj(a.Source()); s.objs[o].zone == kop.ZoneHand && !altKeywordCast(a) {
				if credited := s.convokeCredit(k, p, s.objs[o].card, o, cost); s.affordsUngrantedPlay(k, p, a, &credited, ex, s.grantPayDesc(k, a)) {
					continue
				}
			}
			d.remove(a)
			capSpent.add(a)
			continue
		}
		if !s.grantRelaxedAffords(k, p, a, &cost, ex, s.grantPayDesc(k, a), m) {
			d.remove(a) // gorge's relaxed proof: insufficient, no prefix search (mana_grantrelaxed.go)
			capSpent.add(a)
			continue
		}
		if k.tapMana && hasOption(d, a) && s.tapXOffGrant(k, p) {
			if found, _ := s.tapXScript(k, a, p, false); found {
				continue // a tap-another source (Gene Pollinator) pays it in scriptOffers' search, which the grant search does not run (mana_tapanother.go)
			}
		}
		if m&availHyp == 0 && s.relaxRestrRefuses(k, p, &cost, s.grantPayDesc(k, a)) {
			d.remove(a) // gorge's relaxed proof refuses the restricted grant: insufficient, never searched (mana_grantrelaxrestr.go)
			capSpent.add(a)
			continue
		}
		if n++; n > potentialScriptPlays {
			d.remove(a) // never searched: unpriced
			continue
		}
		if !s.grantSearch(k, p, &cost, ex, s.grantPayDesc(k, a), need, &g) {
			found, stall := false, uint8(0)
			if s.tapXOffGrant(k, p) {
				found, stall = s.tapXScript(k, a, p, false)
			}
			if !found && !s.ctrGapsOutsideGrantSearch(k, p) {
				// Gorge's script search covers every census gap — granted units,
				// tap-another-permanent gaps and counter-cost mana (Wall of Roots'
				// counter beside Wrenn and Realmbreaker's grant) alike (CR 605.1a,
				// 601.2g-h) — so the kernel drops the play only when no route
				// prices it; a live counter-cost gap outside the grant search's storage
				// batteries leaves the play to scriptOffers' counter-gap search
				// (scriptDeadEnd).
				if g.stall != 0 {
					// the drop is final — capSpent keeps scriptOffers from
					// repricing the play — and one of the grant search's lines
					// ran into a rule gap the kernel stalls by name: declare
					// it, not a dropped offer (the search declares nothing;
					// the grant search ran before the tap-another one, so its
					// stall is the first named)
					s.capFull(g.stall)
				}
				// ... and one of the tap-another search's lines ran into a
				// rule gap the kernel stalls by name: declare it, not a
				// dropped offer (mana_tapanother.go tapXScript declares
				// nothing).
				s.capStall(stall)
				d.remove(a) // no prefix within gorge's node budget (mana_grantedoffers.go)
				// The play has had gorge's one prefix search (the grant search
				// covers a grant board's filters with its grants,
				// mana_grantedoffers.go): scriptOffers' filter search must not
				// price it again on a second budget.
				capSpent.add(a)
			}
		} else if s.grantSearchAdds(k, p, a, d, &g, relaxCensus) {
			d.add(a)
		}
	}
}

// grantSearchAdds reports a play a the grant search's prefix pays that the
// offer list d lacks and gorge's walk lists (an improvise cast crediting no
// artifact, whose plain planner never prices it, included: Reverse Engineer
// paid by a Swamp wearing Sheltered Aerie; improviseAloneCast):
// gorge's potential planner offers every play its one prefix search
// pays (potentialPlayVerdict): the offer builder's census prices a
// source's own and granted abilities as one join unit (availGrant),
// so a play only the separate gap units pay -- a land's granted
// any-colour ability beside its printed one with the granting
// source tapped out (Peema Outrider's {2}{G}{G} beside a tapped
// Chromatic Lantern's lands and a Jaspera Sentinel; CR 611.3c,
// 601.2g-h) -- is searched here and added. gorge's planner prices
// the play again at every search node (potentialPlayVerdict,
// mana_grantedoffers.go visit): a trigger the found prefix answered
// lowered the cost under the root price the offer builder priced
// the play with (Gran-Gran's loot discarding a Lesson into the
// graveyard, CR 601.2f, 106.4), so gorge's walk lists what the
// builder left off; so does a prefix that activates a storage
// battery, whose counters the builder's units leave out
// (mana_grantstore.go), except a plain cast under the autopay
// surface, which gorge reaches only by that script and drops: the repriced
// leaf's cast too (a cast whose root price no prefix-free payment meets is
// a scripted one, and the oracle's priorityVocabulary leaves it out)
func (s *State) grantSearchAdds(k *prep, p uint8, a Action, d *Decision, g *grantSrch, relaxCensus bool) bool {
	return !hasOption(d, a) && (g.cheaper && !s.autopayScriptedCast(a) || g.storeStep() && !s.autopayScriptedCast(a) ||
		s.caOpenGrant(k, p) && !s.autopayScriptedCast(a) || // a Combo Any source folds the walk open: every play the search pays is gorge's (mana_grantcomboany.go)
		g.np != 0 && s.improviseAloneCast(k, p, a) && !s.autopayScriptedCast(a) ||
		s.cfg&cfgGorgeAutopay == 0 && relaxCensus && s.tapXCensusGap(k, p).any())
}

// grantRelaxCensus is whether the walk's census is relaxable beside a live
// grant gap: gorge's offer set on an unrelaxable census (a live
// sacrifice-any or two-permanent tap-another source, a Combo Any gap) is
// the bound's and gaps walk's plays, which grantCap's searches mirror.
func (s *State) grantRelaxCensus(k *prep, p uint8) bool {
	_, sacOpen := s.tapXSacAnyBound(k, p)
	var gateFilt slotMask
	if k.gen.anyFilt {
		gateFilt = s.scriptFilt(k, p)
	}
	return s.scriptRelax(k, p, gateFilt,
		k.gen.anyComboAny && (s.caBoard(k, p) || s.caFiltBoard(k, p) || s.caOpenGrant(k, p)) || k.tapMana && s.tapXTwoLive(k, p) || sacOpen)
}

// objPartCast reports a plain cast a whose spell carries a cost part the
// planner never composes (an exile from the battlefield or the graveyard, a
// forage, a return, a blight, collected evidence): gorge's potential planner
// prices it from the printed sources only.
func (s *State) objPartCast(k *prep, a Action) bool {
	if a.Kind() != AkCast || a.Mode() != 0 || k.t == nil {
		return false
	}
	c := s.objs[a.Source()].card
	ac := spellAddCost(k, c)
	return ac.Flags&costObjFlags != 0 || ac.ExileBf || k.gen != nil && k.gen.anyEvTargets && spellEvidenceTargets(&k.t.Cards[c])
}

// contribCast reports a cast a gorge's planners decline as "shape:contribution"
// (kw_delve.go contribPays).
func (s *State) contribCast(k *prep, p uint8, a Action) bool {
	if !isCastKind(a.Kind()) {
		return false
	}
	o := Obj(a.Source())
	return s.contribPays(k, p, s.objs[o].card, o, s.objs[o].zone == kop.ZoneHand)
}

// scriptShapeSkip is scriptOffers' shape skip for the cast a: an exile,
// forage, return, blight or evidence part (shape:additional_cost;
// objPartCast) beside no either-or pay, or a contribution cast (shape:
// contribution; kw_delve.go contribPays) whose credit is empty (improvise
// alone, improviseAloneCast) still goes to gorge's prefix search.
func (s *State) scriptShapeSkip(k *prep, p uint8, a Action) bool {
	cd := &k.t.Cards[s.objs[Obj(a.Source())].card]
	if cd.Cost.X != 0 && a.Kind() == AkCast && a.Mode()&3 == 0 && a.Mode()&(castMayPlay|castFace|castWarp) == 0 && s.objPartCast(k, a) && !s.contribCast(k, p, a) {
		return false // a plain {X} cast: gorge's verdict is "cost:x", the composition's, whatever its exile or return part (potentialPlayVerdictShared, CR 107.1b)
	}
	return s.objPartCast(k, a) && !cd.HasAltAdd ||
		s.contribCast(k, p, a) && !s.improviseAloneCast(k, p, a)
}

// improviseAloneCast reports whether a plain cast of p's card c carries
// improvise and no other shape:contribution keyword or priced extra, and
// credits no artifact: gorge's planner plans such a cast plainly (its
// improviseTaps are empty — improviseCost credits generic only, so a cast
// without generic or without an untapped artifact credits nothing), the
// credited census misses the pips and the prefix search funds a census gap's
// fee beside them: the cast is offered (CR 601.2g; Geralf's Messenger beside
// Inspiring Statuary, decision 389 of tail-08 pair 541). A cast whose credit
// is not empty goes through gorge's planImprovise instead, whose
// "unsupported cost:credit" runs no prefix search (payment_plan_improvise.go)
// — a mode, a may-play/face/warp form, a target, an additional cost, an
// announced X or a live artifact credit keeps the contribution shape.
func (s *State) improviseAloneCast(k *prep, p uint8, a Action) bool {
	if a.Kind() != AkCast || a.Mode()&3 != 0 || a.Mode()&(castMayPlay|castFace|castWarp) != 0 || a.Target() != 0 {
		return false
	}
	return s.improviseAloneObj(k, p, Obj(a.Source()))
}

// DebugImproviseAloneUnlowered withholds the improvise-alone cast from
// gorgeLowers (the old behaviour); the lockstep mutation test only.
var DebugImproviseAloneUnlowered bool

// improviseAloneObj is improviseAloneCast's read of the card itself, for the
// plain cast of object o (no mode, target or permission): the same shape
// check, whatever offer or lowering asks it.
func (s *State) improviseAloneObj(k *prep, p uint8, o Obj) bool {
	if DebugImproviseAloneUnlowered {
		return false
	}
	ob := &s.objs[o]
	if ob.zone == kop.ZoneBattlefield {
		return false // a permanent on the battlefield is never a spell being cast (kw_delve.go)
	}
	c := ob.card
	fromHand := ob.zone == kop.ZoneHand
	if k.t.Cards[c].Cost.X != 0 || k.t.Cards[c].Cost.XRed != 0 || k.t.Cards[c].Cost.XPip != 0 {
		return false // the X ask keeps the manual window (payment_plan.go costAnnouncesX)
	}
	if cost := &k.t.Cards[c].Cost; cost.Hyb[0] != 0 && cost.Hyb[0] != kop.HybTwobrid && !cost.Phyrexian() {
		// gorge's cast planner declines a plain hybrid pip ("cost:hybrid") before the improvise lift, and the
		// potential planner then withholds the live credit ("cost:credit", potentialModeCredit): no plain plan,
		// no prefix search (CR 702.126a, 601.2g-h)
		return false
	}
	if sp := k.t.Cards[c].SpellCost; sp.Flags != 0 || sp.N != 0 || sp.Ctr != 0 {
		return false // an additional sacrifice or tap part keeps it (payment_plan.go spellCost)
	}
	if h := k.t.Cards[c].Cost; h.Hyb[0] != 0 && h.Hyb[0] != kop.HybTwobrid && !h.Phyrexian() {
		return false // a hybrid cost is "cost:hybrid" to the cast planner: the potential composition plans it, and any credit keyword is its "cost:credit" decline whether or not an artifact is untapped (potentialModeCastPlan)
	}
	if !s.isImprovise(k, p, c, o, fromHand) || s.hasConvoke(k, p, c, o, fromHand) ||
		s.hasCastDelve(k, p, c, o, fromHand) {
		return false
	}
	return k.t.Cards[c].Cost.Generic == 0 || !s.improviseCreditLive(k, p)
}

// contribDeclined is contribPays less the plain improvise cast that credits
// no artifact (improviseAloneObj) and whose cost gorge's cast planner prices
// (plannedCastCost: no hybrid pip, additional cost or the like): that planner
// plans it plainly, so it is no "shape:contribution" decline and its
// lowering and prefix search run like any plain cast's. A hybrid cost the
// planner leaves to the potential planner keeps the decline (Azor's
// Elocutors, Inside Out). plain is a cast with no permission or alternative.
func (s *State) contribDeclined(k *prep, p uint8, c CardID, o Obj, fromHand, plain bool) bool {
	if !s.contribPays(k, p, c, o, fromHand) {
		return false
	}
	if plain && s.improviseAloneObj(k, p, o) {
		_, priced := s.plannedCastCost(k, p, o, 0)
		return !priced
	}
	return true
}

// improviseCreditLive reports an untapped artifact of p's the improvise
// credit could tap (gorge improviseCost's candidates, kw_convoke.go
// tapPayCand with imp).
func (s *State) improviseCreditLive(k *prep, p uint8) bool {
	var ord [MaxPerm]Slot
	n := s.battlefieldOrder(SeatIx(p), s.ctrlM[SeatIx(p)].and(s.occ), ord[:], 0)
	for _, sl := range ord[:n] {
		if s.tapPayCand(k, sl, true) {
			return true
		}
	}
	return false
}

// objPartPrinted reports whether the printed sources pay objPartCast a's
// mana, as the offer gate prices it (legal.go).
func (s *State) objPartPrinted(k *prep, p uint8, a Action) bool {
	o := Obj(a.Source())
	c := s.objs[o].card
	cost := s.featCost(k, p, c, o, k.cards[c].cost)
	return s.affordsUngrantedFor(k, p, &cost, NoSlot, payDesc{class: pdSpell, card: c, src: NoSlot, og: s.restrOriginOfObj(o)})
}

// grantActScript reports whether gorge's one prefix search finds a script for
// the activation a of p on a board with a live granted mana ability and a
// filter: the search tries the grants' colours before the funding tap that
// pays the filter's fee (scriptSearch.visit: the gaps first), spending its
// node budget on mana the activation cannot spend (a creature-spell-only
// grant), so the filter script's funding-first line must not price it
// (filtScript sets noGrant for an activation). The grant search owns the
// prefix on such a board (scriptPrefix) and prices the offer too (CR 601.2g-h).
// The second return is the failed search's latched stall (grantSearch's
// g.stall, StallNone none): the caller declares it only where it finally drops
// the play.
func (s *State) grantActScript(k *prep, a Action, p uint8) (bool, uint8) {
	cost, ex, need, ok := s.grantPlayCost(k, p, a, true)
	if !ok {
		// the filter script declares its own failed line's stall (filtScript)
		return s.filtScript(k, a, p, false), 0
	}
	var g grantSrch
	if s.grantSearch(k, p, &cost, ex, s.grantPayDesc(k, a), need, &g) {
		return true, 0
	}
	return false, g.stall
}

// grantPrefix: gorge's planner census holds printed mana abilities only
// (rules/pay PaymentAbility), so a source whose mana ability an effect
// grants (Imprisoned in the Moon's "{T}: Add {C}") is a census gap
// (potential_plan.go paymentPlanCensusOf). A play the planner cannot price
// without it is a scripted potential play (potentialPrefixScript): the gaps
// are activated first, in battlefield order, the play re-priced after each
// (scriptSearch.visit: gaps first, then priced), and the oracle plays that
// prefix before the play itself (prScript). The kernel taps them the same
// way at the play, so the mana floats from the announcement on.
func (s *State) grantPrefix(k *prep, a Action, p uint8) {
	cost, ex, need, ok := s.grantPlayCost(k, p, a, true)
	if !ok {
		return
	}
	if s.tapXGrantBoard(k, p, a) && !s.affordsUngrantedPlay(k, p, a, &cost, ex, s.grantPayDesc(k, a)) {
		if found, _ := s.tapXScript(k, a, p, true); found {
			return // gorge's one prefix search takes the sacrifice-any source and the grants in battlefield order (mana_tapxgrant.go)
		}
	}
	var g grantSrch
	if s.grantSearch(k, p, &cost, ex, s.grantPayDesc(k, a), need, &g) && g.np != 0 {
		if !s.planSacDeferGrant(k, a, &g) {
			s.grantApply(k, &g) // the found prefix (mana_grantedoffers.go)
		}
		return
	}
	// The granted mana cannot pay the play (a spell-only grant and an
	// ability, CR 605.1a) and the printed sources do not price it either:
	// gorge's potential walk prices printed abilities only, so the play is
	// off the walk and its script search taps the census gaps — the granted
	// sources in battlefield order, their mana floating beside the pool, and
	// the tap-another gap's step among them (grantTapXPrefix; pair 676).
	if !s.affordsUngrantedPlay(k, p, a, &cost, ex, s.grantPayDesc(k, a)) {
		s.grantTapXPrefix(k, a, p)
	}
}

// altKeywordCast reports whether a is a hand cast for one of the
// alternative-cost keyword rows gorge prices at the raw keyword cost
// (altcast_modes.go: evoke, dash, overload, impending with potential set).
func altKeywordCast(a Action) bool {
	if a.Kind() != AkCast || a.Mode() != 0 {
		return false
	}
	switch a.Target() {
	case castImpTgt, castEvokeTgt, castDashTgt, castOverloadTgt:
		return true
	}
	return false
}

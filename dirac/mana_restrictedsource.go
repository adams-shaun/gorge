package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// StallRestrSrc: restricted mana a planner-tapped source leaves floating past
// the batches State.rb holds (more than maxRB of them, or 255 of one colour).
const StallRestrSrc = 64

func init() { stallNames[StallRestrSrc] = "restrsrc" }

// Restricted mana sources as planner units (gorge,
// CR 106.6, 601.2g-h, 602.2b).
//
// gorge's payment planner used to defer every RestrictValid$ mana ability
// (a scripted-prefix gap); it now counts the source as a census unit for
// exactly the payments its restriction admits (pay.PlanPaymentCostWithout's
// descriptor, RestrictValidMatches):
//   - a restricted fixed ability of a source with no census ability of its
//     own (Giada {W}, a Powerstone {C}, Kolvori {G}) or a restricted
//     Produced$ Any one (Gideon's Memorial) is appended with the
//     choice-shaped units, in battlefield order (rkExt);
//   - one beside a census ability (a Village's {W} beside {C}, Secluded
//     Courtyard's any colour beside {C}) joins the unit that ability has,
//     at the census position: the unit's colours widen (rkWiden);
//   - an evaluated amount (Helga's Amount$ X, her power) joins the
//     evaluated-amount layer, last (rkDyn).
//
// A payment is spell, activated ability (the source of the ability) or
// other (echo, cumulative upkeep, a triggered cost). The ward / unless
// mana window is unchanged: it activates every restricted source in
// battlefield order (windowRestr), and a pool holding restricted mana
// stays refused by the planner (State.rb). A reflected restricted ability
// (Plaza of Heroes) is still a census gap (planreflected.go refuses it).

// restrSrc record kinds.
const (
	rkWiden uint8 = 1 + iota // joins the card's own census unit
	rkExt                    // a unit of its own, with the choice-shaped ones
	rkDyn                    // an evaluated amount: the last layer
)

// DebugRestrictedSource is the lockstep mutation switch of TestKf24Restr*: 1 admits
// every restricted source for every payment, 2 none, 3 puts a widened unit
// (Secluded Courtyard) with the choice-shaped ones instead of its census
// position, 4 counts a restricted ability of a larger amount as one mana
// (Intrepid Stablemaster's two), 5 floats the mana of that alternative as
// ordinary mana. Zero in every real run.
var DebugRestrictedSource uint8

// payment classes (gorge pay.Purpose).
const (
	pdSpell uint8 = iota
	pdAct
	pdOther
	pdNone // no payment: the restricted sources count for nothing
	// pdSpecial: a turn-face-up special action (CR 116.2b, 708.6) of the
	// permanent at tgt, a payment of its own class (gorge pay.PurposeSpecial):
	// a restriction admits it by a Static.* clause naming sp (Tin Street
	// Gossip's "turn creatures face up"), never as a spell or ability.
	pdSpecial
)

// payDesc describes the payment a plan funds: for a spell the card, for an
// activated ability the source's card and (when it is a permanent) slot.
type payDesc struct {
	class uint8
	// sp and tgt: a pdSpecial payment's special action and the permanent it
	// turns up
	sp   kop.SpecialMask
	tgt  Slot
	card CardID
	src  Slot
	// subBound marks the trigger pay gate's descriptor (trigCostPotentialPays,
	// gorge's resPayNeedsMana: Descriptor.SubCounterBound): only that gate reads
	// a storage battery at its counters. The numTimes / X asks and the window's
	// potential gate price a pdOther payment with the battery unbounded, as
	// gorge's potentialManaFor does without the flag (mana_storesource.go).
	subBound bool
	// reflBound marks the trigger X announcement's descriptor (execTrigX): a
	// reflected or ColorIdentity any-colour source is one unit per tap in the
	// count, not the whole-pool open the plain walk prices it. Gorget's
	// potentialManaFor prices those sources exactly (addPotentialReflected,
	// addPotentialIdentityColours), so the bound must not saturate at trigXCap
	// before the census caps it (four-seat edh pod 68's Halo Forager beside
	// Exotic Orchard and Arcane Signet). A plain Produced$ Any or a
	// sacrifice-only source keeps gorge's producedOpen fold.
	reflBound bool
	// repeatBound marks the bound a play's offer is priced against
	// (restrBoundDrops): gorge's potentialManaFor lifts a repeatable fee-only
	// ability's colours to potentialUnbounded for every payment
	// (mana_repeatpotential.go).
	repeatBound bool
	// og is the cast a spell payment funds, read by a provenance restriction
	// the zero value fails closed
	og restrOrigin
	// permSrc: the activated ability's source was a battlefield permanent this
	// build's own cost moved (payDescNow read the source's entry LKI record,
	// zone_lki.go), so the payment is still the battlefield activation it was
	// announced as: a battlefield-only restriction (kop.ZoneNone, kgen's
	// inZoneBattlefield) matches it by card (CR 106.6, 601.2g-h; gorge spends
	// the mana before the cost objects, so its zone read never sees the move)
	permSrc bool
	// play is the action the payment funds when the search needs its timing
	// (grantPayDesc): a sorcery-speed play waits for a stack its prefix grew
	play    Action
	hasPlay bool
	// instant: the play may be made with a trigger on the stack (an
	// instant-speed activation, an instant or flash spell), so gorge's prefix
	// search, which leaves a tapped source's watcher trigger stacked, can fund
	// it (restrSrcAffords)
	instant bool
	// noPair prices the census alone: a chosen-colour widened pair stays its
	// census unit (mana_chosenprefix.go)
	noPair bool
	// noSacRepeat holds out a live sacrifice-any source's repeat units (the
	// census arm's one-per-candidate record, legal.go sacAnyRepeatUnits): the
	// read is the once-admission census the kicked offer prices a
	// dedicated-token payment against before it asks gorge's prefix search
	// (kw_multikicker.go kickedPotentialPays; gorge's census is unrelaxable
	// beside the shape, paymentPlanRelaxedAlternatives)
	noSacRepeat bool
	// gapTrack, gapSkip, gapN, gapID and gapFee are the X-bound sweep's paid-gap
	// probe (xBoundGapSubsets): availPotentialFor names each fee-bearing mana
	// ability it meets and leaves out the ones gapSkip's bits select
	gapTrack bool
	gapSkip  uint8
	gapN     uint8
	gapID    [paidGapMax]uint16
	gapFee   [paidGapMax]uint8
	gapProd  [paidGapMax]gapProd // each gap's production, for the lone-gap cut (mana_xboundgap.go)
	// gapRepeats: an admitted tracked gap is repeatable (no tap, sacrifice or
	// once-only limit); a gap the fundability gate skipped is out of gorge's
	// census and marks nothing (paidGapProbe)
	gapRepeats bool
	// gapGain: some admitted paid gap's production can exceed its fee (a
	// dynamic amount, an each-colour or reflected read, a tap extra), so it
	// raises the mana a payment can spend and the covered census alone is no
	// honest supply bound for the X-bound sweep's count arm (gorge
	// paymentPlanCensus.gapGains, manaFeeNetsNoMana; CR 106.1, 605.3b)
	gapGain bool
	// gapSkipPaid leaves every fee-bearing mana ability out of the walk: the
	// X-bound sweep's count census is gorge's planner census, which lists
	// free-cost abilities only (a paid ability is a gap, never a unit), so a
	// bounded walk with this set keeps every covered production and no paid
	// one (filters_gen.go xBoundPayable's count arm)
	gapSkipPaid bool
	// gapPrice is the X-bound subset pricing's mode (xBoundGapSubsets): an
	// admitted paid gap is recorded in the census as a unit and its fee is
	// charged as generic on top by gapSubsets.affords, so the walk must not
	// wipe the record with cen.gap(): the subset then prices the planner's
	// per-tap bound (one mana per tap, CR 118.3c) instead of the over-bound
	// pool, whose fold counts a source's second {T} ability as a second mana
	gapPrice bool
}

// maxDistPairs bounds the distinct-pair sources one payment prices together
// (restrSrcAvailD): one more stalls StallRestrSrc.
const maxDistPairs = 8

// restrRec is one restricted mana ability of the table: card c's ability
// ab, planned through views[view] (rkDyn: views[view+n] for amount n).
type restrRec struct {
	card CardID
	ab   int8
	kind uint8
	view int32
}

// restrData is the table's restricted planner sources.
type restrData struct {
	recs  []restrRec
	views []pcard
	// ext: some record adds units of its own (rkExt, rkDyn) rather than
	// widening a census unit; nonSpell: some record may pay a payment that
	// is not a spell (AfManaNonSpell, or an activated restriction). Both
	// let restrSrcAffords answer without walking the battlefield.
	ext, nonSpell bool
	// wide: some record is a widened source whose restricted ability makes
	// more mana than its census one (pcard.wideN): a tap of it can overpay,
	// and what it overpays floats restricted
	wide bool
	// over: some record is an rkExt ability of more than one mana whose
	// source has no census alternative (Steelswarm Operator's activation
	// {U}{U}): a tap of it can overpay too, so its unit floats restricted
	// and the window payment takes payRestrX's route
	over bool
	// life: some record is a restricted {T}, Pay N life unit (restrLifeAb):
	// the planner's lethal guard reads the payer's life (mana_restrictedcost.go)
	life bool
	// chosenPair: some record is a chosen-colour widened pair (Sunken
	// Citadel's {C}{C}), a census gap of gorge's prefix search
	// (mana_chosenprefix.go)
	chosenPair bool
	// fee: some record's restricted ability costs mana beside its {T}
	// (Castle Garenbrig's "{2}{G}{G}, {T}"): the payment's floating mana pays
	// the fee before the production joins (restrSrcAvailD's fee arm,
	// mana_restrictedcost.go restrFeeCharge)
	fee bool
}

// restrSrcAb: a is a plain tap mana ability with a spend restriction that
// gorge's planner counts per payment (not a reflected one). A restricted
// mana-fee ability (kop.RestrictedManaCostShape, Castle Garenbrig's "{2}{G}{G},
// {T}: Add six {G}") is one too: gorge's cast-window probe prices the fee
// like an unrestricted one (CR 605.3b), and the kernel charges it from the
// payment's floating mana (restrSrcAvailD's fee arm).
func restrSrcAb(a *kop.Ability) bool {
	// AddsNoCounter$ (Cavern of Souls): gorge's planner defers the ability
	// (pay.PlanHasSpecialProductionParam), so it is no planner unit: the
	// census gap of restrAnyTapMana (mana_nocounter.go)
	return a.Kind == kop.AbMana && a.ManaRestrict != 0 && !a.ManaNoCounter && !restrWideAnyMana(a) &&
		a.AFlags&^(kop.AfManaNonSpell|kop.AfManaDynamic|kop.AfManaChoice|kop.AfManaChosen) == 0 &&
		(a.Cost.Flags == kop.CostTap || restrLifeAb(a) || restrSacSelfAb(a)) && a.Cost.Mana.MV() == 0 && a.Cost.Mana.X == 0 &&
		(a.ManaColors&0x3f != 0 || a.AFlags&kop.AfManaChosen != 0) ||
		kop.RestrictedManaCostShape(a)
}

// colOrC is the five colours and colourless: a fixed production's one kind.
const colOrC = kop.ColAny | kop.ColC

// oneColour: m holds exactly one colour bit.
func oneColour(m kop.ColorMask) bool { return m != 0 && m&(m-1) == 0 }

// prepRestrSrc records card c's restricted planner sources: every restricted
// ability, so a card with two whose restrictions are disjoint by payment class
// (Steelswarm Operator's spell-only {U} and activation-only {U}{U}) plans the
// one its payment admits (restrViewW).
func (g *genPrep) prepRestrSrc(c *kop.CardDef, id CardID, pc *pcard) {
	for j := range c.Abilities {
		a := &c.Abilities[j]
		if a.AFlags&kop.AfLatent != 0 || !restrSrcAb(a) {
			continue
		}
		if g.rs == nil {
			g.rs = &restrData{}
		}
		g.anyRestrSrc = true
		g.setFlag(id, gfRestrSrc)
		rec := restrRec{card: id, ab: int8(j), view: int32(len(g.rs.views))}
		fee, feeCol, feeN := restrFeeOf(a)
		if fee != 0 || feeCol != 0 {
			g.rs.fee = true
		}
		n := max(a.ManaN, 1)
		switch {
		case a.AFlags&kop.AfManaDynamic != 0:
			rec.kind = rkDyn
			for n := 0; n <= maxDynMana; n++ {
				g.rs.views = append(g.rs.views, pcard{manaAb: int8(j), manaCol: a.ManaColors, manaN: uint8(n), manaTap: true, manaDyn: true})
			}
		case pc.manaAb >= 0 && pc.manaTap && !pc.manaMulti && pc.painCol == 0 && !restrLifeAb(a) && !restrSacSelfAb(a) &&
			(!pc.manaChosen || a.AFlags&kop.AfManaChosen != 0):
			dist := kop.RestrDistinctPair(a) && pc.manaCol == kop.ColC && pc.manaN == 1
			if (fee != 0 || feeCol != 0) && !dist {
				// a fee alternative is only the pair's larger same-colour one
				// (Castle Garenbrig's six {G} beside {G}); anything else makes
				// no more mana than the census ability while a fee — strictly
				// dominated, the census ability serves every payment it would
				// (gorge's census lists the source once: one unit) — so no
				// record
				if !(n > pc.manaN && a.AFlags&kop.AfManaChoice == 0 &&
					oneColour(a.ManaColors&colOrC) && a.ManaColors&colOrC == pc.manaCol&colOrC) && !restrComboFee(a, pc, n) {
					continue
				}
			}
			rec.kind = rkWiden
			v := *pc
			if !a.ManaEach {
				// a ManaEach ability's view already split its first colour from
				// pcard.manaXv (prepEachMana); OR-ing the whole mask would count
				// the extra colours twice.
				v.manaCol |= a.ManaColors & 0x3f
			}
			switch {
			case dist:
				// two mana of different colours beside the census {C}
				// (Interplanar Beacon): one tap makes the pair, never both
				// alternatives; the availability model carries it as two
				// any-colour units it couples (avail.nDist)
				v.wideN, v.wideCol = 2, kop.ColAny
				g.rs.wide = true
			case (fee != 0 || feeCol != 0) && restrComboFee(a, pc, n):
				// a fee Combo Any beside {T}: Add {C} (Great Hall of the
				// Citadel): n independent any-colour mana
				v.wideN, v.wideCol = n, kop.ColAny
				g.rs.wide = true
			case pc.manaChosen && a.AFlags&kop.AfManaChosen != 0 && n > pc.manaN && a.AFlags&kop.AfManaChoice == 0:
				// a chosen-colour larger alternative beside the chosen census
				// ability (Sunken Citadel's {C}{C} beside its {C}): the pair's
				// larger type takes the permanent's chosen colour at runtime
				// (restrPairUnit, srcMaskAt)
				v.wideN, v.wideCol, v.wideChosen = n, a.ManaColors&kop.ColAny, true
				g.rs.wide, g.rs.chosenPair = true, true
			case n > pc.manaN && a.AFlags&kop.AfManaChoice == 0 &&
				(a.ManaColors&kop.ColAny == kop.ColAny ||
					!a.ManaEach && oneColour(a.ManaColors&colOrC) && a.ManaColors&colOrC == pc.manaCol&colOrC):
				// several mana of one colour beside the census ability's one,
				// of any colour or of the census ability's own single colour
				// (Tablet of Discovery's {R}{R} beside {R}; Shrine of the
				// Forsaken Gods' {C}{C} beside {C}, colourless counting as
				// one: CR 106.1b): gorge's planner offers both alternatives
				// (restrPairUnit)
				v.wideN, v.wideCol = n, a.ManaColors&colOrC
				g.rs.wide = true
			}
			v.restrFee, v.restrFeeCol, v.restrFeeN = fee, feeCol, feeN
			g.rs.views = append(g.rs.views, v)
		default:
			rec.kind = rkExt
			v := pcard{manaAb: int8(j), manaCol: a.ManaColors, manaN: n, manaTap: true, manaOne: manaOneColour(a, n)}
			if a.AFlags&kop.AfManaChosen != 0 {
				v.manaChosen = true
			}
			if a.ManaEach {
				prepEachMana(a, &v)
			}
			// A tap of it always floats restricted: a plan can leave part of
			// the unit unspent (an announced X below what it over-tapped for,
			// or a reversed cast), and the leftover keeps its restriction
			// (CR 106.6; Vodalian Arcanist's instant-or-sorcery {C} left over
			// from Pull from Tomorrow's over-tap paid for a creature spell).
			v.restrFloat = true
			if restrLifeAb(a) {
				v.restrLife = a.Cost.N
				g.rs.life = true
			}
			v.restrFee, v.restrFeeCol, v.restrFeeN = fee, feeCol, feeN
			v.manaSac = restrSacSelfAb(a)
			if g.restrFeePairOf(c, id, a, &v) {
				continue // the free record's fee alternative, no unit of its own
			}
			if n > 1 {
				// a restricted ability of more than one mana with no census
				// alternative (Steelswarm Operator's activation {U}{U}, Mishra's
				// Workshop's {C}{C}{C}): a tap of it can overpay, so its unit
				// floats restricted (plan) and the window payment takes
				// payRestrX's route. What a cheaper spell leaves of Workshop's
				// three stays under "artifact spells only" and no activation
				// may spend it (CR 106.6).
				g.rs.over = true
			}
			g.rs.views = append(g.rs.views, v)
		}
		g.rs.recs = append(g.rs.recs, rec)
		g.rs.ext = g.rs.ext || rec.kind != rkWiden || g.rs.views[rec.view].wideN != 0
		g.rs.nonSpell = g.rs.nonSpell || a.AFlags&kop.AfManaNonSpell != 0 || a.ManaRestrictAb != 0
	}
}

// restrComboFee: a, a restricted fee ability of n mana in any combination of
// colours, sits beside pc's plain one-{C} census ability (Great Hall of the
// Citadel; kgen restrictedFeePair).
func restrComboFee(a *kop.Ability, pc *pcard, n uint8) bool {
	return a.AFlags&kop.AfManaChoice != 0 && a.ManaColors&colOrC == kop.ColAny && n > pc.manaN &&
		pc.manaCol&colOrC == kop.ColC && !pc.manaChosen
}

// restrComboWide: v, a fee widened record (restrComboFee), makes wideN
// independent any-colour units (Great Hall of the Citadel), not wideN mana of
// one colour: the pair's census {C} is each unit's own, and the taps add each
// colour freely. The combo ability names any colour, so v.manaCol holds ColAny;
// a distinct pair (Interplanar Beacon) names no colour and keeps the census
// {C}, so it is excluded here and handled by avail.nDist. pcard grows no byte
// for either shape (genPrep.selfPC embeds 32).
func restrComboWide(v *pcard) bool {
	return v.wideN != 0 && v.wideCol == kop.ColAny && !v.wideChosen &&
		v.manaCol&kop.ColAny == kop.ColAny &&
		(v.restrFee != 0 || v.restrFeeCol != 0)
}

// restrComboGapTake is the part of need, the fee a combo fee unit (v, a Great
// Hall) owes beyond the floating pool, left for the census's funding: gorge's
// prefix search activates a census gap's source freely (its gaps-only walk), so
// another untapped Great Hall's {T}: Add {C} pays the fee without funding
// (engine/rules potential_script.go scriptSearch.gaps). gapLeft counts the
// combo units' census {C} not yet spent, this unit's own first: its one tap is
// either its fee alternative or another unit's fee.
func restrComboGapTake(v *pcard, gapLeft *int, need int) int {
	if !restrComboWide(v) || *gapLeft == 0 {
		return need
	}
	*gapLeft-- // its own {C}: the tap is the fee alternative's
	g := min(need, *gapLeft)
	*gapLeft -= g
	return need - g
}

// restrFeeOf is ability a's mana fee as the pcard fee fields read it: the
// generic beside one colour's pip count (kop.RestrictedManaCostShape's one
// colour), (0, 0, 0) when there is none.
func restrFeeOf(a *kop.Ability) (fee, feeCol, feeN uint8) {
	m := &a.Cost.Mana
	for c := 0; c < 5; c++ {
		if m.Pips[c] != 0 {
			feeCol, feeN = uint8(1)<<uint(c), m.Pips[c]
		}
	}
	return m.Generic, feeCol, feeN
}

// restrRecOf is card c's restricted-source record.
func (g *genPrep) restrRecOf(c CardID) *restrRec {
	for i := range g.rs.recs {
		if g.rs.recs[i].card == c {
			return &g.rs.recs[i]
		}
	}
	return nil
}

// payDescNow is the payment a plan taps for: the entry being built (a
// spell's card, an activated ability's source), else a spell when the
// caller excludes a hand card from the demand, else other.
func (s *State) payDescNow(exclude Obj) payDesc {
	if s.ctl == ctlTurnUpTap { // face_turnfaceup.go tapForTurnUp
		return payDesc{class: pdSpecial, src: NoSlot, sp: kop.SpecialMask(s.g.pickLeft), tgt: s.objs[Obj(s.g.pickF)].slot}
	}
	if s.ctl == ctlBuild {
		switch e := &s.bld().e; e.kind {
		case seSpell:
			og := s.restrOriginOfObj(e.obj)
			if s.bld().bfl&bflPushed != 0 {
				og = s.restrOriginOfEntry(e)
			}
			og.bestowed = e.bestowedEntry() // CR 702.103b
			return payDesc{class: pdSpell, card: e.card, src: NoSlot, og: og}
		case seAbility:
			src := s.srcSlot()
			if src == NoSlot && e.li != 0 && s.lk(e.li).obj == e.obj {
				// the payment's own cost moved the source (a sacrifice-this, an
				// exile-this, the picked cost it matched): its LKI record is the
				// source's, as it last existed on the battlefield, so the
				// activation is still the battlefield one it was announced as
				// (CR 601.2g-h; Parcel Myr's {2}, Sacrifice Parcel Myr).
				// A hand or graveyard activation's source was never a permanent
				// and no record of it is taken (a cycling's discarded card).
				return payDesc{class: pdAct, card: e.card, src: NoSlot, permSrc: true}
			}
			return payDesc{class: pdAct, card: e.card, src: src}
		}
		return payDesc{class: pdOther, src: NoSlot}
	}
	if exclude != NoObj {
		return payDesc{class: pdSpell, card: s.objs[exclude].card, src: NoSlot, og: s.restrOriginOfObj(exclude)}
	}
	return payDesc{class: pdOther, src: NoSlot}
}

// restrFloatAdmits is the mask of p's floating restricted batches (State.rb)
// the payment d describes may spend (gorge's planner pool for it is
// AvailableFor, which holds the batches RestrictValidMatches admits: a spell
// its restriction matches, an activated ability or a non-spell payment, CR
// 106.6). pdNone describes no payment: the batches count for nothing.
func (s *State) restrFloatAdmits(k *prep, p uint8, d *payDesc) uint8 {
	if d.class == pdNone || !s.rbAny(p) {
		return 0
	}
	switch d.class {
	case pdSpell:
		return s.restrSpendable(k, p, d.card, d.og)
	case pdAct:
		return s.restrPoolAct(k, p, d)
	case pdSpecial:
		return s.restrPoolSpecial(k, p, d.sp, d.tgt)
	}
	return s.restrPoolNonSpell(k, p)
}

// restrSrcAdmits reports whether restricted ability a of the source at sl
// may pay d (gorge pay.RestrictValidMatches; the chosen type is the mana
// source's own).
func (s *State) restrSrcAdmits(k *prep, p uint8, sl Slot, a *kop.Ability, d *payDesc) bool {
	if DebugRestrictedSource == 1 || DebugRestrictedSource == 2 {
		return DebugRestrictedSource == 1
	}
	if DebugRestrTapXMutate >= 2 && kop.RestrictedTapXOneShape(a) && (DebugRestrTapXMutate == 2 && d.class == pdAct || DebugRestrTapXMutate == 3 && d.class == pdSpell) {
		return false // the restricted tap-another lockstep mutation (mana_tapanother.go)
	}
	switch d.class {
	case pdSpell:
		return s.restrSpellMatch(k, p, sl, a.ManaRestrict, d.card, d.og)
	case pdAct:
		if a.AFlags&kop.AfManaNonSpell != 0 {
			return true
		}
		if DebugManaRestrictActNone && a.ManaRestrictAb != 0 && restrActAnyCard(k, a.ManaRestrictAb) {
			return false
		}
		return a.ManaRestrictAb != 0 && s.restrActMatch(k, p, sl, a.ManaRestrictAb, d)
	case pdSpecial:
		return a.AFlags&kop.AfManaNonSpell != 0 || a.ManaRestrict != 0 && s.restrSpecialFilter(k, p, sl, a.ManaRestrict, d.sp, d.tgt)
	}
	return a.AFlags&kop.AfManaNonSpell != 0
}

// restrPoolAct is the mask of p's restricted batches (State.rb) that may pay
// activated-ability payment d (gorge AvailableFor's RestrictValidMatches, CR
// 106.6).
//
//go:noinline
func (s *State) restrPoolAct(k *prep, p uint8, d *payDesc) uint8 {
	if k.gen == nil {
		return 0
	}
	var m uint8
	for i := range s.rb[SeatIx(p)] {
		b := &s.rb[SeatIx(p)][i]
		if b.kind == 0 {
			break
		}
		if b.units() != 0 && s.restrActB(k, p, b, d) {
			m |= 1 << i
		}
	}
	return m
}

// restrActB: batch b may pay activated-ability payment d. A batch names its
// restriction by genPrep.restrF index, not the source, so a chosen type is
// read from a source of p's with that restriction and the batch's choice, and
// a restriction with none admits as printed even if its source has left.
func (s *State) restrActB(k *prep, p uint8, b *rbatch, d *payDesc) bool {
	if s.restrActOnly(k, b.kind) || s.restrNonSpellMark(k, b.kind) {
		return true
	}
	for i := range k.t.Cards {
		abs := k.t.Cards[i].Abilities
		for j := range abs {
			a := &abs[j]
			if a.Kind != kop.AbMana || !k.gen.restrIsKind(b.kind, a) {
				continue
			}
			if a.AFlags&kop.AfManaNonSpell != 0 {
				return true
			}
			if a.ManaRestrictAb != 0 && k.t.Filters[a.ManaRestrictAb].Flags2&kop.F2ChosenType == 0 && s.restrActMatch(k, p, NoSlot, a.ManaRestrictAb, d) {
				return true
			}
		}
	}
	for m := s.ctrlM[SeatIx(p)]; m.any(); m = m.rest() {
		sl := m.first()
		abs := k.t.Cards[s.cardAt(sl)].Abilities
		for j := range abs {
			if a := &abs[j]; a.Kind == kop.AbMana && k.gen.restrIsKind(b.kind, a) && a.ManaRestrictAb != 0 && s.perms[sl].chosen == objWord(b.chosen) && s.restrActMatch(k, p, sl, a.ManaRestrictAb, d) {
				return true
			}
		}
	}
	return false
}

// restrActOnly: batch kind kind's restriction holds the activated-only marker
// (a resolving DB$ Mana's undotted RestrictValid$ Activated, kop.SpmActivated):
// it admits every activated-ability payment, from any source in any zone.
func (s *State) restrActOnly(k *prep, kind uint8) bool {
	for f := k.gen.restrFOf(kind); f != 0; f = k.t.Filters[f].Or {
		if k.t.Filters[f].Special&kop.SpmActivated != 0 {
			return true
		}
	}
	return false
}

// restrNonSpellMark: restriction batch kind kind is a resolving DB$ Mana's
// CantCastNonArtifactSpells (kop.SpmNonSpell): its spell clauses name the
// artifact spells it may pay and it admits every payment that is no spell.
func (s *State) restrNonSpellMark(k *prep, kind uint8) bool {
	for f := k.gen.restrFOf(kind); f != 0; f = k.t.Filters[f].Or {
		if k.t.Filters[f].Special&kop.SpmNonSpell != 0 {
			return true
		}
	}
	return false
}

// restrSpellMatch: card c, cast as a spell, matches the spell restriction f
// of the source at sl.
func (s *State) restrSpellMatch(k *prep, p uint8, sl Slot, f kop.FilterID, c CardID, og restrOrigin) bool {
	for ; f != 0; f = k.t.Filters[f].Or {
		fl := k.t.Filters[f]
		if fl.Special != 0 {
			continue // a Static.* alternative: only a special action's mana batch may spend it; the SpmActivated marker is refused here on purpose
		}
		fl.Zone = kop.ZoneNone // the spell is matched before it moves to the stack
		chosen := fl.Flags2&kop.F2ChosenType != 0
		fl.Flags2 &^= kop.F2ChosenType
		if !s.restrFilterMatch(k, &fl, c, p, og) {
			continue
		}
		if !chosen || s.restrChoseHas(k, sl, c) {
			return true
		}
	}
	return false
}

// restrChoseHas: card c has the creature type the source at sl chose.
func (s *State) restrChoseHas(k *prep, sl Slot, c CardID) bool {
	ch, ok := s.chosenTypeSub(sl)
	if !ok {
		return false
	}
	cd := &k.t.Cards[c]
	return int(ch) < len(k.t.Subtypes) && cd.Subtypes.Has(int(ch)) || cd.AllCreatureTypes
}

// restrActMatch: the activated ability d describes has a source matching
// the activated restriction f of the mana source at sl. A source that is no
// permanent (an unearth from the graveyard, a cycling from the hand) matches
// only a zone-free alternative (kop.ZoneAny): a ZoneNone one is kgen's
// inZoneBattlefield (gorge restrictValidTermMatches' needsBattlefield, CR
// 106.6). d.permSrc names a source the payment's own cost moved (Parcel Myr
// sacrificed by its {2}: the payment is still the battlefield activation
// announced), so the battlefield-only alternative matches it by card.
func (s *State) restrActMatch(k *prep, p uint8, sl Slot, f kop.FilterID, d *payDesc) bool {
	if d.src != NoSlot {
		return s.matchPerm(k, f, d.src, p, sl)
	}
	for ; f != 0; f = k.t.Filters[f].Or {
		fl := k.t.Filters[f]
		if fl.Special != 0 {
			continue // a Static.* alternative: never an activated ability
		}
		if fl.Zone == kop.ZoneNone && !d.permSrc {
			continue // a battlefield-only alternative
		}
		fl.Zone = kop.ZoneNone
		chosen := fl.Flags2&kop.F2ChosenType != 0
		fl.Flags2 &^= kop.F2ChosenType
		if s.matchCardOne(k, &fl, d.card, p, p, NoObj) && (!chosen || s.restrChoseHas(k, sl, d.card)) {
			return true
		}
	}
	return false
}

// restrUsable: the permanent at sl can be tapped for mana now (its own
// mana ability aside: canTapForManaPC).
func (s *State) restrUsable(k *prep, sl Slot) bool {
	pm := &s.perms[sl]
	return pm.flags&pfTapped == 0 && pm.ovr.flags&(ovLoseAll|ovLoseAllEOT) == 0 &&
		!(s.activationSick(k, sl)) && !s.genLost(k, sl) &&
		!(k.gen.anyCantAct && s.actForbidden(k, sl, true)) // a CantBeActivated lock (cast_cantactivate.go)
}

// restrView is the planner's view of the restricted ability of the source
// at sl for payment d (nil: none, or d may not spend it): own is the
// source's view of its census ability. kind is the record's, ab the
// ability. A widened source whose restricted ability d may not spend
// (widen: true, v nil) is still a unit of its census ability, but ranks
// as the source it is: gorge's Alt.Flex and Alt.Colours describe the
// SOURCE over every normal alternative, withheld or not (pay/planalts.go).
func (s *State) restrView(k *prep, p uint8, sl Slot, own *pcard, d *payDesc) (v *pcard, kind uint8, ab *kop.Ability) {
	v, kind, ab, _, _ = s.restrViewW(k, p, sl, own, d)
	return v, kind, ab
}

// restrViewW is restrView, also reporting the colours a widened source's
// unit ranks over when d may not spend the restricted ability (dmask) and the
// index of the admitting record's ability (abi: -1 with no view), which a card
// of several restricted abilities cannot recover from its first record.
func (s *State) restrViewW(k *prep, p uint8, sl Slot, own *pcard, d *payDesc) (v *pcard, kind uint8, ab *kop.Ability, dmask uint8, abi int8) {
	g := k.gen
	c := s.cardAt(sl)
	// a card may hold several restricted abilities (Steelswarm Operator):
	// the first whose half admits the payment is the source's unit. A
	// widened record the payment may not spend still ranks as the source it
	// is (dmask), so it is remembered when no record admits -- unless the
	// record is a fee ability: that ability is deferred from gorge's census
	// (PaymentPlanTapOnlyCost), so planalts never counts its colours in
	// Alt.Flex/Alt.Colours, and the source ranks as its census unit alone
	// (Great Hall of the Citadel's {1}, {T} beside its {T}: Add {C}).
	for i := range g.rs.recs {
		rec := &g.rs.recs[i]
		if rec.card != c {
			continue
		}
		a := &k.t.Cards[c].Abilities[rec.ab]
		if a.Trig.Cond != 0 && !s.condEval(k, a.Trig.Cond, evalCtx{src: s.perms[sl].obj, srcSl: sl, ctrl: s.perms[sl].ctrl}) {
			// a gated restricted ability (Shrine of the Forsaken Gods'
			// "Activate only if you control seven or more lands") is absent
			// while its gate is off, as gorge's census drops it
			// (pay.ManaActivationGateHolds; CR 602.5b)
			continue
		}
		switch rec.kind {
		case rkWiden:
			if own.manaAb < 0 || !s.canTapForManaPC(k, sl, own) {
				continue
			}
			if s.genLost(k, sl) {
				// CR 613.1h: the permanent lost all abilities, its printed
				// restricted one with them; the census unit that survived the
				// loss (a granted ability, Honest Work's "{T}: Add {C}" on the
				// enchanted land) is not widened by it
				continue
			}
			if k.gen.landSet && s.landSetLost(k, sl) {
				// CR 305.7: a land whose types a setter made basic lost its
				// rules-text abilities, the restricted one with the census
				// one (own is the intrinsic view, manaAb naming no ability)
				continue
			}
			if !s.restrSrcAdmits(k, p, sl, a, d) {
				if v := &g.rs.views[rec.view]; (v.restrFee == 0 && v.restrFeeCol == 0) && dmask == 0 {
					dmask = srcMask(v)
				}
				continue
			}
		default:
			if !s.restrUsable(k, sl) || !s.restrSrcAdmits(k, p, sl, a, d) {
				continue
			}
			if !s.restrLifePayable(k, p, rec) {
				continue // CR 119.4: gorge withholds a last-resort unit whose life reaches the payer's
			}
		}
		view := rec.view
		if rec.kind == rkDyn {
			n := s.dynManaN(k, a, sl)
			if n <= 0 {
				continue
			}
			view += int32(min(n, maxDynMana))
		}
		return &g.rs.views[view], rec.kind, a, 0, rec.ab
	}
	return nil, 0, nil, dmask, -1
}

// restrOnlyUsable: the source at sl has no census mana ability and a
// restricted one payment d may spend (a planner unit of its own).
func (s *State) restrOnlyUsable(k *prep, p uint8, sl Slot, d *payDesc) bool {
	c := s.cardAt(sl)
	if k.gen.flags[c]&gfRestrSrc == 0 || k.cards[c].manaAb >= 0 {
		return false
	}
	v, _, _ := s.restrView(k, p, sl, &k.cards[c], d)
	return v != nil
}

// restrSrcAffords: av, with the restricted sources payment d may spend
// counted, pays cost plus extra generic. skip is a source the payment's own
// {T} taps. Every caller asks only when av alone does not pay, so a
// payment no restricted source of the table can widen enough is false
// without the walk (restrSrcNone).
func (s *State) restrSrcAffords(k *prep, p uint8, d payDesc, cost *kop.ManaCost, av *avail, skip Slot, extra int) bool {
	if restrSrcNone(k.gen.rs, &d, cost, av, extra) {
		return false
	}
	t, multi, nm := s.restrSrcAvailD(k, p, d, av, skip, false, cost, extra)
	if t.affordsMulti(cost, extra, multi[:nm]) {
		return true
	}
	if s.deferLive(k) && s.g.availX&(availWalk|availHyp) == 0 {
		// Only a Taps-deferred restricted source pays it (Hydraulic Helper's
		// artifact-spells {U} funding Super Suit's equip, Steelswarm Operator
		// under Cryoshatter): gorge's census leaves the source out and its
		// prefix search pays the play by tapping the source first, its
		// watcher's trigger stacked beneath and resolved before even a
		// sorcery-speed play (CR 601.2g, 602.5d; the script route models the
		// one-fixed-colour shape, mana_tapsdefer.go restrTapsGap). A source
		// with a choice between restricted abilities (Steelswarm Operator's
		// activation-only {U}{U}) the route models no ability choice of:
		// an instant-speed play still stalls (the declared limit), and so does
		// a sorcery-speed activation (Meltstrider's Gear's equip {5}, which
		// gorge offers: its prefix search taps the source first); only a
		// sorcery-speed cast keeps the old behaviour and is not offered.
		if t, multi, nm = s.restrSrcAvailD(k, p, d, av, skip, true, cost, extra); t.affordsMulti(cost, extra, multi[:nm]) &&
			!s.restrDeferScriptable(k, p, skip) && (d.instant || d.class == pdAct) {
			s.capFull(StallRestrDefer)
		}
	}
	return false
}

// restrDeferScriptable: every restricted source gorge's planner defers
// (restrSrcAvailD's withDeferred arm newly counts) is one the script route
// funds -- a member of scriptTapsDefer's mask, the single-restricted-ability
// Taps-deferred shape -- so restrSrcAffords need not stall the payment. A
// deferred source that cannot be activated now (tapped, summoning-sick,
// locked) funds nothing and is no reason to stall.
func (s *State) restrDeferScriptable(k *prep, p uint8, skip Slot) bool {
	var mask slotMask
	have := false
	for m := s.ctrlM[p]; m.any(); m = m.rest() {
		sl := m.first()
		if sl == skip || k.gen.flags[s.cardAt(sl)]&gfRestrSrc == 0 || !s.planDeferred(k, p, sl) {
			continue
		}
		if !have {
			mask, have = s.scriptTapsDefer(k, p), true
		}
		if !mask.has(sl) && s.tapsGapActivatable(k, sl) {
			return false
		}
	}
	return true
}

// restrSrcNone: no restricted source of the table can make av pay cost
// plus extra for d. PRECONDITION (unchecked, for speed): av alone does not
// pay cost plus extra -- the class shortcut answers "no help", not "cannot
// pay", so a caller holding an av that may pay must test av.affords first.
// Each restrSrcAffords call site says so where it is reached: a non-spell payment on a table whose restrictions all
// name spells (restrSrcAdmits never admits it), or a widen-only table (the
// sources' units are already av's, their colours widened: the mana total
// stays av's) short of the cost's mana total.
func restrSrcNone(rs *restrData, d *payDesc, cost *kop.ManaCost, av *avail, extra int) bool {
	if d.class != pdSpell && d.class != pdSpecial && !rs.nonSpell && DebugRestrictedSource != 1 {
		return true
	}
	if rs.ext || av.pain.on {
		return false
	}
	tot := int(cost.Generic) + extra
	for _, n := range cost.Pips {
		tot += int(n)
	}
	return tot > av.total
}

// restrSrcAvail is a copy of av with the restricted sources payment d may
// spend counted: a widened source's own unit becomes a unit of the widened
// colours; an evaluated amount (Helga) is returned apart (multi[:nm]): that
// many mana of one colour.
func (s *State) restrSrcAvail(k *prep, p uint8, d payDesc, av *avail, skip Slot, cost *kop.ManaCost, extra int) (t avail, multi [2]dynUnit, nm int) {
	return s.restrSrcAvailD(k, p, d, av, skip, false, cost, extra)
}

// restrSrcAvailD is restrSrcAvail; withDeferred counts the Taps-deferred
// sources too. Without it they follow availFor's census gate: gorge's census
// never lists a source whose tap fires an unvetted Taps watcher
// (mana_tapsdefer.go), restricted or not, so its restricted mana funds no
// planned payment; the potential walks still count it. cost and extra are the
// payment a fee unit's fee is charged against (restrFeeCharge; a nil cost
// charges the one deterministic assignment, a supply bound's read).
func (s *State) restrSrcAvailD(k *prep, p uint8, d payDesc, av *avail, skip Slot, withDeferred bool, cost *kop.ManaCost, extra int) (t avail, multi [2]dynUnit, nm int) {
	t = *av
	deferSkip := !withDeferred && s.deferLive(k) && s.g.availX&(availWalk|availHyp) == 0
	lifeUsed := 0 // the life the restricted life units counted so far pay
	feeUnits := s.restrFeeUnitsPriced(k, d, cost)
	for pass := 0; pass < 2; pass++ {
		if pass == 1 && !feeUnits {
			break
		}
		if pass == 1 {
			// the fee units go last, ascending by their fee (gorge's window
			// prices the fee-free units first, a stable order within each
			// class, pay planshape.go UnlessManaReachable; CR 605.3b), each
			// fee charged from the mana already counted
			gapLeft := 0 // the combo fee units' census {C} (restrComboGapTake)
			var order [8]struct {
				sl  Slot
				fee int
			}
			n := 0
			for m := s.ctrlM[p]; m.any(); m = m.rest() {
				sl := m.first()
				if sl == skip || k.gen.flags[s.cardAt(sl)]&gfRestrSrc == 0 {
					continue
				}
				if deferSkip && s.planDeferred(k, p, sl) && !s.blgIntrinsicUnit(k, sl) {
					continue
				}
				own := s.manaPCGen(k, sl)
				v, _, _ := s.restrView(k, p, sl, own, &d)
				if v != nil && v.restrPair != 0 {
					v = &k.gen.rs.views[v.restrPair-1] // the pair sorts by its fee alternative's fee (gorge's unitMaxFee)
				}
				if v == nil || restrFeeEmpty(v) {
					continue
				}
				fv := int(v.restrFee) + int(v.restrFeeN)
				if restrComboWide(v) {
					gapLeft++
				}
				if n == len(order) {
					s.capFull(StallRestrSrc)
					return t, multi, nm
				}
				j := n
				for ; j > 0 && order[j-1].fee > fv; j-- {
					order[j] = order[j-1]
				}
				order[j].sl, order[j].fee = sl, fv
				n++
			}
			// The fee the search can fund: the census's funding (census.fees),
			// spent once per fee the floating pool does not already cover
			// (mana_restrictedfeefund.go). A cleared paid list funds nothing.
			fund, wiped := s.restrFeeFund(k, p)
			poolLeft := s.restrFeePool(p) // each fee takes its part of the pool, the next sees the rest
			var feeFund *avail            // the fee sources' plain funding (restrFeeFundAvail), lazily built
			// A distinct pair's source taps once, for the pair or for its census
			// {C}, and its fee is paid from unrestricted mana, never from a
			// pair's restricted units (CR 106.6; gorge's activation fees read the
			// real pool minus the restricted batches, cast_window.go
			// castWindowReachableAfter). The pairs are therefore priced together
			// after every other unit: the most k of them whose k census units
			// leave the bound and whose k fees the rest of the bound pays
			// (distPairs).
			var dist [maxDistPairs]struct {
				sl  Slot
				own *pcard
				fc  kop.ManaCost
			}
			nd := 0
			plain := *av // the mana a fee may be paid from: none of the restricted units (restrFeeChargePlain)
			for i := 0; i < n; i++ {
				sl := order[i].sl
				own := s.manaPCGen(k, sl)
				v, kind, vab := s.restrView(k, p, sl, own, &d)
				if v == nil {
					continue
				}
				if v.restrPair != 0 {
					s.restrFeePairAdd(k, p, &d, sl, own, v, &t, &plain, &multi, &nm, &lifeUsed, cost, extra, &fund, wiped, &poolLeft)
					continue
				}
				fc := restrFeeCost(v)
				pool := min(poolLeft, fc.MV())
				if rest := restrComboGapTake(v, &gapLeft, fc.MV()-pool); rest > 0 {
					if !s.restrFeeCastFunded(k, p, d, own, v, kind, sl, &feeFund, deferSkip, fc, cost, extra) {
						// the prefix search taps covered sources for the
						// rest, at most the census's funding of them
						if wiped != 0 || fund < rest {
							continue // the census stands: no paid entry funds the fee
						}
						fund -= rest
					}
				}
				poolLeft -= pool
				if kop.RestrDistinctPair(vab) {
					if nd == len(dist) {
						s.capFull(StallRestrSrc)
						return t, multi, nm
					}
					dist[nd].sl, dist[nd].own, dist[nd].fc = sl, own, fc
					nd++
					continue
				}
				s.restrFeeUnitAdd(k, p, &d, sl, own, v, kind, &t, &plain, &multi, &nm, &lifeUsed, cost, extra)
			}
			// gorge's prefix search pays a distinct pair's fee from the floating
			// pool or from the plain {T}: Add {C} of another distinct-pair source
			// (a source the census lists as a gap activates its own plain ability
			// before the fee gap, and its covered funding is none: the pair gap's
			// fee is not in the census's funding, potential_plan.go
			// paymentPlanCensusOf), never from another source's coloured mana.
			for kk := nd; kk > 0; kk-- {
				b := t
				ok := true
				for i := 0; i < kk; i++ {
					b.remove(s.srcMaskAt(dist[i].own, dist[i].sl), dist[i].own.manaN)
				}
				poolLeft, other := s.restrFeePool(p), nd-kk
				// the pair sources not tapped for their pair tap for their plain
				// {T}: Add {C}, the mana gorge's prefix search funds a fee with
				b.addUnits(uint8(1)<<kop.C, uint8(other))
				for i := 0; i < kk && ok; i++ {
					fee := dist[i].fc.MV()
					if dist[i].fc.Pips != [kop.NumManaKinds]uint8{} {
						ok = false
						break
					}
					fromPool := min(poolLeft, fee)
					poolLeft -= fromPool
					if fromPool > 0 {
						ok = b.restrFeeCharge(kop.ManaCost{Generic: uint8(fromPool)}, cost, extra)
					}
					if rest := fee - fromPool; ok && rest > 0 {
						ok = rest <= other && b.removeWide(uint8(1)<<kop.C, uint16(rest))
						other -= rest
					}
				}
				if ok {
					b.addUnits(uint8(kop.ColAny), uint8(2*kk))
					b.nDist += uint8(kk)
					t = b
					break
				}
			}
			break
		}
		for m := s.ctrlM[p]; m.any(); m = m.rest() {
			sl := m.first()
			if sl == skip || k.gen.flags[s.cardAt(sl)]&gfRestrSrc == 0 {
				continue
			}
			// a granted basic land type's intrinsic unit is the deferred source's
			// exception (blgIntrinsicUnit): gorge's census lists it like any
			// printed source's (CR 305.6), so the restricted sources' walk counts
			// it beside the source's restricted abilities
			if deferSkip && s.planDeferred(k, p, sl) && !s.blgIntrinsicUnit(k, sl) {
				continue
			}
			own := s.manaPCGen(k, sl)
			v, kind, _ := s.restrView(k, p, sl, own, &d)
			if v == nil || !restrFeeEmpty(v) || feeUnits && v.restrPair != 0 {
				continue // a fee unit (or a free one's fee pair) is pass 1's, after the mana it may charge
			}
			s.restrSrcAddUnit(k, p, &d, sl, own, v, kind, &t, &multi, &nm, &lifeUsed, nil, 0)
		}
	}
	return t, multi, nm
}

// restrSrcAddUnit adds the restricted unit of the source at sl (view v, record
// kind kind) to t, the payment's bound: the arms of restrSrcAvailD's walk.
// cost and extra are the fee unit's charge target (restrFeeCharge); a nil cost
// charges the one deterministic assignment, a supply bound's read.
func (s *State) restrSrcAddUnit(k *prep, p uint8, d *payDesc, sl Slot, own *pcard, v *pcard, kind uint8, t *avail, multi *[2]dynUnit, nm *int, lifeUsed *int, cost *kop.ManaCost, extra int) {
	switch kind {
	case rkWiden:
		if d.noPair && v.wideChosen {
			return // the census alone: the pair is no unit of it
		}
		// one tap: the census alternative's mana is not floating while the
		// widened alternative is priced; a fee is charged from the mana
		// counted beside it (CR 605.3b), and a fee that cannot be paid leaves
		// the census alternative standing
		if !t.removeWide(s.srcMaskAt(own, sl), uint16(own.manaN)) && restrComboWide(v) {
			return // its census {C} already paid an earlier unit's fee: its one tap is spent
		}
		if !restrFeeEmpty(v) && !t.restrFeeCharge(restrFeeCost(v), cost, extra) {
			t.addUnits(s.srcMaskAt(own, sl), own.manaN)
			return
		}
		if v.wideN != 0 && DebugRestrictedSource != 4 {
			// the larger alternative holds everything the census one
			// makes (its colours include them), so the source counts as
			// wideN mana of one colour of its choosing
			mb := s.restrWideMask(v, sl)
			t.addUnits(mb, v.wideN)
			if !v.wideChosen && !restrComboWide(v) && v.wideCol == kop.ColAny {
				s.addOneColour(t, v.wideN) // a fixed colour is no free choice
			}
			return
		}
		t.addUnits(s.srcMaskAt(v, sl), v.manaN)
		t.addXv(v)
	case rkExt:
		if !restrFeeEmpty(v) && !t.restrFeeCharge(restrFeeCost(v), cost, extra) {
			return // the fee is not payable from the mana counted so far
		}
		if restrLifePair(own) {
			// one tap: the pair's life alternative replaces the census
			// ability's unit, it does not add another (gorge's one source,
			// both alternatives a unit of its own). Both make one mana here
			// (the pair arm takes the one-mana life shape), so the unit is
			// their colour union; the life charge is the restricted walk's.
			if !t.removeWide(s.srcMaskAt(own, sl), uint16(own.manaN)) { // its one tap replaces the census unit
				return // its census {C} already paid an earlier unit's fee: its one tap is spent
			}
			if restrLifeUnit(v) && !s.restrLifeCharge(k, p, t, int(v.restrLife), lifeUsed) {
				t.addUnits(s.srcMaskAt(own, sl), own.manaN) // no life left: the normal ability stands
				return
			}
			t.addUnits(s.srcMaskAt(own, sl)|s.srcMaskAt(v, sl), own.manaN)
			t.addXv(v)
			return
		}
		s.restrExtAdd(k, p, sl, v, t, lifeUsed)
	case rkDyn:
		if v.manaCol&kop.ColAny != kop.ColAny {
			// a fixed-colour amount (Vhal's {C}) is units of those colours,
			// not mana of one colour of the payment's choosing
			t.addUnits(s.srcMaskAt(v, sl), v.manaN)
			return
		}
		if *nm == len(multi) {
			s.capFull(StallRestrSrc)
			return
		}
		if oneColour(v.manaCol & (kop.ColAny | kop.ColC)) {
			// a fixed colour's evaluated amount ({C} beside a colour: Vhal,
			// Candlekeep Researcher's toughness of {C}) is that much mana of
			// that colour, with no payer's choice; gorge's census adds it as
			// units of the colour and the plan's unit is srcMaskAt's mask
			// (mana.go's rkDyn arm), so the offer walk must not hand it to
			// affordsMulti's any-colour choice
			t.addUnits(uint8(v.manaCol&(kop.ColAny|kop.ColC)), v.manaN)
			return
		}
		(*multi)[*nm] = dynUnit{n: v.manaN, cols: uint8(v.manaCol) & 0x3f}
		*nm++
	}
}

// restrExtAdd adds an rkExt unit's production to t once its fee is paid
// (restrSrcAddUnit's rkExt arm).
func (s *State) restrExtAdd(k *prep, p uint8, sl Slot, v *pcard, t *avail, lifeUsed *int) {
	if restrLifeUnit(v) && !s.restrLifeCharge(k, p, t, int(v.restrLife), lifeUsed) {
		return // its life and the plan's painful sources' reach the payer's
	}
	t.addUnits(s.srcMaskAt(v, sl), v.manaN)
	if v.manaOne {
		s.addOneColourMask(t, s.srcMaskAt(v, sl), v.manaN) // all of it is one colour (Shang-Chi)
	}
	t.addXv(v)
}

// restrFeeUnitAdd is restrSrcAddUnit for a fee unit of restrSrcAvailD's fee
// pass: an rkExt unit's fee is charged from plain, the unrestricted mana
// counted, never from a restricted unit counted before it (CR 106.6: one
// Hydro-Channeler's instant-and-sorcery {U} pays no other's {1} fee, nor one
// Orb of Dragonkind's Dragon mana another Orb's); t loses the same mana.
func (s *State) restrFeeUnitAdd(k *prep, p uint8, d *payDesc, sl Slot, own, v *pcard, kind uint8, t, plain *avail, multi *[2]dynUnit, nm, lifeUsed *int,
	cost *kop.ManaCost, extra int) {
	if kind != rkExt {
		s.restrSrcAddUnit(k, p, d, sl, own, v, kind, t, multi, nm, lifeUsed, cost, extra)
		return
	}
	if !t.restrFeeChargePlain(plain, restrFeeCost(v), cost, extra) {
		return // the fee is not payable from the unrestricted mana counted so far
	}
	s.restrExtAdd(k, p, sl, v, t, lifeUsed)
}

// restrActFiltAvail is av for a filter walk of the activation being built: the
// restricted sources its payment may spend (A-Base Camp's any colour for a
// Warrior's ability, CR 106.6) count as the units they make, beside the filter
// lands whose fee they can fund and whose coloured mana they can share a pip
// with (gorge's cast window prices a RestrictValid$ ability its payment admits
// like any other source, then walks the filters over what it made).
//
// A non-activation payment's restricted units are the payment's, not a
// filter's activation's (CR 106.6: an untapped Jasmine Dragon Tea Shop's
// Ally-only mana pays an Ally spell's pip, never the {1} of a filter land's
// mana ability). They are kept out of the walk's fees; the face the walk ends
// on reads them (faceReachSet's restrFaceAffordsD), so the spell's pip is
// still priced through them beside a fee the pool funds. A widened source's
// census unit is reserved with them: the source taps once, for the restricted
// alternative (restrView keeps a tapped source out, and an already-floated
// batch is av's through the pip ask's restrAvail).
//
//go:noinline
func (s *State) restrActFiltAvail(k *prep, p uint8, av *avail) avail {
	if !k.restrSrc {
		return *av
	}
	d := s.payDescNow(NoObj)
	if d.class == pdAct {
		t, _, _ := s.restrSrcAvail(k, p, d, av, d.src, nil, 0)
		return t
	}
	t := *av
	s.restrActFiltReserve(k, p, d, &t)
	return t
}

// restrActFiltReserve takes the census units of p's widened restricted sources
// out of t: payment d may spend their restricted alternative, which a filter
// walk's fees may not (CR 106.6), and the source's one tap is the restricted
// one. restrSrcAvail's rkWiden arm does the same before it adds the units.
func (s *State) restrActFiltReserve(k *prep, p uint8, d payDesc, t *avail) {
	if k.gen == nil {
		return
	}
	deferSkip := s.deferLive(k) && s.g.availX&(availWalk|availHyp) == 0
	for m := s.ctrlM[p]; m.any(); m = m.rest() {
		sl := m.first()
		if k.gen.flags[s.cardAt(sl)]&gfRestrSrc == 0 {
			continue
		}
		if deferSkip && s.planDeferred(k, p, sl) {
			continue
		}
		own := s.manaPCGen(k, sl)
		v, kind, _ := s.restrView(k, p, sl, own, &d)
		if v == nil || kind != rkWiden || d.noPair && v.wideChosen {
			continue
		}
		t.remove(s.srcMaskAt(own, sl), own.manaN)
	}
}

// restrWideMask is the colour mask of a widened source's larger alternative:
// wideCol, or for a chosen-colour one the permanent's chosen colour (and the
// ability's printed one) at sl (Sunken Citadel).
func (s *State) restrWideMask(v *pcard, sl Slot) uint8 {
	if v.wideChosen {
		return s.srcMaskAt(v, sl)
	}
	return uint8(v.wideCol)
}

// addXv adds an all-at-once source's fixed rest (pcard.manaXv) to a: a
// restricted ManaEach ability's extra colours are restricted too (Tin Street
// Gossip's {R}{G}).
func (a *avail) addXv(v *pcard) {
	for c, n := range v.manaXv {
		if n > 0 {
			a.addUnits(1<<c, n)
		}
	}
}

// dynUnit is one evaluated-amount restricted source's unit (rkDyn): n mana
// of one colour of cols (the ability's own colours: Helga's any colour, Vhal,
// Candlekeep Researcher's {C} alone).
type dynUnit struct{ n, cols uint8 }

// affordsMulti: a, with each of ns a unit of that many mana of one colour
// (any of W U B R G), pays cost plus extra generic.
func (a avail) affordsMulti(cost *kop.ManaCost, extra int, ns []dynUnit) bool {
	if len(ns) == 0 {
		return a.affords(cost, pipMaskOf(cost), extra)
	}
	for c := 0; c < kop.NumManaKinds; c++ {
		if ns[0].cols&(1<<c) == 0 {
			continue
		}
		b := a
		b.addUnits(1<<c, ns[0].n)
		if b.affordsMulti(cost, extra, ns[1:]) {
			return true
		}
	}
	return false
}

// restrFallback: the hand cast of card c for p, which av does not pay,
// still pays through p's restricted mana (State.rb) or the restricted sources
// its spell payment may spend.
//
//go:noinline
func (s *State) restrFallback(k *prep, p uint8, c CardID, og restrOrigin, cost *kop.ManaCost, av *avail) bool {
	if s.rbAny(p) {
		// the pool beside the restricted sources (gorge AvailableFor holds both)
		t := *av
		if s.restrAvail(k, p, c, og, &t) {
			if t.affords(cost, pipMaskOf(cost), 0) {
				return true
			}
			av = &t
		}
	}
	// restrSrcNone precondition: every caller tests !av.affords first.
	return k.restrSrc && s.restrSrcAffords(k, p, payDesc{class: pdSpell, card: c, src: NoSlot, og: og, instant: k.cards[c].instant || s.castFlash(k, p, c)}, cost, av, NoSlot, 0)
}

// payRiderRestr is payRider on a table with restricted planner sources: a
// restricted evaluated amount (Helga) the plan taps floats restricted
// (State.rb), the payment spends it before the ordinary mana of its colour
// (gorge emitRestrictedManaSpend carves the matching batches first) and
// what it leaves stays restricted (gorge's RestrictedMana).
//
//go:noinline
func (s *State) payRiderRestr(k *prep, p uint8, cost *kop.ManaCost, x int, exclude Obj, anyColor bool) {
	// an activation spends the floating restricted mana it may (CR 106.6,
	// Eclipsed Realms' {G} for the chosen type's abilities) before the plan
	// taps for the rest
	if d := s.payDescNow(exclude); d.class == pdAct {
		if m := s.restrFloatActMask(k, p, &d); m != 0 {
			s.payRestrX(k, p, m, cost, x, exclude, anyColor)
			return
		}
	}
	sv := s.rb[SeatIx(p)]
	var pk planner
	s.tapForPK(k, p, cost, x, exclude, false, anyColor, &pk)
	if !pk.rbOn && !pk.rdynOn {
		s.payFromPoolRider(k, p, cost, x, anyColor)
		return
	}
	pl := &s.pl[p]
	var tk [maxRB][kop.NumManaKinds]uint8
	ord := pl.pool
	s.rbTakeNew(p, &sv, &tk)
	pre := pl.pool
	s.payFromPoolRider(k, p, cost, x, anyColor)
	s.rbSettle(p, &tk, &ord, &pre, pk.rbOn && s.rbTyped(p))
}

// filtRestrMask: the colours of the restricted ability of the source at sl
// a script's funding step may activate now (0: none; an all-at-once
// ability's lowest colour alone, its one answer). A widened source
// needs its census ability usable too (gorge lists the source's activation
// once; the ask offers both abilities).
func (s *State) filtRestrMask(k *prep, sl Slot) uint8 {
	c := s.cardAt(sl)
	if k.gen.flags[c]&gfRestrSrc == 0 {
		return 0
	}
	rec := k.gen.restrRecOf(c)
	if rec == nil || !s.restrUsable(k, sl) {
		return 0
	}
	ab := &k.t.Cards[c].Abilities[rec.ab]
	if rec.kind == rkDyn && s.dynManaN(k, ab, sl) <= 0 {
		return 0
	}
	m := uint8(ab.ManaColors) & 0x3f
	if ab.ManaEach {
		// an all-at-once ability (Troyan's {G}{U}) is one activation with no
		// colour ask in gorge, and floatRestrAb floats every colour: a single
		// answer, so the search charges and branches as gorge does (CR 106.1)
		m &= -m
	}
	return m
}

// filtRestrOtherAdmits: the restricted ability filtRestrMask reads at sl may pay
// a non-spell, non-activation payment (a Powerstone's {C}, CR 106.6). An unless
// or ward census pay search (filtSearch.census) funds a filter's {1} fee only
// from sources gorge's unlessWindowUnits lists, and that census keeps a
// restricted source out unless its restriction admits pay.PurposeOther: an
// "activate an ability or cast an artifact spell" {C} (Automated Artificer)
// funds no Shadowblood Ridge fee beside a Rhystic Study's {1}, so gorge offers
// decline only there.
func (s *State) filtRestrOtherAdmits(k *prep, p uint8, sl Slot) bool {
	c := s.cardAt(sl)
	rec := k.gen.restrRecOf(c)
	if rec == nil {
		return false
	}
	return s.restrSrcAdmits(k, p, sl, &k.t.Cards[c].Abilities[rec.ab], &payDesc{class: pdOther, src: NoSlot})
}

// filtRestrDo plays the restricted answer st: the source's restricted mana
// floats (State.rb).
func (s *State) filtRestrDo(k *prep, p uint8, st filtStep) {
	c := s.cardAt(st.sl)
	rec := k.gen.restrRecOf(c)
	ab := &k.t.Cards[c].Abilities[rec.ab]
	n := max(ab.ManaN, 1)
	if rec.kind == rkDyn {
		// an evaluated amount (Vhal's toughness of {C}) floats whole (CR 106.4)
		n = uint8(min(s.dynManaN(k, ab, st.sl), maxDynMana))
	}
	if !s.floatRestrAb(k, p, st.sl, ab, int(st.ans), n) {
		s.capFull(StallRestrSrc) // every batch is taken: never a silent spill
	}
}

// filtDeadEnd: the script fs found leaves a play the walk no longer lists: the
// planner reads the pool through the restriction (pay.PlanPool), so the oracle
// plays the script only when the play stays offered once it has run (gorge.go
// scriptCompletes).
func (s *State) filtDeadEnd(k *prep, p uint8, a Action, fs *filtSearch) bool {
	restr, passed, sp0 := false, false, s.sp
	for i := 0; i < fs.n; i++ {
		restr = restr || fs.path[i].restr
		switch fs.path[i].other.kind {
		case otherAnswer, otherPass:
			passed = true
		}
	}
	t := s.fork()
	defer s.unfork()
	t.g.noGrant = a.Kind() == AkActivate // the activation's granted mana is the grant search's
	t.g.fbProbe = s.fbProbeRoot(k, p, a)
	t.filtPlay(k, p, fs.path[:fs.n])
	if !passed {
		passed = t.npend != 0 || t.sp != sp0 // a step the search settled through (try's npend grew)
	}
	if passed {
		// The search found the play at the node its settle reached: after the
		// replay's last pass or answer (the Pizza's sacrifice triggering Super
		// Shredder's leaves-the-battlefield counter) the position is answered
		// with the trigger still on the stack, where the sorcery gate drops
		// the play. Settle to p's next decision, as the replay of every other
		// search's path does (tapXPlay's trailing tapXNext, grantApply's).
		var settled Decision
		if !t.tapXNext(p, &settled) {
			// the replay cannot settle: the play is not offered. A stall the
			// replay latched is the reason (its next stepGen ends the game):
			// declare it, not a dropped offer (the caller's drop is final,
			// filtScript's apply=false callers)
			if st := t.g.stalled; st != 0 {
				s.capFull(st)
			}
			return true
		}
	}
	var d Decision
	if !restr {
		t.restrOptions(k, &d, p)
		if !hasOption(&d, a) { // priced by mana alone, its own source tapped by the script
			if st := t.g.stalled; st != 0 {
				s.capFull(st) // (as above: the replay's stall, not a plain refusal)
			}
			return true
		}
		return false
	}
	if !t.scriptCompletes(k, p, a) {
		if st := t.g.stalled; st != 0 {
			s.capFull(st) // (as above: the replay's stall, not a plain refusal)
		}
		return true
	}
	return false
}

// slotNoneUnkicked: target slot t takes no object unless the spell was
// kicked (Tear Asunder's "if this spell was kicked, exile target nonland
// permanent instead", announced on cast): a kicked
// range with no unkicked bounds and a kicked minimum. The default of one
// object applies to every other slot with Min|Max == 0.
func slotNoneUnkicked(t *kop.TargetSpec) bool {
	return t.TFlags&kop.TgfKickedRange != 0 && t.Min|t.Max == 0 && t.MinKicked > 0
}

// castAffordsR: av pays the cast of card c at cost, or p's restricted
// mana floating (State.rb, a spell it admits sees it in its pool: restrAffords)
// or the restricted sources the cast may spend make it payable.
func (s *State) castAffordsR(k *prep, p uint8, c CardID, og restrOrigin, cost *kop.ManaCost, av *avail) bool {
	if av.affords(cost, pipMaskOf(cost), 0) {
		return true
	}
	if s.rbAny(SeatIx(p)) {
		t := *av
		if s.restrAvail(k, p, c, og, &t) {
			if t.affords(cost, pipMaskOf(cost), 0) {
				return true
			}
			av = &t
		}
	}
	// restrSrcNone precondition: restrSrcAffords runs only once av.affords failed (above).
	return k.restrSrc && s.restrSrcAffords(k, p, payDesc{class: pdSpell, card: c, src: NoSlot, og: og, instant: k.cards[c].instant || s.castFlash(k, p, c)}, cost, av, NoSlot, 0)
}

// restrFaceAffords: a hybrid pip's face r (plus extra generic) is payable once
// the restricted sources the payment being built may spend are counted (CR
// 106.6): gorge's cast window prices a RestrictValid$ ability its payment
// admits like any other, so the face's colour can come from it. av does not
// pay r alone (restrSrcNone's precondition).
//
//go:noinline
func (s *State) restrFaceAffords(k *prep, p uint8, r *kop.ManaCost, av *avail, extra int) bool {
	d := s.payDescNow(NoObj)
	skip := NoSlot
	if d.class == pdAct {
		skip = d.src
	}
	return s.restrSrcAffords(k, p, d, r, av, skip, extra)
}

// wideFaceAffords: a hybrid pip's face r (plus extra generic) is payable once
// the wide any-colour restricted sources the payment being built may spend are
// counted (CR 601.2b, 601.2g, 106.6): Flamebraider's two mana of any colours
// pay an Elemental's pip in either colour. gorge's offer gate reaches the
// face through the cast window, which activates such a source like any other;
// restrFaceAffords does not see it (its census mana is a gap, not a planner
// unit). av does not pay r alone.
//
//go:noinline
func (s *State) wideFaceAffords(k *prep, p uint8, r *kop.ManaCost, av *avail, extra int) bool {
	d := s.payDescNow(NoObj)
	skip := NoSlot
	if d.class == pdAct {
		skip = d.src
	}
	t := *av
	any := false
	for b := s.scriptWide(k, p); b.any(); b = b.rest() {
		sl := b.first()
		if sl == skip {
			continue
		}
		if s.restrSrcAdmits(k, p, sl, &k.t.Cards[s.cardAt(sl)].Abilities[k.gen.anyR(s.cardAt(sl))], &d) {
			t.addUnits(uint8(kop.ColAny), 2)
			any = true
		}
	}
	return any && t.affords(r, pipMaskOf(r), extra)
}

// restrSrcMaxX is the largest X the payment being built can announce with
// p's restricted sources it may spend counted (-1: none) -- the X ask's
// bound (cast.go bsX), av less the activation's own tapped source. A wide
// any-colour restricted source (Web Watch) is a scripted census gap, not an
// rk record, so it is counted here for the payment it admits (CR 106.6).
//
//go:noinline
func (s *State) restrSrcMaxX(k *prep, p uint8, cost *kop.ManaCost, av *avail) int {
	d := s.payDescNow(NoObj)
	skip := NoSlot
	if d.class == pdAct {
		skip = d.src
	}
	x := s.g.availX | availXFeeBound // the bound's census counts the fee units (availXFeeBound)
	s.g.availX = x
	t, multi, nm := s.restrSrcAvail(k, p, d, av, skip, cost, 0)
	s.g.availX ^= availXFeeBound
	s.wideSrcAvailAdd(k, p, &t, &d, skip)
	return t.maxXMulti(cost, pipMaskOf(cost), multi[:nm])
}

// wideSrcAvailAdd adds p's wide any-colour restricted sources (Web Watch's
// Combo Any x2, restrWideAnyMana) that may spend on payment d: each makes
// two mana of any combination of colours (CR 106.6, 601.2b), so the X bound
// reads it as two independent any-colour units.
func (s *State) wideSrcAvailAdd(k *prep, p uint8, a *avail, d *payDesc, skip Slot) {
	if k.gen == nil || !k.gen.anyMultiR {
		return
	}
	for b := s.scriptWide(k, p); b.any(); b = b.rest() {
		sl := b.first()
		if sl == skip {
			continue
		}
		ab := &k.t.Cards[s.cardAt(sl)].Abilities[k.gen.anyR(s.cardAt(sl))]
		if s.restrSrcAdmits(k, p, sl, ab, d) {
			a.addUnits(uint8(kop.ColAny), 2)
		}
	}
}

// maxXMulti is maxX with each of ns a unit of that many mana of one colour.
func (a avail) maxXMulti(cost *kop.ManaCost, pipMask uint8, ns []dynUnit) int {
	if len(ns) == 0 {
		return a.maxX(cost, pipMask)
	}
	best := -1
	for c := 0; c < kop.NumManaKinds; c++ {
		if ns[0].cols&(1<<c) == 0 {
			continue
		}
		b := a
		b.addUnits(1<<c, ns[0].n)
		best = max(best, b.maxXMulti(cost, pipMask, ns[1:]))
	}
	return best
}

// actRestrAffords: av, with the restricted sources an activation of the
// ability of the source at sl may spend counted, pays cost. skip is the
// source the activation's own {T} taps. who is the activation's activator:
// the permanent's controller on the ordinary walk, the paying player for an
// any-player ability (CR 602.2a). Callers ask only after av alone
// failed (legal.go abilityAffords): restrSrcNone's precondition.
//
//go:noinline
func (s *State) actRestrAffords(k *prep, sl Slot, a *kop.Ability, cost *kop.ManaCost, av *avail, skip Slot, who uint8) bool {
	p := who
	d := payDesc{class: pdAct, card: s.cardAt(sl), src: sl, instant: a.Cost.Flags&kop.CostSorcery == 0}
	if m := s.restrPoolAct(k, p, &d); m != 0 {
		// the floating restricted mana beside the restricted sources
		// (gorge AvailableFor holds both)
		t := *av
		s.restrAvailAdd(p, m, &t)
		if t.affords(cost, pipMaskOf(cost), 0) {
			return true
		}
		av = &t
	}
	return s.restrSrcAffords(k, p, d, cost, av, skip, 0)
}

// actPoolAffords: av, with p's floating restricted mana counted, pays the
// activated ability of the source at sl, which may spend it.
//
//go:noinline
func (s *State) actPoolAffords(k *prep, sl Slot, cost *kop.ManaCost, av *avail) bool {
	p := s.perms[sl].ctrl
	d := payDesc{class: pdAct, card: s.cardAt(sl), src: sl}
	return s.actPoolAffordsDesc(k, p, cost, d, av)
}

// actPoolAffordsDesc: av, with the floating restricted batches d admits
// counted, pays cost: the same test for an activation whose source is not on
// the battlefield (a graveyard card, src NoSlot), CR 106.6.
//
//go:noinline
func (s *State) actPoolAffordsDesc(k *prep, p uint8, cost *kop.ManaCost, d payDesc, av *avail) bool {
	m := s.restrPoolAct(k, p, &d)
	if m == 0 {
		return false
	}
	t := *av
	s.restrAvailAdd(p, m, &t)
	return t.affords(cost, pipMaskOf(cost), 0)
}

// poolPaysAct reports whether p's floating pool alone pays cost for the
// activation d describes: gorge prices an {X} activation against the pool it
// would spend (AvailableFor), the restricted batches the activation may spend
// (CR 106.6) included. Cold, out of line.
//
//go:noinline
func (s *State) poolPaysAct(k *prep, p uint8, cost *kop.ManaCost, d payDesc) bool {
	if s.poolPays(p, cost) {
		return true
	}
	m := uint8(0)
	if s.rbAny(p) {
		m = s.restrPoolAct(k, SeatIx(p), &d)
	}
	if m == 0 {
		return false
	}
	var av avail
	for c := 0; c < kop.NumManaKinds; c++ {
		if n := s.pl[SeatIx(p)].pool[c]; n > 0 {
			av.addUnits(1<<c, n)
		}
	}
	s.restrAvailAdd(SeatIx(p), m, &av)
	return av.affords(cost, pipMaskOf(cost), 0)
}

// Restricted sources whose alternatives make different amounts (gorge
// pay/planalts.go appendUnitAlternatives): a source with a census ability
// of one mana and a restricted Produced$ Any ability of a literal amount
// above one (Intrepid Stablemaster: {G}, or two mana of one colour that only
// a Mount or Vehicle spell may spend) is one unit whose alternatives are the
// census one and one of the larger amount per colour. A payment that admits
// the restriction plans it as a pair of unit types sharing the source (the
// painland's pair of mana_pain.go): the census alternative and the larger
// one, which ranks as the source it is (flexibility and colours over every
// alternative) and whose taps float restricted, so the plan's surplus (rank
// key 4) is restricted mana left over (CR 106.6; a payment spends the
// restricted mana of a colour before the ordinary one, gorge
// emitRestrictedManaSpend). The witness hands a class's chosen units the
// census alternative first (pay.CompareSteps: ability index).

// restrPairUnit registers the widened source sl (view v, whose wideN is
// set) at pcs index i as a pair of unit types. It reports whether it
// handled the source (a source the planner has no room for stalls loud).
// restricted is false for a gated pair (Whisperer of the Wilds, mana_gate.go),
// whose larger alternative makes ordinary mana: the same unit, no restricted
// float.
//
// recAb is the restricted ability whose view v is (restrViewW's abi); negative
// (a gated pair) looks the card's record up.
//
//go:noinline
func (s *State) restrPairUnit(k *prep, sl Slot, v *pcard, pk *planner, i int, restricted bool, recAb int8) bool {
	own := s.manaPCGen(k, sl)
	ma, na := s.srcMaskAt(own, sl), own.manaN
	mb, nb := s.restrWideMask(v, sl), v.wideN
	// a distinct pair (Interplanar Beacon): the restricted alternative makes two
	// mana of different colours beside the census {C}, which its mask does not hold
	dist := recAb >= 0 && kop.RestrDistinctPair(&k.t.Cards[s.cardAt(sl)].Abilities[recAb])
	if ma&^mb != 0 && !dist && !restrComboWide(v) || own.manaAb < 0 || restricted && DebugRestrictedSource == 4 {
		return false // not the shape kgen lowers: the ordinary widened unit
	}
	cr := s.isCreature(k, sl)
	dmk := srcMask(v) // the colours both alternatives rank over
	if v.wideChosen {
		// both alternatives make the permanent's chosen colour (and any
		// printed one), read at this slot: the pair type ranks over it
		dmk = mb
	}
	if restrComboWide(v) {
		// gorge's census ranks the source by its TierNormal alternatives
		// only (pay planalts.go Alt.Colours): a {C} source
		dmk = ma
	}
	var xv [kop.NumManaKinds]uint8
	var xm, xt uint8
	if k.gen != nil && k.gen.anyTapExtra {
		xv = s.srcExtra(k, sl, own) // the same fixed extra on either alternative
		for c, n := range xv {
			if n > 0 {
				xm |= 1 << c
				xt += n
			}
		}
	}
	ta, tb := -1, -1
	fee, feeCol, feeN := v.restrFee, v.restrFeeCol, v.restrFeeN
	for t := 0; t < pk.nt && ta < 0; t++ {
		a := &pk.types[t]
		if a.pair == 0 || a.alt || a.rb || a.pain != 0 || a.mask != ma || a.n != na || a.dmask != dmk || a.creat != cr || a.xv != xv {
			continue
		}
		if b := &pk.types[a.pair-1]; b.rb == restricted && b.mask == mb && b.n == nb && b.dist == dist &&
			b.fee == fee && b.feeCol == feeCol && b.feeN == feeN {
			ta, tb = t, int(a.pair)-1
		}
	}
	if ta < 0 {
		if pk.nt+2 > maxTypes || pk.nu >= maxUnits {
			s.capFull(StallRestrSrc)
			return true
		}
		fl := uint8(bits.OnesCount8(dmk | xm))
		ta, tb = pk.nt, pk.nt+1
		pk.nt += 2
		pk.types[ta] = utype{mask: ma, dmask: dmk, n: na, creat: cr, flex: fl, pair: uint8(tb) + 1, xv: xv, xmask: xm, xt: xt}
		firr := uint8(0)
		if fee != 0 || feeCol != 0 {
			// the fee is an irreversible cost (key 1): the census alternative
			// ranks over the fee one when both pay
			firr = uint8(min(int(fee)+int(feeN)+1, 255))
		}
		pk.types[tb] = utype{mask: mb, dmask: dmk, n: nb, creat: cr, flex: fl, pair: uint8(ta) + 1, alt: true, rb: restricted, dist: dist, xv: xv, xmask: xm, xt: xt,
			fee: fee, feeCol: feeCol, feeN: feeN, irr: firr}
		if fee != 0 || feeCol != 0 {
			pk.anyFee, pk.maxFee = true, max(pk.maxFee, int(fee)+int(feeN))
		}
		pk.maxXt = pk.maxXt || xt != 0
		pk.maxN = max(pk.maxN, int(max(na, nb))+int(xt))
		pk.pairs = true
	}
	pk.types[ta].avail++
	pk.types[tb].avail++
	pk.units[pk.nu] = sl
	pk.rankUnit(s, i, sl)
	pk.utyp[pk.nu] = uint8(ta)
	pk.rkind[pk.nu] = 0
	pk.rAb[pk.nu] = v.manaAb
	if recAb >= 0 {
		pk.rAb[pk.nu] = recAb // the pair's restricted alternative
	} else if k.gen.rs != nil {
		if rec := k.gen.restrRecOf(s.cardAt(sl)); rec != nil {
			pk.rAb[pk.nu] = rec.ab
		}
	}
	pk.nu++
	for c := 0; c < 5; c++ {
		if (dmk|xm)&(1<<c) != 0 {
			pk.colSrc[c]++
		}
	}
	return true
}

// potentialRestrSeed seeds a potential payment pool with p's floating
// restricted mana a non-spell payment may spend (restrPoolNonSpell): gorge's
// potentialManaFor prices the pool pay.AvailableFor holds, whose PurposeOther
// read admits every batch whose spend restriction bars only casting (CR
// 106.6), so a CantCastNonArtifactSpells batch funds a trigger's own "you may
// pay {1}" beside no untapped source. The spell class stays out on purpose: a
// pool holding restricted mana is refused by the planner
// (mana_restrictedsource.go's head comment).
func (s *State) potentialRestrSeed(k *prep, p uint8, d *payDesc, pot *[kop.NumManaKinds]int) {
	if k.gen == nil || d == nil || d.class != pdOther {
		return
	}
	var t [kop.NumManaKinds]uint8
	s.rbUnits(p, s.restrPoolNonSpell(k, p), &t)
	for c, n := range t {
		(*pot)[c] += int(n)
	}
}

// restrFeeUnitsPriced reports whether restrSrcAvailD prices the restricted
// fee abilities' units for the payment d (cost: the charged cost, nil for a
// witness read).
// gorge's autopay payment planner never funds a restricted fee ability
// (the census lists none: engine/rules paid_mana_census.go), so the
// autopay surface prices the census ability alone; the full surface's
// cast window prices the fee (CR 605.3b). Gorge's census-gap arm offers a
// play only a funded fee gap pays on the autopay surface too
// (legal_walk_autopay.go autoPayOffer, potentialCensusFallback), so the
// ability afford checks -- the callers charging the fee against an
// activation's payment (cost, class pdAct) -- count the funded fee unit
// there as well, and a may-play cast's offer does (mayPlayAffordable's
// ordinary affordable read, the census-gap arm; the origin is the exile
// or the graveyard). A plain hand or commander cast is not: the autopay
// surface offers only the casts gorge's planner prices (the census),
// and a nil-cost read (a witness, a filter's bound) keeps the
// census-only one. The X ask's bound is the exception (availXFeeBound:
// gorge's paymentPlanCensusTotal counts every census source's largest
// alternative, the fee charged from the mana already counted).
func (s *State) restrFeeUnitsPriced(k *prep, d payDesc, cost *kop.ManaCost) bool {
	fee := k.gen != nil && k.gen.rs != nil && k.gen.rs.fee && s.g.availX&availNoFeeUnit == 0
	if s.g.availX&availXFeeBound != 0 && d.class == pdSpell {
		return fee
	}
	return fee && (s.cfg&cfgGorgeAutopay == 0 || cost != nil &&
		(d.class == pdAct || d.class == pdSpell &&
			(d.og.from == kop.ZoneGraveyard || d.og.from == kop.ZoneExile)))
}

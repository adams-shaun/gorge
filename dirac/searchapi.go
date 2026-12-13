package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// Accessors and world operations for a search (no allocation).

// notObj is the identity accessors' answer for a byte past MaxObj, which a
// search client reads an Action's Target() as when the target is not an
// object: a stack-ability target (StackTarget0 + its stack index,
// tgt_stackability.go) names its stack entry (ok, e non-nil); NoObj, a
// player code or an index past the stack names nothing (e nil). Without
// it a client's ObjCard(Obj(tg)) read s.objs past its end (index out of
// range [224] with length 192, a TRK search game's panic).
func (s *State) notObj(o Obj) (e *stackEntry, ok bool) {
	if int(o) < MaxObj {
		return nil, false
	}
	if i, is := StackTargetIndex(TCode(o)); is && i < int(s.sp) {
		return &s.stack[i], true
	}
	return nil, true
}

// ObjCard is object o's card (its copy-of card on the battlefield); a
// stack-ability target byte's is its source card.
func (s *State) ObjCard(o Obj) CardID {
	if e, no := s.notObj(o); no {
		if e == nil {
			return 0
		}
		return e.card
	}
	ob := &s.objs[o]
	if ob.zone == kop.ZoneBattlefield {
		return s.cardAt(ob.slot)
	}
	return ob.card
}

// ObjOwner, ObjZone and ObjToken describe object o.
func (s *State) ObjOwner(o Obj) uint8 {
	if e, no := s.notObj(o); no {
		if e == nil {
			return 0
		}
		return e.ctrl // an ability has no owner: its controller
	}
	return s.objs[o].owner()
}

func (s *State) ObjZone(o Obj) kop.Zone {
	if e, no := s.notObj(o); no {
		if e == nil {
			return kop.ZoneNone
		}
		return kop.ZoneStack
	}
	return s.objs[o].zone
}

func (s *State) ObjToken(o Obj) bool {
	if _, no := s.notObj(o); no {
		return false
	}
	return s.objs[o].of&ofToken != 0
}

func (s *State) NumObjs() int            { return int(s.nobj) }
func (s *State) ActivePlayer() uint8     { return s.active }
func (s *State) StepNow() kop.Step       { return s.step }
func (s *State) HandSize(p uint8) int    { return int(s.pl[p].handN) }
func (s *State) LibrarySize(p uint8) int { return s.pl[p].libLen() }

// Controller is the controller of a battlefield object (its owner
// elsewhere).
func (s *State) Controller(o Obj) uint8 {
	if e, no := s.notObj(o); no {
		if e == nil {
			return 0
		}
		return e.ctrl
	}
	return s.ctrlOfObj(o)
}

// PowerToughness is a battlefield creature's derived P/T.
func (s *State) PowerToughness(o Obj) (int, int) {
	if _, no := s.notObj(o); no {
		return 0, 0
	}
	ob := &s.objs[o]
	if ob.zone != kop.ZoneBattlefield {
		return 0, 0
	}
	return s.pt(s.k(), ob.slot)
}

// IsCreature reports whether battlefield object o is a creature now.
func (s *State) IsCreature(o Obj) bool {
	if _, no := s.notObj(o); no {
		return false
	}
	ob := &s.objs[o]
	return ob.zone == kop.ZoneBattlefield && s.isCreature(s.k(), ob.slot)
}

// Hidden reports whether object o's identity is hidden from seat: the
// other player's hand (unless HandRevealed) and library, and every
// library (order).
func (s *State) Hidden(o Obj, seat uint8) bool {
	if _, no := s.notObj(o); no {
		return false
	}
	ob := &s.objs[o]
	switch ob.zone {
	case kop.ZoneLibrary:
		return true
	case kop.ZoneHand:
		return ob.owner() != seat && !s.HandRevealed(ob.owner(), seat)
	}
	return false
}

// HandRevealed reports whether player p's hand is revealed to seat now:
// seat is choosing a card from it mid-resolution (Pilfer's "reveals their
// hand; you choose a nonland card"). A search world keeps such a hand as
// it is: its cards are the choice's options.
func (s *State) HandRevealed(p, seat uint8) bool {
	return p != seat && s.ctl == ctlResolve && s.res.ask == raDiscard && s.res.chosen == objWord(p) && s.res.askP == seat
}

// DealLibrary deals pool (len = p's library size) to player p's library in
// order (a world whose hand of p is revealed, HandRevealed).
func (s *State) DealLibrary(p uint8, pool []CardID) {
	pl := &s.pl[p]
	for i := 0; i < len(pool) && int(pl.libLo)+i < int(pl.libHi); i++ {
		s.dealCard(pl.lib[int(pl.libLo)+i], pool[i])
	}
}

// Rand is a value PCG stream with gorge's IntN reduction (rand.Rand's),
// for search worlds.
type Rand struct{ r rng }

// NewRand seeds a stream PCG(a, b) (rand.NewPCG(a, b)).
func NewRand(a, b uint64) Rand {
	var x Rand
	x.r.pcg.Seed(a, b)
	return x
}

// IntN is rand.Rand.IntN.
func (x *Rand) IntN(n int) int { return x.r.intN(n) }

// Uint64 is the next raw value.
func (x *Rand) Uint64() uint64 { return x.r.pcg.Uint64() }

// ShuffleCards is rand.Rand.Shuffle over l.
func (x *Rand) ShuffleCards(l []CardID) {
	for i := len(l) - 1; i > 0; i-- {
		j := x.r.intN(i + 1)
		l[i], l[j] = l[j], l[i]
	}
}

// RedealOwnLibrary re-deals the order of seat's own library (its hand is
// known): the library's cards are shuffled among its positions (gorge
// redealPlayer with handFree 0).
func (s *State) RedealOwnLibrary(seat uint8, r *Rand) {
	pl := &s.pl[seat]
	var pool [MaxDeck + 8]CardID
	n := 0
	for i := pl.libLo; i < pl.libHi; i++ {
		pool[n] = s.objs[pl.lib[i]].card
		n++
	}
	r.ShuffleCards(pool[:n])
	for i := 0; i < n; i++ {
		s.dealCard(pl.lib[int(pl.libLo)+i], pool[i])
	}
}

// HiddenCards writes the cards player p's hand and library hold now into
// out (hand first) and returns how many (the open-list pool).
func (s *State) HiddenCards(p uint8, out []CardID) int {
	pl := &s.pl[p]
	n := 0
	for i := 0; i < int(pl.handN); i++ {
		out[n] = s.objs[pl.hand[i]].card
		n++
	}
	for i := pl.libLo; i < pl.libHi; i++ {
		out[n] = s.objs[pl.lib[i]].card
		n++
	}
	return n
}

// SeenCards writes player p's cards seat can see (not tokens; battlefield,
// graveyard, exile, stack) into out and returns how many (closed-list
// subtraction).
func (s *State) SeenCards(p, seat uint8, out []CardID) int {
	n := 0
	for o := 0; o < int(s.nobj); o++ {
		ob := &s.objs[o]
		if ob.owner() != p || ob.of&ofToken != 0 || ob.zone == kop.ZoneNone || s.Hidden(Obj(o), seat) {
			continue
		}
		if n < len(out) {
			out[n] = ob.card
			n++
		}
	}
	return n
}

// DealHidden deals pool (len = p's hand + library size) to player p's
// hidden objects as gorge redealPlayer does: shuffle, the first hand-size
// cards to the hand, the rest shuffled again into the library.
func (s *State) DealHidden(p uint8, r *Rand, pool []CardID) {
	pl := &s.pl[p]
	r.ShuffleCards(pool)
	h := int(pl.handN)
	for i := 0; i < h && i < len(pool); i++ {
		s.dealCard(pl.hand[i], pool[i])
	}
	rest := pool[h:]
	r.ShuffleCards(rest)
	for i := 0; i < len(rest) && int(pl.libLo)+i < int(pl.libHi); i++ {
		s.dealCard(pl.lib[int(pl.libLo)+i], rest[i])
	}
}

// dealCard gives hidden object o card c (marked changed only if it was
// another card).
func (s *State) dealCard(o Obj, c CardID) {
	if s.objs[o].card != c {
		s.objs[o].card = c
		s.touch(o)
	}
}

// ReseedChance re-seeds the game's RNG (a world's own future chance).
func (s *State) ReseedChance(a, b uint64) { s.rng.pcg.Seed(a, b) }

// Table is the game's card table.
func (s *State) Table() *Table { return s.k().t }

// Building describes the spell or ability being put on the stack (its
// card, ability index and controller); ok is false outside a build.
func (s *State) Building() (card CardID, ab uint8, ctrl uint8, ok bool) {
	if s.ctl != ctlBuild {
		return 0, 0, 0, false
	}
	return s.bld().e.card, s.bld().e.ab, s.bld().e.ctrl, true
}

// Life is a player's life total (alias of the int form for search code).
func (s *State) LifeOf(p uint8) int { return int(s.pl[p].life) }

// Winner is the winner of a finished game (-1 draw or not over).
func (s *State) Winner() int8 { return s.win }

// Over reports whether the game has ended.
func (s *State) Over() bool { return s.over }

// SeqNo counts the decisions answered so far, elided ones included, a
// multi-pick declaration once: gorge's Decision.Ordinal at every decision
// both engines pose (net of the answers gorge gives beneath the canonical
// surface; dirac/oracle ordinal.go holds every lockstep game the oracle's
// tests play to it). It is the search's decision seed (the network's
// same-decision memo, a visit record's sequence).
func (s *State) SeqNo() uint32 { return s.Decisions }

// Tapped reports whether battlefield object o is tapped.
func (s *State) Tapped(o Obj) bool {
	ob := &s.objs[o]
	return ob.zone == kop.ZoneBattlefield && s.perms[ob.slot].flags&pfTapped != 0
}

// ControlsMatching reports whether p controls a permanent matching filter f,
// read as a return cost's candidates are, with no source on the battlefield.
func (s *State) ControlsMatching(p uint8, f kop.FilterID) bool {
	k := s.k()
	for m := s.ctrlM[SeatIx(p)]; m.any(); m = m.rest() {
		if s.matchPerm(k, f, m.first(), p, NoSlot) {
			return true
		}
	}
	return false
}

// MinBlockersOf is the fewest creatures that may block attacking object o
// now (combat.go minBlockers: menace, a MinMaxBlocker Min$, Min$ All's
// attacked player's creature count); 0 for none.
func (s *State) MinBlockersOf(o Obj) int {
	return s.minBlockers(s.k(), s.objs[o].slot)
}

// HasKeyword reports whether battlefield object o has keyword kw now.
func (s *State) HasKeyword(o Obj, kw kop.KwMask) bool {
	ob := &s.objs[o]
	return ob.zone == kop.ZoneBattlefield && s.kw(s.k(), ob.slot)&kw != 0
}

// InHandEver reports whether card object o was in its owner's hand during
// the game (the kept opening hand and every card put into the hand).
func (s *State) InHandEver(o Obj) bool { return s.objs[o].of&ofInHand != 0 }

// Mulligans is the number of mulligans player p took.
func (s *State) Mulligans(p uint8) int { return int(s.pl[p].mulls) }

// DeckSize is the number of card objects seat p's deck started with.
func (s *State) OwnerOf(o Obj) uint8 { return s.objs[o].owner() }

// StartingPlayer is the seat that took the first turn.
func (s *State) StartingPlayer() uint8 { return s.startPl }

// Register prepares tbl for play (the per-table precomputation New does on
// first use); a hot loop registers its tables up front.
func Register(tbl *Table) { registerTable(tbl) }

// Accessors for dirac/search/hbot (read-only, no allocation).

// BuildTargetSlot is the target slot (the index in the ability's
// TargetSpecs) the pending target decision asks; ok is false outside a
// build's target stage.
func (s *State) BuildTargetSlot() (slot int, ok bool) {
	if s.ctl != ctlBuild || s.bld().stage != bsTargets {
		return 0, false
	}
	return int(s.bld().ti), true
}

// PoolOf is player p's floating mana W U B R G C (restricted mana
// included), and its restricted part per colour (every batch's).
func (s *State) PoolOf(p uint8) (pool, restr [kop.NumManaKinds]uint8) {
	s.rbUnits(p, s.rbAll(p), &restr)
	return s.poolProj(p), restr
}

// StackLen is the number of stack entries; StackEntry is entry i (bottom
// 0): its kind (0 spell, 1 activated, 2 triggered), source object, card
// and controller.
func (s *State) StackLen() int { return int(s.sp) }

func (s *State) StackEntry(i int) (kind uint8, src Obj, card CardID, ctrl uint8) {
	e := &s.stack[i]
	return e.kind, e.obj, e.card, e.ctrl
}

// StackFaceDown reports whether stack entry i is a face-down permanent spell
// (Morph, Megamorph or Disguise cast face down, CR 708.4).
func (s *State) StackFaceDown(i int) bool { return s.stack[i].faceDown() }

// Damage is battlefield object o's marked damage.
func (s *State) Damage(o Obj) int {
	ob := &s.objs[o]
	if ob.zone != kop.ZoneBattlefield || ob.slot == NoSlot {
		return 0
	}
	return int(s.perms[ob.slot].damage)
}

// StackAbility is stack entry i's ability index in its card's CardDef (255
// none or delayed).
func (s *State) StackAbility(i int) uint8 { return s.stack[i].ab }

// Counters is battlefield object o's count of counter kind k.
func (s *State) Counters(o Obj, k kop.CounterKind) int {
	ob := &s.objs[o]
	if ob.zone != kop.ZoneBattlefield || ob.slot == NoSlot {
		return 0
	}
	var po ProjObj
	s.projObj(s.k(), o, &po)
	if k >= kop.CtrCharge && k < kop.NumCounterKinds3 {
		return int(po.CountersX[k-kop.CtrCharge])
	}
	if k >= kop.NumCounterKinds2 {
		return 0
	}
	return int(po.Counters[k])
}

// PicksLeft is how many more picks the pending multi-pick choice owes
// (gorge's Max for the answer still to come): a cost's picks while a
// spell or ability is built, a resolution discard's or sacrifice's, a
// generated ask's, cleanup's discards to hand size; 1 when it cannot say.
func (s *State) PicksLeft() int {
	n := 1
	switch s.ctl {
	case ctlCleanupDiscard:
		n = int(s.discardLeft)
	case ctlBuild:
		n = int(s.bld().pickLeft)
	case ctlResolve:
		switch s.res.ask {
		case raDiscard:
			n = int(s.res.left) - int(s.res.peekI)
		case raSacrifice:
			n = int(s.res.left)
		default:
			n = int(s.g.pickLeft)
		}
	}
	if n < 1 {
		n = 1
	}
	return n
}

// BuildingCast is the spell or ability being built's kicked flag and its
// announced X (ok false outside a build). A miracle trigger at its reveal ask
// (bsMiracle) is no cast or activation and is not on the stack yet, so the
// stack's top entry is a committed one, not the build.
func (s *State) BuildingCast() (kicked bool, x int, ok bool) {
	if s.ctl != ctlBuild || s.bld().stage == bsMiracle {
		return false, 0, false
	}
	return s.bld().e.flags&sfKicked != 0, int(s.bld().e.x), true
}

// Which answers State.Decisions counts (SeqNo). gorge answers one of
// its multi-selects with one intent, and its search seed folds the
// decisions answered before the pending one (decision.Decision.Ordinal); the
// kernel poses that multi-select as single picks (doc.go "Decision
// grammar"). State.Apply is the one counting point: it counts every answer
// but a pick that leaves the same gorge decision open (pickKeepsOpen,
// before the answer), and takes back the count of an as-enters ask the
// answer queued again for its next pick (uncountRequeued). The answers a
// kernel prefix script gives (resolvePrefixStack, filtPlay) are gorge's
// script steps, beneath the surface, and are not counted.
//
// A new multi-pick ask that has no arm here counts each pick, and the
// oracle's census fails on the first lockstep game that reaches it
// (dirac/oracle ordinal.go: every game its tests play compares the
// counters at every decision both engines pose).

// modesPickKeepsOpen: a multi-pick charm's mode pick is one gorge KModes
// (charmModesStep, charmRepeatModes pose it pick by pick): Done, the pick
// that reaches the count, or one that leaves no feasible mode closes it.
func (s *State) modesPickKeepsOpen(k *prep, a Action) bool {
	ab := s.buildAbility(k)
	if a.Kind() != AkMode || ab == nil {
		return false
	}
	pick, _, _ := s.modesPick(k, ab)
	if !ab.Repeats() && pick <= 1 && ab.ModesFew == 0 || int(s.bld().modesN)+1 >= int(max8(pick, 1)) {
		return false // a single pick, or the one that reaches the count
	}
	// the census runs with the pick recorded, as the next pose's does (an
	// escalate or per-mode cost prices the modes chosen so far)
	b := s.bld()
	was, wasN := b.e.mode, b.modesN
	next := ab.ModeAdd(was, int(a.Mode()))
	b.e.mode, b.modesN = next, wasN+1
	var open bool
	if ab.Repeats() {
		// charmRepeatModes poses again below the maximum, Done alone once
		// no mode fits the budget but the minimum is met
		_, n := s.repeatModesOpen(k, ab, next)
		picked := ab.ModesPicked(next)
		open = picked < int(ab.ModesPick) && (n > 0 || picked >= charmMin(ab))
	} else {
		_, n := s.charmModesOpen(k, ab, next)
		open = n > 0
	}
	b.e.mode, b.modesN = was, wasN
	return open
}

// pickKeepsOpen reports whether answering the pending pick with a leaves the
// same gorge decision open. Apply calls it before it answers.
//
// A kept-open pick leaves SeqNo unchanged, so dirac/neteval's same-decision
// memo (Net.same) tells two picks of one declaration apart only by (N,
// Options[0]). Most pick kinds here consume their option, so N drops. The
// ones that may not (a division's points, a free-cast offer's AllowRepeats$
// card, a repeatable charm's modes) are in same()'s exclusion; a new
// kept-open pick kind that can re-offer its options must join it.
func (s *State) pickKeepsOpen(k *prep, a Action) bool {
	switch s.ctl {
	case ctlAttackers, ctlBlockers:
		return a.Kind() != AkDone // gorge KAttackers / KBlockers, closed by AkDone
	case ctlPlaceTriggers:
		return s.orderLeft > 1 // gorge KTriggerOrder, Min=Max=n
	case ctlCleanupDiscard:
		return s.discardLeft > 1 // gorge KChoose "discard", Min=Max=excess
	case ctlMullBottom:
		return s.mullLeft > 1 // gorge KMulligan bottom, one pick per card
	case ctlBuild:
		return s.buildPickKeepsOpen(k, a)
	case ctlTurnUpPick:
		return s.g.pickLeft > 1 // a turn-up's pick cost, gorge one KChoose of N (applyTurnUpPick)
	case ctlResolve:
		return s.resolvePickKeepsOpen(k, a)
	case ctlGenAsk:
		return s.genAskPickKeepsOpen(k, a) // act_pickopen.go
	}
	return false
}

// buildPickKeepsOpen: the picks of a build (applyBuild's dispatch order).
func (s *State) buildPickKeepsOpen(k *prep, a Action) bool {
	if s.winUnlessPayer() != 0 {
		return false
	}
	if s.bld().bfl&bflWinTap != 0 {
		return s.castWinTapKeepsOpen(k) // act_pickopen.go
	}
	b := s.bld()
	if k.gen != nil && s.g.mt.active && b.stage == bsTargets {
		if s.g.mt.slot == mtCharm {
			// the combined charm target ask (gorge one KTarget over every
			// chosen mode's slot): the pick that fills the last slot closes
			// it (applyCharmTarget)
			mask, _ := charmRootSlots(s.buildAbility(k), b.e.mode)
			return a.Kind() == AkTarget && bits.OnesCount8(mask&^s.g.mt.picked) > 1
		}
		// a multi-object target slot (gorge KTarget Min/Max): AkDone, or the
		// pick that reaches the maximum, closes it (applyMultiTarget)
		return a.Kind() == AkTarget && s.g.mt.picked+1 < s.g.mt.max
	}
	if b.stage == bsModes {
		return s.modesPickKeepsOpen(k, a)
	}
	if b.stage == bsEvidence {
		return a.Kind() == AkChoose && s.evidencePickKeepsOpen(b.e.ctrl, a) // gorge KChoose of the cards collected (answerCostEvidence)
	}
	if b.stage == bsConspire {
		return b.cas == casConspire // gorge's two-pick conspire KChoose: the second pick closes it (answerConspire)
	}
	if b.stage == bsCasualty && k.t.Cards[b.e.card].Teamwork != 0 {
		return a.Kind() == AkChoose && s.teamworkPickKeepsOpen(k, Obj(a.Source())) // act_pickopen.go
	}
	if open, ok := s.buildPickReposes(k, a); ok {
		return open // convoke / improvise, delve, waterbend (act_pickopen.go)
	}
	if b.stage == bsTapCost {
		if open, ok := s.tapPickKeepsOpen(k, a); ok {
			return open // an announced tapXType<X/Spec>, or crew / saddle (cost_tapxann.go)
		}
	}
	if a.Kind() != AkChoose {
		return false
	}
	switch b.stage {
	case bsDivide:
		return b.divLeft > 1 // gorge's CR 601.2d "divide" ask, one pick per point
	case bsTapCost, bsCosts:
		// gorge KChoose "tapcost" / "sacrifice" / "discard" / "exilecost" /
		// "returncost", Min=Max=N
		switch b.pickK {
		case pkDiscard:
			// a second discard part (Discard2N) is gorge's next KChoose: the
			// first part's last pick closes the first
			if pc := s.buildPickCost(k); pc != nil && pc.Discard2N != 0 && !s.discardPartTwo(pc) {
				return s.costDiscardPicked()+1 < int(pc.N)
			}
			return b.pickLeft > 1
		case pkSac:
			if mp := s.pickMultiSac(k); mp != nil {
				return s.multiSacAtomLeft(mp) > 1 // each Sac atom is gorge's own KChoose (cost_progsac.go)
			}
			return b.pickLeft > 1
		case pkTapX, pkExile, pkReturn:
			return b.pickLeft > 1
		case pkBehold:
			return s.beholdPickKeepsOpen(k, a) // act_pickopen.go
		}
	}
	return false
}

// resolvePickKeepsOpen: the picks of a resolution ask (applyResolve).
func (s *State) resolvePickKeepsOpen(k *prep, a Action) bool {
	r := &s.res
	switch r.ask {
	case raSacrifice: // gorge KChoose "sacrifice", Min=Max=N
		return r.left > 1
	case raGenPayPick:
		return s.payPickKeepsOpen(k, a) // act_pickopen.go
	case raGenPileSplit: // gorge's two-piles split, Min 0 Max the set: Done or the last card closes it
		return a.Kind() == AkChoose && bits.OnesCount32(s.g.lookSel)+2 <= int(s.g.nrem)
	case raPileSplitSac: // the same split over permanents (applyAskPiles)
		pool := s.pilesPool(k, &s.prog(k)[r.pc], s.g.pickP).andNot(s.g.sacM)
		return a.Kind() == AkChoose && pool.many()
	case raGenSearch:
		return s.searchPickKeepsOpen(k, a)
	case raGenSac: // gorge KChoose "sacrifice" per player, Min=Max=N (applyResolveGen)
		return s.g.pickLeft > 1 && s.countSacLeft(k, s.g.pickP, s.genPickFilter(k)) > 1
	case raGenDigArrange: // gorge KArrange of the dig's rest, Min=Max=n
		return int(s.g.nlook)-bits.OnesCount32(s.g.lookSel) > 1
	case raGenCastFree:
		return s.castFreePickKeepsOpen(k, a)
	case raOptSac, raOptDisc:
		// gorge KChoose "sacrifice" / KModes "discard", Min 0: Done, the
		// pick that reaches the Max, or the last eligible card closes it
		// (optaskPick)
		return a.Kind() != AkDone && r.left > 1 && s.optaskLeftBut(k, Obj(a.Source()))
	case raGenRearrange, raGenRippleOrder: // gorge KArrange, Min=Max=n: the last card closes it
		return r.peekI+1 < r.peekN
	case raGenChooseCard:
		in := &s.prog(k)[r.pc]
		if in.Op == kop.OpRepeatEach && in.C&kop.RepeatEachOrder != 0 {
			return r.left > 1 // a RepeatEach order (gorge KChoose, Min=Max=n): the last card closes it (eachOrderAnswer)
		}
		if in.C == chooseLibUpTo {
			// a library window's up-to-B pick (gorge one KChoose, Min 0):
			// Done, the B-th pick, or the last candidate closes it
			// (chooseLibAnswer)
			return a.Kind() == AkChoose && int(s.g.nchosen)+1 < s.value(k, in.B) && s.libWindowCands(k, in.F, r.askP, nil) > 1
		}
		if in.C == kop.ChooseCardAmount || in.C == kop.ChooseCardAmountOpt {
			// a counted pick (gorge one KChoose, up to Amount$): Done, the
			// pick that reaches the count, or the last candidate closes it
			// (applyChooseCard, chooseCardAmountPose)
			return a.Kind() == AkChoose && r.left > 1 && s.cardCandsBaseEx(k, in.F, r.askP, r.e.ctrl, nil, true) > 1
		}
		if in.C == kop.ChooseCardEachAmount {
			// one gorge KChoose per chooser, up to Amount$: the pick that
			// reaches it, or leaves the chooser no candidate, closes it
			// (chooseCardEachAmountPose)
			return r.left > 1 && s.cardCandsBaseEx(k, in.F, s.g.pickP, s.g.pickP, nil, true) > 1
		}
		return false
	case raDiscard: // gorge KModes "discard", one pick per card
		return r.left > 1 && int(s.pl[r.chosen].handN) > int(r.peekI)+1
	case raScryTop, raSurveil: // gorge KArrange: the top picks, then pile B's order
		if r.flags&rfRestPh != 0 {
			return int(r.peekN)-int(r.peekI)-1 > 1
		}
		if a.Kind() == AkChoose {
			return r.peekI+1 < r.peekN
		}
		return s.cfgx&cfgxArrangeRest != 0 && int(r.peekN)-int(r.peekI) >= 2
	}
	return s.resolvePickKeepsOpenCold(k, a) // act_pickopen.go
}

// searchPickKeepsOpen: a search's (or choose-move's) pick is one gorge
// KChoose with Max picks (applyResolveGen's raGenSearch arm): the pick that
// reaches Max, or leaves no candidate when the chooser may not stop, closes
// it. The candidates are the arm's own, listed with the pick recorded (a
// DifferentNames, EACH, shared-land-type or total-mana-value limit can drop
// every other one), and the record is restored.
func (s *State) searchPickKeepsOpen(k *prep, a Action) bool {
	arm := s.resArm()
	if a.Kind() != AkChoose || s.g.pickLeft <= 1 || int(s.g.nlook) >= len(arm.look) {
		return false // the last pick, or one past the look window (searchEnds' capacity stall)
	}
	i := s.g.nlook
	was := arm.look[i]
	arm.look[i] = Obj(a.Source())
	s.g.nlook++
	var d Decision
	s.searchCands(k, &d)
	closes := d.N == 0 && (s.g.pickF&kop.SrMandatory != 0 || !s.exactlyMayStop(&s.prog(k)[s.res.pc]))
	s.g.nlook--
	arm.look[i] = was
	return !closes
}

// castFreePickKeepsOpen: a free-cast offer is one gorge KModes, Min 0 Max
// the cards (an Amount$ caps it); the kernel queues one card per pick
// (applyResolveGen's raGenCastFree arm), and the pick that empties or caps
// the offer closes it.
func (s *State) castFreePickKeepsOpen(k *prep, a Action) bool {
	if a.Kind() != AkChoose || s.g.nfree <= 1 {
		return false
	}
	in := &s.prog(k)[s.res.pc]
	if in.C&8 != 0 || in.C&512 != 0 && int(s.g.nfreeAll-s.g.nfree)+1 >= s.value(k, in.A) {
		return false // Amount$ 1, or the pick that reaches Amount$ N
	}
	return true
}

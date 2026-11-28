package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// turnUpFilterPays: gorge's turn-up witness is the payment planner's, whose
// census prices a first-and-only filter mana ability (Gravestone Strider's
// "{1}: Add one mana of any color", Prophetic Prism) as a paid gap beside
// the plain sources (potential_plan.go), so a keyword turn-up whose cost the
// sources pay only through that filter is a potential play (CR 605.3a,
// 106.1). A second-ability filter beside a free {T} ability (Talon Gates of
// Madara's "{1}, {T}: Add one mana of any color") is priced the same way, so
// the gate is any filter, not only a first-and-only one. availFor leaves a filter out of its units, so the price is the
// filter search a cast's gap prefix runs (filtScript), asked for the
// turn-up action: its prefix funds the filter's fee, activates it, and the
// pool then pays the cost (turnUpOffered).
//
//go:noinline
func (s *State) turnUpFilterPays(k *prep, p uint8, sl Slot, mode uint8) bool {
	if k.gen == nil || !k.gen.anyFilt || !s.scriptFilt(k, p).any() {
		return false
	}
	return s.filtScript(k, MakeAction(AkTurnFaceUp, TCode(s.perms[sl].obj), 0, mode), p, false)
}

// turnUpFilterOnly: no plain route pays the turn-up's cost, only the filter
// search does, so the planner has no plan to tap (tapForTurnUp would find
// none).
//
//go:noinline
func (s *State) turnUpFilterOnly(k *prep, p uint8, cost *kop.ManaCost, sp kop.SpecialMask, sl Slot, mode uint8) bool {
	return !s.sourcesPay(k, p, cost) && !s.turnUpRestrPays(k, p, cost, sp, sl) && !s.turnUpRiderPays(k, p, cost) &&
		!s.turnUpPlannerPays(k, p, cost) && s.turnUpFilterPays(k, p, sl, mode)
}

// playTurnUpFilter plays the filter search's prefix for the turn-up of o: the
// fee's funding taps and the filter's activation, leaving the mana in the pool.
//
//go:noinline
func (s *State) playTurnUpFilter(k *prep, p uint8, o Obj, mode uint8) {
	s.filtScript(k, MakeAction(AkTurnFaceUp, TCode(o), 0, mode), p, true)
}

// turnUpFilterTerminal is the filter search's goal at a node t for the turn-up
// fs.a: the pool alone pays the turn-up, or the planner does from the pool
// beside its sources. The action's own offer is not enough. turnUpFilterPays
// re-runs this search, so the offer still counts a filter the planner cannot
// activate (tapFor -> plan, mana.go), and a prefix that stopped at the offer
// tapped that filter itself and then panicked in tapForTurnUp ("autopay found
// no plan"). Gorge's witness taps the whole chain and pays the turn-up from the
// pool, so the search runs on to a node the action's payment reaches.
//
// The planner probe is the action's own payment (face_turnfaceup.go
// tapForTurnUp): ctlTurnUpTap prices the special action's restricted sources
// (payDescNow, mana_restrictedsource.go) exactly as that tap will, and
// tapForPK resolves a hybrid pip the way it will. The probe is dry, so a node
// with no plan sets no stall and taps nothing.
//
//go:noinline
func (fs *filtSearch) turnUpFilterTerminal(k *prep, t *State) bool {
	o := Obj(fs.a.Source())
	if o == NoObj {
		return false
	}
	sl := t.objs[o].slot
	cost, _, _, ok := t.turnUpCost(k, sl, fs.a.Mode())
	if !ok || !turnUpHybOK(&cost) {
		return false
	}
	c0 := cost.AtX(0)
	if t.poolPays(fs.p, &c0) {
		return true
	}
	ctl, left, f := t.ctl, t.g.pickLeft, t.g.pickF
	sp := turnUpSpecial(fs.a.Mode(), k.t.Cards[t.cardAt(sl)].MorphFamily)
	t.ctl, t.g.pickLeft, t.g.pickF = ctlTurnUpTap, uint8(sp), uint16(o)
	var pk planner
	pk.dry = true
	t.tapForPK(k, fs.p, &c0, 0, NoObj, false, false, &pk)
	t.ctl, t.g.pickLeft, t.g.pickF = ctl, left, f
	return pk.needT == 0 || pk.found
}

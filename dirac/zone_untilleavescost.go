package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// preReturnCost is preReturn for a card whose "until this leaves" source was
// sacrificed as a cast's or an activation's cost, outside any resolution
// (Werefox Bodyguard's "{1}{W}, Sacrifice Werefox Bodyguard" returning
// Talion, the Kindly Lord): gorge asks the card's as-enters choice with it
// still in exile, mid-payment, and the card enters once answered (CR 614.12,
// 610.3). The payment's sacrifice is its last step, so the kernel poses the
// ask once the build is done, before the state-based actions, the triggers
// and priority (poseReturnCost, answerReturnCost).
const preReturnCost uint8 = 8

// DebugReturnLeaveNoAsk parks a returning card's choice only for a cost's
// sacrifice (the pre-leave-game behaviour): a seat leaving the game then
// returns the card it owned the exiler of without its as-enters choice.
var DebugReturnLeaveNoAsk bool

// DebugReturnPriorityNoAsk is the lockstep mutation of the priority sweep: a
// returning card's as-enters choice parks at a step's start and a cost's
// sacrifice only, not at priority (pair 629, Patchwork Banner).
var DebugReturnPriorityNoAsk bool

// returnParkable reports a control state a returning card's as-enters choice
// parks from: a cost's sacrifice (ctlBuild), or a departure swept at a step's
// start, which includes a seat leaving the game (CR 800.4a: the exiler it owned
// leaves, so the card exiled until it leaves returns, CR 610.3). gorge asks the
// choice there, before the next priority. A sweep at priority is left out: an
// enter-colour choice behind a pending decision there is not asked
// (TestReproManifest enter_color_choice_behind_pending_decision).
func (s *State) returnParkable() bool {
	if s.ctl == ctlBuild {
		return true
	}
	if DebugReturnLeaveNoAsk {
		return false
	}
	// a sweep at priority parks too when no decision is outstanding: gorge's
	// entry walker poses the choice with the card in exile unless another ask
	// is pending (applyETBChoiceReplacement's pending gate; pair 629's Patchwork
	// Banner, 4-seat cmd5 seed 2). ctlDivide is the damage step continuing after
	// its division answers (a champion dying to divided combat damage).
	return s.ctl == ctlStepBegin || s.ctl == ctlDivide || !DebugReturnPriorityNoAsk && s.ctl == ctlPriority && s.g.nask == 0 && s.g.ro.n == 0
}

// parkReturnCost parks returning card ret's as-enters choice kind when its
// source left as a cost paid outside a resolution. It reports whether the
// card waits in exile.
func (s *State) parkReturnCost(k *prep, srcCtrl uint8, o, ret Obj, kind uint8) bool {
	if s.res.active || !s.returnParkable() || s.g.pre.state != 0 || kind == akNameLook {
		return false
	}
	s.g.pre = preAsk{obj: ret, kind: kind, state: preReturnCost}
	if k.gen.anyLinkCtr {
		s.linkRetStall(k, srcCtrl, o, ret)
	}
	return true
}

// poseReturnCost poses the parked choice (parkReturnCost) to the card's owner.
func (s *State) poseReturnCost(k *prep, d *Decision) bool {
	if s.g.pre.state != preReturnCost || s.ctl != ctlPriority || s.res.active {
		return false
	}
	if s.objs[s.g.pre.obj].zone != kop.ZoneExile {
		s.g.pre = preAsk{} // the card left exile meanwhile: nothing returns
		s.resumeQueuedReturns(k)
		return false
	}
	s.g.ctlRet, s.ctl = ctlPriority, ctlGenAsk
	return s.genAskOptions(k, d)
}

// answerReturnCost applies the answer to the parked choice: the card enters
// from exile with it, then the returns held behind it follow
// (holdBehindCostAsk).
func (s *State) answerReturnCost(k *prep, a Action) bool {
	if s.g.pre.state != preReturnCost {
		return false
	}
	o := s.g.pre.obj
	s.g.pre.val = objWord(a.Mode())
	if s.g.pre.kind == akType {
		s.g.pre.val = objWord(s.typeVocabCode(k, int(a.Target())<<8|int(a.Mode())))
	}
	s.g.pre.state = 2
	if s.objs[o].zone == kop.ZoneExile {
		from := s.detach(o)
		s.enterLinkRet(k, o, s.objs[o].owner(), from) // the enters program reads the choice
	}
	s.g.pre = preAsk{}
	s.ctl = s.g.ctlRet
	s.resumeQueuedReturns(k)
	return true
}

// holdBehindCostAsk keeps the returns after source i (of n held sources,
// controllers ctrl) in retHeld while source i's parked choice waits: in the
// damage step gorge's sweep suspends on that ask, so the later cards stay in
// exile and ask in turn, and the batch's enters checks wait for the last one
// (CR 614.12a, 610.3d). The frame stays open even with nothing left to return.
func (s *State) holdBehindCostAsk(i, n int, ctrl uint16) {
	copy(s.g.retHeld[:], s.g.retHeld[i+1:n])
	s.g.retCtrl = ctrl >> uint(2*(i+1))
	s.g.nretHeld = uint8(n - i - 1)
}

// sbaReturnHeld reports that no further state-based pass runs: an until-leaves
// return waits on an ask, either a held batch (retHold) or a card parked
// outside a resolution (preReturnCost) by the damage step's or priority's
// sweep. gorge answers the ask before the next pass (CR 704.3), so a token in
// a graveyard has not ceased and a dead host's attachments are still attached
// while it is posed. A cost's sacrifice (ctlBuild) keeps its own passes.
func (s *State) sbaReturnHeld() bool {
	return s.g.retHold || s.g.pre.state == preReturnCost && s.ctl != ctlBuild
}

// preAskPosed reports a pre-entry as-enters ask posed with its card off the
// battlefield: a spell's or a land's (state 1), or a cost-returned card's
// (preReturnCost). The option builders read the card from s.g.pre.
func (s *State) preAskPosed() bool {
	return s.g.pre.state == 1 || s.g.pre.state == preReturnCost
}

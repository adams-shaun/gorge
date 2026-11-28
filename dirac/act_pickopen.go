package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// The asks beyond searchapi.go's pickKeepsOpen arms that the
// kernel poses pick by pick and gorge answers with one intent. Each arm
// mirrors its apply arm's "ask again" test before the pick is applied: a
// kept-open pick leaves State.Decisions unchanged. A record a pick writes is
// written for the test and restored.

// resolvePickKeepsOpenCold is resolvePickKeepsOpen's default branch.
func (s *State) resolvePickKeepsOpenCold(k *prep, a Action) bool {
	r := &s.res
	switch r.ask {
	case raGenDig: // gorge KChoose, up to the dig's count (applyResolveGen's raGenDig arm)
		return a.Kind() == AkChoose && s.g.pickLeft > 1 && s.digPickKeepsOpen(k, Obj(a.Source()))
	case raGenProliferate: // gorge KChoose, Min 0: Done, or the pick that leaves no recipient (answerProlif)
		return a.Kind() != AkDone && s.prolifPickKeepsOpen(k, a, false)
	case raGenSupport: // gorge KChoose, up to N other creatures (answerSupport)
		in := &s.prog(k)[r.pc]
		return a.Kind() != AkDone && in.C&0x200 == 0 && r.left > 1 && s.prolifPickKeepsOpen(k, a, true)
	case raGenUntapPick: // gorge KChoose, up to N permanents (applyAskCold2's raGenUntapPick arm)
		return a.Kind() != AkDone && s.untapPickKeepsOpen(k, Obj(a.Source()))
	case raGenKczZones: // gorge's zones election, Min 1: Done, or the pick of the last zone (applyAskCzAttach)
		n := altZoneCount(&s.prog(k)[r.pc])
		all := uint32(1)<<n - 1
		return a.Kind() == AkChoose && (a.Mode() >= n || (s.g.lookSel|1<<a.Mode())&all != all)
	case raGenLibPlace: // gorge KArrange, Min=Max=n (libPlaceAnswer)
		return r.peekI+1 < r.peekN
	case raGenCopyTargets: // gorge's copy target declaration of several objects, closed by Done (applyCopyTarget)
		return a.Kind() == AkTarget && r.peekN+1 < r.peekI && int(r.peekN)+1 < len(r.arr)
	case raGenDivide: // gorge's division of the damage, one pick per point (answerDivide)
		return s.g.pickLeft > 1
	case raManaChoice: // gorge's colour per unit of mana (applyAskManaChoice)
		return s.prog(k)[r.pc].C&0x100 == 0 && s.g.pickLeft > 1
	case raChangeText: // gorge's from / to word pair (applyAskChangeText)
		return r.chosen == 0
	case raCostEvidence, raWardEvidence: // gorge KChoose of the graveyard cards collected (applyAskCostEvidence, applyAskEvidence)
		return a.Kind() != AkDone && s.evidencePickKeepsOpen(s.g.pickP, a)
	case raDrawUpto: // gorge KChoose "draw_upto": Done or the last card closes it (drawUptoAnswer)
		return a.Kind() != AkDone && r.peekN < uint8(len(r.peek)) && r.peekN+1 < r.left
	case raRemCtrAny: // gorge KChoose "counter_kind", one counter per pick (rcaStep)
		return a.Kind() != AkDone && s.rcaPickKeepsOpen(k, a)
	}
	return false
}

// digPickKeepsOpen: with o selected, another looked-at card is pickable, or
// a bounded may-stop dig stays open for its Done (digHasPick, digBoundOpen).
func (s *State) digPickKeepsOpen(k *prep, o Obj) bool {
	sel := s.g.lookSel
	for i := 0; i < int(s.g.nlook); i++ {
		if s.resArm().look[i] == o {
			s.g.lookSel |= 1 << i
		}
	}
	open := s.digHasPick(k) || s.digBoundOpen(k)
	s.g.lookSel = sel
	return open
}

// prolifPickKeepsOpen: with a's recipient recorded, the ask (proliferate,
// or support when support) still lists more than Done.
func (s *State) prolifPickKeepsOpen(k *prep, a Action, support bool) bool {
	r := &s.res
	n := r.peekN
	if int(n) >= prolifMaxPicks {
		return true // the pick is not recorded (a capacity stall): the ask stands
	}
	var slot *Obj
	if int(n) < len(r.arr) {
		slot = &r.arr[n]
	} else {
		slot = &r.peek[int(n)-len(r.arr)]
	}
	was := *slot
	*slot = Obj(a.Source())
	r.peekN++
	var d Decision
	if support {
		s.supportOptions(k, &s.prog(k)[r.pc], &d)
	} else {
		s.prolifOptions(k, &d)
	}
	r.peekN = n
	*slot = was
	return d.N > 1
}

// untapPickKeepsOpen: with o recorded, a candidate is left (untapChooseCands).
func (s *State) untapPickKeepsOpen(k *prep, o Obj) bool {
	r := &s.res
	if int(r.peekN) >= len(r.peek) || r.left <= 1 {
		return false
	}
	n := r.peekN
	was := r.peek[n]
	r.peek[n] = o
	r.peekN++
	var buf [MaxPerm]Slot
	open := s.untapChooseCands(k, &s.prog(k)[r.pc], &buf) > 0
	r.peekN = n
	r.peek[n] = was
	return open
}

// evidencePickKeepsOpen: player p's pick a leaves part of the graveyard
// unpicked (evidencePick closes the ask at the whole of it).
func (s *State) evidencePickKeepsOpen(p uint8, a Action) bool {
	pl := &s.pl[SeatIx(p)]
	sel := s.g.evSel
	for i := 0; i < int(pl.graveN); i++ {
		if pl.grave[i] == Obj(a.Source()) {
			sel |= 1 << i
			break
		}
	}
	return sel != s.evAllMask(p)
}

// payPickKeepsOpen: a resolution payment's picks (applyResolveGen's
// raGenPayPick arm) are one gorge KChoose, Min=Max=N (an unless / if-you-do
// cost's exile, discard, return, sacrifice, tap or waterbend pick): the N-th
// pick closes it. A tapXType<X/Spec> pick (gorge one KChoose, Min 0) closes at
// Done or when no other candidate is left; a counter-kind pick and a single
// blight, behold or reveal pick are asks of their own.
func (s *State) payPickKeepsOpen(k *prep, a Action) bool {
	switch z := s.g.pickZ; {
	case z == kop.PaySubCounter, z == payPickBlight, z == payKindBehold, z == payKindReveal:
		return false
	case s.tapXVarPick(k):
		return a.Kind() == AkChoose && s.countUntapped(k, s.g.pickP, s.genPickFilter(k), s.resSrcSlot(k)) > 1
	}
	return a.Kind() == AkChoose && s.g.pickLeft > 1
}

// buildPickReposes: a pick of a stage that only records it (convoke /
// improvise, delve, a waterbend part) is one gorge multi-select, closed by
// Done or by the pick after which the stage poses nothing (gorge's Max). The
// pick is applied, the stage's pose is run on a scratch decision, and the
// build record and the stall latch are restored; ok is false for any other
// stage.
func (s *State) buildPickReposes(k *prep, a Action) (open, ok bool) {
	b := s.bld()
	switch {
	case b.stage == bsConvoke, b.stage == bsDelve, b.stage == bsTapCost && b.pickK == pkWaterbend:
	default:
		return false, false
	}
	if a.Kind() != AkChoose {
		return false, true
	}
	saved, stalled := *b, s.g.stalled
	s.applyBuild(k, a)
	var d Decision
	switch saved.stage {
	case bsConvoke:
		open = s.convokeOptions(k, &d)
	case bsDelve:
		open = s.delveOptions(k, &d)
	default:
		open = s.waterbendOptions(k, &d)
	}
	*b, s.g.stalled = saved, stalled
	return open, true
}

// costDiscardPicked is the build's discard picks so far (discardPartTwo's
// count).
func (s *State) costDiscardPicked() int {
	n := 0
	for i := 0; i < int(s.bld().pickN); i++ {
		if s.bld().pickKs[i] == pkDiscard {
			n++
		}
	}
	return n
}

// rcaPickKeepsOpen: with a's kind recorded, rcaStep asks again (a counter
// left to remove, and two kinds present or an UpTo$ Done).
func (s *State) rcaPickKeepsOpen(k *prep, a Action) bool {
	r := &s.res
	in := &s.prog(k)[r.pc]
	if in.Ext() == kop.ExtPutCounterChoice || in.Ext() == kop.ExtPutCounterExisting {
		return false // the put-counter asks ride the same ask code, one pick each
	}
	sl := s.objRef(k, in.Obj)
	if sl == NoSlot || r.left <= 1 || int(r.peekN) >= len(r.peek) {
		return false
	}
	n0 := r.peekN
	r.peek[n0] = Obj(a.Mode()) // code-ok: a counter kind, as rcaStep records it
	r.peekN++
	var kinds ctrHeld
	n := s.rcaKinds(sl, &kinds)
	r.peekN = n0
	return n > 1 || n == 1 && in.C&1 != 0 // seat-ok: an instruction flag bit
}

// queuedAskHead is the as-enters ask queue's head while its answer is the
// pending one (ctlGenAsk, or a resolution's raGenEnterAsk).
func (s *State) queuedAskHead() (askRec, bool) {
	if s.g.nask == 0 || s.ctl != ctlGenAsk && (s.ctl != ctlResolve || s.res.ask != raGenEnterAsk) {
		return askRec{}, false
	}
	return s.g.ask[0], true
}

// uncountRequeued takes back the count of an answer that put its queued ask
// back at the head for the next pick of the same gorge decision
// (requeueAskHead): a Devour's next sacrifice (gorge one KChoose, closed by
// Done or the last eligible permanent) or Grimdancer's second counter kind
// (gorge one Min=Max=2 KChoose).
func (s *State) uncountRequeued(was askRec, queued bool) {
	if !queued || s.g.nask == 0 {
		return
	}
	h := &s.g.ask[0]
	if h.sl != was.sl || h.card != was.card || h.ab != was.ab || h.pc != was.pc {
		return
	}
	if was.kind == akCtrPick && h.kind == akCtrPick2 ||
		was.kind == akDevour && h.kind == akDevour && h.ts == was.ts+1<<askDevourShift {
		s.Decisions--
	}
}

// teamworkPickKeepsOpen: the Teamwork tap election is one gorge KChoose (Min 1,
// AllowNone, MinSum N); teamworkOptions poses again while an untapped
// creature other than the picks is left (Done alone once the power is met),
// so the pick of o keeps it open unless o was the last one.
func (s *State) teamworkPickKeepsOpen(k *prep, o Obj) bool {
	b := s.bld()
	if int(b.pickN)+1 >= len(b.picks) {
		return false
	}
	for m := s.ctrlM[b.e.ctrl]; m.any(); m = m.rest() {
		sl := m.first()
		if po := s.perms[sl].obj; po != o && !s.picked(po) && s.perms[sl].flags&pfTapped == 0 && s.isCreature(k, sl) {
			return true
		}
	}
	return false
}

package dirac

// The resolution asks beyond resolvePickKeepsOpen's (searchapi.go) that the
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
	case raCostEvidence: // gorge KChoose of the graveyard cards collected (applyAskCostEvidence)
		return a.Kind() != AkDone && s.evidencePickKeepsOpen(s.g.pickP, a)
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

package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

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
		if in.C&0x200 != 0 {
			// the RemoveCounter Choices$ form, one gorge counter_pick (answerRmctr)
			return a.Kind() != AkDone && r.left > 1 && s.rmctrPickKeepsOpen(k, in, a)
		}
		return a.Kind() != AkDone && r.left > 1 && s.prolifPickKeepsOpen(k, a, true)
	case raKsr: // a declaration's retarget picks, one gorge ask per declaration (applyAskStackRewrite)
		return a.Kind() == AkChoose && s.ksrPickKeepsOpen(k, a)
	case raGenReplOrder:
		// a parked noncombat sacrifice body (gorge one KChoose of the picks
		// owed): the pick that leaves no more eligible than owed closes it
		// (replBodyNCAnswer)
		nc := &s.g.nc
		return nc.body == bodySac && nc.left > 1 && s.bodySacLeft(k, nc.hc) > int(nc.left)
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
	case raGenDistPick: // gorge KChoose, Min 1 Max min(total, eligible): Done, the Max-th pick or the last creature closes it (applyAskDistPick)
		return a.Kind() == AkChoose && s.g.pickLeft > 1 && bits.OnesCount32(s.g.lookSel)+1 < int(s.g.nlook)
	case raGenWinTap:
		return s.winTapFirstOfTwo(k)
	case raDrawUpto: // gorge KChoose "draw_upto": Done or the last card closes it (drawUptoAnswer)
		return a.Kind() != AkDone && r.peekN < uint8(len(r.peek)) && r.peekN+1 < r.left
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

// multiSacAtomLeft is the units of a multi-sacrifice program's current Sac
// atom still owed (multiSacCands' walk).
func (s *State) multiSacAtomLeft(prog []kop.CostAtom) int {
	var used [multiSacMax]Obj
	u := s.multiSacPicks(&used)
	for ai := range prog {
		if at := &prog[ai]; at.K == kop.CostAtomSac && at.F != 0 {
			if u < int(at.N.N) {
				return int(at.N.N) - u
			}
			u -= int(at.N.N)
		}
	}
	return 0
}

// genAskPickKeepsOpen: the picks of an ask parked at ctlGenAsk. A Static
// Orb style untap cap's keep-tapped election (untapCapOptions) is one gorge
// KChoose, Min=Max the excess: the pick after which no more than the cap's
// count is left tapped closes it.
func (s *State) genAskPickKeepsOpen(k *prep, a Action) bool {
	if a.Kind() != AkChoose {
		return false
	}
	if s.drawBodyAsked() {
		// a parked draw body's Dig ask runs the resolution's ask walk
		// (drawBodyAnswer -> applyResolve), so its picks keep it open exactly
		// as a resolving Dig's do: the rest's arrange is one gorge KArrange,
		// not one decision per arranged card (resolvePickKeepsOpen)
		return s.resolvePickKeepsOpen(k, a)
	}
	if !s.g.untapOn {
		// the frozen combat walk's sacrifice body (replBodyCombatAnswer), as
		// the noncombat one
		ro := &s.g.ro
		return !s.entryAsked(k) && ro.bdy == bodySac && ro.left > 1 && s.bodySacLeft(k, ro.p) > int(ro.left)
	}
	if s.g.untapSl != NoSlot {
		return false
	}
	filter, limit, src, ctrl, ok := s.untapAdjustCap(k)
	if !ok {
		return false
	}
	var ord [MaxPerm]Slot
	n := s.battlefieldOrder(s.active, s.ctrlM[s.active], ord[:], 0)
	return len(s.untapAdjustCands(k, ord[:n], filter, src, ctrl))-1 > limit
}

// rmctrPickKeepsOpen: with a's creature recorded, answerRmctr asks again.
func (s *State) rmctrPickKeepsOpen(k *prep, in *kop.Instr, a Action) bool {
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
	open := s.rmctrOptions(k, in, &d) > 0
	r.peekN = n
	*slot = was
	return open
}

// ksrPickKeepsOpen: with a recorded, the declaration's places are not yet
// full (applyAskStackRewrite).
func (s *State) ksrPickKeepsOpen(k *prep, a Action) bool {
	r := &s.res
	if int(r.peekN) >= len(r.peek) {
		return true // a capacity stall: the ask stands
	}
	idx, d := int(r.left)-1, int(r.chosen)
	must := s.prog(k)[r.pc].C&1 == 0 // seat-ok: an instruction flag bit
	n := r.peekN
	wasP, wasA := r.peek[n], r.arr[n]
	r.peek[n], r.arr[n] = Obj(d), Obj(a.Source())
	r.peekN++
	var old, buf [MaxOptions]TCode
	limit := min(s.copySlotTargets(&s.stack[idx], d, &old), s.ksrOffered(k, idx, d, must, &buf))
	open := s.ksrPicksFor(d) < limit
	r.peekN = n
	r.peek[n], r.arr[n] = wasP, wasA
	return open
}

// winTapFirstOfTwo: a window tap-another source's pick is one gorge "tapcost"
// KChoose; a two-permanent source's first pick keeps it open (winTapPick).
func (s *State) winTapFirstOfTwo(k *prep) bool {
	return !k.exileGOf(s.cardAt(s.g.winSrc)) && s.winTapN(k, s.g.winSrc) == 2 && s.g.winFirst == 0
}

// castWinTapKeepsOpen: the cast window's tap-another pick (applyCastWinTap);
// its colour asks are single picks.
func (s *State) castWinTapKeepsOpen(k *prep) bool {
	if s.askColDeferred(k, s.g.winSrc) || s.splitWinColAsk(k, s.g.winSrc) {
		return false
	}
	return s.winTapFirstOfTwo(k)
}

// beholdPickKeepsOpen: a Behold<N/Type> of N > 1 is one gorge "beholdcost"
// KChoose, Min=Max=N; the kernel records a pick per answer (answerBehold) and
// beholdOptions poses the next one unless N are made or exactly the owed
// candidates are left (taken unasked). The pick is recorded for the count and
// the build restored.
func (s *State) beholdPickKeepsOpen(k *prep, a Action) bool {
	b := s.bld()
	cd := &k.t.Cards[b.e.card]
	if cd.BeholdN <= 1 || int(b.pickN) >= len(b.picks) {
		return false
	}
	saved := *b
	s.recordPick(Obj(a.Source()))
	left := int(cd.BeholdN) - s.beholdPicks()
	open := left > 0 && s.beholdCands(k, b.e.ctrl, b.e.card, b.e.obj, nil) > left
	*b = saved
	return open
}

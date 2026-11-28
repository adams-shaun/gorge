package dirac

// linkRetKind is the as-enters ask an until-leaves return of card c parks on
// with the card still in exile (returnLinked): its recorded as-enters choice
// (enterChoiceKind), else the Unleash counter election (kw_unleash.go; CR
// 614.12a, 702.98a, 610.3), which gorge asks before the returning card moves.
// 0: the card enters unasked.
func (s *State) linkRetKind(k *prep, c CardID) uint8 {
	if kind := s.enterChoiceKind(k, c); kind != 0 {
		return kind
	}
	return s.unleashPreKind(k, c)
}

// linkRetMayPark reports whether a returning card's as-enters ask can park a
// resolution here: no other pre-entry ask is held and the resolution's ask
// slot is free. It is free when empty, while a cost pick or a top/bottom
// answer is being applied, and when it still names the spent park of the
// batch's previous return (resumeReturns, run from that answer): gorge asks
// each returning card in turn with it still in exile (CR 614.12a, 610.3d).
func (s *State) linkRetMayPark() bool {
	if !s.res.active || s.g.pre.state != 0 {
		return false
	}
	switch s.res.ask {
	case raNone, raGenPayPick, raGenTopBottom, raGenRetChoice:
		return true
	}
	return false
}

// holdFrom keeps the returns behind source i's parked ask (of n held sources,
// controllers ctrl) in retHeld: the rest of source i's own links (returnLinked
// stops at the park; Temporary Lockdown returns many cards), then the sources
// after it. gorge's sweep suspends on the ask, so those cards stay in exile and
// ask in turn, and the batch's enters checks wait for the last one (CR 614.12a,
// 610.3d). The frame stays open even with nothing left to return.
func (s *State) holdFrom(i, n int, ctrl uint16) {
	from := i + 1
	if s.hasLinks(s.g.retHeld[i]) {
		from = i
	}
	copy(s.g.retHeld[:], s.g.retHeld[from:n])
	s.g.retCtrl = ctrl >> uint(2*from)
	s.g.nretHeld = uint8(n - from)
}

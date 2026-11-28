package dirac

// linkRetKind is the as-enters ask an until-leaves return of card c parks on
// with the card still in exile (returnLinked): its recorded as-enters choice
// (enterChoiceKind), else the Unleash counter election (kw_unleash.go; CR
// 614.12a, 702.86a, 610.3), which gorge asks before the returning card moves.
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

package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// The enters checks of a permanent whose as-enters election is queued (a shock
// land's pay-life, a reveal land's reveal): gorge runs the election inside the
// move and matches the entry's triggers once it is answered, so an "enters
// tapped" watcher (Amulet of Vigor, Tiller Engine) sees the land the declined
// election tapped (CR 603.6a, 614.1c). The checks wait on the queued ask
// (askETBDeferred) and deferredETBFire runs them after the answer.

// A deferred land play's queued ask carries the play's walk: askETBLandPlayed
// says the answer runs the land play's one walk over its ETB and LandPlayed
// lines (trig_modes.go landPlayedWalk), and the play's origin zone sits in the
// askETBFrom bits.
const (
	askETBLandPlayed  uint16 = 1 << 14
	askETBFromShift          = 8
	askETBFromMask    uint16 = 0xF << askETBFromShift
	askETBDeferredAll        = askETBDeferred | askETBLandPlayed | askETBFromMask
)

// deferETBToElection marks the as-enters election the entry at sl queued (asks
// n0 onwards), or the choice that opens its ask-then-elect chain, and reports
// whether its enters checks wait for the answer.
func (s *State) deferETBToElection(k *prep, sl Slot, n0 uint8) bool {
	for i := n0; i < s.g.nask; i++ {
		a := &s.g.ask[i]
		if a.sl == sl && (a.kind == akPayLife || a.kind == akReveal || s.shockChainOpener(k, a)) {
			a.ts |= askETBDeferred
			return true
		}
	}
	return false
}

// deferLandPlayedToElection is deferETBToElection for a land play on a board
// with LandPlayed lines: those wait too (gorge emits land_played after the
// election), and the answer walks them with the ETB lines.
func (s *State) deferLandPlayedToElection(k *prep, sl Slot, n0 uint8, from kop.Zone) bool {
	if !s.deferETBToElection(k, sl, n0) {
		return false
	}
	for i := n0; i < s.g.nask; i++ {
		if a := &s.g.ask[i]; a.sl == sl && a.ts&askETBDeferred != 0 {
			a.ts |= askETBLandPlayed | uint16(from)<<askETBFromShift&askETBFromMask
		}
	}
	return true
}

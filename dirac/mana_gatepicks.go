package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// commitGateEval evaluates a mana ability's activation gate with the
// payment's committed picks back on the battlefield. A payment window hides a
// convoking, waterbending or tap-cost permanent from s.occ so it cannot also
// be tapped for mana, but it has not left: it still counts for a gate such as
// Metalcraft (CR 702.51a, 601.2g; gorge's window reads the whole
// battlefield). Without this Mox Opal went dead under a convoked artifact
// creature and the cast reversed before any mana ability was activated.
func (s *State) commitGateEval(k *prep, cond kop.CondID, cx evalCtx) bool {
	if !s.buildLive() || !s.committedPicks() {
		return s.condEval(k, cond, cx)
	}
	var back slotMask
	for i := 0; i < int(s.bld().pickN); i++ {
		if pk := s.bld().pickKs[i]; pk != pkTapX && pk != pkWaterbend && !isConvokePick(pk) {
			continue
		}
		if o := s.bld().picks[i]; s.objs[o].zone == kop.ZoneBattlefield {
			back = back.with(s.objs[o].slot)
		}
	}
	occ := s.occ
	s.occ = s.occ.or(back)
	ok := s.condEval(k, cond, cx)
	s.occ = occ
	return ok
}

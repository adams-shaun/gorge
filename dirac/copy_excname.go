package dirac

// copyExcName is slot sl's name copy exception (CR 707.9b, 707.2): the
// NameCard (CardID+1) of the last of its fxCopyExc records naming one, 0 when
// none does. "Becomes a copy of X, except its name is N" (Irma, Part-Time
// Mutant; gorge effects/clone.go NewName$, folded into the copy's basis face)
// names the copy in layer 1, under every layer-3 rename, and a copy of the
// copy inherits the record (copyExcAdd). FeatNameCard and walkName seed their
// layer-3 scan with it.
func (s *State) copyExcName(k *prep, sl Slot) uint16 {
	if !s.fxM.has(sl) || DebugCopyExcNameOff {
		return 0
	}
	nc := uint16(0)
	for i := 0; i < int(s.g.nfx); i++ {
		if r := &s.g.fx[i]; r.sl == sl && r.kind == fxCopyExc {
			if n := k.t.Overrides[r.r.idx-1].NameCard; n != 0 {
				nc = n
			}
		}
	}
	return nc
}

// DebugCopyExcNameOff is TestCloneNameMutation's switch: a copy's name
// exception is ignored, so the copy keeps the copied card's name.
var DebugCopyExcNameOff bool

// CopyExcNameStats counts, for TestCloneNameLockstep, the copies made with
// a name exception of their own (Named) and the copies that took one from
// their template's records (Inherited: a copy of a renamed copy).
type CopyExcNameStats struct{ Named, Inherited int }

// DebugCopyExcNameStats, when set, is filled by copyExcAdd.
var DebugCopyExcNameStats *CopyExcNameStats

// copyExcNameCount is copyExcAdd's DebugCopyExcNameStats count.
//
//go:noinline
func (s *State) copyExcNameCount(k *prep, src Slot, idx uint8) {
	if idx != 0 && k.t.Overrides[idx-1].NameCard != 0 {
		DebugCopyExcNameStats.Named++
	}
	if src != NoSlot && s.copyExcName(k, src) != 0 {
		DebugCopyExcNameStats.Inherited++
	}
}

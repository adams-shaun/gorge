package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// The face-down may-look exile of a Dig (CR 406.3: cards
// exiled face down are turned up only by an effect that says so, CR 406.3a-b).
// A Dig into exile with ExileFaceDown$ and WithMayLook$ (kop.DigFaceDown) goes
// through gorge's applyMoveFaceDown (engine/effects/zone_change.go:1286-1335,
// called by the Dig mover's emitEntryMove): the move is stamped
// exiled_with_face_down_maylook, the looker the resolving controller, and the
// fold (engine/events/apply_zone.go:222-240) sets Object.FaceDown, MayLookPlayer
// and ExiledWith. Every later move clears them (apply_zone.go:144-150). The
// lockstep projection carries FaceDown on an exiled object (dirac/oracle
// project.go FFaceDown), so the mark is state, not a view.
//
// It rides the exiled-with link pool (zone_exiledwith.go) as two flag bits of
// the osExw record (zone_objsets.go): exwFace (the card is exiled face down)
// and exwLook1 (the looker is player 1). No State byte. exwLook1 records seats
// 0 and 1 only, and nothing reads it: no decision and no projection asks who
// the looker is (the projection reads exwFace alone, faceDownExiled; the may
// play is the MayPlay record's own player), and exwLeaveExile (zone_exiledwith.go) only clears it. A
// four-seat looker at seat 2 or 3 (a library search into exile face down,
// zone_exilefacedownmove.go) is therefore exact without a wider record. Readers that gorge
// makes skip a face-down
// object (hasXCost, faceUp, the exile ability walk) are not reached by this
// pool: the kernel lowers no ActivationZone$ Exile ability and no CMC-partial
// filter over exile, so there is no further reader to agree with.

const (
	exwFace  uint8 = 1 << 6 // the card is exiled face down (a Dig's ExileFaceDown$ WithMayLook$)
	exwLook1 uint8 = 1 << 7 // its looker is player 1 (else player 0, or seat 2 or 3); read by nothing
)

// DebugExileFaceUp is the mutation hook (TestExilefdMutation): the Dig's
// face-down exile is skipped, the card stays face up.
var DebugExileFaceUp bool

// ExileFDStats counts the lockstep coverage (TestExilefdLockstep).
type ExileFDStats struct {
	Exiled int // cards exiled face down
	By     [64]int
}

// DebugExileFDStats, when non-nil, accumulates the counters above.
var DebugExileFDStats *ExileFDStats

// faceDownExile marks o, just placed into exile by the resolving Dig src,
// face down with looker. It runs after the placement: exwExile's clearing of
// the reverse links never touches the face bits.
//
//go:noinline
func (s *State) faceDownExile(o, src Obj, looker uint8) {
	if DebugExileFaceUp || s.objs[o].zone != kop.ZoneExile {
		return
	}
	// gorge's fold sets ExiledWith with the face-down mark (apply_zone.go),
	// so the reverse link is live whatever the reading card's text names;
	// exwPut replaces the bits a record holds, so the write restates the
	// reverse bit exwExile put for a source that names ExiledWithSource
	fl := exwFace | exwRev
	if looker == 1 {
		fl |= exwLook1
	}
	s.exwPut(o, src, s.objs[src].ver, fl, -1)
	if st := DebugExileFDStats; st != nil {
		st.Exiled++
		if c := int(s.objs[src].card); c >= 0 && c < len(st.By) {
			st.By[c]++
		}
	}
}

// faceDownExiled: o is in exile face down.
func (s *State) faceDownExiled(o Obj) bool {
	r := s.cold.objSets
	for i := range r {
		if r[i].kind == 0 {
			break
		}
		if rec := &r[i]; rec.o == o && rec.osKind() == osExw && rec.kind&exwFace != 0 {
			return true
		}
	}
	return false
}

// prepExileFD sets anyFaceExile: some program is a Dig with DigFaceDown, or
// a move's ExtExileFaceDown (zone_exilefacedownmove.go).
func prepExileFD(t *kop.Table, g *genPrep) {
	for i := range t.Cards {
		for j := range t.Cards[i].Abilities {
			for _, in := range t.Cards[i].Abilities[j].Prog {
				if in.Op == kop.OpDigEx && in.C>>3&kop.DigFaceDown != 0 || in.Op == kop.OpExt && in.Ext() == kop.ExtExileFaceDown {
					g.anyFaceExile = true
				}
			}
		}
	}
}

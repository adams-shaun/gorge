package dirac

import (
	"sync/atomic"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// DebugGcvOwnerSelf is a mutation switch (oracle tests only; false in normal
// play): a GcToOwner grant gives each permanent to the resolving controller
// instead of to its owner.
var DebugGcvOwnerSelf bool

// GcvOwnerStats counts the GcToOwner lockstep's coverage: owner grants made,
// the ones that moved the permanent, the three-way returns (the owner is
// neither the controller it left nor the resolving player) and the later
// steals of a permanent back under its owner that still carries a control
// record (the case where a later grant layers over the owner record).
var GcvOwnerStats struct {
	Grants, Moves, ThreeWay, ReSteal atomic.Int64
}

// gainControlTo is the player the permanent at sl comes under: with
// kop.GcToOwner (GainControlVariant ChangeController$ CardOwner; gorge
// gainControlVariantCardOwner) its owner, per object (CR 108.3), else the
// one new controller the instruction names.
func (s *State) gainControlTo(in *kop.Instr, sl Slot, to uint8) uint8 {
	if in.B.N&kop.GcToOwner == 0 {
		return to
	}
	if DebugGcvOwnerSelf {
		return s.res.e.ctrl
	}
	p := &s.perms[sl]
	own := s.OwnerOf(p.obj)
	GcvOwnerStats.Grants.Add(1)
	if p.ctrl != own {
		GcvOwnerStats.Moves.Add(1)
		if own != s.res.e.ctrl && p.ctrl != s.res.e.ctrl {
			GcvOwnerStats.ThreeWay.Add(1)
		}
	}
	return own
}

// gcvCountSteal counts a grant to a non-owner of a permanent its owner
// controls under a standing control record (GcvOwnerStats.ReSteal).
func (s *State) gcvCountSteal(sl Slot, to uint8) {
	p := &s.perms[sl]
	if own := s.OwnerOf(p.obj); to != own && p.ctrl == own && s.fxM.has(sl) {
		GcvOwnerStats.ReSteal.Add(1)
	}
}

package dirac

import (
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// TestEachPayerAskedInAPNAPOrder drives an "any (opponent|player) may pay"
// resolution at four seats on a turn that is not seat 0's: execPay opens the
// walk and each decline (payDone) asks the next payer in turn order from the
// active player (CR 101.4), a departed seat skipped (CR 800.4a).
func TestEachPayerAskedInAPNAPOrder(t *testing.T) {
	for _, tc := range []struct {
		name         string
		obj          kop.Ref
		active, ctrl uint8
		gone         []uint8
		want         []uint8
	}{
		{"opponents, controller's turn", kop.RefEachOpponent, 2, 2, nil, []uint8{3, 0, 1}},
		{"opponents, opponent's turn", kop.RefEachOpponent, 1, 2, nil, []uint8{1, 3, 0}},
		{"opponents, a departed seat", kop.RefEachOpponent, 3, 0, []uint8{1}, []uint8{3, 2}},
		{"players", kop.RefEachPlayer, 2, 0, nil, []uint8{2, 3, 0, 1}},
		{"players, departed active seat", kop.RefEachPlayer, 1, 0, []uint8{1}, []uint8{2, 3, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog := []kop.Instr{
				{Op: kop.OpUnlessSwitched, Obj: tc.obj, A: kop.Const(4), C: kop.PayLife | 1<<4},
				{Op: kop.OpGainLife, Obj: kop.RefController, A: kop.Const(1)},
			}
			sc, fc := cmd5HostScen(t, prog)
			s := sc.s
			s.g.nseat = 4
			for p := range 4 {
				s.pl[p].life = 20
			}
			s.active = tc.active
			for _, p := range tc.gone {
				s.pl[p].lost = true
			}
			if s.nSeats() != 4 || s.active == 0 || !sc.k.eachPay {
				t.Fatalf("precondition: %d seats, active %d, eachPay %v; want 4 seats, an active seat other than 0 and an each-payer table", s.nSeats(), s.active, sc.k.eachPay)
			}
			o := sc.perm(fc, tc.ctrl)
			e := stackEntry{kind: seAbility, obj: o, ctrl: tc.ctrl, card: fc, ab: uint8(len(sc.k.t.Cards[fc].Abilities) - 1), trigObj: NoObj}
			s.push(e)
			s.res.e = e
			s.res.pc = 0
			s.runProg(sc.k)
			var asked []uint8
			for range 2 * MaxSeats {
				d := s.Step()
				if d.Kind != DkChoose || d.Sub != ChGenPayMode {
					break
				}
				asked = append(asked, d.Player)
				s.Apply(MakeAction(AkChoose, 0, 0, 0)) // decline
			}
			if !slices.Equal(asked, tc.want) {
				t.Fatalf("active %d, controller %d, departed %v: asked %v, want %v", tc.active, tc.ctrl, tc.gone, asked, tc.want)
			}
			for p := range 4 {
				if s.pl[p].life != 20 {
					t.Fatalf("seat %d is at %d life: every answer was a decline, so nobody pays and the paid body is skipped", p, s.pl[p].life)
				}
			}
		})
	}
}

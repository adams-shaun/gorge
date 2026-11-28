package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
)

// TestMonarchJailLeftCrownerDropsTheMark (CR 610.3b, 800.4a; gorge
// exileUntilOpponentMonarchMet skips a player who left): over four seats an
// ability on the stack is marked when an opponent becomes the monarch. When
// that opponent then leaves the game and the crown passes to the ability's
// controller, the mark drops; when a second opponent also took the crown,
// it stays.
func TestMonarchJailLeftCrownerDropsTheMark(t *testing.T) {
	set := cardsettest.Set(t, "monarchjailcopy")
	deck := []cardset.Entry{{Name: "Grizzly Bears", Count: 1}, {Name: "Palace Jailer", Count: 1},
		{Name: "Plains", Count: 20}}
	for _, tc := range []struct {
		name     string
		crowners []uint8
		want     bool
	}{
		{"the only crowner leaves", []uint8{2}, false},
		{"another crowner stays", []uint8{1, 2}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decks := make([][]cardset.Entry, MaxSeats)
			for p := range decks {
				decks[p] = deck
			}
			tbl, da, err := set.MatchupN(decks)
			if err != nil {
				t.Fatal(err)
			}
			var cds [MaxSeats][]CardID
			for p := range cds {
				cds[p] = da[p]
			}
			s := new(State)
			s.InitN(tbl, cds, MaxSeats, 1, Config{NoElide: true})
			k := s.k()
			if s.duel() || k.gen == nil || !k.gen.uses.has(useMonJail) {
				t.Fatalf("precondition: a four-seat table holding Palace Jailer (duel %v)", s.duel())
			}
			s.active = 0
			s.stack[0] = stackEntry{kind: seTrigger, ctrl: 0}
			s.sp = 1
			for _, p := range tc.crowners {
				s.becomeMonarch(k, p)
			}
			if s.stack[0].flags&sfOppCrowned == 0 {
				t.Fatal("precondition: the opponents' crowning did not mark the ability")
			}
			s.lose(2)
			if !s.out(2) || s.g.mon&15 != 1 {
				t.Fatalf("precondition: seat 2 out (%v) and the crown handed to seat 0 (mon %d)", s.out(2), s.g.mon&15)
			}
			if got := s.stack[0].flags&sfOppCrowned != 0; got != tc.want {
				t.Fatalf("sfOppCrowned = %v after seat 2 left, want %v (crown mask %04b)", got, tc.want, s.stack[0].crown)
			}
		})
	}
}

package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// TestManaLeftPoolStaysAtTheBoundary (CR 500.4, 800.4a; gorge
// finishStepBoundary emits no ManaClear for a player who left): over four
// seats a step boundary empties the pools of the players in the game and
// leaves a departed seat's pool as it was.
func TestManaLeftPoolStaysAtTheBoundary(t *testing.T) {
	set := cardsettest.Set(t, "monarchjailcopy")
	deck := []cardset.Entry{{Name: "Grizzly Bears", Count: 1}, {Name: "Plains", Count: 20}}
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
	s.active, s.step = 0, kop.StepMain1
	s.pl[1].pool[kop.R] = 2
	s.pl[2].pool[kop.R] = 3
	s.lose(2)
	if s.duel() || !s.out(2) || s.out(1) {
		t.Fatalf("precondition: a pod with seat 2 out and seat 1 in (duel %v)", s.duel())
	}
	s.endStep(kop.StepBeginCombat)
	if got := s.pl[1].pool[kop.R]; got != 0 {
		t.Fatalf("seat 1's pool kept %d red at the boundary, want it emptied", got)
	}
	if got := s.pl[2].pool[kop.R]; got != 3 {
		t.Fatalf("departed seat 2's pool = %d red after the boundary, want 3 untouched", got)
	}
}

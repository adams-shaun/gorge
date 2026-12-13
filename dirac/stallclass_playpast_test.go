package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
)

// kfuzz -play-interaction-refused replays a pair the interaction guard refuses
// on its inert table (cardset MatchupInert). Init applies the same initStall
// the guard reads, so without PlayPastInitStall the replay stalls at decision 0
// with the guard's own class and observes nothing; with it the game starts and
// plays to whatever it hides. Serial: it sets the package knob.
func TestPlayPastInitStallStartsTheRefusedTable(t *testing.T) {
	c := stallFlagCases()[0] // StallInfect: Half Infect beside Half Watcher
	deck := func(n string) []cardset.Entry {
		return []cardset.Entry{{Name: n, Count: 1}, {Name: "Vanilla A", Count: 1}}
	}
	start := func() uint8 {
		tbl, da, db, err := c.set.MatchupInert(deck(c.a), deck(c.b))
		if err != nil {
			t.Fatalf("MatchupInert: %v", err)
		}
		defer ReleaseTable(tbl)
		var s State
		s.Init(tbl, da, db, 1, Config{})
		return s.StallReason()
	}
	if why := start(); why != c.reason {
		t.Fatalf("knob off: Init stalls %q, want the guard's %q (the precondition the knob lifts)", StallName(why), StallName(c.reason))
	}
	PlayPastInitStall = true
	t.Cleanup(func() { PlayPastInitStall = false })
	if why := start(); why != StallNone {
		t.Errorf("knob on: Init stalls %q, want the refused table to start", StallName(why))
	}
}

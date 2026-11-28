package search

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
)

// TestPriorityCandsDropGorgeDeclinedX: gorge's payment planner declines an
// {X} cost, so azmcts never offers an X spell's cast at priority (the
// four-seat search mirror's "candidates/priority/kernel-more" rows were
// Shivan Devastator and Magmaquake). At every seat-0 priority decision that
// offers a Shivan Devastator cast beside a Dragonmaster Outcast cast and
// pass, priorityCands keeps the X cast out of the candidates; with the X
// cast as the bot's answer, pass leads the list in its place.
func TestPriorityCandsDropGorgeDeclinedX(t *testing.T) {
	a := []cardset.Entry{
		{Name: "Mountain", Count: 24},
		{Name: "Shivan Devastator", Count: 18},
		{Name: "Dragonmaster Outcast", Count: 18},
	}
	set := cardsettest.Set(t, "cmd5")
	tbl, da, db, err := set.Matchup(a, a)
	if err != nil {
		t.Fatalf("matchup: %v", err)
	}
	sr := landSearcher(tbl, func(*Options) {})
	hits := 0
	for seed := uint64(1); seed <= 40 && hits < 8; seed++ {
		s := dirac.NewConfig(tbl, da, db, seed, dirac.Config{})
		pol := dirac.NewRandomPolicy(seed ^ 0x78636173)
		var d dirac.Decision
		for i := 0; i < 2000 && hits < 8; i++ {
			s.StepInto(&d)
			if d.Kind == dirac.DkNone {
				break
			}
			if d.Player == 0 && d.Kind == dirac.DkPriority && xCastCase(t, sr, s, &d) {
				hits++
			}
			s.Apply(pol.Pick(&d))
		}
	}
	if hits == 0 {
		t.Fatal("no priority decision offered an X cast beside another cast and pass")
	}
}

// xCastCase checks d when it offers an X cast, another cast and pass, and
// reports whether it did.
func xCastCase(t *testing.T, sr *Searcher, s *dirac.State, d *dirac.Decision) bool {
	t.Helper()
	xAt, castAt, passAt := -1, -1, -1
	for i := 0; i < int(d.N); i++ {
		a := d.Options[i]
		switch {
		case a.Kind() == dirac.AkPass:
			passAt = i
		case gorgeDeclinesX(s, d, a):
			xAt = i
		case a.Kind() == dirac.AkCast:
			castAt = i
		}
	}
	if xAt < 0 || castAt < 0 || passAt < 0 {
		return false
	}
	for _, bot := range []int{castAt, xAt} {
		var c dirac.State
		c.CopyFrom(s)
		var pt point
		if !sr.priorityCands(&c, d, bot, MaxCands, &pt) {
			t.Fatalf("bot %d: priority decision with %d options unsearched", bot, d.N)
		}
		for j := 0; j < pt.n; j++ {
			for k := pt.off[j]; k < pt.off[j+1]; k++ {
				if a := dirac.Action(pt.acts[k]); a == d.Options[xAt] {
					t.Fatalf("bot %d: candidate %d is the X cast %v", bot, j, a)
				}
			}
		}
		want := d.Options[bot]
		if bot == xAt {
			want = d.Options[passAt]
		}
		if first := dirac.Action(pt.acts[pt.off[0]]); first != want {
			t.Fatalf("bot %d: first candidate %v, want %v", bot, first, want)
		}
	}
	return true
}

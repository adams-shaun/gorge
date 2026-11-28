package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
)

// TestManabarbsWatchedLandsCastOffer: seat 0 holds Roiling Vortex ({1}{R})
// with an untapped Tainted Peak ({C} only without a Swamp) and an untapped
// Dragonskull Summit ({B} or {R}). Under Manabarbs both lands are
// Taps-deferred sources: the autopay surface does not offer the cast and the
// other surface does, at 3 life and at 40. Without Manabarbs both surfaces
// offer it (CR 601.2g, 605.3b).
func TestManabarbsWatchedLandsCastOffer(t *testing.T) {
	names := []string{"Manabarbs", "Tainted Peak", "Dragonskull Summit", "Roiling Vortex", "Plains"}
	var deck []cardset.Entry
	for _, n := range names {
		c := 1
		if n == "Plains" {
			c = 20
		}
		deck = append(deck, cardset.Entry{Name: n, Count: c})
	}
	tbl, da, _, err := cardsettest.Set(t, "hosted-cmdr").Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]CardID{}
	for _, c := range da {
		id[tbl.Cards[c].Name] = c
	}
	for _, n := range names {
		if _, ok := id[n]; !ok {
			t.Fatalf("precondition: %s is not in the matchup table", n)
		}
	}
	for _, c := range []struct {
		barbs, autopay bool
		want           bool
	}{
		{barbs: true, autopay: true, want: false},
		{barbs: true, autopay: false, want: true},
		{barbs: false, autopay: true, want: true},
		{barbs: false, autopay: false, want: true},
	} {
		for _, life := range []int16{3, 40} {
			sc := newScenTableLib(t, tbl, id["Plains"], Config{NoElide: true, GorgeAutopaySurface: c.autopay})
			if c.barbs {
				sc.perm(id["Manabarbs"], 0)
			}
			lands := []Obj{sc.perm(id["Tainted Peak"], 0), sc.perm(id["Dragonskull Summit"], 0)}
			// With no Swamp or Mountain the Summit enters tapped.
			sc.s.perms[sc.slot(lands[1])].flags &^= pfTapped
			vortex := sc.hand(id["Roiling Vortex"], 0)
			sc.s.pl[0].life = life
			for _, l := range lands {
				if sc.s.perms[sc.slot(l)].flags&(pfTapped|pfSick) != 0 {
					t.Fatalf("precondition: land %d is tapped or sick", l)
				}
				if got := sc.s.tapsDeferred(sc.k, 0, sc.slot(l)); got != c.barbs {
					t.Fatalf("precondition: manabarbs %v: land %d Taps-deferred = %v", c.barbs, l, got)
				}
			}
			d := sc.s.Step()
			if d.Kind != DkPriority || d.Player != 0 {
				t.Fatalf("precondition: decision %d for player %d, want seat 0's priority", d.Kind, d.Player)
			}
			offered, pass := false, false
			for _, a := range d.Options[:d.N] {
				pass = pass || a.Kind() == AkPass
				offered = offered || a.Kind() == AkCast && a.Source() == TCode(vortex)
			}
			if !pass {
				t.Fatalf("precondition: no pass among the options %v", d.Options[:d.N])
			}
			if offered != c.want {
				t.Errorf("manabarbs %v autopay %v life %d: cast offered = %v, want %v; options %v",
					c.barbs, c.autopay, life, offered, c.want, d.Options[:d.N])
			}
		}
	}
}

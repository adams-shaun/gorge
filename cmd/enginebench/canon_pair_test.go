// Tests for the canonical row's two-seat source (pair "pair-common"): two
// non-Commander decks seat a constructed game whose life comes from the start
// line, with no commanders.
package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/internal/xcanon"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// TestCanonPairCommonSeatsAConstructedGame stages the committed workload pair
// A as the only two deck files of a directory (no card or deck names embedded
// here), loads it as pair-common and resolves a two-seat start line.
func TestCanonPairCommonSeatsAConstructedGame(t *testing.T) {
	reg := testutil.CorpusRegistry(t)
	dir := t.TempDir()
	for _, n := range pairs["A"] {
		b, err := os.ReadFile(filepath.Join("testdata", "decks", n+".dck"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n+".dck"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := workload{reg: reg, deckDir: dir, paidManaCensus: true}
	pod, err := w.podForCanon("pair-common")
	if err != nil {
		t.Fatal(err)
	}
	if len(pod.decks) != 2 || len(pod.cmds) != 2 || len(pod.cmds[0]) != 0 || len(pod.cmds[1]) != 0 {
		t.Fatalf("pair-common: %d decks, commanders %v; want 2 decks, none", len(pod.decks), pod.cmds)
	}
	sg := xcanon.StartGame{Schema: 1, Game: 0, Seed: 7, First: 1, Life: 20}
	for s := 0; s < 2; s++ {
		seat := xcanon.StartSeat{Deck: pod.names[s] + ".dck"}
		for i := 0; i < len(pod.decks[s]); i++ {
			if i < 7 {
				seat.Hand = append(seat.Hand, uint16(i))
			} else {
				seat.Library = append(seat.Library, uint16(i))
			}
		}
		sg.Seats = append(sg.Seats, seat)
	}
	d, err := resolveDeal(w, pod, &sg)
	if err != nil {
		t.Fatal(err)
	}
	if d.cfg.Format != rules.FormatConstructed || d.cfg.StartingLife != 20 {
		t.Fatalf("format %v life %d; want constructed at 20", d.cfg.Format, d.cfg.StartingLife)
	}
	for p, c := range d.cfg.Commanders {
		if len(c) != 0 {
			t.Fatalf("seat %d has commanders %v", p, c)
		}
	}
	if d.nDealt != len(pod.decks[0])+len(pod.decks[1]) {
		t.Fatalf("dealt %d objects; want %d", d.nDealt, len(pod.decks[0])+len(pod.decks[1]))
	}
	if _, err := w.podForCanon("A"); err == nil {
		t.Fatal(`podForCanon("A"): want an error naming the accepted pairs`)
	}
}

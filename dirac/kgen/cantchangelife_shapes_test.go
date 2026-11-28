package kgen

import (
	"strings"
	"testing"
)

// TestCantChangeLifeShapes: Teferi's Protection's "your life total can't
// change" lowers as a CantChangeLife static on its next-turn Effect emblem,
// bound to the emblem's player (BanYou), with no refusal; Flare of Fortitude,
// whose Effect grants no protection from everything, keeps the narrower
// refusal naming gorge's swallowed damage (lower_effectcantchangelife.go).
func TestCantChangeLifeShapes(t *testing.T) {
	tp := lowerCorpusCard(t, "Teferi's Protection")
	if len(tp.Refusals) != 0 {
		t.Fatalf("Teferi's Protection refused: %v", tp.Refusals)
	}
	found := 0
	for _, e := range tp.Emblems {
		for _, st := range e.Statics {
			if st.Kind != "CantChangeLife" {
				continue
			}
			found++
			if !e.UntilNextTurn {
				t.Errorf("the CantChangeLife emblem does not last until the next turn: %+v", e)
			}
			if len(st.Flags) != 1 || st.Flags[0] != "BanYou" {
				t.Errorf("CantChangeLife flags %v, want [BanYou]", st.Flags)
			}
		}
	}
	if found != 1 {
		t.Fatalf("Teferi's Protection: %d CantChangeLife statics on its emblems, want 1 (emblems %+v)", found, tp.Emblems)
	}

	ff := lowerCorpusCard(t, "Flare of Fortitude")
	if len(ff.Refusals) == 0 {
		t.Fatal("Flare of Fortitude lowered: its damage to the player is gorge's swallowed Damage event")
	}
	var why []string
	for _, rf := range ff.Refusals {
		why = append(why, rf.Reason)
	}
	if j := strings.Join(why, "; "); !strings.Contains(j, "CantChangeLife without protection from everything") {
		t.Errorf("Flare of Fortitude refusal %q does not name the property", j)
	}
}

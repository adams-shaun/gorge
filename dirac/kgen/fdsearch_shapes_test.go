package kgen

import (
	"slices"
	"strings"
	"testing"
)

// TestFdsearchShapes: a library search into exile face down whose Effect
// lets the searcher look at and play the card (Praetor's Grasp, the target
// opponent's library) lowers with no refusal, as the Search, the face-down
// mark over the found (remembered) set right after it, then the controller's
// while-exiled MayPlay over the remembered card (CR 406.3, 701.23a, 611.2c).
// Before the change the search left ExileFaceDown$ unread. Hoarding Broodlord's
// search is the same shape beside a cast-from-exile Convoke grant gorge reads
// off the exiled card's owner: it keeps that narrower refusal.
func TestFdsearchShapes(t *testing.T) {
	want := []string{"Search", "ExileFaceDown", "MayPlay", "ClearRemembered"}
	c := lowerNamedCard(t, "Praetor's Grasp")
	if len(c.Refusals) != 0 {
		t.Fatalf("Praetor's Grasp refusals = %v, want none", c.Refusals)
	}
	found := false
	for _, a := range c.Abilities {
		var ops []string
		for _, in := range a.Prog {
			ops = append(ops, in.Op)
		}
		if slices.Equal(ops, want) {
			found = true
			if a.Prog[0].C != zExile {
				t.Errorf("the Search's destination is %d, want exile (%d)", a.Prog[0].C, zExile)
			}
		}
	}
	if !found {
		t.Errorf("Praetor's Grasp: no ability program %v", want)
	}
	b := lowerNamedCard(t, "Hoarding Broodlord")
	if len(b.Refusals) != 1 || !strings.Contains(b.Refusals[0].Reason, "cast-from-exile Convoke grant") {
		t.Errorf("Hoarding Broodlord refusals = %v, want the one cast-from-exile Convoke grant refusal", b.Refusals)
	}
}

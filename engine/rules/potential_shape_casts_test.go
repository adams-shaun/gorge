package rules

import "testing"

// TestPotentialShapeCastsNameAnnouncedCosts: the payment build's shape census
// (decision.PotentialShapeCasts) names a hand cast the planner declines for
// its cost's shape and not a plain cost the planner prices. An {X} cost used
// to be the shape example; dd973189f9 made the planner witness an {X} cast at
// its smallest announcement (CR 107.1b), so it is priced like a plain cost and
// no longer a shape cast. A hybrid cost (still declined as cost:hybrid) stands
// in for a declined shape.
func TestPotentialShapeCastsNameAnnouncedCosts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cost  string
		shape bool
	}{{"R/G", true}, {"X R", false}, {"R", false}} {
		e, _, spell := newFixtureDeck(t, 9415, "Name:Census Spark\nManaCost:"+tc.cost+"\nTypes:Instant\nA:SP$ Draw | NumCards$ 1\nOracle:x\n")
		onBoard(t, e, 0, "Name:Census Mountain\nTypes:Land\nA:AB$ Mana | Cost$ T | Produced$ R | SpellDescription$ This land taps for one red.\nOracle:x\n")
		d := ppPriority(t, e)
		e.EnsurePaymentActions()
		if !d.ShapeCastsKnown {
			t.Fatalf("%s: shape census not built", tc.cost)
		}
		if got := containsObjID(d.PotentialShapeCasts, spell); got != tc.shape {
			t.Errorf("%s: in PotentialShapeCasts = %v, want %v (census %v)", tc.cost, got, tc.shape, d.PotentialShapeCasts)
		}
	}
}

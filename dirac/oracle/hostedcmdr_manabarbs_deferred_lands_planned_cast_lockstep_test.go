package oracle

import "testing"

// TestHostedCmdrManabarbsDeferredLandsPlannedCastOffer replays a four-seat
// hosted-cmdr pod that diverged at decision 2591: seat 0's own Manabarbs
// deferred every land tap (CR 605.3b, 601.2g), so gorge's autopay surface
// withheld the plain Harsh Mentor ({1}{R}) cast its planner could not price
// from the census, while the kernel's FeatPlannedCast mirror claimed a
// payment action and listed the cast. The recording plays clean past 2591.
func TestHostedCmdrManabarbsDeferredLandsPlannedCastOffer(t *testing.T) {
	res := hostedCmdrPodReplay(t, "manabarbs_deferred_lands_planned_cast_offer_four_seat_pod", func(*GorgeSide) {})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if res.Decisions <= 2591 {
		t.Fatalf("played %d decisions, want a clean game past 2591 (stall %q)", res.Decisions, res.Stall)
	}
}

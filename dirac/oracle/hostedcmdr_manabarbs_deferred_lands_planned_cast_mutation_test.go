package oracle

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac"
)

// TestManabarbsDeferredLandsPlannedCastMutation drops the deferred-source
// census check FeatPlannedCast gained (dirac.DebugNoDeferCensusCast): the
// kernel then claims the plain cast at decision 2591 that gorge's autopay
// surface withholds, so the recording diverges. That proves the recording
// exercises the check the lockstep replay rests on.
func TestManabarbsDeferredLandsPlannedCastMutation(t *testing.T) {
	if isolate(t) {
		return
	}
	dirac.DebugNoDeferCensusCast = true
	defer func() { dirac.DebugNoDeferCensusCast = false }()
	res := hostedCmdrPodReplay(t, "manabarbs_deferred_lands_planned_cast_offer_four_seat_pod", func(*GorgeSide) {})
	if res.Div == nil {
		t.Fatalf("no divergence with the deferred-source census check dropped: the recording does not exercise it (played %d decisions)", res.Decisions)
	}
	if res.Div.At != 2591 {
		t.Fatalf("diverged at decision %d, want 2591 (the withheld plain cast): %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	t.Logf("diverged at decision %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
}

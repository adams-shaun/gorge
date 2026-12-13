package oracle

import (
	"strings"
	"testing"
)

// Four-seat hosted-cmdr pod 212 (kfuzz -kernel hosted-cmdr -seats 4 -policy
// heuristic -surface autopay -mulligans 0) at decision 1966: p0 holds a
// face-down Thelonite Hermit (morph {3}{G}{G}) beside an opponent's Manabarbs,
// so every land p0 taps for mana is Taps-deferred (CR 601.2g-h, 605.3a).
func TestHostedCmdrHermitTurnUpBudgetLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	const at = 1966
	res := hostedCmdrPodReplay(t, "taps_deferred_turn_up_hermit_four_seat_pod", func(*GorgeSide) {})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions < at {
		t.Fatalf("stall %q after %d decisions, want the recording replayed past %d", res.Stall, res.Decisions, at)
	}
}

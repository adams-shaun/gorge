package oracle

import (
	"strings"
	"testing"
)

// zeroAltKeywordRepro is a four-seat hosted-cmdr pod (kfuzz -kernel
// hosted-cmdr -seats 4 -policy heuristic, pod 186): Darksteel Monolith's
// "pay {0} rather than pay the mana cost" beside Eldritch Immunity's overload
// in hand. A keyword's alternative cast is its own cast mode and takes no
// entry in gorge's alternative-cost list (CR 118.9a: one alternative cost a
// cast), so the {0} cast keeps its place and the two never share an option;
// the kernel stalled instead (zeroaltshared).
const zeroAltKeywordRepro = "zero_alt_beside_keyword_alternative_four_seat_pod"

// zeroAltKeywordAt is the length of the recorded game: its last decision is
// the one the kernel stalled building.
const zeroAltKeywordAt = 2845

func TestHostedCmdrZeroAltBesideKeywordLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	res := hostedCmdrPodReplay(t, zeroAltKeywordRepro, func(*GorgeSide) {})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions <= zeroAltKeywordAt {
		t.Fatalf("stall %q after %d decisions, want a clean game past %d", res.Stall, res.Decisions, zeroAltKeywordAt)
	}
}

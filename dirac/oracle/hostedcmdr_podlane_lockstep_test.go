package oracle

import (
	"strings"
	"testing"
)

// hostedCmdrPodLaneRepros are four-seat hosted-cmdr pods of the evidence lane
// (kfuzz -kernel hosted-cmdr -seats 4 -policy heuristic -seed 1), one row a
// cause the lane found. Each replays clean past at, the decision the recording
// failed at.
var hostedCmdrPodLaneRepros = []struct {
	name string
	at   int
}{
	// CR 118.9a: Darksteel Monolith's {0} alternative beside Eldritch
	// Immunity's overload. A keyword's alternative cast is its own cast mode
	// and takes no entry in gorge's alternative-cost list; the kernel stalled
	// (zeroaltshared).
	{"zero_alt_beside_keyword_alternative_four_seat_pod", 2845},
	// CR 205.3, 113.10: Folk Hero grants a commander "whenever you cast a spell
	// that shares a creature type with this creature". The granted trigger's
	// source is its bearer; the kernel read the spell being cast as the source,
	// so a spell shared a type with itself and the trigger fired.
	{"granted_shares_creature_type_reads_the_bearer_four_seat_pod", 1694},
	// CR 601.2f: Not of This World's reduction counts what its target targets,
	// so gorge's cast planner prices no plan for the printed cost and the
	// autopay surface offers it only from the pool; the kernel listed it.
	{"autopay_target_counting_reduction_offers_no_planned_plain_cast_four_seat_pod", 2387},
	// CR 704.3, 704.5m, 800.4a: a player loses; Curse of Opulence on them
	// goes to the graveyard in the next state-based check, after that check's
	// commander-zone ask, not in the check that makes the loss.
	{"curse_on_a_player_lost_this_pass_waits_for_the_next_four_seat_pod", 2596},
	// CR 601.2g-h, 733.1: Rashmi and Ragavan cast with Inspiring Statuary's
	// improvise. After the pick, the kernel's strand check walked the window
	// greedily (Frontier Bivouac answers {G}, its printed first colour, and no
	// other source makes the {R}) and reversed the cast; gorge's census
	// searches every colour answer, finds the cost payable, and pays it.
	{"stranded_check_window_colour_order_census_pays_four_seat_pod", 816},
	// CR 601.2g, 602.2b, 117.1a: Swiftfoot Boots' equip and Ghalta under
	// Manabarbs (lands Taps-deferred) with Valgavoth out. The prefix search's
	// pass resolves a Manabarbs trigger and Valgavoth's life-loss trigger
	// takes its place: the stack, pool and tapped lands match the node before
	// the pass, so a visited key without the payer's life cut the line and
	// gorge left both plays unoffered; the kernel's pain units listed them.
	{"taps_deferred_prefix_keys_payer_life_four_seat_pod", 1762},
}

func TestHostedCmdrPodLaneLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	for _, row := range hostedCmdrPodLaneRepros {
		t.Run(row.name, func(t *testing.T) {
			res := hostedCmdrPodReplay(t, row.name, func(*GorgeSide) {})
			if res.Div != nil {
				t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
			}
			if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions <= row.at {
				t.Fatalf("stall %q after %d decisions, want a clean game past %d", res.Stall, res.Decisions, row.at)
			}
		})
	}
}

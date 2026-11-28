package oracle

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/events"
)

// Two four-seat hosted-cmdr pods (kfuzz -kernel hosted-cmdr -seats 4 -policy
// heuristic -surface autopay -mulligans 0, pairs 40 and 212) with an
// opponent's Manabarbs on the battlefield: every land the payer taps for mana
// is Taps-deferred, so gorge's planner never lists it and its prefix search
// taps the fewest such lands the play needs before its plain census (the
// payer's non-deferred sources) prices the rest (CR 601.2g-h, 605.3a).
//
//   - turn-up: Broodhatch Nantuko's morph {2}{G} beside Arcane Signet. gorge
//     taps a Plains and Scattered Groves for {W}{W}, and the planner pays {G}
//     from the Signet. The kernel's turn-up probe counted its planner's
//     Taps-deferred second tier as a plan, so it paid the turn-up through the
//     planner alone and tapped a third land, a Mountain, instead of the Signet.
//   - filter: Buried Ruin's {2} beside Ferrous Lake (a filter land under
//     Manabarbs) and Exotic Orchard (a reflected source, a normal census unit).
//     gorge taps one Island and prices the remaining {1} from the Orchard. The
//     kernel's filter search kept tapping, through a Mountain, until the pool
//     alone paid the {2}.
var manabarbsPods = []struct {
	name   string
	at     int    // the decision the recording diverged at
	source string // the non-deferred source gorge's planner pays the rest from
}{
	{"taps_deferred_turn_up_planner_first_tier_four_seat_pod", 1756, "Arcane Signet"},
	{"taps_deferred_filter_prefix_stops_at_plain_planner_four_seat_pod", 1250, "Exotic Orchard"},
	// Cavern of Souls' plain {C} keeps it a gap of Grim Tutor's prefix (gorge's
	// scriptSpendableGaps reads every ability; the restricted one cannot pay a
	// sorcery, CR 106.6): pod 5 of the 400-pod full-surface run, seed 4599576931449550808.
	{"taps_deferred_prefix_keeps_restricted_any_source_plain_gap_four_seat_pod", 1014, "Cavern of Souls"},
}

func TestHostedCmdrManabarbsLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	for _, pod := range manabarbsPods {
		t.Run(pod.name, func(t *testing.T) {
			barbs, paid := false, false
			res := hostedCmdrPodReplay(t, pod.name, func(g *GorgeSide) {
				name := func(e *events.Event) string {
					if o := g.E.G.Obj(e.Obj); o != nil && o.Card != nil && len(o.Card.Faces) > 0 {
						return o.Card.Faces[0].Name
					}
					return ""
				}
				for i := range g.E.L.Events {
					e := &g.E.L.Events[i]
					switch {
					case e.Kind == events.TriggerPush && name(e) == "Manabarbs":
						barbs = true
					case e.Kind == events.Tap && barbs && name(e) == pod.source:
						paid = true // tapped once a land's tap had already triggered Manabarbs
					}
				}
			})
			if !barbs {
				t.Fatalf("no Manabarbs trigger in %d decisions: the recording no longer reaches its board", res.Decisions)
			}
			if !paid {
				t.Fatalf("gorge never tapped %s after a Manabarbs trigger in %d decisions", pod.source, res.Decisions)
			}
			if res.Div != nil {
				t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
			}
			if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions <= pod.at {
				t.Fatalf("stall %q after %d decisions, want a clean game past %d", res.Stall, res.Decisions, pod.at)
			}
		})
	}
}

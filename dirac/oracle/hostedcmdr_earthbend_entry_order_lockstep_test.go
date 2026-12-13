package oracle

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// earthbendReturnRepro is a four-seat hosted-cmdr pod (kfuzz -kernel
// hosted-cmdr -seats 4 -policy heuristic, pod 45, full surface): a land
// animated by Earthbend dies and its leave-keyed delayed trigger returns it
// to the battlefield tapped (CR 701.66a, gorge's __kwEarthbendReturn) while
// Spelunking's "lands you control enter untapped" also applies. The kernel
// moved the card without posing gorge's CR 616.1 order ask (the
// earthbendReturn route, act_earthbend.go), so it stalled at the replacement
// decision after the ability resolved.
const earthbendReturnRepro = "earthbend_return_entry_order"

// earthbendReturnAt is the canonical decision the recording stalled at before
// the fix; the game must replay past it.
const earthbendReturnAt = 1522

// multiTargetReturnRepro is the same four-seat hosted-cmdr pool (pod 366, full
// surface, one mulligan): Lord Windgrace's -3 returns two target land cards
// from a graveyard to the battlefield, and the loop moved the second target
// before the first target's CR 616.1 order ask was answered. The first target
// entered tapped beside Spelunking while the kernel had already run past it.
const multiTargetReturnRepro = "multi_target_return_entry_order"

// multiTargetReturnAt is the canonical decision the recording stalled at
// before the fix.
const multiTargetReturnAt = 1543

// TestHostedCmdrEarthbendReturnLockstep: the earthbent land returns and the
// pod replays past the replacement ask with every projection equal.
func TestHostedCmdrEarthbendReturnLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	returned := false
	res := hostedCmdrPodReplay(t, earthbendReturnRepro, func(g *GorgeSide) {
		for i := range g.E.L.Events {
			e := &g.E.L.Events[i]
			if e.Kind == events.MoveZone && e.From == state.ZGraveyard && e.To == state.ZBattlefield &&
				hostedCmdrCardName(g, e.Obj) == "Underground Mortuary" {
				returned = true
			}
		}
	})
	if !returned {
		t.Fatalf("gorge never returned the earthbent land in %d decisions: the lockstep proves nothing", res.Decisions)
	}
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions < earthbendReturnAt {
		t.Fatalf("stall %q after %d decisions, want a clean game to %d", res.Stall, res.Decisions, earthbendReturnAt)
	}
}

// TestHostedCmdrMultiTargetReturnLockstep: both targets of the two-target
// return enter (the first target's order ask no longer strands it) and the pod
// replays with every projection equal.
func TestHostedCmdrMultiTargetReturnLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	var rockfall, savage bool
	res := hostedCmdrPodReplay(t, multiTargetReturnRepro, func(g *GorgeSide) {
		for i := range g.E.L.Events {
			e := &g.E.L.Events[i]
			if e.Kind != events.MoveZone || e.From != state.ZGraveyard || e.To != state.ZBattlefield {
				continue
			}
			switch hostedCmdrCardName(g, e.Obj) {
			case "Rockfall Vale":
				rockfall = true
			case "Savage Lands":
				savage = true
			}
		}
	})
	if !rockfall || !savage {
		t.Fatalf("gorge returned Rockfall Vale=%v Savage Lands=%v in %d decisions: the lockstep proves nothing",
			rockfall, savage, res.Decisions)
	}
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions < multiTargetReturnAt {
		t.Fatalf("stall %q after %d decisions, want a clean game to %d", res.Stall, res.Decisions, multiTargetReturnAt)
	}
}

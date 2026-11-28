package oracle

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// sacSourceReflTableRepro is a four-seat hosted-cmdr pod (kfuzz -kernel
// hosted-cmdr -seats 4 -policy heuristic -mulligans 1, pod 355 of the slice
// before it dropped the "Name Sticker" Goblin): the Rakdos seat holds two
// untapped Swamps, a Treasure, Cavern of Souls and three Goblins, Skirk
// Prospector among them, so only a sacrificed Goblin pays Rakdos, the Muscle
// {2}{B}{B}{R} from the command zone (CR 601.2g). The pool's table holds
// reflected mana cards, none on this board, and the kernel handed the board to
// its reflected search, which activates no sacrifice source: the cast was not
// offered. The recording's last action casts Rakdos.
const sacSourceReflTableRepro = "sacrifice_mana_beside_any_colour_gap_reflected_table_four_seat_pod"

// sacSourceReflTableAt is the decision the recording diverged at.
const sacSourceReflTableAt = 1103

func TestHostedCmdrSacSourceOnReflectedTableLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	cast := false
	res := hostedCmdrPodReplay(t, sacSourceReflTableRepro, func(g *GorgeSide) {
		for i := range g.E.L.Events {
			e := &g.E.L.Events[i]
			if e.Kind != events.PutOnStack || e.From != state.ZCommand {
				continue
			}
			if o := g.E.G.Obj(e.Obj); o != nil && o.Card != nil && len(o.Card.Faces) > 0 && o.Card.Faces[0].Name == "Rakdos, the Muscle" {
				cast = true
			}
		}
	})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Decisions <= sacSourceReflTableAt+1 {
		t.Fatalf("stall %q after %d decisions, want a clean game past %d", res.Stall, res.Decisions, sacSourceReflTableAt+1)
	}
	// The precondition: the recorded cast was made, so its payment ran in lockstep.
	if !cast {
		t.Fatalf("gorge never cast Rakdos, the Muscle from the command zone in %d decisions", res.Decisions)
	}
}

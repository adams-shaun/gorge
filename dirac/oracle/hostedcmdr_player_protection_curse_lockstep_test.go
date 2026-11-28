package oracle

import (
	"sync/atomic"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/events"
)

// TestHostedCmdrCurseOnProtectedPlayer plays a player Aura (Curse of
// Opulence) against The One Ring decision by decision against gorge: a player
// who gains protection from everything can't stay enchanted, so the Curse is
// put into its owner's graveyard as a state-based action (CR 702.16c, 704.5m).
func TestHostedCmdrCurseOnProtectedPlayer(t *testing.T) {
	deck := []cardset.Entry{
		{Name: "Curse of Opulence", Count: 12}, {Name: "The One Ring", Count: 8},
		{Name: "Mountain", Count: 20},
	}
	var fell atomic.Bool
	policy := func(seed uint64) Policy {
		pol := castFirstPolicy(seed)
		return PolicyFunc(func(c *PickCtx) Canon {
			if c.G != nil && !fell.Load() {
				for i := range c.G.E.L.Events {
					if e := &c.G.E.L.Events[i]; e.Kind == events.MoveZone && e.Text == "illegal player attachment" {
						fell.Store(true)
					}
				}
			}
			return pol.Pick(c)
		})
	}
	if n := lockstepRunPolicy(t, "hosted-cmdr", [2][]cardset.Entry{deck, deck}, 16, false, nil, nil, policy); n != 0 {
		t.Fatalf("%d diverged", n)
	}
	if !fell.Load() {
		t.Error("no Curse fell off a protected player: the lockstep proves nothing about the state-based action")
	}
}

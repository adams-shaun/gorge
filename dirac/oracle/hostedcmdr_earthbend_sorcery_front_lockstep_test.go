package oracle

import (
	"sync/atomic"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
)

// TestHostedCmdrEarthbendSorceryFrontStaysPut earthbends a modal double-faced
// land whose front face is a sorcery (Bala Ged Sanctuary under Ba Sing Se)
// decision by decision against gorge: when it dies, the earthbend return finds
// a sorcery card, which can't enter the battlefield, so it stays in the
// graveyard (CR 400.4a, 712.8a).
func TestHostedCmdrEarthbendSorceryFrontStaysPut(t *testing.T) {
	deck := []cardset.Entry{
		{Name: "Ba Sing Se", Count: 10}, {Name: "Bala Ged Recovery", Count: 14},
		{Name: "Forest", Count: 10}, {Name: "Beast Whisperer", Count: 6},
	}
	var returned atomic.Bool
	policy := func(seed uint64) Policy {
		pol := castFirstPolicy(seed)
		return PolicyFunc(func(c *PickCtx) Canon {
			if c.G != nil && !returned.Load() {
				for i := range c.G.E.L.Events {
					e := &c.G.E.L.Events[i]
					if e.Counter != "__kwEarthbendReturn" {
						continue
					}
					for _, id := range e.IDs {
						if o := c.G.E.G.Obj(id); o != nil && o.Card != nil && o.Card.Faces[0].Name == "Bala Ged Recovery" {
							returned.Store(true)
						}
					}
				}
			}
			return pol.Pick(c)
		})
	}
	if n := lockstepRunPolicy(t, "hosted-cmdr", [2][]cardset.Entry{deck, deck}, 24, false, nil, nil, policy); n != 0 {
		t.Fatalf("%d diverged", n)
	}
	if !returned.Load() {
		t.Error("no earthbend return named a Bala Ged Sanctuary: the lockstep proves nothing about the sorcery front face")
	}
}

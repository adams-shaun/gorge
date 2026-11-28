package oracle

import (
	"sync/atomic"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/events"
)

// shockTappedWatchers reports which shock-land entries the game has shown an
// "enters tapped" watcher (Amulet of Vigor, Tiller Engine) triggering for:
// a declined pay-life election followed by the watcher's trigger, where the
// entry was a land play (play) or a fetch land's search (fetch).
func shockTappedWatchers(g *GorgeSide) (play, fetch bool) {
	declined, played, searched := false, false, false
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		switch e.Kind {
		case events.ModeChosen:
			if e.Text == "Don't pay" {
				declined, played, searched = true, false, false
			}
		case events.LandPlayed:
			played = declined
		case events.SearchedLibrary:
			searched = declined
		case events.TriggerPush:
			o := g.E.G.Obj(e.Obj)
			if o == nil || o.Face() == nil || o.Face().Name != "Amulet of Vigor" && o.Face().Name != "Tiller Engine" {
				continue
			}
			play = play || played
			fetch = fetch || searched
		case events.Priority:
			// the watchers are pushed before the next priority ask is answered
		case events.TurnChange, events.StepChange:
			declined, played, searched = false, false, false
		}
	}
	return play, fetch
}

// TestHostedCmdrShockLandEntersTappedTrigger plays shock lands beside "enters
// tapped" watchers decision by decision against gorge (CR 614.1c, 603.6a): a
// shock land whose pay-life election is declined enters tapped, so Amulet of
// Vigor and Tiller Engine trigger for it, whether it is played from hand or
// fetched by Verdant Catacombs.
func TestHostedCmdrShockLandEntersTappedTrigger(t *testing.T) {
	deck := []cardset.Entry{
		{Name: "Amulet of Vigor", Count: 6}, {Name: "Tiller Engine", Count: 4},
		{Name: "Overgrown Tomb", Count: 10}, {Name: "Blood Crypt", Count: 8},
		{Name: "Verdant Catacombs", Count: 6}, {Name: "Swamp", Count: 6},
	}
	var play, fetch atomic.Bool
	policy := func(seed uint64) Policy {
		pol := castFirstPolicy(seed)
		return PolicyFunc(func(c *PickCtx) Canon {
			if c.G != nil {
				p, f := shockTappedWatchers(c.G)
				if p {
					play.Store(true)
				}
				if f {
					fetch.Store(true)
				}
			}
			return pol.Pick(c)
		})
	}
	if n := lockstepRunPolicy(t, "hosted-cmdr", [2][]cardset.Entry{deck, deck}, 24, false, nil, nil, policy); n != 0 {
		t.Fatalf("%d diverged", n)
	}
	if !play.Load() {
		t.Error("no watcher triggered for a played shock land that entered tapped: the lockstep proves nothing about the land play")
	}
	if !fetch.Load() {
		t.Error("no watcher triggered for a fetched shock land that entered tapped: the lockstep proves nothing about the search")
	}
}

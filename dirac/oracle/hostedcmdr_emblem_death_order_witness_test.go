package oracle

import (
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// emblemAnsweredDeath reports that gorge asked a replacement order, card then
// died into exile, and no token was made before the next ask: the answer was
// Forgotten Cellar's effect, so Kalitas's "create a Zombie" did not apply.
func emblemAnsweredDeath(card string) func(g *GorgeSide) bool {
	return func(g *GorgeSide) bool {
		asked, exiled := false, false
		for i := range g.E.L.Events {
			e := &g.E.L.Events[i]
			switch {
			case e.Kind == events.DecisionAsk && e.Text == string(decision.KReplacement):
				asked = true
			case asked && e.Kind == events.MoveZone && e.From == state.ZBattlefield && e.To == state.ZExile &&
				hostedCmdrCardName(g, e.Obj) == card:
				exiled = true
			case exiled && e.Kind == events.TokenCreate:
				return false
			case exiled && e.Kind == events.DecisionAsk:
				return true
			}
		}
		return false
	}
}

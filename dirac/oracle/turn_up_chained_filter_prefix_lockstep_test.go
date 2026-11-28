package oracle

import "github.com/adams-shaun/gorge/engine/events"

// turnUpOf: card was turned face up in gorge's finished game (the special
// action's TurnFaceUp event, CR 708.6).
func turnUpOf(card string) func(g *GorgeSide) bool {
	return func(g *GorgeSide) bool {
		for i := range g.E.L.Events {
			e := &g.E.L.Events[i]
			if e.Kind == events.TurnFaceUp && hostedCmdrCardName(g, e.Obj) == card {
				return true
			}
		}
		return false
	}
}

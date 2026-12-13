package oracle

import (
	"github.com/adams-shaun/gorge/bots/searchprobe"
	"github.com/adams-shaun/gorge/engine/state"
)

// redealPins reports whether gorge's redeal of observer's worlds can hold in
// place a hidden card the kernel's deal shuffles (dirac/search doc.go): a
// card the seat's known-card projection places in another seat's hand or in a
// library, or a commander in a library or in another seat's hand
// (searchprobe NewRedealer pins it without the tracker). A seat that has left
// the game is dealt nothing.
func redealPins(g *state.Game, known searchprobe.KnownCards, observer state.PlayerID) bool {
	for _, h := range known.Hands {
		if h.Player != observer && len(h.Cards) > 0 {
			return true
		}
	}
	for _, l := range known.Libraries {
		if len(l.Top)+len(l.Bottom)+len(l.Members) > 0 {
			return true
		}
	}
	for i := range g.Players {
		p := &g.Players[i]
		if p.Lost {
			continue
		}
		for _, id := range p.Commanders {
			o := g.Obj(id)
			if o != nil && (o.Zone == state.ZLibrary || o.Zone == state.ZHand && state.PlayerID(i) != observer) {
				return true
			}
		}
	}
	return false
}

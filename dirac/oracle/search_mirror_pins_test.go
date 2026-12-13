package oracle

import (
	"testing"

	"github.com/adams-shaun/gorge/bots/searchprobe"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestSearchMirrorRedealPins: a differing simulation world is excused only
// where gorge's redeal holds a hidden card in place: a known card in another
// seat's hand or in a library, or a commander in a hidden zone the observer's
// deal covers.
func TestSearchMirrorRedealPins(t *testing.T) {
	card := []searchprobe.Identity{{Name: "Forest"}}
	hand := func(p state.PlayerID) searchprobe.KnownCards {
		return searchprobe.KnownCards{Hands: []searchprobe.KnownHand{{Player: p, Cards: card}}}
	}
	// two seats, seat 1's commander (object 1) in zone z
	game := func(z state.Zone, lost bool) *state.Game {
		return &state.Game{
			Players: []state.Player{{}, {Commanders: []state.ObjID{1}, Lost: lost}},
			Objs:    []state.Object{{ID: 1, Owner: 1, Zone: z}},
		}
	}
	home := game(state.ZCommand, false)
	for _, c := range []struct {
		name     string
		g        *state.Game
		known    searchprobe.KnownCards
		observer state.PlayerID
		want     bool
	}{
		{"nothing known", home, searchprobe.KnownCards{}, 0, false},
		{"own hand", home, hand(0), 0, false},
		{"another hand", home, hand(1), 0, true},
		{"library top", home, searchprobe.KnownCards{Libraries: []searchprobe.KnownLibrary{{Player: 0, Top: card}}}, 0, true},
		{"library member", home, searchprobe.KnownCards{Libraries: []searchprobe.KnownLibrary{{Player: 1, Members: card}}}, 0, true},
		{"commander in a library", game(state.ZLibrary, false), searchprobe.KnownCards{}, 1, true},
		{"commander in another hand", game(state.ZHand, false), searchprobe.KnownCards{}, 0, true},
		{"commander in the own hand", game(state.ZHand, false), searchprobe.KnownCards{}, 1, false},
		{"departed seat's commander", game(state.ZLibrary, true), searchprobe.KnownCards{}, 0, false},
	} {
		if o := c.g.Obj(1); o == nil {
			t.Fatalf("%s: the game holds no commander object", c.name)
		}
		if got := redealPins(c.g, c.known, c.observer); got != c.want {
			t.Errorf("%s: redealPins = %v, want %v", c.name, got, c.want)
		}
	}
}

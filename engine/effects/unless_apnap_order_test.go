package effects

import (
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestUnlessPayersAskedInAPNAPOrder is CR 101.4 at the UnlessPayer$ reader: a
// multi-payer "any (opponent|player) may pay" walk asks the payers in APNAP
// order -- the active player first, then the others in turn order -- never
// from seat 0 whoever is active (Vexing Devil in a four-seat pod).
func TestUnlessPayersAskedInAPNAPOrder(t *testing.T) {
	for _, tc := range []struct {
		name         string
		spec         string
		active, ctrl state.PlayerID
		want         []state.PlayerID
	}{
		{name: "opponents, controller active", spec: "Opponent", active: 1, ctrl: 1, want: []state.PlayerID{2, 3, 0}},
		{name: "opponents, controller not active", spec: "Opponent", active: 2, ctrl: 1, want: []state.PlayerID{2, 3, 0}},
		{name: "opponents, active last seat", spec: "Opponent", active: 3, ctrl: 0, want: []state.PlayerID{3, 1, 2}},
		{name: "players", spec: "Player", active: 1, ctrl: 1, want: []state.PlayerID{1, 2, 3, 0}},
		{name: "players, controller not active", spec: "Player", active: 2, ctrl: 0, want: []state.PlayerID{2, 3, 0, 1}},
	} {
		g := state.NewGame(names(4))
		g.Active = tc.active
		if g.Active == 0 || len(g.Players) != 4 {
			t.Fatalf("%s: precondition: a four-seat game whose active player is not seat 0", tc.name)
		}
		h := &fakeHost{g: g}
		c := NewCtxPtr(0, tc.ctrl, CtxInit{})
		ts, known := unlessPayerTargets(h, c, &cards.SA{Params: map[string]string{"UnlessPayer": tc.spec}})
		var got []state.PlayerID
		for _, p := range ts {
			got = append(got, p.Player)
		}
		if !known || !slices.Equal(got, tc.want) {
			t.Errorf("%s (UnlessPayer$ %s, active %d, controller %d) = %v known=%v, want %v", tc.name, tc.spec, tc.active, tc.ctrl, got, known, tc.want)
		}
	}
}

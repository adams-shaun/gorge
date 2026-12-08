// CR 903.9a / 101.4: when several commanders are owed the command-zone choice
// at one state-based check, the owners choose in APNAP order -- the active
// player first, then the others in turn order -- not in seat order.
package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestCR903_9aCommanderReturnAsksOwnersInAPNAPOrder: a four-seat game with
// seat 2 active; every seat's commander dies to lethal damage in the same
// check. The asks must come 2, 3, 0, 1.
func TestCR903_9aCommanderReturnAsksOwnersInAPNAPOrder(t *testing.T) {
	t.Parallel()
	e, _ := cmdZoneGame(t, [][]string{{tinyCmdSrc}, {tinyCmdSrc}, {tinyCmdSrc}, {tinyCmdSrc}})
	var cmds []state.ObjID
	for p := state.PlayerID(0); p < 4; p++ {
		cmds = append(cmds, fieldCommander(t, e, p, 0))
	}
	e.G.Active = 2
	for _, c := range cmds {
		e.G.Obj(c).Damage = 1 // lethal (CR 704.5g)
	}

	e.checkStateBased()

	var asked []state.PlayerID
	for i := 0; i < 4; i++ {
		d := e.Pending()
		if d == nil || d.Kind != decision.KCommanderZone {
			t.Fatalf("ask %d: pending = %+v, want a commander_zone decision (asked so far %v)", i, d, asked)
		}
		asked = append(asked, d.Player)
		submit(t, e, 0)
	}
	want := []state.PlayerID{2, 3, 0, 1}
	for i := range want {
		if asked[i] != want[i] {
			t.Fatalf("CR 101.4: commander-zone asks came in order %v, want APNAP from the active seat %v", asked, want)
		}
	}
	for _, c := range cmds {
		if z := e.G.Obj(c).Zone; z != state.ZCommand {
			t.Fatalf("accepted commander %v zone = %v, want command", c, z)
		}
	}
}

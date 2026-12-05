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

// TestCR101_4CommanderReturnsMoveAfterEveryAnswer: the CR 903.9a returns are
// one simultaneous set of state-based actions (CR 704.3), and the choices are
// made first, in APNAP order (CR 101.4); then the actions happen together. So
// an owner already answered YES still has the commander in the graveyard when
// the next owner is asked, and every accepted commander moves after the last
// answer.
func TestCR101_4CommanderReturnsMoveAfterEveryAnswer(t *testing.T) {
	t.Parallel()
	e, _ := cmdZoneGame(t, [][]string{{tinyCmdSrc}, {tinyCmdSrc}, {tinyCmdSrc}, {tinyCmdSrc}})
	c3 := fieldCommander(t, e, 3, 0)
	c0 := fieldCommander(t, e, 0, 0)
	e.G.Active = 3
	e.G.Obj(c3).Damage = 1
	e.G.Obj(c0).Damage = 1

	e.checkStateBased()

	d := e.Pending()
	if d == nil || d.Kind != decision.KCommanderZone || d.Player != 3 {
		t.Fatalf("first ask = %+v, want seat 3's commander_zone", d)
	}
	submit(t, e, 0) // seat 3: yes
	d = e.Pending()
	if d == nil || d.Kind != decision.KCommanderZone || d.Player != 0 {
		t.Fatalf("second ask = %+v, want seat 0's commander_zone", d)
	}
	if z := e.G.Obj(c3).Zone; z != state.ZGraveyard {
		t.Fatalf("CR 101.4/704.3: seat 3's commander zone = %v when seat 0 is asked, want graveyard (moves are simultaneous, after every answer)", z)
	}
	submit(t, e, 0) // seat 0: yes
	for _, c := range []state.ObjID{c3, c0} {
		if z := e.G.Obj(c).Zone; z != state.ZCommand {
			t.Fatalf("commander %v zone = %v after the last answer, want command", c, z)
		}
	}
}

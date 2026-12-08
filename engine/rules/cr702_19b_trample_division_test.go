// CR 702.19b / 510.1c: a trampler's damage beyond lethal to its blockers is
// its controller's to divide among the blockers and the player it attacks;
// the engine poses it as the combat damage division, not a fixed assignment.
package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// TestCR702_19bTrampleExcessIsADivision: Colossal Dreadmaw (6/6 trample)
// attacks and Grizzly Bears (2/2) blocks. The Dreadmaw's controller is asked
// to divide 6 damage over [Bears, defending player]: a split may give the
// player a point only when the Bears hold their lethal 2, so the legal splits
// are (2,4) .. (6,0) in lexicographic order, and option 0 is the old fixed
// assignment. Choosing (5, 1) deals 1 to the player.
func TestCR702_19bTrampleExcessIsADivision(t *testing.T) {
	t.Parallel()
	reg := testutil.CorpusRegistry(t)
	e, cfg := combatTriggerBoard(t, reg,
		[]string{"Colossal Dreadmaw"}, nil,
		[]string{"Grizzly Bears"}, nil)
	e.emit(events.Event{Kind: events.TurnChange, Player: 0, Amount: 2})
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepDeclareAttackers})
	maw := findBattlefield(t, e, 0, "Colossal Dreadmaw", 0)
	bears := findBattlefield(t, e, 1, "Grizzly Bears", 0)
	life := e.G.Players[1].Life

	e.askAttackers()
	submitAttackers(t, e, maw)
	submitBlockersOnly(t, e, bears)

	var division *decision.Decision
	tokenBlockingDrive(t, e, func() bool {
		d := e.Pending()
		if d == nil || d.Kind != decision.KChoose {
			return e.G.Step == state.StepEndCombat
		}
		for _, o := range d.Options {
			if o.Kind == "division" {
				division = d
				return true
			}
		}
		return false
	})
	if division == nil {
		t.Fatalf("CR 702.19b: no damage division was posed for the trampler (player life %d -> %d)", life, e.G.Players[1].Life)
	}
	if division.Player != 0 {
		t.Fatalf("division asked of seat %d, want the attacker's controller seat 0", division.Player)
	}
	recips, splits, ok := e.PendingCombatDivision()
	if !ok || len(recips) != 2 || recips[0].Obj != bears || recips[1].Obj != 0 || recips[1].Player != 1 {
		t.Fatalf("recipients = %+v ok=%v, want [Bears, player 1]", recips, ok)
	}
	want := [][]int32{{2, 4}, {3, 3}, {4, 2}, {5, 1}, {6, 0}}
	if len(splits) != len(want) || len(division.Options) != len(want) {
		t.Fatalf("splits = %v, want %v", splits, want)
	}
	for i := range want {
		if splits[i][0] != want[i][0] || splits[i][1] != want[i][1] {
			t.Fatalf("splits = %v, want %v", splits, want)
		}
	}
	if err := e.Submit(decision.Intent{Seq: division.Seq, Player: division.Player, Choices: []int{3}}); err != nil {
		t.Fatalf("submit division: %v", err)
	}
	tokenBlockingDrive(t, e, func() bool { return e.G.Step == state.StepEndCombat || e.G.Players[1].Life != life })
	if got := e.G.Players[1].Life; got != life-1 {
		t.Fatalf("player life %d, want %d (the chosen split sends 1 over the Bears)", got, life-1)
	}
	replayCheck(t, e, cfg)
}

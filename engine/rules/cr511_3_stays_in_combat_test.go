// CR 506.4 / 800.4e / 511.3: a defending player leaving the game during combat
// damage does not remove the attackers from combat.
package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestCR506_4AttackersOfADepartedPlayerStayInCombat: seat 0 attacks seat 1
// (3 life) with a first striker and a regular creature, and seat 2 with a
// third. The first-strike damage kills seat 1; its attackers stay attacking at
// every later priority through the end of combat step, and the regular damage
// pass assigns nothing to the departed player (CR 800.4e).
func TestCR506_4AttackersOfADepartedPlayerStayInCombat(t *testing.T) {
	t.Parallel()
	e := newSeats(t, 3)
	fs := onBoardReady(t, e, 0, "Name:Striker\nManaCost:1\nTypes:Creature Soldier\nPT:3/3\nK:First Strike\nOracle:x\n")
	reg := onBoardReady(t, e, 0, "Name:Grunt\nManaCost:1\nTypes:Creature Soldier\nPT:2/2\nOracle:x\n")
	other := onBoardReady(t, e, 0, "Name:Roamer\nManaCost:1\nTypes:Creature Soldier\nPT:2/2\nOracle:x\n")
	e.emit(events.Event{Kind: events.LifeChange, Player: 1, Amount: -17})
	driveToStep(t, e, 1, 0, state.StepDeclareAttackers)
	e.askAttackers()
	d := e.Pending()
	if d == nil || d.Kind != decision.KAttackers {
		t.Fatalf("expected attackers decision, got %+v", d)
	}
	var choices []int
	for _, o := range d.Options {
		if (o.Obj == fs || o.Obj == reg) && o.Player == 1 || o.Obj == other && o.Player == 2 {
			choices = append(choices, o.Index)
		}
	}
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: choices}); err != nil {
		t.Fatal(err)
	}
	departed, sawDamage := false, false
	for i := 0; i < 200 && e.G.Step <= state.StepEndCombat; i++ {
		d := e.Pending()
		if d == nil {
			e.Advance()
			continue
		}
		if e.G.Players[1].Lost {
			departed = true
		}
		if departed && (e.G.Step == state.StepCombatDamage || e.G.Step == state.StepEndCombat) {
			sawDamage = true
			for _, id := range []state.ObjID{fs, reg, other} {
				o := e.G.Obj(id)
				if !o.IsAttacking {
					t.Fatalf("step %v: %s no longer attacking after seat 1 left (CR 506.4/511.3)", e.G.Step, o.Face().Name)
				}
			}
			if e.G.Obj(fs).Attacking != 1 {
				t.Fatalf("first striker attacks seat %d, want the departed seat 1", e.G.Obj(fs).Attacking)
			}
		}
		pick := []int{0}
		for _, o := range d.Options {
			if d.Kind == decision.KPriority && o.Kind == "pass" {
				pick = []int{o.Index}
			}
		}
		if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: pick}); err != nil {
			t.Fatalf("submit: %v", err)
		}
	}
	if !departed || !sawDamage {
		t.Fatalf("seat 1 never left during damage (departed=%v saw=%v)", departed, sawDamage)
	}
	if got := e.G.Players[1].Life; got != 0 {
		t.Fatalf("departed player's life %d, want 0: the regular pass must assign it no damage (CR 800.4e)", got)
	}
}

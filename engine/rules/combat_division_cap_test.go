// Config.MaxDivisionOptions: the option cap on one attacker's combat damage
// division (CR 510.1c). 0 keeps gorge's 128; a driver that must see every
// ask raises it.
package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// divisionAskedFor blocks one Colossal Dreadmaw (power 6, no trample) with
// five Grizzly Bears (C(10,4) = 210 splits, over the default cap of 128) and
// reports the option count of the division asked, 0 when none is.
func divisionAskedFor(t *testing.T, limit int) int {
	t.Helper()
	reg := testutil.CorpusRegistry(t)
	e, _ := combatTriggerBoard(t, reg,
		[]string{"Colossal Dreadmaw"}, nil,
		[]string{"Grizzly Bears", "Grizzly Bears", "Grizzly Bears", "Grizzly Bears", "Grizzly Bears"}, nil)
	e.maxDivisionOpts = limit
	atk := findBattlefield(t, e, 0, "Colossal Dreadmaw", 0)
	e.emit(events.Event{Kind: events.TurnChange, Player: 0, Amount: 2})
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepDeclareAttackers})
	e.askAttackers()
	submitAttackers(t, e, atk)
	d := e.Pending()
	if d == nil || d.Kind != decision.KBlockers {
		t.Fatalf("expected a blockers decision, got %+v", d)
	}
	var choices []int
	for i := 0; i < 5; i++ {
		b := findBattlefield(t, e, 1, "Grizzly Bears", i)
		for _, o := range d.Options {
			if o.Obj == b && o.Attacker == atk {
				choices = append(choices, o.Index)
			}
		}
	}
	if len(choices) != 5 {
		t.Fatalf("block options for the five bears not found: %+v", d.Options)
	}
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: choices}); err != nil {
		t.Fatalf("submit blockers: %v", err)
	}
	asked := 0
	tokenBlockingDrive(t, e, func() bool {
		p := e.Pending()
		if p == nil || p.Kind != decision.KChoose {
			return e.G.Step == state.StepEndCombat
		}
		for _, o := range p.Options {
			if o.Kind == "division" {
				asked = len(p.Options)
				return true
			}
		}
		return false
	})
	return asked
}

func TestDivisionCapDefaultSkipsAnOverCapDivision(t *testing.T) {
	if got := divisionAskedFor(t, 0); got != 0 {
		t.Fatalf("default cap: a division of %d options was asked, want none (210 > 128)", got)
	}
}

func TestDivisionCapRaisedAsksEveryOption(t *testing.T) {
	if got := divisionAskedFor(t, 1<<20); got != 210 {
		t.Fatalf("raised cap: division asked with %d options, want 210", got)
	}
}

func TestDivisionCapCountSaturatesAtTheLimit(t *testing.T) {
	if got := compositions(15, 3, 128); got != 129 {
		t.Fatalf("compositions(15,3,128) = %d, want 129", got)
	}
	if got := compositions(15, 3, 1<<20); got != 136 {
		t.Fatalf("compositions(15,3,1<<20) = %d, want 136 (C(17,2))", got)
	}
}

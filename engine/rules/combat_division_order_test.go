// Config.CombatDivisionOrder: an opt-in order for the combat damage divisions
// one pass asks (CR 510.1c, CR 702.19b fix none); nil keeps battlefield order.
package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/rules/resolve"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// firstDivisionAttacker blocks each of two Colossal Dreadmaws with its own
// Grizzly Bears, sets the order hook (built from the battlefield-first and
// battlefield-second Dreadmaw), and returns the attacker of the first
// division asked with the battlefield-first and -second Dreadmaw.
func firstDivisionAttacker(t *testing.T, hook func(bfFirst, bfSecond state.ObjID) func(a, b state.ObjID) bool) (first, bf0, bf1 state.ObjID) {
	t.Helper()
	reg := testutil.CorpusRegistry(t)
	e, _ := combatTriggerBoard(t, reg,
		[]string{"Colossal Dreadmaw", "Colossal Dreadmaw"}, nil,
		[]string{"Grizzly Bears", "Grizzly Bears"}, nil)
	m0 := findBattlefield(t, e, 0, "Colossal Dreadmaw", 0)
	m1 := findBattlefield(t, e, 0, "Colossal Dreadmaw", 1)
	for _, id := range e.G.Zone(state.ZBattlefield, 0) {
		if id == m0 || id == m1 {
			if bf0 == 0 {
				bf0 = id
			} else {
				bf1 = id
			}
		}
	}
	if hook != nil {
		e.combatDivisionOrder = hook(bf0, bf1)
	}
	e.emit(events.Event{Kind: events.TurnChange, Player: 0, Amount: 2})
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepDeclareAttackers})
	b0 := findBattlefield(t, e, 1, "Grizzly Bears", 0)
	b1 := findBattlefield(t, e, 1, "Grizzly Bears", 1)

	e.askAttackers()
	submitAttackers(t, e, m0, m1)
	d := e.Pending()
	if d == nil || d.Kind != decision.KBlockers {
		t.Fatalf("expected a blockers decision, got %+v", d)
	}
	var choices []int
	for _, pr := range [][2]state.ObjID{{b0, m0}, {b1, m1}} {
		for _, o := range d.Options {
			if o.Obj == pr[0] && o.Attacker == pr[1] {
				choices = append(choices, o.Index)
			}
		}
	}
	if len(choices) != 2 {
		t.Fatalf("block options for the two pairs not found: %+v", d.Options)
	}
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: choices}); err != nil {
		t.Fatalf("submit blockers: %v", err)
	}
	tokenBlockingDrive(t, e, func() bool {
		p := e.Pending()
		if p == nil || p.Kind != decision.KChoose {
			return e.G.Step == state.StepEndCombat
		}
		for _, o := range p.Options {
			if o.Kind == "division" {
				first = e.combatRound.askAttacker
				return true
			}
		}
		return false
	})
	if first == 0 {
		t.Fatal("no damage division was posed")
	}
	return first, bf0, bf1
}

// The hook puts the battlefield-SECOND attacker first; the first ask follows it.
func TestCombatDivisionOrderHookReordersTheQueue(t *testing.T) {
	t.Parallel()
	first, bf0, bf1 := firstDivisionAttacker(t, func(bfFirst, bfSecond state.ObjID) func(a, b state.ObjID) bool {
		return func(a, b state.ObjID) bool { return a == bfSecond && b == bfFirst }
	})
	if first != bf1 {
		t.Fatalf("hook put %d first, asked %d (battlefield first was %d)", bf1, first, bf0)
	}
}

// nil keeps today's battlefield order.
func TestCombatDivisionOrderNilKeepsBattlefieldOrder(t *testing.T) {
	t.Parallel()
	first, bf0, _ := firstDivisionAttacker(t, nil)
	if first != bf0 {
		t.Fatalf("nil hook asked %d, want the battlefield-first attacker %d", first, bf0)
	}
}

// The resolution kernel's checkpoint restore (resolveBoard.Restore) rebuilds
// the engine from a Clone of S0, which drops every clone:"hook" field. The
// order hook is genesis configuration for the whole lineage, like the taped
// die-roll override, so the restore must keep it: before this, a game whose
// resolution kernel restored once asked every later combat division in
// battlefield order (xengine random seed 23: the hook was set for the first
// division and nil for the rest).
func TestCombatDivisionOrderSurvivesCheckpointRestore(t *testing.T) {
	t.Parallel()
	reg := testutil.CorpusRegistry(t)
	e, _ := combatTriggerBoard(t, reg, []string{"Colossal Dreadmaw"}, nil, []string{"Grizzly Bears"}, nil)
	e.combatDivisionOrder = func(a, b state.ObjID) bool { return a < b }
	cp := asResolve(e).Checkpoint()
	asResolve(e).Restore(&resolve.Checkpoint{S0: cp}, len(e.L.Events))
	if e.combatDivisionOrder == nil {
		t.Fatal("the checkpoint restore dropped Config.CombatDivisionOrder")
	}
}

package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestPrioMemoDepartedPool: a seat that loses holding floating mana keeps
// that pool (CR 800.4a: no step boundary empties a left player's pool), and
// the priority memo must still serve the live seats' later windows.
func TestPrioMemoDepartedPool(t *testing.T) {
	e := leftWalksPod(t, nil)
	e.emit(events.Event{Kind: events.ManaAdd, Player: leftSeat, Counter: "R", Amount: 1})
	leaveSeat(t, e)
	e.finishStepBoundary(state.StepMain1, state.StepMain2)
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepMain2})
	if e.G.Players[leftSeat].Pool.Total() == 0 {
		t.Fatal("precondition: the left seat's pool was emptied")
	}
	for i := range e.G.Players {
		pl := &e.G.Players[i]
		if !pl.Lost && (pl.Pool != (state.Mana{}) || pl.PersistentMana != (state.Mana{}) || pl.CombatMana != (state.Mana{})) {
			t.Fatalf("precondition: live seat %d holds mana", i)
		}
	}
	if !e.prioMemoUsable(nil) {
		t.Fatal("precondition: the memo is not usable at this priority")
	}
	first := e.priorityOptions(0, nil)
	if len(first) == 0 {
		t.Fatal("precondition: the walk offered nothing")
	}
	// Priority passes round the table and comes back to seat 0.
	for _, p := range []state.PlayerID{1, 3, 0} {
		e.emit(events.Event{Kind: events.Priority, Player: p})
	}
	if e.prioMemoLookup(0) == nil {
		t.Fatal("the memo does not serve a later priority while a left seat's pool holds mana")
	}
	// Under verify (the rules test binary) a served list that differs from
	// the walk's panics.
	if got := e.priorityOptions(0, nil); len(got) != len(first) {
		t.Fatalf("served %d options, the stored walk built %d", len(got), len(first))
	}
}

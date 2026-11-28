package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestGrantedSacrificedTriggerLooksBack: God-Eternal Bontu's enter trigger
// makes seat 0 sacrifice Hearthhull, the Worldseed together with two Forests,
// Hearthhull first. At 8+ charge counters Hearthhull's own static grants it
// "whenever you sacrifice a land, each opponent loses 2 life". A sacrifice
// trigger looks back in time (CR 603.10a), so the granted line still sees
// both Forests' sacrifices from the board as it was immediately before the
// event: the opponent loses 4. Without the look-back the Forests are matched
// after Hearthhull has left, and the opponent loses nothing (four-seat edh pod
// 47, decision 2224, where the kernel queued the ten land triggers).
func TestGrantedSacrificedTriggerLooksBack(t *testing.T) {
	t.Parallel()
	reg := searchTestRegistry(t)
	e, cfg := searchEngine(t, reg, "God-Eternal Bontu", "Hearthhull, the Worldseed")
	hull := searchMoveByName(t, e, "Hearthhull, the Worldseed", state.ZBattlefield)
	e.emit(events.Event{Kind: events.CounterChange, Obj: hull, Counter: "CHARGE", Amount: 8})
	if !e.IsCreature(hull) {
		t.Fatal("precondition: Hearthhull with 8 charge counters is not a creature (STATION 8+)")
	}
	forests := []state.ObjID{
		searchMoveByName(t, e, "Forest", state.ZBattlefield),
		searchMoveByName(t, e, "Forest", state.ZBattlefield),
	}
	life1 := e.G.Players[1].Life

	d := castSpellNamed(t, e, reg, "God-Eternal Bontu", "BBBBB")
	for i := 0; i < 60; i++ {
		if d == nil {
			t.Fatalf("seq %d: no decision pending", len(e.L.Events))
		}
		if d.Kind == decision.KPriority && stackEmpty(e) && len(e.pendingTriggers) == 0 {
			break
		}
		switch d.Kind {
		case decision.KTriggerOrder:
			answerTriggerOrders(t, e)
		case decision.KChoose:
			// Bontu: sacrifice every offered permanent (Hearthhull is
			// offered first, battlefield order).
			all := make([]int, 0, len(d.Options))
			for _, o := range d.Options {
				all = append(all, o.Index)
			}
			submitChoices(t, e, all...)
		case decision.KPriority:
		default:
			t.Fatalf("seq %d: unexpected %s decision", len(e.L.Events), d.Kind)
		}
		d = passUntilResolved(t, e, 40)
	}
	for _, id := range append([]state.ObjID{hull}, forests...) {
		if o := e.G.Obj(id); o == nil || o.Zone != state.ZGraveyard {
			t.Fatalf("seq %d: object %d was not sacrificed", len(e.L.Events), id)
		}
	}
	if got := e.G.Players[1].Life; got != life1-4 {
		t.Errorf("seq %d: opponent life %d, want %d (Hearthhull's granted Sacrificed line sees both Forests, CR 603.10a)",
			len(e.L.Events), got, life1-4)
	}
	replayCheck(t, e, cfg)
}

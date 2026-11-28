package rules

// The Mana Battery cycle adds one {B} (its own Produced$ B) and then a
// chained "DB$ Mana | Amount$ X" whose SVar:X is Count$xPaid. The chained
// units must be priced from the X the activated ability actually announced
// for its SubCounter<X/CHARGE> cost, not from zero: removing five counters
// adds six mana in total (CR 605.1a, CR 106.1).

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

const manaBatteryFixture = "Name:Mana Battery Probe\nManaCost:4\nTypes:Artifact\n" +
	"A:AB$ Mana | Cost$ T SubCounter<X/CHARGE> | Produced$ B | AINoRecursiveCheck$ True | SubAbility$ DBMana | SpellDescription$ Add {B}, then add an additional {B} for each charge counter removed this way.\n" +
	"SVar:DBMana:DB$ Mana | Produced$ B | Amount$ X\n" +
	"SVar:X:Count$xPaid\n" +
	"Oracle:x\n"

// TestManaBatteryChainedManaAddsXPlusOne is the five-counter X=5 case: the
// head's own {B} plus the chained Mana's five {B}, so the pool ends at six.
func TestManaBatteryChainedManaAddsXPlusOne(t *testing.T) {
	t.Parallel()
	e := layerEngine(t)
	id := onBoard(t, e, 0, manaBatteryFixture)
	e.emit(events.Event{Kind: events.CounterChange, Obj: id, Counter: "CHARGE", Amount: 5})
	e.Advance()
	toMain1(t, e)

	// Preconditions: the source really carries the five counters the
	// announced cost will remove, it is untapped, and the pool is empty, so
	// "five removed, six added" is a real comparison.
	if o := e.G.Obj(id); o == nil || o.Zone != state.ZBattlefield {
		t.Fatalf("fixture: battery not on the battlefield (%+v)", e.G.Obj(id))
	}
	if got := e.G.Obj(id).Counter("CHARGE"); got != 5 {
		t.Fatalf("fixture: battery carries %d charge counters, want 5", got)
	}
	if e.G.Obj(id).Tapped {
		t.Fatal("fixture: battery must start untapped to pay its {T}")
	}
	if got := e.G.Players[0].Pool.Total(); got != 0 {
		t.Fatalf("fixture: pool starts at %d, want 0", got)
	}

	e.askPriority(0)
	if !hasActivateOption(e, id) {
		t.Fatalf("battery mana ability not offered: %+v", e.Pending().Options)
	}
	submitChoices(t, e, activateOption(t, e, id))
	d := e.Pending()
	if d == nil || d.Kind != decision.KChoose {
		t.Fatalf("battery X ask = %+v, want a KChoose", d)
	}
	pickManaXOption(t, e, 5)

	if got := e.G.Obj(id).Counter("CHARGE"); got != 0 {
		t.Errorf("after X=5: battery carries %d charge counters, want 0", got)
	}
	if got := e.G.Players[0].Pool[state.MB]; got != 6 {
		t.Errorf("after X=5: black mana = %d, want 6", got)
	}
	if got := e.G.Players[0].Pool.Total(); got != 6 {
		t.Errorf("after X=5: pool total = %d, want 6", got)
	}
}

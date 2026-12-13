package rules

// Kyren Toy's mana ability routes its Amount$ through an SVar indirection:
// `Amount$ Y`, `SVar:Y:SVar$X/Plus.1`, `SVar:X:Count$xPaid`. Removing five
// charge counters (X=5) must add six {C} (X plus one), so the announced
// SubCounter X has to reach the off-stack mana resolution's Ctx.X that
// Count$xPaid reads (CR 106.1, CR 107.3i, CR 605.1a).

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

const kyrenToyFixture = "Name:Kyren Toy Probe\nManaCost:3\nTypes:Artifact\n" +
	"A:AB$ Mana | Cost$ T SubCounter<X/CHARGE> | Produced$ C | Amount$ Y | SpellDescription$ Probe toy.\n" +
	"SVar:Y:SVar$X/Plus.1\n" +
	"SVar:X:Count$xPaid\n" +
	"Oracle:x\n"

// TestKyrenToyAmountSVarXPlusOne is the five-counter X=5 case: the removal
// pays five counters and the SVar-routed amount adds X+1 = six {C}.
func TestKyrenToyAmountSVarXPlusOne(t *testing.T) {
	t.Parallel()
	e := layerEngine(t)
	id := onBoard(t, e, 0, kyrenToyFixture)
	e.emit(events.Event{Kind: events.CounterChange, Obj: id, Counter: "CHARGE", Amount: 5})
	e.Advance()
	toMain1(t, e)

	// Preconditions: the source really carries the five counters the
	// announced cost will remove, it is untapped, and the pool is empty, so
	// "five removed, six added" is a real comparison.
	if o := e.G.Obj(id); o == nil || o.Zone != state.ZBattlefield {
		t.Fatalf("fixture: toy not on the battlefield (%+v)", e.G.Obj(id))
	}
	if got := e.G.Obj(id).Counter("CHARGE"); got != 5 {
		t.Fatalf("fixture: toy carries %d charge counters, want 5", got)
	}
	if e.G.Obj(id).Tapped {
		t.Fatal("fixture: toy must start untapped to pay its {T}")
	}
	if got := e.G.Players[0].Pool.Total(); got != 0 {
		t.Fatalf("fixture: pool starts at %d, want 0", got)
	}

	e.askPriority(0)
	if !hasActivateOption(e, id) {
		t.Fatalf("toy mana ability not offered: %+v", e.Pending().Options)
	}
	submitChoices(t, e, activateOption(t, e, id))
	d := e.Pending()
	if d == nil || d.Kind != decision.KChoose {
		t.Fatalf("toy X ask = %+v, want a KChoose", d)
	}
	pickManaXOption(t, e, 5)

	if got := e.G.Obj(id).Counter("CHARGE"); got != 0 {
		t.Errorf("after X=5: toy carries %d charge counters, want 0", got)
	}
	if got := e.G.Players[0].Pool[state.MC]; got != 6 {
		t.Errorf("after X=5: colourless mana = %d, want 6", got)
	}
	if got := e.G.Players[0].Pool.Total(); got != 6 {
		t.Errorf("after X=5: pool total = %d, want 6", got)
	}
}

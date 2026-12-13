package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/effects"
)

// An Effect-delivered RaiseMaxHandSize$ delta (Inspired Idea's "your maximum
// hand size is reduced by three for the rest of the game") lowers the
// affected player's CR 514.1 maximum, outlives cleanup when its Duration$ is
// Permanent, and leaves the other player's maximum alone (CR 402.2).
func TestEffectDeliveredRaiseMaxHandSizeLowersTheMaximum(t *testing.T) {
	t.Parallel()
	e := layerEngine(t)
	source := onBoard(t, e, 0, "Name:Effect source\nTypes:Creature\nPT:2/2\nOracle:x\n")
	c, diags := cards.ParseBytes("effect-raise.txt", []byte("Name:Effect\nTypes:Sorcery\nA:DB$ Effect | StaticAbilities$ ReduceHand | Duration$ Permanent\nOracle:x\nSVar:ReduceHand:Mode$ Continuous | Affected$ You | RaiseMaxHandSize$ -3\n"))
	if len(diags) != 0 {
		t.Fatalf("parse diagnostics: %v", diags)
	}
	c.Link()
	if got := e.maxHandSizeFor(0); got != maxHandSize {
		t.Fatalf("precondition: hand size = %d before the effect, want %d", got, maxHandSize)
	}
	effects.Resolve(e, effects.NewCtxPtr(source, 0, effects.CtxInit{SVars: c.Faces[0].SVars}), c.Faces[0].Abilities[0])
	if len(e.continuous) != 1 || e.continuous[0].RaiseMaxHandSize != -3 {
		t.Fatalf("registrations = %+v, want one with RaiseMaxHandSize -3", e.continuous)
	}
	if got := e.maxHandSizeFor(0); got != maxHandSize-3 {
		t.Fatalf("affected hand size = %d, want %d", got, maxHandSize-3)
	}
	if got := e.maxHandSizeFor(1); got != maxHandSize {
		t.Fatalf("opponent's hand size = %d, want %d", got, maxHandSize)
	}
	e.EndOfTurnCleanup()
	if got := e.maxHandSizeFor(0); got != maxHandSize-3 {
		t.Fatalf("after cleanup: hand size = %d, want the permanent %d", got, maxHandSize-3)
	}
}

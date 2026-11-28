package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
)

// TestScriptStateKeyReadsPayerLife: two payer states that differ only in the
// payer's life are different nodes of the prefix search. Under Manabarbs a
// resolved trigger deals the payer 1 damage, and an opponent's "loses exactly
// 1 life" trigger (Ob Nixilis, Captive Kingpin) takes its place on the stack
// (CR 603.3). The pool, the taps and the stack's size match the node before
// the pass, and the life total alone tells the two apart.
func TestScriptStateKeyReadsPayerLife(t *testing.T) {
	t.Parallel()
	const land = "Name:Key Grove\nTypes:Land\nA:AB$ Mana | Cost$ T | Produced$ G | SpellDescription$ x\nOracle:x\n"
	e, _, _ := newFixtureDeck(t, 9995, land)
	onBoard(t, e, 0, land)
	play := decision.PotentialAction{Kind: potentialCastKind}
	before := scriptStateKey(e, 0, play)
	if again := scriptStateKey(e, 0, play); again != before {
		t.Fatalf("the key is not a pure read: %q then %q", before, again)
	}
	life := e.G.Players[0].Life
	e.emit(events.Event{Kind: events.LifeChange, Player: 0, Amount: -1})
	if got := e.G.Players[0].Life; got != life-1 {
		t.Fatalf("fixture: life %d after 1 damage, want %d", got, life-1)
	}
	if after := scriptStateKey(e, 0, play); after == before {
		t.Fatalf("the payer lost 1 life and the key stayed %q: the search would count the state as seen", after)
	}
}

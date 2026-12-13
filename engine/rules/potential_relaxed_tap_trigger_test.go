package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// CR 605.1b: Chain Guidance's triggered mana ability adds one green per Elf
// when the enchanted Forest taps, so the Forest makes four. A relaxed census
// proof that reads the Forest's tap as one under-produces and judged the
// payable five-mana cast insufficient (relaxed_census); a relaxation may
// only over-produce.
func TestCensusProofPayableCastBesideUncountedTrigger(t *testing.T) {
	t.Parallel()
	e, _, spell := newFixtureDeck(t, 9934, chainFive)
	for range 3 {
		onBoard(t, e, 0, chainElf)
	}
	for range 2 {
		onBoard(t, e, 0, chainDual)
	}
	land := onBoard(t, e, 0, ssForest)
	aura := onBoard(t, e, 0, chainGuidance)
	e.emit(events.Event{Kind: events.Attach, Obj: aura, IDs: []state.ObjID{land}})
	toMain1(t, e)
	e.pending = nil
	e.askPriority(0)
	if got := e.G.Obj(aura).AttachedTo; got != land {
		t.Fatalf("precondition: Chain Guidance attached to %d, want %d", got, land)
	}
	if !uncountedTapManaPossible(e) {
		t.Fatal("precondition: Chain Guidance's counted tap trigger is not read as uncounted")
	}
	chainPlanOffersCast(t, e, spell, land)
}

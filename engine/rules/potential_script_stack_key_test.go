package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/state"
)

// TestScriptStateKeyReadsStackSources: seat 0 holds a {4} spell with four
// untapped Swamps under seat 1's Manabarbs, so every Swamp is a census gap
// and the cast is offered only through the prefix search (tap the Swamps,
// pass while Manabarbs' triggers resolve). With seat 1's Valgavoth, Harrower
// of Souls beside it, the first Manabarbs resolution makes seat 0 lose life
// on its own turn and queues Valgavoth's trigger in its place: the stack keeps
// its height but not its contents. The cast stays legal either way (CR 601.2g:
// the Swamps' mana abilities are activated during casting; CR 603.3: the
// triggers go on the stack only after), so the search's visited-set key must
// tell that state from the tap node's, and the prefix search pays the cast
// with and without Valgavoth.
func TestScriptStateKeyReadsStackSources(t *testing.T) {
	t.Parallel()
	for _, valgavoth := range []bool{false, true} {
		e, _, spell := newFixtureDeck(t, 9917, castSupplyFour)
		toMain1(t, e)
		var swamps []state.ObjID
		for range 4 {
			swamps = append(swamps, onBoard(t, e, 0, interferenceSwamp))
		}
		onBoardCard(t, e, 1, corpusCard(t, "Manabarbs"))
		if valgavoth {
			onBoardCard(t, e, 1, corpusCard(t, "Valgavoth, Harrower of Souls"))
		}
		for _, id := range swamps {
			if o := e.G.Obj(id); o.Tapped || o.Zone != state.ZBattlefield {
				t.Fatalf("precondition: Swamp %d tapped=%v zone=%v", id, o.Tapped, o.Zone)
			}
		}
		if e.G.Active != 0 || e.G.Obj(spell).Zone != state.ZHand {
			t.Fatalf("precondition: active %d, spell zone %v; want seat 0 active with the spell in hand", e.G.Active, e.G.Obj(spell).Zone)
		}
		ppPriority(t, e)
		_, opts := e.potentialWalkOf(0, true)
		play := -1
		for i, o := range opts {
			if o.Kind == "cast" && o.Obj == spell {
				play = i
			}
		}
		if play < 0 {
			t.Fatal("precondition: the potential walk has no cast option for the {4} spell")
		}
		hyp := e.PotentialMana(0)
		census := e.paymentPlanCensusOf(0, &hyp)
		if census.complete || len(census.gaps) != 4 {
			t.Fatalf("precondition: census complete=%v gaps=%v, want the four Swamps as gaps", census.complete, census.gaps)
		}
		if script, ok := e.potentialPrefixScript(0, opts[play], census.gaps, census.fees()); !ok || len(script) == 0 {
			t.Errorf("valgavoth %v: no prefix script pays the {4} cast over four Swamps under Manabarbs (ok=%v)", valgavoth, ok)
		}
	}
}

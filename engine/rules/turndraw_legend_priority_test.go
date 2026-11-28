package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

const tdlLegend = "Name:Turn Draw Legend\nManaCost:1 B\nTypes:Legendary Creature Zombie\nPT:2/2\nOracle:x\n"

// The draw step's turn-based draw is replaced by Out of the Tombs' graveyard
// return, and the returned legend meets its twin on the battlefield: the CR
// 704.5j choice is asked before anyone has priority. Once it is answered the
// active player receives priority in their own draw step (CR 117.3a, CR
// 504.2), exactly once. Before the fix the answer left the upkeep's pass state
// in place: seat 1 held priority with seat 0's pass already counted.
func TestTurnDrawLegendChoiceGrantsActivePriority(t *testing.T) {
	t.Parallel()
	reg := testutil.CorpusRegistry(t)
	tombs := mustCorpusCard(t, reg, "Out of the Tombs")
	if d := tombs.Link(); len(d) != 0 {
		t.Fatalf("link Out of the Tombs: %v", d)
	}
	legend := card(t, tdlLegend)
	deck := append([]*cards.Card{tombs, legend, legend}, mountainDeck(t, 37)...)
	cfg := seatZeroStart(Config{Seed: 8350, Names: []string{"a", "b"},
		Decks:  [][]*cards.Card{deck, mountainDeck(t, 40)},
		Tokens: reg.Tokens, NameUniverse: reg.Universe()})
	e := New(cfg)
	e.Advance()
	moveNamedToBattlefield(t, e, 0, "Out of the Tombs")
	onBoard := moveNamedToBattlefield(t, e, 0, "Turn Draw Legend")
	inYard := moveNamedToGraveyard(t, e, 0, "Turn Draw Legend")
	cantLoseEmptyLibrary(t, e, 0)
	if o := e.G.Obj(onBoard); o == nil || o.Zone != state.ZBattlefield {
		t.Fatal("precondition: one Turn Draw Legend is not on the battlefield")
	}
	if o := e.G.Obj(inYard); o == nil || o.Zone != state.ZGraveyard {
		t.Fatal("precondition: the other Turn Draw Legend is not in the graveyard")
	}
	if n := len(e.G.Zone(state.ZLibrary, 0)); n != 0 {
		t.Fatalf("precondition: seat 0's library holds %d cards, want 0", n)
	}
	driveToStep(t, e, 3, 0, state.StepUpkeep)
	since := len(e.L.Events)
	driveToStep(t, e, 3, 0, state.StepDraw)
	d := e.Pending()
	if d == nil || d.Kind != decision.KChoose || d.Player != 0 || e.choosing != chooseLegend {
		t.Fatalf("turn draw did not park on seat 0's legend-rule choice: %+v", d)
	}
	drawAt := -1
	for i := since; i < len(e.L.Events); i++ {
		if e.L.Events[i].Kind == events.StepChange && e.L.Events[i].Step == state.StepDraw {
			drawAt = i
			break
		}
	}
	if drawAt < 0 {
		t.Fatal("no StepChange{StepDraw} after the upkeep")
	}
	// precondition: the upkeep left the stale pass state, so the assertion
	// below can tell a fresh grant from the leftover holder
	if e.G.Priority == e.G.Active && e.G.Passes == 0 {
		t.Fatalf("precondition: priority %d passes %d already reads as a fresh grant", e.G.Priority, e.G.Passes)
	}
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{d.Options[0].Index}}); err != nil {
		t.Fatalf("submit legend keep: %v", err)
	}
	if o := e.G.Obj(inYard); o == nil || o.Zone != state.ZBattlefield && o.Zone != state.ZGraveyard {
		t.Fatalf("the returned legend is in zone %v", o.Zone)
	}
	pd := e.Pending()
	if pd == nil || pd.Kind != decision.KPriority || pd.Player != 0 {
		t.Fatalf("post-draw pending = %+v, want seat 0's priority ask (CR 117.3a)", pd)
	}
	if n := drawStepPriorityRounds(t, e, drawAt, events.DecisionMade); n != 1 {
		t.Fatalf("draw-step priority rounds = %d, want exactly 1", n)
	}
	replayCheck(t, e, cfg)
}

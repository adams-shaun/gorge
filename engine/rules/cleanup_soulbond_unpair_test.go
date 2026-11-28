package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestCleanupSoulbondUnpairGivesNoPriority pins CR 514.3a with CR 702.95e: an
// animated land paired by soulbond stops being a creature when its "until end
// of turn" ends at 514.2, and the pairing ends. That unpair is not a
// state-based action (CR 704.5 does not list it), so a cleanup step whose
// only change is the unpair gives no player priority and the turn ends.
func TestCleanupSoulbondUnpairGivesNoPriority(t *testing.T) {
	t.Parallel()
	const conclave = "Name:Pair Conclave\nTypes:Land\n" +
		"A:AB$ Animate | Cost$ 1 | Defined$ Self | Power$ 2 | Toughness$ 2 | Types$ Creature,Faerie | SpellDescription$ x\nOracle:x\n"
	const bear = "Name:Plain Bear\nManaCost:1 G\nTypes:Creature Bear\nPT:2/2\nOracle:x\n"
	e, _, _ := newFixtureDeck(t, 197, "Name:Blank\nTypes:Sorcery\nOracle:x\n")
	land, b := onBoard(t, e, 0, conclave), onBoard(t, e, 0, bear)
	e.probe(func() {
		effects.Resolve(e, effects.NewCtxPtr(land, 0, effects.CtxInit{}), e.G.Obj(land).Face().Abilities[0])
	})
	if !e.IsCreature(land) {
		t.Fatal("precondition: the animate did not make the land a creature")
	}
	e.emit(events.Event{Kind: events.Pair, Obj: land, IDs: []state.ObjID{b}})
	if e.G.Obj(land).Paired != b {
		t.Fatal("precondition: the pair did not form")
	}
	turn := e.G.Turn
	e.pending = nil
	e.Advance()
	cleanupPriority := false
	for i := 0; i < 400 && e.G.Turn == turn && !e.G.Over; i++ {
		d := e.Pending()
		if d == nil {
			t.Fatal("no decision")
		}
		if d.Kind == decision.KPriority && e.G.Step == state.StepCleanup {
			cleanupPriority = true
		}
		if d.Kind == decision.KPriority {
			submitPass(t, e)
		} else {
			fdnCensusAnswerMin(t, e, d)
		}
	}
	if e.G.Turn == turn {
		t.Fatalf("turn %d did not end", turn)
	}
	if e.IsCreature(land) || e.G.Obj(land).Paired != 0 || e.G.Obj(b).Paired != 0 {
		t.Fatalf("precondition: after cleanup creature=%v paired %d/%d, want the animation and the pairing ended",
			e.IsCreature(land), e.G.Obj(land).Paired, e.G.Obj(b).Paired)
	}
	if cleanupPriority {
		t.Fatal("the cleanup step gave priority for a soulbond unpair alone (CR 514.3a: no state-based action was performed)")
	}
}

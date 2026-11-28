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

// TestCleanupSoulbondUnpairByTypeLossGivesNoPriority pins CR 514.3a, 702.95e:
// a Soulbond pairing that ends in the cleanup step (a crewed Vehicle's "until end of turn" creature type ending) is no
// state-based action (CR 704 does not list it), so it opens no cleanup
// priority window: with nothing else performed and no trigger waiting, the
// next turn begins. Lockstep: tail-16 pair 335 (Deluxe Dragster paired with
// Galvanic Alchemist), where gorge asked priority in the cleanup step and
// dirac was already in the next turn.
func TestCleanupSoulbondUnpairByTypeLossGivesNoPriority(t *testing.T) {
	t.Parallel()
	const bear = "Name:Plain Bear\nManaCost:1 G\nTypes:Creature Bear\nPT:2/2\nOracle:x\n"
	const strip = "Name:Stripper\nManaCost:1\nTypes:Artifact\n" +
		"S:Mode$ Continuous | Affected$ Bear.Other+nonHuman | AddType$ Land | RemoveCardTypes$ True | Description$ Bears are lands.\nOracle:x\n"
	e := layerEngine(t)
	e.G.Active = 0
	e.G.Step = state.StepCleanup
	turn := e.G.Turn
	a, b := onBoard(t, e, 0, bear), onBoard(t, e, 0, bear)
	e.emit(events.Event{Kind: events.Pair, Obj: a, IDs: []state.ObjID{b}})
	if e.G.Obj(a).Paired != b {
		t.Fatal("precondition: the pair did not form")
	}
	onBoard(t, e, 0, strip) // eventless: the bears stop being creatures with no check run yet
	before := len(e.L.Events)
	e.pending = nil
	e.priorityRound()
	unpaired := false
	for i := before; i < len(e.L.Events); i++ {
		if ev := e.L.Events[i]; ev.Kind == events.Pair && len(ev.IDs) == 0 {
			unpaired = true
		}
	}
	if !unpaired || e.G.Obj(a).Paired != 0 {
		t.Fatalf("precondition: the cleanup step's check logged no unpairing (paired %d)", e.G.Obj(a).Paired)
	}
	if d := e.Pending(); d != nil && d.Kind == decision.KPriority && e.G.Turn == turn && e.G.Step == state.StepCleanup {
		t.Fatalf("seat %d asked priority in turn %d's cleanup step after a Soulbond unpairing (CR 514.3a: no state-based action was performed)", d.Player, turn)
	}
	if e.G.Turn == turn {
		t.Fatalf("still turn %d (step %s) after an empty cleanup step", turn, e.G.Step)
	}
}

package events

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestGainThisAbilityKeepsResolvedAbility pins CR 707.9b with 113.7a: the
// ability a GainThisAbility$ copy keeps is the RESOLVING ability, which exists
// on the stack independently of its source. Thespian's Stage, already a copy
// of a land with its Stage ability kept, activates that kept ability; in
// response it becomes a copy of a creature (no rider), so when the kept
// ability resolves the becomer's current face no longer has it. The fold must
// read the ability off the face it was activated from (the locked earlier copy
// layer, or the printed face), never index the current face.
func TestGainThisAbilityKeepsResolvedAbility(t *testing.T) {
	g := state.NewGame([]string{"Ann", "Bob"})
	stage, _ := cards.ParseBytes("stage.txt", []byte("Name:Stage Shape\nTypes:Land\n"+
		"A:AB$ Clone | Cost$ 2 T | ValidTgts$ Land | GainThisAbility$ True | SpellDescription$ Copy a land.\nOracle:x\n"))
	stage.Link()
	land, _ := cards.ParseBytes("land.txt", []byte("Name:Planet Shape\nTypes:Land\n"+
		"A:AB$ Mana | Cost$ T | Produced$ U | SpellDescription$ Add U.\nOracle:x\n"))
	land.Link()
	creature := sailorCard()
	stageID := g.AddObject(stage, 0).ID
	landID := g.AddObject(land, 0).ID
	creatureID := g.AddObject(creature, 0).ID
	g.SetZone(state.ZBattlefield, 0, []state.ObjID{stageID, landID, creatureID})
	for _, id := range []state.ObjID{stageID, landID, creatureID} {
		g.Obj(id).Zone = state.ZBattlefield
	}
	stageAbility := stage.Faces[0].Abilities[0]

	// 1. The printed Stage ability resolves: a copy of the land that keeps it.
	Apply(g, Event{Kind: ClonePermanent, Obj: stageID, IDs: []state.ObjID{landID}, Counter: "gain-this-ability", Amount: 1})
	o := g.Obj(stageID)
	if f := o.Face(); len(f.Abilities) != 2 || f.Abilities[1] != stageAbility {
		t.Fatalf("precondition: the first copy must be the land plus the kept Stage ability, got %+v", f.Abilities)
	}
	keptSeq := o.CloneSeq

	// 2. The kept ability (activated off that copy face) waits on the stack;
	// in response the Stage becomes a copy of a creature, with no rider.
	Apply(g, Event{Kind: ClonePermanent, Obj: stageID, IDs: []state.ObjID{creatureID}})
	if f := o.Face(); f.Name != "Sailor" || len(f.Abilities) != 1 || f.Abilities[0] == stageAbility {
		t.Fatalf("precondition: the becomer's current face must have lost the kept ability, got %s %+v", f.Name, f.Abilities)
	}

	// 3. The kept ability resolves, naming the layer it was activated from.
	Apply(g, Event{Kind: ClonePermanent, Obj: stageID, IDs: []state.ObjID{landID},
		Counter: GainThisFromLayer(false, keptSeq), Amount: 2})
	f := o.Face()
	if f.Name != "Planet Shape" {
		t.Fatalf("copy name = %q, want Planet Shape", f.Name)
	}
	if len(f.Abilities) != 2 || f.Abilities[1] != stageAbility {
		t.Fatalf("the copy must keep the resolved Stage ability, got %d abilities %+v", len(f.Abilities), f.Abilities)
	}
	if !o.CopyGainThisAbility {
		t.Fatal("CopyGainThisAbility must latch")
	}

	// 4. The printed-face form: a kept ability activated off the printed face
	// still resolves after a face change.
	Apply(g, Event{Kind: ClonePermanent, Obj: stageID, IDs: []state.ObjID{creatureID}})
	Apply(g, Event{Kind: ClonePermanent, Obj: stageID, IDs: []state.ObjID{landID},
		Counter: GainThisFromPrinted(false), Amount: 1})
	if f := o.Face(); len(f.Abilities) != 2 || f.Abilities[1] != stageAbility {
		t.Fatalf("printed-face form: the copy must keep the printed Stage ability, got %+v", f.Abilities)
	}
}

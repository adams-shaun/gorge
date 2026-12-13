package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// emblemSniperSrc is a red permanent whose ability gives its controller an
// emblem in Chandra, Torch of Defiance's shape: "At the beginning of your
// upkeep, this emblem deals 1 damage to any target."
const emblemSniperSrc = "Name:Test Sniper\nManaCost:2 R R\nTypes:Creature Human\nPT:2/2\n" +
	"A:AB$ Effect | Cost$ T | Name$ Emblem — Test Sniper | Triggers$ SnipeTrig | Duration$ Permanent\n" +
	"SVar:SnipeTrig:Mode$ Phase | Phase$ Upkeep | ValidPlayer$ You | TriggerZones$ Command | Execute$ Snipe\n" +
	"SVar:Snipe:DB$ DealDamage | ValidTgts$ Any | NumDmg$ 1\n" +
	"Oracle:x\n"

// TestEmblemAbilityTargetsProtectionFromCreatorColour: CR 114.3, an emblem has
// no characteristics but its abilities, so its colorless ability may target a
// creature with protection from the colour of the card that made the emblem.
func TestEmblemAbilityTargetsProtectionFromCreatorColour(t *testing.T) {
	t.Parallel()
	e := layerEngine(t)
	maker := onBoard(t, e, 0, emblemSniperSrc)
	ward := onBoard(t, e, 1, emblemWardedSrc)
	if !e.protectedFrom(ward, maker) {
		t.Fatal("precondition: the ward is not protected from the red maker")
	}
	f := e.G.Obj(maker).Face()
	var give *cards.SA
	for _, sa := range f.Abilities {
		if sa.API == "Effect" {
			give = sa
		}
	}
	if give == nil {
		t.Fatal("precondition: the maker has no Effect ability")
	}
	ctx := effects.NewCtx(maker, 0, effects.CtxInit{SVars: f.SVars})
	effects.Resolve(e, &ctx, give)
	if len(e.G.Delayed) != 1 || !e.G.Delayed[0].Emblem || e.G.Delayed[0].Controller != 0 {
		t.Fatalf("precondition: want one emblem trigger controlled by seat 0, got %+v", e.G.Delayed)
	}
	if e.G.Active != 0 {
		t.Fatalf("precondition: active seat = %d, want 0", e.G.Active)
	}
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepUpkeep})
	e.putTriggersOnStack()
	d := e.Pending()
	if d == nil || d.Kind != decision.KTarget {
		t.Fatalf("precondition: want the emblem trigger's target ask, got %+v", d)
	}
	var sawWard, sawOther bool
	for _, o := range d.Options {
		switch {
		case o.Obj == ward:
			sawWard = true
		case o.Obj != 0:
			sawOther = true
		}
	}
	if !sawOther {
		t.Fatalf("precondition: the ask offers no permanent at all: %+v", d.Options)
	}
	if !sawWard {
		t.Errorf("emblem trigger omitted the creature with protection from red: %+v", d.Options)
	}
}

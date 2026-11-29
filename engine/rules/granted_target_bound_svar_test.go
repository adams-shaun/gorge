package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

const grantedTapKillGrantor = "Name:Tap Kill Banner\nManaCost:2\nTypes:Artifact\n" +
	"A:AB$ AnimateAll | Cost$ 0 | ValidCards$ Angel.YouCtrl | Abilities$ TapKill | SpellDescription$ x\n" +
	"SVar:TapKill:AB$ Destroy | Cost$ T | ValidTgts$ Creature.powerLTX | TgtPrompt$ x | SpellDescription$ x\n" +
	"SVar:X:Count$CardPower\nOracle:x\n"

const grantedTapKillAngel = "Name:Test Angel\nManaCost:3 W\nTypes:Creature Angel\nPT:4/4\nOracle:\n"

const grantedTapKillSmall = "Name:Small Bear\nManaCost:1 G\nTypes:Creature Bear\nPT:2/2\nOracle:\n"

const grantedTapKillBig = "Name:Big Bear\nManaCost:4 G\nTypes:Creature Bear\nPT:5/5\nOracle:\n"

// TestGrantedAbilityTargetBoundReadsGrantorSVars: Firja's Retribution's
// chapter II gives each Angel "{T}: Destroy target creature with power less
// than this creature's power" (ValidTgts$ Creature.powerLTX, SVar:X on the
// Saga). The granted body's SVars are the grantor's (CR 113.7a), so the
// target offer reads X as the Angel's power (4): the ability is offered and
// its target ask lists the opposing 2/2 but neither the 5/5 nor the Angel.
// gorge read the recipient's table, found no X, bounded the target by the
// paid X (0) and never offered the ability.
func TestGrantedAbilityTargetBoundReadsGrantorSVars(t *testing.T) {
	t.Parallel()
	e := layerEngine(t)
	e.G.Active = 0
	banner := onBoardReady(t, e, 0, grantedTapKillGrantor)
	angel := onBoardReady(t, e, 0, grantedTapKillAngel)
	small := onBoardReady(t, e, 1, grantedTapKillSmall)
	big := onBoardReady(t, e, 1, grantedTapKillBig)
	e.emit(events.Event{Kind: events.TurnChange, Player: 0, Amount: 2})
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepMain1})
	e.Advance()
	edrSeatZeroPriority(t, e)

	if got := priorityOptionsOn(t, e, "ability", angel); got != 0 {
		t.Fatalf("precondition: %d ability options on the Angel before the grant", got)
	}
	d := e.Pending()
	grant := -1
	for _, o := range d.Options {
		if o.Kind == "ability" && o.Obj == banner {
			grant = o.Index
		}
	}
	if grant < 0 {
		t.Fatalf("precondition: no grant activation on the banner: %+v", d.Options)
	}
	submitChoices(t, e, grant)
	resolveStack(t, e)
	edrSeatZeroPriority(t, e)
	if len(e.grantedAbilities(0, angel)) != 1 {
		t.Fatalf("precondition: the Angel holds %d granted abilities, want 1", len(e.grantedAbilities(0, angel)))
	}

	d = e.Pending()
	act := -1
	for _, o := range d.Options {
		if o.Kind == "ability" && o.Obj == angel {
			act = o.Index
		}
	}
	if act < 0 {
		var labels []string
		for _, o := range d.Options {
			labels = append(labels, o.Label)
		}
		t.Fatalf("the Angel's granted destroy is not offered (X read off the recipient): %q", labels)
	}
	submitChoices(t, e, act)
	d = e.Pending()
	if d == nil || d.Kind == decision.KPriority {
		t.Fatalf("no target ask after activating the granted destroy: %+v", d)
	}
	var offered []state.ObjID
	for _, o := range d.Options {
		offered = append(offered, o.Obj)
	}
	if len(offered) != 1 || offered[0] != small {
		t.Fatalf("target ask offers %v, want only the 2/2 %d (not the 5/5 %d or the Angel %d)", offered, small, big, angel)
	}
}

package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// mandatoryTapXSaga is an authored Saga whose chapter II body is an
// ImmediateTrigger behind a `Mandatory tapXType<X/Artifact>` cost: "tap any
// number of untapped artifacts you control; when you do, deal that much damage
// to target creature" (Yotia Declares War's chapter II shape).
const mandatoryTapXSaga = "Name:Tapping Saga\nManaCost:1 R\nTypes:Enchantment Saga\n" +
	"K:Chapter:2:DBNone,TrigTap\n" +
	"SVar:DBNone:DB$ GainLife | LifeAmount$ 1\n" +
	"SVar:TrigTap:AB$ ImmediateTrigger | Cost$ Mandatory tapXType<X/Artifact> | Execute$ DBDamage\n" +
	"SVar:DBDamage:DB$ DealDamage | ValidTgts$ Creature | NumDmg$ X\n" +
	"SVar:X:Count$xPaid\nOracle:x\n"

// mandatoryTapXChapterTwo puts the Saga and two untapped artifacts on seat 0's
// battlefield, adds two lore counters, and resolves chapter I and chapter II
// up to chapter II's first decision.
func mandatoryTapXChapterTwo(t *testing.T) (*Engine, []state.ObjID) {
	t.Helper()
	e := combatEngine(t)
	saga := onBoard(t, e, 0, mandatoryTapXSaga)
	arts := []state.ObjID{
		onBoardReady(t, e, 0, "Name:Anvil\nManaCost:1\nTypes:Artifact\nOracle:x\n"),
		onBoardReady(t, e, 0, "Name:Brass Bird\nManaCost:1\nTypes:Artifact Creature Bird\nPT:0/2\nOracle:x\n"),
	}
	onBoardReady(t, e, 1, "Name:Bear\nManaCost:1 G\nTypes:Creature Bear\nPT:2/2\nOracle:x\n")
	e.SetCounterAdder(0)
	// One lore counter at a time, so chapter I resolves before chapter II
	// triggers (no ordering ask between them).
	for lore := int32(1); lore <= 2; lore++ {
		e.emit(events.Event{Kind: events.CounterChange, Obj: saga, Counter: "LORE", Amount: 1})
		if got := e.G.Obj(saga).Counter("LORE"); got != lore {
			t.Fatalf("precondition: lore = %d, want %d", got, lore)
		}
		for range 8 {
			if e.Pending() != nil {
				break
			}
			e.putTriggersOnStack()
			if len(e.G.Stack) == 0 {
				break
			}
			e.resolveTop()
		}
		if lore == 1 {
			if d := e.Pending(); d != nil {
				t.Fatalf("precondition: chapter I left a decision pending: %+v", d)
			}
			if got := e.G.Players[0].Life; got != 21 {
				t.Fatalf("precondition: chapter I did not resolve (life %d, want 21)", got)
			}
		}
	}
	for _, id := range arts {
		if o := e.G.Obj(id); o == nil || o.Zone != state.ZBattlefield || o.Tapped {
			t.Fatalf("precondition: artifact %d is not an untapped permanent", id)
		}
	}
	return e, arts
}

// TestMandatoryTapXTriggerCostAsksTheElection: the chapter's "tap any number of
// untapped artifacts" is the player's choice (CR 603.12, 118.3), so resolving
// it asks which artifacts to tap before the reflexive trigger's target, never
// skipping straight to the target with nothing tapped.
func TestMandatoryTapXTriggerCostAsksTheElection(t *testing.T) {
	t.Parallel()
	e, arts := mandatoryTapXChapterTwo(t)
	d := e.Pending()
	if d == nil || d.Kind != decision.KChoose || d.Min != 0 || d.Max != len(arts) {
		t.Fatalf("chapter II's first decision %+v, want the tap election (KChoose Min 0 Max %d)", d, len(arts))
	}
	submitChoices(t, e, 0, 1)
	for _, id := range arts {
		if !e.G.Obj(id).Tapped {
			t.Fatalf("artifact %d was chosen but not tapped", id)
		}
	}
}

// TestMandatoryTapXTriggerCostEmptyElectionTapsNothing: tapping no artifact
// does not do it, so no reflexive trigger asks for a target.
func TestMandatoryTapXTriggerCostEmptyElectionTapsNothing(t *testing.T) {
	t.Parallel()
	e, arts := mandatoryTapXChapterTwo(t)
	d := e.Pending()
	if d == nil || d.Kind != decision.KChoose {
		t.Fatalf("chapter II's first decision %+v, want the tap election", d)
	}
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player}); err != nil {
		t.Fatalf("empty election rejected: %v", err)
	}
	for _, id := range arts {
		if e.G.Obj(id).Tapped {
			t.Fatalf("artifact %d tapped by the empty election", id)
		}
	}
	if d := e.Pending(); d != nil && d.Kind == decision.KTarget {
		t.Fatalf("the empty election still asked the reflexive target: %+v", d)
	}
}

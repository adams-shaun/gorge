package rules

// A ProduceMana replacement that only multiplies a basic land's tap
// production (Virtue of Strength: three times as much) is folded into the
// planned alternative's production, the way a deterministic TapsForMana
// trigger is (payment_plan_tapmana_fold_test.go), instead of deferring the
// land. Before the fold the planner deferred every basic land under the
// Virtue and sacrificed a Treasure rather than tap a Plains.

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules/pay"
	"github.com/adams-shaun/gorge/engine/state"
)

const produceManaFoldPlains = "Name:Plains\nTypes:Basic Land Plains\nOracle:x\n"

func produceManaFoldVirtue(t *testing.T, e *Engine) state.ObjID {
	t.Helper()
	id := lrCorpus(t, e, "Virtue of Strength")
	o := e.G.Obj(id)
	has := false
	for _, r := range o.Face().Repls {
		has = has || r.Event == "ProduceMana"
	}
	if o.Zone != state.ZBattlefield || !has {
		t.Fatalf("precondition: %s zone %v has no ProduceMana replacement", o.Face().Name, o.Zone)
	}
	return id
}

func TestPaymentPlanProduceManaFoldVirtueTriplesPlains(t *testing.T) {
	t.Parallel()
	e, _, _ := newFixtureDeck(t, 9931, interferenceOneInstant)
	plains := onBoard(t, e, 0, produceManaFoldPlains)
	if got := interferenceAltMana(t, e, plains); got != (state.Mana{state.MW: 1}) {
		t.Fatalf("precondition: Plains without the Virtue = %v, want {W}", got)
	}
	produceManaFoldVirtue(t, e)
	if tier, _, detail := interferenceTier(t, e, plains); tier != pay.TierNormal {
		t.Fatalf("Plains tier under Virtue of Strength = %d %q, want normal", tier, detail)
	}
	if got := interferenceAltMana(t, e, plains); got != (state.Mana{state.MW: 3}) {
		t.Fatalf("Plains under Virtue of Strength = %v, want {W}x3", got)
	}
}

// The replacement reaches only its controller's taps of a basic land: a
// nonbasic source and the opponent's Plains are priced at their own mana.
func TestPaymentPlanProduceManaFoldVirtueScope(t *testing.T) {
	t.Parallel()
	e, _, _ := newFixtureDeck(t, 9932, interferenceOneInstant)
	ring := lrCorpus(t, e, "Sol Ring")
	theirs := onBoard(t, e, 1, produceManaFoldPlains)
	produceManaFoldVirtue(t, e)
	if got := interferenceAltMana(t, e, ring); got != (state.Mana{state.MC: 2}) {
		t.Fatalf("Sol Ring under Virtue of Strength = %v, want {C}{C}", got)
	}
	if got := interferenceAltMana(t, e, theirs); got != (state.Mana{state.MW: 1}) {
		t.Fatalf("opponent's Plains under seat 0's Virtue = %v, want {W}", got)
	}
}

// The folded plan pays a {2} cast with the Plains alone: the Treasure (a
// last-resort sacrifice) stays, the third {W} floats, and the plan the bot
// submits passes validation.
func TestPaymentPlanProduceManaFoldVirtueEndToEnd(t *testing.T) {
	t.Parallel()
	e, _, spell := newFixtureDeck(t, 9933, lrSpell("2"))
	plains := onBoard(t, e, 0, produceManaFoldPlains)
	treasure := lrTreasure(t, e)
	produceManaFoldVirtue(t, e)
	got := e.PlanCastPayment(0, paymentCast(spell))
	if got.Plan == nil || len(got.Plan.Activations) != 1 || got.Plan.Activations[0].Source != plains ||
		got.Plan.Activations[0].Produces != (decision.ManaAmount{state.MW: 3}) {
		t.Fatalf("plan = %+v, want the Plains alone producing {W}x3", got)
	}
	if err := e.ValidateCastPayment(0, paymentCast(spell), *got.Plan); err != nil {
		t.Fatalf("the bot's own plan fails validation: %v", err)
	}
	_, mark := lrSubmit(t, e, spell)
	lrOnlyPriorityAsked(t, e, mark)
	if !e.G.Obj(plains).Tapped {
		t.Fatal("the Plains was not tapped by the plan")
	}
	if o := e.G.Obj(treasure); o == nil || o.Zone != state.ZBattlefield || o.Tapped {
		t.Fatal("the Treasure was used; the tripled Plains pays alone")
	}
	if e.G.Obj(spell).Zone != state.ZStack {
		t.Fatalf("spell zone = %v, want the stack", e.G.Obj(spell).Zone)
	}
	if pool := e.G.Players[0].Pool; pool != (state.Mana{state.MW: 1}) {
		t.Fatalf("pool after paying = %v, want the one floating {W}", pool)
	}
}

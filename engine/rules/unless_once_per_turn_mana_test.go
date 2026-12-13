package rules

// CR 605.3a: a player asked for a mana payment may activate mana abilities to
// make it. Vivi Ornitier's "{0}: Add X mana in any combination of {U} and/or
// {R}, where X is its power" (only once each turn, only during its
// controller's turn) funds an unless cost on its own, so the unless ask must
// offer "pay", the window must activate the ability, and the activation still
// counts against the once-each-turn limit.

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// unlessOncePerTurnSpellSrc is seat 0's own taxed sorcery: it loses 3 life
// unless it pays tax.
func unlessOncePerTurnSpellSrc(tax string) string {
	return "Name:Taxed Toll\nManaCost:B\nTypes:Sorcery\n" +
		"A:SP$ LoseLife | Defined$ You | LifeAmount$ 3 | UnlessCost$ " + tax + " | UnlessPayer$ You | SpellDescription$ You lose 3 life unless you pay.\n" +
		"Oracle:You lose 3 life unless you pay.\n"
}

const unlessOncePerTurnDiscardSrc = "Name:Toll Fodder\nManaCost:1\nTypes:Artifact\nOracle:x\n"

func TestUnlessCostPaidFromOncePerTurnZeroMana(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, tax string
		discard   bool
	}{
		// a mana-only tax: the CR 601.2g window activates the printed ability
		{"mana", "2", false},
		// a choice-bearing tax: the component window resolves the census's
		// pinned copy, which must still record the activation
		{"mana_and_discard", "2 Discard<1/Card>", true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			unlessOncePerTurnCase(t, tc.tax, tc.discard)
		})
	}
}

func unlessOncePerTurnCase(t *testing.T, tax string, discard bool) {
	e := kernelEngine(t, 2)
	vivi := putCardIn(t, e, 0, corpusFixtureCard(t, "Vivi Ornitier"), state.ZBattlefield, false)
	// Power 2 now; casting the sorcery below triggers Vivi's +1/+1 counter.
	putCountersOn(t, e, 0, "Vivi Ornitier", "P1P1", 2)
	if got := e.Power(vivi); got != 2 {
		t.Fatalf("precondition: Vivi's power = %d, want 2", got)
	}
	toll := putCardIn(t, e, 0, cardOfSrc(t, unlessOncePerTurnSpellSrc(tax)), state.ZHand, false)
	var fodder state.ObjID
	if discard {
		fodder = putCardIn(t, e, 0, cardOfSrc(t, unlessOncePerTurnDiscardSrc), state.ZHand, false)
	}
	e.G.Players[0].Pool[state.MB] = 1 // exactly the sorcery's cost: the pool is dry after the cast
	givePriority(e, 0)
	cast := -1
	for _, o := range e.Pending().Options {
		if o.Kind == "cast" && o.Obj == toll {
			cast = o.Index
		}
	}
	if cast < 0 {
		t.Fatalf("no cast option for Taxed Toll: %+v", e.Pending().Options)
	}
	submitChoices(t, e, cast)
	d := nextAfterSettle(t, e)
	if d == nil || d.Kind != decision.KModes || d.ResumeKind != "unless_pay" {
		t.Fatalf("expected the unless_pay ask, got %+v", d)
	}
	if d.Player != 0 {
		t.Fatalf("unless_pay payer = seat %d, want seat 0", d.Player)
	}
	if n := e.G.Players[0].Pool.Total(); n != 0 {
		t.Fatalf("precondition: seat 0's pool holds %d mana at the ask, want 0", n)
	}
	pick := -1
	for _, o := range d.Options {
		if o.Mode == decision.ModeUnlessPay {
			pick = o.Index
		}
	}
	if pick < 0 {
		t.Fatalf("unless ask offers no pay option though Vivi's {0} ability makes the mana: %+v", d.Options)
	}
	d = answerDecision(t, e, d, pick)
	activated := false
	for i := 0; d != nil && i < 10; i++ {
		if d.ResumeKind != unlessManaKind {
			switch {
			case d.Kind == decision.KChoose && d.Source == vivi:
				// Vivi's X-slot colour ask lists U and R per slot: take U
				// for each.
				picks := make([]int, 0, d.Min)
				for i := 0; i < d.Min && 2*i < len(d.Options); i++ {
					picks = append(picks, d.Options[2*i].Index)
				}
				d = answerDecision(t, e, d, picks...)
			case discard && objOptionAt(d, fodder) >= 0:
				d = answerDecision(t, e, d, objOptionAt(d, fodder))
			default:
				t.Fatalf("unexpected decision in the unless payment: kind=%s resume=%q options=%+v", d.Kind, d.ResumeKind, d.Options)
			}
			continue
		}
		choice := -1
		for _, o := range d.Options {
			if o.Obj == vivi && !activated {
				choice = o.Index
				break
			}
		}
		if choice >= 0 {
			activated = true
		} else {
			for _, o := range d.Options {
				if o.Kind == "done" {
					choice = o.Index
				}
			}
		}
		if choice < 0 {
			t.Fatalf("unless window offers neither Vivi nor done: %+v", d.Options)
		}
		d = answerDecision(t, e, d, choice)
	}
	if !activated {
		t.Fatal("the unless window never offered Vivi's {0} ability")
	}
	passUntilStackEmpty(t, e, 20)
	if life := e.G.Players[0].Life; life != 20 {
		t.Fatalf("seat 0 life = %d, want 20 (the unless cost was paid)", life)
	}
	if discard {
		if z := e.G.Obj(fodder).Zone; z != state.ZGraveyard {
			t.Fatalf("Toll Fodder zone = %s, want Graveyard (the discard part was paid)", z)
		}
	}
	marks := 0
	for _, ev := range e.L.Events {
		if ev.Kind == events.ManaActivate && ev.Obj == vivi {
			marks++
		}
	}
	if marks != 1 {
		t.Fatalf("Vivi ManaActivate markers = %d, want 1 (the activation records the limit)", marks)
	}
	givePriority(e, 0)
	if hasActivateOption(e, vivi) {
		t.Fatalf("Vivi's once-each-turn ability offered again after paying the unless cost: %+v", e.Pending().Options)
	}
}

// objOptionAt returns the index of d's option naming obj, or -1.
func objOptionAt(d *decision.Decision, obj state.ObjID) int {
	for _, o := range d.Options {
		if o.Obj == obj {
			return o.Index
		}
	}
	return -1
}

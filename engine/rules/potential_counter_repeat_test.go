package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// icebergPlan builds seat 0 with Iceberg holding ice ice counters as its only
// permanent and Kozilek's Command in hand, the counters placed before the
// main-phase priority decision is posed, and returns the potential payment
// plan of the cast (ok false when the potential walk does not list it).
func icebergPlan(t *testing.T, ice int32) (PotentialPlan, bool) {
	t.Helper()
	reg := testutil.CorpusRegistry(t)
	deck := []*cards.Card{lookup(t, reg, "Iceberg"), lookup(t, reg, "Kozilek's Command")}
	cfg := Config{Seed: 7, Names: []string{"a", "b"},
		Decks:  [][]*cards.Card{append(deck, mountainDeck(t, 40-len(deck))...), mountainDeck(t, 40)},
		Tokens: reg.Tokens,
	}
	e := New(seatZeroStart(cfg))
	e.Advance()
	moveToBattlefield(t, e, findAndMoveToHand(t, e, 0, "Iceberg"))
	cmd := findAndMoveToHand(t, e, 0, "Kozilek's Command")
	iceberg := putCountersOn(t, e, 0, "Iceberg", "ICE", ice)
	e.pending = nil
	e.Advance()
	driveToStep(t, e, 3, 0, state.StepMain1)
	if bf := e.G.Zone(state.ZBattlefield, 0); len(bf) != 1 || bf[0] != iceberg {
		t.Fatalf("precondition: Iceberg is seat 0's only permanent, battlefield %v", bf)
	}
	o := e.G.Obj(iceberg)
	have := int32(0)
	for _, c := range o.Counters {
		if c.Kind == "ICE" {
			have = c.N
		}
	}
	if have != ice || o.Tapped || e.G.Players[0].Pool.Total() != 0 {
		t.Fatalf("precondition: untapped Iceberg with %d ice counters and an empty pool, got %d (tapped %v, pool %v)",
			ice, have, o.Tapped, e.G.Players[0].Pool)
	}
	d := e.Pending()
	if d == nil || d.Kind != decision.KPriority || d.Player != 0 {
		t.Fatalf("precondition: seat 0's priority decision is pending, got %+v", d)
	}
	activate := false
	for _, op := range d.Options {
		activate = activate || op.Kind == "activate" && op.Obj == iceberg
	}
	if !activate {
		t.Fatal("precondition: Iceberg's mana ability is not offered")
	}
	for _, pp := range e.PotentialPaymentPlans(0) {
		if pp.Action.Kind == "cast" && pp.Action.Obj == cmd {
			return pp, true
		}
	}
	return PotentialPlan{}, false
}

// CR 605.3a with CR 601.2g: a mana ability with no {T} in its cost can be
// activated again while its cost can still be paid, so Iceberg's "Remove an
// ice counter from Iceberg: Add {C}" makes {C}{C} from two ice counters. The
// potential bound admitted the ability once and withheld Kozilek's Command
// ({X}{C}{C}, X-bound at X=0) on a board where Iceberg is the only source.
// One ice counter makes {C} alone, so the cast stays withheld there.
func TestCounterRemovalRepeatFundsXBoundCast(t *testing.T) {
	if pp, ok := icebergPlan(t, 1); ok && pp.Reason == "" {
		t.Fatalf("one ice counter makes only {C}, yet Kozilek's Command ({X}{C}{C}) is offered: %+v", pp)
	}
	pp, ok := icebergPlan(t, 2)
	if !ok {
		t.Fatal("CR 605.3a: two ice counters fund {C}{C}, yet the potential walk withholds Kozilek's Command")
	}
	if pp.Reason != "" || len(pp.Script) == 0 {
		t.Fatalf("Kozilek's Command is payable through two Iceberg activations: reason %q detail %q script %d",
			pp.Reason, pp.Detail, len(pp.Script))
	}
}

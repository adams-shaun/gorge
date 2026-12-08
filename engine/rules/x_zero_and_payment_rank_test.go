package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// The two cross-engine differences of 2026-12-04 (xengine-results-1204.md G5
// and G7) are pinned here against the engine as it stands, because both
// triaged as planner/offer behaviour the parity drivers can only observe:
//
//   - G7: a {X}{U}{U} instant is a legal cast at X = 0 when exactly {U}{U} is
//     available (CR 107.1b, 601.2f). The engine offers it, plans it from the
//     two sources, announces X = 0 and pays {U}{U}: the cast is not withheld.
//   - G5/D-XPAR1: among the sets that pay with the fewest non-creature
//     sources, the ascending list of source ids decides -- a land whose mana
//     ability is a printed activated ability (Remote Isle) has no preference
//     over a basic land, so the lowest ids are what a plan taps.

// xZeroPaymentSrc is a {X}{U}{U} instant whose only other part is the two
// blue pips (the shape of the 12-04 G7 card).
const xZeroPaymentSrc = "Name:Zero X Draw\nManaCost:X U U\nTypes:Instant\nA:SP$ Draw | NumCards$ 1\nOracle:x\n"

// TestXZeroCastIsOfferedAndPaidAtZero: with {U}{U} floating the cast is
// offered, X = 0 is announced, and the pool is emptied paying {U}{U}.
func TestXZeroCastIsOfferedAndPaidAtZero(t *testing.T) {
	t.Parallel()
	e, _, spell := newFixtureDeck(t, 9421, xZeroPaymentSrc)
	var lands []state.ObjID
	for i := 0; i < 2; i++ {
		lands = append(lands, onBoard(t, e, 0, lrIsland))
	}
	ppPriority(t, e)
	for _, id := range lands {
		src := id
		ppChoose(t, e, func(o decision.Option) bool { return o.Kind == "activate" && o.Obj == src })
	}
	d := ppPriority(t, e)
	offered := false
	for _, o := range d.Options {
		if o.Kind == "cast" && o.Obj == spell {
			offered = true
		}
	}
	if !offered {
		t.Fatalf("{X}{U}{U} not offered with {U}{U} floating: %+v", d.Options)
	}
	ppChoose(t, e, func(o decision.Option) bool { return o.Kind == "cast" && o.Obj == spell })
	for n := 0; n < 8; n++ {
		d := e.Pending()
		if d == nil || d.Kind == decision.KPriority {
			break
		}
		ppChoose(t, e, func(o decision.Option) bool { return o.Kind == "x" && o.Amount == 0 })
	}
	o := e.G.Obj(spell)
	if o.Zone != state.ZStack || o.X != 0 {
		t.Fatalf("after announcing X = 0: zone %v X %d", o.Zone, o.X)
	}
	if got := e.G.Players[0].Pool.Total(); got != 0 {
		t.Fatalf("pool after paying {U}{U} = %d, want 0", got)
	}
}

// TestXCastIsAPaymentActionAtZero: with the pool empty and exactly two
// untapped Islands, the {X}{U}{U} cast is offered as a PaymentAction whose
// plan taps both and pays {U}{U} at X = 0 (CR 107.1b: X is announced as the
// spell is cast, and 0 is a legal announcement). Submitting that plan
// validates and puts the spell on the stack with X = 0 and an empty pool.
func TestXCastIsAPaymentActionAtZero(t *testing.T) {
	t.Parallel()
	e, _, spell := newFixtureDeck(t, 9431, xZeroPaymentSrc)
	for i := 0; i < 2; i++ {
		onBoard(t, e, 0, lrIsland)
	}
	d := ppPriority(t, e)
	e.EnsurePaymentActions()
	var action *decision.PaymentAction
	for i := range d.PaymentActions {
		if a := &d.PaymentActions[i]; a.Cast.Object == spell && len(a.Plans) != 0 {
			action = a
		}
	}
	if action == nil {
		t.Fatalf("{X}{U}{U} with two untapped Islands is not a PaymentAction with a plan: %+v", d.PaymentActions)
	}
	plan := action.Plans[0]
	if len(plan.Activations) != 2 {
		t.Fatalf("X = 0 plan taps %d sources, want 2: %+v", len(plan.Activations), plan)
	}
	if err := e.ValidateCastPayment(0, action.Cast, plan); err != nil {
		t.Fatalf("ValidateCastPayment refused the offered X = 0 plan: %v", err)
	}
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player,
		Payment: &decision.PaymentSelection{ActionID: action.ID, Plan: decision.ClonePaymentPlan(plan)}}); err != nil {
		t.Fatalf("submit the planned {X} cast: %v", err)
	}
	for n := 0; n < 8; n++ {
		d := e.Pending()
		if d == nil || d.Kind == decision.KPriority {
			break
		}
		if d.PaymentFallback != nil {
			t.Fatalf("planned X = 0 cast fell back: %+v", d.PaymentFallback)
		}
		ppChoose(t, e, func(o decision.Option) bool { return o.Kind == "x" && o.Amount == 0 })
	}
	o := e.G.Obj(spell)
	if o.Zone != state.ZStack || o.X != 0 {
		t.Fatalf("after the planned cast: zone %v X %d", o.Zone, o.X)
	}
	if got := e.G.Players[0].Pool.Total(); got != 0 {
		t.Fatalf("pool after the planned {U}{U} = %d, want 0", got)
	}
}

// TestPaymentPlanTapsTheLowestRefSources is the game-0 payment shape of the
// 12-04 run (canon-fixed g=0 k=88): five untapped {U} sources -- a Remote Isle
// (printed mana ability) and four basic Islands -- paying {2}{U}. The plan must
// tap the three lowest source ids (D-XPAR1's ascending-ref tie-break).
func TestPaymentPlanTapsTheLowestRefSources(t *testing.T) {
	t.Parallel()
	const src = "Name:Low Ref Draw\nManaCost:2 U\nTypes:Instant\nA:SP$ Draw | NumCards$ 1\nOracle:x\n"
	e, _, spell := newFixtureDeck(t, 9441, src)
	ids := []state.ObjID{onBoardCard(t, e, 0, corpusCard(t, "Remote Isle"))}
	for i := 0; i < 4; i++ {
		ids = append(ids, onBoard(t, e, 0, lrIsland))
	}
	ppPriority(t, e)
	e.EnsurePaymentActions()
	d := e.Pending()
	var plan *decision.PaymentPlan
	for i := range d.PaymentActions {
		if d.PaymentActions[i].Cast.Object == spell && len(d.PaymentActions[i].Plans) != 0 {
			plan = &d.PaymentActions[i].Plans[0]
		}
	}
	if plan == nil {
		t.Fatalf("no payment action with a plan for the cast: %+v", d.PaymentActions)
	}
	if len(plan.Activations) != 3 {
		t.Fatalf("plan taps %d sources, want 3", len(plan.Activations))
	}
	for i, want := range ids[:3] {
		if got := plan.Activations[i].Source; got != want {
			t.Fatalf("plan taps %v, want the three lowest %v", plan.Activations, ids[:3])
		}
	}
}

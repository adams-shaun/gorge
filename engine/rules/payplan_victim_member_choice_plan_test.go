package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/rules/pay"
)

// PlanCastPayment's post-search victim check (CR 601.2g-h): two mana
// creatures of one class beside an altar, only the lower-id one a legal
// victim. The search's witness taps the lower-id member; the planner must
// still return the plan that taps the other member and sacrifices it, never
// "insufficient", and the named victim is never a plan source.
func TestPaymentPlanVictimMemberChoice(t *testing.T) {
	t.Parallel()

	// Control: both creatures legal victims, the plan taps the lower-id one,
	// so the restricted board below really needs the other member choice.
	ctl, ctlSpell, ctlAltar, ctlFirst, ctlSecond := memberChoiceBoard(t, 4733, memberChoiceDorkSrc, memberChoiceDorkSrc)
	got := ctl.PlanCastPayment(0, paymentCast(ctlSpell))
	if got.Plan == nil || got.Reason != "" {
		t.Fatalf("control plan = reason %q detail %q, want a plan", got.Reason, got.Detail)
	}
	source, victim := memberChoiceSteps(t, *got.Plan, ctlAltar)
	if source != ctlFirst || victim != ctlSecond {
		t.Fatalf("control: source %d victim %d, want source %d victim %d", source, victim, ctlFirst, ctlSecond)
	}

	e, spell, altar, first, second := memberChoiceBoard(t, 4734, memberChoiceDorkSrc, memberChoiceKeptSrc)
	if e.sacrificeBlockedForCost(first, pay.CostCauseActivated) || !e.sacrificeBlockedForCost(second, pay.CostCauseActivated) {
		t.Fatalf("precondition: want only creature %d sacrifice-blocked, not %d", second, first)
	}
	got = e.PlanCastPayment(0, paymentCast(spell))
	if got.Plan == nil || got.Reason != "" {
		t.Fatalf("plan = reason %q detail %q, want a plan: another member of the class funds the altar's victim", got.Reason, got.Detail)
	}
	source, victim = memberChoiceSteps(t, *got.Plan, altar)
	if source != second || victim != first {
		t.Fatalf("source %d victim %d, want source %d victim %d", source, victim, second, first)
	}
	for _, a := range got.Plan.Activations {
		if a.Source == victim {
			t.Fatalf("victim %d is also a plan source: %+v", victim, got.Plan.Activations)
		}
	}
}

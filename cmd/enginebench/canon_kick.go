// The follower's own kicked cast (CR 601.2b, 702.33a).
//
// gorge's one-click planner (plannedPriorityCast) plans only the plain cast, an
// alternate face and a may-play or flashback cast: the additional-cost families,
// a kicked cast among them, stay with the manual walk, which lists the kicked
// option only when the floating pool already pays it. The canonical flow never
// floats mana, so no kicked cast would ever be offered. The potential-cast walk
// does price the kicked mode (PotentialPaymentPlans: Mode "kicked", with a
// witness), so the follower offers the kicked cast as a payment action of its
// own: an announce of PlannedCast{Mode: "kicked"} begins the ordinary kicked
// cast (plannedCastOption maps the action's CastMode to the option's Mode) and
// its CR 601.2g window is paid like any announced cast's.
//
// The same walk also names a cast "as though it had flash" for an extra cost
// (Mode "mayflash"), which neither it nor the planner prices; canon_mayflash.go
// lists that one.
package main

import (
	"os"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// kickedCastsOn reports whether kicked casts are listed. It is the leader's
// own switch (gaussian's `XENGINE_KICKED_CASTS`): "0" or "off" turns the
// listing off on both sides, anything else (or unset) leaves it on.
func kickedCastsOn() bool {
	v, ok := os.LookupEnv("XENGINE_KICKED_CASTS")
	return !ok || (v != "0" && v != "off")
}

// addKickedCasts appends one payment action per payable kicked cast the
// potential-cast walk prices, to the pending priority decision d. Only the
// announce route (-pay-min) can begin them: the witness a planned submit
// would carry is not the cast planner's, so the follower never submits one.
func (c *canonGame) addKickedCasts(d *decision.Decision) {
	if !c.payMin {
		return
	}
	kicked := kickedCastsOn()
	p := d.Acting()
	for _, pp := range c.e.PotentialPaymentPlans(p) {
		a := pp.Action
		if a.Kind == "cast" && a.Mode == "mayflash" {
			c.addMayflashCast(d, a.Obj, a.Label)
			continue
		}
		if a.Kind != "cast" || a.Mode != "kicked" || !kicked || pp.Plan == nil || pp.Reason != "" {
			continue
		}
		o := c.e.G.Obj(a.Obj)
		if o == nil || o.Zone != state.ZHand {
			continue
		}
		cast := decision.PlannedCast{Object: a.Obj, Face: int(o.FaceIdx), Origin: "hand", Mode: "kicked"}
		aid, err := decision.PaymentActionID(decision.PaymentPlanV1, d.Seq, d.Player, cast)
		if err != nil {
			continue
		}
		plan := decision.ClonePaymentPlan(*pp.Plan)
		if pid, err := decision.PaymentPlanID(d.Seq, d.Player, cast, plan); err == nil {
			plan.ID = pid
		}
		d.PaymentActions = append(d.PaymentActions, decision.PaymentAction{
			ID: aid, Cast: cast, Label: a.Label, Plans: []decision.PaymentPlan{plan}})
	}
}

// The follower's cast "as though it had flash" for an extra cost (Forge's
// K:MayFlashCost; CR 702.8a, 601.2f).
//
// Off sorcery timing gorge's legal walk offers such a card only as a cast of
// mode "mayflash" at its printed cost plus the keyword's extra, and only once
// the floating pool pays it; neither the one-click planner nor the
// potential-cast walk prices it (the walk reports it "unsupported"). So the
// follower never listed the cast where the leader does: gaussian lists it as
// the plain cast at instant timing. The follower prices it itself from the
// printed cost and the extra (plain mana symbols only), lists it with the plain
// cast's code when the canonical-minimum set pays it, and begins it as a shape
// cast (canon_shape.go): it floats that set, then takes the board's mayflash
// cast. In a main phase the plain cast covers the card and nothing is added.
package main

import (
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// addMayflashCast appends a payment action for the mayflash cast of obj to the
// priority decision d when no other cast of obj is offered, its cost is plain
// mana and the canonical-minimum set of d's sources pays it.
func (c *canonGame) addMayflashCast(d *decision.Decision, obj state.ObjID, label string) {
	if c.castCovered(d, obj) || castOptionFor(d, obj) {
		return
	}
	o := c.e.G.Obj(obj)
	if o == nil || o.Zone != state.ZHand || o.Face() == nil {
		return
	}
	extra, ok := o.Face().KeywordParam("MayFlashCost")
	if !ok {
		return
	}
	cost, ok := plainManaCost(o.Face().ManaCost + " " + extra)
	if !ok {
		return
	}
	var pool [6]int64
	for i := 0; i < 6; i++ {
		if v := c.e.G.Players[d.Player].Pool[i]; v > 0 {
			pool[i] = int64(v)
		}
	}
	if _, ok := c.payMinPlan(c.floatSources(d), cost, pool); !ok {
		return
	}
	cast := decision.PlannedCast{Object: obj, Face: int(o.FaceIdx), Origin: "hand", Mode: "mayflash"}
	aid, err := decision.PaymentActionID(decision.PaymentPlanV1, d.Seq, d.Player, cast)
	if err != nil {
		return
	}
	d.PaymentActions = append(d.PaymentActions, decision.PaymentAction{
		ID: aid, Cast: cast, Label: label, Plans: []decision.PaymentPlan{{Cost: cost}}})
	acts := map[string]decision.PaymentCost{}
	if v, ok := shapeActs.Load(c); ok {
		acts = v.(map[string]decision.PaymentCost)
	}
	acts[aid] = cost
	shapeActs.Store(c, acts)
}

// plainManaCost reads a space-separated cost of generic numbers and W U B R G C
// symbols into a payment cost; false for anything else (hybrid, Phyrexian, X,
// snow), which the follower does not price.
func plainManaCost(s string) (decision.PaymentCost, bool) {
	var pc decision.PaymentCost
	for _, tok := range strings.Fields(s) {
		if n, err := strconv.Atoi(tok); err == nil && n >= 0 {
			pc.Generic += uint32(n)
			continue
		}
		i := strings.Index("WUBRGC", tok)
		if len(tok) != 1 || i < 0 {
			return decision.PaymentCost{}, false
		}
		pc.Mana[i]++
	}
	return pc, true
}

// castOptionFor reports whether d lists a board cast option of obj.
func castOptionFor(d *decision.Decision, obj state.ObjID) bool {
	for i := range d.Options {
		if o := &d.Options[i]; o.Kind == "cast" && o.Obj == obj {
			return true
		}
	}
	return false
}

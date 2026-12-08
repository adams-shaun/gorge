// The follower's own cast of a card whose cost shape the one-click planner
// declines (CR 601.2b, 601.2f).
//
// gorge's priority offer (paymentActionsForPriority) plans a plain cast through
// PlanCastPayment, which declines a cost it does not compose: an either-or
// additional cost ("sacrifice a creature or pay {3}{B}") or a reduction that
// depends on the target chosen. The offer records such a cast in
// Decision.PotentialShapeCasts and lists no payment action for it, and the
// board ask lists the cast only when the floating pool already pays it, which
// the canonical flow never arranges. So the follower never offered a cast the
// rules allow and the leader lists. The potential-cast walk does price it from
// its composed cost (PotentialPaymentPlans: Mode "", with a witness), so the
// follower offers it as a payment action of its own, like the kicked cast
// (canon_kick.go).
//
// The announce route cannot begin it: Submit's ValidateCastAnnounce asks the
// same one-click planner, which declines the shape again. So the follower
// casts it the way gorge's own auto-pay bot does (botpolicy tapTarget): it
// floats mana first, then takes the board's cast option, which the board lists
// once the floating pool pays the cast. What it floats is the canonical-minimum
// set (paymin.go, grain rule 2) for the cost the potential-cast walk priced,
// so the sources match the ones the leader taps for that cost. The cast's own
// asks (the additional cost's choice, the targets) follow as usual.
package main

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// shapeFloat is a shape cast being begun: the mana activations still to make
// at priority, then the board's cast of obj.
type shapeFloat struct {
	obj   state.ObjID
	mode  string
	steps []payStep
	// rest is the planned steps the cheapest listing set (shapeCheapest) does
	// not hold: owed to the CR 601.2g window when the chosen target leaves a
	// balance.
	rest []payStep
	// pick is 1 + the option to answer the colour ask the last floated
	// activation poses (canon_floatpick.go), 0 when none is due.
	pick int
}

// shapeFloats holds each game's shape cast in progress, and shapeActs each
// game's shape payment actions of the pending priority decision (by action
// ID), so canonGame itself carries no new field. Games may run concurrently.
var shapeFloats, shapeActs sync.Map

// shapeMasks holds, by deal, the sources a shape cast floated and the seat
// that holds the floated mana (shapeMask).
var shapeMasks sync.Map

// shapeLeft holds, by game, the planned floats a shape cast did not make
// because the board listed it first (shapeStep). When the chosen target leaves
// the cast owing more, gorge poses a manual mana window and the leftover steps,
// in plan order, pay it (shapeWindow).
var shapeLeft sync.Map

// shapeMask is the part of a shape cast's mana already floated that the leader
// has not paid yet. The leader pays after the cast's targets and choices
// (CR 601.2c, 601.2f-h); the follower floats before it begins the cast, so
// until the pool is spent the floated sources read as untapped to every
// canonical record (the projection and the bot view), which is what the leader's
// board looks like at the cast's own asks.
type shapeMask struct {
	seat state.PlayerID
	ids  []state.ObjID
}

// shapeHides reports whether id is a source a shape cast floated whose mana is
// still in the pool. Once the pool is empty the cast has been paid and the
// mask is dropped.
func shapeHides(d *canonDeal, g *state.Game, id state.ObjID) bool {
	v, ok := shapeMasks.Load(d)
	if !ok {
		return false
	}
	m := v.(*shapeMask)
	if int(m.seat) >= len(g.Players) {
		return false
	}
	empty := true
	for _, n := range g.Players[m.seat].Pool {
		if n > 0 {
			empty = false
			break
		}
	}
	if empty {
		shapeMasks.Delete(d)
		return false
	}
	return slices.Contains(m.ids, id)
}

// addShapeCasts appends one payment action per cast in the priority decision
// d's shape census that the potential-cast walk proves payable and no payment
// action already covers. Only the announce route (-pay-min) begins them: the
// witness is the potential walk's, not the cast planner's, so the follower
// never submits it as a planned payment.
func (c *canonGame) addShapeCasts(d *decision.Decision) {
	if !c.payMin {
		return
	}
	c.e.EnsurePaymentActions()
	shapeActs.Delete(c)
	acts := map[string]decision.PaymentCost{}
	p := d.Acting()
	for _, pp := range c.e.PotentialPaymentPlans(p) {
		a := pp.Action
		if a.Kind != "cast" || pp.Plan == nil || pp.Reason != "" || len(pp.Script) != 0 {
			continue
		}
		o := c.e.G.Obj(a.Obj)
		if o == nil {
			continue
		}
		cast := decision.PlannedCast{Object: a.Obj, Face: int(o.FaceIdx), Origin: "hand"}
		switch {
		case a.Mode == "" && o.Zone == state.ZHand:
			if !slices.Contains(d.PotentialShapeCasts, a.Obj) || c.castCovered(d, a.Obj) {
				continue
			}
		case a.Mode == "mayplay" && o.Zone != state.ZHand:
			// A may-play cast (the library's top, exile, the graveyard) of a
			// cost the planner declines for its shape is never in the shape
			// census (rules plannedCastKind: planCastMayPlay), so the offer
			// builder lists no action for it and the walk is the only witness
			// (a hybrid pip, CR 107.4e).
			if c.castCoveredAny(d, a.Obj) || castOptionFor(d, a.Obj) {
				continue
			}
			cast.Mode = "mayplay"
			cast.Origin = mayPlayOrigin(o.Zone)
		default:
			continue
		}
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
		acts[aid] = plan.Cost
	}
	if len(acts) != 0 {
		shapeActs.Store(c, acts)
	}
}

// shapeBegin starts the shape cast pa if it is one: it plans the floating
// set and makes its first step. It reports whether pa was a shape cast (a
// stop included).
func (c *canonGame) shapeBegin(d *decision.Decision, pa *decision.PaymentAction) bool {
	v, ok := shapeActs.Load(c)
	if !ok {
		return false
	}
	cost, ok := v.(map[string]decision.PaymentCost)[pa.ID]
	if !ok {
		return false
	}
	shapeActs.Delete(c)
	// Under a spend-as-any-type static the leader ranks the sources by ref
	// alone, whatever colour the walk priced a hybrid symbol at (CR 609.4b,
	// 107.4e), as the announced window's plan does (payMinWindow).
	cost = c.anyTypeCost(d.Player, pa.Cast.Object, cost)
	cands := c.floatSources(d)
	var pool [6]int64
	for i := 0; i < 6; i++ {
		if v := c.e.G.Players[d.Player].Pool[i]; v > 0 {
			pool[i] = int64(v)
		}
	}
	steps, ok := c.payMinPlan(cands, cost, pool)
	if !ok {
		c.stop(xcanon.ClassUnencodable, "shape cast: no canonical floating set")
		return true
	}
	f := &shapeFloat{obj: pa.Cast.Object, mode: pa.Cast.Mode, steps: steps}
	c.shapeCheapest(d, f, cands, cost, pool)
	shapeFloats.Store(c, f)
	c.shapeStep(d)
	return true
}

// floatSources lists the mana abilities d offers that make mana, in the
// canonical-minimum candidate order (paymin.go): non-creatures first, then by
// ref and ability.
func (c *canonGame) floatSources(d *decision.Decision) []payCand {
	var cands []payCand
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "activate" {
			continue
		}
		prod, sac, ok := c.probeProductionSac(d, i)
		if !ok {
			continue
		}
		base := payCand{idx: i, ref: c.ref(o.Obj), obj: o.Obj, ability: o.Ability,
			creature: c.isBattlefieldCreature(o.Obj), prod: prod, sac: sac}
		if prod == ([6]int64{}) {
			cands = append(cands, c.floatColourCands(d, base)...)
			continue
		}
		cands = append(cands, base)
	}
	slices.SortStableFunc(cands, func(a, b payCand) int {
		switch {
		case a.creature != b.creature && !a.creature:
			return -1
		case a.creature != b.creature:
			return 1
		case a.ref != b.ref:
			return int(a.ref) - int(b.ref)
		}
		return a.ability - b.ability
	})
	return cands
}

// shapeCheapest replaces f's plan by the canonical-minimum set of the cheapest
// price at which the board lists the cast, when that set is not a prefix of
// the plan for the priced cost: a colour constraint can put the discounted
// cost's sources (one generic source and the coloured one) after a generic
// source the priced plan takes first, and floating the plan's prefix then
// floats a source the leader never taps. The search lowers the generic part of
// the priced cost one at a time and floats each candidate set on a clone, the
// first that lists the cast winning; the planned steps outside it become f.rest.
func (c *canonGame) shapeCheapest(d *decision.Decision, f *shapeFloat, cands []payCand, cost decision.PaymentCost, pool [6]int64) {
	full := f.steps
	for g := uint32(0); g < cost.Generic; g++ {
		lower := cost
		lower.Generic = g
		steps, ok := c.payMinPlan(cands, lower, pool)
		if !ok || len(steps) >= len(full) || !c.shapeProbe(d, f, steps) {
			continue
		}
		rest := slices.Clone(full)
		for _, st := range steps {
			if i := slices.IndexFunc(rest, func(r payStep) bool { return r.obj == st.obj && r.ability == st.ability }); i >= 0 {
				rest = slices.Delete(rest, i, i+1)
			}
		}
		f.steps, f.rest = steps, rest
		return
	}
}

// shapeProbe floats steps on a clone of the engine and reports whether the
// board then lists the cast f is floating for.
func (c *canonGame) shapeProbe(d *decision.Decision, f *shapeFloat, steps []payStep) bool {
	ce := c.e.Clone()
	for _, st := range steps {
		cd := ce.Pending()
		if cd == nil || cd.Player != d.Player {
			return false
		}
		idx := slices.IndexFunc(cd.Options, func(o decision.Option) bool {
			return o.Kind == "activate" && o.Obj == st.obj && o.Ability == st.ability
		})
		if idx < 0 || ce.Submit(decision.Intent{Seq: cd.Seq, Player: cd.Player, Choices: []int{idx}}) != nil {
			return false
		}
		if st.pick != 0 {
			qa := ce.Pending()
			if qa == nil || qa.Kind != decision.KChoose ||
				ce.Submit(decision.Intent{Seq: qa.Seq, Player: qa.Player, Choices: []int{st.pick - 1}}) != nil {
				return false
			}
		}
	}
	cd := ce.Pending()
	return cd != nil && cd.Player == d.Player && c.shapeListed(cd, f)
}

// shapeStep answers a priority decision of a shape cast in progress: the next
// floating activation, then the board's cast. It reports whether one was in
// progress.
func (c *canonGame) shapeStep(d *decision.Decision) bool {
	v, ok := shapeFloats.Load(c)
	if !ok {
		return false
	}
	f := v.(*shapeFloat)
	// The board lists the cast once the floating pool pays it at the cheapest
	// price its target can give it (a reduction that depends on the target is
	// not known yet), so the follower floats no more than that: the rest, if
	// the chosen target leaves a balance, is paid in the CR 601.2g window as
	// the leader pays it.
	if len(f.steps) != 0 && !c.shapeListed(d, f) {
		st := f.steps[0]
		f.steps = f.steps[1:]
		for i := range d.Options {
			if o := &d.Options[i]; o.Kind == "activate" && o.Obj == st.obj && o.Ability == st.ability {
				f.pick = st.pick
				m := &shapeMask{seat: d.Player}
				if v, ok := shapeMasks.Load(c.deal); ok {
					m.ids = append(m.ids, v.(*shapeMask).ids...)
				}
				m.ids = append(m.ids, o.Obj)
				shapeMasks.Store(c.deal, m)
				c.choose(d, i)
				return true
			}
		}
		shapeFloats.Delete(c)
		c.stop(xcanon.ClassUnencodable, "shape cast: a floating source is gone")
		return true
	}
	shapeFloats.Delete(c)
	if len(f.steps) != 0 || len(f.rest) != 0 {
		f.steps = append(f.steps, f.rest...)
		f.rest = nil
		shapeLeft.Store(c, f)
	} else {
		shapeLeft.Delete(c)
	}
	for i := range d.Options {
		if o := &d.Options[i]; o.Kind == "cast" && o.Obj == f.obj && o.Mode == f.mode && o.AltCostIndex == 0 && o.MayPlayPerm == "" {
			c.ctxAct, c.ctxSrc = xcanon.ActCast, f.obj
			c.payBeginCast(d, f.obj)
			c.choose(d, i)
			return true
		}
	}
	c.stop(xcanon.ClassUnencodable, "shape cast: not offered after floating")
	return true
}

// shapeUnmask drops the mask at a pick of a cast's cost (a sacrifice, a
// discard: CR 601.2h). The leader pays its mana first (CR 601.2g), so at that
// ask its sources are tapped already; the follower's floated pool is spent
// only after the pick, and the board it shows must be the leader's.
func (c *canonGame) shapeUnmask(cands []cand) {
	if _, ok := shapeMasks.Load(c.deal); !ok {
		return
	}
	for i := range cands {
		if xcanon.Unpack(cands[i].code).Act == xcanon.ActPick {
			shapeMasks.Delete(c.deal)
			return
		}
	}
}

// shapeWindow answers gorge's manual mana window ("activate" options and
// "done") of a shape cast whose chosen target left a balance after the early
// float: the next leftover planned step, or the first source offered when the
// plan is spent. It reports whether d was that window.
func (c *canonGame) shapeWindow(d *decision.Decision) bool {
	if !c.payMin {
		return false
	}
	var f *shapeFloat
	if v, ok := shapeLeft.Load(c); ok {
		f = v.(*shapeFloat)
	}
	for f != nil && len(f.steps) != 0 {
		st := f.steps[0]
		f.steps = f.steps[1:]
		for i := range d.Options {
			if o := &d.Options[i]; o.Kind == "activate" && o.Obj == st.obj && o.Ability == st.ability {
				f.pick = st.pick
				c.choose(d, i)
				return true
			}
		}
	}
	for i := range d.Options {
		if d.Options[i].Kind == "activate" {
			c.choose(d, i)
			return true
		}
	}
	return false
}

// shapeListed reports whether the board already lists the cast f is floating
// for.
func (c *canonGame) shapeListed(d *decision.Decision, f *shapeFloat) bool {
	for i := range d.Options {
		if o := &d.Options[i]; o.Kind == "cast" && o.Obj == f.obj && o.Mode == f.mode && o.AltCostIndex == 0 && o.MayPlayPerm == "" {
			return true
		}
	}
	return false
}

// castCoveredAny reports whether a payment action of d casts obj in any mode.
func (c *canonGame) castCoveredAny(d *decision.Decision, obj state.ObjID) bool {
	for i := range d.PaymentActions {
		if d.PaymentActions[i].Cast.Object == obj {
			return true
		}
	}
	return false
}

// mayPlayOrigin is the PlannedCast.Origin of a may-play zone (rules
// plannedMayPlayOrigin).
func mayPlayOrigin(z state.Zone) string {
	switch z {
	case state.ZGraveyard:
		return "graveyard"
	case state.ZLibrary:
		return decision.OriginLibrary
	}
	return "exile"
}

// castCovered reports whether a payment action of d already casts obj plainly.
func (c *canonGame) castCovered(d *decision.Decision, obj state.ObjID) bool {
	for i := range d.PaymentActions {
		if pa := &d.PaymentActions[i]; pa.Cast.Object == obj && pa.Cast.Mode == "" {
			return true
		}
	}
	return false
}

// altAddCost answers the either-or additional cost's choice (CR 601.2b) of a
// shape cast the follower began (gorge's "altaddcost" ask), which no canonical
// decision names: the floated pool already holds the canonical set for the
// priced cost, so the part it pays is the part the potential-cast walk
// priced. The pool pays a "Pay ..." part when it holds more mana than that
// part alone (the spell's own cost rides beside it); otherwise the
// non-mana part (the sacrifice) is the one priced.
func (c *canonGame) altAddCost(d *decision.Decision) {
	var pool int64
	for _, v := range c.e.G.Players[d.Player].Pool {
		pool += int64(v)
	}
	pick := -1
	for i := range d.Options {
		need, isPay := altAddPayTotal(d.Options[i].Label)
		if isPay && pool > need {
			pick = i
			break
		}
		if !isPay && pick < 0 {
			pick = i
		}
	}
	if pick < 0 {
		c.unencodable("additional cost choice without a payable part")
		return
	}
	c.choose(d, pick)
}

// altAddPayTotal reads a "Pay 3 B" part label: the mana it names, and whether
// it is a mana part at all.
func altAddPayTotal(label string) (int64, bool) {
	rest, ok := strings.CutPrefix(label, "Pay ")
	if !ok {
		return 0, false
	}
	var n int64
	for _, f := range strings.Fields(rest) {
		if v, err := strconv.ParseInt(f, 10, 64); err == nil {
			n += v
		} else if strings.Trim(f, "WUBRGC") == "" {
			n += int64(len(f))
		} else {
			return 0, false
		}
	}
	return n, true
}

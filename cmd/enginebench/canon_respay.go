package main

import (
	"sort"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// canon_respay.go: -pay-min for a triggered ability's optional mana cost paid
// during its resolution ("you may pay {1}. If you do, ...").
//
// gorge asks that election as trigger_cost_pay (its planner taps the sources),
// trigger_cost_decline, and -- when its planner can fund the cost --
// trigger_cost_pay_manual: the manual window, one "activate" option per
// untapped source plus "done", re-asked after every activation while the pool
// cannot pay. Under -pay-min the driver takes the manual route and answers that
// window with the canonical-minimum set (grain rule 2), as payMinWindow does
// for a cast's CR 601.2g window. The cost is read from the pay option's label
// (gorge's cost phrase, "Pay 1 G"); a label with anything but generic and
// coloured mana keeps gorge's own planner.

// resPay is one resolution payment in progress.
type resPay struct {
	on       bool
	cost     decision.PaymentCost
	planned  bool
	fallback bool // no canonical set: gorge's order
	plan     []resStep
	colour   int // the colour option to answer next, or -1
}

// resStep is one planned activation: the source and, when activating it asks
// a colour, the colour option to answer.
type resStep struct {
	obj    state.ObjID
	colour int
}

// resPayCost parses gorge's mana cost phrase ("Pay 2 W U"). ok is false for a
// phrase with any other clause or symbol.
func resPayCost(label string) (decision.PaymentCost, bool) {
	var c decision.PaymentCost
	s := strings.TrimSpace(label)
	if !strings.HasPrefix(strings.ToLower(s), "pay ") {
		return c, false
	}
	found := false
	for _, tok := range strings.Fields(s[4:]) {
		if n, err := strconv.Atoi(tok); err == nil && n >= 0 {
			c.Generic += uint32(n)
			found = true
			continue
		}
		if len(tok) == 1 {
			if i := strings.IndexByte("WUBRGC", tok[0]); i >= 0 {
				c.Mana[i]++
				found = true
				continue
			}
		}
		return decision.PaymentCost{}, false
	}
	return c, found
}

// resPayElect is yesNo's -pay-min arm for a trigger cost: when the chosen
// answer is gorge's planner route and a manual route is offered, it answers
// the manual route instead and arms the payment. It reports whether it
// answered d.
func (c *canonGame) resPayElect(d *decision.Decision, chosen int) bool {
	if !c.payMin || d.Options[chosen].Kind != "trigger_cost_pay" {
		return false
	}
	cost, ok := resPayCost(d.Options[chosen].Label)
	if !ok {
		return false
	}
	for i := range d.Options {
		if d.Options[i].Kind == "trigger_cost_pay_manual" {
			c.res = resPay{on: true, cost: cost, colour: -1}
			c.choose(d, i)
			return true
		}
	}
	return false
}

// resWindow reports whether d is gorge's manual resolution-payment window:
// "activate" options and one "done".
func resWindow(d *decision.Decision) bool {
	if d.Kind != decision.KChoose || len(d.Options) == 0 || d.ManaPayment != nil {
		return false
	}
	done := false
	for i := range d.Options {
		switch d.Options[i].Kind {
		case "activate":
		case "done":
			done = true
		default:
			return false
		}
	}
	return done
}

// resColourAsk reports whether d is the colour ask of a source being activated
// in the window: every option is "mana".
func resColourAsk(d *decision.Decision) bool {
	if d.Kind != decision.KChoose || len(d.Options) == 0 || d.ManaPayment != nil {
		return false
	}
	for i := range d.Options {
		if d.Options[i].Kind != "mana" {
			return false
		}
	}
	return true
}

// resInternal answers the armed payment's window and colour asks. It reports
// whether it answered d.
func (c *canonGame) resInternal(d *decision.Decision) bool {
	if !c.res.on {
		return false
	}
	if c.res.colour >= 0 && resColourAsk(d) {
		i := c.res.colour
		c.res.colour = -1
		if i >= len(d.Options) {
			i = 0
		}
		c.choose(d, i)
		return true
	}
	if !resWindow(d) {
		return false
	}
	if !c.res.planned {
		c.res.planned = true
		c.payBeginWindow(d)
		steps, ok := c.resPlan(d)
		if !ok {
			// No canonical set found: gorge's own order, as before -pay-min.
			c.notePayMinFallback()
			c.res.plan, c.res.fallback = nil, true
		} else {
			c.res.plan = steps
		}
	}
	for len(c.res.plan) > 0 {
		st := c.res.plan[0]
		c.res.plan = c.res.plan[1:]
		for i := range d.Options {
			if d.Options[i].Kind == "activate" && d.Options[i].Obj == st.obj {
				c.res.colour = st.colour
				c.choose(d, i)
				return true
			}
		}
	}
	// The plan is spent (or there was none): Done when the window offers only
	// it, otherwise the first source, gorge's order.
	for i := range d.Options {
		if d.Options[i].Kind == "activate" && c.res.fallback {
			c.choose(d, i)
			return true
		}
	}
	for i := range d.Options {
		if d.Options[i].Kind == "done" {
			c.res = resPay{colour: -1}
			c.choose(d, i)
			return true
		}
	}
	return false
}

// resPlan probes every offered source on a clone (each colour of a source that
// asks one is its own candidate) and runs the canonical payment rule over them.
func (c *canonGame) resPlan(d *decision.Decision) ([]resStep, bool) {
	var cands []payCand
	var colour []int
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "activate" {
			continue
		}
		prods, ok := c.resProbe(d, i)
		if !ok {
			return nil, false
		}
		for j, p := range prods {
			col := -1
			if len(prods) > 1 || p.asked {
				col = j
			}
			cands = append(cands, payCand{idx: len(colour), ref: c.ref(o.Obj), obj: o.Obj,
				sym: strconv.Itoa(len(colour)), creature: c.isBattlefieldCreature(o.Obj), prod: p.prod})
			colour = append(colour, col)
		}
	}
	var pool [6]int64
	for i := 0; i < 6; i++ {
		if v := c.e.G.Players[d.Player].Pool[i]; v > 0 {
			pool[i] = int64(v)
		}
	}
	// payMinPlan wants the candidates in its canonical order (non-creatures,
	// then ascending ref); colour candidates of one source stay adjacent.
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].creature != cands[j].creature {
			return !cands[i].creature
		}
		return cands[i].ref < cands[j].ref
	})
	steps, ok := c.payMinPlan(cands, c.res.cost, pool)
	if !ok || len(steps) == 0 {
		return nil, false
	}
	out := make([]resStep, 0, len(steps))
	for _, st := range steps {
		n, err := strconv.Atoi(st.sym)
		if err != nil || n >= len(colour) {
			return nil, false
		}
		out = append(out, resStep{obj: st.obj, colour: colour[n]})
	}
	return out, true
}

// resProd is one way a source can be activated in the window.
type resProd struct {
	prod  [6]int64
	asked bool // a colour ask chose it
}

// resProbe activates option i of the window on a clone and reads the mana it
// added; when the activation asks a colour, each colour option is probed on
// its own clone.
func (c *canonGame) resProbe(d *decision.Decision, i int) ([]resProd, bool) {
	ce := c.e.Clone()
	cd := ce.Pending()
	if cd == nil || cd.Seq != d.Seq || i >= len(cd.Options) {
		return nil, false
	}
	n0 := len(ce.L.Events)
	if err := ce.Submit(decision.Intent{Seq: cd.Seq, Player: cd.Player, Choices: []int{i}}); err != nil {
		return nil, false
	}
	ask := ce.Pending()
	if ask == nil || !resColourAsk(ask) {
		return []resProd{{prod: manaAdded(ce.L.Events[n0:], d.Player)}}, true
	}
	out := make([]resProd, 0, len(ask.Options))
	for j := range ask.Options {
		ce2 := ce.Clone()
		a2 := ce2.Pending()
		if a2 == nil || a2.Seq != ask.Seq {
			return nil, false
		}
		m0 := len(ce2.L.Events)
		if err := ce2.Submit(decision.Intent{Seq: a2.Seq, Player: a2.Player, Choices: []int{j}}); err != nil {
			return nil, false
		}
		out = append(out, resProd{prod: manaAdded(ce2.L.Events[m0:], d.Player), asked: true})
	}
	return out, true
}

// manaAdded sums the mana evs add to player p's pool, by pool slot.
func manaAdded(evs []events.Event, p state.PlayerID) [6]int64 {
	var out [6]int64
	for _, ev := range evs {
		if ev.Kind == events.ManaAdd && ev.Player == p && ev.Amount > 0 {
			out[probeManaSlot(ev.Counter)] += int64(ev.Amount)
		}
	}
	return out
}

// A trigger's targets and modes as it is placed (docs/hld/26-policies.md#canonical-decisions,
// gap G7). CR 603.3d has a player make the choices for a triggered ability as
// it is put on the stack, so the contract poses each placed trigger's target
// and mode asks right after its ORDER placement, before the next placement.
//
// gorge asks the whole placement in one trigger-order decision and every
// placed trigger's targets after it. So at each placement the follower submits
// the order so far (the triggers not yet placed after it) on a clone, walks
// the clone's asks of the triggers placed so far, poses the current trigger's
// asks there (the earlier ones answered from their plan), and records each
// answer. Once the real order is submitted, each real ask of a placed trigger
// is answered from its recorded answer, unposed.
package main

import (
	"hash/fnv"
	"strconv"
	"sync"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// trigPlans holds each game's open placement plans (canonGame carries no new
// field), cleared at the next priority.
var trigPlans sync.Map

// maxTrigPlanAsks bounds one placement's clone walk.
const maxTrigPlanAsks = 64

type trigAns struct {
	kind    decision.Kind
	fp      uint64
	choices []int
}

type trigPlan struct {
	base    int         // len(Stack) when the order was asked: placement j sits at Stack[base+j]
	answers [][]trigAns // per placement, its asks in order
	next    []int       // real asks answered so far, per placement
	// alive[j] is whether placement j stays on the stack once the order is
	// submitted: a trigger with no legal target is removed as it is put (CR
	// 603.3d), so the view must not show it on the stack (gaussian does not).
	alive []bool

	// While a placed trigger's ask is posed on the clone: choose records
	// instead of submitting, and purpose names src (canon.go).
	posing bool
	src    state.ObjID
	rec    []int
	recOK  bool
}

type trigPlanSet struct{ plans []*trigPlan }

// trigPosing returns the plan whose ask is being posed on a clone, or nil.
func (c *canonGame) trigPosing() *trigPlan {
	v, ok := trigPlans.Load(c)
	if !ok {
		return nil
	}
	for _, p := range v.(*trigPlanSet).plans {
		if p.posing {
			return p
		}
	}
	return nil
}

// trigPlanBegin opens a plan for the trigger-order decision being posed.
func (c *canonGame) trigPlanBegin() *trigPlan {
	p := &trigPlan{base: len(c.e.G.Stack)}
	v, _ := trigPlans.LoadOrStore(c, &trigPlanSet{})
	s := v.(*trigPlanSet)
	s.plans = append(s.plans, p)
	return p
}

// trigPlanKind reports whether d is an ask the contract makes as a trigger is
// placed: a target ask or a modes ask (not a ward or mana unless election).
func trigPlanKind(d *decision.Decision) bool {
	switch d.Kind {
	case decision.KTarget:
		return true
	case decision.KModes:
		return !wardElection(d) && d.ResumeKind != "mana_unless"
	}
	return false
}

// placedIndex is id's placement index in the triggers stacked from base on,
// or -1.
func placedIndex(g *state.Game, base int, id state.ObjID) int {
	if id == 0 || base > len(g.Stack) {
		return -1
	}
	for i, s := range g.Stack[base:] {
		if s == id {
			if o := g.Obj(s); o == nil || state.StackKindOf(g, o) != state.StackKindTriggered {
				return -1
			}
			return i
		}
	}
	return -1
}

// placedAsk is placedIndex for an ask d: a modes ask names its trigger's
// source card, not the stack object, with the trigger already on top of the
// stack (CR 603.3c: the mode is announced as the ability is put on the stack).
// It returns that trigger's placement index and its stack object (0 for
// the ask whose Source is the stack object itself).
func placedAsk(g *state.Game, base int, d *decision.Decision) (int, state.ObjID) {
	if at := placedIndex(g, base, d.Source); at >= 0 {
		if o := g.Obj(d.Source); o != nil {
			return at, o.ID
		}
		return at, 0
	}
	if d.Kind == decision.KModes && d.ResumeKind == "modes" && len(g.Stack) > base {
		top := g.Obj(g.Stack[len(g.Stack)-1])
		if top != nil && state.StackKindOf(g, top) == state.StackKindTriggered && (d.Source == 0 || d.Source == top.Source) {
			return len(g.Stack) - 1 - base, top.ID
		}
	}
	return -1, 0
}

// placedSurvives reports whether placement j of the order full stays on g's
// stack above base. The placements are stacked in order, each by its source; one
// removed as it is put (no legal target, CR 603.3d) leaves no entry, which shows
// only when a later placement of the order is stacked after the gap. A trigger
// gorge has not put yet (it puts one at a time while it asks for targets or
// modes) is not known removed, so it stays listed.
func placedSurvives(g *state.Game, base int, d *decision.Decision, full []int, j int) bool {
	if base > len(g.Stack) || j >= len(full) {
		return true
	}
	pos := base
	matched := make([]bool, len(full))
	for k := range full {
		if pos >= len(g.Stack) {
			break
		}
		if o := g.Obj(g.Stack[pos]); o != nil && state.StackKindOf(g, o) == state.StackKindTriggered && o.Source == d.Options[full[k]].Obj {
			matched[k] = true
			pos++
		}
	}
	if matched[j] {
		return true
	}
	for k := j + 1; k < len(full); k++ {
		if matched[k] {
			return false
		}
	}
	return true
}

// placedAlive counts the first n placements of the open trigger-order plan that
// stay on the stack.
func (c *canonGame) placedAlive(n int) int {
	v, ok := trigPlans.Load(c)
	if !ok {
		return n
	}
	s := v.(*trigPlanSet)
	if len(s.plans) == 0 {
		return n
	}
	alive := s.plans[len(s.plans)-1].alive
	cnt := 0
	for k := 0; k < n; k++ {
		if k >= len(alive) || alive[k] {
			cnt++
		}
	}
	return cnt
}

// optsPrint fingerprints d's options, so a recorded answer is replayed only on
// the ask it was made for.
func optsPrint(d *decision.Decision) uint64 {
	h := fnv.New64a()
	b := make([]byte, 0, 64)
	b = strconv.AppendInt(b, int64(d.Min), 10)
	b = append(b, '/')
	b = strconv.AppendInt(b, int64(d.Max), 10)
	h.Write(b)
	for i := range d.Options {
		o := &d.Options[i]
		b = append(b[:0], o.Kind...)
		b = append(b, ':')
		b = strconv.AppendUint(b, uint64(o.Obj), 10)
		b = append(b, ':')
		b = strconv.AppendInt(b, int64(o.Player), 10)
		b = append(b, ';')
		h.Write(b)
	}
	return h.Sum64()
}

// planPlacement poses, on a clone, the asks of the trigger just placed
// (order's last), with order, then remaining, submitted as the placement.
func (c *canonGame) planPlacement(d *decision.Decision, p *trigPlan, order, remaining []int) {
	j := len(order) - 1
	p.answers = append(p.answers, nil)
	p.next = append(p.next, 0)
	p.alive = append(p.alive, true)
	full := append(append(make([]int, 0, len(order)+len(remaining)), order...), remaining...)
	ce := c.e.Clone()
	if err := ce.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: full}); err != nil {
		return
	}
	p.alive[j] = placedSurvives(ce.G, p.base, d, full, j)
	used := make([]int, j+1)
	for n := 0; n < maxTrigPlanAsks && !c.stopped; n++ {
		pd := ce.Pending()
		if pd == nil || pd.Player != d.Player || !trigPlanKind(pd) {
			return
		}
		at, stackObj := placedAsk(ce.G, p.base, pd)
		if at < 0 || at > j {
			return
		}
		var choices []int
		if at < j {
			if used[at] >= len(p.answers[at]) {
				return
			}
			choices = p.answers[at][used[at]].choices
			used[at]++
		} else {
			src := state.ObjID(0)
			if o := ce.G.Obj(stackObj); o != nil {
				src = o.Source
			}
			p.posing, p.src, p.rec, p.recOK = true, src, nil, false
			saved := c.orderPlaced
			c.orderPlaced = j + 1 // the view has this trigger placed (CR 603.3b)
			c.handle(pd)
			c.orderPlaced = saved
			p.posing = false
			if !p.recOK || c.stopped {
				return
			}
			choices = p.rec
			p.answers[j] = append(p.answers[j], trigAns{kind: pd.Kind, fp: optsPrint(pd), choices: choices})
		}
		if err := ce.Submit(decision.Intent{Seq: pd.Seq, Player: pd.Player, Choices: choices}); err != nil {
			return
		}
	}
}

// trigAnswer answers a real ask of a placed trigger from its plan. It reports
// whether it answered (or stopped).
func (c *canonGame) trigAnswer(d *decision.Decision) bool {
	v, ok := trigPlans.Load(c)
	if !ok {
		return false
	}
	if d.Kind == decision.KPriority {
		trigPlans.Delete(c)
		return false
	}
	if !trigPlanKind(d) {
		return false
	}
	for _, p := range v.(*trigPlanSet).plans {
		at, _ := placedAsk(c.e.G, p.base, d)
		if at < 0 || at >= len(p.answers) || p.next[at] >= len(p.answers[at]) {
			continue
		}
		a := p.answers[at][p.next[at]]
		p.next[at]++
		if a.kind != d.Kind || a.fp != optsPrint(d) {
			c.unencodable("trigger placement %d: its %s ask differs from the one posed as it was placed", at, d.Kind)
			return true
		}
		c.choose(d, a.choices...)
		return true
	}
	return false
}

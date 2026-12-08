// The order of several attackers' combat damage divisions (canon.rs, section
// "Arrange, division and unless"): when several attackers of one combat damage
// step each divide their damage, the contract poses the divisions attacker by
// attacker in ascending canonical attacker ref, every point of one attacker
// before the next. CR 510.1 has the attackers assign at once and fixes no
// order among them.
//
// gorge asks one attacker's division at a time in its own queue order, so the
// follower looks ahead on a clone: it answers each pending division of the
// pass there to learn every attacker's split table (the assignments are
// simultaneous, so one attacker's answer does not change another's table),
// poses all of them in canonical order, and then answers each real ask from
// the split its points named.
package main

import (
	"sort"
	"sync"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
)

// divAnswers holds each game's planned split index per attacker for the
// combat damage pass in progress (canonGame itself carries no new field).
var divAnswers sync.Map

// maxLookaheadDivisions bounds the clone walk; a pass never asks more
// divisions than there are attackers.
const maxLookaheadDivisions = 64

type divAsk struct {
	src    state.ObjID
	nopts  int
	recips []rules.DivisionRecipient
	splits [][]int32
}

// divisionInOrder answers d from the pass's plan, planning it at the pass's
// first division when two or more attackers divide. It reports whether it
// answered (or stopped).
func (c *canonGame) divisionInOrder(d *decision.Decision) bool {
	if v, ok := divAnswers.Load(c); ok {
		plan := v.(map[state.ObjID]int)
		if i, ok := plan[d.Source]; ok {
			delete(plan, d.Source)
			if len(plan) == 0 {
				divAnswers.Delete(c)
			}
			c.choose(d, i)
			return true
		}
		divAnswers.Delete(c)
	}
	if _, _, ok := c.e.PendingCombatDivision(); !ok || d.Source == 0 {
		return false
	}
	asks := c.lookaheadDivisions(d)
	if len(asks) < 2 {
		return false
	}
	sort.SliceStable(asks, func(i, j int) bool { return c.ref(asks[i].src) < c.ref(asks[j].src) })
	plan := make(map[state.ObjID]int, len(asks))
	for _, a := range asks {
		i, ok := c.divisionTablePick(d, a.nopts, a.recips, a.splits)
		if !ok {
			return true
		}
		plan[a.src] = i
	}
	i := plan[d.Source]
	delete(plan, d.Source)
	if len(plan) != 0 {
		divAnswers.Store(c, plan)
	}
	c.choose(d, i)
	return true
}

// lookaheadDivisions answers, on a clone, every combat damage division the
// pass asks of d's chooser from d on, and returns each attacker's table. It
// stops at the first ask that is not such a division.
func (c *canonGame) lookaheadDivisions(d *decision.Decision) []divAsk {
	ce := c.e.Clone()
	var out []divAsk
	seen := map[state.ObjID]bool{}
	for n := 0; n < maxLookaheadDivisions; n++ {
		pd := ce.Pending()
		if pd == nil || pd.Kind != decision.KChoose || pd.Player != d.Player || pd.Source == 0 ||
			len(pd.Options) == 0 || pd.Options[0].Kind != "division" || seen[pd.Source] {
			break
		}
		recips, splits, ok := ce.PendingCombatDivision()
		if !ok {
			break
		}
		seen[pd.Source] = true
		out = append(out, divAsk{src: pd.Source, nopts: len(pd.Options), recips: recips, splits: splits})
		if err := ce.Submit(decision.Intent{Seq: pd.Seq, Player: pd.Player, Choices: []int{0}}); err != nil {
			break
		}
	}
	return out
}

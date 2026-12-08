// The resolution "you may" of the canonical-policy row (CR 608.2d; a free cast
// CR 601.2, 118.9): the contract's one form for it is YES / NO, as gaussian
// poses it (issue #3116).
//
// Gorge poses some of these as an optional one-option pick: a resolving Play
// effect (cast an exiled card or a card in hand without paying, play a hideaway
// card) is a "modes" ask of ResumeKind "play" with Min 0 and exactly one
// option. Left as a pick that is MODE 0 / DONE, which the leader never offers.
// The mapping is narrow: a pick of several objects, a mandatory ask, a modal
// ask and every dig keep their forms (gaussian poses a dig, even of one card,
// as PICK of the card + DONE).
package main

import (
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// resolutionMay reports whether d is one resolving effect's optional,
// one-option "you may" pick.
func resolutionMay(d *decision.Decision) bool {
	if d.Min != 0 || d.Max != 1 || len(d.Options) != 1 || d.Source == 0 || d.Options[0].Obj == 0 {
		return false
	}
	return d.Kind == decision.KModes && d.ResumeKind == "play"
}

// mayYesNo poses the one-option pick as YES / NO: YES picks the option, NO
// declines (the empty answer).
func (c *canonGame) mayYesNo(d *decision.Decision) {
	cands := []cand{
		{code: xcanon.Pack(xcanon.ActYes, 0, 0, 0, 0), idx: 0},
		{code: xcanon.Pack(xcanon.ActNo, 0, 0, 0, 0), idx: -1},
	}
	ch, ok := c.pose(d, xcanon.KindChoose, c.purpose(d), cands)
	if !ok {
		return
	}
	if ch.idx < 0 {
		c.choose(d)
		return
	}
	// YES begins a cast (CR 601.2), though not from priority: its decisions
	// (targets, CR 601.2c) name it as their purpose, as a priority cast's do.
	// The ask itself was posed above with purpose 0.
	c.ctxAct, c.ctxSrc = xcanon.ActCast, d.Options[ch.idx].Obj
	c.choose(d, ch.idx)
}

// The hybrid and Phyrexian pip ask (CR 601.2b, 107.4e, 107.4f): the canon
// contract (docs/hld/26-policies.md#canonical-decisions, gaps G2 and G6) does not pose it.
// The payment settles the split, so the follower answers its first option and
// no canonical decision is written, as the gaussian leader does.
package main

import (
	"strings"

	"github.com/adams-shaun/gorge/engine/decision"
)

// flexPip answers a pay_* choose ask with its first option. It reports
// whether the ask was one.
func (c *canonGame) flexPip(d *decision.Decision, kind string) bool {
	if !strings.HasPrefix(kind, "pay_") {
		return false
	}
	c.choose(d, 0)
	return true
}

package main

import (
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// divisionTable poses a combat damage division from the engine's own split
// table (rules.Engine.PendingCombatDivision): option i gives splits[i][j] to
// recipients[j]. A trampler's table carries the attacked recipient as its last
// bin (CR 702.19b); that bin is offered to a point only once every blocker
// holds its lethal, read off the table as each blocker's least share among the
// splits that give the recipient anything. Every point offers every blocker.
// The picks' counts name the gorge option.
func (c *canonGame) divisionTable(d *decision.Decision, recips []rules.DivisionRecipient, splits [][]int32) {
	if i, ok := c.divisionTablePick(d, len(d.Options), recips, splits); ok {
		c.choose(d, i)
	}
}

// divisionTablePick poses the canonical points of one attacker's split table
// (nopts gorge options) and returns the index of the split they name.
func (c *canonGame) divisionTablePick(d *decision.Decision, nopts int, recips []rules.DivisionRecipient, splits [][]int32) (int, bool) {
	if len(splits) != nopts || len(splits) == 0 || len(recips) == 0 {
		c.unencodable("division table of %d splits for %d options", len(splits), nopts)
		return 0, false
	}
	n := len(recips)
	total := 0
	for _, v := range splits[0] {
		total += int(v)
	}
	// Is the last bin the attacked recipient (a trampler)? Only then does a
	// split give it a point while some blocker is short; find each blocker's
	// lethal as its least share among splits giving the last bin a point.
	trample := false
	lethal := make([]int32, n)
	for i := range lethal {
		lethal[i] = -1
	}
	last := recips[n-1]
	anyDef := false
	if lo := c.e.G.Obj(last.Obj); last.Obj == 0 || lo != nil && !lo.IsBlocking && !lo.IsAttacking {
		trample = true
		for _, sp := range splits {
			if sp[n-1] == 0 {
				continue
			}
			anyDef = true
			for i := 0; i < n-1; i++ {
				if lethal[i] < 0 || sp[i] < lethal[i] {
					lethal[i] = sp[i]
				}
			}
		}
	}
	codes := make([]uint64, n)
	for i, r := range recips {
		if r.Obj == 0 {
			codes[i] = xcanon.Pack(xcanon.ActAssign, 0, xcanon.SeatRef(uint8(r.Player)), 0, 0)
		} else {
			codes[i] = xcanon.Pack(xcanon.ActAssign, 0, c.ref(r.Obj), 0, c.ownerFlags(r.Obj))
		}
	}
	if c.stopped {
		return 0, false
	}
	shares := make([]int32, n)
	for point := 0; point < total; point++ {
		cands := make([]cand, 0, n)
		for i := range recips {
			if trample && i == n-1 {
				ok := anyDef
				for j := 0; j < n-1 && ok; j++ {
					ok = shares[j] >= lethal[j]
				}
				if !ok {
					continue
				}
			}
			cands = append(cands, cand{code: codes[i], idx: i})
		}
		ch, ok := c.pose(d, xcanon.KindDivision, c.purpose(d), cands)
		if !ok {
			return 0, false
		}
		shares[ch.idx]++
	}
	for i, sp := range splits {
		match := true
		for j := range sp {
			if sp[j] != shares[j] {
				match = false
				break
			}
		}
		if match {
			return i, true
		}
	}
	c.unencodable("division shares %v are no offered split", shares)
	return 0, false
}

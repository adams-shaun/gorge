// A floated mana source whose one ability adds one mana of a colour chosen as
// it resolves ("{T}: Add {U} or {R}"; CR 106.1, 605.3a).
//
// At priority gorge offers such an ability as one activate option and asks the
// colour next, so probing the activation alone adds no mana and the shape and
// mayflash casts' floating set (canon_shape.go, canon_mayflash.go) never took
// the source: the follower paid with higher-keyed sources than the leader's
// canonical set (grain rule 2). The follower now probes each colour of that
// ask as a candidate of its own and, floating it, answers the ask with the
// planned colour, unposed: a mana ability's choice is part of the payment, not
// a canonical decision (grain rule 1).
package main

import (
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
)

// floatColourCands probes, on clones, each option of the colour ask that the
// activation of base (an option of d that added no mana by itself) poses, and
// returns one candidate per option that adds mana.
func (c *canonGame) floatColourCands(d *decision.Decision, base payCand) []payCand {
	ce := c.e.Clone()
	cd := ce.Pending()
	if cd == nil || cd.Seq != d.Seq || base.idx >= len(cd.Options) {
		return nil
	}
	if err := ce.Submit(decision.Intent{Seq: cd.Seq, Player: cd.Player, Choices: []int{base.idx}}); err != nil {
		return nil
	}
	ask := ce.Pending()
	if ask == nil || ask.Kind != decision.KChoose || ask.Player != d.Player || ask.Max != 1 || len(ask.Options) == 0 {
		return nil
	}
	var out []payCand
	for j := range ask.Options {
		pe := c.e.Clone()
		pd := pe.Pending()
		if pd == nil || pd.Seq != d.Seq {
			return out
		}
		n0 := len(pe.L.Events)
		if pe.Submit(decision.Intent{Seq: pd.Seq, Player: pd.Player, Choices: []int{base.idx}}) != nil {
			continue
		}
		qa := pe.Pending()
		if qa == nil || qa.Kind != decision.KChoose || len(qa.Options) != len(ask.Options) ||
			pe.Submit(decision.Intent{Seq: qa.Seq, Player: qa.Player, Choices: []int{j}}) != nil {
			continue
		}
		var prod [6]int64
		for _, ev := range pe.L.Events[n0:] {
			if ev.Kind == events.ManaAdd && ev.Player == d.Player && ev.Amount > 0 {
				prod[probeManaSlot(ev.Counter)] += int64(ev.Amount)
			}
		}
		if prod == ([6]int64{}) {
			continue
		}
		cd := base
		cd.prod, cd.pick = prod, j+1
		out = append(out, cd)
	}
	return out
}

// shapePick answers the colour ask of a floated activation with the planned
// option, unposed. It reports whether d was that ask.
func (c *canonGame) shapePick(d *decision.Decision) bool {
	v, ok := shapeFloats.Load(c)
	if !ok {
		v, ok = shapeLeft.Load(c)
	}
	if !ok {
		return false
	}
	f := v.(*shapeFloat)
	if f.pick == 0 || d.Kind != decision.KChoose {
		return false
	}
	j := f.pick - 1
	f.pick = 0
	if j >= len(d.Options) {
		c.unencodable("shape cast: the floated source's colour ask has %d options, want option %d", len(d.Options), j)
		return true
	}
	c.choose(d, j)
	return true
}

package hbot

import (
	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// command.go: botpolicy's commander bookkeeping (CR 903.8, 903.9). The
// seat's own commanders in the command zone are castable cards of the
// census; their cast costs the tax on top, the cast ranking prices the
// recast against them, and the same price decides whether a commander that
// left the battlefield goes back to the command zone.

// wCommandTax is botpolicy's CommanderTaxScale.
const wCommandTax = 5

// addCommand adds the seat's commanders in the command zone to the card
// census (botpolicy's ZCommand walk). A commander being cast is on gorge's
// stack, not in the zone.
func (b *board) addCommand(me uint8, building dirac.Obj, full bool) {
	if !b.s.FeatCommanderGame() {
		return
	}
	for j := uint8(0); j < 2; j++ {
		o := b.s.FeatCommanderN(me, j)
		if o == dirac.NoObj || o == building || b.s.ObjZone(o) != kop.ZoneCommand {
			continue
		}
		b.addOwn(o, kop.ZoneCommand, full)
		c := &b.card[b.nCard-1]
		c.inCmd, c.casts = true, int32(b.s.FeatCommanderCastN(me, j))
	}
}

// castCost is cast.go's castCost: the mana value, plus {2} for each earlier
// cast of a commander sitting in the command zone.
func (c *cardF) castCost() int32 { return c.cmc + 2*c.casts*b2i(c.inCmd) }

func b2i(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

// commanderCasts is the command-zone casts of me's commander o, 0 for any
// other object (botpolicy Commanders.Get(o).Casts).
func commanderCasts(s *dirac.State, me uint8, o dirac.Obj) int32 {
	for j := uint8(0); j < 2; j++ {
		if o != dirac.NoObj && s.FeatCommanderN(me, j) == o {
			return int32(s.FeatCommanderCastN(me, j))
		}
	}
	return 0
}

// commandTax is cast.go's commandTax for card c cast casts times before.
func commandTax(casts, cmc int32) int32 { return wCommandTax * casts * cmc }

// commanderZone is botpolicy's KCommanderZone arm: the commander goes to the
// command zone (mode 0) while its worth covers the recast penalty, else it
// stays where it is (mode 1).
func (bt *Bot) commanderZone(s *dirac.State, d *dirac.Decision) int {
	b := &bt.b
	b.fill(s, bt.f, d.Player)
	home := modeIndex(d, 0)
	if home < 0 {
		return 0
	}
	o := dirac.Obj(d.Options[home].Source())
	if b.cardWorth(o)-commandTax(commanderCasts(s, d.Player, o), b.cardOf(o).cmc) >= 0 {
		return home
	}
	if i := modeIndex(d, 1); i >= 0 {
		return i
	}
	return home
}

// closesClock is botpolicy's closesClock: whether an unblocked swing from
// the creature o, of power power, takes player p to 21 or more combat
// damage from that commander (CR 903.10a, a loss that ignores life). Any
// seat's commander counts, a departed seat's included (gorge's Commanders
// covers every player); a creature that is no commander never closes one,
// nor does any on a board built without a game (the unit tests' boards).
func (b *board) closesClock(p uint8, o dirac.Obj, power int32) bool {
	if o == dirac.NoObj || b.s == nil || !b.s.FeatCommanderGame() {
		return false
	}
	for q := uint8(0); q < b.n; q++ {
		for j := uint8(0); j < 2; j++ {
			if b.s.FeatCommanderN(q, j) == o {
				return int32(b.s.FeatCommanderDamageN(p, q, j))+power >= 21
			}
		}
	}
	return false
}

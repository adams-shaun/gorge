// Bot view v1 builder and static card-facts table for the canon-heuristic
// policy (contract: internal/xcanon/botview.go).
package main

import (
	"bytes"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

type factsKey struct {
	deck  string
	index uint16
}

type cardFactVal struct {
	manaValue uint8
	types     uint8
}

// canonFacts holds the run's static card facts loaded from a -facts file,
// keyed by (deck string, expanded deck index).
type canonFacts struct {
	rows map[factsKey]cardFactVal
}

// loadCanonFacts reads and parses a facts TSV file from disk.
func loadCanonFacts(path string) (*canonFacts, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseCanonFacts(path, raw)
}

// parseCanonFacts parses a facts TSV file. Comment and blank lines are
// skipped; conflicting rows for the same (deck, index) return an error.
func parseCanonFacts(path string, raw []byte) (*canonFacts, error) {
	f := &canonFacts{rows: make(map[factsKey]cardFactVal)}
	for n, line := range bytes.Split(raw, []byte{'\n'}) {
		row, ok, err := xcanon.ParseFactsLine(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n+1, err)
		}
		if !ok {
			continue
		}
		k := factsKey{deck: row.Deck, index: row.Index}
		v := cardFactVal{manaValue: row.ManaValue, types: row.Types}
		if prev, dup := f.rows[k]; dup && prev != v {
			return nil, fmt.Errorf("%s:%d: conflicting facts row for %s[%d]", path, n+1, row.Deck, row.Index)
		}
		f.rows[k] = v
	}
	return f, nil
}

// lookupRef joins ref r against start sg and returns (manaValue, types, ok).
// Non-dealt refs (created objects) return (0, 0, true); a dealt ref with no
// row returns (0, 0, false).
func (f *canonFacts) lookupRef(sg *xcanon.StartGame, r uint16) (uint8, uint8, bool) {
	if !xcanon.IsDealtRef(r) {
		return 0, 0, true
	}
	seat, idx, ok := xcanon.DealtIndex(sg, r)
	if !ok || f == nil {
		return 0, 0, false
	}
	v, ok := f.rows[factsKey{deck: sg.Seats[seat].Deck, index: idx}]
	if !ok {
		return 0, 0, false
	}
	return v.manaValue, v.types, true
}

// canonTypes maps a gorge type-line slice to canonical bot view Types bits.
func canonTypes(types []string) uint8 {
	var out uint8
	for _, t := range types {
		switch {
		case strings.EqualFold(t, "Land"):
			out |= xcanon.TypeLand
		case strings.EqualFold(t, "Creature"):
			out |= xcanon.TypeCreature
		case strings.EqualFold(t, "Artifact"):
			out |= xcanon.TypeArtifact
		case strings.EqualFold(t, "Enchantment"):
			out |= xcanon.TypeEnchantment
		case strings.EqualFold(t, "Planeswalker"):
			out |= xcanon.TypePlaneswalker
		case strings.EqualFold(t, "Instant"):
			out |= xcanon.TypeInstant
		case strings.EqualFold(t, "Sorcery"):
			out |= xcanon.TypeSorcery
		case strings.EqualFold(t, "Battle"):
			out |= xcanon.TypeBattle
		}
	}
	return out
}

func clampI16(v int32) int16 {
	switch {
	case v < -32768:
		return -32768
	case v > 32767:
		return 32767
	}
	return int16(v)
}

func hasCardFact(list []xcanon.CardFacts, ref uint16) bool {
	for i := range list {
		if list[i].Card == ref {
			return true
		}
	}
	return false
}

// bfObj pairs a battlefield object's canonical ref with its gorge ObjID so
// PermFacts can be populated in the projection's battlefield order.
type bfObj struct {
	ref uint16
	id  state.ObjID
}

func (c *canonGame) factsMissDetail(r uint16) string {
	if seat, idx, ok := xcanon.DealtIndex(c.deal.start, r); ok {
		return fmt.Sprintf("facts missing row for %s[%d] (ref %d)", c.deal.start.Seats[seat].Deck, idx, r)
	}
	return fmt.Sprintf("facts missing dealt index for ref %d", r)
}

func (c *canonGame) permFacts(id state.ObjID) xcanon.PermFacts {
	o := c.e.G.Obj(id)
	var types uint8
	if ch := c.e.Chars(id); ch != nil {
		types = canonTypes(ch.Types)
	}
	var kw uint8
	if c.e.HasKeyword(id, "Flying") {
		kw |= xcanon.KwFlying
	}
	if c.e.HasKeyword(id, "Reach") {
		kw |= xcanon.KwReach
	}
	if c.e.HasKeyword(id, "Deathtouch") {
		kw |= xcanon.KwDeathtouch
	}
	if c.e.HasKeyword(id, "Menace") {
		kw |= xcanon.KwMenace
	}
	if c.e.HasKeyword(id, "Haste") {
		kw |= xcanon.KwHaste
	}
	if c.e.HasKeyword(id, "Defender") {
		kw |= xcanon.KwDefender
	}
	var st uint8
	combat := xcanon.RefNone
	if o != nil {
		if o.IsAttacking {
			st |= xcanon.StatusAttacking
			if o.AttackingBattle != 0 {
				combat, _ = c.deal.ref(o.AttackingBattle)
			} else {
				combat = xcanon.SeatRef(uint8(o.Attacking))
			}
		}
		if o.SummonSick {
			st |= xcanon.StatusSick
		}
	}
	// A noncreature permanent has no power or toughness (CR 208.3), even a
	// Vehicle with them printed (CR 301.7b): the view writes 0 for both.
	var power, toughness int16
	if types&xcanon.TypeCreature != 0 {
		power, toughness = clampI16(c.e.Power(id)), clampI16(c.e.Toughness(id))
	}
	return xcanon.PermFacts{
		Power:     power,
		Toughness: toughness,
		Types:     types,
		Keywords:  kw,
		Status:    st,
		Combat:    combat,
	}
}

// botView builds the bot view v1 of the current decision into reused buffers
// on c. If a dealt ref in hand or castable has no facts row, botView stops the
// game with ClassUnencodable ("facts ...") and returns nil.
func (c *canonGame) botView(seat state.PlayerID, opts []uint64, declared []xcanon.Pick) *xcanon.BotView {
	g := c.e.G
	p := c.proj.project(c.deal, g)
	p.Priority = uint8(seat)
	if c.orderPlaced > 0 {
		p.Stack = c.placedStack(p.Stack)
	}
	c.view.Projection = p
	c.view.Seat = uint8(seat)
	c.view.Mulligans = 0

	c.view.Hand = c.view.Hand[:0]
	for _, id := range g.Zone(state.ZHand, seat) {
		r, ok := c.deal.ref(id)
		if !ok {
			c.stop(xcanon.ClassUnencodable, fmt.Sprintf("hand object %d has no canonical ref", id))
			return nil
		}
		mv, ty, ok := c.facts.lookupRef(c.deal.start, r)
		if !ok {
			c.stop(xcanon.ClassUnencodable, c.factsMissDetail(r))
			return nil
		}
		c.view.Hand = append(c.view.Hand, xcanon.CardFacts{Card: r, ManaValue: mv, Types: ty})
	}
	sort.Slice(c.view.Hand, func(i, j int) bool { return c.view.Hand[i].Card < c.view.Hand[j].Card })

	c.view.Castable = c.view.Castable[:0]
	for _, code := range opts {
		u := xcanon.Unpack(code)
		if u.Act != xcanon.ActCast {
			continue
		}
		if hasCardFact(c.view.Hand, u.A) || hasCardFact(c.view.Castable, u.A) {
			continue
		}
		mv, ty, ok := c.facts.lookupRef(c.deal.start, u.A)
		if !ok {
			c.stop(xcanon.ClassUnencodable, c.factsMissDetail(u.A))
			return nil
		}
		c.view.Castable = append(c.view.Castable, xcanon.CardFacts{Card: u.A, ManaValue: mv, Types: ty})
	}
	sort.Slice(c.view.Castable, func(i, j int) bool { return c.view.Castable[i].Card < c.view.Castable[j].Card })

	c.bfObjs = c.bfObjs[:0]
	for s := range g.Players {
		for _, id := range g.Zone(state.ZBattlefield, state.PlayerID(s)) {
			if g.Obj(id) == nil {
				continue
			}
			r, ok := c.deal.ref(id)
			if !ok {
				continue
			}
			c.bfObjs = append(c.bfObjs, bfObj{ref: r, id: id})
		}
	}
	sort.Slice(c.bfObjs, func(i, j int) bool { return c.bfObjs[i].ref < c.bfObjs[j].ref })
	c.view.Perm = c.view.Perm[:0]
	for _, b := range c.bfObjs {
		c.view.Perm = append(c.view.Perm, c.permFacts(b.id))
	}

	c.view.Declared = append(c.view.Declared[:0], declared...)
	return &c.view
}

// placedStack is the stack the canonical view shows during a trigger-order
// sequence: the triggers already placed, top first (the last placed on top),
// above the stack gorge holds. gorge puts the triggers on the stack only after
// the last placement, in placement order, with object ids ascending in that
// order, so the created refs they will be minted are the next ones, in the
// same order (canon_state.go syncCreated).
func (c *canonGame) placedStack(stack []uint16) []uint16 {
	c.stackBuf = c.stackBuf[:0]
	next := c.deal.created.next
	// A trigger with no legal target is removed as it is put (CR 603.3d) and
	// never shows on the stack, nor takes a created ref.
	for i := c.placedAlive(c.orderPlaced) - 1; i >= 0; i-- {
		c.stackBuf = append(c.stackBuf, xcanon.CreatedRef(next+uint16(i)))
	}
	return append(c.stackBuf, stack...)
}

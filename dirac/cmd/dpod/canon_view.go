// Bot view v1 builder and static card-facts table for dirac's canon-heuristic
// policy (contract: internal/xcanon/botview.go).
package main

import (
	"bytes"
	"fmt"
	"os"
	"sort"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/kop"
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

// canonTypes maps a dirac kop.TypeMask to canonical bot view Types bits.
func canonTypes(tm kop.TypeMask) uint8 {
	var out uint8
	if tm&kop.TLand != 0 {
		out |= xcanon.TypeLand
	}
	if tm&kop.TCreature != 0 {
		out |= xcanon.TypeCreature
	}
	if tm&kop.TArtifact != 0 {
		out |= xcanon.TypeArtifact
	}
	if tm&kop.TEnchantment != 0 {
		out |= xcanon.TypeEnchantment
	}
	if tm&kop.TPlaneswalker != 0 {
		out |= xcanon.TypePlaneswalker
	}
	if tm&kop.TInstant != 0 {
		out |= xcanon.TypeInstant
	}
	if tm&kop.TSorcery != 0 {
		out |= xcanon.TypeSorcery
	}
	if tm&kop.TBattle != 0 {
		out |= xcanon.TypeBattle
	}
	return out
}

// canonKeywords maps a dirac kop.KwMask to canonical bot view Keywords bits.
func canonKeywords(kw kop.KwMask) uint8 {
	var out uint8
	if kw&kop.KwFlying != 0 {
		out |= xcanon.KwFlying
	}
	if kw&kop.KwReach != 0 {
		out |= xcanon.KwReach
	}
	if kw&kop.KwDeathtouch != 0 {
		out |= xcanon.KwDeathtouch
	}
	if kw&kop.KwMenace != 0 {
		out |= xcanon.KwMenace
	}
	if kw&kop.KwHaste != 0 {
		out |= xcanon.KwHaste
	}
	if kw&kop.KwDefender != 0 {
		out |= xcanon.KwDefender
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

// bfObj pairs a battlefield object's canonical ref with its dirac.Obj so
// PermFacts can be populated in the projection's battlefield order.
type bfObj struct {
	ref uint16
	obj dirac.Obj
}

func (c *canonGame) factsMissDetail(r uint16) string {
	if seat, idx, ok := xcanon.DealtIndex(c.deal.start, r); ok {
		return fmt.Sprintf("facts missing row for %s[%d] (ref %d)", c.deal.start.Seats[seat].Deck, idx, r)
	}
	return fmt.Sprintf("facts missing dealt index for ref %d", r)
}

func (c *canonGame) permFacts(obj dirac.Obj) xcanon.PermFacts {
	po := &c.kp.Objs[obj]
	ch := &c.kp.Chars[obj]
	var pw, tg int
	var kw kop.KwMask
	if po.Zone == kop.ZoneBattlefield {
		pw, tg = c.s.PowerToughness(obj)
		kw, _ = c.s.FeatKeywords(obj)
	} else {
		pw, tg = int(po.Power), int(po.Tough)
		kw = ch.Kw
	}
	var st uint8
	combat := xcanon.RefNone
	if po.Flags&dirac.ProjAttacking != 0 {
		st |= xcanon.StatusAttacking
		tgt := po.Attacks
		if dirac.IsObjTarget(tgt) {
			combat, _ = c.refs.objRefOf(dirac.Obj(tgt))
		} else if tgt >= dirac.PlayerTarget0 && tgt <= dirac.PlayerTarget0+(dirac.MaxSeats-1) {
			combat = xcanon.SeatRef(dirac.CodeSeat(tgt))
		}
	}
	if po.Flags&dirac.ProjSick != 0 {
		st |= xcanon.StatusSick
	}
	return xcanon.PermFacts{
		Power:     clampI16(int32(pw)),
		Toughness: clampI16(int32(tg)),
		Types:     canonTypes(ch.Types),
		Keywords:  canonKeywords(kw),
		Status:    st,
		Combat:    combat,
	}
}

// fillBotView populates c.view from the current kernel state and projection.
// On a missing ref or missing facts row it returns (detail, false) without
// stopping the game so speculative declaration snapshots can defer the error.
func (c *canonGame) fillBotView(seat uint8, opts []uint64, declared []xcanon.Pick) (string, bool) {
	p := c.refs.project(&c.s, &c.kp)
	p.Priority = seat
	c.view.Projection = p
	c.view.Seat = seat
	c.view.Mulligans = 0

	c.view.Hand = c.view.Hand[:0]
	c.handObjs = c.s.FeatZoneList(seat, kop.ZoneHand, c.handObjs[:0])
	for _, obj := range c.handObjs {
		r, ok := c.refs.objRefOf(obj)
		if !ok {
			return fmt.Sprintf("hand object %d has no canonical ref", obj), false
		}
		mv, ty, ok := c.facts.lookupRef(c.deal.start, r)
		if !ok {
			return c.factsMissDetail(r), false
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
			return c.factsMissDetail(u.A), false
		}
		c.view.Castable = append(c.view.Castable, xcanon.CardFacts{Card: u.A, ManaValue: mv, Types: ty})
	}
	sort.Slice(c.view.Castable, func(i, j int) bool { return c.view.Castable[i].Card < c.view.Castable[j].Card })

	c.s.ProjectChars(&c.kp)
	c.bfObjs = c.bfObjs[:0]
	departLost := c.kp.Over && c.deal.nSeats > 2
	nobj := int(c.kp.NObj)
	if nobj > dirac.MaxObj {
		nobj = dirac.MaxObj
	}
	for i := 0; i < nobj; i++ {
		o := &c.kp.Objs[i]
		if departLost && c.s.FeatLost(o.Owner) {
			continue
		}
		if o.Zone != kop.ZoneBattlefield && !o.Zone.Phased() {
			continue
		}
		r, ok := c.refs.objRefOf(dirac.Obj(i))
		if !ok {
			continue
		}
		c.bfObjs = append(c.bfObjs, bfObj{ref: r, obj: dirac.Obj(i)})
	}
	sort.Slice(c.bfObjs, func(i, j int) bool { return c.bfObjs[i].ref < c.bfObjs[j].ref })
	c.view.Perm = c.view.Perm[:0]
	for _, b := range c.bfObjs {
		c.view.Perm = append(c.view.Perm, c.permFacts(b.obj))
	}

	c.view.Declared = append(c.view.Declared[:0], declared...)
	return "", true
}

// botView builds the bot view v1 of the current decision into reused buffers
// on c. If a dealt ref in hand or castable has no facts row, botView stops the
// game with ClassUnencodable ("facts ...") and returns nil.
func (c *canonGame) botView(seat uint8, opts []uint64, declared []xcanon.Pick) *xcanon.BotView {
	if detail, ok := c.fillBotView(seat, opts, declared); !ok {
		c.stop(xcanon.ClassUnencodable, detail)
		return nil
	}
	return &c.view
}

// cacheDeclView snapshots the pre-declaration state into c.view before the
// first kernel pick mutates c.s (grain rule 7).
func (c *canonGame) cacheDeclView(seat uint8) {
	detail, ok := c.fillBotView(seat, nil, nil)
	c.declCached = true
	if ok {
		c.declFactsErr = ""
	} else {
		c.declFactsErr = detail
	}
}

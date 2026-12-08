// Canonical-start loading, object refs and the sync-point projection of the
// canonical policies' adapter (canon.go). The vocabulary is internal/xcanon,
// the same contract every engine of the cross-engine comparison speaks.
package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// canonStartFile is a -start file of canonical start lines: one game per
// line (JSON Lines), each naming its seats' deck files and dealing every
// card of each deck by index.
type canonStartFile struct {
	games []xcanon.StartGame
	raw   []byte
}

// parseCanonStartFile parses canonical start lines. Blank lines and lines
// starting with '#' are skipped.
func parseCanonStartFile(path string, raw []byte) (*canonStartFile, error) {
	cf := &canonStartFile{raw: raw}
	for n, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		g, err := xcanon.ParseStart(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n+1, err)
		}
		cf.games = append(cf.games, g)
	}
	if len(cf.games) == 0 {
		return nil, fmt.Errorf("%s: no start lines", path)
	}
	return cf, nil
}

// entries converts canonical start lines to the older -start entries, so the
// fixed row can also play a canonical file (deck names and commanders are
// ignored there: that row seats its own pod).
func (cf *canonStartFile) entries() []startEntryJSON {
	out := make([]startEntryJSON, len(cf.games))
	for i := range cf.games {
		g := &cf.games[i]
		seed, first, life := g.Seed, int(g.First), g.Life
		e := startEntryJSON{Seed: &seed, FirstPlayer: &first}
		for _, s := range g.Seats {
			ss := startSeatJSON{Life: &life}
			for _, v := range s.Hand {
				ss.Hand = append(ss.Hand, int(v))
			}
			for _, v := range s.Library {
				ss.Library = append(ss.Library, int(v))
			}
			e.Seats = append(e.Seats, ss)
		}
		out[i] = e
	}
	return out
}

// deckStem is a deck file name without directory and extension.
func deckStem(name string) string {
	b := filepath.Base(name)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

// podForCanon is the deck set a canonical row seats decks from: the same
// directory choice as workload.games for fdc, fdc-sub and fdc-common, and for
// pair-common the two non-Commander decks of -decks (or -pod-dir).
func (w workload) podForCanon(pair string) (*fdc, error) {
	switch pair {
	case "pair-common":
		dir := w.deckDir
		if w.podDir != "" {
			dir = w.podDir
		}
		decks, names, err := w.twoSeatDir(dir)
		if err != nil {
			return nil, err
		}
		return &fdc{names: names[:], decks: decks[:], cmds: [][]int{nil, nil}}, nil
	case "fdc":
		return w.fdcPod("")
	case "fdc-sub":
		if w.podDir == "" {
			return nil, fmt.Errorf("pair fdc-sub needs -pod-dir")
		}
		return w.fdcPod(w.podDir)
	case "fdc-common":
		dir := w.podDir
		if dir == "" {
			dir = w.deckDir
		}
		return w.commonPod(dir)
	}
	return nil, fmt.Errorf("canonical policies need a Commander pair (fdc, fdc-sub or fdc-common) or pair-common, not %q", pair)
}

// canonDeal is one game's deal resolved against the pod: the engine config
// with its scripted start, and the deck-index to ref tables.
type canonDeal struct {
	cfg   rules.Config
	start *xcanon.StartGame
	// firstObj[p] is the ObjID of seat p's deck index 0 (deck objects are
	// created consecutively, seat by seat); nDealt is every deck object.
	firstObj []state.ObjID
	nDealt   int
	// dealt[id-1] is the ref of deck object id.
	dealt []uint16
	// created numbers the objects created during play; see syncCreated.
	created createdRefs
	// scan is syncCreated's reusable buffer of the created ids it walks.
	scan []state.ObjID
	// g is the game the created refs are minted against: canon.go stores it
	// once the engine exists, and project re-affirms it.
	g *state.Game
}

// createdRefs maps an engine object id to the canonical ref of the created
// object it is, minted in canonical creation order (0x4000+n), never by the
// engine's object id.
type createdRefs struct {
	refs map[state.ObjID]uint16
	next uint16
}

// createdZones is every zone whose membership list can hold a created object.
// The stack is walked separately: its list is the game's, not a seat's.
var createdZones = [...]state.Zone{
	state.ZLibrary, state.ZHand, state.ZBattlefield, state.ZGraveyard,
	state.ZExile, state.ZCommand, state.ZSideboard, state.ZPlanarDeck,
}

// syncCreated mints a ref for every created object the projection walks that
// has none yet, in ascending engine object id: gorge allocates ids in creation
// order, which is the canonical order within one sync point.
//
// The set is the projection's own walk over the zones' MEMBERSHIP LISTS, not
// the Zone field of every slot g.Objs holds. Gorge parks records that are not
// canonically visible and never joins them to a zone list -- a resolved
// ability keeps Zone = exile (events/apply_zone.go's CR 608.2m ceasedAbility),
// and a token or copy that has left the battlefield keeps its zone the same
// way -- so the Zone field alone over-counts them. Minting for every non-ceased
// slot measured dirac~gorge canon-fixed identical down from 4/10 to 3/10, with
// the two engines' ref sets interleaved.
//
// It runs after every answered decision, not only at a canonical sync point:
// dirac mints in refTracker.sync, which runs after every kernel step, so an
// ability that is pushed and resolved between two sync points takes a ref on
// the dirac side and must take one here too. Syncing only at the sync point
// leaves those abilities to be minted later, out of creation order.
func (d *canonDeal) syncCreated() {
	if d.g == nil {
		return
	}
	g := d.g
	d.scan = d.scan[:0]
	for _, z := range createdZones {
		for p := range g.Players {
			for _, id := range g.Zone(z, state.PlayerID(p)) {
				if id <= state.ObjID(d.nDealt) {
					continue // the deal's own cards have dealt refs
				}
				if z == state.ZBattlefield || zoneCard(g.Obj(id)) {
					d.scan = append(d.scan, id)
				}
			}
		}
	}
	for _, id := range g.Stack {
		if id > state.ObjID(d.nDealt) {
			d.scan = append(d.scan, id)
		}
	}
	slices.Sort(d.scan)
	for _, id := range d.scan {
		if _, seen := d.created.refs[id]; !seen {
			d.created.mint(id)
		}
	}
}

// mint returns id's created ref, minting the next one when it has none. Past
// the u16 range a created object has no ref.
func (c *createdRefs) mint(id state.ObjID) (uint16, bool) {
	if r, ok := c.refs[id]; ok {
		return r, true
	}
	if c.next >= xcanon.RefNone-xcanon.CreatedBase {
		return xcanon.RefNone, false
	}
	if c.refs == nil {
		c.refs = make(map[state.ObjID]uint16)
	}
	r := xcanon.CreatedRef(c.next)
	c.next++
	c.refs[id] = r
	return r, true
}

// resolveDeal turns a start line into the engine config and ref tables.
func resolveDeal(w workload, pod *fdc, sg *xcanon.StartGame) (*canonDeal, error) {
	n := len(sg.Seats)
	if n < 2 || n > xcanon.MaxSeats {
		return nil, fmt.Errorf("start game %d: %d seats", sg.Game, n)
	}
	if int(sg.First) >= n {
		return nil, fmt.Errorf("start game %d: first seat %d of %d", sg.Game, sg.First, n)
	}
	// A Commander pod seats a Commander game; two non-Commander decks
	// (pair-common) seat a constructed game. The start line sets life.
	var cfg rules.Config
	if len(pod.decks) >= podSeats {
		cfg = w.podConfig(pod, sg.Seed, 0)
	} else {
		cfg = w.config([2][]*cards.Card{pod.decks[0], pod.decks[1]}, [2]string{pod.names[0], pod.names[1]}, sg.Seed, 0)
	}
	cfg.Names, cfg.Decks, cfg.Commanders = nil, nil, nil
	cfg.StartingLife = sg.Life
	cfg.Mulligans = 0
	life := sg.Life
	spec := &rules.StartSpec{}
	d := &canonDeal{start: sg, firstObj: make([]state.ObjID, n)}
	for p := range sg.Seats {
		s := &sg.Seats[p]
		j := -1
		for i, name := range pod.names {
			if name == deckStem(s.Deck) {
				j = i
				break
			}
		}
		if j < 0 {
			return nil, fmt.Errorf("start game %d seat %d: deck %q is not in the pod", sg.Game, p, s.Deck)
		}
		deck := pod.decks[j]
		cards := s.Cards()
		if len(cards) != len(deck) {
			return nil, fmt.Errorf("start game %d seat %d: deals %d of %d cards of %q", sg.Game, p, len(cards), len(deck), s.Deck)
		}
		seen := make([]bool, len(deck))
		for pos, idx := range cards {
			if int(idx) >= len(deck) || seen[idx] {
				return nil, fmt.Errorf("start game %d seat %d: deck index %d is out of range or dealt twice", sg.Game, p, idx)
			}
			seen[idx] = true
			if pos >= xcanon.MaxDeckCards {
				return nil, fmt.Errorf("start game %d seat %d: more than %d cards", sg.Game, p, xcanon.MaxDeckCards)
			}
		}
		cfg.Names = append(cfg.Names, pod.names[j])
		cfg.Decks = append(cfg.Decks, deck)
		cmds := make([]int, len(s.Commanders))
		for i, v := range s.Commanders {
			cmds[i] = int(v)
		}
		cfg.Commanders = append(cfg.Commanders, cmds)
		ss := rules.StartSeat{Life: &life}
		for _, v := range s.Hand {
			ss.Hand = append(ss.Hand, int(v))
		}
		for _, v := range s.Library {
			ss.Library = append(ss.Library, int(v))
		}
		spec.Seats = append(spec.Seats, ss)
		d.firstObj[p] = state.ObjID(d.nDealt + 1)
		d.nDealt += len(deck)
	}
	cfg.Start = spec
	cfg.Seed = rules.SeedForStarter(sg.Seed, n, int(sg.First))
	d.cfg = cfg
	d.dealt = make([]uint16, d.nDealt)
	for p := range sg.Seats {
		for pos, idx := range sg.Seats[p].Cards() {
			d.dealt[int(d.firstObj[p])-1+int(idx)] = xcanon.DealtRef(uint8(p), uint8(pos))
		}
	}
	return d, nil
}

// checkDealt verifies, once the engine has been created, that the deck
// objects sit where resolveDeal assumed and that every commander reached the
// command zone.
func (d *canonDeal) checkDealt(g *state.Game) error {
	for p := range d.cfg.Decks {
		for idx, card := range d.cfg.Decks[p] {
			o := g.Obj(d.firstObj[p] + state.ObjID(idx))
			if o == nil || o.Owner != state.PlayerID(p) || o.Card != card {
				return fmt.Errorf("seat %d deck index %d is not object %d", p, idx, int(d.firstObj[p])+idx)
			}
		}
		if got, want := len(g.Players[p].Commanders), len(d.start.Seats[p].Commanders); got != want {
			return fmt.Errorf("seat %d: the engine seated %d of %d commanders", p, got, want)
		}
	}
	return nil
}

// ref is the canonical ref of object id. ok is false when the object has no
// ref (an invalid/out-of-range id or a created object past the u16 range).
//
// A created object's ref is a map lookup on the hot path. A miss syncs every
// created object the projection walks first, so the numbering stays creation
// order when a decision asks about an object between two sync points, and then
// mints the asked-for id itself if the walk does not list it.
func (d *canonDeal) ref(id state.ObjID) (uint16, bool) {
	if id == 0 {
		return xcanon.RefNone, true
	}
	if seat, isPlayer := id.PlayerRef(); isPlayer {
		if id != state.PlayerRef(seat) || int(seat) >= xcanon.MaxSeats {
			return xcanon.RefNone, false
		}
		return xcanon.SeatRef(uint8(seat)), true
	}
	idx := int(id)
	if idx < 1 {
		return xcanon.RefNone, false
	}
	if idx <= d.nDealt {
		if idx > len(d.dealt) {
			return xcanon.RefNone, false
		}
		return d.dealt[idx-1], true
	}
	if r, ok := d.created.refs[id]; ok {
		return r, true
	}
	d.syncCreated()
	if r, ok := d.created.refs[id]; ok {
		return r, true
	}
	return d.created.mint(id)
}

// canonStep maps a gorge step to the canonical step numbering. Gorge has no
// separate first-strike damage step, so both damage steps read as combat damage.
func canonStep(s state.Step) uint8 {
	switch s {
	case state.StepUntap:
		return xcanon.StepUntap
	case state.StepUpkeep:
		return xcanon.StepUpkeep
	case state.StepDraw:
		return xcanon.StepDraw
	case state.StepMain1:
		return xcanon.StepPrecombatMain
	case state.StepBeginCombat:
		return xcanon.StepBeginCombat
	case state.StepDeclareAttackers:
		return xcanon.StepDeclareAttack
	case state.StepDeclareBlockers:
		return xcanon.StepDeclareBlock
	case state.StepCombatDamage:
		return xcanon.StepCombatDamage
	case state.StepEndCombat:
		return xcanon.StepEndCombat
	case state.StepMain2:
		return xcanon.StepPostcombatMain
	case state.StepEnd:
		return xcanon.StepEnd
	}
	return xcanon.StepCleanup
}

func clampU16(v int32) uint16 {
	switch {
	case v < 0:
		return 0
	case v > 0xFFFF:
		return 0xFFFF
	}
	return uint16(v)
}

func clampU8(v int32) uint8 {
	switch {
	case v < 0:
		return 0
	case v > 0xFF:
		return 0xFF
	}
	return uint8(v)
}

func boolU8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// zoneRefs is every card of one zone over all seats, as sorted refs. Tokens
// and copies waiting for state-based actions are no cards.
func (d *canonDeal) zoneRefs(g *state.Game, z state.Zone) []uint16 {
	return d.zoneRefsInto(nil, g, z)
}

// zoneCard is the card predicate every zone listing shares: a token or copy
// waiting for state-based actions to remove it is no card (CR 704.5d,
// CR 111.7). It never reads Card, so a cardless record is safe to ask.
func zoneCard(o *state.Object) bool { return o != nil && !o.IsToken && !o.IsCopy }

// zoneRefsInto is zoneRefs appending into out.
func (d *canonDeal) zoneRefsInto(out []uint16, g *state.Game, z state.Zone) []uint16 {
	out = out[:0]
	for p := range g.Players {
		for _, id := range g.Zone(z, state.PlayerID(p)) {
			if !zoneCard(g.Obj(id)) {
				continue
			}
			if r, ok := d.ref(id); ok {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// canonProjector keeps one projection's backing arrays for a whole game, so
// only the game's first projection allocates.
type canonProjector struct {
	seats []xcanon.SeatProjection
	dmg   [][]uint16
	grav  []uint16
	exile []uint16
	cmd   []uint16
	bf    []xcanon.BattlefieldEntry
	stack []uint16
}

// growU16 returns a slice of n zeroed entries over buf's capacity.
func growU16(buf []uint16, n int) []uint16 {
	if cap(buf) < n {
		return make([]uint16, n)
	}
	buf = buf[:n]
	for i := range buf {
		buf[i] = 0
	}
	return buf
}

// project builds the sync-point projection of the game into the projector's
// reusable buffers.
//
// commander_tax is the number of times the seat's commanders were cast from
// the command zone (the tax is two mana per cast); commander_damage[q] is the
// combat damage the seat has taken from seat q's commanders.
func (pr *canonProjector) project(d *canonDeal, g *state.Game) xcanon.Projection {
	// Every ref this projection writes is minted against this game first, so a
	// decision below reads the numbering the projection itself uses.
	d.g = g
	d.syncCreated()
	n := len(g.Players)
	if cap(pr.seats) < n {
		pr.seats = make([]xcanon.SeatProjection, n)
	}
	pr.seats = pr.seats[:n]
	if cap(pr.dmg) < n {
		pr.dmg = make([][]uint16, n)
	}
	pr.dmg = pr.dmg[:n]
	p := xcanon.Projection{
		Turn:     clampU16(g.Turn),
		Step:     canonStep(g.Step),
		Active:   uint8(g.Active),
		Priority: uint8(g.Priority),
		Seats:    pr.seats,
	}
	if g.Over {
		// At game over nobody holds priority (CR 104.2a, 104.3a): the
		// projection names the active seat (gx-oracle canon, "Projection").
		p.Priority = p.Active
	}
	var base [xcanon.MaxSeats + 1]int
	for q := 0; q < n && q < xcanon.MaxSeats; q++ {
		base[q+1] = base[q] + len(g.Players[q].Commanders)
	}
	for s := range g.Players {
		pl := &g.Players[s]
		var tax int32
		for _, c := range pl.CmdCasts {
			tax += c
		}
		dmg := growU16(pr.dmg[s], n)
		for q := range g.Players {
			var sum int32
			for j := 0; j < len(g.Players[q].Commanders); j++ {
				if i := base[q] + j; i < len(pl.CmdDamage) {
					sum += pl.CmdDamage[i]
				}
			}
			dmg[q] = clampU16(sum)
		}
		pr.dmg[s] = dmg
		pid := state.PlayerID(s)
		p.Seats[s] = xcanon.SeatProjection{
			Life:            pl.Life,
			Lost:            boolU8(pl.Lost),
			Poison:          clampU8(pl.Counter("POISON")),
			HandCount:       uint16(len(g.Zone(state.ZHand, pid))),
			LibraryCount:    uint16(len(g.Zone(state.ZLibrary, pid))),
			CommanderTax:    clampU8(tax),
			CommanderDamage: dmg,
		}
	}
	p.Graveyard = d.zoneRefsInto(pr.grav, g, state.ZGraveyard)
	pr.grav = p.Graveyard
	p.Exile = d.zoneRefsInto(pr.exile, g, state.ZExile)
	pr.exile = p.Exile
	p.Command = d.zoneRefsInto(pr.cmd, g, state.ZCommand)
	pr.cmd = p.Command
	pr.bf = pr.bf[:0]
	for s := range g.Players {
		for _, id := range g.Zone(state.ZBattlefield, state.PlayerID(s)) {
			o := g.Obj(id)
			if o == nil {
				continue
			}
			r, ok := d.ref(id)
			if !ok {
				continue
			}
			att := xcanon.RefNone
			switch {
			case o.AttachedTo != 0:
				att, _ = d.ref(o.AttachedTo)
			case o.HasAttachedPlayer:
				att = xcanon.SeatRef(uint8(o.AttachedPlayer))
			}
			pr.bf = append(pr.bf, xcanon.BattlefieldEntry{
				ObjRef:     r,
				Controller: uint8(o.Controller),
				Tapped:     boolU8(o.Tapped && !shapeHides(d, g, id)),
				Damage:     clampU16(o.Damage),
				PlusOne:    clampU16(o.Counter("P1P1")),
				MinusOne:   clampU16(o.Counter("M1M1")),
				Loyalty:    clampU16(o.Counter("LOYALTY")),
				AttachedTo: att,
			})
		}
	}
	sort.Slice(pr.bf, func(i, j int) bool { return pr.bf[i].ObjRef < pr.bf[j].ObjRef })
	p.Battlefield = pr.bf
	pr.stack = pr.stack[:0]
	for i := len(g.Stack) - 1; i >= 0; i-- {
		if r, ok := d.ref(g.Stack[i]); ok {
			pr.stack = append(pr.stack, r)
		}
	}
	p.Stack = pr.stack
	return p
}

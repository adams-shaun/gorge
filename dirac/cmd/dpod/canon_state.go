// Canonical-start loading, deck/table resolution, object refs, and sync-point
// projection for dirac's canonical-policy adapter (canon.go). The vocabulary
// is internal/xcanon, shared with cmd/enginebench and the other engines of the
// cross-engine parity run.
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/canon"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/kgen"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/deck"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// canonStartFile holds canonical start lines parsed from -start FILE.
type canonStartFile struct {
	games []xcanon.StartGame
	raw   []byte
}

// parseCanonStartFile parses canonical start lines (JSON Lines). Blank lines
// and lines starting with '#' are skipped.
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

// entries converts canonical start lines to the older -start entries so the
// legacy fixed policy can also read a canonical start file.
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

func deckStem(name string) string {
	b := filepath.Base(name)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

// canonTable is a compiled kernel matchup table cached for a seat-deck tuple.
type canonTable struct {
	tbl     *kop.Table
	ids     [][]kop.CardID
	tr      canon.Translator
	refused string
}

// canonLibrary holds the decks referenced by a canonical start file and the
// kernel cardset built from their union (never substituting refused cards).
type canonLibrary struct {
	reg   *cards.Registry
	set   cardset.Set
	files map[string]deck.File
	cache map[string]*canonTable
}

func loadCanonDeckFile(deckDir, rawName string, wantCmd bool) (deck.File, error) {
	base := filepath.Base(rawName)
	stem := deckStem(base)
	candidates := []string{
		filepath.Join(deckDir, base),
		filepath.Join(deckDir, stem+".json"),
		filepath.Join(deckDir, stem+".txt"),
		filepath.Join(deckDir, stem+".dck"),
	}
	var path string
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			path = p
			break
		}
	}
	if path == "" {
		return deck.File{}, fmt.Errorf("deck %q not found in %s", rawName, deckDir)
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".json":
		raw, err := os.ReadFile(path)
		if err != nil {
			return deck.File{}, err
		}
		return deck.Parse(raw)
	case ".txt":
		if wantCmd {
			return parseTextCommanderDeck(path)
		}
		return parseTwoSeatDeck(path)
	default:
		return parseTwoSeatDeck(path)
	}
}

func buildCanonLibrary(reg *cards.Registry, deckDir string, games []xcanon.StartGame) (*canonLibrary, error) {
	lib := &canonLibrary{
		reg:   reg,
		files: map[string]deck.File{},
		cache: map[string]*canonTable{},
	}
	var order []string
	for i := range games {
		for _, s := range games[i].Seats {
			stem := deckStem(s.Deck)
			if _, ok := lib.files[stem]; ok {
				continue
			}
			f, err := loadCanonDeckFile(deckDir, s.Deck, len(s.Commanders) > 0)
			if err != nil {
				return nil, fmt.Errorf("start game %d: %w", games[i].Game, err)
			}
			lib.files[stem] = f
			order = append(order, stem)
		}
	}
	sort.Strings(order)
	var pool []*cards.Card
	seen := map[string]bool{}
	for _, stem := range order {
		for _, e := range lib.files[stem].Cards {
			if seen[e.Name] {
				continue
			}
			seen[e.Name] = true
			c, ok := reg.Lookup(e.Name)
			if !ok {
				return nil, fmt.Errorf("%s: %q is not in the corpus", stem, e.Name)
			}
			pool = append(pool, c)
		}
	}
	pd, err := kgen.TableFromCards(reg, pool, "canon")
	if err != nil {
		return nil, err
	}
	lib.set = cardset.AllowUnverified(cardset.NewDataSet(pd))
	return lib, nil
}

func (lib *canonLibrary) tableFor(stems []string, nSeats int) *canonTable {
	key := strconv.Itoa(nSeats) + ":" + strings.Join(stems, "\x00")
	if ct, ok := lib.cache[key]; ok {
		return ct
	}
	decks := make([][]cardset.Entry, len(stems))
	for i, stem := range stems {
		f := lib.files[stem]
		es := make([]cardset.Entry, len(f.Cards))
		for j, e := range f.Cards {
			es[j] = cardset.Entry{Name: e.Name, Count: e.Count}
		}
		decks[i] = es
	}
	ct := &canonTable{}
	tbl, ids, err := lib.set.MatchupN(decks)
	if err != nil {
		ct.refused = err.Error()
		lib.cache[key] = ct
		return ct
	}
	if nSeats > 2 && dirac.TwoSeatOnly(tbl) {
		causes := dirac.TwoSeatCauses(tbl)
		var parts []string
		for id := range tbl.Cards {
			if cs := causes[kop.CardID(id)]; len(cs) > 0 {
				parts = append(parts, strings.Join(cs, ", "))
			}
		}
		sort.Strings(parts)
		ct.refused = "two-seat only: " + strings.Join(parts, "; ")
		lib.cache[key] = ct
		return ct
	}
	dirac.Register(tbl)
	ct.tbl = tbl
	ct.ids = ids
	ct.tr.BindSet(lib.set, tbl, lib.reg)
	lib.cache[key] = ct
	return ct
}

// canonDeal is one canonical start line resolved for dirac.
type canonDeal struct {
	start    *xcanon.StartGame
	reg      *cards.Registry
	ct       *canonTable
	nSeats   int
	decks    [dirac.MaxSeats][]kop.CardID
	cfg      dirac.Config
	kStart   *dirac.Start
	gseed    uint64
	firstObj []dirac.Obj
	nDealt   int
	dealt    []uint16 // dealt[obj] is the canonical ref of dealt object obj
}

func resolveCanonDeal(lib *canonLibrary, sg *xcanon.StartGame) (*canonDeal, error) {
	n := len(sg.Seats)
	if n < 2 || n > dirac.MaxSeats {
		return nil, fmt.Errorf("start game %d: %d seats (dirac holds 2..%d)", sg.Game, n, dirac.MaxSeats)
	}
	if int(sg.First) >= n {
		return nil, fmt.Errorf("start game %d: first seat %d of %d", sg.Game, sg.First, n)
	}
	stems := make([]string, n)
	for p := range sg.Seats {
		stems[p] = deckStem(sg.Seats[p].Deck)
	}
	ct := lib.tableFor(stems, n)
	d := &canonDeal{
		start:    sg,
		reg:      lib.reg,
		ct:       ct,
		nSeats:   n,
		firstObj: make([]dirac.Obj, n),
	}
	if ct.refused != "" {
		return d, nil
	}
	cfg := dirac.LockstepConfig(dirac.SurfaceAutopay)
	cfg.Mulligans = 0
	for i := range cfg.Commanders {
		cfg.Commanders[i] = [2]int16{-1, -1}
	}
	life := sg.Life
	ks := &dirac.Start{Seats: make([]dirac.StartSeat, n)}
	for p := range sg.Seats {
		s := &sg.Seats[p]
		deckIDs := ct.ids[p]
		allCards := s.Cards()
		if len(allCards) != len(deckIDs) {
			return nil, fmt.Errorf("start game %d seat %d: deals %d of %d cards of %q", sg.Game, p, len(allCards), len(deckIDs), s.Deck)
		}
		seen := make([]bool, len(deckIDs))
		for pos, idx := range allCards {
			if int(idx) >= len(deckIDs) || seen[idx] {
				return nil, fmt.Errorf("start game %d seat %d: deck index %d is out of range or dealt twice", sg.Game, p, idx)
			}
			seen[idx] = true
			if pos >= xcanon.MaxDeckCards {
				return nil, fmt.Errorf("start game %d seat %d: more than %d cards", sg.Game, p, xcanon.MaxDeckCards)
			}
		}
		if len(s.Commanders) > 2 {
			return nil, fmt.Errorf("start game %d seat %d: %d commanders (dirac holds at most 2)", sg.Game, p, len(s.Commanders))
		}
		if len(s.Commanders) > 0 {
			cfg.Commander = true
			for i, idx := range s.Commanders {
				cfg.Commanders[p][i] = int16(idx)
			}
		}
		d.decks[p] = deckIDs
		ss := dirac.StartSeat{Life: &life}
		for _, v := range s.Hand {
			ss.Hand = append(ss.Hand, int(v))
		}
		for _, v := range s.Library {
			ss.Library = append(ss.Library, int(v))
		}
		ks.Seats[p] = ss
		d.firstObj[p] = dirac.Obj(d.nDealt)
		d.nDealt += len(deckIDs)
	}
	if d.nDealt > dirac.MaxObj {
		ct.refused = fmt.Sprintf("decks hold %d cards (dirac MaxObj %d)", d.nDealt, dirac.MaxObj)
		return d, nil
	}
	d.cfg = cfg
	d.kStart = ks
	d.gseed = seedForStarter(sg.Seed, n, int(sg.First))
	d.dealt = make([]uint16, d.nDealt)
	for p := range sg.Seats {
		for pos, idx := range sg.Seats[p].Cards() {
			d.dealt[int(d.firstObj[p])+int(idx)] = xcanon.DealtRef(uint8(p), uint8(pos))
		}
	}
	return d, nil
}

// stackKey identifies a non-spell stack entry for ref tracking across steps.
type stackKey struct {
	kind    uint8
	source  dirac.Obj
	card    kop.CardID
	ability uint8
	ctrl    uint8
}

// refTracker maps kernel objects (dealt cards, tokens, copies) and stack
// abilities to canonical u16 refs in creation order.
type refTracker struct {
	deal        *canonDeal
	nextCreated uint32
	objRef      [dirac.MaxObj]uint16
	objSeen     [dirac.MaxObj]bool
	objCeased   [dirac.MaxObj]bool
	stackKeys   [dirac.MaxStack]stackKey
	stackRefs   [dirac.MaxStack]uint16
	stackN      int
	overflow    bool

	// projection backing store, reused across the game (project)
	projSeats []xcanon.SeatProjection
	projDmg   [][]uint16
	projGrav  []uint16
	projExile []uint16
	projCmd   []uint16
	projBF    []xcanon.BattlefieldEntry
	projStack []uint16
}

func (rt *refTracker) init(deal *canonDeal) {
	*rt = refTracker{deal: deal}
}

func (rt *refTracker) mint() uint16 {
	if rt.nextCreated >= uint32(xcanon.RefNone-xcanon.CreatedBase) {
		rt.overflow = true
		return xcanon.RefNone
	}
	r := xcanon.CreatedRef(uint16(rt.nextCreated))
	rt.nextCreated++
	return r
}

// sync updates created-object refs from s and kp. It checks newly created (or
// reused) objects in s.objs first, then newly pushed stack abilities, matching
// the creation order when a resolution creates tokens and then queues triggers.
func (rt *refTracker) sync(s *dirac.State, kp *dirac.Projection) {
	nobj := int(kp.NObj)
	if nobj > dirac.MaxObj {
		nobj = dirac.MaxObj
	}
	for i := rt.deal.nDealt; i < nobj; i++ {
		z := kp.Objs[i].Zone
		if !rt.objSeen[i] {
			rt.objSeen[i] = true
			rt.objCeased[i] = (z == kop.ZoneNone)
			rt.objRef[i] = rt.mint()
		} else if z == kop.ZoneNone {
			rt.objCeased[i] = true
		} else if rt.objCeased[i] {
			// A ceased token/copy slot was reused for a new object (zone_objreuse.go).
			rt.objCeased[i] = false
			rt.objRef[i] = rt.mint()
		}
	}
	nstack := int(kp.NStack)
	if nstack > dirac.MaxStack {
		nstack = dirac.MaxStack
	}
	// Preserve refs for the unchanged bottom prefix of the stack.
	common := 0
	for common < rt.stackN && common < nstack {
		e := &kp.Stack[common]
		k := stackKey{kind: e.Kind, source: e.Source, card: e.Card, ability: e.Ability, ctrl: e.Ctrl}
		if k != rt.stackKeys[common] {
			break
		}
		common++
	}
	for i := common; i < nstack; i++ {
		e := &kp.Stack[i]
		k := stackKey{kind: e.Kind, source: e.Source, card: e.Card, ability: e.Ability, ctrl: e.Ctrl}
		rt.stackKeys[i] = k
		if e.Kind == 0 {
			r, _ := rt.objRefOf(e.Source)
			rt.stackRefs[i] = r
		} else {
			rt.stackRefs[i] = rt.mint()
		}
	}
	rt.stackN = nstack
}

func (rt *refTracker) objRefOf(o dirac.Obj) (uint16, bool) {
	if o == dirac.NoObj {
		return xcanon.RefNone, true
	}
	if int(o) < rt.deal.nDealt {
		return rt.deal.dealt[o], true
	}
	if int(o) < dirac.MaxObj && rt.objSeen[o] {
		if rt.objRef[o] == xcanon.RefNone {
			return xcanon.RefNone, false
		}
		return rt.objRef[o], true
	}
	return xcanon.RefNone, false
}

func (rt *refTracker) stackRefAt(idx int) (uint16, bool) {
	if idx < 0 || idx >= rt.stackN {
		return xcanon.RefNone, false
	}
	r := rt.stackRefs[idx]
	return r, r != xcanon.RefNone
}

// checkDealt verifies after InitNStart that every dealt card sits at its
// expected object id and every commander reached the command zone.
func (d *canonDeal) checkDealt(kp *dirac.Projection) error {
	for p := 0; p < d.nSeats; p++ {
		base := int(d.firstObj[p])
		for idx, cid := range d.decks[p] {
			o := &kp.Objs[base+idx]
			if int(o.Owner) != p || o.Card != cid {
				return fmt.Errorf("seat %d deck index %d is not object %d", p, idx, base+idx)
			}
		}
		cmdCount := 0
		for _, idx := range d.start.Seats[p].Commanders {
			if kp.Objs[base+int(idx)].Zone == kop.ZoneCommand {
				cmdCount++
			}
		}
		if cmdCount != len(d.start.Seats[p].Commanders) {
			return fmt.Errorf("seat %d: kernel seated %d of %d commanders", p, cmdCount, len(d.start.Seats[p].Commanders))
		}
	}
	return nil
}

// canonStep maps a dirac kop.Step to the canonical step numbering.
func canonStep(s kop.Step) uint8 {
	switch s {
	case kop.StepUntap:
		return xcanon.StepUntap
	case kop.StepUpkeep:
		return xcanon.StepUpkeep
	case kop.StepDraw:
		return xcanon.StepDraw
	case kop.StepMain1:
		return xcanon.StepPrecombatMain
	case kop.StepBeginCombat:
		return xcanon.StepBeginCombat
	case kop.StepAttackers:
		return xcanon.StepDeclareAttack
	case kop.StepBlockers:
		return xcanon.StepDeclareBlock
	case kop.StepFirstStrikeDamage:
		return xcanon.StepFirstStrike
	case kop.StepDamage:
		return xcanon.StepCombatDamage
	case kop.StepEndCombat:
		return xcanon.StepEndCombat
	case kop.StepMain2:
		return xcanon.StepPostcombatMain
	case kop.StepEnd:
		return xcanon.StepEnd
	}
	return xcanon.StepCleanup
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

// project builds the sync-point xcanon.Projection of s/kp into the tracker's
// reusable buffers, so only a game's first projection allocates.
func (rt *refTracker) project(s *dirac.State, kp *dirac.Projection) xcanon.Projection {
	n := rt.deal.nSeats
	// In multiplayer (CR 800.4a), when the penultimate seat loses, dirac ends
	// the game before running sweepDeparted on that final loser; project lost
	// seats as departed once the game is over so the terminal S matches.
	departLost := kp.Over && n > 2
	prio := kp.Prio
	if departLost && s.FeatLost(prio) && kp.Winner >= 0 {
		prio = uint8(kp.Winner)
	}
	if cap(rt.projSeats) < n {
		rt.projSeats = make([]xcanon.SeatProjection, n)
	}
	rt.projSeats = rt.projSeats[:n]
	if cap(rt.projDmg) < n {
		rt.projDmg = make([][]uint16, n)
	}
	rt.projDmg = rt.projDmg[:n]
	p := xcanon.Projection{
		Turn:     kp.Turn,
		Step:     canonStep(kp.Step),
		Active:   kp.Active,
		Priority: prio,
		Seats:    rt.projSeats,
	}
	for seat := 0; seat < n; seat++ {
		lost := s.FeatLost(uint8(seat))
		dmg := growU16(rt.projDmg[seat], n)
		for q := 0; q < n; q++ {
			dmg[q] = uint16(kp.CmdDmg[seat][q])
		}
		rt.projDmg[seat] = dmg
		handN, libN := uint16(kp.HandN[seat]), uint16(kp.LibN[seat])
		if departLost && lost {
			handN, libN = 0, 0
		}
		p.Seats[seat] = xcanon.SeatProjection{
			Life:            int32(kp.Life[seat]),
			Lost:            boolU8(lost),
			Poison:          clampU8(int32(s.Poison(uint8(seat)))),
			HandCount:       handN,
			LibraryCount:    libN,
			CommanderTax:    kp.CmdCast[seat],
			CommanderDamage: dmg,
		}
	}
	rt.projGrav, rt.projExile, rt.projCmd = rt.projGrav[:0], rt.projExile[:0], rt.projCmd[:0]
	rt.projBF = rt.projBF[:0]
	nobj := int(kp.NObj)
	if nobj > dirac.MaxObj {
		nobj = dirac.MaxObj
	}
	for i := 0; i < nobj; i++ {
		o := &kp.Objs[i]
		if departLost && s.FeatLost(o.Owner) {
			continue
		}
		isCard := !o.Token && o.Flags&dirac.ProjCopy == 0
		switch {
		case o.Zone == kop.ZoneGraveyard:
			if isCard {
				if r, ok := rt.objRefOf(dirac.Obj(i)); ok {
					rt.projGrav = append(rt.projGrav, r)
				}
			}
		case o.Zone == kop.ZoneExile:
			if isCard {
				if r, ok := rt.objRefOf(dirac.Obj(i)); ok {
					rt.projExile = append(rt.projExile, r)
				}
			}
		case o.Zone == kop.ZoneCommand:
			if isCard {
				if r, ok := rt.objRefOf(dirac.Obj(i)); ok {
					rt.projCmd = append(rt.projCmd, r)
				}
			}
		case o.Zone == kop.ZoneBattlefield || o.Zone.Phased():
			r, ok := rt.objRefOf(dirac.Obj(i))
			if !ok {
				continue
			}
			att := xcanon.RefNone
			if o.Attached != dirac.NoObj {
				att, _ = rt.objRefOf(o.Attached)
			}
			rt.projBF = append(rt.projBF, xcanon.BattlefieldEntry{
				ObjRef:     r,
				Controller: o.Ctrl,
				Tapped:     boolU8(o.Flags&dirac.ProjTapped != 0),
				Damage:     uint16(o.Damage),
				PlusOne:    o.Counters[kop.CtrP1P1],
				MinusOne:   o.Counters[kop.CtrM1M1],
				Loyalty:    o.Counters[kop.CtrLoyalty],
				AttachedTo: att,
			})
		}
	}
	sort.Slice(rt.projGrav, func(i, j int) bool { return rt.projGrav[i] < rt.projGrav[j] })
	sort.Slice(rt.projExile, func(i, j int) bool { return rt.projExile[i] < rt.projExile[j] })
	sort.Slice(rt.projCmd, func(i, j int) bool { return rt.projCmd[i] < rt.projCmd[j] })
	sort.Slice(rt.projBF, func(i, j int) bool { return rt.projBF[i].ObjRef < rt.projBF[j].ObjRef })
	p.Graveyard, p.Exile, p.Command, p.Battlefield = rt.projGrav, rt.projExile, rt.projCmd, rt.projBF
	rt.projStack = rt.projStack[:0]
	for i := rt.stackN - 1; i >= 0; i-- {
		if r, ok := rt.stackRefAt(i); ok {
			rt.projStack = append(rt.projStack, r)
		}
	}
	p.Stack = rt.projStack
	return p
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

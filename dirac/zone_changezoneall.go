package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// DebugCzall3Off is the mutation switch: the ForgetOther
// sweep keeps the old remembered set, and the until-leaves sweep records no
// links (its exiled cards never return).
var DebugCzall3Off bool

// czallBattleHalf is the battlefield scan of an OpChangeZoneAllEx sweep:
// one simultaneous departure (CR 603.10a), seat 0's battlefield list then
// seat 1's (gorge effChangeZoneAll: AliveFrom(0) inside one departure batch).
// The plain battlefield sweep runs it alone; the Battlefield,Graveyard form
// (kop.CzBattleGrave) runs it before its graveyard half. Cold and out of
// line: the hot path reaches it once per sweep, not per permanent.
//
//go:noinline
func (s *State) czallBattleHalf(k *prep, in *kop.Instr, only uint8, src Slot, z kop.Zone, mv int16) {
	var hit slotMask
	for m := s.occ; m.any(); m = m.rest() {
		sl := m.first()
		if (only == 255 || s.perms[sl].ctrl == only) && s.matchPermGen(k, in.F, sl, s.res.e.ctrl, src, layerFull) {
			hit = hit.with(sl)
		}
	}
	var owners uint8
	if z == kop.ZoneLibrary && in.B.N&kop.CzShuffleOwners != 0 {
		for m := hit; m.any(); m = m.rest() {
			owners |= 1 << s.objs[s.perms[m.first()].obj].owner()
		}
	}
	if mv&kop.MvRemember != 0 {
		s.rememberLeaveAll(k, hit, z) // zone_rememberparams.go
	} else {
		s.leaveAll(k, hit, z)
	}
	for p := uint8(0); p < s.nSeats(); p++ {
		if owners&(1<<p) != 0 {
			s.shuffleLib(p)
		}
	}
}

// czallChosenOrder moves the chosen set to z in pick order, one object at a
// time (gorge's ChangeZone Defined$ ChosenCard): a card that has already left
// the battlefield is skipped, and the filter is still matched so a chosen card
// an override moved does not move again.
func (s *State) czallChosenOrder(k *prep, in *kop.Instr, z kop.Zone) {
	src := s.objRef(k, kop.RefSelf)
	for i := 0; i < int(s.g.nchosen); i++ {
		o := s.g.chosen[i]
		if s.objs[o].zone != kop.ZoneBattlefield {
			continue
		}
		sl := s.objs[o].slot
		if s.matchPermGen(k, in.F, sl, s.res.e.ctrl, src, layerFull) {
			s.leave(k, sl, z, false)
		}
	}
}

// czall3 runs the two OpChangeZoneAllEx forms execChangeZoneAll hands off
// behind its one guard (cold):
//   - MvForgetOther (ForgetOtherRemembered$, gorge effChangeZoneAll): the
//     matched set is copied out first (the IsRemembered filter reads the
//     memory the clear drops), the remembered set is cleared (both halves),
//     then the copy moves in scan order, MvRemember re-remembering each. Kept
//     to the non-battlefield, non-library, entry-rider-free sweeps kgen lowers.
//   - CzUntilLeaves (Duration$ UntilHostLeavesPlay): a battlefield exile sweep
//     that does nothing once the source has left (gorge exileHostGoneFor),
//     then links each exiled non-token permanent to the source, in sweep
//     order (gorge recordExileReturnFor); leaveGen returns them in link order.
//
//go:noinline
func (s *State) czall3(k *prep, in *kop.Instr, mv int16, z kop.Zone) {
	e := &s.res.e
	fl := k.t.Filters[in.F]
	if mv&kop.MvForgetOther == 0 {
		src := s.objRef(k, kop.RefSelf)
		if src == NoSlot {
			return
		}
		var hit slotMask
		for m := s.occ; m.any(); m = m.rest() {
			sl := m.first()
			if s.matchPermGen(k, in.F, sl, e.ctrl, src, layerFull) {
				hit = hit.with(sl)
			}
		}
		var order [MaxPerm]Slot
		var objs [MaxPerm]Obj
		n := 0
		for p := uint8(0); p < s.nSeats(); p++ {
			if s.out(p) {
				continue
			}
			n = s.battlefieldOrder(p, hit.and(s.ctrlM[p]), order[:], n)
		}
		for i := 0; i < n; i++ {
			objs[i] = s.perms[order[i]].obj
		}
		s.leaveAll(k, hit, z)
		if DebugCzall3Off {
			return
		}
		for i := 0; i < n; i++ {
			o := objs[i]
			if s.objs[o].zone != kop.ZoneExile || s.objs[o].of&ofToken != 0 {
				continue // a token ceases to exist: nothing to return
			}
			if s.g.nlinks >= uint8(len(s.g.links)) {
				s.capFull(StallLinks)
				return
			}
			l := &s.g.links[s.g.nlinks]
			l.src, l.sver, l.obj = e.obj, s.objs[e.obj].ver, o
			s.g.nlinks++
		}
		return
	}
	var snap [MaxDeck * 2]Obj
	n := 0
	nz, zbase := 1, fl.Zone
	if mv&kop.MvGraveExile != 0 {
		nz, zbase = 2, kop.ZoneGraveyard
	}
	for zi := 0; zi < nz; zi++ {
		zsrc := zbase
		if zi == 1 {
			zsrc = czallSecondZone(in)
		}
		for p := uint8(0); p < s.nSeats(); p++ {
			if s.out(p) {
				continue
			}
			pl := &s.pl[p]
			var list [MaxDeck]Obj
			nl := 0
			switch zsrc {
			case kop.ZoneGraveyard:
				nl = copy(list[:], pl.grave[:pl.graveN])
			case kop.ZoneExile:
				nl = copy(list[:], pl.exile[:pl.exileN])
			case kop.ZoneHand:
				nl = copy(list[:], pl.hand[:pl.handN])
			}
			for i := 0; i < nl && n < len(snap); i++ {
				if s.matchCardGen(k, in.F, s.objs[list[i]].card, p, e.ctrl, list[i]) {
					snap[n] = list[i]
					n++
				}
			}
		}
	}
	if !DebugCzall3Off {
		s.g.nrem, s.g.remCnt = 0, 0 // both halves (gorge forgetOther)
		s.rememberMarkClr()         // the persistent list is emptied with them (gorge forgetOther's clearEventRemembered)
	}
	var eb entBatch
	for i := 0; i < n; i++ {
		o := snap[i]
		if s.tokenLeftBattlefield(o) || s.instantStays(k, o, z) {
			continue // CR 111.8, 304.4, 307.4: gorge's emitMove guard
		}
		if z == kop.ZoneBattlefield && s.occ.full() {
			s.fireEntries(k, &eb)
			s.stall(StallBoard)
			return
		}
		p := s.objs[o].owner()
		from := s.detach(o)
		if mv&kop.MvRemember != 0 {
			s.remember(o)
		}
		if z != kop.ZoneBattlefield {
			s.placeFromK(k, o, z, false, from, false, false)
			continue
		}
		if k.gen != nil && k.gen.anyMayLimit {
			s.countMayPlayLand(k, o, from)
		}
		ctrl := p
		if mv&kop.MvUnderYourControl != 0 {
			ctrl = e.ctrl
		}
		sl := s.enterHeld(k, &eb, o, ctrl, mv&kop.MvTapped != 0, from)
		if from == kop.ZoneGraveyard {
			s.fireLeavesGraveyardSelf(k, sl, o)
		}
	}
	s.fireEntries(k, &eb)
}

// overrideRemembered is OpOverride over a remembered set of several objects
// (Random Encounter's "they gain haste": Pump Defined$ Remembered, gorge
// applies the grant to every remembered object, in set order). The set is
// copied out first: applying an override can fire nothing that remembers.
//
//go:noinline
func (s *State) overrideRemembered(k *prep, in *kop.Instr) {
	e := &s.res.e
	var objs [maxRem]Obj
	n := copy(objs[:], s.g.rem[:s.g.nrem])
	for i := 0; i < n; i++ {
		o := objs[i]
		if o == NoObj || s.objs[o].zone != kop.ZoneBattlefield {
			continue
		}
		sl := s.objs[o].slot
		switch {
		case k.gen.anyWhileHost && k.t.Overrides[in.C].WhileHost:
			s.applyWhileHost(k, sl, int(in.C), e)
		case in.B.N == kop.OvChosenColor:
			s.ovChosenColor(k, sl, int(in.C), e.card, s.ovDurFl(in.A.N))
		default:
			s.applyOverrideFl(k, sl, int(in.C), e.card, s.ovDurFl(in.A.N))
		}
	}
}

// czallSecondZone decodes OpChangeZoneAllEx's second source zone for a
// MvGraveExile sweep: B.N == 0 is the legacy Graveyard,Exile; B.N ==
// ZoneHand is Graveyard,Hand (Weftwalking); CzGraveLibrary is
// Graveyard,Library (Doomsday). B.N's CzUntilLeaves bit is
// never set on the dual shape.
func czallSecondZone(in *kop.Instr) kop.Zone {
	if in.B.N&kop.CzHandGrave != 0 {
		return kop.ZoneGraveyard // Hand,Graveyard: the hand is scanned first (Echo of Eons)
	}
	switch in.B.N &^ kop.CzShuffleEach {
	case int16(kop.ZoneHand):
		return kop.ZoneHand
	case kop.CzLibrarySideboard:
		return kop.ZoneSideboard // Library,Sideboard (Turtles Forever)
	case kop.CzGraveLibrary:
		return kop.ZoneLibrary // Graveyard,Library (Doomsday)
	}
	return kop.ZoneExile
}

// czallFirstZone is the first source zone of a MvGraveExile sweep: the
// graveyard, or the library for Library,Sideboard.
func czallFirstZone(in *kop.Instr) kop.Zone {
	if in.B.N&kop.CzHandGrave != 0 {
		return kop.ZoneHand
	}
	if in.B.N == kop.CzLibrarySideboard {
		return kop.ZoneLibrary
	}
	return kop.ZoneGraveyard
}

// czallShuffleOwners records the libraries a CzShuffleOwners sweep moves cards
// into, and shuffles them at the sweep's end: each receiving library once, in
// first-placement order, then -- when the player scope is explicit
// (CzShuffleScope, Defined$ Player) -- every in-scope library that received
// nothing (gorge changeZoneAllShuffleLibraries; Survive's "Each player
// shuffles their graveyard into their library" still shuffles an empty one).
type czallShuffleOwners struct {
	owners uint8
	recv   [MaxSeats]uint8
	n      int
}

// note records the owner of o, once, in first-placement order, on a sweep that
// shuffles the receiving libraries (CzShuffleOwners); other sweeps ignore it.
func (c *czallShuffleOwners) note(s *State, in *kop.Instr, o Obj) {
	if in.B.N&kop.CzShuffleOwners == 0 {
		return
	}
	p := s.objs[o].owner()
	if c.owners&(1<<p) == 0 && c.n < len(c.recv) {
		c.owners |= 1 << p
		c.recv[c.n] = p
		c.n++
	}
}

// store keeps the receiving libraries recorded before a CR 903.9b park in the
// parked ask's spare pick slot (ordPick[2]: three bits a seat, seven a
// terminator), so the re-run shuffles them in gorge's placement order. The
// re-run cannot note them again: their cards are already in the library, not in
// the swept zone.
func (c *czallShuffleOwners) store(pre *preAsk) {
	var v uint16 // packed seats, not an object code
	for i := 0; i < len(c.recv); i++ {
		seat := uint16(7) // terminator
		if i < c.n {
			seat = uint16(c.recv[i])
		}
		v |= seat << (3 * i)
	}
	pre.ordPick[2] = Obj(v)
}

// load restores store's receiving libraries at the start of a parked sweep's
// re-run. Only an answered commander park carries the word.
func (c *czallShuffleOwners) load(pre *preAsk) {
	if pre.kind != akCmdZone || (pre.state != preCmdZoneMove && pre.state != preCmdZoneCmd) {
		return
	}
	v := uint32(pre.ordPick[2])
	for i := 0; i < len(c.recv); i++ {
		seat := uint8(v>>(3*i)) & 7
		if seat >= MaxSeats {
			break
		}
		c.owners |= 1 << seat
		c.recv[c.n] = seat
		c.n++
	}
}

// shuffle is the sweep's tail, after placement. first is the sweep's first seat
// (czallFirstSeat): the scope tail runs in AliveFrom(controller) order.
func (c *czallShuffleOwners) shuffle(s *State, in *kop.Instr, first uint8) {
	if in.B.N&kop.CzShuffleOwners == 0 {
		return
	}
	for i := 0; i < c.n; i++ {
		s.shuffleLib(c.recv[i])
	}
	if in.B.N&kop.CzShuffleScope != 0 {
		for pi := uint8(0); pi < s.nSeats(); pi++ {
			if p := (first + pi) % s.nSeats(); c.owners&(1<<p) == 0 && !s.out(p) {
				s.shuffleLib(p)
			}
		}
	}
}

// czallFirstSeat is the first seat a sweep walks: seat 0, or the controller
// when the sweep's player scope is explicit (CzShuffleScope, Defined$ Player:
// gorge's AliveFrom(controller), not AliveFrom(0)).
func (s *State) czallFirstSeat(in *kop.Instr) uint8 {
	if in.B.N&kop.CzShuffleScope != 0 {
		return s.res.e.ctrl
	}
	return 0
}

// czallPend collects a library-bound sweep's cards per owner, across both
// zones of a two-zone sweep, so they are placed once at the sweep's tail in
// move order (gorge libraryOrderPlacement: zone-major moves, then the rest),
// not per zone or per owner, which would leave a later group on top too early.
type czallPend struct {
	list [MaxSeats][2 * MaxDeck]Obj
	from [MaxSeats][2 * MaxDeck]kop.Zone
	n    [MaxSeats]int
}

func (c *czallPend) add(p uint8, os []Obj, from []kop.Zone) {
	for i := range os {
		if c.n[p] < len(c.list[p]) {
			c.list[p][c.n[p]], c.from[p][c.n[p]] = os[i], from[i]
			c.n[p]++
		}
	}
}

func (c *czallPend) place(s *State, carry *czallCarry) {
	for p := 0; p < MaxSeats; p++ {
		if c.n[p] > 0 {
			s.czallPlace(c.list[p][:c.n[p]], c.from[p][:c.n[p]], carry)
		}
	}
}

// czallCarry is the per-owner prefix a library-bound ChangeZoneAll has
// already placed when a CR 903.9b commander move parks the sweep. The
// answer's re-run places the cards after the park on top of that prefix;
// rotating each new group under it restores gorge's move order (the first
// moved on top) without touching the earlier cards again (a second MoveZone
// would make them new objects, CR 400.7). k is carried in the parked ask's
// spare bytes across the answer, so the sweep needs no State field.
type czallCarry struct {
	// k is per owner
	k [MaxSeats]int
	// first is the seat whose card moved first plus one (0: none yet), read by
	// a CzShuffleEach sweep to shuffle the receiving libraries in gorge's order.
	// k is at most MaxDeck (100), so bit 7 of each parked byte carries it.
	first uint8
	// bottom: the sweep parked (or is the re-run of a parked one), so its
	// cards sit at the bottom of the destination libraries, as gorge's
	// MoveZone appends them while the commander ask is open (the top placement
	// is the sweep's tail, after the answer). finish rotates them to the top.
	bottom bool
}

// load reads the carried prefix of an answered commander park at the
// instruction's re-run. Past two seats, seats 2 and 3 ride in the park's
// first two entry-order picks and the first mover in its pick count, which a
// commander park never uses.
func (c *czallCarry) load(pre *preAsk) {
	if pre.kind == akCmdZone && (pre.state == preCmdZoneMove || pre.state == preCmdZoneCmd) {
		c.bottom = true
		c.k[0], c.k[1] = int(pre.val&0x7f), int(pre.val2&0x7f)
		c.first = uint8(pre.val>>7) | pre.val2>>7<<1
		if MaxSeats > 2 {
			for p := 2; p < MaxSeats; p++ {
				c.k[p] = int(pre.ordPick[p-2])
			}
			c.first = pre.ordN
		}
	}
}

// store writes the carried prefix for the next park.
func (c *czallCarry) store(pre *preAsk) {
	pre.val, pre.val2 = objWord(uint8(c.k[0])|c.first&1<<7), uint8(c.k[1])|c.first>>1<<7
	if MaxSeats > 2 {
		for p := 2; p < MaxSeats; p++ {
			pre.ordPick[p-2] = Obj(c.k[p])
		}
		pre.ordN = c.first
	}
}

// noteFirst records o's owner as the first mover of a sweep that shuffles
// the receiving libraries (CzShuffleEach); the first card wins.
func (c *czallCarry) noteFirst(s *State, o Obj) {
	if c.first == 0 {
		c.first = SeatIx(s.objs[o].owner()) + 1
	}
}

// shuffleEach is the library-shuffle tail of a CzShuffleEach sweep (gorge
// changeZoneAllShuffleLibraries, scoped): the owner of the first card moved
// shuffles first, then the other seat; with nothing moved, seat 0 then seat 1.
func (c *czallCarry) shuffleEach(s *State) {
	f := uint8(0)
	if c.first != 0 {
		f = c.first - 1
	}
	n := s.nSeats()
	for i := uint8(0); i < n; i++ {
		if p := (f + i) % n; !s.out(p) {
			s.shuffleLib(p) // each library in turn order from the first mover's
		}
	}
}

// czallPlace puts os on top of their owners' libraries in move order. When
// the sweep was parked earlier, the owner's new group is rotated under the
// prefix placed before the park, so the moved cards end up in gorge's order
// (libraryOrderPlacement: the first moved on top).
func (s *State) czallPlace(os []Obj, from []kop.Zone, c *czallCarry) {
	if len(os) == 0 {
		return
	}
	if c.bottom {
		for i, o := range os {
			s.placeFrom(o, kop.ZoneLibrary, true, from[i], false, false)
			if s.objs[o].zone == kop.ZoneLibrary {
				c.k[SeatIx(s.objs[o].owner())]++
			}
		}
		return
	}
	s.libTopInOrder(os, from)
	var m [MaxSeats]int
	for _, o := range os {
		if s.objs[o].zone == kop.ZoneLibrary {
			m[SeatIx(s.objs[o].owner())]++
		}
	}
	for p := 0; p < MaxSeats; p++ {
		if m[p] == 0 {
			continue
		}
		if c.k[p] > 0 {
			s.libRotateTop(uint8(p), c.k[p]+m[p], m[p])
		}
		c.k[p] += m[p]
	}
}

// libRotateTop rotates the top total cards of p's library left by m: the
// group just placed moves under the prefix placed before it.
func (s *State) libRotateTop(p uint8, total, m int) {
	pl := &s.pl[p]
	lo := int(pl.libLo)
	var tmp [MaxDeck]Obj
	copy(tmp[:], pl.lib[lo+m:lo+total])
	copy(tmp[total-m:], pl.lib[lo:lo+m])
	copy(pl.lib[lo:lo+total], tmp[:total])
}

// finish is the tail of a parked sweep: the cards placed at the bottom while
// the ask was open move to the top of their libraries in move order (gorge
// libraryOrderPlacement), before any shuffle.
func (c *czallCarry) finish(s *State) {
	if !c.bottom {
		return
	}
	for p := 0; p < MaxSeats; p++ {
		pl := &s.pl[p]
		if k := c.k[p]; k > 0 && k < pl.libLen() {
			var tmp [MaxDeck]Obj
			l := pl.lib[pl.libLo:pl.libHi]
			n := copy(tmp[:], l[len(l)-k:])
			copy(tmp[n:], l[:len(l)-k])
			copy(l, tmp[:len(l)])
		}
	}
}

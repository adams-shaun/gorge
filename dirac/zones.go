package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// --- library (lib[libLo:libHi], top at libLo: gorge's Zone(ZLibrary)[0]) ---

func (pl *player) libLen() int { return int(pl.libHi - pl.libLo) }

func (pl *player) libCompact() {
	if pl.libLo == 0 {
		return
	}
	n := copy(pl.lib[:], pl.lib[pl.libLo:pl.libHi])
	pl.libLo, pl.libHi = 0, uint8(n)
}

func (pl *player) libBottom(o Obj) {
	if int(pl.libHi) == len(pl.lib) {
		pl.libCompact()
	}
	pl.lib[pl.libHi] = o
	pl.libHi++
}

func (pl *player) libTop(o Obj) {
	if pl.libLo == 0 {
		n := pl.libHi
		copy(pl.lib[1:n+1], pl.lib[:n])
		pl.libHi++
		pl.lib[0] = o
		return
	}
	pl.libLo--
	pl.lib[pl.libLo] = o
}

// libIndex is o's index from the top of the library (o must be in it).
func (pl *player) libIndex(o Obj) uint8 {
	for i := pl.libLo; i < pl.libHi; i++ {
		if pl.lib[i] == o {
			return i - pl.libLo
		}
	}
	panic("kernel: object not in library")
}

// libInsert puts o at index at from the top (clamped to the bottom).
func (pl *player) libInsert(o Obj, at uint8) {
	if int(at) >= pl.libLen() {
		pl.libBottom(o)
		return
	}
	if int(pl.libHi) == len(pl.lib) {
		pl.libCompact()
	}
	i := pl.libLo + at
	copy(pl.lib[i+1:pl.libHi+1], pl.lib[i:pl.libHi])
	pl.lib[i] = o
	pl.libHi++
}

// zoneFull reports whether p's card zone z has no room for one more object.
func (pl *player) zoneFull(z kop.Zone) bool {
	switch z {
	case kop.ZoneGraveyard:
		return int(pl.graveN) >= len(pl.grave)
	case kop.ZoneExile:
		return int(pl.exileN) >= len(pl.exile)
	case kop.ZoneHand:
		return int(pl.handN) >= len(pl.hand)
	case kop.ZoneLibrary:
		return pl.libLen() >= len(pl.lib)
	}
	return false
}

func (pl *player) libRemove(o Obj) {
	for i := pl.libLo; i < pl.libHi; i++ {
		if pl.lib[i] == o {
			copy(pl.lib[i:pl.libHi-1], pl.lib[i+1:pl.libHi])
			pl.libHi--
			return
		}
	}
	panic("kernel: object not in library")
}

// shuffleLib is gorge's rng.Shuffle over the library in gorge order.
func (s *State) shuffleLib(p uint8) {
	pl := &s.pl[p]
	l := pl.lib[pl.libLo:pl.libHi]
	for i := len(l) - 1; i > 0; i-- {
		j := s.rng.IntN(i + 1)
		l[i], l[j] = l[j], l[i]
	}
}

// --- hand / graveyard / exile: ordered arrays ---

func removeFrom(a []Obj, n *uint8, o Obj) {
	m := int(*n)
	for i := 0; i < m; i++ {
		if a[i] == o {
			copy(a[i:m-1], a[i+1:m])
			*n--
			return
		}
	}
	panic("kernel: object not in zone")
}

// detach takes o out of its current (non-battlefield) zone and returns the
// zone it left (the origin callers need for a graveyard-leave trigger that
// gorge checks after the move).
func (s *State) detach(o Obj) kop.Zone {
	s.touch(o)
	ob := &s.objs[o]
	from := ob.zone
	if s.g.on && from == kop.ZoneGraveyard && s.evLive(kop.TrigLeaves) {
		s.fireLeavesGraveyard(s.k(), o, ob.card, ob.owner())
	}
	pl := &s.pl[ob.owner()]
	switch from {
	case kop.ZoneLibrary:
		pl.libRemove(o)
	case kop.ZoneHand:
		removeFrom(pl.hand[:], &pl.handN, o)
	case kop.ZoneGraveyard:
		removeFrom(pl.grave[:], &pl.graveN, o)
	case kop.ZoneExile:
		removeFrom(pl.exile[:], &pl.exileN, o)
		ob.of &^= ofAdventure // off an adventure (face_castface.go)
		if s.g.linkHide != 0 {
			s.hideUnlinkObj(o) // a Hideaway card leaves its link (kw_hideaway.go)
		}
		if s.osAnyOf(osMExw) {
			s.exwLeaveExile(o) // its reverse exiled-with link ends (zone_exiledwith.go)
		}
		if s.osAnyOf(1 << osEncoded) {
			s.cipherUnlink(o) // its encode link ends (kw_cipher.go)
		}
	case kop.ZoneBattlefield:
		panic("kernel: detach of a permanent (use leave)")
	case kop.ZoneSideboard:
		// outside the game: no list to leave (zone_sideboard.go)
	case kop.ZoneCommand:
		// the command zone is a place: no list to leave
	}
	ob.zone = kop.ZoneNone
	return from
}

// leaveExileHook fires the leave-exile trigger for a card placed out of
// exile (placeFromK): the card is detached, so its event-time zone is named
// by the trigger's matcher. No-op without the table's use.
func (s *State) leaveExileHook(k *prep, o Obj, from kop.Zone) {
	if from == kop.ZoneExile && k != nil {
		s.fireLeaveExile(k, o)
	}
}

// place puts o (not in any zone) into a non-battlefield zone of its owner.
func (s *State) place(o Obj, z kop.Zone, bottom bool) {
	s.placeFrom(o, z, bottom, kop.ZoneNone, false, false)
}

// leftCounteredAt is whether a battlefield departure carries counters out of
// the battlefield, the read its entry records (gorge's
// state.ZoneEntry.LeftCounters non-nil, Forge's per-add LKI: the counters go
// with the card, CR 400.7 clears them off the object). removePerm and
// meldLeave read it while the counters are still on the permanent; the
// unattach loop and placeFromK's own clears are both below. The attachment
// halves of gorge's `modified` read are NOT part of it: Forge's LKI copy
// carries no attachment lists, so an equipped-but-uncountered creature died
// unmodified.
func (s *State) leftCounteredAt(k *prep, sl Slot) bool {
	return s.g.enteredOn && s.predHasCounters(sl)
}

// placeFrom is place with the pre-move zone and whether o was a creature
// when it left the battlefield (leftCounters: whether the departure carries
// its counters out of the battlefield, gorge's state.ZoneEntry.LeftCounters,
// Forge's per-add LKI; leave computes it before the unattach loop).
func (s *State) placeFrom(o Obj, z kop.Zone, bottom bool, from kop.Zone, wasCreature, leftCounters bool) {
	var k *prep
	if s.g.on {
		k = s.k()
	}
	s.placeFromK(k, o, z, bottom, from, wasCreature, leftCounters)
}

// placeFromK is placeFrom for a caller that holds the table's prep (k is nil
// off the generic path): the hot movers pass it so the move does not reload it.
func (s *State) placeFromK(k *prep, o Obj, z kop.Zone, bottom bool, from kop.Zone, wasCreature, leftCounters bool) {
	if p := &s.g.pre; p.kind == akCmdZone && p.obj == o && p.state == preCmdZoneOK {
		*p = preAsk{} // the answered CR 903.9b move is happening
	} else if (z == kop.ZoneHand || z == kop.ZoneLibrary) && s.cmdZoneCommander(o) {
		// a move no resolving effect parked: the guard the ticket asks for (a
		// cost, an SBA, a cleanup, or a move path the gate does not reach)
		s.stall(StallLowering)
		return
	}
	if k != nil && k.mayhem {
		s.mObjClr(k, mechMayhem, o) // a new object nobody discarded (CR 400.7)
	}
	s.touch(o)
	ob := &s.objs[o]
	ob.ver++
	if k != nil && k.gen != nil && k.gen.exileOnLeave != nil && z != kop.ZoneExile {
		// a new object: an exile counter does not follow the card out of
		// exile (CR 400.7; repl_exilectr.go). A move that exileAnyDest below
		// turns into exile clears here and stamps afterwards.
		s.clearExileCounter(o)
	}
	ob.slot = NoSlot // off a face-down spell's stack mark (slotFaceDownSpell)
	s.g.zoneTurn.set(o)
	if k != nil {
		// every spell's stack exit (act_storenum.go)
		s.numStackExit(k, o, from, z)
		s.clearFB(k, o)     // a new object: a granted flashback ends
		s.encoreClear(k, o) // a new object: a granted encore ends
		s.embalmClear(k, o) // a new object: a granted embalm ends
		// a new object nobody drew (CR 400.7; filter_drawnthisturn.go)
		s.mObjClr(k, mechDrawn, o)
	}
	if ob.of&ofToken != 0 && !s.g.on && s.cfg&cfgCommander == 0 {
		ob.zone = kop.ZoneNone // a token ceases to exist (CR 111.7)
		return
	}
	pl := &s.pl[ob.owner()]
	redirected := false // a replacement turned a graveyard move into exile
	if z == kop.ZoneGraveyard && s.g.on {
		if k.gen != nil && (k.gen.exileAnyC != nil || k.embExileAny) {
			z = s.exileAnyDest(k, o, from) // Rest in Peace or the card itself from any zone (repl_exileonleave.go)
			redirected = z == kop.ZoneExile
		}
	}
	if s.placeGraveLib(k, o, pl, z, from, wasCreature, leftCounters) {
		return
	}
	s.stackExitFrontFace(k, o, from, z) // a back-face cast leaving the stack (face_castface.go)
	if pl.zoneFull(z) {
		// tokens that left the battlefield together (a wipe of a token
		// army) sit in their owner's zone until the next state-based
		// check (ceaseTokensGen) and can outgrow its MaxDeck array: the
		// insert is dropped and the game stalls at its next step
		// (capFull), as every other full pool does
		ob.zone = kop.ZoneNone
		s.capFull(StallZone)
		return
	}
	s.leaveExileHook(k, o, from) // trig_leaveexile.go
	ob.zone = z
	switch z {
	case kop.ZoneLibrary:
		if bottom {
			pl.libBottom(o)
		} else {
			pl.libTop(o)
		}
		if s.res.active && s.resArm().plc.arm != 0 && !s.buildLive() && !s.scrCombatLive() {
			s.libPlaceNote(ob.owner()) // act_libplace.go
		}
	case kop.ZoneHand:
		pl.hand[pl.handN] = o
		ob.of |= ofInHand
		pl.handN++
	case kop.ZoneGraveyard:
		pl.grave[pl.graveN] = o
		pl.graveN++
	case kop.ZoneExile:
		pl.exile[pl.exileN] = o
		pl.exileN++
		if k != nil && k.gen != nil && k.gen.anyExW {
			s.exwExile(k, o, redirected) // the exiled-with link (zone_exiledwith.go)
		}
	case kop.ZoneStack, kop.ZoneNone:
	case kop.ZoneCommand:
		// the command zone is a place: no list to add to (zone_cmdzone.go);
		// a commander's arrival order is the offer order (zone_cmdpartner.go)
		s.noteCommandZone(o)
	default:
		panic("kernel: place into unsupported zone")
	}
	if s.g.nmay > 0 && (z == kop.ZoneGraveyard || z == kop.ZoneExile) {
		s.mayPersistMoved(o, z) // re-arm an effect-delivered graveyard grant
	}
	if s.g.enteredOn {
		s.noteEnter(o, z, from, wasCreature, leftCounters)
	}
	if from == kop.ZoneGraveyard && k != nil && k.gen != nil && k.gen.anyLeavesGrave {
		s.fireLeavesGraveTo(k, o, z) // trig_leavesgrave.go
	}
	if z == kop.ZoneGraveyard && k != nil && k.gen != nil && k.gen.anyToGrave {
		s.fireToGrave(k, o, from) // trig_tograve.go
	}
}

// placeGraveLib places o on its owner's library when a grave-to-library
// replacement applies (Progenitus, Gravebane Zombie, Nissa's Chosen), and
// reports whether it handled the move: a full library stalls and is handled too.
func (s *State) placeGraveLib(k *prep, o Obj, pl *player, z kop.Zone, from kop.Zone, wasCreature, leftCounters bool) bool {
	if !s.g.on || s.g.graveKept || z != kop.ZoneGraveyard || s.graveRedirect(k, s.objs[o].card, z, from) != kop.ZoneLibrary {
		return false
	}
	// Progenitus: onto the library top, then its owner shuffles (gorge's
	// ChangeZone object path: one shuffle per replaced move; the top, not
	// the bottom, is what matches gorge's shuffle in lockstep, pair 9856).
	// Gravebane Zombie goes top without a shuffle, Nissa's Chosen bottom.
	ob := &s.objs[o]
	if pl.zoneFull(kop.ZoneLibrary) {
		ob.zone = kop.ZoneNone
		s.capFull(StallZone)
		return true
	}
	ob.zone = kop.ZoneLibrary
	bottom, shuffle := s.graveLibInsert(k, ob.card)
	if bottom {
		pl.libBottom(o)
	} else {
		pl.libTop(o)
	}
	s.stackExitFrontFace(k, o, from, kop.ZoneLibrary) // a back-face cast leaving the stack (face_castface.go)
	if s.g.enteredOn {
		s.noteEnter(o, kop.ZoneLibrary, from, wasCreature, leftCounters)
	}
	if shuffle {
		s.shuffleLib(ob.owner())
	}
	return true
}

// draw draws one card for p. Drawing from an empty library loses at once
// (gorge emits PlayerLost from the draw itself), unless p can't draw (CR
// 121.6: gorge replaces the empty-library mark of a player under
// drawForbidden with a Note, replacement.go).
func (s *State) draw(p uint8) {
	s.drawExcl(p, drawChain{})
}

// drawExcl is draw with the draw replacements already applied to this
// draw's lineage (repl_draw.go); the zero chain is an ordinary draw.
func (s *State) drawExcl(p uint8, ch drawChain) {
	if s.g.on && s.k().gen.hasDrawProgram() && ch.n == 0 {
		// a ReplDrawProgram body's own draw: the replacement being run is
		// already applied to this lineage (CR 614.5). Cleared when the
		// program finishes (repl_drawprogram.go).
		if ds := s.drawState(); len(ds) > 0 && ds[0].active {
			ch = ds[0].chain
		}
	}
	if s.g.on && s.dredgeHeld(p) {
		return // kw_dredge.go: a dredge candidate on a draw no ask was posed for
	}
	pl := &s.pl[p]
	if s.cfgx&cfgxCantDraw != 0 && s.playerBanned(s.k(), kop.StatCantDraw, p) {
		return // static_cantdraw.go: before the empty-library mark
	}
	// CR 614.11: a Draw replacement also meets an attempted draw from an
	// empty library (gorge's emptyDrawReplacement). The scan runs before the
	// mark, restricted to the lines that shape admits, so a matching line
	// replaces the draw and leaves no mark; otherwise the mark stands.
	empty := pl.libLo == pl.libHi
	if (s.cfgx&cfgxDrawMore != 0 || s.g.on && s.k().gen.hasDrawProgram()) && s.drawReplace(p, ch, empty) {
		return // repl_draw.go, repl_drawprogram.go: the replacement drew in this draw's place
	}
	if empty {
		// the player loses at the next state-based check (CR 704.5b), not
		// mid-resolution (Strix Lookout's draw then its other effects)
		pl.mark |= pmDrewEmpty
		return
	}
	if int(pl.handN) >= len(pl.hand) {
		s.capFull(StallZone) // the hand is full of bounced tokens (placeFrom)
		return
	}
	s.g.drawFirst = false
	if s.step == kop.StepDraw && p == s.active && s.g.drawStepN < 255 {
		s.g.drawStepN++ // trig_drawstep.go: the drawer's cards in their own draw step
	}
	o := pl.lib[pl.libLo]
	pl.libLo++
	s.touch(o)
	ob := &s.objs[o]
	ob.zone = kop.ZoneHand
	ob.ver++
	pl.hand[pl.handN] = o
	ob.of |= ofInHand
	pl.handN++
	pl.drawnTurn++
	s.g.zoneTurn.set(o) // put into the hand this turn, as place does
	if s.g.on {
		s.mObjSet(s.k(), mechDrawn, o) // gorge's DrawnTurn stamp (filter_drawnthisturn.go)
	}
	if s.g.enteredOn {
		s.noteEnter(o, kop.ZoneHand, kop.ZoneLibrary, false, false)
	}
	if s.evLive(kop.TrigDrawn) || s.cfgx&cfgxGraveDrawn != 0 {
		s.fireDrawn(p)
	}
	if pl.drawnTurn == 1 && s.turn > 0 {
		s.queueMiracle(o) // kw_miracle.go: after the T: lines, as gorge's offerMiracle
	}
}

func (s *State) lose(p uint8) {
	k := s.k()
	if s.pl[p].lost || s.cantLose(k, p) {
		return
	}
	s.pl[p].lost = true
	s.initLeft(k, p)    // CR 726.4 (act_initiative.go)
	s.monarchLeft(k, p) // CR 725.4 (act_monarch.go)
	s.checkOver()
}

func (s *State) checkOver() {
	if !s.duel() {
		s.checkOverN()
		return
	}
	l0, l1 := s.pl[0].lost, s.pl[1].lost
	if !l0 && !l1 {
		return
	}
	s.over = true
	s.ctl = ctlOver
	switch {
	case l0 && l1:
		s.win = -1
	case l0:
		s.win = 1
	default:
		s.win = 0
	}
}

// newToken mints a token object of card c owned by p. While the object
// table has room it appends; once it is full it reuses the lowest id of a
// token or copy that has ceased to exist (CR 111.7, 704.5d) and that nothing
// names any more (freeTokenObj, zone_objreuse.go).
func (s *State) newToken(c CardID, p uint8) Obj {
	if int(s.nobj) < MaxObj {
		o := s.nobj
		s.nobj++
		s.objs[o] = object{card: c, chosen: 255, of: ofToken, slot: NoSlot, acts: p << objOwnerShift}
		s.mintBirth(o)
		s.touch(o)
		return o
	}
	o := s.freeTokenObj()
	if o == NoObj {
		// every caller checks nearCapacity (objTableFull) first
		panic("kernel: object table full")
	}
	s.reuseObj(o)
	s.objs[o] = object{card: c, chosen: 255, of: ofToken, slot: NoSlot, acts: p << objOwnerShift, ver: s.objs[o].ver + 1}
	s.mintBirth(o)
	s.touch(o)
	return o
}

// objReferenced reports whether a stack entry, pending trigger or any
// longer-lived record still names o (its object index must not be reused
// yet; heldReferenced lists the records beyond the stack).
func (s *State) objReferenced(o Obj) bool {
	for i := 0; i < int(s.sp); i++ {
		e := &s.stack[i]
		if e.obj == o || e.trigObj == o || (e.li != 0 && s.lk(e.li).obj == o) {
			return true // the LKI of a sacrificed cost object (ConditionDefined$ Sacrificed)
		}
	}
	for i := 0; i < int(s.npend); i++ {
		if s.pend[i].obj == o || s.pend[i].trigObj == o {
			return true
		}
	}
	if s.res.active && (s.res.e.obj == o || s.res.e.trigObj == o || (s.res.e.li != 0 && s.lk(s.res.e.li).obj == o)) {
		return true
	}
	if s.g.ndp != 0 && s.dprogReferenced(o) {
		return true // a delayed program's source (trig_delayedspell.go)
	}
	return s.enteredReferenced(o) || s.heldReferenced(o) || s.trigSAReferenced(o)
}

// enter puts o onto the battlefield under ctrl's control and fires ETB
// triggers. o must already be out of its previous zone; from is that zone
// (kop.ZoneNone when the caller does not know it), recorded for
// Count$ThisTurnEntered_from_.
func (s *State) enter(k *prep, o Obj, ctrl uint8, tapped bool, from kop.Zone) Slot {
	n0 := s.g.nask
	sl := s.enterNF(k, o, ctrl, tapped, from, 0)
	if from == kop.ZoneGraveyard {
		s.fireLeavesGraveyardSelf(k, sl, o) // trig_leftgraveyard.go
	}
	host := NoSlot
	if s.g.entHost != 0 {
		host = s.attachEntering(k, sl) // zone_handmoveaura.go
	}
	// k.anyOffGrant: the granted-offspring copy trigger is a granted walk, not a
	// subscription (gorge's checkGrantedOffspringTriggers runs on the MoveZone
	// visit whatever the battlefield's printed ETB listeners), so a board with
	// no ETB listener still fires the event for its queueOffspringGrant
	// (kw_offspring.go).
	if s.anyETB(k) || k.anyOffGrant {
		if !(s.g.pre.ordMid && s.g.pre.obj == o) && !s.deferETBToEntryCounters(k, sl, n0) && !s.deferETBToElection(k, sl, n0) { // a copy waiting on gorge's second order ask fires them once applied (repl_entryclone.go); an as-enters counter pick or Devour (ctr_choice.go), or a pay-life or reveal election (repl_electionetb.go), once answered
			s.fireObj(k, kop.TrigETB, sl, o, ctrl, 0)
		}
	}
	s.attachedEntered(k, sl, host)
	if k.anyRoom && from == kop.ZoneStack {
		s.roomEntryUnlock(k, sl, o) // the cast door's UnlockDoor (face_rooms.go)
	}
	s.storyGrant(k) // CR 702.195a: the emit-tail grant, after the entry's triggers (kw_storied.go)
	return sl
}

// enterNF is enter without the enters check (an entrant of a batch holds
// it: entBatch).
func (s *State) enterNF(k *prep, o Obj, ctrl uint8, tapped bool, from kop.Zone, face uint8) Slot {
	free := s.occ.not()
	if k.phasing {
		free = s.freeSlots() // a phased-out permanent keeps its slot (kw_phasing.go)
	}
	if !free.any() {
		panic("kernel: battlefield full")
	}
	sl := free.first()
	// CR 614.12: while this object's entry counters are placed, its own
	// general AddCounter replacement does not apply to them (gorge
	// ownEntryCounterExcluded). The marker spans the whole fold: the printed
	// counters below and enterGen's entry window, own/foreign bodies and
	// effect-borne counters.
	savedEntrySelf := s.g.entrySelf
	s.g.entrySelf = uint8(sl) + 1
	s.touch(o)
	ob := &s.objs[o]
	ob.zone = kop.ZoneBattlefield
	ob.slot = sl
	ob.ver++
	if k.gen != nil && k.gen.anySrcMem {
		s.impEnter(o) // zone_imprint.go: gorge clears the kept Imprinted list at the next entry
	}
	s.g.dmgTurn.clr(o) // entering is a new object (CR 400.7); gorge clears WasDealtDamageThisTurn here, phases keep it (kw_phasing.go phaseIn)
	if k.gen != nil && from != kop.ZoneStack && k.t.Cards[ob.card].Face == 0 {
		// CR 400.7: a new object forgets what its former existence remembered
		// (gorge's entry fold clears o.Remembered; a spell's own cast-time
		// writes and a back face's transformed entry keep theirs): Ghost
		// Council's second activation after a return finds nothing remembered
		s.mObjClr(k, mechRem, o)
		s.mObjClr(k, mechRemFaceDown, o) // a new object was never sacrificed face down (value_remfacedown.go)
	}
	if k.anyRoom {
		s.roomEnter(k, o, from) // a Room's doors as it enters (face_rooms.go)
	}
	if k.anyDayNight && face == 0 && s.g.dayNight&3 == dnNight {
		s.dnEnter(k, o) // CR 702.145b (kw_daynight.go)
	}
	pc := &k.cards[ob.card]
	if s.nkwx != 0 {
		s.dropKwRepX(sl)
	}
	if s.nptx != 0 {
		s.dropPtX(sl)
	}
	s.ts++
	fl := pfSick
	if sl >= s.permHi {
		s.permHi = sl + 1
	}
	s.perms[sl] = perm{obj: o, card: ob.card, ctrl: ctrl, flags: fl, attached: NoSlot, blocking: NoSlot, ts: s.ts}
	s.lstamp[sl] = s.ts // the layer timestamp starts at the entry (static_attachtimestamp.go)
	p := &s.perms[sl]
	if face != 0 {
		// CR 708.2: a 2/2 colourless creature with no name or abilities.
		// The type rides on ovGenTy (typesAt) and the walk derives the
		// rest (ovr.walk), so no hot accessor tests face-down
		// (face_facedown.go)
		p.gty = kop.TCreature | gtyFaceDown
		p.ovr.flags |= ovGenTy
		p.ovr.walk = walkOn
	}
	if face == 0 {
		if tapped || pc.enterTap {
			p.flags |= pfTapped
		}
		if pc.enterCtr != 0 && !(k.gen != nil && k.gen.anyEntryMerge) { // anyEntryMerge: enterGen's window places it (ctr_entryperkind.go)
			s.placeEntryCounters(k, sl, int(pc.enterCK), int(pc.enterCtr), p.ctrl)
		}
		if pc.sagaN != 0 && !readAheadCard(&k.t.Cards[ob.card]) { // kw_readahead.go: its ask's answer is the entry's lore count
			// CR 702.151a: a Saga enters with a lore counter (gorge
			// events.EntryCounterGrants), placed through the counter
			// replacements; the CounterAddedOnce loop below fires the chapters
			s.placeCounters(k, sl, int(kop.CtrLore), 1, p.ctrl, ctrPutBy)
		}
		if pc.types&(kop.TPlaneswalker|kop.TBattle) != 0 {
			if pc.types&kop.TPlaneswalker != 0 {
				s.placeCounters(k, sl, int(kop.CtrLoyalty), int(k.t.Cards[ob.card].Loyalty), p.ctrl, ctrPutBy)
			}
			if pc.types&kop.TBattle != 0 {
				s.enterDefense(k, sl, ob.card) // CR 310.4 (face_battle.go)
			}
		}
	}
	s.occ.set(sl)
	s.ctrlM[ctrl].set(sl)
	if face == 0 {
		s.subscribe(sl, pc, true)
	}
	if k.gen != nil {
		s.enterGen(k, sl, o, from, face)
		if k.gen.anyBattle && face == 0 && pc.types&kop.TBattle != 0 {
			s.enterBattle(k, sl, ctrl) // after enterGen resets perm.chosen
		}
	}
	if face == 0 && k.anyCtrAdded {
		s.ctrNoteEnter(k, sl) // ctr_addedthisturn.go
	}
	if face == 0 && k.gen != nil && s.evLive(kop.TrigCounterAddedOnce) {
		// the counters it entered with were put on it: gorge's entry
		// counter notice follows the zone change event, but its triggers
		// are queued before the enters triggers (Exemplar of Light before
		// Dazzling Angel, the pair 13397)
		// No batch marker: gorge's entry-counter notices are per-grant
		// CounterChange events with no action bracket, so each kind's notice
		// is its own CounterAddedAll event (trig_counteraddedall.go).
		var held ctrHeld
		for _, c := range held[:p.heldKinds(s, &held)] {
			if n := p.ctrN(s, int(c)); n > 0 && s.occ.has(sl) && kop.IsCounterKind(int(c)) {
				s.g.lastCK = kop.CounterKind(c)
				s.g.ctrEntry = true
				s.fireObj(k, kop.TrigCounterAddedOnce, sl, o, ctrl, int16(n))
				s.g.ctrEntry = false
			}
		}
	}
	if k.engAsc { // engines || ascend: the one entry-hook test (a table with neither pays one byte load); the storied grant runs after the entry's triggers (storyGrant, kw_storied.go)
		if k.engines {
			s.speedStart(k, SpeedCntStartEntry) // kw_speed.go
		}
		if k.ascend {
			s.blessScan(k) // CR 702.131b (kw_ascend.go)
		}
	}
	s.g.entrySelf = savedEntrySelf
	return sl
}

// joined stamps p as the newest permanent of its controller's
// battlefield: gorge appends a permanent to its new controller's
// battlefield list on a control change, as on entering. perm.ts is that
// list's order (FeatBattlefield, the payment planner's units, the damage
// division's attackers). The layer timestamp (State.lstamp) keeps its
// value: a control change gives no new CR 613.7 timestamp (CR 613.7d;
// gorge changes Controller only, never Timestamp or LayerStamp).
func (s *State) joined(p *perm) {
	s.ts++
	p.ts = s.ts
}

func (s *State) subscribe(sl Slot, pc *pcard, on bool) {
	s.subscribeAbilities(sl, pc, on)
	if pc.types&kop.TLegendary != 0 {
		if on {
			s.legM.set(sl)
		} else {
			s.legM.clr(sl)
		}
	}
}

// subscribeAbilities is subscribe's ability half: the trigger events, the
// static and the grant masks, without the legendary bit a card's types set
// (a merged permanent's under card adds abilities only, kw_mutateunion.go).
func (s *State) subscribeAbilities(sl Slot, pc *pcard, on bool) {
	m := pc.trigMask
	for m != 0 {
		ev := bits.TrailingZeros32(m)
		m &= m - 1
		if on {
			s.subs[ev].set(sl)
		} else {
			s.subs[ev].clr(sl)
		}
	}
	if pc.hasStat {
		if on {
			s.statM.set(sl)
		} else {
			s.statM.clr(sl)
		}
	}
	if pc.grantStat {
		if on {
			s.grantM.set(sl)
		} else {
			s.grantM.clr(sl)
		}
	}
}

// leave takes the permanent at sl off the battlefield to zone z (owner's),
// firing leaves/dies triggers first (look-back: the permanent still sees
// itself). dies reports a creature going to the graveyard.
func (s *State) leave(k *prep, sl Slot, z kop.Zone, bottom bool) {
	if z == kop.ZoneGraveyard {
		z = s.dieZone(k, sl) // Fiery Annihilation / a dies-to-exile replacement
	} else if k.gen != nil && k.gen.uses.has(useExileOnLeaveOverride) {
		z = s.overrideLeaveZone(k, sl, z) // an Animate Replacements$ record exiles a bounce too (repl_counters.go)
	}
	if s.cmdZoneReplace(k, s.perms[sl].obj, &z, &bottom) {
		s.exileRiderReset(k, sl) // the exile it chose did not happen (repl_exilerider.go)
		return                   // a CR 903.9b commander move parked before it happens
	}
	if s.res.active && k.gen != nil {
		s.snapResTarget(s.perms[sl].obj) // CR 608.2h: a moved target's LKI (zone_lki.go)
	}
	if s.g.nchPick != 0 || coldCharmPick.count(s.cold.layout) != 0 {
		s.charmPickLeft(sl, s.perms[sl].obj) // modal_charmpick.go: leaving empties the source's pick log (CR 400.7)
	}
	s.fireLeave(k, sl, z)
	if k.gen != nil && k.gen.anyContract {
		s.contractSourceLeft(s.perms[sl].obj) // a Duration$ Permanent Effect ends with its source (ctr_losscopy.go)
	}
	s.removePerm(k, sl, z, bottom)
}

func (s *State) fireLeave(k *prep, sl Slot, z kop.Zone) {
	s.stallBatchLeave(k, sl, z)
	if k.gen != nil && k.gen.anyUnearth && z != kop.ZoneExile {
		z = s.unearthZone(sl, z) // cast_altfree.go
	}
	if k.gen != nil && k.gen.anyUnearth && z != kop.ZoneExile {
		z = s.leaveExileZone(sl, z) // zone_leaveexile.go
	}
	p := &s.perms[sl]
	n0 := s.npend
	merged := false
	if k.gen != nil && z == kop.ZoneGraveyard && !s.genLost(k, sl) {
		z = s.graveRedirect(k, p.card, z, kop.ZoneBattlefield) // Progenitus does not die, while it has that ability
	}
	if z == kop.ZoneGraveyard {
		cr := s.isCreature(k, sl)
		if k.gen != nil && cr {
			s.g.died++
		}
		if cr && diesLeavesMerged(k) {
			merged = true // the Leaves walk below covers the Dies lines (trig_diesleaves.go)
			s.fireDiesLeaves(k, sl, p.obj, p.ctrl, czAmt(k, z))
		} else if (cr || k.gen != nil && k.gen.anyDiesNC) && (s.evLive(kop.TrigDies) || k.gen != nil && k.gen.embObjEv&(1<<kop.TrigDies) != 0) {
			s.fireObj(k, kop.TrigDies, sl, p.obj, p.ctrl, 0)
		}
		if k.gen != nil && k.gen.graveDies && cr {
			s.fireGraveDies(k, sl)
		}
	}
	if !merged && (s.evLive(kop.TrigLeaves) || k.gen != nil && k.gen.embObjEv&(1<<kop.TrigLeaves) != 0) {
		if k.gen != nil && (k.gen.anyBatch || k.gen.anyPanharm) {
			s.fireLeavesBatched(k, sl, z) // also latches a death for panharmDies
		} else {
			s.fireObj(k, kop.TrigLeaves, sl, p.obj, p.ctrl, czAmt(k, z))
		}
	}
	if k.gen != nil && k.gen.anyUnattach {
		// the attachment's own departure is its unattach (CR 701.3d, gorge
		// CR 603.10a look-back walk's Mode$ Unattached arm): a permanent
		// that leaves the battlefield ATTACHED fires it, RefTriggerObj the
		// bearer. An unattached one fires nothing (no bearer, and a stale
		// one whose detach an earlier departure already fired)
		if h := p.attached; h != NoSlot {
			s.fireUnattached(k, sl, h)
		}
	}
	if s.evLive(kop.TrigSacrificed) {
		s.sacLeaveOrder(k, p.obj, n0) // one walk over a sacrifice's triggers (trig_sacqueueorder.go)
	}
	if k.gen != nil && k.gen.anyEarthbend && (z == kop.ZoneGraveyard || z == kop.ZoneExile) {
		s.earthbendLeft(k, p.obj) // the earthbend return trigger queues after the dies/leaves triggers
	}
	if k.gen != nil && k.gen.anyLeaveRet && z == kop.ZoneGraveyard {
		s.leaveGraveFired(p.obj) // trig_leavereturn.go
	}
	if k.gen != nil && k.gen.anyBlitz() {
		s.blitzLeft(p.obj, z) // kw_blitz.go: the dies-draw record is consumed by any departure
	}
	if k.gen != nil && k.gen.anyDelayDies && z == kop.ZoneGraveyard && s.g.ndp != 0 {
		s.fireDiesProgs(p.obj, p.ctrl) // trig_delayeddies.go: after the dies/leaves triggers
	}
	// This member's leave has fired. A simultaneous departure fires every
	// member's leave before any removePerm (leaveAll's batch and non-batch
	// arms, the SBA casualty batch, the legend/Saga batch, flushSac,
	// leaveTogether), so the source stays subscribed for the later members'
	// moves; the mark lets objEventMatch drop its FromAnyGrave half there
	// (CR 603.6c, 603.10). The member's own move is exempt (the mark is set
	// after it). removePerm clears the mark as that member's removal begins;
	// a removal fires no FromAnyGrave Dies event, so the marks still up on
	// the later members are not read.
	p.flags |= pfBatchGone
}

func (s *State) removePerm(k *prep, sl Slot, z kop.Zone, bottom bool) {
	rider := s.exileRiderTake(k, sl, z) // the dies-to-exile rider to run after the move (repl_exilerider.go)
	if k.gen != nil && k.gen.anyUnearth && z != kop.ZoneExile {
		z = s.unearthZone(sl, z) // cast_altfree.go
	}
	if k.gen != nil && k.gen.anyUnearth && z != kop.ZoneExile {
		z = s.leaveExileZone(sl, z) // zone_leaveexile.go
	}
	s.fireToGraveDies(k, sl, z) // the split's Dies half, before the move mutates the card (trig_tograve.go)
	p := &s.perms[sl]
	p.flags &^= pfBatchGone // the departure is over for this member (fireLeave)
	o := p.obj
	// the layer stamp a graveyard static keeps from here (static_gystamp.go)
	s.gyStampSet(o, s.lstamp[sl])
	s.leftCopyDepart(k, p, o)       // gorge LeftCopyFace (apply_zone.go's Move, CR 400.7)
	s.mSlClr(k, mechTappedTurn, sl) // the permanent leaves: its tapped-this-turn mark ends (filter_permmarks.go)
	// a permanent that lost its abilities has no "from anywhere" line (CR 613.1f)
	s.g.graveKept = k.gen != nil && k.gen.anyRepl&rbGraveLib != 0 && s.genLost(k, sl)
	// CR 603.10a: the departure-time creature status, read before the
	// permanent is cleared. Every departure records it (not only a death).
	wasCreature := s.g.enteredOn && s.isCreature(k, sl)
	leftCounters := s.leftCounteredAt(k, sl)
	leftCtrl := p.ctrl
	if k.gen != nil && (s.sp|s.npend != 0 || s.res.active) {
		s.settleFollowed(k, o)
	}
	if s.sp|s.npend != 0 || s.res.active || s.buildLive() || s.delaySpellRefs(o) {
		s.settleSrcKw(k, sl, o)
		s.snapSrcDepart(o) // CR 608.2h: its abilities read it as it last existed here (zone_lkisource.go)
	}
	s.touch(o)
	if s.g.nul != 0 {
		s.untapLockLeft(o) // the lock ends with its target (act_untaplock.go)
	}
	if s.pnxLive() {
		s.prevAllLeft(o) // an unbounded prevent-all shield ends with its recipient (repl_prevnext.go)
	}
	if p.flags&pfSick != 0 {
		s.objs[o].of |= ofSickLeft
	} else {
		s.objs[o].of &^= ofSickLeft
	}
	s.g.lingerM.clr(sl)
	s.g.declM.clr(sl)
	if k.gen != nil && k.gen.anyRedir {
		s.redirDrop(o) // a redirect ends with its host or recipient (repl_dmgredirect.go)
	}
	s.setOnceBits(k, sl, 0)        // CR 400.7: the activate-only-once marks end with the permanent
	s.objs[o].acts &^= objActsMask // CR 400.7: the count ends with the permanent
	if s.grantActOn() {
		s.dropGrantActs(o) // act_grantledger.go
	}
	if s.g.netAny() {
		s.netDrop(o)      // the lock ends when the permanent leaves (act_lockpermanent.go)
		s.pgDropTarget(o) // so do the Panharmonicon grants it was given (act_grantpanharm.go)
		s.pgDropHost(o)   // and the ones it hosted (CR 603.10a reads them on the look-back board above)
	}
	if k.gen != nil && k.gen.anyMonstrosity {
		s.mSlClr(k, mechMonstrous, sl) // act_monstrosity.go
	}
	s.mSlClr(k, mechRenowned, sl) // act_renown.go; a no-op without the mask
	if goadOn(k) {
		s.goadLeave(k, sl) // act_goad.go
	}
	if k.gen != nil && k.gen.anySrcMark {
		s.srcMarkLeave(sl) // filter_combatwords.go
	}
	if k.gen != nil && k.gen.anyWhileHost {
		s.hostLeft(k, o) // filter_combatwords.go
	}
	if p.gty&gtyFaceDown != 0 {
		s.clearFaceDown(k, sl) // CR 708.9: leaving reveals the card (face_facedown.go)
	}
	s.subscribe(sl, &k.cards[p.card], false)
	s.pileUnsubscribe(k, sl) // kw_mutateunion.go: the under cards' abilities leave with the pile
	if p.ovr.flags&ovCopy != 0 {
		s.subscribe(sl, &k.cards[p.ovr.copyOf], false) // the copied card's statics and triggers too (tables): whatever made the copy (a clone op, an as-enters clone, an Aegis)
	}
	if p.attached != NoSlot {
		s.recordAttLKI(o, p.attached)
	}
	// freeze the last bearer into the departed perm's
	// own record (gorge LastBearer / CR 608.2h). While the Aura was still on
	// the battlefield the host was parked in perm.bord by lingerPut.
	host := NoObj
	if p.attached != NoSlot {
		host = s.perms[p.attached].obj
	} else if p.flags&pfLastBear != 0 {
		host = Obj(p.bord)
	}
	if host != NoObj {
		p.chosen = objWord(host)
		p.flags |= pfLastBear
		s.recordLastBearLKI(o, host)
	} else {
		// It left attached to nothing: an earlier departure's bearer is stale
		// (gorge LastBearer = 0, engine/events/apply_zone.go:1325-1327).
		s.dropAttLKI(o)
	}
	s.occ.clr(sl)
	if s.duel() {
		s.ctrlM[0].clr(sl)
		s.ctrlM[1].clr(sl)
	} else {
		for q := range s.ctrlM {
			s.ctrlM[q].clr(sl)
		}
	}
	if k.phasing {
		s.phasedHostLeft(k, sl, o) // its phased-out attachments (kw_phasing.go)
	}
	// unattach whatever was attached to it; an Aura is then put into the
	// graveyard by SBA, Equipment stays unattached.
	if p.flags&pfAttacking != 0 {
		s.nAttackers--
	}
	m := s.occ
	for m.any() {
		q := m.first()
		m = m.rest()
		qp := &s.perms[q]
		if qp.attached == sl {
			// The bearer left: gorge's pending arm publishes the detach at
			// the next SBA checkpoint with the bearer already gone (the
			// body is a no-op, the trigger still goes on the stack).
			// unattachedFires holds it to the arms gorge publishes: a
			// bestowed card's and an Equipment's; an Aura takes its CR
			// 704.5m graveyard arm, no Unattached.
			//
			// A token bearer is no exception: it has ceased to exist by
			// that checkpoint (CR 111.7), but it WAS a battlefield
			// permanent when the detach was queued, so gorge's ceased-copy
			// read (the ZCeased retry in trigmatch/unattached.go) still
			// matches ValidObject$ Permanent and the trigger goes on the
			// stack even though the sacrifice finds nothing (CR 701.3b,
			// 400.7). The token's own Dies trigger is unaffected
			// (CR 700.4).
			if s.detachBearerFires(k, sl, q) {
				s.fireUnattached(k, q, sl)
			}
			qp.attached = NoSlot
			s.touchSl(q)
			if s.g.on {
				s.lingerPut(q, o)
			}
		}
		// the attacker left: the blocker stays blocking (CR 506.4) but blocks nothing
		s.forgetBlocked(q, sl)
	}
	if p.flags&pfBlocking != 0 {
		s.releaseBlocked(sl)
	}
	if p.ck[ctrSlots-1] != 0 {
		s.ctrOverRelease(o)
	}
	s.stackSrcChosenLKI(k, p, o) // act_choosetype.go
	ob := &s.objs[o]
	ob.slot = NoSlot
	ob.zone = kop.ZoneNone
	ob.chosen = 255 // gorge clears Object.ChosenType when the permanent leaves the battlefield
	if k.gen != nil {
		s.stashClr(k, o) // a land played from exile loses its stash counter as it leaves (a new object, CR 400.7)
	}
	s.meldLeaveOnLeave(k, o, z, bottom, wasCreature)  // face_meld.go: a melded permanent's partner goes with it
	s.mergeLeaveOnLeave(k, o, z, bottom, wasCreature) // kw_mutate.go: a merged permanent's pile splits
	s.placeFromK(k, o, z, bottom, kop.ZoneBattlefield, wasCreature, leftCounters)
	s.g.graveKept = false
	if p.cseen&cseenSacNext != 0 {
		if s.g.enteredOn {
			s.noteSacrificedEntry(o) // this departure is a sacrifice (value_sacrificedthisturn.go)
		}
		p.cseen &^= cseenSacNext
	}
	if s.g.enteredOn {
		s.noteLeftController(o, leftCtrl)
	}
	if s.osAnyOf(osMExw) {
		s.exwSourceLeft(o) // refresh the links this source exiled
	}
	if k.gen != nil {
		s.leaveGen(k, sl, o)
		if k.anyStateCtr {
			// gorge's walk at this move event re-checks the CR 603.8 state
			// triggers against the live board here (trig_statectr.go): inside
			// a departure batch the until-leaves returns are still held, so a
			// condition that only the intermediate board meets (Last Laugh
			// "when there are no creatures" between the last casualty's move
			// and the batch-close return) fires now, as gorge's walk did
			// (mbc state_trigger_momentary_batch). Outside a batch leaveGen
			// has already run the return, as gorge's sweep runs before the
			// leave event's triggers are matched. Before ctrlExpireAfterLeave:
			// gorge's expireControl runs after the leave event, so the walk
			// read the pre-expire control state.
			s.stateCtrRefire(k)
		}
		s.ctrlExpireAfterLeave(k)
	}
	if rider.src != 0 {
		s.exileRiderRun(k, rider, o)
	}
}

// ctrlExpireAfterLeave: gorge's expireControl runs after the leave event, so a
// steal that lasts while its source stays ends before anything the source does
// next (an Essence Flux return) sees the stolen permanent.
func (s *State) ctrlExpireAfterLeave(k *prep) {
	if k.gen.ctrlSBA && s.g.nfx != 0 {
		// A permanent that went back to its controller changes the affected
		// set of every controller-keyed read cached in perm.gty (the Ring
		// emblem's Legendary on a bearer whose designation just ended, CR
		// 701.54b), so the types refresh like ctrlSBA's (gorge reads them live).
		var start [MaxPerm]uint8
		for m := s.occ; m.any(); m = m.rest() {
			start[m.first()] = s.perms[m.first()].ctrl
		}
		s.ctrlExpire(k, false)
		if s.ctrlMoved(&start) {
			s.refreshTy(k)
		}
	}
}

// --- triggers ---

// fireObj enqueues every subscribed trigger of event ev whose filter the
// object at slot evSl (object evObj, controlled by evCtrl) matches.
func (s *State) fireObj(k *prep, ev kop.TrigEvent, evSl Slot, evObj Obj, evCtrl uint8, amt int16) {
	if k.gen != nil {
		s.fireObjGen(k, ev, evSl, evObj, evCtrl, amt)
	} else {
		s.fireObjPlain(k, ev, evSl, evObj, evCtrl, amt)
	}
	if ev == kop.TrigCounterAddedOnce {
		// Mode$ CounterAddedAll is the batch watcher over the same
		// placement (trig_counteraddedall.go): every counter site fires
		// TrigCounterAddedOnce, so one hook here reaches them all.
		s.ctrAllNote(k, evSl, evObj, evCtrl, amt)
	}
}

// fireObjPlain is fireObj's hand-built-table walk (no generated table).
func (s *State) fireObjPlain(k *prep, ev kop.TrigEvent, evSl Slot, evObj Obj, evCtrl uint8, amt int16) {
	var ord [MaxPerm]Slot
	n := s.listenerOrder(s.subs[ev].and(s.occ), &ord)
	for _, ls := range ord[:n] {
		lp := &s.perms[ls]
		if lp.ovr.flags&(ovLoseAll|ovLoseAllEOT) != 0 {
			continue
		}
		cd := &k.t.Cards[s.cardAt(ls)]
		for i := range cd.Abilities {
			a := &cd.Abilities[i]
			if a.Kind != kop.AbTriggered || a.Trig.Event != ev {
				continue
			}
			if ev == kop.TrigDies && a.Trig.Flags2&kop.Tf2ToGraveHalf != 0 {
				continue // fires from the removal point (fireToGraveDies, CR 603.6c)
			}
			if a.Trig.Flags&kop.TfSelf != 0 {
				if ls != evSl {
					continue
				}
			} else if evSl != NoSlot && !s.matchPerm(k, a.Trig.Filter, evSl, lp.ctrl, ls) {
				continue
			}
			s.enqueue(lp.obj, s.objs[lp.obj].ver, s.cardAt(ls), uint8(i), lp.ctrl, evObj, evCtrl, amt)
		}
	}
}

// firePlayer enqueues triggers of a player event (life gained, drew, ...).
func (s *State) firePlayer(k *prep, ev kop.TrigEvent, who uint8, amt int16) {
	if k.gen != nil {
		s.firePlayerGen(k, ev, who, amt)
		return
	}
	var ord [MaxPerm]Slot
	n := s.listenerOrder(s.subs[ev].and(s.occ), &ord)
	for _, ls := range ord[:n] {
		lp := &s.perms[ls]
		if lp.ovr.flags&(ovLoseAll|ovLoseAllEOT) != 0 {
			continue
		}
		cd := &k.t.Cards[s.cardAt(ls)]
		for i := range cd.Abilities {
			a := &cd.Abilities[i]
			if a.Kind != kop.AbTriggered || a.Trig.Event != ev {
				continue
			}
			if !whoseOK(a.Trig.Whose, lp.ctrl, who) && !(ev == kop.TrigDrawn && a.Trig.Whose == kop.WhoseEnchanted && s.defEnchanted(k, trigListener{sl: ls}, who)) {
				continue // the draw Curses' owner scope reads the listener's attachment; every other slot-read Whose fails closed
			}
			if ev == kop.TrigDrawn && a.Trig.Flags6&kop.Tf6DrawerNotActive != 0 && who == s.active {
				continue // Card.OwnedBy Opponent.NonActive: the drawer is the active player (Tataru Taru)
			}
			if a.Trig.Flags&kop.TfSecondDraw != 0 && !s.nthDrawOK(&a.Trig, who) {
				continue
			}
			if ev == kop.TrigLifeLost && a.Trig.Flags4&kop.Tf4CauseSpellAb != 0 && !s.lifeCauseSpellOK(lp.ctrl, &a.Trig) {
				continue
			}
			if ev == kop.TrigLifeLost && (a.Trig.Whose == kop.WhoseActive || a.Trig.Whose == kop.WhoseOppActive) && who != s.active {
				continue // the life-losing player is not the active player
			}
			if ev == kop.TrigDrawn && !drawStepGateOK(&a.Trig, s.drawStepFirst(who)) {
				continue
			}
			s.enqueue(lp.obj, s.objs[lp.obj].ver, s.cardAt(ls), uint8(i), lp.ctrl, NoObj, who, amt)
		}
	}
}

func whoseOK(w kop.Whose, ctrl, who uint8) bool {
	switch w {
	case kop.WhoseYou:
		return who == ctrl
	case kop.WhoseOpp, kop.WhoseOppActive:
		return who != ctrl
	case kop.WhoseEnchCtrl, kop.WhoseChosen, kop.WhoseEnchanted, kop.WhoseMonarch, kop.WhoseEnchantedOpp:
		return false // read with the listener's slot (enchCtrlIs, chosenIs, defEnchanted); elsewhere it fails closed
	}
	return true
}

func (s *State) fireDrawn(p uint8) { s.firePlayer(s.k(), kop.TrigDrawn, p, 1) }

func (s *State) enqueue(o Obj, ver uint8, c CardID, ab, ctrl uint8, tobj Obj, tpl uint8, amt int16) {
	if int(s.npend) >= MaxPending {
		if s.g.on {
			s.capFull(StallPending) // a generated table stalls at its next step (stepGen)
			return
		}
		panic("kernel: pending trigger queue full")
	}
	s.pend[s.npend] = pendingTrig{obj: o, srcVer: ver, card: c, ab: ab, ctrl: ctrl, trigObj: tobj, trigPl: tpl, trigAmt: amt}
	s.npend++
}

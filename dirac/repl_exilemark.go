package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// ExtExileExMark: a Pump's or Fight's
// ReplaceDyingDefined$ Targeted. gorge registerReplaceDying (effects/
// damage.go) registers one until-end-of-turn Moved replacement over the
// targeted objects: Battlefield to Graveyard becomes exile (CR 614.1a,
// 614.9). The kernel's per-slot mechExileEx mark and its exMarkRec are that
// replacement.

// DebugExileExMarkOff is the mutation switch of TestExileexmarkMutation:
// the op does nothing, so the marked creature dies to the graveyard.
var DebugExileExMarkOff bool

// exileExMark is ExtExileExMark for the one object in Obj (the interpreter
// runs it once per object of a multi-object target slot).
func (s *State) exileExMark(k *prep, in *kop.Instr) {
	if DebugExileExMarkOff {
		return
	}
	sl := s.objRef(k, in.Obj)
	if sl == NoSlot {
		return
	}
	if in.C != 0 {
		// a Fight: gorge fightPairs keeps the pair only while both members
		// are creatures on the battlefield, else registerReplaceDying gets
		// nothing (a fighter that left, a target that stopped being one)
		f := s.objRef(k, kop.Ref(in.C))
		if f == NoSlot || !s.isCreature(k, f) || !s.isCreature(k, sl) {
			return
		}
	}
	s.markExileEx(k, sl)
}

// exMarkRec is one exile-instead-of-dying effect on slot sl, made by src. Its
// two-byte fields come first, so a record takes eight bytes at either object
// width (ten with sl leading).
type exMarkRec struct {
	ts   uint16 // a player hexproof record: its timestamp (a later loss of abilities takes the permanent grant)
	src  Obj
	sl   Slot
	live bool
	pl   uint8         // a scope record (sl slotExScope and the slotEx* sentinels) only: the controller of the effect (repl_turnrepl.go)
	col  kop.ColorMask // a player hexproof record: the colours it is from, 0 for plain hexproof
}

// maxExMarks is how many such effects one turn can hold; more stall by name.
const maxExMarks = 6

// coldExMark is the turn's exile-instead effects.
var coldExMark = newCold[exMarkRec]("exMark", func(g *genPrep) int {
	if g.ix[mechExileEx] != arenaNone || g.anyTurnScope {
		return maxExMarks
	}
	return 0
}).view(func(c *coldArrays) *[]exMarkRec { return &c.exMark })

func (s *State) exMarkCount(sl Slot) int {
	n := 0
	for i := range s.cold.exMark {
		if r := &s.cold.exMark[i]; r.live && r.sl == sl {
			n++
		}
	}
	return n
}

// A move to a graveyard that two or more exile-instead replacements compete
// for is parked (CR 616.1): gorge leaves the object where it is, finishes what
// it was doing and asks its controller which applies. All of them exile, so the
// answer only settles the ask; the move then runs with nothing left to order.
// A replacement sending the card elsewhere (graveLib) changes what the answer
// means, and stays a stall in dieZone and exileAnyDest.
type parkKind uint8

const (
	parkNone     parkKind = iota
	parkSBA               // a state-based pass's casualty
	parkDiscard           // discardObj
	parkCycle             // cycleDiscard
	parkLeave             // leave
	parkFinish            // finishResolve; x is its fizzled argument
	parkAnswered          // asked: its move no longer competes
	parkMass              // a mass move in a resolution, one at a time: what an earlier move took away no longer competes for it
	parkMill              // a milled card, off the library's top when asked; x bit 0 is RememberMilled$, bit 1 Imprint$
	parkRest              // a surveil or look rest card already off the library, moved one at a time; x is 1 for RememberMoved$
	parkDread             // a manifest dread window's other card, still on the library list; its marker fired before the ask
	parkPile              // a two-pile split's graveyard-bound card, still on the library list, moved one at a time (act_twopiles.go)
)

// parkedMove is one parked move, oldest first in s.cold.parked; x is a cycled
// ability's paid X, and src the sources competing when it parked: the ask offers
// them even if one has left since, as a casualty of the same state-based pass
// has. A resolution waits with its moves, and goes on after the last answer.
type parkedMove struct {
	obj  Obj
	kind parkKind
	x    uint8
	src  [maxParkSrc]Obj
	// fl holds the count of src in its low nibble and the flags parkLater and
	// parkNext above it, one byte to a record
	fl uint8
}

// nsrc is the number of sources src holds.
func (r *parkedMove) nsrc() int { return int(r.fl & parkNsrcMask) }

// setNsrc records n (at most maxParkSrc) sources, keeping the flags.
func (r *parkedMove) setNsrc(n int) { r.fl = r.fl&^parkNsrcMask | uint8(n) }

const (
	parkNsrcMask uint8 = 15 // fl's source count

	// parkLater: a state-based batch's answer came before this move's ask
	parkLater uint8 = 16
	// parkNext: a state-based pass parked this move while an earlier pass's asks
	// were still to come, so gorge's check unattaches before it asks for this one
	parkNext uint8 = 32
	// parkChain: a parkSBA move parked beside a pre-sweep casualty (a creature,
	// walker or other non-Aura move) of its pass, so gorge's sbaChain still
	// stands at its ask though those casualties have been answered. It shares
	// parkSacd's bit, which only parkMass moves use.
	parkChain uint8 = 64
	// parkSacd: a parkMass move is a sacrifice, emitted with its move (repl_sacbatch.go)
	parkSacd uint8 = 64
	// parkBatchEnd: the last parkMass move of a sacrifice batch (with parkSacd),
	// which closes the batch kept open across the asks to the latch held in x
	parkBatchEnd uint8 = 128
	// parkRemember: a destroy-all with RememberDestroyed$ parked this victim on a
	// CR 616.1 ask; it joins the remembered set when its move reaches the
	// graveyard (act_remember.go, runParkedMass). A destroyed victim is never
	// parkSacd, so it shares parkBatchEnd's bit: fl's byte is full.
	parkRemember uint8 = 128
)

// manaSacParks reports whether a source sacrificed for mana now can wait for its
// order ask, with the payment going on after the answer: the build's mana step, or
// a resolution's planned payment of a mana cost.
func (s *State) manaSacParks() bool {
	if s.res.active {
		return s.res.ask == raGenPay && s.g.pickZ == kop.PayMana && s.g.pickF&(pfWard|pfModes) == 0
	}
	return s.ctl == ctlBuild && s.bld().stage == bsMana
}

// raParkFinish is resCtx.ask while a resolution outside the program loop has its
// parked moves to wait for, and ends on the last answer. It is never posed.
const raParkFinish uint8 = 99

// maxParked is how many moves one cost, pass, mass move or mill can park; more stall
// by name. 58 is the most that keeps every pool under the State bar.
const maxParked = 48

// coldParked is the moves parked on a replacement order ask.
var coldParked = newCold[parkedMove]("parked", func(g *genPrep) int {
	if g.ix[mechExileEx] != arenaNone || g.anyRepl&rbExileOnLeave != 0 {
		return maxParked
	}
	return 0
}).view(func(c *coldArrays) *[]parkedMove { return &c.parked })

// maxParkSrc is how many sources one parked move can offer; more stall by name.
const maxParkSrc = 8

// graveMoveSources fills out with the exile-instead sources competing for
// object o's move to a graveyard and returns how many. Marks on a creature are
// counted apart (exMarkCount).
func (s *State) graveMoveSources(k *prep, o Obj, out *[MaxPerm]Obj) int {
	g := k.gen
	ob := &s.objs[o]
	n := 0
	for m := s.statM; m.any(); m = m.rest() {
		b := m.first()
		// a departed seat's effects no longer apply (CR 800.4a; gorge's
		// replacement walk visits only living seats' zones)
		if s.genLost(k, b) || s.out(s.perms[b].ctrl) {
			continue
		}
		s.eachPileCard(k, b, func(sc CardID) bool {
			if g.replBits[sc]&rbExileOnLeave == 0 {
				return true
			}
			var hit bool
			if ob.zone == kop.ZoneBattlefield {
				hit = s.matchPerm(k, g.exileOnLeave[sc], ob.slot, s.perms[b].ctrl, b)
			} else if g.exileAnyC == nil || g.exileAnyC[sc]&eaSelf == 0 {
				// a self filter is not a card matcher; the moving card's own bit is
				// added after the loop
				hit = g.anyExileAny && g.exileAnyC[sc]&eaAny != 0 && s.matchCardGen(k, g.exileOnLeave[sc], ob.card, ob.owner(), s.perms[b].ctrl, o)
			}
			if hit {
				out[n] = s.perms[b].obj
				n++
			}
			return true
		})
	}
	if ob.zone != kop.ZoneBattlefield && g.exileAnyC != nil && g.exileAnyC[ob.card]&eaSelf != 0 && n < len(out) {
		// the moving card's own "from anywhere" replacement: its source is the
		// card itself, which is not a battlefield permanent here
		out[n] = o
		n++
	}
	return n
}

// graveMoveCompetes reports whether object o's move to a graveyard is one the
// ask settles: two or more exile-instead effects and nothing that sends it
// elsewhere, and not asked already.
func (s *State) graveMoveCompetes(k *prep, o Obj) bool {
	g := k.gen
	if g == nil || g.anyRepl&rbExileOnLeave == 0 && g.ix[mechExileEx] == arenaNone {
		return false
	}
	if g.anyRepl&rbGraveLib != 0 && s.graveRedirect(k, s.objs[o].card, kop.ZoneGraveyard, s.objs[o].zone) == kop.ZoneLibrary {
		return false
	}
	if ob := &s.objs[o]; g.anyFinality && ob.zone == kop.ZoneBattlefield && s.perms[ob.slot].ctrN(s, int(kop.CtrFinality)) > 0 {
		// a finality counter exiles the permanent at the move boundary,
		// before the replacements are collected (dieZone; gorge
		// finalityReplacementApplies): nothing is left to order
		return false
	}
	n := 0
	if g.anyRepl&rbExileOnLeave != 0 {
		var src [MaxPerm]Obj
		n = s.graveMoveSources(k, o, &src)
	}
	if ob := &s.objs[o]; ob.zone == kop.ZoneBattlefield && s.mSl(k, mechExileEx, ob.slot) {
		n += s.exMarkCount(ob.slot)
	}
	if ob := &s.objs[o]; ob.zone == kop.ZoneBattlefield && g.ix[mechExileEx] != arenaNone {
		n += s.exScopeN(k, ob.slot) // an Effect's turn-long scope (repl_turnrepl.go)
	}
	emb, ok := s.embOrderN(k, o) // an emblem's replacement (repl_exileleaveemb.go)
	return ok && n+emb > 1 && !s.moveAnswered(o)
}

// moveAnswered reports whether o's parked move has had its answer.
func (s *State) moveAnswered(o Obj) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkAnswered && r.obj == o {
			return true
		}
	}
	return false
}

// takeAnswered is moveAnswered, and closes the record: the move is happening.
func (s *State) takeAnswered(o Obj) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkAnswered && r.obj == o {
			s.unpark(i)
			return true
		}
	}
	return false
}

func (s *State) unpark(i int) {
	p := s.cold.parked
	copy(p[i:], p[i+1:])
	p[len(p)-1] = parkedMove{}
}

// park queues o's move; false when it does not compete or the queue is full,
// and the caller moves it now (a full queue stalls there).
func (s *State) park(k *prep, o Obj, kind parkKind, x uint8) bool {
	if s.parkedWaitingOn(o) {
		return true // a pass re-run under its own ask
	}
	if !s.graveMoveCompetes(k, o) {
		return false
	}
	var src [MaxPerm]Obj
	n := 0
	if k.gen.anyRepl&rbExileOnLeave != 0 {
		n = s.graveMoveSources(k, o, &src)
	}
	if n > maxParkSrc {
		return false
	}
	if s.exileRiderAmong(k, src[:n]) {
		return false // two rider sources cannot share one answered order (repl_exilerider.go)
	}
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkNone {
			*r = parkedMove{obj: o, kind: kind, x: x}
			r.setNsrc(n)
			copy(r.src[:], src[:n])
			s.exileRiderParkMark(k, o, src[:n]) // repl_exilerider.go
			return true
		}
	}
	return false
}

// parkNextSorted marks o's fresh parked move as belonging to a later pass than
// the asks still to come, and seats it among the other later-pass records in
// gorge's family order (rules/sba.go applySBABatch: creature casualties, then
// walkers, then unattached Auras, each in seat order; the key sits in x). Gorge
// builds that pass only after the earlier asks are answered, so a creature
// found lethal at the fourth answer is asked before an Aura orphaned at the
// first, though the kernel met the Aura first.
func (s *State) parkNextSorted(o Obj, chained bool) {
	p := s.cold.parked
	at := -1
	fl := parkNext
	if chained {
		fl |= parkChain
	}
	for i := range p {
		if p[i].obj == o && p[i].kind == parkSBA {
			at = i
			p[i].fl |= fl
			break
		}
	}
	for at > 0 && p[at-1].kind == parkSBA && p[at-1].fl&parkNext != 0 && p[at-1].x > p[at].x {
		p[at-1], p[at] = p[at], p[at-1]
		at--
	}
}

// parkNextFlags sets fl on o's parked state-based move.
func (s *State) parkNextFlags(o Obj, fl uint8) {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.obj == o && r.kind == parkSBA {
			r.fl |= fl
			return
		}
	}
}

// nextBatchBegins refreshes the sources of the later-pass state-based casualties
// once the pass before them is answered, and ends their wait: gorge computes the
// next batch's replacements then, so a source an earlier answer exiled is gone
// from it (a Samurai of the Pale Curtain that died in the first batch).
func (s *State) nextBatchBegins(k *prep) {
	if k.gen == nil || k.gen.anyRepl&rbExileOnLeave == 0 {
		return
	}
	for i := range s.cold.parked {
		r := &s.cold.parked[i]
		if r.kind != parkSBA || r.fl&parkNext == 0 {
			continue
		}
		r.fl &^= parkNext
		var src [MaxPerm]Obj
		if n := s.graveMoveSources(k, r.obj, &src); n <= maxParkSrc {
			r.src = [maxParkSrc]Obj{}
			copy(r.src[:], src[:n])
			r.setNsrc(n)
		}
	}
}

// parkedWaitingOn reports whether o's move is in the queue with its ask to come.
func (s *State) parkedWaitingOn(o Obj) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind != parkNone && r.kind != parkAnswered && r.obj == o {
			return true
		}
	}
	return false
}

// parked reports whether o's move is in the queue.
func (s *State) parked(o Obj) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind != parkNone && r.obj == o {
			return true
		}
	}
	return false
}

// parkedWaiting reports a parked move whose ask is still to come.
func (s *State) parkedWaiting() bool {
	return len(s.cold.parked) != 0 && s.cold.parked[0].kind != parkNone && s.cold.parked[0].kind != parkAnswered
}

// exileOrderAsk parks the casualties of a state-based pass with several
// exile-instead effects before any of the pass moves: a source dying beside
// them still applies (CR 704.3), and they do not depart with it. It poses gorge's
// CR 616.1 order ask for the first once nothing else is left to die.
func (s *State) exileOrderAsk(k *prep, die, gy, pwz, aur *slotMask, askAfter *bool) bool {
	// gorge ends its sbaChain (rules/sba.go) only when the families that queue
	// before ceaseDeadTokens -- lethal damage and zero toughness, the world
	// rule, zero-loyalty walkers -- find nothing this pass; the attachment
	// sweep and the later families queue after the sweep, so a pass whose only
	// casualties are theirs ends the chain and the sweep runs before their
	// asks. A pass that queues a creature casualty keeps the chain and skips
	// the sweep, so a token an earlier answer exiled is still there when the
	// ask is posed (Rest in Peace exiling a dying token beside a second lethal
	// creature's ask). Captured before the parking below strips the masks:
	// gorge's check reads the whole batch, the parked casualties included.
	// Defeated battles queue pre-sweep in gorge too, but they exile rather
	// than move to a graveyard, so they never reach a grave-move ask here.
	pre := (*die).or((*gy).andNot(*aur))
	// Gorge takes a pass's asks in its family order (rules/sba.go,
	// applySBABatch): the lethal-damage and zero-toughness creature
	// casualties first, then the zero-loyalty walkers, then the unattached
	// Auras, each family in seat order. Parking every graveyard-bound
	// casualty in seat order instead asked p0's walker before p1's creature
	// when both seats lost a permanent to different families in one pass.
	dw := *die
	wp := die.or(*pwz)
	var order [MaxPerm]Slot
	var key [MaxPerm]uint8
	n := 0
	for f, gm := range [4]slotMask{dw, pwz.andNot(dw), aur.andNot(wp), gy.andNot(wp.or(*aur))} {
		for p := uint8(0); p < MaxSeats; p++ {
			m := s.battlefieldOrder(p, gm.and(s.ctrlM[p]), order[:], n)
			for i := n; i < m; i++ {
				key[i] = uint8(f)<<3 | p
			}
			n = m
		}
	}
	fresh := false
	busy := s.parkedWaiting()
	for i, sl := range order[:n] {
		o := s.perms[sl].obj
		was := s.parkedWaitingOn(o)
		if s.park(k, o, parkSBA, key[i]) {
			fresh = fresh || !was
			if !was && busy {
				s.parkNextSorted(o, pre.any())
			} else if !was && pre.any() {
				s.parkNextFlags(o, parkChain)
			}
			*die, *gy, *pwz, *aur = die.without(sl), gy.without(sl), pwz.without(sl), aur.without(sl)
		}
	}
	if fresh {
		// gorge's sbaChain (rules/sba.go): the casualties of a pass that asks
		// stay out of CR 704.5d's sweep until a pass destroys nothing, the
		// answers re-entering the same CR 704.3 check
		for _, sl := range order[:n] {
			s.mObjSet(k, mechSBAChain, s.perms[sl].obj)
		}
	}
	if die.or(*gy).any() {
		// The rest of the batch applies around the parked casualties, and
		// gorge's pass ends at the ask (checkStateBased): no further pass runs
		// before it, so an Aura whose host left in the batch is swept, and a
		// token it moved ceases, only at the check after the answer.
		*askAfter = fresh
		return false
	}
	if !s.parkedWaiting() {
		return false
	}
	// gorge rechecks between a parked casualty's answer and the next ask
	// (rules/sba.go: the answer re-enters the check): the recheck ends the
	// sbaChain and ceases the tokens the answered moves left off the
	// battlefield (CR 111.7, 704.5d; zone_tokenleft.go) only when the pass
	// queues no pre-sweep casualty, so a pass whose own casualty asks first
	// keeps the chain and the token an earlier answer exiled is still there
	// at the ask. It is the same rule for a fresh pose (the pass that parks
	// the casualties first sees them too) and a re-run pose (the recheck
	// re-queues the waiting casualty, the head, which is still on the
	// battlefield).
	if h := &s.cold.parked[0]; !pre.any() && !(h.kind == parkSBA && h.fl&parkChain != 0) {
		s.sbaChainEnd(k)
		s.ceaseTokensGen()
	} else if s.ceaseTokensAllowed(k) {
		// gorge's ceaseDeadTokens runs in every pass, the pass that keeps the
		// chain included: it skips only the chain's casualties (the mask
		// ceaseTokensGen reads), so a token that left the battlefield outside
		// the chain -- a Map sacrificed to its own ability, exiled by Rest in
		// Peace before a creature's death poses the next order ask -- ceases
		// in this pass, before the ask (CR 704.3, 704.5d)
		s.ceaseTokensGen()
	}
	s.ctl = ctlExileOrder
	return true
}

// exSrcMode is the order answer's mode of the first card source. A mark's mode
// is its index, then come the emblems from maxExMarks: both are effect
// replacements, which gorge lists before the printed ones, and two options of
// one source object are told apart by their mode order.
const exSrcMode = maxExMarks + maxExEmbSrc

// exileOrderOptions asks the moving object's controller: a permanent's, a spell
// on the stack's (its caster, who may not own it), else its owner. The mode
// tells a mark, an emblem and a card source apart (exSrcMode).
func (s *State) exileOrderOptions(k *prep, d *Decision) {
	o := s.cold.parked[0].obj
	ob := &s.objs[o]
	d.Kind, d.Sub, d.Player = DkChoose, ChGenReplOrder, ob.owner()
	if e := s.spellEntryOf(o); e != nil && ob.zone == kop.ZoneStack {
		d.Player = e.ctrl
	}
	if ob.zone == kop.ZoneBattlefield {
		d.Player = s.perms[ob.slot].ctrl
		for i := range s.cold.exMark {
			r := &s.cold.exMark[i]
			if !(r.live && r.sl == ob.slot) {
				if DebugTurnReplOff || !s.exScopeHit(k, r, ob.slot) {
					continue
				}
				TurnReplStats.Asked.Add(1)
			}
			d.add(MakeAction(AkChoose, TCode(r.src), 0, uint8(i)))
		}
		var emb [maxExEmbSrc]Obj
		n := min(s.embExileLeaveSources(k, ob.slot, &emb), maxExEmbSrc)
		for i, src := range emb[:n] {
			d.add(MakeAction(AkChoose, TCode(src), 0, uint8(maxExMarks+i)))
		}
	}
	r := &s.cold.parked[0]
	for i, src := range r.src[:r.nsrc()] {
		d.add(MakeAction(AkChoose, TCode(src), 0, uint8(exSrcMode+i)))
	}
}

// chosenExileCounter is the counter the order answer (mode) leaves on the
// exiled card: none when a mark or an emblem was chosen, else the chosen source's own
// ReplExileOnLeave counter. The source's card is read from its Obj record, so a
// source that has left since the ask still counts (last known information).
func (s *State) chosenExileCounter(k *prep, r parkedMove, mode int) (kop.CounterKind, uint8) {
	i := mode - exSrcMode
	if i < 0 || i >= r.nsrc() || k.gen == nil || k.gen.exileOnLeave == nil {
		return 0, 0
	}
	c := s.objs[r.src[i]].card
	if int(c) >= len(k.gen.exileOnLeave) {
		return 0, 0
	}
	return exileCounterKind(k.t, c, k.gen.exileOnLeave[c])
}

// applyExileOrder records the answer and runs the parked move, leaving the
// creature only the mark answered. After a state-based move the next pass moves
// what has come to die meanwhile, then asks for the next.
func (s *State) applyExileOrder(k *prep, a Action) {
	r := s.cold.parked[0]
	ctr, ctrN := s.chosenExileCounter(k, r, int(a.Mode()))
	if ob := &s.objs[r.obj]; ob.zone == kop.ZoneBattlefield {
		s.settleExileMarks(ob.slot, int(a.Mode()))
		s.settleExileRider(k, r, int(a.Mode())) // repl_exilerider.go
	}
	s.cold.parked[0].kind = parkAnswered
	s.ctl = ctlPriority
	resumePay := false
	if r.kind == parkLeave && r.x != 0 {
		s.pl[s.perms[s.objs[r.obj].slot].ctrl].pool[r.x>>1&7] += r.x >> 4
		s.ctl = ctlBuild
		if s.res.active {
			s.ctl = ctlResolve
			resumePay = true
		}
	}
	wasExiled := s.objs[r.obj].zone == kop.ZoneExile
	s.runParked(k, r)
	s.takeAnswered(r.obj)
	if !wasExiled && s.objs[r.obj].zone == kop.ZoneExile {
		// the answered effect alone applied, so only its counter lands: the
		// settled move itself stamps none (dieZone, exileAnyDest). Done after the
		// move, which has cleared the record of the version it left
		s.clearExileCounter(r.obj)
		if ctr != 0 {
			s.stampExileCounterMoved(r.obj, ctr, int(ctrN))
		}
	}
	if r.kind == parkDread {
		// the manifest dread window goes on after the answer: the next window
		// (when Amount$ is >1) is asked with the other card now moved
		s.res.left--
		if !s.dreadAsk(k) {
			s.ctl = ctlResolve // face_manifest.go's ask
			return
		}
	}
	if r.kind == parkSBA {
		for i := range s.cold.parked {
			s.cold.parked[i].fl |= parkLater
		}
		if h := &s.cold.parked[0]; h.kind == parkSBA && h.fl&parkNext != 0 {
			// the answered pass is over: gorge builds the next batch now, so its
			// sources are the permanents still here
			s.nextBatchBegins(k)
			if s.g.lingerM.any() {
				// the next one's check unattaches first
				s.lingerDrain(k)
			}
		}
		return
	}
	s.massMovesGoOn(k)
	if s.parkedWaiting() {
		s.ctl = ctlExileOrder
	} else if resumePay {
		s.payManaResume(k)
	} else if r.kind == parkDiscard && r.x == parkCleanup {
		s.finishCleanup(k)
	} else if s.res.ask == raParkFinish {
		s.res.ask = raNone
		s.finishResolve(k, false)
	} else if s.res.active {
		s.continueRes(k, 0)
	}
}

// settleExileMarks keeps the mark the answer (mode) chose on sl, and no other.
func (s *State) settleExileMarks(sl Slot, mode int) {
	for i := range s.cold.exMark {
		if m := &s.cold.exMark[i]; m.live && m.sl == sl {
			m.live = i == mode
		}
	}
}

// parkCleanup is a parkDiscard's x for a discard to hand size: the last answer
// finishes the cleanup step.
const parkCleanup = 1

// parkManaHold is a parkLeave's x for a source sacrificed for mana while a cost is
// being tapped for: the answer adds its n mana of colour c and returns to the build,
// whose payment waits on the ask.
func parkManaHold(c int, n uint8) uint8 {
	return n<<4 | uint8(c)<<1 | 1
}

// massMovesGoOn runs the mass moves at the head of the queue that an earlier move
// has left with one exile-instead effect or none, and gives the next one its ask
// over the sources still there. Gorge makes these moves one at a time.
func (s *State) massMovesGoOn(k *prep) {
	for len(s.cold.parked) != 0 && (s.cold.parked[0].kind == parkMass || s.cold.parked[0].kind == parkMill || s.cold.parked[0].kind == parkRest || s.cold.parked[0].kind == parkDiscard || s.cold.parked[0].kind == parkPile) {
		r := &s.cold.parked[0]
		var src [MaxPerm]Obj
		n := s.graveMoveSources(k, r.obj, &src)
		if emb, ok := s.embOrderN(k, r.obj); ok && n+emb > 1 && n <= maxParkSrc {
			r.setNsrc(n)
			copy(r.src[:], src[:n])
			return
		}
		m := *r
		s.unpark(0)
		s.runParked(k, m)
	}
}

// parkMills queues p's next n milled cards when the first's move competes (gorge
// asks and moves them one at a time, each on top until its turn); false: nothing is
// queued and the mill goes on as usual.
func (s *State) parkMills(k *prep, p uint8, n int, c int) bool {
	pl := &s.pl[p]
	if pl.libLo >= pl.libHi || !s.graveMoveCompetes(k, pl.lib[pl.libLo]) {
		return false
	}
	x := millParkX(c)
	for i := 0; i < n && int(pl.libLo)+i < int(pl.libHi); i++ {
		o := pl.lib[int(pl.libLo)+i]
		if s.park(k, o, parkMill, x) {
			continue
		}
		if !s.parkMillQuiet(o, x) {
			s.capFull(StallReplCands)
			break
		}
	}
	return true
}

// parkMassQuiet queues a batch move with one exile-instead effect or none,
// whose turn comes in the queue all the same (gorge emits a sacrifice or
// destroy batch's later moves only after an earlier one's answer); nil when
// the queue is full.
func (s *State) parkMassQuiet(o Obj) *parkedMove {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkNone {
			*r = parkedMove{obj: o, kind: parkMass}
			return r
		}
	}
	return nil
}

// parkDiscardQuiet queues a discarded card with one exile-instead effect or
// none, whose turn comes in the queue all the same; false when the queue is full.
func (s *State) parkDiscardQuiet(o Obj, x uint8) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkNone {
			*r = parkedMove{obj: o, kind: parkDiscard, x: x}
			return true
		}
	}
	return false
}

// parkMillQuiet queues a milled card with one exile-instead effect or none, whose
// turn comes in the queue all the same; false when the queue is full.
func (s *State) parkMillQuiet(o Obj, x uint8) bool {
	for j := range s.cold.parked {
		if r := &s.cold.parked[j]; r.kind == parkNone {
			*r = parkedMove{obj: o, kind: parkMill, x: x}
			return true
		}
	}
	return false
}

// parkRests parks the rest of a surveil or look from the first card whose
// graveyard move competes (CR 616.1): gorge asks the order one card at a time
// and moves them in that order, so that card and every later one wait in the
// queue, competing or not. It returns the first parked index, or -1 when the
// caller moves them all now.
func (s *State) parkRests(k *prep, rest []Obj, remember bool) int {
	first := -1
	for i, o := range rest {
		if s.graveMoveCompetes(k, o) {
			first = i
			break
		}
	}
	if first < 0 {
		return -1
	}
	x := uint8(0)
	if remember {
		x = 1
	}
	for _, o := range rest[first:] {
		if s.park(k, o, parkRest, x) {
			continue
		}
		if !s.parkRestQuiet(o, x) {
			s.capFull(StallReplCands)
			break
		}
	}
	return first
}

// parkQuiet queues a card with one exile-instead effect or none, whose turn
// comes in the queue all the same; false when the queue is full.
func (s *State) parkQuiet(o Obj, kind parkKind, x uint8) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkNone {
			*r = parkedMove{obj: o, kind: kind, x: x}
			return true
		}
	}
	return false
}

// parkRestQuiet queues a rest card with one exile-instead effect or none, whose
// turn comes in the queue all the same; false when the queue is full.
func (s *State) parkRestQuiet(o Obj, x uint8) bool {
	for i := range s.cold.parked {
		if r := &s.cold.parked[i]; r.kind == parkNone {
			*r = parkedMove{obj: o, kind: parkRest, x: x}
			return true
		}
	}
	return false
}

// runParkedRest takes a rest card off its owner's library and sends it to the
// graveyard zone, whose exile-instead effects its answer has settled.
func (s *State) runParkedRest(k *prep, o Obj, remember bool) {
	if s.objs[o].zone != kop.ZoneLibrary {
		return // the card left the look while it waited
	}
	s.touch(o)
	s.objs[o].zone = kop.ZoneNone
	s.placeFromK(k, o, kop.ZoneGraveyard, false, kop.ZoneLibrary, false, false)
	if remember {
		s.surveilRemember(o) // RememberMoved$ (zone_rememberwrites.go)
	}
}

// runParkedMill takes o off its owner's library top and sends it to the graveyard
// zone, whose exile-instead effects its answer has settled.
func (s *State) runParkedMill(k *prep, o Obj, x uint8) {
	pl := &s.pl[s.objs[o].owner()]
	if pl.libLo >= pl.libHi || pl.lib[pl.libLo] != o {
		return
	}
	pl.libLo++
	s.touch(o)
	s.objs[o].zone = kop.ZoneNone
	s.placeFromK(k, o, kop.ZoneGraveyard, false, kop.ZoneLibrary, false, false)
	s.millMark(o, millParkFlags(x))
}

// leaveParked is leave to the graveyard inside a resolution, parked when its
// move competes.
func (s *State) leaveParked(k *prep, sl Slot) {
	if !s.park(k, s.perms[sl].obj, parkLeave, 0) {
		s.leave(k, sl, kop.ZoneGraveyard, false)
	}
}

// parkCost is park for a cost's move; a free cast's cost inside a resolution
// has no way back to it from the ask, so it stays a stall.
func (s *State) parkCost(k *prep, o Obj, kind parkKind, x uint8) bool {
	return !s.res.active && s.park(k, o, kind, x)
}

// parkSpellExit parks a resolved or fizzled spell's move to a graveyard, the
// spell still on the stack. A card leaving as a face or a paradigm goes
// elsewhere first and is not parked.
func (s *State) parkSpellExit(k *prep, fizzled bool) bool {
	e := &s.res.e
	if e.kind != seSpell || s.objs[e.obj].zone != kop.ZoneStack || s.spellRestExiles(e) || e.markExiles(fizzled) || s.g.nfq > 0 && !fizzled || s.reboundRests(k, e, fizzled) {
		return false
	}
	if cd := &k.t.Cards[s.objs[e.obj].card]; cd.Face != 0 || cd.Paradigm != 0 {
		return false
	}
	x := uint8(0)
	if fizzled {
		x = 1
	}
	if !s.park(k, e.obj, parkFinish, x) {
		return false
	}
	s.ctl = ctlExileOrder
	return true
}

func (s *State) runParked(k *prep, r parkedMove) {
	switch r.kind {
	case parkDiscard:
		s.discardObj(k, r.obj)
	case parkCycle:
		s.cycleDiscard(k, r.obj, r.x)
	case parkMass:
		s.runParkedMass(k, r)
	case parkLeave, parkSBA:
		s.leave(k, s.objs[r.obj].slot, kop.ZoneGraveyard, false)
	case parkFinish:
		s.finishResolve(k, r.x != 0)
	case parkMill:
		s.runParkedMill(k, r.obj, r.x)
	case parkRest:
		s.runParkedRest(k, r.obj, r.x != 0)
	case parkDread, parkPile:
		s.runParkedDread(k, r.obj)
	}
}

// runParkedDread takes an answered manifest-dread window's other card out of
// its owner's library and sends it to the graveyard zone, whose exile-instead
// effects its answer has settled. The window's marker already fired before the
// ask; the caller goes on with the window (face_manifest.go).
func (s *State) runParkedDread(k *prep, o Obj) {
	if s.objs[o].zone != kop.ZoneLibrary {
		return // the card left the library while it waited
	}
	from := s.detach(o)
	s.placeFromK(k, o, kop.ZoneGraveyard, false, from, false, false)
}

// sbaChainEnd closes gorge's sbaChain: a state-based pass with no casualty
// ends the chain, and its tokens cease in that pass (CR 704.5d).
func (s *State) sbaChainEnd(k *prep) {
	s.mObjZero(k, mechSBAChain)
}

// loweringTap reports whether the live build is in the cast's pre-cast
// lowering: the witness's sources activated at priority, before the push, as
// gorge's script does one activation at a time. A sacrificed source whose move
// competes (CR 616.1) has its order ask answered by that script, the first
// option, inside the activation (leaveAskedFirst); nothing resumes after an
// ask the lowering would park.
func (s *State) loweringTap() bool {
	if s.ctl != ctlBuild || !s.buildLive() {
		return false
	}
	b := s.bld()
	return b.stage == bsPush && b.bfl&(bflLowered|bflPushed) == bflLowered
}

// leaveForMana moves a source sacrificed for mana to the graveyard: inside the
// cast's lowering a competing move's order ask is the script's, answered first.
func (s *State) leaveForMana(k *prep, sl Slot) {
	if s.loweringTap() {
		s.leaveAskedFirst(k, sl)
		return
	}
	s.leave(k, sl, kop.ZoneGraveyard, false)
}

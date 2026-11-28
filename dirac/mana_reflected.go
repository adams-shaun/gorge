package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// a reflected mana ability (kop.AfManaReflect; AB$ ManaReflected:
// ReflectProperty$ Is over the controller's own permanents, Plaza of
// Heroes' "{T}: Add one mana of any color among legendary permanents you
// control", or ReflectProperty$ Produce over the opponents' (every Valid$
// alternative OppCtrl: Exotic Orchard's "{T}: Add one mana of any color
// that a land an opponent controls could produce") or the controller's own
// (every alternative YouCtrl: Gond Gate, Star Compass, and Reflecting Pool's
// ColorOrType$ Type, whose {C} the kernel's view keeps beside the colours
// when a reflected permanent can make it). kgen admits it alone, as {T}: Add
// {C}; {T}: reflected, or as the third of {T}: Add {C}; {T}: Add one mana of
// any color (restricted, the Courtyard gap genPrep.anyR); {T}: reflected
// (dirac/kgen lower_reflectedmana.go).
//
// gorge's planner census (rules paymentPlanManaUnitsOnlyCompute) lists the
// source as one unit: the shared census's {C}, the reflected symbols (the
// resolution's object walk; pay.PaymentPlanReflectedCounts keeps a
// ColorOrType$ Type reflection's {C}), and the restricted any colour, which
// the planner defers (paymentPlanAbilityShapeTier: RestrictValid$). The
// kernel's planner view is therefore the kmana2 union {C} | the reflected
// colours, a function of the board: varPC holds a view per reflected symbol
// set (32, or 64 for a Type read whose bit 5 is {C}), and manaPCGen picks the
// live one (manaReflView). The payment window asks "Choose a mana ability"
// and the oracle answers ability 0 ({C}): vergeAbility0Col reads view 0
// ({C} alone) through anyVergeOrder.

// debugReflMutate is the test-only mutation switch (0 none; 1 the reflected
// colours are never read: the view is {C} alone; 2 the relaxed proof counts
// a Plaza once, its census unit replaced (mana_window.go availAnyR); 3 the
// prefix search answers the ability ask's {C} after the restricted colours).
// TestPlazaLockstepMutation requires each to diverge.
var debugReflMutate uint8

// SetDebugReflMutate sets the mutation switch; tests only.
func SetDebugReflMutate(m uint8) { debugReflMutate = m }

// prepManaRefl builds card c's reflected views (prepareGen, once per card):
// view m is the first ability's {C} with the colours m beside it. A
// ColorOrType$ Type Produce read (widen) also has bit 5 {C}: 64 views, so a
// reflected {C} can coexist with the coloured masks.
//
//go:noinline
func prepManaRefl(g *genPrep, c *kop.CardDef, id CardID, pc *pcard) {
	ra := -1
	for j := range c.Abilities {
		if a := &c.Abilities[j]; a.Kind == kop.AbMana && a.AFlags&kop.AfManaReflect != 0 && a.AFlags&kop.AfLatent == 0 {
			ra = j
			break
		}
	}
	if ra < 0 || g.has(id, gfManaVar) {
		return
	}
	a := &c.Abilities[ra]
	if reflAmtManaAb(a) {
		// (Incubation Druid) the reflected Amount$ source is no planner unit
		// at all: gorge's planner defers it, its census a gap the prefix
		// search activates (mana_reflamt.go, gen.go's gfGapOther), so no
		// views
		return
	}
	widen := a.ManaProduce && a.ManaProduceType
	life := uint8(0)
	if n, ok := manaLifePain(a); ok {
		// (Horizon of Progress) the lone reflected ability's cost pays life:
		// gorge's planner prices it last-resort, Consequence{Life: N}
		// (pay.PaymentPlanShapeTierOf's cost.Life arm), which the views
		// carry as pain (mana_pain.go)
		life = n
	}
	if a.ManaAmong == 0 || loneManaAb(c) {
		// the imprint mox (mana_imprint.go), or a filter-reflected ability
		// that is the card's only mana ability (Mox Amber, Horizon of
		// Progress): the same per-colour views, the colours read from the
		// filter (reflColours)
		prepManaImprint(g, id, pc, a.ManaIdentity, ra, life, widen)
		return
	}
	g.setFlag(id, gfManaVar|gfManaRefl)
	g.smallFor(id).manaVar = int16(len(g.varPC))
	n := 32
	if widen {
		n = 64
	}
	for m := 0; m < n; m++ {
		v := *pc
		v.manaCol = pc.manaCol | kop.ColorMask(m)
		v.manaMulti = m != 0
		g.varPC = append(g.varPC, v)
	}
	g.anyVergeOrder, g.anyRefl = true, true
}

// loneManaAb reports whether c has exactly one non-latent mana ability.
func loneManaAb(c *kop.CardDef) bool {
	n := 0
	for j := range c.Abilities {
		if a := &c.Abilities[j]; a.Kind == kop.AbMana && a.AFlags&kop.AfLatent == 0 {
			n++
		}
	}
	return n == 1
}

// potentialReflNone marks the reflected mana abilities of the source at sl
// handled in availPotentialFor's walk when the source's live view lists none
// (an imprint mox with nothing imprinted, a Command Tower with no commander,
// CR 903.4f): gorge's potential-mana walk adds nothing for them, while the
// walk's fixpoint would admit the printed any-colour ability as an open source.
func (s *State) potentialReflNone(k *prep, sl Slot, done *[MaxPerm]uint16) {
	c := s.cardAt(sl)
	if !k.gen.has(c, gfManaRefl) {
		return
	}
	cd := &k.t.Cards[c]
	for j := range cd.Abilities {
		if a := &cd.Abilities[j]; j < 16 && a.Kind == kop.AbMana && a.AFlags&kop.AfManaReflect != 0 {
			done[sl] |= 1 << j
		}
	}
}

// reflColours is the colours the reflected ability of the source at sl
// reads: those of its controller's permanents matching ManaAmong (gorge
// effects.ManaReflectedObjects with ReflectProperty$ Is), or, with
// M ManaProduce, what the matching permanents' mana abilities could
// produce, the opponents' or its own by the filter's control property
// (ReflectProperty$ Produce: Exotic Orchard, Fellwar Stone, Star Compass;
// gorge effects.producibleSymbols over Face.ManaAbilities), with {C} beside
// the colours under ColorOrType$ Type when a matched permanent makes it
// (gorge effects.ManaReflectedFold; prepManaImprint's bit-5 views), or, with
// ManaGrave, the cards of every alive seat's graveyard matching it (The Grey
// Havens; graveReflColours).
func (s *State) reflColours(k *prep, sl Slot, c CardID) kop.ColorMask {
	cd := &k.t.Cards[c]
	var f kop.FilterID
	var produce, ident, grave, lifeCost, widen bool
	for j := range cd.Abilities {
		if a := &cd.Abilities[j]; a.Kind == kop.AbMana && a.AFlags&kop.AfManaReflect != 0 {
			f = a.ManaAmong
			produce = a.ManaProduce
			widen = a.ManaProduceType
			ident = a.ManaIdentity
			grave = a.ManaGrave
			_, lifeCost = manaLifePain(a)
			break
		}
	}
	if ident {
		return s.identityColours(k, s.perms[sl].ctrl)
	}
	if f == 0 {
		return s.imprintColours(k, sl) // the imprint mox (mana_imprint.go)
	}
	if grave {
		return s.graveReflColours(k, sl, f)
	}
	if produce {
		m := s.produceColours(k, sl, f)
		if s.producesColourless(k, sl, f) {
			if widen {
				// ColorOrType$ Type: {C} coexists with the coloured masks
				// (prepManaImprint's 64 views), or stands alone when the
				// reflection names no colour.
				m |= kop.ColC
			} else if m == 0 && lifeCost {
				return kop.ColC // prepManaImprint's colourless view
			}
		}
		return m
	}
	p := s.perms[sl].ctrl
	var m kop.ColorMask
	for b := s.ctrlM[SeatIx(p)]; b.any(); b = b.rest() {
		o := b.first()
		if s.matchPerm(k, f, o, p, sl) {
			m |= s.colorsAt(k, o)
		}
	}
	return m & kop.ColAny
}

// graveReflColours is the colours a graveyard-read reflected ability (kop.
// Ability.ManaGrave, The Grey Havens' "any color among legendary creature
// cards in your graveyard") of the source at sl reads: the union of the
// matching cards' colours over every alive seat's graveyard, the spec
// matched with the source's controller as "you" (gorge effects
// reflectedDefinedExtras' ValidGraveyard arm, AliveFrom(0) x zone order; a
// union, so the order never reaches a view or an ask), {C} dropped. A card
// copy that reached the graveyard ceased (matchCardGen's copyCeased); a
// token waiting there for the next state-based check still matches, its
// colours are its face's (gorge reads the object the zone holds).
func (s *State) graveReflColours(k *prep, sl Slot, f kop.FilterID) kop.ColorMask {
	p := s.perms[sl].ctrl
	var m kop.ColorMask
	for pp := uint8(0); pp < s.nSeats(); pp++ {
		if s.out(pp) {
			continue
		}
		pl := &s.pl[pp]
		for i := 0; i < int(pl.graveN); i++ {
			o := pl.grave[i]
			c := s.objs[o].card
			if s.matchCardGen(k, f, c, pp, p, o) {
				m |= k.t.Cards[c].Colors
			}
		}
	}
	return m & kop.ColAny
}

// debugIdentityMutate is the test-only mutation switch (0 none; 1 the
// commanders' identity is never read: the source makes no mana).
// TestIdentityManaLockstepMutation requires it to diverge.
var debugIdentityMutate uint8

// SetDebugIdentityMutate sets the mutation switch; tests only.
func SetDebugIdentityMutate(m uint8) { debugIdentityMutate = m }

// identityColours is the colours a commander-identity mana ability
// (kop.Ability.ManaIdentity; Produced$ ColorIdentity, CR 903.4) of a source
// controlled by seat p reads: the union of the colour identities of p's
// commanders (the partner's slot too), {C} dropped (gorge
// pay.CommanderIdentityColours). No commander is no colour (CR 903.4f).
func (s *State) identityColours(k *prep, p uint8) kop.ColorMask {
	if debugIdentityMutate == 1 {
		return 0
	}
	var m kop.ColorMask
	for j := 0; j < 2; j++ {
		if o := s.cmdObj(p, j); o != NoObj {
			m |= k.t.Cards[s.objs[o].card].Identity
		}
	}
	return m & kop.ColAny
}

// produceColours is the colours a Produce-mode reflected ability of the
// source at sl reads: the union of the OPPONENTS' matching permanents'
// cards' producible colours (kop.CardDef.ProduceCol, the printed mana
// abilities' produced symbols {C} dropped, gorge effects.producibleSymbols
// with ReflectProperty$ Produce). The walk is every other seat's permanents
// in turn order after the source's controller (gorge AliveFrom(0) x zone
// order, MatchSpec): a union, so the order never reaches a view, an option
// list or an event. Every seat's permanents are walked and the filter's own
// control property (CtrlOpp: Exotic Orchard; CtrlYou: Gond Gate, Star
// Compass, "a Gate you control could produce") keeps the other side out.
func (s *State) produceColours(k *prep, sl Slot, f kop.FilterID) kop.ColorMask {
	p := s.perms[sl].ctrl
	var m kop.ColorMask
	for b := s.ctrlM[SeatIx(p)].or(s.oppsM(p)); b.any(); b = b.rest() {
		o := b.first()
		if s.matchPerm(k, f, o, p, sl) {
			m |= k.t.Cards[s.cardAt(o)].ProduceCol
		}
	}
	return m & kop.ColAny
}

// producesColourless reports whether a permanent a Produce-mode reflected
// ability of the source at sl matches (produceColours' walk) has a printed
// mana ability that makes {C}: the {C} gorge's fold keeps under ColorOrType$
// Type. A reflected ability reads no {C} of its own (the circle it would be).
func (s *State) producesColourless(k *prep, sl Slot, f kop.FilterID) bool {
	p := s.perms[sl].ctrl
	for b := s.ctrlM[SeatIx(p)].or(s.oppsM(p)); b.any(); b = b.rest() {
		o := b.first()
		if !s.matchPerm(k, f, o, p, sl) {
			continue
		}
		cd := &k.t.Cards[s.cardAt(o)]
		for j := range cd.Abilities {
			a := &cd.Abilities[j]
			if a.Kind == kop.AbMana && a.AFlags&(kop.AfLatent|kop.AfManaReflect) == 0 && a.ManaColors&kop.ColC != 0 {
				return true
			}
		}
	}
	return false
}

// manaReflView is manaPCGen's arm for a reflected source: the view of the
// colours its reflected ability reads now.
//
//go:noinline
func (s *State) manaReflView(k *prep, sl Slot, c CardID, vi int16) *pcard {
	m := s.reflColours(k, sl, c)
	if debugReflMutate == 1 {
		m = 0
	}
	return &k.gen.varPC[int(vi)+int(m)]
}

// payRestrX is payRestrRider with restricted mana of several colours: all
// of p's restricted mana in the batches of mask m joins the pool, the cast
// taps for the rest and pays, and per colour the restricted mana is spent
// first (gorge emitRestrictedManaSpend carves the matching batches before
// ordinary mana of their colour); what is left of it floats restricted again.
// gorge's Players[p].RestrictedMana holds one batch per activation: Plaza's
// restricted any colour tapped twice by a prefix script for {W} and {R} (a
// legendary RW spell) floats two batches of one restriction.
func (s *State) payRestrX(k *prep, p, m uint8, cost *kop.ManaCost, x int, o Obj, anyColor bool) {
	pl := &s.pl[p]
	var tk [maxRB][kop.NumManaKinds]uint8
	ord := pl.pool
	s.rbTake(p, m, &tk)
	if cost.Hyb[0] != 0 {
		h := s.hybResolveRider(k, p, *cost, x, anyColor)
		cost = &h
	}
	sv := s.rb[SeatIx(p)]
	var pk planner
	s.tapForPK(k, p, cost, x, o, false, anyColor, &pk)
	if pk.rbOn {
		// the plan's own restricted taps join the restricted mana spent
		// first (restrPairUnit)
		s.rbTakeNew(p, &sv, &tk)
	}
	pre := pl.pool
	s.payFromPoolRider(k, p, cost, x, anyColor)
	s.rbSettle(p, &tk, &ord, &pre, s.rbTyped(p))
}

// The exact prefix search for an anyR-only board on a table with a
// reflected source (gorge rules/potential_script.go scriptSearch.visit
// under potentialPrefixScript: gapsOnly, funding 0, potentialScriptNodes).
// Each Plaza (or Courtyard) gap is activated in battlefield order; its
// "Choose a mana ability" ask (one node) is answered {C}, then "Add any
// color" (the colour ask, one node, W U B R G: restricted mana), then,
// when the reflected ability reads a colour, the reflected one (a colour
// ask, one node, only for two colours or more). A priority node is one
// node; a payer state already visited is not searched again (scriptStateKey:
// the pool with its restricted part and the tapped set); after a gap was
// activated the play is looked up in the walk with the restricted mana
// counted as ordinary (restrOptions: gorge's offer ignores the restriction
// there, its planner declines a pool holding it).

// reflStep is one activation: source sl, answer ans (0 {C}; 1+c the
// restricted colour c; 6+c the reflected colour c).
type reflStep struct {
	sl  Slot
	ans uint8
}

type reflKey struct {
	pool   [kop.NumManaKinds]uint8
	rb     [maxRB]rbatch
	tapped slotMask
}

const maxReflPath = 24

type reflSearch struct {
	a     Action
	p     uint8
	gaps  slotMask
	nodes int
	nseen int
	seen  [potentialScriptNodes]reflKey
	n     int
	path  [maxReflPath]reflStep
	dead  bool
	// stall: the first stall a failed line's fork latched (stallOf), StallNone
	// none; reflScript declares it when the whole search fails
	stall uint8
}

// reflBoard reports whether p's census gaps are anyR sources alone (the
// boards reflScript models).
func (s *State) reflBoard(k *prep, p uint8, restr, anyR slotMask) bool {
	return k.gen.anyRefl && anyR.any() && !restr.any() && !s.scriptGaps(k, p).any() &&
		!s.scriptCtr(k, p).any() && !s.scriptFilt(k, p).any()
}

// reflAnyRGap reports whether one of p's anyR gaps also has a reflected
// ability (Plaza of Heroes): the answer only reflScript activates. A board
// without one needs no reflected search, whatever the table holds.
func (s *State) reflAnyRGap(k *prep, p uint8) bool {
	if !k.gen.anyRefl {
		return false
	}
	for b := s.scriptAnyR(k, p); b.any(); b = b.rest() {
		if k.gen.has(s.cardAt(b.first()), gfManaRefl) {
			return true
		}
	}
	return false
}

// reflScript runs the search for play a of p: found, and dead when the
// found script leaves restricted mana the play's pool cannot spend (the
// oracle's completion fails). With apply it plays the script on s.
//
//go:noinline
func (s *State) reflScript(k *prep, a Action, p uint8, apply bool) (found, dead bool) {
	var rs reflSearch
	rs.a, rs.p, rs.gaps = a, p, s.scriptAnyR(k, p)
	t := s.fork()
	defer s.unfork()
	t.g.noGrant = a.Kind() == AkActivate // the activation's granted mana is the grant search's
	if !rs.visit(k, t, false) || rs.n == 0 {
		if rs.stall != 0 {
			// every line failed and one ran into a rule gap the kernel stalls
			// by name: declare it, not "no payment" (tapXScript's stall; a
			// found path is not this, its apply replays it on s)
			s.capFull(rs.stall)
		}
		return false, false
	}
	if apply {
		for i := 0; i < rs.n; i++ {
			s.reflDo(k, p, rs.path[i])
		}
	}
	return true, rs.dead
}

func (rs *reflSearch) tick() bool {
	if rs.nodes >= potentialScriptNodes {
		return false
	}
	rs.nodes++
	return true
}

// reflDo plays step st for p.
func (s *State) reflDo(k *prep, p uint8, st reflStep) {
	pl := &s.pl[SeatIx(p)]
	s.perms[st.sl].flags |= pfTapped
	s.touchSl(st.sl)
	s.manaTapped(k, st.sl)
	cd := &k.t.Cards[s.cardAt(st.sl)]
	switch {
	case st.ans == 0:
		f := &cd.Abilities[firstManaAb(cd)]
		pl.pool[bits.TrailingZeros8(uint8(f.ManaColors))] += max(f.ManaN, 1)
	case st.ans <= 5:
		c := int(st.ans) - 1
		if !s.floatRestrAb(k, p, st.sl, &cd.Abilities[k.gen.anyR(s.cardAt(st.sl))], c, 1) {
			s.capFull(StallRestrX) // past the batches the pool holds: never a silent spill
		}
	default:
		pl.pool[st.ans-6]++
	}
}

func (rs *reflSearch) try(k *prep, t *State, st reflStep) bool {
	if rs.n == maxReflPath {
		return false
	}
	c := t.fork()
	defer t.unfork()
	c.reflDo(k, rs.p, st)
	rs.path[rs.n] = st
	rs.n++
	if rs.visit(k, c, true) {
		return true
	}
	rs.stallOf(c) // the line failed; the fork may have latched a stall
	rs.n--
	return false
}

// stallOf records the stall a failed line's fork latched (capFull) while the
// line ran to it, the first one, so reflScript declares it on the real state
// instead of dropping the play as unpayable: the fork cannot go on (its next
// stepGen ends the game), but the play could have been payable along it.
func (rs *reflSearch) stallOf(c *State) {
	if rs.stall == 0 {
		rs.stall = c.g.stalled
	}
}

func (rs *reflSearch) visit(k *prep, t *State, gapUsed bool) bool {
	if !rs.tick() {
		return false
	}
	p := rs.p
	pl := &t.pl[SeatIx(p)]
	key := reflKey{pool: pl.pool, rb: t.rb[SeatIx(p)]}
	for b := t.ctrlM[SeatIx(p)].and(t.occ); b.any(); b = b.rest() {
		if sl := b.first(); t.perms[sl].flags&pfTapped != 0 {
			key.tapped = key.tapped.with(sl)
		}
	}
	for i := 0; i < rs.nseen; i++ {
		if rs.seen[i] == key {
			return false
		}
	}
	if rs.nseen < len(rs.seen) {
		rs.seen[rs.nseen] = key
		rs.nseen++
	}
	if gapUsed {
		var d Decision
		t.restrOptions(k, &d, p)
		if hasOption(&d, rs.a) {
			rs.dead = false
			if t.rbAny(p) {
				rs.dead = !t.scriptCompletes(k, p, rs.a)
			}
			return true
		}
	}
	var order [MaxPerm]Slot
	n := t.battlefieldOrder(p, t.ctrlM[SeatIx(p)].and(t.occ), order[:], 0)
	for i := 0; i < n; i++ {
		sl := order[i]
		if !rs.gaps.has(sl) || t.perms[sl].flags&pfTapped != 0 {
			continue
		}
		if !rs.tick() { // the ability ask
			return false
		}
		if debugReflMutate != 3 && rs.try(k, t, reflStep{sl: sl}) {
			return true
		}
		if !rs.tick() { // "Add any color": the colour ask
			return false
		}
		for c := 0; c < 5; c++ {
			if rs.try(k, t, reflStep{sl: sl, ans: uint8(1 + c)}) {
				return true
			}
		}
		if debugReflMutate == 3 && rs.try(k, t, reflStep{sl: sl}) {
			return true
		}
		rc := uint8(0)
		if c := t.cardAt(sl); k.gen.has(c, gfManaRefl) {
			rc = uint8(t.reflColours(k, sl, c))
		}
		if bits.OnesCount8(rc) > 1 && !rs.tick() { // the reflected colour ask
			return false
		}
		for m := rc; m != 0; m &= m - 1 {
			if rs.try(k, t, reflStep{sl: sl, ans: uint8(6 + bits.TrailingZeros8(m))}) {
				return true
			}
		}
	}
	return false
}

package search

import (
	"cmp"
	"slices"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// gorgevocab.go: Options.GorgeVocab, the candidate vocabulary the search
// mirror compares with bots/azmcts. It is search policy, not a rules change:
// the kernel's decisions and their legal options are as without it, and a
// seat that does not set it searches as before. Two rules:
//
//   - priority: a cast gorge does not offer (gorgeDeclinesX) is no
//     candidate. declinedBot (at the root) and floatedCands (in a walk) say
//     what happens when it is the bot's answer.
//   - order: the candidates after the bot's are enumerated in gorge's order
//     (enumOrder), so a visit tie breaks, and the candidate limit cuts, the
//     same way: a target decision's, a pick's among hand cards, and a
//     priority decision's casts, ahead of its activations (azmcts lists its
//     payment casts first).
//   - keys: an object keeps its index in a walk's keys only when the root
//     decision names it (markSeen); every other object is keyed by its card,
//     and a walk's candidates sharing a key keep the first (dedups).

// gorgeDeclinesX reports whether, under GorgeVocab, priority option a of d is
// a cast charging a printed {X} that d's player's floating pool does not pay
// and that gorge's payment planner declines. The planner pays a plain cast
// from the hand or the command zone at its smallest X (CR 107.1b); any other
// {X} cost it declines (engine/rules/pay PlanCostDetail "cost:x"), so such a
// cast has no payment action, and gorge offers the plain cast option only
// when the pool pays (bots/azmcts paymentVocabulary then lists it). Judged: a plain, kicked or may-play cast
// that charges the mana cost. Any other mode bit (flashback, face, retrace,
// free, warp) or an alternative cost named in the target byte charges another
// cost and is not judged.
func (sr *Searcher) gorgeDeclinesX(s *dirac.State, d *dirac.Decision, a dirac.Action) bool {
	if !sr.Opts.GorgeVocab {
		return false
	}
	switch a.Kind() {
	case dirac.AkCast, dirac.AkCastCasualty, dirac.AkCastConspire:
	default:
		return false
	}
	// seat-ok: cast-mode bits (bit 0 kicked)
	if a.Mode()&^(1|dirac.FeatCastMayPlay) != 0 || a.Target() != 0 {
		return false
	}
	o := dirac.Obj(a.Source())
	if int(o) >= dirac.MaxObj {
		return false
	}
	cost, _ := s.FeatHandCost(d.Player, o)
	if cost.X == 0 {
		return false
	}
	if z := s.ObjZone(o); !sr.declinePlainX && a.Mode() == 0 && (z == kop.ZoneHand || z == kop.ZoneCommand) {
		// gorge's planner pays a plain {X} cast from the hand or the command
		// zone at its smallest announcement (rules planCastPaymentChecked,
		// CR 107.1b): the kernel's autopay surface offers it exactly when
		// gorge lists that payment action (dirac legal.go autopayPlansX)
		return false
	}
	return !s.FeatPoolPays(d.Player, o, a.Mode()&1) // seat-ok: the kicked bit
}

// declinedBot answers a root priority decision d whose bot answer
// gorgeDeclinesX rejects: the option standing in as the bot's. gorge's
// auto-pay bot reaches such a cast by floating mana by hand, an answer
// outside the vocabulary, and azmcts searches the root all the same, over the
// vocabulary without the tap, pass first (bots/azmcts Seat.DecideSearch
// tapReroot), as it does where its bot passes: pass stands in. With no second
// candidate neither seat searches, and the bot's move is played.
func declinedBot(d *dirac.Decision) (int, bool) {
	i := passIndex(d)
	return i, d.Options[i].Kind() == dirac.AkPass
}

// floatedCands fills pt for a walk's priority decision d whose bot answer bot
// gorgeDeclinesX rejects, false when d offers no pass. gorge's walk plays the
// bot's mana taps unsearched, then searches the next priority, where the pool
// pays the cast the bot answers with: that cast against the pass. The kernel
// has no mana taps, so the point is posed at once. It is an approximation: a
// cast the floated pool would pay as well is left out, and a pass here leaves
// the sources untapped, where gorge's stay tapped (passFloated, spentBot).
func floatedCands(d *dirac.Decision, bot int, pt *point) bool {
	i := passIndex(d)
	if d.Options[i].Kind() != dirac.AkPass {
		return false
	}
	var one [1]uint32
	for _, x := range [...]int{bot, i} {
		one[0] = uint32(d.Options[x])
		pt.addSeq(one[:])
	}
	pt.floated = true
	return true
}

// passFloated notes that world w passes the floated point pt at its decision
// (candidate idx is the pass): gorge's seat has tapped its sources for
// nothing.
func (w *world) passFloated(pt *point, idx int) {
	if pt.floated && dirac.Action(pt.acts[pt.off[idx]]).Kind() == dirac.AkPass {
		w.floatPass[w.d.Player] = w.s.Turn() + 1
	}
}

// spentBot is the bot's answer bot in world w, or the pass in its place when
// it is a cast gorgeDeclinesX rejects and the seat passed a floated point
// earlier in the turn: gorge's sources are still tapped, so its bot asks for
// no mana again.
func (sr *Searcher) spentBot(w *world, bot int) int {
	d := &w.d
	if !sr.Opts.GorgeVocab || d.Kind != dirac.DkPriority || w.floatPass[d.Player] != w.s.Turn()+1 || !sr.gorgeDeclinesX(&w.s, d, d.Options[bot]) {
		return bot
	}
	if i := passIndex(d); d.Options[i].Kind() == dirac.AkPass {
		return i
	}
	return bot
}

// enumOrder fills out[:d.N] with d's option indices in the order the
// candidates are enumerated: decision order, except that under GorgeVocab
// they follow gorgeRank. A decision with an option gorgeRank does not place
// keeps decision order.
func (sr *Searcher) enumOrder(s *dirac.State, d *dirac.Decision, out *[dirac.MaxOptions]uint16) {
	n := int(d.N)
	for i := range n {
		out[i] = uint16(i)
	}
	if !sr.Opts.GorgeVocab {
		return
	}
	var rank [dirac.MaxOptions]uint64
	for i := range n {
		r, ok := gorgeRank(s, d, d.Options[i])
		if !ok {
			return
		}
		rank[i] = r
	}
	slices.SortStableFunc(out[:n], func(a, b uint16) int { return cmp.Compare(rank[a], rank[b]) })
}

// gorgeRank is option a's place in gorge's order for d, false when gorge's
// order of it is not mirrored: a target (gorgeTargetRank), an attack pair
// (gorgeAttackRank), a pick of a card in a hand (the owner's hand order, as
// gorge's option list walks the zone), or a priority option
// (gorgePriorityRank).
func gorgeRank(s *dirac.State, d *dirac.Decision, a dirac.Action) (uint64, bool) {
	switch d.Kind {
	case dirac.DkTarget:
		return gorgeTargetRank(s, a)
	case dirac.DkAttackers:
		return gorgeAttackRank(s, d, a)
	case dirac.DkChoose:
		o := dirac.Obj(a.Source())
		if a.Kind() != dirac.AkChoose || int(o) >= dirac.MaxObj || s.ObjZone(o) != kop.ZoneHand {
			return 0, false
		}
		return uint64(s.ObjOwner(o))<<8 | uint64(s.FeatZoneIndex(o)), true
	case dirac.DkPriority:
		return gorgePriorityRank(s, a), true
	}
	return 0, false
}

// gorgePriorityRank places the casts first, in gorge's legal walk order (the
// hand, then the command zone, the graveyard and exile, each in zone order):
// azmcts lists its payment casts in that order, ahead of every other play
// (bots/azmcts paymentVocabulary). The rest follow in gorge's ability walk
// order (gorgeActivateRank); any other option keeps decision order behind
// them.
func gorgePriorityRank(s *dirac.State, a dirac.Action) uint64 {
	const other = uint64(1) << 40
	switch a.Kind() {
	case dirac.AkCast, dirac.AkCastCasualty, dirac.AkCastConspire:
		o := dirac.Obj(a.Source())
		if int(o) >= dirac.MaxObj {
			return other
		}
		var zone uint64
		switch s.ObjZone(o) {
		case kop.ZoneHand:
			zone = 0
		case kop.ZoneCommand:
			zone = 1
		case kop.ZoneGraveyard:
			zone = 2
		case kop.ZoneExile:
			zone = 3
		default:
			zone = 4
		}
		return zone<<32 | uint64(s.FeatZoneIndex(o))
	case dirac.AkActivate:
		if r, ok := gorgeActivateRank(s, a); ok {
			return other | r
		}
	}
	return other
}

// gorgeActivateRank is activation option a's place in gorge's ability walk:
// the battlefield, then the stack, the graveyard, the hand and exile; each
// zone's seats ascending, each object in zone order, each ability in index
// order (engine/rules/legal_walk_battlefield.go battlefieldWalk). The mode is
// the activated ability's index.
func gorgeActivateRank(s *dirac.State, a dirac.Action) (uint64, bool) {
	o := dirac.Obj(a.Source())
	if int(o) >= dirac.MaxObj {
		return 0, false
	}
	var zone uint64
	switch s.ObjZone(o) {
	case kop.ZoneBattlefield:
		zone = 0
	case kop.ZoneStack:
		zone = 1
	case kop.ZoneGraveyard:
		zone = 2
	case kop.ZoneHand:
		zone = 3
	case kop.ZoneExile:
		zone = 4
	default:
		return 0, false
	}
	seat, pos := s.ObjOwner(o), s.FeatZoneIndex(o)
	if s.ObjZone(o) == kop.ZoneBattlefield {
		seat = s.Controller(o)
		var buf [dirac.MaxPerm]dirac.Obj
		i := slices.Index(s.FeatBattlefield(seat, buf[:0]), o)
		if i < 0 {
			return 0, false
		}
		pos = uint8(i)
	}
	return zone<<36 | uint64(seat)<<34 | uint64(pos)<<26 | uint64(a.Mode())<<18, true
}

// gorgeTargetRank is target option a's place in gorge's census order, false
// when a names neither a player nor a battlefield permanent.
func gorgeTargetRank(s *dirac.State, a dirac.Action) (uint64, bool) {
	if a.Kind() != dirac.AkTarget {
		return 0, false
	}
	c := a.Target()
	if c >= dirac.PlayerTarget0 {
		p := uint64(c - dirac.PlayerTarget0) // code-ok: a seat's offset
		return p, p < uint64(s.NumSeats())
	}
	o := dirac.Obj(c)
	if int(o) >= dirac.MaxObj || s.ObjZone(o) != kop.ZoneBattlefield {
		return 0, false
	}
	p := s.Controller(o)
	var buf [dirac.MaxPerm]dirac.Obj
	i := slices.Index(s.FeatBattlefield(p, buf[:0]), o)
	return uint64(1+int(p))<<16 | uint64(i), i >= 0
}

// gorgeAttackRank is attack option a's place in gorge's attack order, false
// when a is not an attack pair (the kernel's closing AkDone, which gorge's
// declaration set does not pose, sorts last). gorge enumerates attacks
// defender-major (engine/rules/attack_cost.go attackOffersCompute): for each
// defender in ascending seat order, each attacker in the active player's
// battlefield order offers its player pair, then its planeswalker pairs, and
// the defender's battles follow every attacker. The rank packs that order:
// seat, then the player-or-walker block (attacker, then walker position with
// 0 for the player) before the battle block (battle position, then
// attacker).
func gorgeAttackRank(s *dirac.State, d *dirac.Decision, a dirac.Action) (uint64, bool) {
	if a.Kind() == dirac.AkDone {
		return ^uint64(0), true
	}
	if a.Kind() != dirac.AkAttack {
		return 0, false
	}
	atk, tgt := dirac.Obj(a.Source()), a.Target()
	if int(atk) >= dirac.MaxObj {
		return 0, false
	}
	var buf [dirac.MaxPerm]dirac.Obj
	ai := slices.Index(s.FeatBattlefield(d.Player, buf[:0]), atk)
	if ai < 0 {
		return 0, false
	}
	if tgt >= dirac.PlayerTarget0 {
		def := uint8(tgt - dirac.PlayerTarget0) // code-ok: a seat's offset
		if int(def) >= int(s.NumSeats()) {
			return 0, false
		}
		return uint64(def)<<18 | uint64(ai)<<9, true
	}
	o := dirac.Obj(tgt)
	if int(o) >= dirac.MaxObj || s.ObjZone(o) != kop.ZoneBattlefield {
		return 0, false
	}
	def := s.Controller(o)
	ti := slices.Index(s.FeatBattlefield(def, buf[:0]), o)
	if ti < 0 {
		return 0, false
	}
	types, _, _, _, ok := s.FeatViewTypes(o)
	if !ok {
		types = s.Table().Cards[s.ObjCard(o)].Types
	}
	if types&kop.TBattle != 0 {
		return uint64(def)<<18 | 1<<17 | uint64(ti)<<9 | uint64(ai), true
	}
	return uint64(def)<<18 | uint64(ai)<<9 | uint64(ti) + 1, true
}

// markSeen fills sr.seen, the objects a key names by object index rather than
// by card (objCode). That is every object the seat sees at the root, or under
// GorgeVocab every object an option of the root decision d names: azmcts keys
// a walk's candidates under NameKeys by observer reference only for the
// objects its root observation introduced (searchprobe ObserveDecision: the
// root decision's objects) and by card name otherwise, so two Swamps drawn
// before the root are one candidate in its walk.
func (sr *Searcher) markSeen(d *dirac.Decision) {
	n := sr.root.NumObjs()
	for o := 0; o < n; o++ {
		sr.seen[o] = !sr.Opts.GorgeVocab && !sr.root.Hidden(dirac.Obj(o), sr.seat)
	}
	// objects a simulation creates (tokens) are not the root's: clear what
	// an earlier, larger root left past n, or their keys name stale objects
	clear(sr.seen[n:])
	if !sr.Opts.GorgeVocab {
		return
	}
	for i := 0; i < int(d.N); i++ {
		a := d.Options[i]
		switch a.Kind() {
		case dirac.AkPlayLand, dirac.AkCast, dirac.AkActivate, dirac.AkAttack, dirac.AkBlock:
			sr.markObj(a.Source(), n)
		case dirac.AkChoose:
			if a.Source() != 0 { // actKey: a choose with source 0 names none
				sr.markObj(a.Source(), n)
			}
		}
		switch a.Kind() {
		case dirac.AkAttack, dirac.AkBlock, dirac.AkTarget:
			sr.markObj(a.Target(), n)
		}
	}
}

// markObj marks code seen when it is one of the root's n objects.
func (sr *Searcher) markObj(code dirac.TCode, n int) {
	if code < dirac.PlayerTarget0 && int(code) < n {
		sr.seen[code] = true
	}
}

// dedups reports whether a point's candidates sharing a key keep only the
// first (dedupKeys): an opponent's, whose objects are keyed by card, and under
// GorgeVocab the seat's own in a walk too, where markSeen keys the objects the
// root decision does not name by card (azmcts nameKeys).
func (sr *Searcher) dedups(opp bool) bool {
	return opp || sr.Opts.GorgeVocab && !sr.atRoot
}

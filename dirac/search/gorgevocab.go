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
// a cast charging a printed {X} that d's player's floating pool does not pay.
// gorge's payment planner declines every {X} cost (engine/rules/pay
// PlanCostDetail "cost:x"), so such a cast has no payment action, and gorge
// offers the plain cast option only when the pool pays (bots/azmcts
// paymentVocabulary then lists it). Judged: a plain, kicked or may-play cast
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
	return cost.X != 0 && !s.FeatPoolPays(d.Player, o, a.Mode()&1) // seat-ok: the kicked bit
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
	var rank [dirac.MaxOptions]uint32
	for i := range n {
		r, ok := gorgeRank(s, d.Kind, d.Options[i])
		if !ok {
			return
		}
		rank[i] = r
	}
	slices.SortStableFunc(out[:n], func(a, b uint16) int { return cmp.Compare(rank[a], rank[b]) })
}

// gorgeRank is option a's place in gorge's order for a decision of kind k,
// false when gorge's order of it is not mirrored: a target (gorgeTargetRank),
// a pick of a card in a hand (the owner's hand order, as gorge's option list
// walks the zone), or a priority option (gorgePriorityRank).
func gorgeRank(s *dirac.State, k dirac.DecisionKind, a dirac.Action) (uint32, bool) {
	switch k {
	case dirac.DkTarget:
		return gorgeTargetRank(s, a)
	case dirac.DkChoose:
		o := dirac.Obj(a.Source())
		if a.Kind() != dirac.AkChoose || int(o) >= dirac.MaxObj || s.ObjZone(o) != kop.ZoneHand {
			return 0, false
		}
		return uint32(s.ObjOwner(o))<<8 | uint32(s.FeatZoneIndex(o)), true
	case dirac.DkPriority:
		return gorgePriorityRank(s, a), true
	}
	return 0, false
}

// gorgePriorityRank places the casts first, in gorge's legal walk order (the
// hand, then the command zone, the graveyard and exile, each in zone order):
// azmcts lists its payment casts in that order, ahead of every other play
// (bots/azmcts paymentVocabulary). The other options keep decision order
// behind them; azmcts sorts those by their actions' encoding, which the
// kernel does not mirror.
func gorgePriorityRank(s *dirac.State, a dirac.Action) uint32 {
	const other = 5 << 16
	switch a.Kind() {
	case dirac.AkCast, dirac.AkCastCasualty, dirac.AkCastConspire:
	default:
		return other
	}
	o := dirac.Obj(a.Source())
	if int(o) >= dirac.MaxObj {
		return other
	}
	var zone uint32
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
	return zone<<16 | uint32(s.FeatZoneIndex(o))
}

// gorgeTargetRank is target option a's place in gorge's census order, false
// when a names neither a player nor a battlefield permanent.
func gorgeTargetRank(s *dirac.State, a dirac.Action) (uint32, bool) {
	if a.Kind() != dirac.AkTarget {
		return 0, false
	}
	c := a.Target()
	if c >= dirac.PlayerTarget0 {
		p := uint32(c - dirac.PlayerTarget0) // code-ok: a seat's offset
		return p, p < uint32(s.NumSeats())
	}
	o := dirac.Obj(c)
	if int(o) >= dirac.MaxObj || s.ObjZone(o) != kop.ZoneBattlefield {
		return 0, false
	}
	p := s.Controller(o)
	var buf [dirac.MaxPerm]dirac.Obj
	i := slices.Index(s.FeatBattlefield(p, buf[:0]), o)
	return uint32(1+int(p))<<16 | uint32(i), i >= 0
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

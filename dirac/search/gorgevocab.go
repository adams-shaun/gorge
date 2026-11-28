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
//     candidate. declinedBot says what happens when it is the bot's answer.
//   - targets: the candidates after the bot's are enumerated in gorge's
//     option order (enumOrder), so the candidate limit keeps the same ones.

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

// declinedBot answers a priority decision d whose bot answer gorgeDeclinesX
// rejects: the option standing in as the bot's, or false when d is not
// searched and the bot's cast is played. gorge's auto-pay bot reaches such a
// cast by floating mana by hand, an answer outside the vocabulary:
//
//   - at the root, azmcts searches the decision all the same, over the
//     vocabulary without the tap, pass first (bots/azmcts Seat.DecideSearch
//     tapReroot), as it does where its bot passes: pass stands in. With no
//     second candidate neither seat searches, and the bot's move is played.
//   - in a walk, a bot answer outside the vocabulary is played unsearched,
//     as a land play is, so the bot's cast is played.
func (sr *Searcher) declinedBot(d *dirac.Decision) (int, bool) {
	if !sr.rootBuild {
		return 0, false
	}
	i := passIndex(d)
	return i, d.Options[i].Kind() == dirac.AkPass
}

// enumOrder fills out[:d.N] with d's option indices in the order single
// enumerates them: decision order, except that under GorgeVocab a target
// decision over players and battlefield permanents alone follows gorge's
// census (engine/rules candidatesForLimitInto): the players in seat order,
// then each seat's permanents in seat order, each seat's in entry order. A
// decision with any other option keeps decision order.
func (sr *Searcher) enumOrder(s *dirac.State, d *dirac.Decision, out *[dirac.MaxOptions]uint16) {
	n := int(d.N)
	for i := range n {
		out[i] = uint16(i)
	}
	if !sr.Opts.GorgeVocab || d.Kind != dirac.DkTarget {
		return
	}
	var rank [dirac.MaxOptions]uint32
	for i := range n {
		r, ok := gorgeTargetRank(s, d.Options[i])
		if !ok {
			return
		}
		rank[i] = r
	}
	slices.SortStableFunc(out[:n], func(a, b uint16) int { return cmp.Compare(rank[a], rank[b]) })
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

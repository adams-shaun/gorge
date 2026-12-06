package rules

import (
	"fmt"
	"slices"

	"github.com/adams-shaun/gorge/engine/state"
)

// CR 702.19b: a trampler's controller assigns lethal damage to every blocker
// and then "can" assign the rest among the blockers and the player,
// planeswalker or battle the creature is attacking. That split is the
// attacking player's choice, so it is posed as the same CR 510.1c damage
// division the non-trample attacker gets, with the attacked recipient as one
// more bin after the blockers. A split is legal when it gives the attacked
// recipient nothing, or when every blocker holds at least its lethal damage
// (lethalDamageNeed: marked damage and a lethal deathtouch point counted). The
// first option is the assignment the engine made before it asked (each
// blocker its lethal in block order, the rest to the attacked recipient), so
// a seat that takes the first option plays as before; the other legal splits
// follow in lexicographic order of the shares (blockers in block order, then
// the attacked recipient), the order the non-trample division uses. dirac's
// TrampleSplitAt decodes the same index.

// trampleDivision reports whether attacker a's combat damage is divided as a
// trampler's: a has trample and at least one live blocker. hasDef is whether
// the attacked recipient is still there to take the excess
// (combatDefenderTarget); without it the split is a plain division among the
// blockers.
func (e *Engine) trampleDivision(a state.ObjID) (blockers []state.ObjID, lethal []int32, hasDef, ok bool) {
	o := e.G.Obj(a)
	if o == nil || !o.IsAttacking || e.isBandBlocker(a) || !e.hasKeywordH(a, kwhTrample) {
		return nil, nil, false, false
	}
	blockers = e.liveBlockers(o)
	if len(blockers) == 0 {
		return nil, nil, false, false
	}
	dt := e.hasKeywordH(a, kwhDeathtouch)
	lethal = make([]int32, len(blockers))
	for i, b := range blockers {
		lethal[i] = e.lethalDamageNeed(b, dt)
	}
	_, _, hasDef = e.combatDefenderTarget(o)
	return blockers, lethal, hasDef, true
}

// trampleDivisionCount is the number of legal splits of power: every split
// over the blockers alone, plus (with an attacked recipient) every split that
// gives each blocker its lethal and the recipient at least one point.
// Saturates at limit+1.
func trampleDivisionCount(power int32, lethal []int32, hasDef bool, limit int) int {
	n := compositions(power, len(lethal), limit)
	if hasDef {
		rest := power - 1
		for _, l := range lethal {
			rest -= l
		}
		if rest >= 0 {
			n += compositions(rest, len(lethal)+1, limit)
		}
	}
	if n > limit {
		return limit + 1
	}
	return n
}

// compositions is C(power+bins-1, bins-1), the number of ways power splits
// into bins nonnegative shares, saturating at limit+1.
func compositions(power int32, bins int, limit int) int {
	if power < 0 || bins < 1 {
		return 0
	}
	k := bins - 1
	total := int(power) + k
	if k > total-k {
		k = total - k
	}
	return compositionsCapped(total, k, limit)
}

// compositionsCapped is C(total, k) (k <= total-k), saturating at limit+1.
func compositionsCapped(total, k, limit int) int {
	res := int64(1)
	for i := 0; i < k; i++ {
		res = res * int64(total-i) / int64(i+1)
		if res > int64(limit) {
			return limit + 1
		}
	}
	return int(res)
}

// trampleDivisionOwed reports whether trampler a's controller is asked to
// divide its damage: more than one legal split, and few enough to list.
func (e *Engine) trampleDivisionOwed(a state.ObjID) bool {
	_, lethal, hasDef, ok := e.trampleDivision(a)
	if !ok {
		return false
	}
	n := trampleDivisionCount(e.combatDamageAmount(a), lethal, hasDef, e.divisionCap())
	return n > 1 && n <= e.divisionCap()
}

// trampleSplits lists the legal splits of power: the lethal-first assignment
// (trampleDefaultSplit) when it is one of them, then the rest in
// lexicographic order. One share per blocker, then (with hasDef) the attacked
// recipient's.
func trampleSplits(power int32, lethal []int32, hasDef bool) [][]int32 {
	lex := trampleSplitsLex(power, lethal, hasDef)
	def := trampleDefaultSplit(power, lethal, hasDef)
	for i, sp := range lex {
		if slices.Equal(sp, def) {
			return append([][]int32{sp}, append(lex[:i:i], lex[i+1:]...)...)
		}
	}
	return lex
}

// trampleDefaultSplit is the assignment the engine made before it asked: each
// blocker in block order gets its lethal (or what is left), and the rest goes
// to the attacked recipient. Without a recipient its last share is what the
// blockers leave, which is no legal split when anything is left.
func trampleDefaultSplit(power int32, lethal []int32, hasDef bool) []int32 {
	n := len(lethal)
	out := make([]int32, n, n+1)
	rem := power
	for i, l := range lethal {
		out[i] = min(l, rem)
		rem -= out[i]
	}
	if hasDef {
		return append(out, rem)
	}
	if rem > 0 {
		return nil
	}
	return out
}

// trampleSplitsLex lists the legal splits of power in lexicographic order.
func trampleSplitsLex(power int32, lethal []int32, hasDef bool) [][]int32 {
	n := len(lethal)
	bins := n
	if hasDef {
		bins++
	}
	var out [][]int32
	cur := make([]int32, 0, bins)
	var rec func(remaining int32)
	rec = func(remaining int32) {
		if len(cur) == bins-1 {
			cur = append(cur, remaining)
			if legalTrampleSplit(cur, lethal, hasDef) {
				out = append(out, append([]int32(nil), cur...))
			}
			cur = cur[:len(cur)-1]
			return
		}
		for v := int32(0); v <= remaining; v++ {
			cur = append(cur, v)
			rec(remaining - v)
			cur = cur[:len(cur)-1]
		}
	}
	rec(power)
	return out
}

// legalTrampleSplit: the attacked recipient (the last share, with hasDef) takes
// a point only when every blocker holds its lethal.
func legalTrampleSplit(sp, lethal []int32, hasDef bool) bool {
	if !hasDef || sp[len(lethal)] == 0 {
		return true
	}
	for i, l := range lethal {
		if sp[i] < l {
			return false
		}
	}
	return true
}

// trampleRecipientLabel names the attacked recipient in a division label.
func (e *Engine) trampleRecipientLabel(a state.ObjID) string {
	tp, to, ok := e.combatDefenderTarget(e.G.Obj(a))
	if !ok {
		return "nothing"
	}
	if to != 0 {
		return e.G.Obj(to).Face().Name
	}
	return fmt.Sprintf("player %d", tp)
}

// DivisionRecipient is one bin of a pending combat damage division: an object
// (a blocker, a blocked attacker, or the planeswalker or battle a trampler
// attacks), or with Obj 0 the player Player.
type DivisionRecipient struct {
	Obj    state.ObjID
	Player state.PlayerID
}

// PendingCombatDivision returns the pending combat damage division's bins and
// its option table: option i of the pending decision gives Splits[i][j] damage
// to Recipients[j]. ok is false when no combat damage division is pending. It
// is read-only, for clients that pose the division one point at a time.
func (e *Engine) PendingCombatDivision() (recipients []DivisionRecipient, splits [][]int32, ok bool) {
	if e.pending == nil || e.choosing != chooseDamageDivision || e.combatRound.askAttacker == 0 {
		return nil, nil, false
	}
	a := e.combatRound.askAttacker
	for _, id := range e.divisionRecipients(a) {
		recipients = append(recipients, DivisionRecipient{Obj: id, Player: e.G.Obj(id).Controller})
	}
	if _, _, hasDef, tr := e.trampleDivision(a); tr && hasDef {
		tp, to, _ := e.combatDefenderTarget(e.G.Obj(a))
		r := DivisionRecipient{Obj: to, Player: tp}
		if to != 0 {
			r.Player = e.G.Obj(to).Controller
		}
		recipients = append(recipients, r)
	}
	for _, sp := range e.combatRound.askOptions {
		splits = append(splits, append([]int32(nil), sp...))
	}
	return recipients, splits, true
}

// PendingTrampleDivision reports whether the pending decision is a trampler's
// combat damage division (CR 702.19b), whose option 0 is the lethal-first
// default assignment (trampleSplits).
func (e *Engine) PendingTrampleDivision() bool {
	if e.pending == nil || e.choosing != chooseDamageDivision || e.combatRound.askAttacker == 0 {
		return false
	}
	_, _, _, ok := e.trampleDivision(e.combatRound.askAttacker)
	return ok
}

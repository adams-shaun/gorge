package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// StatCantChangeLife: "your life total can't change" (CR 119.7, 119.8;
// Teferi's Protection's emblem, kgen lower_effectcantchangelife.go). It binds
// its controller (kop.StRaiseYou on this kind), the opponents (StBanOpp) or every player. While
// it functions:
//
//   - no life is gained: playerBanned reads it as a StatCantGainLife ban
//     (gainLife and the gain asks);
//   - no life is lost: loseLife skips the loss, whatever caused it (a
//     lose-life op, a set-life or exchange delta, damage). Damage is still
//     dealt (CR 120.3a): its events, lifelink and triggers are the damage
//     sites' own, only the loss is skipped;
//   - no positive life can be paid (CR 119.4, 119.8): every payment read takes
//     the life total through payLife, which is at most 0 for the player, so
//     a positive life part is unpayable and 0 life stays payable (gorge
//     pay.Eval.LifePaymentForbidden: the solver prices the payer at 0 life).
//     Pain (a mana source's damage) is no payment and keeps the real total,
//     as gorge's planner does.

// DebugCantChangeLifeNoLossBan is TestCantChangeLifeMutation's loss switch:
// the static stops no life loss.
var DebugCantChangeLifeNoLossBan bool

// DebugCantChangeLifeNoPayBan is TestCantChangeLifeMutation's pay switch: the
// payment readers see the real life total under the static.
var DebugCantChangeLifeNoPayBan bool

// useCantChangeLife: some card or emblem of the table carries the static.
var useCantChangeLife = newGenUse(func(t *kop.Table) bool { return tableHasStatic(t, kop.StatCantChangeLife) })

// lifeLocked reports that a functioning StatCantChangeLife static binds p.
func (s *State) lifeLocked(k *prep, p uint8) bool {
	if k.gen == nil || !k.gen.uses.has(useCantChangeLife) {
		return false
	}
	hit := false
	s.eachStatic(k, func(st statSrc) bool {
		if st.a.Kind == kop.AbStatic && st.a.Static.Kind == kop.StatCantChangeLife &&
			(st.a.Static.StFlags&kop.StBanOpp == 0 || st.ctrl != p) &&
			(st.a.Static.StFlags&kop.StRaiseYou == 0 || st.ctrl == p) &&
			s.statCond(k, st) {
			hit = true
			return false
		}
		return true
	})
	return hit
}

// lossLocked reports that p's life loss is skipped (loseLife).
func (s *State) lossLocked(k *prep, p uint8) bool {
	return !DebugCantChangeLifeNoLossBan && s.lifeLocked(k, p)
}

// payLife is p's life total as a payment reads it: at most 0 while a
// CantChangeLife static binds p, so no positive life can be paid.
func (s *State) payLife(k *prep, p uint8) int {
	l := int(s.pl[p].life)
	if l > 0 && !DebugCantChangeLifeNoPayBan && s.lifeLocked(k, p) {
		return 0
	}
	return l
}

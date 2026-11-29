package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// ctrRemoveRepeatUnits is availPotentialFor's fold arm for a repeatable
// counter-removal mana ability (kop.CtrRemoveManaAb: Iceberg's "Remove an ice
// counter from Iceberg: Add {C}", no {T}). It is activated again while its
// source still holds Cost.N counters (CR 605.3a, 601.2g), so the walk's one
// admission undercounts it: two ice counters make {C}{C}. Each further
// floor(counters/Cost.N)-1 activation adds the production to the over-bound
// fold and, on the census, a unit of its own, so an X-bound sweep reading the
// per-tap record (xBoundPayable's potUnitsAvail) prices them too. gorge's
// bound folds the same repeats (rules potential_repeat_fee.go
// addPotentialCounterRepeat). An any-colour production is the fold's open
// already and adds nothing here, as tapXRepeatUnits leaves it.
func (s *State) ctrRemoveRepeatUnits(sl Slot, ab *kop.Ability, abDrop uint8, cen *potCensus, fold func(Slot, uint8, uint8)) {
	if !kop.CtrRemoveManaAb(ab) || ab.ManaColors == kop.ColAny {
		return
	}
	repeats := s.perms[sl].ctrN(s, int(ab.Cost.Ctr)) / int(ab.Cost.N)
	if repeats < 2 {
		return
	}
	m := uint8(ab.ManaColors) &^ abDrop
	if m == 0 {
		return
	}
	extra := uint8(min((repeats-1)*max(int(ab.ManaN), 1), 255))
	if cen.on {
		recordPotUnit(&cen.units, &cen.n, m, extra, cen.pain, false)
	}
	fold(sl, m, extra)
}

// ctrRepeatChain copies the prefix search's chain order into out, a
// repeatable counter-removal gap (kop.CtrRemoveManaAb with no plain {T} first
// ability: Iceberg) once per activation its counters fund. gorge's search
// (scriptSearch.activations) re-offers such a source at its own battlefield
// position after each activation (it has no {T}, so pathPaidTap never prunes
// it), so its leftmost line activates it until the counters run out before the
// next gap (CR 605.3a, 601.2g): Iceberg holding two ice counters beside a land
// pays its own {3}. Every other gap keeps one place. A chain past out's length
// is cut there; ctrScript's node budget ends it sooner.
func (s *State) ctrRepeatChain(k *prep, order []Slot, ctr slotMask, out []Slot) int {
	m := 0
	for _, sl := range order {
		reps := 1
		if ctr.has(sl) {
			c := s.cardAt(sl)
			if a := k.ctrAbOf(c); a != nil && kop.CtrRemoveManaAb(a) && k.ctrFirstN(c) == 0 {
				reps = max(s.perms[sl].ctrN(s, int(a.Cost.Ctr))/int(a.Cost.N), 1)
			}
		}
		for range reps {
			if m == len(out) {
				return m
			}
			out[m] = sl
			m++
		}
	}
	return m
}

package dirac

// deadFundsGate reports whether the filter search may walk its dead gaps
// (the sources gapSpendableMask dropped) as covered funding sources.
//
// gorge drops such a source from the census gaps only (scriptSpendableGaps),
// so its prefix search's funding pass walks it like any covered source
// (scriptSearch.visit; coveredSpendable keeps a creature, or a source that can
// pay a census gap's fee). Its mana may pay a filter's activation fee, an
// activated ability's payment, even when the play may not spend it (Hydraulic
// Helper's {U}, which can't be spent to cast a nonartifact spell, paying
// Surveillance Room's {1} for Captain America, Living Legend's {U}; CR 106.6,
// 605.3b).
//
// gorge runs that search only when its relaxed proof pays the play
// (potentialCensusFallback), and that proof never spends the dropped
// source's mana: it charges each paid gap's fee to the play's own payment,
// which the restriction refuses (paymentPlanRelaxProof). The kernel's gaps
// walk counts the restricted unit (availScript), so the gate re-reads it with
// the dead gaps tapped: only a play that walk still lists may use them. Where
// it does not (Hydraulic Helper beside two Omni-Cheese Pizzas and one Island,
// for Lightning Strike's {1}{R}), gorge proves the play insufficient and the
// dead gaps keep funding nothing. With no dead gap the gate stays shut.
func (s *State) deadFundsGate(k *prep, a Action, dead slotMask) bool {
	if !dead.any() {
		return false
	}
	t := s.fork()
	defer s.unfork()
	for b := dead; b.any(); b = b.rest() {
		t.perms[b.first()].flags |= pfTapped
	}
	return t.relaxedWalkLists(k, a)
}

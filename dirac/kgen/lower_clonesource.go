package kgen

// cloneSourceBodied: the source of a Clone with no CloneTarget$ becomes the
// copy (CR 707.2), so it must be a permanent the kernel's copy layers can
// re-base: a creature or planeswalker, or a land (CR 613.2a: layer 1 rewrites
// every copiable value, its card types among them, so a land copying a
// creature or an artifact stops being a land): Shore Leave Planet (Thespian's
// Stage, The Mycosynth Gardens and Hall of Echoes refuse narrower). A land in the
// graveyard is one too, for a graveyard card's copy (Shifting Woodland,
// lower_clonecard.go). A non-creature artifact source (Mirror of the
// Forebears, Mizzium Transreliquat) is in no lockstep pool and an
// enchantment one (Court of Vantress) has no kernel copy: both refuse.
func (lc *lowerCtx) cloneSourceBodied(ps *params) error {
	artifact := false
	for _, t := range lc.face.Types {
		switch t {
		case "Creature", "Planeswalker":
			return nil
		case "Land":
			if _, ok := ps.get("GainThisAbility"); ok {
				// Thespian's Stage: gorge's fold (events apply_copy.go) reads
				// "this ability" off the becomer's face as it is at
				// resolution, so a copy whose face changed while the ability
				// waited (its Shore Leave Planet ability in response) keeps
				// nothing; the kernel keeps the resolved ability (CR 707.9b,
				// 113.7a)
				return refuse("Clone: a land source's GainThisAbility$, which gorge reads off the becomer's face at resolution")
			}
			return lc.cloneSourceXTarget(ps)
		case "Artifact":
			artifact = true
		}
	}
	if artifact {
		return refuse("Clone: the source is a non-creature artifact (no lockstep pool)")
	}
	return refuse("Clone: the source is not a creature, planeswalker or land")
}

// cloneSourceXTarget refuses a land source's template target whose bound is
// an SVar (The Mycosynth Gardens' cmcEQX, X the paid {X}): gorge offers the
// activation only when some X the controller can pay has a legal target
// (CR 601.2b-c: X is announced before targets), and the kernel's priority
// walk tests the target filter without an X it could afford, so it offers
// the ability where gorge does not.
func (lc *lowerCtx) cloneSourceXTarget(ps *params) error {
	v, ok := ps.get("ValidTgts")
	if !ok {
		return nil
	}
	f, err := lc.filter(v)
	if err != nil {
		return err
	}
	for _, c := range f.Clauses {
		if c.CmpX != "" {
			return refuse("Clone: a land source's target is bounded by %s, which the kernel's walk offers without an affordable X", c.CmpX)
		}
	}
	return nil
}

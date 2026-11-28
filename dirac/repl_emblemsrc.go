package dirac

// emblemSrc reports whether c, a damage source with no battlefield slot, is
// the source of the resolving emblem ability: an emblem's triggered ability
// runs as the creating card's latent copy (triggers_gen.go fireEmblemsAmt),
// but its source is the emblem, which has no characteristics (CR 114.3; gorge
// state.Object.EmblemSource, engine/effects/damage.go newDamageRider). So the
// emblem's damage reads no colour and no keyword of the creating card. A timed
// Effect stored as an emblem is not marked: its damage is the card's.
//
// The entry is the resolving one, else the one being built (curEntry), so an
// emblem trigger's targets are also judged against the emblem, never the
// creating card (gorge rules.abilityHost; legal_gen.go tgtSource).
func (s *State) emblemSrc(k *prep, c CardID) bool {
	e := s.curEntry()
	if e == nil || e.kind == seSpell || e.card != c {
		return false
	}
	abs := k.t.Cards[c].Abilities
	return int(e.ab) < len(abs) && abs[e.ab].EmblemSrc
}

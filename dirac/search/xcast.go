package search

import "github.com/adams-shaun/gorge/dirac"

// gorgeDeclinesX reports whether a is a cast whose mana cost has {X}, paid as
// printed: gorge's payment planner declines every {X} cost
// (engine/rules/pay.PlanCostDetail "cost:x"), so azmcts has no payment cast
// for it and its auto-pay vocabulary never holds it (bots/azmcts
// paymentVocabulary). priorityCands leaves such a cast out of its candidates.
// When it is the kernel bot's answer, gorge's bot either passes (the answer
// azmcts then searches first) or floats mana outside the vocabulary (the
// decision unsearched); priorityCands takes pass as the bot's answer, and a
// decision left with pass alone is unsearched (fewer than two candidates), so
// the kernel bot's cast is played. A flashback or face cast (mode bits 1 and
// 2) pays another cost and is not judged here.
func gorgeDeclinesX(s *dirac.State, d *dirac.Decision, a dirac.Action) bool {
	switch a.Kind() {
	case dirac.AkCast, dirac.AkCastCasualty, dirac.AkCastConspire:
	default:
		return false
	}
	if a.Mode()&6 != 0 {
		return false
	}
	o := dirac.Obj(a.Source())
	if int(o) >= dirac.MaxObj {
		return false
	}
	cost, _ := s.FeatHandCost(d.Player, o)
	return cost.X != 0
}

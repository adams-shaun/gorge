package kgen

import (
	"strings"
	"testing"
)

// TestCloneSourceShapes: a Clone whose becomer is a land source lowers
// (lower_clonesource.go cloneSourceBodied, CR 707.2): Shore Leave Planet's
// until-end-of-turn copy with its exceptions (CR 707.9b). Hall of Echoes
// keeps the narrower refusal of its chained legend-rule effect, The
// Mycosynth Gardens that of its target bound to the paid X, Thespian's Stage
// that of its kept ability (a gorge defect), a non-creature artifact source
// and a non-land one keep theirs.
func TestCloneSourceShapes(t *testing.T) {
	c := lowerNamedCard(t, "Shore Leave Planet")
	if len(c.Refusals) != 0 {
		t.Errorf("Shore Leave Planet refusals = %v, want none", c.Refusals)
	}
	if !cloneSourceHasExceptions(c) {
		t.Errorf("Shore Leave Planet overrides = %+v, want the non-legendary Robot artifact exception", c.overrides)
	}
	for name, want := range map[string]string{
		"Hall of Echoes":          "IgnoreLegendRule",
		"Thespian's Stage":        "GainThisAbility$, which gorge reads off the becomer's face",
		"The Mycosynth Gardens":   "target is bounded by X",
		"Mizzium Transreliquat":   "the source is a non-creature artifact",
		"Mirage Mirror":           "the source is a non-creature artifact",
		"Shapeshifter's Marrow":   "the source is not a creature, planeswalker or land",
		"Mirror of the Forebears": "the source is a non-creature artifact",
	} {
		c := lowerNamedCard(t, name)
		found := false
		for _, r := range c.Refusals {
			found = found || strings.Contains(r.Reason, want)
		}
		if !found {
			t.Errorf("%s refusals = %v, want one naming %q", name, c.Refusals, want)
		}
	}
}

func cloneSourceHasExceptions(c *lCard) bool {
	for _, o := range c.overrides {
		if o.RemoveLegendary && o.AddTypes != 0 && len(o.AddSubtypes) == 1 && o.AddSubtypes[0] == "Robot" {
			return true
		}
	}
	return false
}

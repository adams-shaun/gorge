package kgen

import (
	"strings"
	"testing"
)

// TestCopyTriggeringAbilityShapes: the AbilityCast "copy that ability"
// triggers of every ValidSA$ class lower (CR 707.10, 707.10c), not only
// Ertha Jo's TrigAbCastAny line: Illusionist's Bracers and Battlemage's
// Bracers (SpellAbility.!ManaAbility of the equipped creature), Rings of
// Brighthearth (SpellAbility.!ManaAbility you activate) and Chandra's
// Regulator (Activated.Loyalty of a Chandra), and through the same arm
// Kurkesh, Onakke Ancient (an artifact's activations) and Rowan's Talent (the
// enchanted planeswalker's loyalty abilities). Each copies the triggering
// ability with the new-target election (CopyAbility of the triggered ref).
func TestCopyTriggeringAbilityShapes(t *testing.T) {
	names := []string{"Illusionist's Bracers", "Rings of Brighthearth", "Battlemage's Bracers", "Chandra's Regulator", "Kurkesh, Onakke Ancient", "Rowan's Talent"}
	lw := lowerNamedPool(t, names)
	if len(lw.cards) != len(names) {
		t.Fatalf("lowered %d cards, want %d", len(lw.cards), len(names))
	}
	for _, c := range lw.cards {
		for _, r := range c.Refusals {
			t.Errorf("%s refused: %s", c.Name, r.Reason)
		}
		var sb strings.Builder
		dumpLIR(&sb, c)
		d := sb.String()
		if !strings.Contains(d, "trigger AbilityCast") {
			t.Errorf("%s: LIR has no AbilityCast trigger:\n%s", c.Name, d)
		}
		if !strings.Contains(d, "CopyAbility") {
			t.Errorf("%s: LIR lacks the CopyAbility of the triggering ability:\n%s", c.Name, d)
		}
	}
}

package scripts

// Invariant 13's second half, read as text from AGENTS.md and invariants.md: a gorge fix that states its ground is
// refused around, never reverted. A seat that cannot read that rule may revert a correct rules fix.

import (
	"os"
	"strings"
	"testing"
)

func TestInvariant13Text(t *testing.T) {
	t.Parallel()
	// Lines are joined with single spaces and indentation is dropped, so a phrase may wrap inside a bullet.
	joined := func(path string) string {
		return strings.Join(strings.Fields(readText(t, path)), " ")
	}
	agents := joined("../AGENTS.md")
	invariants := joined("../docs/agents/invariants.md")
	for _, want := range []string{
		"is never reverted because dirac diverges from it",
		"refuses the diverging cards by name until it follows",
	} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md does not say %q", want)
		}
		if !strings.Contains(invariants, want) {
			t.Errorf("invariants.md does not say %q", want)
		}
	}
	for _, script := range []string{"scripts/refuse-on-red.sh", "scripts/oracle-refuse-instead.sh"} {
		if !strings.Contains(invariants, script) {
			t.Errorf("invariants.md does not name %s", script)
		}
		if _, err := os.Stat("../" + script); err != nil {
			t.Errorf("invariants.md names %s: %v", script, err)
		}
	}
}

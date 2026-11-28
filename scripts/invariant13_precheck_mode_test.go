package scripts

// Invariant 13's "Enforced by" says what a plain scripts/pr-precheck.sh run does with refusals; that has to match
// the mode the precheck actually calls scripts/refuse-on-red.sh in (REFUSE_ON_RED defaults to report there).

import (
	"regexp"
	"strings"
	"testing"
)

func TestInvariant13PrecheckMode(t *testing.T) {
	t.Parallel()
	precheck := readText(t, "pr-precheck.sh")
	call := `bash scripts/refuse-on-red.sh "$base"`
	if !strings.Contains(precheck, call) {
		t.Fatalf("pr-precheck.sh does not call %s", call)
	}
	applies := regexp.MustCompile(`(?m)^[^#\n]*REFUSE_ON_RED=apply`).MatchString(precheck)
	inv := strings.Join(strings.Fields(readText(t, "../docs/agents/invariants.md")), " ")
	start := strings.Index(inv, "### 13.")
	end := strings.Index(inv, "## Contributor guidelines")
	if start < 0 || end < start {
		t.Fatalf("invariants.md: section 13 not found (start %d, end %d)", start, end)
	}
	sec := inv[start:end]
	const writes = "writes the refusals before the push"
	const reports = "reports the refusals before the push"
	switch {
	case applies && !strings.Contains(sec, writes):
		t.Errorf("pr-precheck.sh runs refuse-on-red in apply mode, but section 13 does not say %q", writes)
	case !applies && strings.Contains(sec, writes):
		t.Errorf("pr-precheck.sh runs refuse-on-red report-only, but section 13 says %q", writes)
	case !applies && !(strings.Contains(sec, reports) && strings.Contains(sec, "REFUSE_ON_RED=apply")):
		t.Errorf("pr-precheck.sh runs refuse-on-red report-only; section 13 must say %q and name REFUSE_ON_RED=apply", reports)
	}
}

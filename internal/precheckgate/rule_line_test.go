package precheckgate

// An engine behaviour change must state its ground in a commit message (Rule: CR <n>, Oracle: <src> <ref>, or
// Rule: none (<reason>)); refuse-on-red.sh reads the same line. pr-precheck.sh's rule_line_missing() is read back out
// and run on fake file lists and messages; the step that applies it must run before the heavy steps.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readPrecheck(t *testing.T) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "pr-precheck.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return string(script)
}

// ruleLineMissing runs the script's rule_line_missing under pipefail (as the script does) and reports its verdict.
func ruleLineMissing(t *testing.T, files, msgs string) bool {
	t.Helper()
	m := regexp.MustCompile(`(?ms)^rule_line_missing\(\) \{\n(.*?)^\}\n`).FindStringSubmatch(readPrecheck(t))
	if m == nil {
		t.Fatal("scripts/pr-precheck.sh has no rule_line_missing() function")
	}
	cmd := exec.Command("bash", "-c", "set -uo pipefail\nrule_line_missing() {\n"+m[1]+"\n}\nrule_line_missing \"$1\"", "x", msgs)
	cmd.Stdin = strings.NewReader(files)
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return false
	default:
		t.Fatalf("rule_line_missing: %v", err)
		return false
	}
}

func TestRuleLineMissing(t *testing.T) {
	const eng = "engine/rules/x.go\n"
	for _, c := range []struct {
		name, files, msgs string
		want              bool
	}{
		{"no line", eng, "fix(rules): a thing\n", true},
		{"rule cr", eng, "fix(rules): a thing\n\nRule: CR 603.2e\n", false},
		{"oracle forge", eng, "fix(rules): a thing\n\nOracle: forge scenarios/x.json\n", false},
		{"rule none", eng, "refactor(rules): a thing\n\nRule: none (refactor)\n", false},
		{"indented", eng, "fix(rules): a thing\n\n    Rule: CR 702.19b\n", false},
		{"no ground", eng, "fix(rules): a thing\n\nRule: see the brief\n", true},
		{"test only", "engine/rules/x_test.go\n", "test(rules): a thing\n", false},
		{"dirac only", "dirac/kernel.go\n", "fix(dirac): a thing\n", false},
		{"empty list", "", "chore: nothing\n", false},
		{"test and non-test", "engine/rules/x_test.go\nengine/effects/y.go\n", "fix: a thing\n", true},
		// Many engine paths: the function must not lose its verdict to SIGPIPE under pipefail.
		{"large list", strings.Repeat("engine/rules/some_long_file_name_here.go\n", 5000), "fix: a thing\n", true},
	} {
		if got := ruleLineMissing(t, c.files, c.msgs); got != c.want {
			t.Errorf("%s: rule_line_missing = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRuleLineStep(t *testing.T) {
	s := readPrecheck(t)
	for _, want := range []string{
		"\nRULE_LINE_FROM=2026-12-06\n",
		`pr-precheck: note: an engine change with no Rule: or Oracle: line in its commit messages (fails from 2026-12-06)`,
		`fail "rule line: a non-test change under engine/ needs 'Rule: CR <number>', 'Oracle: <forge|xmage|ruling> <reference>' or 'Rule: none (<reason>)' in a commit message"`,
		`[[ "$today" < "$RULE_LINE_FROM" ]]`,
		`rule_line_missing "$msgs" <<<"$files"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("scripts/pr-precheck.sh lacks %q", want)
		}
	}
	gofmt := strings.Index(s, `fail "gofmt:`)
	step := strings.Index(s, `files=$(git diff --name-only "$base"...HEAD)`)
	heads := strings.Index(s, "\nheads_gate() {")
	if gofmt < 0 || step < 0 || heads < 0 || !(gofmt < step && step < heads) {
		t.Errorf("the rule-line step must sit after the gofmt step and before heads_gate (gofmt %d, step %d, heads_gate %d)", gofmt, step, heads)
	}
	// The stamp key covers the ground lines, so a diff stamped during the report-only week is checked again.
	if !regexp.MustCompile(`(?s)own_key=\$\(\{ git diff --binary "\$base"\.\.\.HEAD; git log --format=%B "\$base"\.\.HEAD \| grep -E '[^']*\(Rule\|Oracle\):' \|\| true; \} \| sha256sum`).MatchString(s) {
		t.Error("own_key must hash the diff followed by the commit messages' Rule:/Oracle: lines")
	}
}

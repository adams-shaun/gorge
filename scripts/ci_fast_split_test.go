package scripts

// ci-fast-split.sh balances the fast job's two `go test` halves on measured -short cost (scripts/ci-fast.sh), so it
// must partition the selection exactly: both halves together are the input, every package in one half, no dupes,
// deterministic. Round-robin (the previous placement) satisfied that but ignored cost and put the two heaviest
// packages in one half. These tests hold the partition and the heaviest-apart property, and the table's format.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fastSplit runs ci-fast-split.sh with a synthetic table and selection. cwd is the scripts package directory, so
// the script resolves relative to the test's own directory just as ci-fast.sh invokes it.
func fastSplit(t *testing.T, times, list, half string) []string {
	t.Helper()
	tf := filepath.Join(t.TempDir(), "times.tsv")
	if err := os.WriteFile(tf, []byte(times), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "ci-fast-split.sh", half, list)
	cmd.Env = append(os.Environ(), "CI_FAST_TIMES="+tf)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ci-fast-split.sh %s: %v", half, err)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			got = append(got, l)
		}
	}
	return got
}

func fastSplitBoth(t *testing.T, times string, selection []string) (a, b []string) {
	t.Helper()
	list := filepath.Join(t.TempDir(), "sel.txt")
	if err := os.WriteFile(list, []byte(strings.Join(selection, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return fastSplit(t, times, list, "a"), fastSplit(t, times, list, "b")
}

func TestCIFastSplitPartitionsExactly(t *testing.T) {
	times := "# synthetic\n./heavyA\t60\n./heavyB\t50\n./light\t1\n"
	sel := []string{"./heavyA", "./heavyB", "./light", "./unmeasured", "./alsoUnmeasured"}
	a, b := fastSplitBoth(t, times, sel)

	seen := map[string]int{}
	for _, p := range append(append([]string{}, a...), b...) {
		seen[p]++
	}
	if len(seen) != len(sel) {
		t.Fatalf("halves cover %d packages, selection has %d: a=%v b=%v", len(seen), len(sel), a, b)
	}
	for _, p := range sel {
		if seen[p] != 1 {
			t.Errorf("%q appears %d times across the halves (want exactly 1): a=%v b=%v", p, seen[p], a, b)
		}
	}
}

func TestCIFastSplitSeparatesTheHeaviest(t *testing.T) {
	// Round-robin over the sorted selection put ./dirac and ./dirac/shadow in one half; the cost placement must
	// put the two heaviest apart.
	times := "./dirac\t64\n./dirac/shadow\t57\n./small1\t2\n./small2\t2\n"
	sel := []string{"./dirac", "./dirac/shadow", "./small1", "./small2"}
	a, b := fastSplitBoth(t, times, sel)

	in := func(half []string, p string) bool {
		for _, x := range half {
			if x == p {
				return true
			}
		}
		return false
	}
	if in(a, "./dirac") == in(a, "./dirac/shadow") {
		t.Fatalf("the two heaviest landed in the same half: a=%v b=%v", a, b)
	}
	if len(a) == 0 || len(b) == 0 {
		t.Fatalf("a half is empty: a=%v b=%v", a, b)
	}
}

func TestCIFastSplitIsDeterministic(t *testing.T) {
	times := "./p1\t30\n./p2\t20\n./p3\t10\n./p4\t5\n"
	sel := []string{"./p4", "./p2", "./p1", "./p3"} // unsorted input: the placement sorts by weight
	a1, b1 := fastSplitBoth(t, times, sel)
	a2, b2 := fastSplitBoth(t, times, sel)
	if strings.Join(a1, ",") != strings.Join(a2, ",") || strings.Join(b1, ",") != strings.Join(b2, ",") {
		t.Fatalf("placement is not deterministic: %v/%v then %v/%v", a1, b1, a2, b2)
	}
}

func TestCIFastTimesTableIsWellFormed(t *testing.T) {
	b, err := os.ReadFile("ci-fast-times.tsv")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 2 {
			t.Fatalf("row %q is not <pkg>\\t<seconds>", line)
		}
		if !strings.HasPrefix(f[0], "./") {
			t.Errorf("package %q is not a ./ selection path", f[0])
		}
		if seen[f[0]] {
			t.Errorf("duplicate package %q", f[0])
		}
		seen[f[0]] = true
		v, err := strconv.ParseFloat(f[1], 64)
		if err != nil || v < 0 {
			t.Errorf("%q has a bad weight %q", f[0], f[1])
		}
		n++
	}
	if n == 0 {
		t.Fatal("ci-fast-times.tsv has no rows")
	}
}

func TestCIFastUsesTheCostSplit(t *testing.T) {
	// Wiring: ci-fast.sh must call ci-fast-split.sh for both halves, not the old round-robin awk.
	sh := readText(t, "ci-fast.sh")
	for _, want := range []string{`ci-fast-split.sh" a -`, `ci-fast-split.sh" b -`} {
		if !strings.Contains(sh, want) {
			t.Errorf("ci-fast.sh does not run the cost split (%q)", want)
		}
	}
	if strings.Contains(sh, "NR % 2 == 1") {
		t.Error("ci-fast.sh still deals the halves round-robin")
	}
}

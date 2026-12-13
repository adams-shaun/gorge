package scripts

// pr-dirac-invariant.sh runs two dirac invariants on a diff that can break them; when the fast batch's own
// selection already ran ./dirac whole it must not run them a second time (a different -run key, so the Go cache
// does not absorb it), and when it did not it must still run them. These tests hold the skip against the selection
// file and the fallback that keeps the gate when the file is absent.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// invariantRepo makes a throwaway git repo whose HEAD changes dirac/mana_window.go (one of the script's trigger
// paths) against its parent, and returns the repo dir and the parent's commit.
func invariantRepo(t *testing.T) (dir, base string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir = t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@example.invalid", "-c", "user.name=t"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if err := os.MkdirAll(filepath.Join(dir, "dirac"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dirac", "mana_window.go"), []byte("package dirac\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	base = git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "dirac", "mana_window.go"), []byte("package dirac\n\n// change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "change")
	return dir, base
}

// runInvariant runs the script in repo with the given selection file (created from rows when non-empty; "" means no
// second argument). It returns combined output and whether the script exited zero.
func runInvariant(t *testing.T, repo, base, selRows string) (string, bool) {
	t.Helper()
	script, err := filepath.Abs("pr-dirac-invariant.sh")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{script, base}
	if selRows != "" {
		list := filepath.Join(t.TempDir(), "ci-fast.list")
		if err := os.WriteFile(list, []byte(selRows), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, list)
	}
	cmd := exec.Command("bash", args...)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func TestPRDiracInvariantSkipsWhenTheBatchRunsDirac(t *testing.T) {
	repo, base := invariantRepo(t)
	out, ok := runInvariant(t, repo, base, "whole\t./dirac\t\nwhole\t./engine/rules\t\n")
	if !ok {
		t.Fatalf("script exited non-zero, want a clean skip: %s", out)
	}
	if !strings.Contains(out, "not running them twice") {
		t.Fatalf("the selection runs ./dirac whole but the script did not skip the duplicate run:\n%s", out)
	}
}

func TestPRDiracInvariantRunsWhenTheBatchDoesNot(t *testing.T) {
	repo, base := invariantRepo(t)
	// ./dirac is not selected whole here (e.g. a slices-only change selects ./dirac/oracle), so the script must
	// not claim the batch covered it. It goes on to `make test-one`, which fails in this bare repo; the assertion
	// is that it did not take the skip branch (that branch would exit 0 above).
	out, _ := runInvariant(t, repo, base, "whole\t./dirac/oracle\t\nnamed\t./dirac/oracle\t^TestX$\n")
	if strings.Contains(out, "not running them twice") {
		t.Fatalf("the selection lacks ./dirac but the script still skipped:\n%s", out)
	}
	if !strings.Contains(out, "dirac walk/cache invariants: the diff touches") {
		t.Fatalf("the script did not recognise the trigger path:\n%s", out)
	}
}

func TestPRDiracInvariantRunsWithoutASelectionFile(t *testing.T) {
	repo, base := invariantRepo(t)
	out, _ := runInvariant(t, repo, base, "") // no second argument
	if strings.Contains(out, "not running them twice") {
		t.Fatalf("with no listfile the script must fall back to running the tests, not skip:\n%s", out)
	}
}

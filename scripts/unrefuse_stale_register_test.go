package scripts

// TestUnrefuseStaleUpdatesFDCRefused and TestUnrefuseStaleBlocksNonEditableRegister pin the
// guard added after the 11-28 regen unrefused Cursed Mirror but left
// `var fdcRefused = []string{"Cursed Mirror"}` in dirac/oracle/fdc_pods_mp_test.go: every
// merge-queue batch carrying that regen failed oracle-sentinels. The first test drives
// scripts/unrefuse-stale.sh over a fake tree whose register has the fdcRefused shape: the
// script must rewrite the list as part of the unrefusal and name the file it edited. The
// second gives it a map register, which the script must not rewrite: it refuses the unrefusal
// and names the file and line instead. Both keep the unrefusal from landing with a stale list.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	registerCard = "Cursed Mirror"
	registerSlug = "cursed-mirror"
)

// registerRun runs unrefuse-stale.sh on root with a stub kgen and a fixed sha, returning the
// combined output and what the stub saw ("" when it never ran).
func registerRun(t *testing.T, root, staleDir string) (string, string) {
	t.Helper()
	tmp := t.TempDir()
	stubLog := filepath.Join(tmp, "stub.log")
	stub := filepath.Join(tmp, "kgen-stub.sh")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$STUB_LOG\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(unrefuseStaleScript)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, staleDir, unrefuseStaleSha)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GORGE_ROOT="+root, "KGEN="+stub, "STUB_LOG="+stubLog)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", unrefuseStaleScript, err, out)
	}
	b, err := os.ReadFile(stubLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("stub log: %v", err)
	}
	return string(out), string(b)
}

// registerTree writes a fake root with one registered card to unrefuse, and returns the root
// and its stale dir. register is the full text of dirac/oracle/fdc_pods_mp_test.go.
func registerTree(t *testing.T, register string) (string, string) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"dirac/support", "dirac/oracle/testdata/repro", "stale"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "dirac", "oracle", "fdc_pods_mp_test.go"), []byte(register), 0o644); err != nil {
		t.Fatal(err)
	}
	repro := []byte(`{"format":"koracle-repro-2","seed":9}`)
	if err := os.WriteFile(filepath.Join(root, "stale", registerSlug+".repro.json"), repro, 0o644); err != nil {
		t.Fatal(err)
	}
	stale := registerCard + "\t" + registerSlug + "\t1795\tfdc-oracle\n"
	if err := os.WriteFile(filepath.Join(root, "stale", "stale.tsv"), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(root, "dirac", "support", "unrefused.tsv")
	if err := os.WriteFile(reg, []byte("# header\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(root, "stale")
}

func TestUnrefuseStaleUpdatesFDCRefused(t *testing.T) {
	root, staleDir := registerTree(t, `package oracle

import "testing"

var fdcRefused = []string{"Cursed Mirror"}

func TestFDCFourSeatPodsLockstep(t *testing.T) {
	var set stubSet
	_ = set.Supported()
}

type stubSet struct{}

func (stubSet) Supported() []bool { return nil }
`)
	out, stub := registerRun(t, root, staleDir)
	if want := "-unrefuse " + registerCard + "\n"; stub != want {
		t.Fatalf("kgen saw %q, want %q\n%s", stub, want, out)
	}
	file := filepath.Join(root, "dirac", "oracle", "fdc_pods_mp_test.go")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"`+registerCard+`"`) {
		t.Fatalf("the register still names %q after the unrefusal:\n%s", registerCard, b)
	}
	if !strings.Contains(string(b), "var fdcRefused = []string{}") {
		t.Fatalf("the register was not rewritten to the empty list:\n%s", b)
	}
	if !strings.Contains(out, "register-updated=dirac/oracle/fdc_pods_mp_test.go:") {
		t.Fatalf("the script did not name the register it edited:\n%s", out)
	}
	// regen-main.sh stages the paths in register-updated.txt, or the edit never reaches the PR.
	updated, err := os.ReadFile(filepath.Join(staleDir, "register-updated.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "dirac/oracle/fdc_pods_mp_test.go\n"; string(updated) != want {
		t.Fatalf("register-updated.txt = %q, want %q", updated, want)
	}
	reg, err := os.ReadFile(filepath.Join(root, "dirac", "support", "unrefused.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reg), registerCard+"\t") {
		t.Fatalf("unrefused.tsv gained no row for %s:\n%s", registerCard, reg)
	}
}

func TestUnrefuseStaleBlocksNonEditableRegister(t *testing.T) {
	register := `package oracle

import "testing"

var fdcRefused = map[string]string{
	"Cursed Mirror": "diverges",
}

func TestFDCFourSeatPodsLockstep(t *testing.T) {
	var set stubSet
	_ = set.Supported()
}

type stubSet struct{}

func (stubSet) Supported() []bool { return nil }
`
	root, staleDir := registerTree(t, register)
	out, stub := registerRun(t, root, staleDir)
	if stub != "" {
		t.Fatalf("kgen ran on a blocked card: %q", stub)
	}
	if !strings.Contains(out, "unrefused=no card="+registerCard) ||
		!strings.Contains(out, "file=dirac/oracle/fdc_pods_mp_test.go:6") ||
		!strings.Contains(out, "register=fdcRefused") {
		t.Fatalf("the block does not name the card and file:line:\n%s", out)
	}
	// The entry stays refused: the repro is not moved and no proof row is written.
	if _, err := os.Stat(filepath.Join(staleDir, registerSlug+".repro.json")); err != nil {
		t.Fatalf("the blocked card's repro moved: %v", err)
	}
	reg, err := os.ReadFile(filepath.Join(root, "dirac", "support", "unrefused.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if string(reg) != "# header\n" {
		t.Fatalf("a blocked card gained an unrefused row: %q", reg)
	}
	b, err := os.ReadFile(filepath.Join(root, "dirac", "oracle", "fdc_pods_mp_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != register {
		t.Fatalf("the map register was rewritten:\n%s", b)
	}
	if updated, err := os.ReadFile(filepath.Join(staleDir, "register-updated.txt")); err != nil {
		t.Fatal(err)
	} else if len(updated) != 0 {
		t.Fatalf("a blocked card was staged: %q", updated)
	}
}

// TestUnrefuseStaleBlocksStatusPin pins the 11-29 case: a regen unrefused Emrakul, the World
// Anew and left `{"Emrakul, the World Anew", cardset.StatusRefused, "options", false}` in
// hostedFilterPropsResidualCards, a struct status table whose name holds no "refused", so the
// register scan never saw it and #6256 failed oracle-sentinels alone on main. A row naming the
// card beside StatusRefused in any top-level var is a block: no unrefusal, file:line named.
func TestUnrefuseStaleBlocksStatusPin(t *testing.T) {
	register := `package oracle

import "testing"

var hostedResidualCards = []struct {
	name string
	want int
}{
	{"Grizzly Bears", 1},
	{"Cursed Mirror", cardset.StatusRefused},
}

func TestResidual(t *testing.T) { _ = hostedResidualCards }
`
	root, staleDir := registerTree(t, register)
	out, stub := registerRun(t, root, staleDir)
	if stub != "" {
		t.Fatalf("kgen ran on a card a status pin holds refused: %q", stub)
	}
	if !strings.Contains(out, "unrefused=no card="+registerCard) ||
		!strings.Contains(out, "file=dirac/oracle/fdc_pods_mp_test.go:10") ||
		!strings.Contains(out, "register=hostedResidualCards") {
		t.Fatalf("the block does not name the card and the pin's file:line:\n%s", out)
	}
	if b, err := os.ReadFile(filepath.Join(root, "dirac", "oracle", "fdc_pods_mp_test.go")); err != nil {
		t.Fatal(err)
	} else if string(b) != register {
		t.Fatalf("the status pin was rewritten:\n%s", b)
	}
}

// TestUnrefuseStaleIgnoresUnverifiedStatusPin: a status row that already expects the card to
// lower is not a block (only StatusRefused beside the name is).
func TestUnrefuseStaleIgnoresUnverifiedStatusPin(t *testing.T) {
	root, staleDir := registerTree(t, `package oracle

import "testing"

var hostedResidualCards = []struct {
	name string
	want int
}{
	{"Cursed Mirror", cardset.StatusUnverified},
}

func TestResidual(t *testing.T) { _ = cardset.StatusRefused }
`)
	out, stub := registerRun(t, root, staleDir)
	if want := "-unrefuse " + registerCard + "\n"; stub != want {
		t.Fatalf("kgen saw %q, want %q\n%s", stub, want, out)
	}
}

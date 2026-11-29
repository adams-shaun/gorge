package scripts

// TestUnrefuseStaleUpdatesRefusedStatusPin and TestUnrefuseStaleBlocksNonEditableStatusPin
// pin the guard added after the 11-28 regen unrefused Emrakul, the World Anew but left
// `{"Emrakul, the World Anew", cardset.StatusRefused, "options", false}` in
// dirac/oracle/hosted_cmdr_filter_props_residual_test.go's hostedFilterPropsResidualCards:
// every merge-queue batch carrying that regen failed oracle-sentinels. The first test drives
// scripts/unrefuse-stale.sh over a fake tree whose pin has that shape under a renamed struct
// (the script must find it by shape, not name): the pin's status must move to StatusUnverified,
// its refusal reason clear, its game/cast expectation stay, and the file must gain a comment
// citing the unrefusal's proof. The second gives it an entry split over lines, which the
// script must not rewrite: it refuses the unrefusal and names the file and line instead.
// Without the guard the card is unrefused and the pin stays refused, which is red.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnrefuseStaleUpdatesRefusedStatusPin(t *testing.T) {
	pin := `package oracle

import "testing"

var hostedResidualPins = []struct {
	name          string
	want          cardset.Status
	wantReasonSub string
	wantCast      bool
}{
	{"Kaust, Eyes of the Glade", cardset.StatusUnverified, "", true},
	{"Cursed Mirror", cardset.StatusRefused, "options", false},
}

func TestHostedResidualPins(t *testing.T) {
	var set stubSet
	_ = set.Supported()
}

type stubSet struct{}

func (stubSet) Supported() []bool { return nil }
`
	root, staleDir := registerTree(t, pin)
	out, stub := registerRun(t, root, staleDir)
	if want := "-unrefuse " + registerCard + "\n"; stub != want {
		t.Fatalf("kgen saw %q, want %q\n%s", stub, want, out)
	}
	b, err := os.ReadFile(filepath.Join(root, "dirac", "oracle", "fdc_pods_mp_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if strings.Contains(got, "cardset.StatusRefused") || strings.Contains(got, `"options"`) {
		t.Fatalf("the pin still refuses %q after the unrefusal:\n%s", registerCard, got)
	}
	// The entry keeps everything but the refusal: its name and its cast expectation, and the
	// neighbouring card is untouched.
	for _, want := range []string{
		`{"Cursed Mirror", cardset.StatusUnverified, "", false},`,
		`{"Kaust, Eyes of the Glade", cardset.StatusUnverified, "", true},`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("the pin lost %q:\n%s", want, got)
		}
	}
	for _, want := range []string{registerSlug + "_auto_unrefused.repro.json", "dirac/support/unrefused.tsv"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the pin's comment does not cite %q:\n%s", want, got)
		}
	}
	if !strings.Contains(out, "status-pin-updated=dirac/oracle/fdc_pods_mp_test.go:") {
		t.Fatalf("the script did not name the status pin it edited:\n%s", out)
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
	if want := "dirac/oracle/testdata/repro/" + registerSlug + "_auto_unrefused.repro.json"; !strings.Contains(string(reg), want) {
		t.Fatalf("unrefused.tsv does not name the proof %q:\n%s", want, reg)
	}
}

func TestUnrefuseStaleBlocksNonEditableStatusPin(t *testing.T) {
	pin := `package oracle

import "testing"

var hostedResidualPins = []struct {
	name string
	want cardset.Status
}{
	{"Cursed Mirror",
		cardset.StatusRefused},
}

func TestHostedResidualPins(t *testing.T) {
	var set stubSet
	_ = set.Supported()
}

type stubSet struct{}

func (stubSet) Supported() []bool { return nil }
`
	root, staleDir := registerTree(t, pin)
	out, stub := registerRun(t, root, staleDir)
	if stub != "" {
		t.Fatalf("kgen ran on a blocked card: %q", stub)
	}
	if !strings.Contains(out, "unrefused=no card="+registerCard) ||
		!strings.Contains(out, "file=dirac/oracle/fdc_pods_mp_test.go:") ||
		!strings.Contains(out, "status-pin=hostedResidualPins") {
		t.Fatalf("the block does not name the card and file:line:\n%s", out)
	}
	// The card stays refused: the repro is not moved and no proof row is written.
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
	if string(b) != pin {
		t.Fatalf("the split entry was rewritten:\n%s", b)
	}
	if updated, err := os.ReadFile(filepath.Join(staleDir, "register-updated.txt")); err != nil {
		t.Fatal(err)
	} else if len(updated) != 0 {
		t.Fatalf("a blocked card was staged: %q", updated)
	}
}

package scripts

// TestSmartEvidencePins: test-smart's evidence-pins selection (test_targets.py evidence-pins). A diff under
// dirac/support/ (refused/*.json, evidence/*.txt, evidence-keys/*.tsv, focus/*.txt) touches no Go file, so the
// package selection ran no ./dirac/oracle test that pins the card it verifies or refuses. 11-28: evidence commits
// 5d704e83e0 (Kasla, the Broken Halo verified) and 7f4a947dbb (Emrakul, the World Anew and Cascading Cataracts
// refused) landed green, then TestHostedCmdrFilterPropsLockstep, TestHostedCmdrFilterPropsResidual and
// TestHostedCmdrKeywordsCostsLockstep went red on main. The selector names, one anchored RUN per line, the oracle
// tests whose _test.go file carries the card as a literal "<Card Name>".

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The oracle test files of the rig: the card literal in a helper (the whole file's Test funcs run), in a
// package var, in one of two Test funcs (only that one runs), and a basic land everywhere.
var pinOracleFiles = map[string]string{
	"hosted_cmdr_keywords_costs_lockstep_test.go": `package oracle

func hostedCmdrCases() []string { return []string{"Cascading Cataracts", "Wastes"} }

func TestHostedCmdrKeywordsCostsLockstep(t *testing.T) { _ = hostedCmdrCases() }
`,
	"hosted_cmdr_filter_props_lockstep_test.go": `package oracle

var filterPropsCards = []string{
	"Kasla, the Broken Halo",
	"Forest",
}

func TestHostedCmdrFilterPropsLockstep(t *testing.T) { _ = filterPropsCards }
`,
	"hosted_cmdr_filter_props_residual_test.go": `package oracle

func TestHostedCmdrFilterPropsResidual(t *testing.T) {
	_ = []string{"Emrakul, the World Anew", "Island"}
}

func TestHostedCmdrFilterPropsResidualShape(t *testing.T) {
	_ = "Emrakul" // not the literal "<Card Name>"
}
`,
}

const pinRefusedCataracts = `{
  "card": "Cascading Cataracts",
  "class": "projection-Cards.Pos",
  "why": "the engines' state differs at projection Cards[].Pos"
}
`

func pinRig(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	repo := t.TempDir()
	for _, n := range []string{"test_targets.py", "oracle_shard_deal.py"} {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(repo, "scripts", n), string(b), 0o755)
	}
	for n, src := range pinOracleFiles {
		write(t, filepath.Join(repo, "dirac", "oracle", n), src, 0o644)
	}
	// Twelve-plus single-test files for the cap case, and a non-package oracle subdirectory naming a card.
	for i := 0; i < 14; i++ {
		write(t, filepath.Join(repo, "dirac", "oracle", fmt.Sprintf("capcard%02d_test.go", i)),
			fmt.Sprintf("package oracle\n\nfunc TestCapCard%02d(t *testing.T) { _ = \"Cap Card %02d\" }\n", i, i), 0o644)
	}
	write(t, filepath.Join(repo, "dirac", "oracle", "pools", "sub_test.go"),
		"package pools\n\nfunc TestPoolsKasla(t *testing.T) { _ = \"Kasla, the Broken Halo\" }\n", 0o644)
	write(t, filepath.Join(repo, "dirac", "support", "refused", "cascading-cataracts.json"), pinRefusedCataracts, 0o644)
	write(t, filepath.Join(repo, "dirac", "support", "coverage-floor.txt"), "1\n", 0o644)
	write(t, filepath.Join(repo, "dirac", "support", "evidence-keys", "ev-a.tsv"),
		"card\tlir16\tplays\nAbrade\tb974\t38\n", 0o644)
	sh(t, repo, "git", "init", "-q", "-b", "base")
	sh(t, repo, "git", "add", "-A")
	sh(t, repo, "git", "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "base")
	sh(t, repo, "git", "checkout", "-q", "-b", "change")
	return repo
}

func TestSmartEvidencePins(t *testing.T) {
	sup := func(p string) string { return filepath.Join("dirac", "support", p) }
	capFocus := "# cap: fourteen cards\n"
	capWant := []string{}
	for i := 0; i < 14; i++ {
		capFocus += fmt.Sprintf("Cap Card %02d\n", i)
		if i < 12 {
			capWant = append(capWant, fmt.Sprintf("^TestCapCard%02d$", i))
		}
	}
	cases := []struct {
		name   string
		write  map[string]string // path -> content ("" deletes)
		want   []string
		capped string // the stderr note, "" for none
	}{
		{
			name:  "refused json edited: its card's helper-only file runs whole",
			write: map[string]string{sup("refused/cascading-cataracts.json"): strings.Replace(pinRefusedCataracts, "projection-Cards.Pos", "projection-Cards.Zone", 1)},
			want:  []string{"^TestHostedCmdrKeywordsCostsLockstep$"},
		},
		{
			name:  "refused json removed: the card comes from the base",
			write: map[string]string{sup("refused/cascading-cataracts.json"): ""},
			want:  []string{"^TestHostedCmdrKeywordsCostsLockstep$"},
		},
		{
			name:  "refused json added",
			write: map[string]string{sup("refused/emrakul.json"): `{"card": "Emrakul, the World Anew", "class": "x"}` + "\n"},
			want:  []string{"^TestHostedCmdrFilterPropsResidual$"},
		},
		{
			name:  "evidence-keys row: its first column, not the header; a package var runs the file's tests, not pools/",
			write: map[string]string{sup("evidence-keys/ev-a.tsv"): "card\tlir16\tplays\nAbrade\tb974\t38\nKasla, the Broken Halo\tfc16\t51\n"},
			want:  []string{"^TestHostedCmdrFilterPropsLockstep$"},
		},
		{
			name: "focus file: the card column, not comments or enablers after the tab",
			write: map[string]string{sup("focus/ev-cmdr-emrakul.txt"): "# ev-cmdr-emrakul: Cascading Cataracts is only named here\n" +
				"Emrakul, the World Anew\tKasla, the Broken Halo;Cascading Cataracts\n"},
			want: []string{"^TestHostedCmdrFilterPropsResidual$"},
		},
		{
			name:  "evidence file: card lines; basic lands name no card",
			write: map[string]string{sup("evidence/ev-cmdr-kasla.txt"): "# ev-cmdr-kasla: Kasla, the Broken Halo, verified\nForest\nIsland\nWastes\nKasla, the Broken Halo\n"},
			want:  []string{"^TestHostedCmdrFilterPropsLockstep$"},
		},
		{
			name:  "a support file that names no card selects nothing",
			write: map[string]string{sup("coverage-floor.txt"): "2\n"},
		},
		{
			name:  "a card no oracle test names selects nothing",
			write: map[string]string{sup("focus/ev-cmdr-abrade.txt"): "Abrade\n"},
		},
		{
			name:   "over the cap: twelve run and the note says how many were dropped",
			write:  map[string]string{sup("focus/cap.txt"): capFocus},
			want:   capWant,
			capped: "test-smart: evidence-pins capped 12 of 14",
		},
		{
			name: "refused first: over the cap the refused card's test is kept",
			write: map[string]string{
				sup("focus/cap.txt"):                    capFocus,
				sup("refused/cascading-cataracts.json"): strings.Replace(pinRefusedCataracts, "Pos", "Zone", 1),
			},
			want:   append([]string{"^TestHostedCmdrKeywordsCostsLockstep$"}, capWant[:11]...),
			capped: "test-smart: evidence-pins capped 12 of 15",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := pinRig(t)
			for p, s := range c.write {
				full := filepath.Join(repo, p)
				if s == "" {
					if err := os.Remove(full); err != nil {
						t.Fatal(err)
					}
					continue
				}
				write(t, full, s, 0o644)
			}
			sh(t, repo, "git", "add", "-A")
			sh(t, repo, "git", "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "change")
			// precondition: the change is a dirac/support diff and touches no Go file
			diff := sh(t, repo, "git", "diff", "--name-only", "base", "HEAD")
			if strings.TrimSpace(diff) == "" || strings.Contains(diff, ".go") || !strings.Contains(diff, "dirac/support/") {
				t.Fatalf("the case's diff is not a support-only change: %q", diff)
			}
			cmd := exec.Command("python3", "-I", "scripts/test_targets.py", "evidence-pins", "--base", "base")
			cmd.Dir = repo
			var o, e bytes.Buffer
			cmd.Stdout, cmd.Stderr = &o, &e
			if err := cmd.Run(); err != nil {
				t.Fatalf("evidence-pins: %v\nstderr: %s", err, e.String())
			}
			got := []string{}
			for _, ln := range strings.Split(strings.TrimSpace(o.String()), "\n") {
				if ln != "" {
					got = append(got, ln)
				}
			}
			want := c.want
			if want == nil {
				want = []string{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("RUN list:\n got %q\nwant %q", got, want)
			}
			for _, ln := range got {
				if strings.HasPrefix(ln, "test-") {
					t.Errorf("stdout line %q starts with test-: only the verdict line may", ln)
				}
			}
			if c.capped == "" && strings.Contains(e.String(), "capped") {
				t.Errorf("unexpected cap note: %s", e.String())
			}
			if c.capped != "" && !strings.Contains(e.String(), c.capped) {
				t.Errorf("stderr %q lacks %q", e.String(), c.capped)
			}
		})
	}
}

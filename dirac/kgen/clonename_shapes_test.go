package kgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCloneNameShapes: a Clone's "except its name is N" (NewName$, CR
// 707.9b) is a copy exception the kernel follows (an exception override
// naming a name card): each carrier lowers, or carries a refusal that is not
// the name.
func TestCloneNameShapes(t *testing.T) {
	carriers := []string{
		"Lazav, Dimir Mastermind", "Sunfrill Imitator", "Gogo, Mysterious Mime",
		"Irma, Part-Time Mutant", "Kimahri, Valiant Guardian",
	}
	dir := t.TempDir()
	list := filepath.Join(dir, "cards.txt")
	if err := os.WriteFile(list, []byte(strings.Join(carriers, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := loadCardList(list, ratchetCards(t))
	if err != nil {
		t.Fatal(err)
	}
	lw := lowerPool(p)
	byName := map[string]*lCard{}
	for _, c := range lw.cards {
		byName[c.Name] = c
	}
	for _, n := range carriers {
		c := byName[n]
		if c == nil {
			t.Errorf("%s: not lowered", n)
			continue
		}
		var reasons []string
		for _, r := range c.Refusals {
			reasons = append(reasons, r.Node+": "+r.Reason)
		}
		got := strings.Join(reasons, "; ")
		t.Logf("%s: refusals %q", n, got)
		if strings.Contains(got, "NewName") {
			t.Errorf("%s: still refused on its name exception: %s", n, got)
		}
		if got != "" {
			continue
		}
		var sb strings.Builder
		dumpLIR(&sb, c)
		if !strings.Contains(sb.String(), "CloneCopy") {
			t.Errorf("%s: lowered without a CloneCopy:\n%s", n, sb.String())
		}
		// the copy exception override names the name card
		named := false
		for _, o := range c.overrides {
			named = named || o.Name == n
		}
		if !named {
			t.Errorf("%s: no copy exception override is named %q", n, n)
		}
	}
}

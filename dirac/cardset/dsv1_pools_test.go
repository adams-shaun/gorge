package cardset_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac/oracle"
)

// dsv1Sets are the deck sample's brackets (decksample-v1): card sets whose
// decks are third-party lists that are never committed, so the repository
// holds their card names only, and no registered pool (oracle.Pools pins a
// committed deck tree) names them.
var dsv1Sets = []string{"dsv1-precon", "dsv1-casual", "dsv1-cedh"}

// dsv1MaxCards is the deck sample's bracket cap: at most 2,400 distinct cards.
const dsv1MaxCards = 2400

// TestDsv1PoolsAreCardListsOnly: each dsv1 set directory holds cards.txt and
// ids.tsv and nothing else (no decks, pool.tsv or slice of them), cards.txt is
// sorted, unique and within the bracket cap, and oracle.Pools names none of them.
func TestDsv1PoolsAreCardListsOnly(t *testing.T) {
	for _, set := range dsv1Sets {
		dir := filepath.Join("pools", set)
		ents, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("%s: %v", set, err)
		}
		var files []string
		for _, e := range ents {
			files = append(files, e.Name())
		}
		if strings.Join(files, " ") != "cards.txt ids.tsv" {
			t.Errorf("%s holds %v, want cards.txt and ids.tsv only", set, files)
		}
		b, err := os.ReadFile(filepath.Join(dir, "cards.txt"))
		if err != nil {
			t.Fatalf("%s: %v", set, err)
		}
		names := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		if len(names) == 0 || names[0] == "" {
			t.Fatalf("%s: cards.txt is empty", set)
		}
		if len(names) > dsv1MaxCards {
			t.Errorf("%s: %d cards, the cap is %d", set, len(names), dsv1MaxCards)
		}
		if !sort.StringsAreSorted(names) {
			t.Errorf("%s: cards.txt is not sorted", set)
		}
		for i := 1; i < len(names); i++ {
			if names[i] == names[i-1] {
				t.Errorf("%s: %q is listed twice", set, names[i])
			}
		}
	}
	registered := map[string]bool{}
	for _, p := range oracle.Pools() {
		registered[p.Name] = true
	}
	if len(registered) == 0 {
		t.Fatal("oracle.Pools() is empty: the check would pass over nothing")
	}
	for _, set := range dsv1Sets {
		if registered[set] {
			t.Errorf("oracle.Pools() registers %s: its decks may never be committed", set)
		}
	}
}

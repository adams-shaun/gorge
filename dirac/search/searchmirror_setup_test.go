package search_test

import (
	"path/filepath"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/oracle"
)

// cmd5MirrorSetup opens the cmd5 slice the search mirror tests play: the
// gorge corpus with the slice's decks and a 40-card mini commander deck per
// pool entry, the cmd5 card table (unverified cards allowed) and the pool as
// PoolDecks for oracle.PodAt. It skips the test when the corpus, the slice or
// the table is missing, and removes the extracted slice at cleanup.
func cmd5MirrorSetup(t *testing.T) (cardset.Set, *oracle.Corpus, []oracle.PoolDeck) {
	t.Helper()
	cardsDir, err := cardset.CorpusDir()
	if err != nil {
		t.Skipf("no gorge corpus: %v", err)
	}
	dir, remove, err := oracle.ExtractSlice("cmd5")
	if err != nil {
		t.Skipf("no cmd5 slice: %v", err)
	}
	t.Cleanup(remove)
	c, err := oracle.OpenCorpus(cardsDir, filepath.Join(dir, "decks"))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := oracle.ReadPool(filepath.Join(dir, "pool.tsv"), "all")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(pool))
	for i, p := range pool {
		names[i] = p.Name
	}
	minis, err := oracle.MiniCommanderDecks(c, names, 40)
	if err != nil {
		t.Fatal(err)
	}
	c.AddDecks(minis)
	set, err := cardset.ByName("cmd5")
	if err != nil {
		t.Skipf("no cmd5 table (make dirac-tables): %v", err)
	}
	set = cardset.AllowUnverified(set)
	decks := make([]oracle.PoolDeck, len(names))
	for i, n := range names {
		decks[i] = oracle.PoolDeck{Name: n}
	}
	return set, c, decks
}

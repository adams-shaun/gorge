package oracle

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
)

// danceCalamityRepro is hosted-cmdr pod 130 of the seed-1 four-seat sweep
// (science-pip vs tinker-time vs foundations-tramplesaurus-rex vs
// valgavoth-endless-punishment): p1's Hedron Detonator exiles Dance with
// Calamity ({7}{R}) with "you may play that card this turn" while every land's
// tap is Taps-deferred by an opponent's Manabarbs. At the recording's base the
// cast was census_incomplete and unoffered by gorge while the kernel offered
// it (CR 601.2f, 106.4); the walk now prices it with the deferred lands.
const danceCalamityRepro = "dance_with_calamity_exile_taps_defer_budget"

// danceCalamityFirstAt is the decision the recording diverged at before the fix.
const danceCalamityFirstAt = 1809

// danceCalamityReplay replays the four-seat hosted-cmdr pod recording in
// lockstep on the hosted-cmdr table over its own four decks, which no glob
// helper builds (the std-set tables hold two decks).
func danceCalamityReplay(t *testing.T, name string) Result {
	t.Helper()
	reg := synthReg(t)
	r, err := ReadRepro(filepath.Join("testdata", "repro", name+".repro.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := r.Matchup(reg)
	if err != nil {
		t.Fatal(err)
	}
	set, err := cardset.RawByName("hosted-cmdr")
	if errors.Is(err, cardset.ErrNoTables) || errors.Is(err, cardset.ErrNoCorpus) {
		t.Skipf("no hosted-cmdr table (make dirac-tables): %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	es := make([][]cardset.Entry, 0, 4)
	for _, names := range [][]string{r.Cards[0], r.Cards[1], r.MoreCards[0], r.MoreCards[1]} {
		es = append(es, ReproEntries(reg, set, names))
	}
	tbl, _, err := set.MatchupN(es)
	if err != nil {
		t.Fatal(err)
	}
	rc := r.RunConfig()
	rc.MaxDecisions = len(r.Actions) + 200
	k, err := SetSide(set, tbl, rc.Config)(m, r.Seed)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseSide(k)
	return Lockstep(m, r.Seed, k, &ScriptPolicy{Actions: r.Actions}, rc)
}

// TestDanceWithCalamityExileDeferredLockstep replays the pod past the recorded
// decision: no divergence, no kernel stall, and the game reaches the decision
// the cast used to be dropped at.
func TestDanceWithCalamityExileDeferredLockstep(t *testing.T) {
	t.Parallel()
	res := danceCalamityReplay(t, danceCalamityRepro)
	if res.Div != nil {
		t.Fatalf("divergence at %d of the recorded game: %s %s %v %s", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff, res.Div.Detail)
	}
	if res.Stall != "" {
		t.Fatalf("the game stalled: %s", res.Stall)
	}
	if res.Decisions <= danceCalamityFirstAt {
		t.Fatalf("%d decisions, the game must go past decision %d", res.Decisions, danceCalamityFirstAt)
	}
}

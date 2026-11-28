package oracle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
)

// Creeping Tar Pit's {1}{U}{B} animation, its own {T} already spent on {U} for
// the first one, beside a Swamp wearing Urban Utopia (printed {B}, granted
// "{T}: Add one mana of any color") and Nomadic Elf's repeatable "{1}{G}: Add
// one mana of any color" (tail-44 focus pair 6, decision 589). gorge's plain
// prefix search reaches the Elf's colour ask after two Forests fund its fee,
// and its fee-only ask prune (scriptSearch.feeOnlyAskPrune's second cut,
// feeOnlyFreeTapColour) drops the {U} answer: the Swamp's granted bare tap
// can make {U}, so the swapped line dominates it. The 22-node budget runs out
// before that swapped line, and the activation is not offered. The kernel's
// mirror of the cut (filtFreeTapColourOwn) read only the Swamp's printed {B}
// and walked the Elf's {U} to a payment; it now reads the granted abilities
// too (grantFreeTapColour), and the recorded game replays in lockstep.
func TestMBCCreepingTarPitReprosLockstep(t *testing.T) {
	t.Parallel()
	entries, err := cardset.ReadRefused(os.DirFS(moduleRootFromOracle))
	if err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		if entries[i].Card == "Creeping Tar Pit" {
			t.Fatalf("Creeping Tar Pit is still refused (class %s): the kernel follows gorge's fee-only ask prune now", entries[i].Class)
		}
	}
	r, err := ReadRepro(filepath.Join("testdata", "repro", "creeping_tar_pit_paid_filter_chain.repro.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The precondition: the recorded script reaches decision 589, where the
	// kernel offered the activation gorge withholds.
	if len(r.Actions) < 589 {
		t.Fatalf("the recording holds %d actions, want at least 589 (decision 589 is the divergence)", len(r.Actions))
	}
	res, _, err := replayOnOwnCards(t, r)
	if err != nil {
		t.Fatal(err)
	}
	if res.Div != nil {
		t.Fatalf("the recorded game diverges: %+v\nref %v\nker %v", res.Div, res.Div.RefOptions, res.Div.KerOptions)
	}
	if res.StallUnmodelled {
		t.Fatal("the recorded game stalls unmodelled")
	}
	if res.Decisions < len(r.Actions) {
		t.Fatalf("the replay ended at decision %d of %d recorded", res.Decisions, len(r.Actions))
	}
}

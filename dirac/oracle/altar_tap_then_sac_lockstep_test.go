package oracle

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
)

// altarTapThenSacSeeds play the altarMemberDeck matchup to boards where a
// cast is paid only by tapping a Copper Myr for mana and then sacrificing
// that same Myr to Ashnod's Altar (CR 601.2g-h: mana abilities are activated
// one after another, so a tapped creature is still a legal sacrifice).
var altarTapThenSacSeeds = []uint64{11, 14, 17, 19, 20, 38, 48}

func TestAltarTapThenSacLockstep(t *testing.T) {
	t.Parallel()
	reg := synthReg(t)
	var names [2][]string
	for i, d := range altarMemberDeck {
		for _, e := range d {
			names[i] = append(names[i], e.Name)
		}
	}
	set := cardset.Raw(printedDelveSet(t, names))
	decks, tbl := mccoyBoard(t, reg, set, altarMemberDeck)
	for _, seed := range altarTapThenSacSeeds {
		m, err := NewMatchup(reg, [2]string{"amc-a", "amc-b"}, decks, 0)
		if err != nil {
			t.Fatal(err)
		}
		cfg := Config{GorgeAutopaySurface: seed%2 == 0}
		k, err := SetSide(set, tbl, cfg)(m, seed)
		if err != nil {
			t.Fatal(err)
		}
		sc := &altarMemberScenario{}
		res := Lockstep(m, seed, k, sc, RunConfig{Config: cfg, MaxDecisions: 5000, MaxTurns: 40, Check: sc.check})
		CloseSide(k)
		if d := res.Div; d != nil {
			t.Errorf("seed %d: diverged at decision %d: %s %s %v %s\nref %v\nker %v", seed, d.At, d.What, d.Field, d.Diff, d.Detail, d.RefOptions, d.KerOptions)
		}
	}
}

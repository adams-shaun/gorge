package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// A land whose only mana ability costs mana (Sunscorched Divide's {1},{T}:
// Add {R}{W}; Fetid Heath's {W/B},{T}: Add two of W/B) makes its mana only
// from mana made elsewhere: an unless cost (Lim-Dûl's Hex's "pay {B} or
// {3}") is payable only from what the board nets (CR 118.3, 605.3b; gorge
// GenericChoiceAvailable drops the choice). Hosted-cmdr Chthonian Nightmare
// pairs 88 (autopay) and 257 (full).
func TestUnlessCostFeeLandNetsItsMana(t *testing.T) {
	deck := []cardset.Entry{
		{Name: "Lim-Dûl's Hex", Count: 1}, {Name: "Sunscorched Divide", Count: 1},
		{Name: "Fetid Heath", Count: 1}, {Name: "Island", Count: 1},
	}
	tbl, da, _, err := cardsettest.Synth(t, "tail-01").Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]CardID{}
	for _, c := range da {
		id[tbl.Cards[c].Name] = c
	}
	// a Treasure: {T}, Sacrifice it: Add one mana of any colour
	tre := CardID(len(tbl.Cards))
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Treasure", Types: kop.TArtifact, Abilities: []kop.Ability{
		{Kind: kop.AbMana, Cost: kop.Cost{Flags: kop.CostTap | kop.CostSacSelf}, ManaColors: kop.ColAny, ManaN: 1}}})
	b := int16(1) << (3 * kop.B)
	t.Run("Treasure and Sunscorched Divide", func(t *testing.T) {
		sc := newScenTable(t, tbl, Config{NoElide: true})
		sc.perm(tre, 1)
		sc.perm(id["Sunscorched Divide"], 1)
		if !sc.s.canPayGenCapped(sc.k, 1, kop.PayMana, 2, 0, 0) {
			t.Fatal("{2} unpayable: the Treasure funds the Divide's {1} for {R}{W}")
		}
		if !sc.s.canPayGenCapped(sc.k, 1, kop.PayMana, 0, b, 0) {
			t.Fatal("{B} unpayable: the Treasure makes it")
		}
		if sc.s.canPayGenCapped(sc.k, 1, kop.PayMana, 3, 0, 0) {
			t.Error("{3} payable: the board nets two mana")
		}
	})
	t.Run("Island and Fetid Heath", func(t *testing.T) {
		sc := newScenTable(t, tbl, Config{NoElide: true})
		sc.perm(id["Island"], 0)
		sc.perm(id["Fetid Heath"], 0)
		if !sc.s.canPayGenCapped(sc.k, 0, kop.PayMana, 2, 0, 0) {
			t.Fatal("{2} unpayable: the Island's {U} and the Heath's {C} pay it")
		}
		if sc.s.canPayGenCapped(sc.k, 0, kop.PayMana, 3, 0, 0) {
			t.Error("{3} payable: the board nets two mana (the Heath's {W/B} needs a W or B the Island cannot make)")
		}
		if sc.s.canPayGenCapped(sc.k, 0, kop.PayMana, 0, b, 0) {
			t.Error("{B} payable: the Heath's {W/B} needs a W or B the Island cannot make")
		}
	})
}

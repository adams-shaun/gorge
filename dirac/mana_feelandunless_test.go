package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// feeLandScen is a fresh scenario over the edh table's Sunscorched Divide,
// Fetid Heath and Island, plus a Treasure ({T}, Sacrifice it: Add one mana of
// any colour).
func feeLandScen(t *testing.T) (*scen, map[string]CardID, CardID) {
	t.Helper()
	set := cardsettest.Set(t, "edh")
	deck := []cardset.Entry{{Name: "Island", Count: 8}}
	for _, n := range []string{"Sunscorched Divide", "Fetid Heath"} {
		if i, ok := set.Lookup(n); !ok || !set.Supported()[i] {
			t.Fatalf("%s not supported in the edh table", n)
		}
		deck = append(deck, cardset.Entry{Name: n, Count: 1})
	}
	tbl, da, _, err := set.Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]CardID{}
	for _, c := range da {
		id[tbl.Cards[c].Name] = c
	}
	tre := CardID(len(tbl.Cards))
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Treasure", Types: kop.TArtifact, Abilities: []kop.Ability{
		{Kind: kop.AbMana, Cost: kop.Cost{Flags: kop.CostTap | kop.CostSacSelf}, ManaColors: kop.ColAny, ManaN: 1}}})
	return newScenTable(t, tbl, Config{NoElide: true}), id, tre
}

// paidFilterScen is a fresh scenario over the koskunkeep fixture's Koskun
// Keep ({T}: Add {C}; {1},{T}: Add {R}; {2},{T}: Add {B} or {G}) and Plains,
// a paid filter set whose second ability is the {B}/{G} choice.
func paidFilterScen(t *testing.T) (*scen, map[string]CardID) {
	t.Helper()
	set := cardsettest.Set(t, "koskunkeep")
	deck := []cardset.Entry{{Name: "Koskun Keep", Count: 1}, {Name: "Plains", Count: 2}}
	tbl, da, _, err := set.Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]CardID{}
	for _, c := range da {
		id[tbl.Cards[c].Name] = c
	}
	return newScenTableLib(t, tbl, id["Plains"], Config{NoElide: true}), id
}

// A land whose only mana ability costs mana (Sunscorched Divide's {1},{T}:
// Add {R}{W}; Fetid Heath's {W/B},{T}: Add two of W/B) makes its mana only
// from mana made elsewhere: an unless cost (Lim-Dûl's Hex's "pay {B} or
// {3}") is payable only from what the board nets (CR 118.3, 605.3b; gorge
// GenericChoiceAvailable drops the choice). Hosted-cmdr Chthonian Nightmare
// pairs 88 (autopay) and 257 (full).
func TestUnlessCostFeeLandNetsItsMana(t *testing.T) {
	b := int16(1) << (3 * kop.B)
	t.Run("Treasure and Sunscorched Divide", func(t *testing.T) {
		sc, id, tre := feeLandScen(t)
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
		sc, id, _ := feeLandScen(t)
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
	t.Run("Koskun Keep's paid filter set", func(t *testing.T) {
		sc, id := paidFilterScen(t)
		sc.perm(id["Koskun Keep"], 0)
		sc.perm(id["Plains"], 0)
		sc.perm(id["Plains"], 0)
		// The Keep's first paid ability ({1},{T}: Add {R}) is the control: a
		// Plains pays its fee.
		if !sc.s.canPayGenCapped(sc.k, 0, kop.PayMana, 0, int16(1)<<(3*kop.R), 0) {
			t.Fatal("{R} unpayable: a Plains pays the Keep's {1}")
		}
		// The set's later ability ({2},{T}: Add {B} or {G}) must be priced too:
		// the two Plains pay its {2} and it makes the {B} (CR 605.3b).
		if !sc.s.canPayGenCapped(sc.k, 0, kop.PayMana, 0, b, 0) {
			t.Error("{B} unpayable: the Keep's {2},{T} nets a {B} from the two Plains")
		}
	})
}

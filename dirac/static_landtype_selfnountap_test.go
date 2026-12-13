package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// selfNoUntapBoard is the manarider pool with a test-only grant card making
// every permanent a land of every basic land type (Prismatic Omen's class, CR
// 305.6; the grant card is such a land too), a library of the pool's own
// Plains, and seat 0's Forest and third beside the grant: three sources. It
// returns the scenario, the card ids and third.
func selfNoUntapBoard(t *testing.T, third string) (*scen, map[string]CardID, Obj) {
	t.Helper()
	deck := []cardset.Entry{{Name: "Land Cap", Count: 1}, {Name: "Divination", Count: 1}, {Name: "Plains", Count: 9}, {Name: "Forest", Count: 9}}
	tbl, _, _, err := cardsettest.Set(t, "manarider").Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	var sm kop.SubMask
	for _, n := range []string{"Plains", "Island", "Swamp", "Mountain", "Forest"} {
		i := -1
		for j, st := range tbl.Subtypes {
			if st == n {
				i = j
				break
			}
		}
		if i < 0 {
			i = len(tbl.Subtypes)
			tbl.Subtypes = append(tbl.Subtypes, n)
		}
		sm[i/64] |= 1 << (uint(i) % 64)
	}
	tbl.Overrides = append(tbl.Overrides, kop.Override{AddTypes: kop.TLand, AddSub: sm})
	tbl.Filters = append(tbl.Filters, kop.Filter{})
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Test Land Grant", Types: kop.TEnchantment,
		Abilities: []kop.Ability{{Kind: kop.AbStatic, Static: kop.Static{Kind: kop.StatOverride,
			Filter: kop.FilterID(len(tbl.Filters) - 1), Override: uint16(len(tbl.Overrides))}}}})
	id := map[string]CardID{}
	for c := range tbl.Cards {
		if _, ok := id[tbl.Cards[c].Name]; !ok {
			id[tbl.Cards[c].Name] = CardID(c)
		}
	}
	sc := newScenTableLib(t, tbl, id["Plains"], Config{NoElide: true, GorgeAutopaySurface: true})
	sc.perm(id["Forest"], 0)
	o := sc.perm(id[third], 0)
	sc.perm(id["Test Land Grant"], 0)
	if !sc.k.gen.blgOn {
		t.Fatal("precondition: blgOn unset: the grant carries no basic land type")
	}
	return sc, id, o
}

// Land Cap under a granted basic land type: the grant gives it the intrinsic
// {T} abilities beside its own depletion rider, but its own conditional
// "doesn't untap while it has a depletion counter" makes gorge's planner defer
// the whole source (paymentPlanSourceInterference: source:interference:Land
// Cap), the intrinsics included (CR 305.6). On the autopay surface a {2}{U}
// spell that needs Land Cap's mana is then not one of gorge's offers, while
// the same board with a Plains in its place is (tail-00 pair 283: dirac alone
// offered Bright-Palm and Gruul War Chant beside Prismatic Omen, Land Cap and
// three basics).
func TestSelfCondNoUntapDefersGrantedIntrinsicUnit(t *testing.T) {
	offered := func(third string) bool {
		sc, id, o := selfNoUntapBoard(t, third)
		if third == "Land Cap" {
			sl := sc.slot(o)
			if !selfCondNoUntap(sc.k, id[third]) {
				t.Fatal("precondition: Land Cap's own conditional doesn't-untap is not seen")
			}
			if !sc.s.riderDeferred(sc.k, sl) || sc.s.blgMask(sc.k, sl) == 0 {
				t.Fatalf("precondition: Land Cap rider=%v granted types=%b, want a deferred rider under granted types",
					sc.s.riderDeferred(sc.k, sl), sc.s.blgMask(sc.k, sl))
			}
			if sc.tapped(o) {
				t.Fatal("precondition: Land Cap is tapped")
			}
		}
		spell := sc.hand(id["Divination"], 0)
		d := sc.s.Step()
		if d.N == 0 {
			t.Fatalf("precondition: no decision posed with %s (%+v)", third, d.Kind)
		}
		for i := 0; i < int(d.N); i++ {
			if o := d.Options[i]; o.Kind() == AkCast && o.Source() == TCode(spell) {
				return true
			}
		}
		return false
	}
	if !offered("Plains") {
		t.Fatal("control: Divination is not offered with a Forest, a Plains and the grant under the granted basic land types")
	}
	if offered("Land Cap") {
		t.Fatal("Divination is offered through Land Cap's granted intrinsic: gorge's planner defers the whole source (its own conditional doesn't-untap)")
	}
}

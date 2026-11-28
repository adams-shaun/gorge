package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
)

// Land Cap under Prismatic Omen: the granted basic land types give it every
// basic land type's intrinsic {T} ability beside its own depletion rider, but
// its own conditional "doesn't untap while it has a depletion counter" makes
// gorge's planner defer the whole source (paymentPlanSourceInterference:
// source:interference:Land Cap), intrinsics included. On the autopay surface a
// {2}{R}{G} spell that needs Land Cap's mana is then not one of gorge's
// offers, while the same board with a Plains in its place is (tail-00 pair
// 283: dirac alone offered Bright-Palm and Gruul War Chant).
func TestSelfCondNoUntapDefersGrantedIntrinsicUnit(t *testing.T) {
	deck := []cardset.Entry{{Name: "Land Cap", Count: 1}, {Name: "Prismatic Omen", Count: 1}, {Name: "Gruul War Chant", Count: 1},
		{Name: "Plains", Count: 1}, {Name: "Forest", Count: 10}, {Name: "Mountain", Count: 10}}
	tbl, _, _, err := cardsettest.Synth(t, "tail-00").Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]CardID{}
	for c := range tbl.Cards {
		if _, ok := id[tbl.Cards[c].Name]; !ok {
			id[tbl.Cards[c].Name] = CardID(c)
		}
	}
	offered := func(fourth string) bool {
		sc := newScenTableLib(t, tbl, id["Mountain"], Config{NoElide: true, GorgeAutopaySurface: true})
		sc.perm(id["Forest"], 0)
		sc.perm(id["Forest"], 0)
		sc.perm(id["Mountain"], 0)
		src := sc.perm(id[fourth], 0)
		sc.perm(id["Prismatic Omen"], 0)
		chant := sc.hand(id["Gruul War Chant"], 0)
		if sl := sc.slot(src); fourth == "Land Cap" {
			if !selfCondNoUntap(sc.k, id[fourth]) {
				t.Fatal("precondition: Land Cap's own conditional doesn't-untap is not seen")
			}
			if !sc.s.riderDeferred(sc.k, sl) || sc.s.blgMask(sc.k, sl) == 0 {
				t.Fatalf("precondition: Land Cap rider=%v granted types=%b, want a deferred rider under granted types",
					sc.s.riderDeferred(sc.k, sl), sc.s.blgMask(sc.k, sl))
			}
		}
		d := sc.s.Step()
		for i := 0; i < int(d.N); i++ {
			if o := d.Options[i]; o.Kind() == AkCast && o.Source() == TCode(chant) {
				return true
			}
		}
		return false
	}
	if !offered("Plains") {
		t.Fatal("control: Gruul War Chant is not offered with Forest, Forest, Mountain and Plains under Prismatic Omen")
	}
	if offered("Land Cap") {
		t.Fatal("Gruul War Chant is offered through Land Cap's granted intrinsic: gorge's planner defers the whole source (its own conditional doesn't-untap)")
	}
}

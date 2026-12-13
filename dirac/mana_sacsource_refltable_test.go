package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// A sacrifice-another mana source (Skirk Prospector's "Sacrifice a Goblin: Add
// {R}") beside a restricted any-colour source (Cavern of Souls), on a table
// that holds a reflected card (Plaza of Heroes) the board does not. gorge's one
// prefix search activates every census gap of the board (CR 601.2g), so Rakdos,
// the Muscle {2}{B}{B}{R} is paid by three Swamps, the Cavern's {C} and one
// sacrificed Goblin.
func TestSacSourceBesideAnyColourGapOnReflectedTableOffersCast(t *testing.T) {
	deck := []cardset.Entry{{Name: "Skirk Prospector", Count: 1}, {Name: "Impulsive Pilferer", Count: 1},
		{Name: "Cavern of Souls", Count: 1}, {Name: "Plaza of Heroes", Count: 1}, {Name: "Rakdos, the Muscle", Count: 1},
		{Name: "Swamp", Count: 15}}
	tbl, _, _, err := cardsettest.Set(t, "hosted-cmdr").Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]CardID{}
	for c := range tbl.Cards {
		if _, ok := id[tbl.Cards[c].Name]; !ok {
			id[tbl.Cards[c].Name] = CardID(c)
		}
	}
	sc := newScenTableLib(t, tbl, id["Swamp"], Config{NoElide: true, GorgeLowering: true})
	for range 3 {
		sc.perm(id["Swamp"], 0)
	}
	cavern := sc.perm(id["Cavern of Souls"], 0)
	prospector := sc.perm(id["Skirk Prospector"], 0)
	pilferer := sc.perm(id["Impulsive Pilferer"], 0)
	rakdos := sc.hand(id["Rakdos, the Muscle"], 0)
	s, k := sc.s, sc.k
	// The Cavern's as-it-enters creature type (CR 614.12): the first listed,
	// which is none of Rakdos's, so its coloured mana cannot pay the cast.
	d := s.Step()
	if d.Kind != DkPriority {
		s.Apply(d.Options[0])
		d = s.Step()
	}
	if d.Kind != DkPriority || d.Player != 0 {
		t.Fatalf("precondition: decision kind %d player %d, want seat 0's priority", d.Kind, d.Player)
	}

	if !k.gen.anyRefl {
		t.Fatal("precondition: the table holds no reflected mana card")
	}
	anyR := s.scriptAnyR(k, 0)
	if !anyR.has(sc.slot(cavern)) {
		t.Fatal("precondition: Cavern of Souls is not a restricted any-colour gap")
	}
	for b := anyR; b.any(); b = b.rest() {
		if k.gen.has(s.cardAt(b.first()), gfManaRefl) {
			t.Fatal("precondition: the board holds a reflected source")
		}
	}
	if !s.scriptTapX(k, 0).has(sc.slot(prospector)) || !k.sacXOf(s.cardAt(sc.slot(prospector))) {
		t.Fatal("precondition: Skirk Prospector is not a live sacrifice-another source")
	}
	var av avail
	s.availFor(k, 0, &av)
	if cost := k.cards[id["Rakdos, the Muscle"]].cost; av.affords(&cost, pipMaskOf(&cost), 0) {
		t.Fatal("precondition: the plain sources alone pay Rakdos")
	}

	var cast Action
	found := false
	for i := 0; i < int(d.N); i++ {
		if a := d.Options[i]; a.Kind() == AkCast && a.Source() == TCode(rakdos) {
			cast, found = a, true
		}
	}
	if !found {
		t.Fatalf("Rakdos not offered, only the sacrificed Goblin pays it: %v", d.Options[:d.N])
	}
	s.Apply(cast)
	s.Step()
	if s.Stalled() {
		t.Fatalf("the payment stalled: %s", StallName(s.StallReason()))
	}
	if z := s.objs[rakdos].zone; z != kop.ZoneStack {
		t.Fatalf("Rakdos is in zone %d after the cast, want the stack", z)
	}
	if kept := boolCount(sc.onBF(prospector), sc.onBF(pilferer)); kept != 1 {
		t.Fatalf("%d Goblins left on the battlefield, want one sacrificed for the {R}", kept)
	}
}

// boolCount is how many of bs hold.
func boolCount(bs ...bool) int {
	n := 0
	for _, b := range bs {
		if b {
			n++
		}
	}
	return n
}

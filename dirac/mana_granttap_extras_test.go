package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/kop"
	v "github.com/adams-shaun/gorge/dirac/vanilla"
)

// TestGrantTapExtrasUndoExact: a grant search's tap of a land carrying both a
// fixed tap extra (Wild Growth's {G}, srcExtraPick) and a gated any-colour one
// (Fertile Ground, addGatedExtra) floats both, and the backtrack restores the
// pool exactly; an unspendable tap (skip) parks every unit in the ghost and
// none in the pool (CR 106.12a, 605.1b).
func TestGrantTapExtrasUndoExact(t *testing.T) {
	tbl := *v.Table
	tbl.Conds = []kop.Cond{{}} // a generated table (prepareGen's gate)
	tbl.Cards = append([]kop.CardDef(nil), v.Table.Cards...)
	tbl.Filters = append([]kop.Filter(nil), v.Table.Filters...)
	tbl.Filters = append(tbl.Filters, kop.Filter{Types: kop.TLand, Ctrl: kop.CtrlYou})
	land := kop.FilterID(len(tbl.Filters) - 1)
	growth := CardID(len(tbl.Cards))
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Test Growth", Types: kop.TEnchantment, Abilities: []kop.Ability{{
		Kind: kop.AbStatic, Static: kop.Static{Kind: kop.StatTapExtra, A: int16(kop.G), B: 1, Filter: land},
	}}})
	fertile := CardID(len(tbl.Cards))
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Test Fertile", Types: kop.TEnchantment, Abilities: []kop.Ability{{
		Kind: kop.AbStatic, Static: kop.Static{Kind: kop.StatTapExtra, B: 1, StFlags: kop.StTapAnyCol, Filter: land},
	}}})
	sc := newScenTable(t, &tbl, Config{NoElide: true})
	forest := sc.slot(sc.perm(v.Forest, 0))
	sc.perm(growth, 0)
	sc.perm(fertile, 0)
	s, k := sc.s, sc.k
	if !k.gen.anyTapExtra || !s.tapAnyColDeferExtra(k, slotMask{}.with(forest)) {
		t.Fatal("precondition: the Forest's tap brings no deferred any-colour extra")
	}
	pc := s.manaPCGen(k, forest)
	if xv := s.srcExtraPick(k, forest, pc, int(kop.G)); xv[kop.G] != 1 {
		t.Fatalf("precondition: the fixed extra is %v, want one {G}", xv)
	}
	g := grantSrch{k: k, p: 0}
	g.need[kop.B] = true
	base := [kop.NumManaKinds]uint8{1, 0, 0, 0, 1, 0} // mana already floating, the tap's own {G} among it
	s.pl[0].pool = base

	x := g.tapExtras(s, forest, pc, kop.G, 1, false, false)
	want := base
	want[kop.G]++ // the fixed extra
	want[kop.B]++ // the any-colour extra, answered with the colour the search needs
	if got := s.pl[0].pool; got != want {
		t.Fatalf("the tap floated %v, want %v", got, want)
	}
	g.untapExtras(s, &x)
	if got := s.pl[0].pool; got != base {
		t.Fatalf("the backtrack left the pool %v, want %v (an extra leaked)", got, base)
	}

	x = g.tapExtras(s, forest, pc, kop.G, 1, true, true)
	if got := s.pl[0].pool; got != base {
		t.Fatalf("an unspendable tap floated %v in the pool, want it unchanged at %v", got, base)
	}
	ghost := [kop.NumManaKinds]uint8{}
	ghost[kop.G] = 2 // the tap's own unit and the fixed extra
	ghost[kop.B] = 1
	if g.ghost != ghost || g.feeGhost != ghost {
		t.Fatalf("an unspendable tap's ghost %v fee %v, want %v", g.ghost, g.feeGhost, ghost)
	}
	g.untapExtras(s, &x)
	if s.pl[0].pool != base || g.ghost != ([kop.NumManaKinds]uint8{}) || g.feeGhost != ([kop.NumManaKinds]uint8{}) {
		t.Fatalf("the unspendable backtrack left pool %v ghost %v fee %v", s.pl[0].pool, g.ghost, g.feeGhost)
	}
}

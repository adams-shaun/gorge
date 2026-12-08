package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// TestEachSacrificeActiveFirst: "each player sacrifices a creature" asks the
// active player first, whoever controls the ability (CR 101.4; gorge's
// Defined$ Player walks AliveFrom(Active)).
func TestEachSacrificeActiveFirst(t *testing.T) {
	for _, active := range []uint8{0, 1} {
		deck := []cardset.Entry{{Name: "Plains", Count: 20}}
		set := cardsettest.Set(t, "optask")
		tbl, _, _, err := set.Matchup(deck, deck)
		if err != nil {
			t.Fatal(err)
		}
		bear, rite := CardID(len(tbl.Cards)), CardID(len(tbl.Cards)+1)
		tbl.Cards = append(tbl.Cards,
			kop.CardDef{Name: "Test Bear", Types: kop.TCreature, Power: 2, Toughness: 2},
			kop.CardDef{Name: "Test Rite", Abilities: []kop.Ability{{Kind: kop.AbSpell,
				Prog: []kop.Instr{{Op: kop.OpSacrifice, Obj: kop.RefEachPlayer, A: kop.Const(1)}}}}})
		sc := newScenTable(t, tbl, Config{})
		sc.perm(bear, 0)
		sc.perm(bear, 0)
		sc.perm(bear, 1)
		sc.perm(bear, 1)
		sc.s.active = active
		ctrl := 1 - active // the controller is never the active player here
		o := sc.obj(rite, ctrl)
		sc.s.objs[o].zone = kop.ZoneStack
		sc.s.push(stackEntry{kind: seSpell, obj: o, ctrl: ctrl, card: rite, trigObj: NoObj})
		sc.s.res.e = stackEntry{kind: seSpell, obj: o, ctrl: ctrl, card: rite, trigObj: NoObj}
		sc.s.res.pc = 0
		in := kop.Instr{Op: kop.OpSacrifice, Obj: kop.RefEachPlayer, A: kop.Const(1)}
		sc.k.gen = new(genPrep)
		if ok, done := sc.s.execGen(sc.k, &in); ok || !done {
			t.Fatalf("execGen ok %v done %v, want the ask posed (false, true)", ok, done)
		}
		if sc.s.res.ask != raGenSac || sc.s.res.askP != active {
			t.Fatalf("active %d: ask %d player %d, want raGenSac for the active player", active, sc.s.res.ask, sc.s.res.askP)
		}
	}
}

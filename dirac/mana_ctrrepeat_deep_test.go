package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/kop"
	v "github.com/adams-shaun/gorge/dirac/vanilla"
)

// TestCtrRepeatChainPastMaxPermDeadEnds: a repeatable counter-removal source
// (Iceberg's "Remove an ice counter: Add {C}", no {T}) holding more counters
// than MaxPerm is one chain entry per activation (ctrRepeatChain), so
// scriptDFS descends past MaxPerm gaps. A {U} cast its {C} cannot pay is a
// dead end the search must report, not an out-of-range index into a
// MaxPerm-sized per-gap array (CR 605.3a, 601.2g).
func TestCtrRepeatChainPastMaxPermDeadEnds(t *testing.T) {
	tbl := *v.Table
	tbl.Conds = []kop.Cond{{}} // a generated table (prepareGen's gate)
	tbl.Cards = append([]kop.CardDef(nil), v.Table.Cards...)
	tbl.Filters = append([]kop.Filter(nil), v.Table.Filters...)
	berg := CardID(len(tbl.Cards))
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Test Iceberg", Types: kop.TArtifact, Abilities: []kop.Ability{
		{Kind: kop.AbMana, Cost: kop.Cost{Flags: kop.CostRemoveCtr, Ctr: kop.CtrP1P1, N: 1}, ManaColors: kop.ColC, ManaN: 1},
	}})
	blue := CardID(len(tbl.Cards))
	cost := kop.ManaCost{}
	cost.Pips[kop.U] = 1
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Test Blue", Types: kop.TInstant, Cost: cost})
	sc := newScenTable(t, &tbl, Config{NoElide: true})
	s, k := sc.s, sc.k
	sl := sc.slot(sc.perm(berg, 0))
	const counters = 2 * MaxPerm
	s.perms[sl].seeCtr(s)
	s.perms[sl].addCtrN(s, int(kop.CtrP1P1), counters)
	blueO := sc.hand(blue, 0)
	if !kop.CtrRemoveManaAb(&k.t.Cards[berg].Abilities[0]) {
		t.Fatal("precondition: the source is no repeatable counter-removal mana ability")
	}
	ctr := s.scriptCtr(k, 0)
	if !ctr.has(sl) {
		t.Fatal("precondition: the source is not a live counter-cost gap")
	}
	var chain [potentialScriptNodes]Slot
	if n := s.ctrRepeatChain(k, []Slot{sl}, ctr, chain[:]); n <= MaxPerm {
		t.Fatalf("precondition: the chain holds %d activations, want more than MaxPerm (%d)", n, MaxPerm)
	}
	a := MakeAction(AkCast, TCode(blueO), 0, 0)
	if !s.scriptDeadEndAny(k, a, 0, slotMask{}, slotMask{}, slotMask{}, ctr, slotMask{}) {
		t.Fatal("the search paid a {U} cast with colourless mana only")
	}
}

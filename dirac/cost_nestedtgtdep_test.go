package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// nestedTgtTable is an FDN Plains matchup with an instant costing {7} that
// targets a spell and costs {1} less for each creature of the caster's that
// spell targets (a ReduceCost reading the nested target count, no
// ValidTarget$), and a plain creature to be targeted.
func nestedTgtTable(t *testing.T) (tbl *kop.Table, land, spell, body CardID) {
	t.Helper()
	deck := []cardset.Entry{{Name: "Plains", Count: 20}}
	tbl, da, _, err := cardsettest.Set(t, "fdn").Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	land = da[0]
	tbl.Filters = append(append([]kop.Filter(nil), tbl.Filters...),
		kop.Filter{},
		kop.Filter{Types: kop.TCreature, Ctrl: kop.CtrlYou})
	fAny, fMine := kop.FilterID(len(tbl.Filters)-2), kop.FilterID(len(tbl.Filters)-1)
	tbl.Exprs = append(append([]kop.Expr(nil), tbl.Exprs...),
		kop.Expr{Kind: kop.ExCountTgtEntry, F: fMine, Mul: 1, Div: 1})
	count := kop.ValueRef{K: kop.VExpr, N: int16(len(tbl.Exprs) - 1)}
	spell = CardID(len(tbl.Cards))
	body = spell + 1
	tbl.Cards = append(append([]kop.CardDef(nil), tbl.Cards...),
		kop.CardDef{Name: "Test Nested Counter", Types: kop.TInstant, Cost: kop.ManaCost{Generic: 7},
			Abilities: []kop.Ability{
				{Kind: kop.AbSpell, NTargets: 1,
					Targets: [kop.MaxTargets]kop.TargetSpec{{Kind: kop.TgtSpell, Filter: fAny}},
					Prog:    []kop.Instr{{Op: kop.OpTap, Obj: kop.RefTarget0}}},
				{Kind: kop.AbStatic, Static: kop.Static{Kind: kop.StatReduceCost, Zone: kop.ZoneCommand,
					Filter: fAny, StFlags: kop.StDynamic, VA: count}},
			}},
		kop.CardDef{Name: "Test Body", Types: kop.TCreature, Power: 2, Toughness: 2})
	return tbl, land, spell, body
}

// A cost reduction that reads the targets of the spell it targets (Not of This
// World; CR 601.2c, 601.2f) is target-priced, so the cast planner declines it
// (gorge "shape:target_dependent_cost"), untapped lands notwithstanding.
// Before a target is chosen -- at the offer and in the build of a lowered cast
// -- the price is the one a legal target reaches; composed with no target it is
// the printed {7}.
func TestTargetReadingSelfCostIsTargetPriced(t *testing.T) {
	tbl, land, spell, body := nestedTgtTable(t)
	for _, tc := range []struct {
		name    string
		victim  uint8 // the controller of the creature the stack's spell targets
		generic uint8 // the price before a target is chosen
	}{
		{"an opposing creature targeted", 1, 7},
		{"the caster's creature targeted", 0, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := newScenTableLib(t, tbl, land, Config{NoElide: true, GorgeAutopaySurface: true})
			s, k := sc.s, sc.k
			for range 7 {
				sc.perm(land, 0)
			}
			victim := sc.perm(body, tc.victim)
			inner := s.newToken(body, 1)
			s.place(inner, kop.ZoneStack, false)
			e := stackEntry{kind: seSpell, obj: inner, ctrl: 1, card: body, nt: 1}
			e.tgt[0] = TCode(victim)
			s.push(e)
			held := sc.hand(spell, 0)
			if !s.spellTargetsFeasible(k, spell, 0) {
				t.Fatal("precondition: the stack's spell is a legal target")
			}
			if !s.spellTgtDep(k, 0, spell, held) {
				t.Error("a self reduction that reads its targets is not target-priced")
			}
			if s.FeatPlannedCast(0, held, 0) {
				t.Error("the cast planner prices a target-reading cost")
			}
			if got := s.featCost(k, 0, spell, held, k.cards[spell].cost).Generic; got != tc.generic {
				t.Errorf("offer price {%d}, want {%d}", got, tc.generic)
			}
			s.g.noTgtRed = true
			if got := s.featCost(k, 0, spell, held, k.cards[spell].cost).Generic; got != 7 {
				t.Errorf("price composed with no target {%d}, want {7}", got)
			}
			s.g.noTgtRed = false
			// the build of a lowered cast, before its target ask
			*s.bld() = build{e: stackEntry{kind: seSpell, obj: held, ctrl: 0, card: spell}}
			s.ctl = ctlBuild
			if got := s.buildCost(k).Generic; got != tc.generic {
				t.Errorf("build price before the target ask {%d}, want {%d}", got, tc.generic)
			}
			s.ctl = ctlPriority
		})
	}
}

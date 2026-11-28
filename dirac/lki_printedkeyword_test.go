package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// An ability of a source that lost all its abilities and then left the
// battlefield deals damage with its last known information (CR 608.2h,
// 113.7a): that snapshot has neither infect nor wither, so the ability's own
// card printing the keyword gives no poison and no -1/-1 counters.

// departedLostScen puts card (which prints the keyword bit names) on player
// 0's battlefield, puts one of its activated abilities on the stack, has it
// lose all abilities, removes it and starts the ability resolving.
func departedLostScen(t *testing.T, card CardID, bit uint8) *scen {
	t.Helper()
	tbl, _ := underKwTable(false)
	sc := newScenTable(t, tbl, Config{NoElide: true})
	s := sc.s
	b := sc.perm(card, 0)
	if cd := &sc.k.t.Cards[card]; bit == lkiInfect && !cd.Infect || bit == lkiWither && !cd.Wither {
		t.Fatalf("precondition: card %d does not print the keyword %#x", card, bit)
	}
	if !sc.k.gen.anyInfect {
		t.Fatal("precondition: the table is not an infect table")
	}
	e := stackEntry{kind: seAbility, obj: b, srcVer: s.objs[b].ver, card: card, ctrl: 0}
	s.sp = 1
	s.stack[0] = e
	s.perms[sc.slot(b)].ovr.flags |= ovLoseAll
	if s.infectAt(sc.k, sc.slot(b)) || s.witherAt(sc.k, sc.slot(b)) {
		t.Fatal("precondition: the source still has infect or wither after losing all abilities")
	}
	s.removePerm(sc.k, sc.slot(b), kop.ZoneExile, false)
	if got := s.objs[b].zone; got != kop.ZoneExile {
		t.Fatalf("precondition: the source is in zone %d, want exile", got)
	}
	e = s.stack[0]
	if l := s.srcLastRec(&e); l == nil || l.bits&bit != 0 {
		t.Fatalf("precondition: last known information %+v, want one without bit %#x", l, bit)
	}
	s.sp = 0
	s.res = resCtx{e: e, active: true}
	return sc
}

func TestDepartedLostSourcePrintedInfect(t *testing.T) {
	_, c := underKwTable(false)
	sc := departedLostScen(t, c.plague, lkiInfect)
	life := sc.s.pl[1].life
	if n := sc.s.damageTo(sc.k, TCode(PlayerTarget1), 2); n != 2 {
		t.Fatalf("damageTo = %d, want 2", n)
	}
	if got, now := sc.s.Poison(1), sc.s.pl[1].life; got != 0 || now != life-2 {
		t.Fatalf("player: poison %d life %d, want 0 and %d: the source lost infect before it left", got, now, life-2)
	}
}

func TestDepartedLostSourcePrintedWither(t *testing.T) {
	_, c := underKwTable(false)
	sc := departedLostScen(t, c.rot, lkiWither)
	blk := sc.perm(c.warden, 1)
	if n := sc.s.damageTo(sc.k, TCode(blk), 1); n != 1 {
		t.Fatalf("damageTo = %d, want 1", n)
	}
	if p := &sc.s.perms[sc.slot(blk)]; p.damage != 1 || p.ctrLow(int(kop.CtrM1M1)) != 0 {
		t.Fatalf("blocker: damage %d, -1/-1 counters %d, want 1 and 0: the source lost wither before it left",
			p.damage, p.ctrLow(int(kop.CtrM1M1)))
	}
}

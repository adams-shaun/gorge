package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/kop"
	v "github.com/adams-shaun/gorge/dirac/vanilla"
)

// riderGain is the life the host's rider gives its controller, so a chosen
// host is told apart from a chosen emblem (both exile the creature).
const riderGain = 3

// embOrderScen is a death two replacements compete for (the hosted-cmdr pod's
// Kalitas beside Forgotten Cellar's emblem): player 0 controls a dies-to-exile
// host whose rider gains it riderGain life, and an emblem of player 0, made by
// the object cellar, exiles a dying creature too. giants are player 1's.
func embOrderScen(t *testing.T, giants int) (sc *scen, host, cellar Obj, dying []Obj) {
	t.Helper()
	tbl := *v.Table
	tbl.Cards = append([]kop.CardDef(nil), v.Table.Cards...)
	tbl.Filters = append([]kop.Filter(nil), v.Table.Filters...)
	tbl.Exprs = make([]kop.Expr, 1) // a generated table: prepareGen keeps g.gen
	tbl.Conds = []kop.Cond{}
	cf := kop.FilterID(len(tbl.Filters))
	tbl.Filters = append(tbl.Filters, kop.Filter{Types: kop.TCreature})
	exile := kop.Repl{Kind: kop.ReplExileOnLeave, Filter: cf}
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Rider Host", Types: kop.TEnchantment,
		Abilities: []kop.Ability{{Kind: kop.AbReplacement, Repl: exile,
			Prog: []kop.Instr{{Op: kop.OpGainLife, Obj: kop.RefController, A: kop.Const(riderGain)}}}}})
	hostCard := CardID(len(tbl.Cards) - 1)
	tbl.Cards = append(tbl.Cards, kop.CardDef{Name: "Cellar", Types: kop.TEnchantment})
	cellarCard := CardID(len(tbl.Cards) - 1)
	tbl.Emblems = append(append([]kop.Emblem{}, v.Table.Emblems...), kop.Emblem{UntilEOT: true,
		Abilities: []kop.Ability{{Kind: kop.AbReplacement, Repl: exile}}})
	sc = newScenTable(t, &tbl, Config{NoElide: true})
	s := sc.s
	host = sc.perm(hostCard, 0)
	cellar = sc.perm(cellarCard, 0)
	for i := 0; i < giants; i++ {
		dying = append(dying, sc.perm(v.HillGiant, 1))
	}
	s.g.emb[0][0], s.g.embC[0][0], s.g.embO[0][0], s.g.embN[0][0], s.g.embT[0][0] =
		uint8(len(tbl.Emblems)), cellarCard, cellar, 0, 1
	s.g.embF[0] = 0
	s.g.nemb[0] = 1
	for _, o := range dying {
		if n, _, _, _ := s.exileOnLeaveN(sc.k, sc.slot(o)); !sc.onBF(o) || n != 2 {
			t.Fatalf("precondition: creature on battlefield %v with %d dies-to-exile replacements, want true and 2", sc.onBF(o), n)
		}
	}
	return sc, host, cellar, dying
}

// embOrderAsk is the pending order ask, checked: the dying creature's
// controller chooses between the emblem (its source first, as gorge lists
// effect replacements before printed ones) and the host (CR 616.1).
func embOrderAsk(t *testing.T, sc *scen, host, cellar, dying Obj) Decision {
	t.Helper()
	s, k := sc.s, sc.k
	if s.Stalled() {
		t.Fatalf("the contested death stalled: %s", StallName(s.StallReason()))
	}
	if s.ctl != ctlExileOrder || !s.parkedWaiting() || s.cold.parked[0].obj != dying {
		t.Fatalf("ctl %d parkedWaiting %v, want the CR 616.1 order ask for the dying creature", s.ctl, s.parkedWaiting())
	}
	if !sc.onBF(dying) {
		t.Fatalf("the creature is in zone %d before the answer, want the battlefield", s.objs[dying].zone)
	}
	var d Decision
	s.exileOrderOptions(k, &d)
	if d.Kind != DkChoose || d.Sub != ChGenReplOrder || d.Player != 1 || d.N != 2 {
		t.Fatalf("decision kind %d sub %d player %d n %d, want player 1's DkChoose/ChGenReplOrder over two", d.Kind, d.Sub, d.Player, d.N)
	}
	if a, b := Obj(d.Options[0].Source()), Obj(d.Options[1].Source()); a != cellar || b != host {
		t.Fatalf("option sources %d, %d, want the emblem's source %d then the host %d", a, b, cellar, host)
	}
	return d
}

// TestEmblemDeathRepAsksOrder: a lethally damaged creature that an emblem and
// a card source would both exile parks for the order ask (before the park the
// death stalled StallReplLeave). Only the chosen replacement applies: the
// host's rider runs when the host is chosen and not when the emblem is.
func TestEmblemDeathRepAsksOrder(t *testing.T) {
	for _, tc := range []struct {
		name string
		pick int
		gain int
	}{
		{"the emblem", 0, 0},
		{"the card source", 1, riderGain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc, host, cellar, dying := embOrderScen(t, 1)
			s, k := sc.s, sc.k
			giant := dying[0]
			life := s.pl[0].life
			s.perms[sc.slot(giant)].damage = 3
			s.sba(k)
			d := embOrderAsk(t, sc, host, cellar, giant)
			s.applyExileOrder(k, d.Options[tc.pick])
			if s.Stalled() {
				t.Fatalf("the answered death stalled: %s", StallName(s.StallReason()))
			}
			if z := s.objs[giant].zone; z != kop.ZoneExile {
				t.Fatalf("the creature is in zone %d, want exile", z)
			}
			if got := int(s.pl[0].life - life); got != tc.gain {
				t.Errorf("the host's controller gained %d life, want %d", got, tc.gain)
			}
		})
	}
}

// TestEmblemDeathRepMassMoveAsksEach: a batch of moves asks the order for each
// creature the emblem and the card source compete for, the second one too
// (massMovesGoOn counts the emblem, so it does not run that move unasked).
func TestEmblemDeathRepMassMoveAsksEach(t *testing.T) {
	sc, host, cellar, dying := embOrderScen(t, 2)
	s, k := sc.s, sc.k
	for _, o := range dying {
		if !s.park(k, o, parkMass, 0) {
			t.Fatalf("the contested move of creature %d did not park", o)
		}
	}
	s.ctl = ctlExileOrder
	for _, o := range dying {
		d := embOrderAsk(t, sc, host, cellar, o)
		s.applyExileOrder(k, d.Options[0])
		if z := s.objs[o].zone; z != kop.ZoneExile {
			t.Fatalf("creature %d is in zone %d after its answer, want exile", o, z)
		}
	}
	if s.Stalled() || s.parkedWaiting() {
		t.Fatalf("after both answers: stalled %v parkedWaiting %v", s.Stalled(), s.parkedWaiting())
	}
}

// TestEmblemDeathRepScriptTakesFirst: a mana sacrifice the script answers
// itself takes the first option, the emblem, so the host's rider does not run.
func TestEmblemDeathRepScriptTakesFirst(t *testing.T) {
	sc, _, _, dying := embOrderScen(t, 1)
	s, k := sc.s, sc.k
	giant := dying[0]
	life := s.pl[0].life
	s.leaveAskedFirst(k, sc.slot(giant))
	if s.Stalled() {
		t.Fatalf("the sacrifice stalled: %s", StallName(s.StallReason()))
	}
	if z := s.objs[giant].zone; z != kop.ZoneExile {
		t.Fatalf("the creature is in zone %d, want exile", z)
	}
	if got := s.pl[0].life - life; got != 0 {
		t.Errorf("the host's controller gained %d life, want 0: the emblem's replacement applied", got)
	}
}

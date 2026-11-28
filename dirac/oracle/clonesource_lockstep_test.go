package oracle

import (
	"sync/atomic"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// DB$ Clone whose becomer is a land source (dirac/kgen lower_clonesource.go;
// CR 707.2, 613.2a): Shore Leave Planet becomes a copy of a creature you
// control until end of turn, except it isn't legendary and it's a Robot
// artifact in addition (a land that stops being a land, and can attack only
// under the usual summoning rule), and is a land again after cleanup. Every
// decision must agree with gorge's, and none may stop on something the
// kernel does not model.
func clonesourceDecks() [2][]cardset.Entry {
	return [2][]cardset.Entry{
		{
			{Name: "Shore Leave Planet", Count: 8}, {Name: "Ornithopter", Count: 3}, {Name: "Bottle Gnomes", Count: 2},
			{Name: "Mind Stone", Count: 2}, {Name: "Juggernaut", Count: 2}, {Name: "Isamaru, Hound of Konda", Count: 3},
			{Name: "Grizzly Bears", Count: 4}, {Name: "Serra Angel", Count: 2}, {Name: "Island", Count: 9}, {Name: "Plains", Count: 5},
		},
		{
			{Name: "Shore Leave Planet", Count: 4}, {Name: "Serra Angel", Count: 3}, {Name: "Llanowar Elves", Count: 4},
			{Name: "Grizzly Bears", Count: 4}, {Name: "Doom Blade", Count: 3}, {Name: "Shock", Count: 4},
			{Name: "Isamaru, Hound of Konda", Count: 2}, {Name: "Forest", Count: 4}, {Name: "Island", Count: 4},
			{Name: "Swamp", Count: 4}, {Name: "Mountain", Count: 4},
		},
	}
}

// clonesourceSeen counts, on the kernel side, the projections in which a
// Shore Leave Planet on the battlefield is no land (it copied a creature).
type clonesourceSeen struct {
	*realSide
	nonLand *atomic.Int64
}

func (s clonesourceSeen) Project(p *Projection) {
	s.realSide.Project(p)
	h := nameHash("Shore Leave Planet")
	for i := 0; i < int(p.NInst) && i < MaxInst; i++ {
		if c := &p.Cards[i]; c.Zone == ZoneBattlefield && c.NameHash == h && c.Chars.Types&uint16(kop.TLand) == 0 {
			s.nonLand.Add(1)
		}
	}
}

// TestCloneSourceLockstep is not parallel: it owns DebugCloneCopyStats while
// it runs.
func TestCloneSourceLockstep(t *testing.T) {
	var st dirac.CloneCopyStats
	dirac.DebugCloneCopyStats = &st
	defer func() { dirac.DebugCloneCopyStats = nil }()
	var nonLand atomic.Int64
	wrap := func(s Side) Side { return clonesourceSeen{s.(*realSide), &nonLand} }
	if d := lockstepRunPolicy(t, "clonesource", clonesourceDecks(), 64, true, nil, wrap, castFirstPolicy); d != 0 {
		t.Fatalf("%d divergent games", d)
	}
	t.Logf("clone copies: %+v; non-land Shore Leave Planet projections %d", st, nonLand.Load())
	if nonLand.Load() == 0 {
		t.Error("no land source became a non-land copy")
	}
	if st.EOT == 0 || st.Reverted == 0 {
		t.Error("no until-end-of-turn copy was made and ended")
	}
}

// TestCloneSourceMutation: with the copy exceptions dropped from every Clone
// (Shore Leave Planet's copy stays legendary and is no Robot artifact), some
// seed diverges.
func TestCloneSourceMutation(t *testing.T) {
	t.Parallel()
	if n := lockstepRunPolicy(t, "clonesource", clonesourceDecks(), 64, false, clonesourceDropExceptions, nil, castFirstPolicy); n == 0 {
		t.Fatal("no seed diverged with the copy exceptions dropped")
	}
}

func clonesourceDropExceptions(tbl *kop.Table) {
	cards := append([]kop.CardDef(nil), tbl.Cards...)
	for i := range cards {
		abs := append([]kop.Ability(nil), cards[i].Abilities...)
		for j := range abs {
			prog := append([]kop.Instr(nil), abs[j].Prog...)
			for p := range prog {
				if prog[p].Ext() == kop.ExtCloneCopy {
					prog[p].C = 0
				}
			}
			abs[j].Prog = prog
		}
		cards[i].Abilities = abs
	}
	tbl.Cards = cards
}

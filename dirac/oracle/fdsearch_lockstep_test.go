package oracle

import (
	"fmt"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// The lockstep over the fdsearch pool: a library search into exile face
// down whose searcher may look at and play the card for as long as it
// remains exiled (Praetor's Grasp searches the target opponent's library).
// gorge's applyLibrarySearch stamps the move exiled_with_face_down,
// seenFaceDownExile rewrites it to the may-look layout with the searcher the
// looker (engine/effects/zone_search.go, zone_change.go), the fold sets
// Object.FaceDown, and the projection compares FFaceDown on every exiled
// object; the Effect's MayPlay then offers the card to the searcher. At four
// seats the searcher (the looker) is any seat, seats 2 and 3 included.
// Hoarding Broodlord keeps refusing (kgen exileCastConvokeGrant).

var fdsearchDecks = [2][]cardset.Entry{
	{
		{Name: "Praetor's Grasp", Count: 4}, {Name: "Walking Corpse", Count: 8}, {Name: "Goblin Piker", Count: 4},
		{Name: "Disfigure", Count: 3}, {Name: "Swamp", Count: 14}, {Name: "Mountain", Count: 7},
	},
	{
		{Name: "Praetor's Grasp", Count: 4}, {Name: "Walking Corpse", Count: 6}, {Name: "Hill Giant", Count: 3},
		{Name: "Lightning Bolt", Count: 3}, {Name: "Shock", Count: 3}, {Name: "Swamp", Count: 13}, {Name: "Mountain", Count: 8},
	},
}

// fdsearchTally is the coverage of a run.
type fdsearchTally struct {
	games, divs int
	exiled      int            // gorge's face-down may-look exiles (the pool's only carriers are the two searches)
	lookerAt    [4]int         // those exiles by looker seat
	played      [4]int         // casts / land plays of a face-down exiled card by its looker, by seat
	playedOther int            // ... by a player who is not its looker (none may)
	kernel      map[string]int // the kernel's face-down exiles by source card
	stalls      map[string]int
}

// fdsearchScan counts gorge's face-down may-look exiles by looker.
func fdsearchScan(g *GorgeSide, n *fdsearchTally) {
	if g == nil {
		return
	}
	for _, ev := range g.E.L.Events {
		if ev.Kind == events.MoveZone && ev.To == state.ZExile && ev.Counter == "exiled_with_face_down_maylook" {
			n.exiled++
			if a := int(ev.Amount); a >= 0 && a < len(n.lookerAt) {
				n.lookerAt[a]++
			}
		}
	}
}

// fdsearchPolicy is eagerPolicy that also counts a cast or land play of a
// card exiled face down, by whether the deciding player is its looker.
func fdsearchPolicy(seed uint64, n *fdsearchTally, gs **GorgeSide) Policy {
	inner := eagerPolicy(seed, map[string]int{})
	return PolicyFunc(func(c *PickCtx) Canon {
		if c.G != nil {
			*gs = c.G
		}
		a := inner.Pick(c)
		if k := a.Kind(); (k == ActCast || k == ActPlayLand) && c.G != nil {
			if o, ok := c.G.GorgeOption(a); ok {
				if ob := c.G.E.G.Obj(o.Obj); ob != nil && ob.Zone == state.ZExile && ob.FaceDown {
					if p := int(c.D.Player); p == int(ob.MayLookPlayer) && p < len(n.played) {
						n.played[p]++
					} else {
						n.playedOther++
					}
				}
			}
		}
		return a
	})
}

// runFdsearch plays seeds games at seats (2 or 4, the decks alternating);
// mutate sets DebugExileFaceUp and stops at the first divergence.
func runFdsearch(t *testing.T, seats int, seeds uint64, mutate bool) fdsearchTally {
	t.Helper()
	cardsDir := corpusDirOrSkip(t)
	reg, err := cards.SharedCorpus(cardsDir)
	if err != nil {
		t.Fatal(err)
	}
	set, err := cardset.RawByName("fdsearch")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, seats)
	decks := make([][]*cards.Card, seats)
	entries := make([][]cardset.Entry, seats)
	for s := range decks {
		entries[s] = fdsearchDecks[s%2]
		names[s] = fmt.Sprintf("fds-%d", s)
		for _, e := range entries[s] {
			c, ok := reg.Lookup(e.Name)
			if !ok {
				t.Fatalf("%s not in the corpus", e.Name)
			}
			for i := 0; i < e.Count; i++ {
				decks[s] = append(decks[s], c)
			}
		}
		if len(decks[s]) != 40 {
			t.Fatalf("deck %d: %d cards", s, len(decks[s]))
		}
	}
	tbl, _, err := set.MatchupN(entries)
	if err != nil {
		t.Fatal(err)
	}
	st := &dirac.ExileFDStats{}
	dirac.DebugExileFDStats = st
	dirac.DebugExileFaceUp = mutate
	defer func() { dirac.DebugExileFDStats, dirac.DebugExileFaceUp = nil, false }()
	n := fdsearchTally{kernel: map[string]int{}, stalls: map[string]int{}}
	for seed := uint64(1); seed <= seeds; seed++ {
		cfg := Config{GorgeAutopaySurface: seed%2 == 0}
		m, err := NewMatchupN(reg, names, decks, 1)
		if err != nil {
			t.Fatal(err)
		}
		k, err := SetSide(set, tbl, cfg)(m, seed)
		if err != nil {
			t.Fatal(err)
		}
		var gs *GorgeSide
		res := Lockstep(m, seed, k, fdsearchPolicy(seed, &n, &gs), RunConfig{Config: cfg, MaxDecisions: 1000 * seats, MaxTurns: int32(15 * seats)})
		CloseSide(k)
		n.games++
		if strings.HasPrefix(res.Stall, KernelStallPrefix) {
			n.stalls[res.Stall]++
		}
		fdsearchScan(gs, &n)
		if d := res.Div; d != nil {
			n.divs++
			if mutate {
				return n
			}
			lo := max(d.At-12, 0)
			t.Logf("seats %d seed %d last actions %v", seats, seed, actionStrings(res.Actions[lo:d.At]))
			t.Errorf("seats %d seed %d: diverged at decision %d: %s %s %v %s\nref %v\nker %v", seats, seed, d.At, d.What, d.Field, d.Diff, d.Detail, d.RefOptions, d.KerOptions)
			return n
		}
	}
	for ci := range tbl.Cards {
		if ci < len(st.By) && st.By[ci] > 0 {
			n.kernel[tbl.Cards[ci].Name] += st.By[ci]
		}
	}
	return n
}

// fdsearchCheck asserts a run's coverage: no kernel stall, some face-down
// search exiles, and some later play of such a card by its
// looker, none by anyone else.
func fdsearchCheck(t *testing.T, seats int, n fdsearchTally) {
	t.Helper()
	t.Logf("%d seats: %d games, %d divergences; gorge exiled face down %d (lookers %v), played by the looker %v, by another %d; kernel exiled %v; kernel stalls %v",
		seats, n.games, n.divs, n.exiled, n.lookerAt, n.played, n.playedOther, n.kernel, n.stalls)
	if len(n.stalls) != 0 {
		t.Errorf("%d seats: kernel stalls %v", seats, n.stalls)
	}
	if n.exiled < 10 {
		t.Errorf("%d seats: face-down search exiles %d, want at least 10", seats, n.exiled)
	}
	if n.kernel["Praetor's Grasp"] < 10 {
		t.Errorf("%d seats: Praetor's Grasp face-down exiles in the kernel %d, want at least 10", seats, n.kernel["Praetor's Grasp"])
	}
	played := 0
	for _, p := range n.played {
		played += p
	}
	if played == 0 {
		t.Errorf("%d seats: no cast or land play of a face-down searched card by its looker", seats)
	}
	if n.playedOther != 0 {
		t.Errorf("%d seats: %d plays of a face-down exiled card by a player who is not its looker", seats, n.playedOther)
	}
	if seats == 4 && n.lookerAt[2]+n.lookerAt[3] == 0 {
		t.Errorf("4 seats: no looker at seat 2 or 3 (lookers %v)", n.lookerAt)
	}
}

func TestFdsearchLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	for _, seats := range []int{2, 4} {
		n := runFdsearch(t, seats, 64, false)
		fdsearchCheck(t, seats, n)
	}
}

// TestFdsearchMutation leaves the searched cards face up in the kernel
// (DebugExileFaceUp): the projection loses FFaceDown on each, so some game
// must diverge.
func TestFdsearchMutation(t *testing.T) {
	if isolate(t) {
		return
	}
	n := runFdsearch(t, 2, 64, true)
	if n.divs == 0 {
		t.Fatalf("DebugExileFaceUp mutation in %d games with no divergence", n.games)
	}
	t.Logf("mutation diverged in game %d", n.games)
}

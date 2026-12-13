package oracle

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// The copytrigab pool: AbilityCast "copy that ability" triggers of the
// classes other than TrigAbCastAny (CR 602.2, 603.2, 707.10, 707.10c).
// Illusionist's Bracers and Battlemage's Bracers watch the equipped
// creature's non-mana activations (Prodigal Sorcerer, Mogg Fanatic, Llanowar
// Elves's mana ability must not fire them), Rings of Brighthearth every
// non-mana activation its controller makes (equip, Icy Manipulator), and
// Chandra's Regulator Chandra Nalaar's loyalty abilities. Kurkesh (an
// artifact's activations) and Rowan's Talent (the enchanted planeswalker's
// loyalty abilities) lower through the same arm. Rings, Battlemage's
// Bracers, Kurkesh and the Regulator pay Cost$ on the trigger's ability. dirac is
// two-seat, so the games are two-player.

var kCopyTrigAbDecks = [2][]cardset.Entry{
	{
		{Name: "Illusionist's Bracers", Count: 3}, {Name: "Battlemage's Bracers", Count: 3}, {Name: "Rings of Brighthearth", Count: 3},
		{Name: "Prodigal Sorcerer", Count: 4}, {Name: "Mogg Fanatic", Count: 3}, {Name: "Llanowar Elves", Count: 3},
		{Name: "Icy Manipulator", Count: 2}, {Name: "Kurkesh, Onakke Ancient", Count: 2},
		{Name: "Forest", Count: 6}, {Name: "Mountain", Count: 7}, {Name: "Island", Count: 4},
	},
	{
		{Name: "Chandra's Regulator", Count: 4}, {Name: "Chandra Nalaar", Count: 4}, {Name: "Rings of Brighthearth", Count: 2},
		{Name: "Prodigal Sorcerer", Count: 3}, {Name: "Mogg Fanatic", Count: 3}, {Name: "Shock", Count: 3},
		{Name: "Grizzly Bears", Count: 1}, {Name: "Rowan's Talent", Count: 2}, {Name: "Llanowar Elves", Count: 2},
		{Name: "Forest", Count: 4}, {Name: "Mountain", Count: 8}, {Name: "Island", Count: 4},
	},
}

var copyTrigAbCopiers = map[string]bool{
	"Illusionist's Bracers": true, "Battlemage's Bracers": true, "Rings of Brighthearth": true, "Chandra's Regulator": true,
	"Kurkesh, Onakke Ancient": true, "Rowan's Talent": true,
}

type copyTrigAbStats struct {
	games, divs, stalls int
	copies              map[string]int // StackCopy of an ability while a copier's trigger resolves, by copier
	retargeted          int            // a copy whose target the new-target election changed
	asks                int            // gorge new-target elections posed
	fires               dirac.AbilityCastStats
}

// copyTrigAbProbe counts gorge's new-target elections and the answers that
// pick a target the copy did not inherit.
type copyTrigAbProbe struct {
	base       Policy
	asks       int
	retargeted int
}

func (p *copyTrigAbProbe) Pick(c *PickCtx) Canon {
	a := p.base.Pick(c)
	g := c.G
	if g == nil {
		return a
	}
	if d := g.Pending(); d != nil && d.ResumeKind == "copy_targets" {
		p.asks++
		// the decision's Source is the copy; gorge lists its kept targets
		// first (copy_targets keep-current), so a later option is a new one
		if o := g.E.G.Obj(d.Source); o != nil && o.Ability != nil {
			if opt, ok := g.GorgeOption(a); ok && opt.Kind != "done" && opt.Index >= len(o.Targets) {
				p.retargeted++
			}
		}
	}
	return a
}

func copyTrigAbSource(g *state.Game, o *state.Object) string {
	if o == nil {
		return ""
	}
	if src := g.Obj(o.Source); src != nil && src.Face() != nil {
		return src.Face().Name
	}
	return ""
}

func runCopyTrigAb(t *testing.T, seeds int, mutate bool) copyTrigAbStats {
	t.Helper()
	reg, err := cards.SharedCorpus(corpusDirOrSkip(t))
	if err != nil {
		t.Fatal(err)
	}
	set, err := cardset.RawByName("copytrigab")
	if err != nil {
		t.Fatal(err)
	}
	st := copyTrigAbStats{copies: map[string]int{}}
	old := dirac.DebugAbilityCastNoIdentity
	dirac.DebugAbilityCastNoIdentity = mutate
	dirac.DebugAbilityCastStats = &st.fires
	defer func() {
		dirac.DebugAbilityCastNoIdentity = old
		dirac.DebugAbilityCastStats = nil
	}()
	var decks [2][]*cards.Card
	for s, d := range kCopyTrigAbDecks {
		for _, e := range d {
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
	// every card lowers: Matchup refuses a card the pool's table lacks
	tbl, _, _, err := set.Matchup(kCopyTrigAbDecks[0], kCopyTrigAbDecks[1])
	if err != nil {
		t.Fatal(err)
	}
	for seed := uint64(1); seed <= uint64(seeds); seed++ {
		cfg := Config{GorgeAutopaySurface: seed%2 == 0}
		m, err := NewMatchup(reg, [2]string{"copytrigab-a", "copytrigab-b"}, decks, 1)
		if err != nil {
			t.Fatal(err)
		}
		k, err := SetSide(set, tbl, cfg)(m, seed)
		if err != nil {
			t.Fatal(err)
		}
		g, err := NewGorgeSide(m, seed, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		pr := &copyTrigAbProbe{base: castActivatePlayedPolicy(seed, map[string]int{})}
		res := LockstepLed(m, seed, g, k, pr, RunConfig{Config: cfg, MaxDecisions: 3000, MaxTurns: 25})
		CloseSide(k)
		st.games++
		if strings.HasPrefix(res.Stall, KernelStallPrefix) {
			st.stalls++
			t.Logf("seed %d: %s", seed, res.Stall)
		}
		if d := res.Div; d != nil {
			st.divs++
			if !mutate {
				t.Errorf("seed %d: diverged at decision %d: %s %s %v %s\nref %v\nker %v", seed, d.At, d.What, d.Field, d.Diff, d.Detail, d.RefOptions, d.KerOptions)
			}
		}
		gm := g.E.G
		resolving := ""
		for _, ev := range g.E.L.Events {
			switch ev.Kind {
			case events.Resolve:
				resolving = copyTrigAbSource(gm, gm.Obj(ev.Obj))
			case events.StackCopy:
				if o := gm.Obj(ev.Obj); o != nil && o.Ability != nil && copyTrigAbCopiers[resolving] {
					st.copies[resolving]++
				}
			}
		}
		st.asks += pr.asks
		st.retargeted += pr.retargeted
	}
	return st
}

func TestCopyTriggeringAbilityLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	st := runCopyTrigAb(t, 64, false)
	t.Logf("%d games, %d divergences, %d stalls; copies %v; %d new-target asks, %d copies retargeted; firings activated=%d loyalty=%d",
		st.games, st.divs, st.stalls, st.copies, st.asks, st.retargeted, st.fires.Fires[kop.TrigAbCastActivated], st.fires.Fires[kop.TrigAbCastLoyalty])
	if st.divs != 0 || st.stalls != 0 {
		t.Fatalf("%d divergences, %d stalls", st.divs, st.stalls)
	}
	total := 0
	for _, n := range st.copies {
		total += n
	}
	if total < 10 {
		t.Errorf("only %d non-TrigAbCastAny copies of a triggering ability (need 10)", total)
	}
	if st.fires.Fires[kop.TrigAbCastLoyalty] == 0 || st.copies["Chandra's Regulator"] == 0 || st.copies["Rowan's Talent"] == 0 {
		t.Errorf("a loyalty-class copier never copied (firings %d, copies %v)", st.fires.Fires[kop.TrigAbCastLoyalty], st.copies)
	}
	if st.retargeted == 0 {
		t.Errorf("no copy took a new target")
	}
}

// TestCopyTriggeringAbilityMutation queues the non-TrigAbCastAny copy
// triggers with amount 0 again: the kernel's copy then finds nothing while
// gorge copies, so some game must diverge.
func TestCopyTriggeringAbilityMutation(t *testing.T) {
	if isolate(t) {
		return
	}
	st := runCopyTrigAb(t, 64, true)
	if st.divs == 0 {
		t.Fatalf("identity-dropping mutation in %d games with no divergence", st.games)
	}
	t.Logf("mutation diverged in %d of %d games", st.divs, st.games)
}

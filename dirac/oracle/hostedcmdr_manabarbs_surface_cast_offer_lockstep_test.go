package oracle

import (
	"fmt"
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/engine/state"
)

// TestManabarbsWatchedLandsCastOfferLockstep: seat 0 starts with an untapped
// Tainted Peak and Dragonskull Summit (no Swamp) and holds Roiling Vortex
// ({1}{R}). Under Manabarbs gorge and the kernel both withhold the cast on the
// autopay surface and both list it on the full surface, at 3 life and at 40;
// without Manabarbs both list it on both surfaces (CR 601.2g, 605.3b). The
// board and the four answers are dirac's TestManabarbsWatchedLandsCastOffer.
func TestManabarbsWatchedLandsCastOfferLockstep(t *testing.T) {
	t.Parallel()
	c, err := OpenCorpus(corpusDirOrSkip(t), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, life := range []int{3, 40} {
		for _, barbs := range []bool{true, false} {
			for _, autopay := range []bool{true, false} {
				t.Run(fmt.Sprintf("life%d_barbs%v_autopay%v", life, barbs, autopay), func(t *testing.T) {
					t.Parallel()
					manabarbsOfferLockstep(t, c, life, barbs, autopay, !(barbs && autopay))
				})
			}
		}
	}
}

// manabarbsOfferLockstep plays the board's first turn in lockstep and requires
// seat 0's first main-phase list, the same on both sides, to hold the Roiling
// Vortex cast exactly when want.
func manabarbsOfferLockstep(t *testing.T, c *Corpus, life int, barbs, autopay, want bool) {
	t.Helper()
	bf := `"Tainted Peak","Dragonskull Summit"`
	placed := 2
	if barbs {
		bf, placed = `"Manabarbs",`+bf, 3
	}
	sc, err := ParseScenario([]byte(fmt.Sprintf(`{"format":"gorge-start-1","focus":"Roiling Vortex","players":2,"opponent":"explore","active":0,
 "setup":{"p0":{"battlefield":[%s],"hand":["Roiling Vortex"],"life":%d},"p1":{}}}`, bf, life)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.ScenarioMatchup(sc, 0)
	if err != nil {
		t.Fatal(err)
	}
	set, tbl := scriptedStartTable(t, "hosted-cmdr", m)
	cfg := Config{GorgeAutopaySurface: autopay}
	seed := sc.GameSeed(1)
	lead, err := NewGorgeSide(m, seed, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	scriptedStartPlaced(t, lead, m, seed)
	var onBF []string
	for _, id := range lead.E.G.Zone(state.ZBattlefield, 0) {
		if lead.E.G.Obj(id).Tapped {
			t.Fatalf("precondition: %s starts tapped", firstFaceName(lead.E.G, id))
		}
		onBF = append(onBF, firstFaceName(lead.E.G, id))
	}
	if len(onBF) != placed || !slices.Contains(onBF, "Tainted Peak") || !slices.Contains(onBF, "Dragonskull Summit") ||
		slices.Contains(onBF, "Manabarbs") != barbs {
		t.Fatalf("precondition: seat 0's battlefield is %v", onBF)
	}
	hand := lead.E.G.Zone(state.ZHand, 0)
	if len(hand) != 1 || firstFaceName(lead.E.G, hand[0]) != "Roiling Vortex" {
		t.Fatalf("precondition: seat 0's hand is not the one Roiling Vortex (%d cards)", len(hand))
	}
	vortex := lead.InstRef(hand[0])
	if vortex == RefNone {
		t.Fatal("precondition: the Roiling Vortex has no canonical reference")
	}
	k, err := SetSide(set, tbl, cfg)(m, seed)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseSide(k)
	// Both sides pass every priority through turn 1; the lockstep compares each
	// list, and the policy keeps seat 0's first main-phase one.
	var main1 []Canon
	pass := PolicyFunc(func(p *PickCtx) Canon {
		if main1 == nil && p.D.Kind == DPriority && p.D.Player == 0 && p.G.E.G.Step == state.StepMain1 {
			main1 = slices.Clone(p.D.Options)
		}
		return p.D.Options[0]
	})
	res := LockstepLed(m, seed, lead, k, pass, RunConfig{Config: cfg, MaxDecisions: 40, MaxTurns: 2})
	if !res.Clean() {
		if res.Div == nil {
			t.Fatalf("not clean without a divergence: stall %q, unmodelled %v", res.Stall, res.StallUnmodelled)
		}
		t.Fatalf("diverged at decision %d: %s %s %v (%s) gorge %v kernel %v", res.Div.At, res.Div.What, res.Div.Field,
			res.Div.Diff, res.Div.Detail, res.Div.RefOptions, res.Div.KerOptions)
	}
	if main1 == nil {
		t.Fatalf("precondition: seat 0 never held priority in main phase 1 (%d decisions, stall %q)", res.Decisions, res.Stall)
	}
	offered := false
	for _, a := range main1 {
		offered = offered || a.Kind() == ActCast && a.Src() == vortex
	}
	if main1[0].Kind() != ActPass {
		t.Fatalf("precondition: the first main-phase option is not pass: %v", actionStrings(main1))
	}
	if offered != want {
		t.Errorf("both sides list the cast = %v, want %v; options %v", offered, want, actionStrings(main1))
	}
	t.Logf("main phase 1 options of both sides: %v", actionStrings(main1))
}

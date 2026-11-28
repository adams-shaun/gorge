package oracle

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/state"
)

// passChainRevisitRepro is a four-seat hosted-cmdr pod (kfuzz -kernel
// hosted-cmdr -seats 4 -policy heuristic -surface autopay, pod 191 of the pool
// before its re-pin). At decision 1455, in seat 2's second main phase, seat 2
// holds Gravecrawler in its graveyard (cast from there while it controls a
// Zombie), Sol Ring in hand and nine untapped Swamps, and seat 0 controls
// Manabarbs and Valgavoth, Harrower of Souls. Every Swamp is a census gap
// (Manabarbs' tap damage), so both casts are priced by the prefix search. Its
// first pass resolves a Manabarbs trigger, whose damage sets off Valgavoth's
// first life-loss trigger, so the stack is as deep as before. Keyed by the
// stack's size, that payer state was one the search had visited, the line
// died short of the empty stack, and both casts were withheld. They are legal:
// the Swamps are tapped while casting (CR 601.2g), and Manabarbs' triggers go
// on the stack above the spell.
const passChainRevisitRepro = "pass_chain_fresh_trigger_offers_sorcery_speed_cast_four_seat_pod"

// passChainRevisitAt is the decision the recording diverged at.
const passChainRevisitAt = 1455

// TestHostedCmdrPassChainRevisitLockstep replays the pod past decision 1455
// with no divergence, after checking the board the search runs on there and
// that the decision offers the Gravecrawler and Sol Ring casts. A divergence
// compares both engines' options, so no divergence with both casts on the
// leader's menu means both engines offer them.
func TestHostedCmdrPassChainRevisitLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	r, err := ReadRepro(filepath.Join("testdata", "repro", passChainRevisitRepro+".repro.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Actions) != passChainRevisitAt {
		t.Fatalf("%d recorded actions, want the %d up to the divergence", len(r.Actions), passChainRevisitAt)
	}
	script := &ScriptPolicy{Actions: r.Actions}
	checked := false
	res := hostedCmdrPodReplayWith(t, passChainRevisitRepro, PolicyFunc(func(c *PickCtx) Canon {
		if c.Seq == passChainRevisitAt {
			checked = true
			passChainRevisitBoard(t, c)
			passChainRevisitCasts(t, c)
		}
		return script.Pick(c)
	}), func(*GorgeSide) {})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) {
		t.Fatalf("kernel stall %q after %d decisions", res.Stall, res.Decisions)
	}
	if script.Skipped != 0 {
		t.Fatalf("replay skipped %d recorded actions: its game path has drifted", script.Skipped)
	}
	if !checked || res.Decisions <= passChainRevisitAt {
		t.Fatalf("%d decisions (board checked %v): the game must go past decision %d", res.Decisions, checked, passChainRevisitAt)
	}
}

// passChainRevisitBoard checks the precondition at the recorded decision: seat
// 2's priority in its own main phase with an empty stack, Gravecrawler in its
// graveyard beside a Zombie it controls, untapped Swamps, and seat 0's
// Manabarbs and Valgavoth on the battlefield.
func passChainRevisitBoard(t *testing.T, c *PickCtx) {
	t.Helper()
	if c.G == nil {
		t.Fatal("precondition: gorge does not lead")
	}
	g := c.G.E.G
	if c.D.Player != 2 || g.Active != 2 || len(g.Stack) != 0 {
		t.Fatalf("precondition: decision for seat %d, active seat %d, %d stack items: want seat 2's own empty-stack priority", c.D.Player, g.Active, len(g.Stack))
	}
	named := func(z state.Zone, p state.PlayerID, name string, ok func(*state.Object) bool) int {
		n := 0
		for _, id := range g.Zone(z, p) {
			o := g.Obj(id)
			if o != nil && firstFaceName(g, id) == name && (ok == nil || ok(o)) {
				n++
			}
		}
		return n
	}
	untapped := func(o *state.Object) bool { return !o.Tapped }
	if named(state.ZGraveyard, 2, "Gravecrawler", nil) == 0 {
		t.Fatal("precondition: no Gravecrawler in seat 2's graveyard")
	}
	if named(state.ZBattlefield, 2, "Zombie Token", nil) == 0 {
		t.Fatal("precondition: seat 2 controls no Zombie token")
	}
	if n := named(state.ZBattlefield, 2, "Swamp", untapped); n < 2 {
		t.Fatalf("precondition: seat 2 has %d untapped Swamps", n)
	}
	if named(state.ZHand, 2, "Sol Ring", nil) == 0 {
		t.Fatal("precondition: no Sol Ring in seat 2's hand")
	}
	if named(state.ZBattlefield, 0, "Manabarbs", nil) != 1 || named(state.ZBattlefield, 0, "Valgavoth, Harrower of Souls", nil) != 1 {
		t.Fatal("precondition: seat 0 does not control Manabarbs and Valgavoth")
	}
}

// passChainRevisitCasts requires the decision to offer the Gravecrawler
// graveyard cast, and gorge's prefix search to price the Sol Ring cast. Sol
// Ring is a plain cast from the hand, which the autopay surface leaves off the
// menu when the planner prices it only through a script (gorge.go, "a plain
// cast the planner does not price"), so its half is read off gorge's potential
// plans: a script and no verdict, where the stack-size key left it
// census_incomplete.
func passChainRevisitCasts(t *testing.T, c *PickCtx) {
	t.Helper()
	offered := false
	for _, a := range c.D.Options {
		if a.Kind() == ActCast && refCardName(c.G, a.Src()) == "Gravecrawler" {
			offered = true
		}
	}
	if !offered {
		t.Errorf("decision %d does not offer the Gravecrawler cast: options %v", passChainRevisitAt, c.D.Options)
	}
	g := c.G.E.G
	solRing := false
	for _, pp := range c.G.E.PotentialPaymentPlans(state.PlayerID(c.D.Player)) {
		if pp.Action.Kind != "cast" || firstFaceName(g, pp.Action.Obj) != "Sol Ring" {
			continue
		}
		solRing = true
		if pp.Reason != "" || len(pp.Script) == 0 {
			t.Errorf("Sol Ring's potential play: reason %q %q, %d script steps; want a script that pays it", pp.Reason, pp.Detail, len(pp.Script))
		}
	}
	if !solRing {
		t.Error("precondition: gorge lists no potential play for Sol Ring")
	}
}

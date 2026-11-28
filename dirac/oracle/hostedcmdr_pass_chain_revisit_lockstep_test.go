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
// Zombie) and nine untapped Swamps, and seat 0 controls Manabarbs and
// Valgavoth, Harrower of Souls. Every Swamp is a census gap (Manabarbs' tap
// damage), so the cast is priced by gorge's prefix search. Its first pass
// resolves a Manabarbs trigger, whose damage sets off Valgavoth's first
// life-loss trigger. The stack is as deep as before, the payer state's key is
// one the search visited, and the line ends short of the empty stack the
// creature spell needs (CR 117.5, 307.1). The kernel resolved the whole chain
// at once and offered the cast gorge does not.
const passChainRevisitRepro = "pass_chain_revisit_withholds_sorcery_speed_cast_four_seat_pod"

// passChainRevisitAt is the decision the recording diverged at.
const passChainRevisitAt = 1455

// TestHostedCmdrPassChainRevisitLockstep replays the pod past decision 1455
// with no divergence, after checking the board the search runs on there.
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
	if named(state.ZBattlefield, 0, "Manabarbs", nil) != 1 || named(state.ZBattlefield, 0, "Valgavoth, Harrower of Souls", nil) != 1 {
		t.Fatal("precondition: seat 0 does not control Manabarbs and Valgavoth")
	}
}

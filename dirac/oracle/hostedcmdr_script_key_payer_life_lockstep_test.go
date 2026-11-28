package oracle

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// scriptKeyPayerLifeRepro is hosted-cmdr pod 130 of the seed-1 four-seat
// heuristic sweep (science-pip vs tinker-time vs foundations-tramplesaurus-rex
// vs valgavoth-endless-punishment, Gimbal, Gremlin Prodigy the tinker-time
// commander). p1's Hedron Detonator exiles Dance with Calamity ({7}{R}) from
// the top of p1's library, and p1 may play it this turn. p3's Manabarbs puts
// every land of p1's in the prefix search's census gaps. p3's Ob Nixilis,
// Captive Kingpin triggers each time a Manabarbs trigger deals p1 1 damage, so
// after a pass the stack keeps its size. gorge's search dedup key had no life
// total, so it counted the state after the first pass as already seen, and
// the line that taps all eight lands and lets the triggers resolve before the
// sorcery-speed cast (CR 307.1, 117.3b, 603.3) was cut. Its plain run spent
// 600 nodes and its may-play run 1024, and the cast stayed unoffered, while
// the kernel offered it. The recording runs to the cast and its first
// "exile the top card" answer.
const scriptKeyPayerLifeRepro = "script_key_payer_life_pass_chain_four_seat_pod"

// scriptKeyPayerLifeAt is the decision the pod diverged at: p1's priority
// right after the exile, where gorge offered only pass.
const scriptKeyPayerLifeAt = 1809

// scriptKeyPayerLifeCast is the recorded decision at which p1 casts Dance with
// Calamity from exile.
const scriptKeyPayerLifeCast = 1836

// TestHostedCmdrScriptKeyPayerLifeLockstep replays the pod in lockstep. At the
// decision it diverged at, gorge offers the may-play cast that the recording
// later makes, and gorge's log shows Hedron Detonator's exile and the cast
// from exile. Past the recording, every "exile another card" ask is declined:
// the recorded game's later answers keep exiling until the kernel's
// remembered-card capacity stalls, which is a separate kernel limit.
func TestHostedCmdrScriptKeyPayerLifeLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	r, err := ReadRepro(filepath.Join("testdata", "repro", scriptKeyPayerLifeRepro+".repro.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Actions) <= scriptKeyPayerLifeCast {
		t.Fatalf("%d recorded actions, want the cast at %d among them", len(r.Actions), scriptKeyPayerLifeCast)
	}
	cast := r.Actions[scriptKeyPayerLifeCast]
	script := &ScriptPolicy{Actions: r.Actions}
	offered := false
	res := hostedCmdrPodReplayWith(t, scriptKeyPayerLifeRepro, PolicyFunc(func(c *PickCtx) Canon {
		if c.Seq == scriptKeyPayerLifeAt {
			for _, o := range c.D.Options {
				offered = offered || o == cast
			}
		}
		if c.Seq < len(r.Actions) {
			return script.Pick(c)
		}
		for _, o := range c.D.Options {
			if strings.HasPrefix(o.String(), "choose:no") {
				return o
			}
		}
		return c.D.Options[0]
	}), func(g *GorgeSide) {
		exiled, castFromExile := false, false
		for i := range g.E.L.Events {
			e := &g.E.L.Events[i]
			o := g.E.G.Obj(e.Obj)
			if o == nil || o.Card == nil || len(o.Card.Faces) == 0 || o.Card.Faces[0].Name != "Dance with Calamity" {
				continue
			}
			exiled = exiled || e.Kind == events.MoveZone && e.To == state.ZExile && !castFromExile
			castFromExile = castFromExile || e.Kind == events.PutOnStack && e.From == state.ZExile
		}
		if !exiled || !castFromExile {
			t.Errorf("gorge's log: Dance with Calamity exiled %v, cast from exile %v; the pod no longer reaches the scenario", exiled, castFromExile)
		}
	})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v %s", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff, res.Div.Detail)
	}
	if strings.HasPrefix(res.Stall, KernelStallPrefix) {
		t.Fatalf("kernel stall %q after %d decisions", res.Stall, res.Decisions)
	}
	if script.Skipped != 0 {
		t.Fatalf("replay skipped %d recorded actions: its game path has drifted", script.Skipped)
	}
	if !offered {
		t.Fatalf("decision %d: the cast %v is not among the options", scriptKeyPayerLifeAt, cast)
	}
	if res.Decisions <= scriptKeyPayerLifeCast {
		t.Fatalf("%d decisions, the game must go past the cast at %d", res.Decisions, scriptKeyPayerLifeCast)
	}
}

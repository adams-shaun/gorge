package oracle

import (
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/engine/state"
)

// TestHostedCmdrTapsDeferredPassChainRevisitLockstep: a four-seat hosted-cmdr
// pod (kfuzz -kernel hosted-cmdr -seats 4 -policy heuristic -surface full
// -mulligans 1, pod 9 of the slice at 9befa6eed9). At decision 1310, p2's
// main phase on turn 30, p2 has six untapped Plains under p1's Manabarbs and
// p1's Valgavoth, Harrower of Souls, and holds Swords to Plowshares beside
// four white creatures and Secret Rendezvous. Every Plains is Taps-deferred,
// so each cast takes gorge's prefix search; a sorcery-speed cast waits for the
// Manabarbs triggers, and the first one's damage triggers Valgavoth, so the
// stack after that pass is as deep as before it. Keyed by the stack's size,
// that payer state read as visited and gorge offered the instant alone while
// the kernel offered all six. The casts are legal (CR 601.2g: the Plains are
// tapped while casting, and Manabarbs' triggers go on the stack above the
// spell), so both engines must list all six.
func TestHostedCmdrTapsDeferredPassChainRevisitLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	const name, at = "taps_deferred_pass_chain_revisit_four_seat_pod", 1310
	r, err := ReadRepro("testdata/repro/" + name + ".repro.json")
	if err != nil {
		t.Fatal(err)
	}
	script := &ScriptPolicy{Actions: r.Actions}
	var hand, board []string
	var casts []string
	reached := false
	pol := PolicyFunc(func(p *PickCtx) Canon {
		if p.Seq == at && p.D.Player == 2 && p.G != nil {
			reached = true
			g := p.G.E.G
			byRef := map[Ref]string{}
			for _, id := range g.Zone(state.ZHand, 2) {
				hand = append(hand, firstFaceName(g, id))
				byRef[p.G.InstRef(id)] = firstFaceName(g, id)
			}
			for pl := range g.Players {
				for _, id := range g.Zone(state.ZBattlefield, state.PlayerID(pl)) {
					board = append(board, firstFaceName(g, id))
				}
			}
			for _, a := range p.D.Options {
				if a.Kind() == ActCast {
					casts = append(casts, byRef[a.Src()])
				}
			}
		}
		return script.Pick(p)
	})
	res := hostedCmdrPodReplayWith(t, name, pol, func(*GorgeSide) {})
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v gorge %v kernel %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff,
			res.Div.RefOptions, res.Div.KerOptions)
	}
	if !reached {
		t.Fatalf("precondition: p2 never held decision %d (%d decisions)", at, res.Decisions)
	}
	for _, c := range []string{"Manabarbs", "Valgavoth, Harrower of Souls"} {
		if !slices.Contains(board, c) {
			t.Fatalf("precondition: no %s on the battlefield at decision %d: %v", c, at, board)
		}
	}
	for _, c := range []string{"Swords to Plowshares", "Serra Avenger", "Angel of Finality", "Secret Rendezvous"} {
		if !slices.Contains(hand, c) {
			t.Fatalf("precondition: p2's hand at decision %d lacks %s: %v", at, c, hand)
		}
	}
	want := []string{"Angel of Finality", "Secret Rendezvous", "Seraph of the Sword", "Serra Avenger", "Starnheim Aspirant", "Swords to Plowshares"}
	got := slices.Clone(casts)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("both sides list the casts %v at decision %d, want %v", got, at, want)
	}
	if res.Decisions <= at {
		t.Fatalf("stall %q after %d decisions, want a clean game past %d", res.Stall, res.Decisions, at)
	}
}

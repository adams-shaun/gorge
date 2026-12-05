package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestAnnounceActivationsPosesTheManaWindow: under Config.AnnounceActivations
// an activation the pool cannot pay is announced (CR 602.2b): the engine taps
// nothing by its own planner and poses the CR 601.2g window with one "mana"
// option per source, so the payer picks the sources. Spectral Sailor's
// "{3}{U}: Draw a card" over five Islands is paid with the four the payer
// names -- the last four, never the planner's choice of the first -- and the
// ability goes on the stack.
func TestAnnounceActivationsPosesTheManaWindow(t *testing.T) {
	t.Parallel()
	e, _, _ := newFixtureDeck(t, 9611, ppFiller)
	e.paidManaCensus = true
	e.announceActivations = true
	sailor := onBoardCard(t, e, 0, corpusCard(t, "Spectral Sailor"))
	var lands []state.ObjID
	for i := 0; i < 5; i++ {
		lands = append(lands, onBoard(t, e, 0, lrIsland))
	}
	d := ppPriority(t, e)
	opt, ok := autopayAbilityOffer(d, sailor)
	if !ok {
		t.Fatalf("Spectral Sailor's draw not offered: %+v", d.Options)
	}
	stackBefore := len(e.G.Stack)
	if err := e.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{opt.Index}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range lands[1:] {
		w := e.Pending()
		if w == nil || w.Kind != decision.KChoose || w.ManaPayment == nil {
			t.Fatalf("CR 602.2b: want the announced mana window, pending %+v (tapped %v)", w, tappedOf(e, lands))
		}
		idx := -1
		for _, o := range w.Options {
			if o.Kind == "mana" && o.Obj == want {
				idx = o.Index
			}
		}
		if idx < 0 {
			t.Fatalf("window offers no mana option for land %d: %+v", want, w.Options)
		}
		if err := e.Submit(decision.Intent{Seq: w.Seq, Player: w.Player, Choices: []int{idx}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(e.G.Stack); got != stackBefore+1 {
		t.Fatalf("stack %d -> %d, want the ability on the stack (pending %+v)", stackBefore, got, e.Pending())
	}
	if got := tappedOf(e, lands); got[0] || !got[1] || !got[2] || !got[3] || !got[4] {
		t.Fatalf("tapped %v, want the last four Islands only", got)
	}
}

func tappedOf(e *Engine, ids []state.ObjID) []bool {
	out := make([]bool, len(ids))
	for i, id := range ids {
		out[i] = e.G.Obj(id).Tapped
	}
	return out
}

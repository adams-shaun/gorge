package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestScriptSearchPayerLeftIsADeadEnd pins the hosted-cmdr pod hang's cost
// (valgavoth-endless-punishment pods, autopay m0): in a four-seat game a payer
// who loses mid-search (a painland or Manabarbs ping at 1 life) leaves the
// game while it goes on (CR 800.4a), so the clone poses another seat's
// decision. The payer decides nothing again, so the node is a dead end; visit
// must see that at once and not pass the other seats' priority on the clone
// (up to eight full steps of a four-seat board, thousands of such children a
// game), keeping the node count and approx the pass loop gave.
func TestScriptSearchPayerLeftIsADeadEnd(t *testing.T) {
	t.Parallel()
	e := newSeats(t, 4)
	const payer = state.PlayerID(0)
	var card state.ObjID
	for i := range e.G.Objs {
		if o := &e.G.Objs[i]; o.Owner == payer && o.Card != nil {
			card = o.ID
			break
		}
	}
	if card == 0 {
		t.Fatal("precondition: the payer owns no card")
	}
	sr := e.newScriptSearch(payer, decision.PotentialAction{Kind: optCast, Obj: card}, 0, potentialScriptNodes)
	if sr == nil {
		t.Fatal("precondition: no script search")
	}
	sr.passes = true
	// The search starts at the payer's priority; the payer passes, another
	// seat acts, and the payer leaves.
	pd := e.Pending()
	pass := -1
	for _, o := range pd.Options {
		if o.Kind == "pass" {
			pass = o.Index
		}
	}
	if pass < 0 {
		t.Fatal("precondition: the payer's priority has no pass")
	}
	if err := e.Submit(decision.Intent{Seq: pd.Seq, Player: payer, Choices: []int{pass}}); err != nil {
		t.Fatalf("precondition: the payer's pass: %v", err)
	}
	e.losePlayer(payer, "test: the payer leaves the game")
	c := e.hypClone(e)
	defer e.hypRelease(c)
	d := c.Pending()
	if !c.G.Players[payer].Lost || c.G.Over || d == nil || d.Player == payer || d.Kind != decision.KPriority {
		t.Fatalf("precondition: the payer has left a game that goes on, another seat to act (lost=%v over=%v pending=%+v)",
			c.G.Players[payer].Lost, c.G.Over, d)
	}
	n0 := len(c.L.Events)
	if sr.visit(e, c, 0, false) {
		t.Fatal("a payer who has left the game cannot reach a paying priority")
	}
	if sr.nodes != 1 || !sr.approx {
		t.Fatalf("the dead end is one node and approx, as the pass loop counted it: nodes=%d approx=%v", sr.nodes, sr.approx)
	}
	if n := len(c.L.Events); n != n0 {
		t.Fatalf("visit played on after the payer left: %d events on the clone", n-n0)
	}
}

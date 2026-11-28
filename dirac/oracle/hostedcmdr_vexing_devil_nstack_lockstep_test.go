package oracle

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/state"
)

// hostedCmdrVexingDevilNStackRepro is a four-seat hosted-cmdr pod (full
// surface, random policy, mulligans 1, pod 67) in which seat 0 casts Vexing
// Devil and seat 1, the first opponent asked, declines the 4 damage. gorge keeps the
// enters trigger on the stack and asks the next opponent (CR 101.4); a kernel
// that asks one opponent only resolves it there, and the stacks differ.
const hostedCmdrVexingDevilNStackRepro = "hosted_cmdr_vexing_devil_offer_stays_on_stack"

// hostedCmdrVexingDevilNStackAt is the recorded decision: the first projected
// after the first opponent's decline.
const hostedCmdrVexingDevilNStackAt = 304

// TestHostedCmdrVexingDevilNStackLockstep replays the pod in lockstep past its
// recorded decision, declining the offers the recording stops short of: the
// trigger stays on the stack until the last of the three opponents answers.
func TestHostedCmdrVexingDevilNStackLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	reg := synthReg(t)
	r, err := ReadRepro(filepath.Join("testdata", "repro", hostedCmdrVexingDevilNStackRepro+".repro.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Actions) != hostedCmdrVexingDevilNStackAt {
		t.Fatalf("%d recorded actions, want the %d up to the first decline", len(r.Actions), hostedCmdrVexingDevilNStackAt)
	}
	m, err := r.Matchup(reg)
	if err != nil {
		t.Fatal(err)
	}
	set, err := cardset.ByName("hosted-cmdr")
	if errors.Is(err, cardset.ErrNoTables) || errors.Is(err, cardset.ErrNoCorpus) {
		t.Skipf("no hosted-cmdr table (make dirac-tables): %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	set = cardset.AllowUnverified(set)
	es := make([][]cardset.Entry, 0, 4)
	for _, names := range [][]string{r.Cards[0], r.Cards[1], r.MoreCards[0], r.MoreCards[1]} {
		es = append(es, ReproEntries(reg, set, names))
	}
	tbl, _, err := set.MatchupN(es)
	if err != nil {
		t.Fatal(err)
	}
	rc := r.RunConfig()
	rc.MaxDecisions = len(r.Actions) + 200
	k, err := SetSide(set, tbl, rc.Config)(m, r.Seed)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseSide(k)
	const firstAsk = hostedCmdrVexingDevilNStackAt - 1
	script := &ScriptPolicy{Actions: r.Actions}
	var asked []uint8
	devilStacked := func(g *state.Game) bool {
		return slices.ContainsFunc(g.Stack, func(id state.ObjID) bool {
			o := g.Obj(id)
			if o == nil {
				return false
			}
			src := g.Obj(o.Source)
			return src != nil && src.Face() != nil && src.Face().Name == "Vexing Devil"
		})
	}
	after := false // the decision after the walk saw the trigger gone
	res := Lockstep(m, r.Seed, k, PolicyFunc(func(c *PickCtx) Canon {
		if c.Seq == firstAsk+3 {
			after = !devilStacked(c.G.E.G)
		}
		if c.Seq < firstAsk || c.Seq >= firstAsk+3 {
			return script.Pick(c)
		}
		if len(c.D.Options) != 2 || !devilStacked(c.G.E.G) {
			t.Errorf("decision %d: %d options, devil trigger on the stack %v: want its pay and decline pair",
				c.Seq, len(c.D.Options), devilStacked(c.G.E.G))
		}
		if c.G.E.G.Active != 0 {
			t.Errorf("decision %d: active seat %d, want the controller, seat 0", c.Seq, c.G.E.G.Active)
		}
		asked = append(asked, c.D.Player)
		decline := c.D.Options[len(c.D.Options)-1]
		if c.Seq == firstAsk {
			if got := script.Pick(c); got != decline {
				t.Errorf("decision %d: the recorded answer %v is not the decline %v", c.Seq, got, decline)
			}
		}
		return decline
	}), rc)
	if res.Div != nil {
		t.Fatalf("divergence at %d: %s %s %v", res.Div.At, res.Div.What, res.Div.Field, res.Div.Diff)
	}
	if script.Skipped != 0 {
		t.Fatalf("replay skipped %d recorded actions: its game path has drifted", script.Skipped)
	}
	if res.Decisions <= firstAsk+3 {
		t.Fatalf("%d decisions, the game must go past the walk at %d", res.Decisions, firstAsk)
	}
	if want := []uint8{1, 2, 3}; !slices.Equal(asked, want) {
		t.Fatalf("seats asked %v, want %v", asked, want)
	}
	if !after {
		t.Fatalf("decision %d: Vexing Devil's trigger is still on the stack after the last decline", firstAsk+3)
	}
}

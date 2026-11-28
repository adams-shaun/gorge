package oracle

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/kgen"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/engine/cards"
)

// oldCombatOptions is the capacity this regression is named for: before it,
// the kernel held 512 options and a four-seat pod's blockers declaration could
// offer more (gorge offers every (blocker, attacker) pair).
const oldCombatOptions = 512

// TestCombatOptionsFourSeatTokens plays a four-seat token table whose blockers
// declaration offers more than the old 512 options in lockstep. Four seats of
// two Army of the Damned each make 26 zombies; the policy waits until turn 60,
// declares every attacker, and blocks every pair, so the defending seat poses
// a 26 x 26 blockers declaration (676 pairs). The kernel must hold it rather
// than end the game at its capacity (StallOptions, the four-yay cmdr4 stall
// whose first overflowing declaration was 609 block pairs).
func TestCombatOptionsFourSeatTokens(t *testing.T) {
	reg, err := cards.SharedCorpus(corpusDirOrSkip(t))
	if err != nil {
		t.Fatal(err)
	}
	deck := []cardset.Entry{{Name: "Army of the Damned", Count: 2}, {Name: "Swamp", Count: 38}}
	var pool []*cards.Card
	for _, e := range deck {
		c, ok := reg.Lookup(e.Name)
		if !ok {
			t.Fatalf("%s not in the corpus", e.Name)
		}
		pool = append(pool, c)
	}
	pd, err := kgen.TableFromCards(reg, pool, "combat-options-fourseat")
	if err != nil {
		t.Fatalf("the token table: %v", err)
	}
	set := cardset.Raw(cardset.NewDataSet(pd))
	tbl, ids, err := set.MatchupN([][]cardset.Entry{deck, deck, deck, deck})
	if err != nil {
		t.Fatalf("the four-seat table: %v", err)
	}
	if r := kop.PairGuardN(tbl, 4); r != nil {
		t.Fatalf("the kernel refuses the pod: %s: %s", r.Reason, r.Why)
	}
	m, err := KernelMatchupN(reg, tbl, []string{"token-a", "token-b", "token-c", "token-d"}, ids, nil, 0)
	if err != nil {
		t.Fatalf("the four-seat matchup: %v", err)
	}
	rc := RunConfig{MaxDecisions: 20000, MaxTurns: 100}
	k, err := SetSide(set, tbl, rc.Config)(m, 1)
	if err != nil {
		t.Fatalf("the dirac side: %v", err)
	}
	rec := &combatOptionsRecorder{base: tokenCombatPolicy{attackTurn: 60}}
	res := Lockstep(m, 1, k, rec, rc)
	CloseSide(k)
	if res.Div != nil {
		t.Fatalf("diverged at decision %d: %s %s %s", res.Div.At, res.Div.What, res.Div.Field, res.Div.Detail)
	}
	if res.Stall != "" {
		t.Fatalf("stalled at decision %d (most blockers options %d): %s", res.Decisions, rec.maxBlockers, res.Stall)
	}
	if rec.maxBlockers <= oldCombatOptions {
		t.Fatalf("the pod never posed a blockers declaration past %d options (most %d): the regression was not reached", oldCombatOptions, rec.maxBlockers)
	}
	t.Logf("%d decisions, turn %d, most blockers options %d, most attackers options %d", res.Decisions, res.Turns, rec.maxBlockers, rec.maxAttackrs)
}

// tokenCombatPolicy plays the token table: a land first, then any cast (Army
// of the Damned), every attacker from attackTurn on, and every block.
type tokenCombatPolicy struct{ attackTurn int }

func (p tokenCombatPolicy) Pick(c *PickCtx) Canon {
	switch c.D.Kind {
	case DPriority:
		for _, o := range c.D.Options {
			if o.Kind() == ActPlayLand {
				return o
			}
		}
		for _, o := range c.D.Options {
			if o.Kind() == ActCast {
				return o
			}
		}
	case DAttackers:
		if c.G != nil && int(c.G.E.G.Turn) >= p.attackTurn {
			for _, o := range c.D.Options {
				if o.Kind() == ActAttack {
					return o
				}
			}
		}
		for _, o := range c.D.Options {
			if o.Kind() == ActDone {
				return o
			}
		}
	case DBlockers:
		for _, o := range c.D.Options {
			if o.Kind() == ActBlock {
				return o
			}
		}
		for _, o := range c.D.Options {
			if o.Kind() == ActDone {
				return o
			}
		}
	}
	return c.D.Options[0]
}

// combatOptionsRecorder records the largest combat declaration the leading
// gorge side poses, then answers with base.
type combatOptionsRecorder struct {
	base        Policy
	maxBlockers int
	maxAttackrs int
}

func (r *combatOptionsRecorder) Pick(c *PickCtx) Canon {
	switch c.D.Kind {
	case DBlockers:
		if n := len(c.D.Options); n > r.maxBlockers {
			r.maxBlockers = n
		}
	case DAttackers:
		if n := len(c.D.Options); n > r.maxAttackrs {
			r.maxAttackrs = n
		}
	}
	return r.base.Pick(c)
}

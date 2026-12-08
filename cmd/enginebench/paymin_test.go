// Tests for the forced-minimum payment probe (paymin.go): production is the
// activation's ManaAdd events, not the pool delta, so a source that completes
// the payment by itself still probes as producing its mana; and a colour-choice
// ability that makes more than one mana is probed once per colour option.
//
// The fixtures are hand-built cards and a scripted start (no card corpus
// needed), driven to the CR 601.2g window through Intent.Announce.
package main

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

const (
	// payMinSpark costs one blue mana: the smallest cast, and the one a single
	// source completes on its own.
	payMinSpark = "Name:Test Spark\nManaCost:U\nTypes:Sorcery\nOracle:x\n"
	// payMinPrism taps for two mana of one chosen colour, so its announced
	// window offers one option per colour and every option makes two pips.
	payMinPrism = "Name:Test Prism\nManaCost:2\nTypes:Artifact\nA:AB$ Mana | Cost$ T | Produced$ Combo W U | Amount$ 2 | SpellDescription$ Add two mana of one colour.\nOracle:x\n"
)

// payMinWindowGame builds one game, announces the first payable cast and
// returns the CR 601.2g mana window it opens.
func payMinWindowGame(t *testing.T, deck []*cards.Card, hand, battlefield []int) (*canonGame, *decision.Decision) {
	t.Helper()
	d := payTestGame(t, deck, hand, battlefield, false)
	c := d.c
	c.payMin = true
	c.e = rules.New(c.deal.cfg)
	c.e.Advance()
	c.deal.g = c.e.G
	if err := c.deal.checkDealt(c.e.G); err != nil {
		t.Fatalf("deal: %v", err)
	}
	for {
		p := c.e.Pending()
		if p == nil {
			t.Fatal("no pending decision in a live game")
		}
		switch p.Kind {
		case decision.KStartingPlayer:
			if !c.choose(p, 0) {
				t.Fatal("the starting-player ask was refused")
			}
			continue
		case decision.KPriority:
			c.e.EnsurePaymentActions()
			for i := range p.PaymentActions {
				pa := &p.PaymentActions[i]
				if len(pa.Plans) == 0 {
					continue
				}
				if !c.submit(p, decision.Intent{Seq: p.Seq, Player: p.Player,
					Announce: &decision.AnnounceSelection{ActionID: pa.ID}}) {
					t.Fatalf("announce: %v", c.st.StopDetails)
				}
				w := c.e.Pending()
				if w == nil || w.ManaPayment == nil {
					t.Fatalf("want the announced CR 601.2g window, got %+v", w)
				}
				return c, w
			}
			pass := -1
			for i := range p.Options {
				if p.Options[i].Kind == "pass" {
					pass = i
					break
				}
			}
			if pass < 0 {
				t.Fatalf("priority without a pass option: %+v", p.Options)
			}
			if !c.choose(p, pass) {
				t.Fatal("the pass was refused")
			}
		default:
			t.Fatalf("want a priority decision, got %+v", p)
		}
	}
}

// TestPayMinProbeReadsManaAddEvents is the lane's red test: one untapped
// Island pays a one-pip spell, so activating it completes the payment; the
// pool-delta probe reads zero and the planner finds no plan, while the event
// probe reads the one blue mana the activation added.
func TestPayMinProbeReadsManaAddEvents(t *testing.T) {
	spell := payTestCard(t, payMinSpark)
	deck := payIsleDeck(t, spell, payIsle)
	c, w := payMinWindowGame(t, deck, []int{0, 4, 5, 6, 7, 8, 9}, []int{2})
	cands := c.payCands(w)
	if len(cands) != 1 {
		t.Fatalf("[expect] one offered mana source, got %d: %+v", len(cands), cands)
	}
	want := [6]int64{0, 1, 0, 0, 0, 0}
	if cands[0].prod != want {
		t.Fatalf("[expect] the Island to probe as one blue mana %v, got %v", want, cands[0].prod)
	}
	var pool [6]int64
	for i := 0; i < 6; i++ {
		pool[i] = int64(c.e.G.Players[w.Player].Pool[i])
	}
	steps, ok := c.payMinPlan(cands, w.ManaPayment.Cost, pool)
	if !ok || len(steps) != 1 {
		t.Fatalf("[expect] the one-source plan for {U}, got steps=%+v ok=%v", steps, ok)
	}
	if steps[0].ref != cands[0].ref {
		t.Fatalf("[expect] the plan to tap ref %04x, got %04x", cands[0].ref, steps[0].ref)
	}
}

// TestPayMinProbesEachColourOption checks the multi-pip colour choice: the
// Prism makes two mana of one chosen colour, and the window offers white
// before the blue the spell owes. Reusing the first option's production would
// make the blue option two white mana and lose the cast, so each option needs
// its own probe.
func TestPayMinProbesEachColourOption(t *testing.T) {
	spell, prism := payTestCard(t, payMinSpark), payTestCard(t, payMinPrism)
	land := payTestCard(t, payIsle)
	deck := make([]*cards.Card, 40)
	deck[0], deck[1], deck[2] = spell, prism, land
	for i := 3; i < len(deck); i++ {
		deck[i] = land
	}
	// The Island keeps the cast payable for the engine's own planner; the
	// Prism is dealt first, so its ref is lower and the canonical rank takes it
	// over the Island once both one-source plans exist.
	c, w := payMinWindowGame(t, deck, []int{0, 3, 4, 5, 6, 7, 8}, []int{1, 2})
	cands := c.payCands(w)
	prismObj := c.deal.firstObj[0] + 1
	var white, blue *payCand
	for i := range cands {
		if cands[i].obj != prismObj {
			continue
		}
		switch cands[i].sym {
		case "W":
			white = &cands[i]
		case "U":
			blue = &cands[i]
		}
	}
	if white == nil || blue == nil {
		t.Fatalf("[expect] the Prism's white and blue option, got %+v", cands)
	}
	if want := [6]int64{2, 0, 0, 0, 0, 0}; white.prod != want {
		t.Fatalf("[expect] the white option to probe as two white mana %v, got %v", want, white.prod)
	}
	if want := [6]int64{0, 2, 0, 0, 0, 0}; blue.prod != want {
		t.Fatalf("[expect] the blue option to probe as two blue mana %v, got %v", want, blue.prod)
	}
	var pool [6]int64
	for i := 0; i < 6; i++ {
		pool[i] = int64(c.e.G.Players[w.Player].Pool[i])
	}
	steps, ok := c.payMinPlan(cands, w.ManaPayment.Cost, pool)
	if !ok || len(steps) != 1 || steps[0].obj != prismObj || steps[0].sym != "U" {
		t.Fatalf("[expect] the plan to take the Prism's blue option alone, got steps=%+v ok=%v", steps, ok)
	}
}

// TestPayMinPlanSacrificeSourceLast pins grain rule 2's sacrifice clause: a
// source whose mana ability sacrifices it (a Treasure-like token) is a
// candidate only when no set without one pays, so a creature that pays alone
// is taken before it although rule (a) prefers non-creatures (CR 605.1a,
// 601.2g).
func TestPayMinPlanSacrificeSourceLast(t *testing.T) {
	c, _ := newTestCanonGame(4)
	green := [6]int64{0, 0, 0, 0, 1, 0}
	cands := []payCand{
		{idx: 0, ref: 1, obj: 1, sym: "G", prod: green, sac: true},
		{idx: 1, ref: 2, obj: 2, sym: "G", prod: green, creature: true},
	}
	one := decision.PaymentCost{Mana: decision.ManaAmount{0, 0, 0, 0, 1, 0}}
	steps, ok := c.payMinPlan(cands, one, [6]int64{})
	if !ok || len(steps) != 1 || steps[0].ref != 2 {
		t.Fatalf("payMinPlan = %+v (ok=%v), want the creature (ref 2) before the sacrifice source", steps, ok)
	}
	two := decision.PaymentCost{Mana: decision.ManaAmount{0, 0, 0, 0, 2, 0}}
	steps, ok = c.payMinPlan(cands, two, [6]int64{})
	if !ok || len(steps) != 2 {
		t.Fatalf("payMinPlan for two pips = %+v (ok=%v), want both sources once none pays without the sacrifice", steps, ok)
	}
}

const (
	// payMinGrub is a creature spell, {1}{U}.
	payMinGrub = "Name:Test Grub\nManaCost:1 U\nTypes:Creature Bug\nPT:1/1\nOracle:x\n"
	// payMinConverter lets its controller spend mana as though it were mana of
	// any type to cast creature spells (CR 609.4b), as the any-type static of
	// a spell-scoped permission does.
	payMinConverter = "Name:Test Converter\nManaCost:3\nTypes:Artifact\nS:Mode$ ManaConvert | ValidPlayer$ You | ValidCard$ Creature.YouCtrl | ValidSA$ Spell | ManaConversion$ AnyType->AnyType | Description$ x\nOracle:x\n"
)

// TestAnyTypeCostReachesSpellsOnly: the any-type static prices a creature
// spell's pips as generic, and an activation of the same card pays its pips as
// printed (CR 609.4b: "cast creature spells"). The follower relaxing an
// ability's cost ranked sources by ref alone where the leader needs the
// colour, so the two engines tapped different lands.
func TestAnyTypeCostReachesSpellsOnly(t *testing.T) {
	spell, conv := payTestCard(t, payMinGrub), payTestCard(t, payMinConverter)
	land := payTestCard(t, payIsle)
	deck := make([]*cards.Card, 40)
	deck[0], deck[1], deck[2] = spell, conv, land
	for i := 3; i < len(deck); i++ {
		deck[i] = land
	}
	c, w := payMinWindowGame(t, deck, []int{0, 4, 5, 6, 7, 8, 9}, []int{1, 2, 3})
	cost := w.ManaPayment.Cost
	if cost.Mana[1] == 0 {
		t.Fatalf("[expect] the grub to owe a blue pip, got %+v", cost)
	}
	c.ctxAct = xcanon.ActCast
	if got := c.anyTypeCost(w.Player, w.ManaPayment.Card, cost); got.Mana != ([6]uint32{}) || got.Generic != cost.Generic+cost.Mana[1] {
		t.Fatalf("[expect] a cast to price the pip as generic, got %+v from %+v", got, cost)
	}
	c.ctxAct = xcanon.ActActivate
	if got := c.anyTypeCost(w.Player, w.ManaPayment.Card, cost); got != cost {
		t.Fatalf("[expect] an activation to keep its printed pips, got %+v from %+v", got, cost)
	}
}

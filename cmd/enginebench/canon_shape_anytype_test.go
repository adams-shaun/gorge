// A hybrid cast the follower floats for itself (canon_shape.go) is priced at
// one colour of its symbol; under a spend-as-any-type static (CR 609.4b) the
// leader ranks every source by ref alone, so the follower's floated source must
// be the lowest ref whatever colour the walk priced the symbol at (CR 107.4e).
package main

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

const (
	shapeSprout = "Name:Test Sprout\nManaCost:G/W\nTypes:Creature Dryad\nPT:2/1\nOracle:x\n"
	shapeMeadow = "Name:Test Meadow\nTypes:Basic Land Plains\nA:AB$ Mana | Cost$ T | Produced$ W | SpellDescription$ White mana.\nOracle:x\n"
	shapeGrove  = "Name:Test Grove\nTypes:Basic Land Forest\nA:AB$ Mana | Cost$ T | Produced$ G | SpellDescription$ Green mana.\nOracle:x\n"
)

// TestShapeCastFloatsLowestRefUnderAnyType: with a hybrid {G/W} creature in
// hand, the any-type permanent out and one Plains and one Forest untapped, the
// follower floats the lower-ref land, in either deal order.
func TestShapeCastFloatsLowestRefUnderAnyType(t *testing.T) {
	sprout, conv := payTestCard(t, shapeSprout), payTestCard(t, payMinConverter)
	meadow, grove := payTestCard(t, shapeMeadow), payTestCard(t, shapeGrove)
	for _, swap := range []bool{false, true} {
		deck := make([]*cards.Card, 40)
		deck[0], deck[1] = sprout, conv
		deck[2], deck[3] = meadow, grove
		if swap {
			deck[2], deck[3] = grove, meadow
		}
		for i := 4; i < len(deck); i++ {
			deck[i] = meadow
		}
		d := payTestGame(t, deck, []int{0}, []int{1, 2, 3}, false)
		c := d.c
		c.payMin = true
		c.e = rules.New(c.deal.cfg)
		c.e.Advance()
		c.deal.g = c.e.G
		var p *decision.Decision
		var shape *decision.PaymentAction
		for n := 0; n < 60 && shape == nil; n++ {
			p = c.e.Pending()
			if p == nil {
				t.Fatal("[setup] no pending decision")
			}
			if p.Kind == decision.KStartingPlayer {
				if !c.choose(p, 0) {
					t.Fatal("[setup] the starting-player ask was refused")
				}
				continue
			}
			if p.Kind != decision.KPriority {
				t.Fatalf("[setup] unexpected decision %+v", p)
			}
			c.e.EnsurePaymentActions()
			c.addShapeCasts(p)
			if v, ok := shapeActs.Load(c); ok {
				for i := range p.PaymentActions {
					if _, ok := v.(map[string]decision.PaymentCost)[p.PaymentActions[i].ID]; ok {
						shape = &p.PaymentActions[i]
					}
				}
			}
			if shape != nil {
				break
			}
			pass := -1
			for i := range p.Options {
				if p.Options[i].Kind == "pass" {
					pass = i
				}
			}
			if pass < 0 || !c.choose(p, pass) {
				t.Fatalf("[setup] cannot pass at %+v", p.Options)
			}
		}
		c.ctxAct = xcanon.ActCast
		if shape == nil {
			t.Fatalf("[expect] the hybrid cast to be a shape cast, got %+v", p.PaymentActions)
		}
		if !c.shapeBegin(p, shape) {
			t.Fatal("[expect] shapeBegin to take the shape cast")
		}
		var low int
		for _, id := range c.e.G.Zone(state.ZBattlefield, p.Player) {
			o := c.e.G.Obj(id)
			if o.Face().Name != "Test Meadow" && o.Face().Name != "Test Grove" {
				continue
			}
			if !o.Tapped {
				continue
			}
			if low != 0 {
				t.Fatalf("[expect] one floated source, got two tapped")
			}
			low = int(c.ref(id))
		}
		if low == 0 {
			t.Fatal("[expect] a land floated")
		}
		for _, id := range c.e.G.Zone(state.ZBattlefield, p.Player) {
			o := c.e.G.Obj(id)
			if !o.Tapped && (o.Face().Name == "Test Meadow" || o.Face().Name == "Test Grove") && int(c.ref(id)) < low {
				t.Fatalf("[expect] the lowest-ref land floated (swap=%v): floated ref %d, but ref %d is lower", swap, low, c.ref(id))
			}
		}
	}
}

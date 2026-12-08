package main

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
)

// TestResPayCost reads gorge's mana cost phrase and refuses any other clause.
func TestResPayCost(t *testing.T) {
	for _, tc := range []struct {
		label string
		want  decision.PaymentCost
		ok    bool
	}{
		{"Pay 1", decision.PaymentCost{Generic: 1}, true},
		{"Pay 2 W U", decision.PaymentCost{Generic: 2, Mana: decision.ManaAmount{1, 1, 0, 0, 0, 0}}, true},
		{"Pay G G", decision.PaymentCost{Mana: decision.ManaAmount{0, 0, 0, 0, 2, 0}}, true},
		{"Pay X", decision.PaymentCost{}, false},
		{"Pay 1, pay 2 life", decision.PaymentCost{}, false},
		{"Pay W/U", decision.PaymentCost{}, false},
		{"Sacrifice a creature", decision.PaymentCost{}, false},
		{"Pay ", decision.PaymentCost{}, false},
	} {
		got, ok := resPayCost(tc.label)
		if ok != tc.ok || got != tc.want {
			t.Errorf("resPayCost(%q) = %+v, %v; want %+v, %v", tc.label, got, ok, tc.want, tc.ok)
		}
	}
}

// TestResWindow tells the manual payment window from the colour ask.
func TestResWindow(t *testing.T) {
	win := &decision.Decision{Kind: decision.KChoose, Options: []decision.Option{{Kind: "activate"}, {Kind: "activate"}, {Kind: "done"}}}
	col := &decision.Decision{Kind: decision.KChoose, Options: []decision.Option{{Kind: "mana"}, {Kind: "mana"}}}
	if !resWindow(win) || resWindow(col) || resColourAsk(win) || !resColourAsk(col) {
		t.Fatalf("resWindow/resColourAsk: window %v/%v, colour %v/%v", resWindow(win), resColourAsk(win), resWindow(col), resColourAsk(col))
	}
}

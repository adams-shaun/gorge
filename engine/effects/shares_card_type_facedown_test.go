package effects

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/state"
)

// TestSharesCardTypeFaceDownCandidate pins the card-type share family on a
// face-down permanent with no layer-4 entry (CR 708.2): a manifested Forest is
// a creature with no other card type, so it shares Creature with a Bear and
// never Land with a Forest.
func TestSharesCardTypeFaceDownCandidate(t *testing.T) {
	b := newSharesCardTypeBoard(t)
	g := b.h.g
	hidden := g.Obj(b.forest)
	landRef := SpecContext{You: 0, Remembered: []state.Target{{Obj: b.vault}}}
	creatureRef := SpecContext{You: 0, Remembered: []state.Target{{Obj: b.bear}}}
	specs := []string{"Card.sharesCardTypeWith Remembered", "Card.sharesCardTypeWithOther Remembered", "Card.sharesAllCardTypesWithOther Remembered"}

	// Precondition: face up, the Forest shares Land with a Land referent and
	// nothing with a creature referent.
	for _, spec := range specs {
		if !MatchesObjectCtx(g, spec, hidden, landRef) {
			t.Fatalf("precondition: a face-up Forest must match %q against a Land", spec)
		}
		if MatchesObjectCtx(g, spec, hidden, creatureRef) {
			t.Fatalf("precondition: a face-up Forest must not match %q against a creature", spec)
		}
	}

	hidden.FaceDown = true
	if !hidden.FaceDownHidden() {
		t.Fatalf("precondition: the Forest must be face down on the battlefield, got %+v", hidden)
	}
	for _, spec := range specs {
		if MatchesObjectCtx(g, spec, hidden, landRef) {
			t.Errorf("a face-down Forest must not match %q against a Land", spec)
		}
		if !MatchesObjectCtx(g, spec, hidden, creatureRef) {
			t.Errorf("a face-down Forest must match %q against a creature", spec)
		}
	}
}

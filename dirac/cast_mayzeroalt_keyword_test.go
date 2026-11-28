package dirac

import (
	"testing"

	v "github.com/adams-shaun/gorge/dirac/vanilla"
)

// TestMayPlayHandAltBesideKeywordAlternative: a hand card with a keyword's
// alternative cast (prep.altCost with no alternative-cost static of its own)
// lists the {0} alternative beside its plain cast, for gorge lists the
// keyword as its own cast mode and the {0} cast keeps its index. The card's
// own alternative-cost static (genPrep.altFree) takes the earlier index, so
// it still stalls.
func TestMayPlayHandAltBesideKeywordAlternative(t *testing.T) {
	run := func(t *testing.T, ownStatic bool) (alt, stalled bool) {
		t.Helper()
		tbl, zeroC, _, _, _ := mayPlayHandAltTable()
		sc, first, _ := handAltSetup(t, tbl, zeroC)
		k := sc.s.k()
		if k.gen == nil || k.gen.altFree != nil || k.cards[v.ThinkTwice].altCost {
			t.Fatal("precondition: the vanilla table has an alternative cost of its own")
		}
		k.cards[v.ThinkTwice].altCost = true
		if ownStatic {
			k.gen.altFree = make([]uint8, len(tbl.Cards))
			k.gen.altFree[v.ThinkTwice] = 1
		}
		_, alt = handAltOpts(t, sc, first)
		return alt, sc.s.Stalled() && sc.s.StallReason() == StallZeroAltShared
	}
	if alt, stalled := run(t, false); !alt || stalled {
		t.Fatalf("beside a keyword alternative: {0} cast offered %v, stalled %v; want offered and no stall", alt, stalled)
	}
	if _, stalled := run(t, true); !stalled {
		t.Fatal("beside the card's own alternative-cost static: no zeroaltshared stall")
	}
}

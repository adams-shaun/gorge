package oracle

import "testing"

// Two hosted-cmdr games (Spinerock Knoll, Uncivil Unrest) panicked in the
// kernel with "index out of range [N] with length 0": (*State).contGrantLive
// (dirac/mana_pain.go) indexed grantSrcCard on a table with no static mana
// grant, where that slice is empty (a pile's under-card ability registers as a
// grant without marking any card). The bounds guard there keeps the painful
// mana census (CR 119.4) off the empty slice. Both recordings were unrefused
// after the fix; this pins them so the panic cannot come back unnoticed.
// Lockstep's recover turns a kernel panic into res.Div with Field "panic".
func TestPainManaGrantTableReplaysClean(t *testing.T) {
	for _, c := range []struct {
		name    string
		panicAt int // the decision the kernel panicked at without the guard
	}{
		{"spinerock-knoll_auto_unrefused", 3},
		{"uncivil-unrest_auto_unrefused", 9},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := replayRawRepro(t, c.name)
			if res.Div != nil {
				d := res.Div.Detail
				if len(d) > 300 {
					d = d[:300]
				}
				t.Fatalf("the recorded game diverges: field=%s detail=%s", res.Div.Field, d)
			}
			if res.StallUnmodelled {
				t.Fatal("the recorded game stalls unmodelled")
			}
			// Precondition: the replay ran past the decision that used to panic.
			if res.Decisions <= c.panicAt {
				t.Fatalf("the replay stopped at decision %d, before the old panic at %d", res.Decisions, c.panicAt)
			}
		})
	}
}

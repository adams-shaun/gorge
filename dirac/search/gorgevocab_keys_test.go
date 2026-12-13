package search

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// rootAt makes s, at decision d, the root sr keys against (Search's markSeen).
func rootAt(sr *Searcher, s *dirac.State, d *dirac.Decision) {
	sr.root.CopyFrom(s)
	sr.seat = d.Player
	sr.markSeen(d)
}

// namedBy reports whether an option of d names object o as its source or
// target.
func namedBy(d *dirac.Decision, o dirac.Obj) bool {
	for _, a := range d.Options[:d.N] {
		if a.Kind() == dirac.AkPass {
			continue
		}
		if dirac.Obj(a.Source()) == o || a.Target() == dirac.TCode(o) {
			return true
		}
	}
	return false
}

// TestGorgeVocabKeysByIndexOnlyWhatTheRootNames: under GorgeVocab a key names
// an object by index only when the root decision names it (azmcts NameKeys
// keys by observer reference only what its root observation introduced: the
// root decision's objects); off, every object the seat sees at the root.
func TestGorgeVocabKeysByIndexOnlyWhatTheRootNames(t *testing.T) {
	var on, off *Searcher
	narrowed := 0
	landWalkGames(t, 400, func(s *dirac.State, d *dirac.Decision) bool {
		if d.Kind != dirac.DkPriority || d.N < 2 {
			return false
		}
		if on == nil {
			on = landSearcher(s.Table(), func(o *Options) { o.GorgeVocab = true })
			off = landSearcher(s.Table(), func(*Options) {})
		}
		rootAt(on, s, d)
		rootAt(off, s, d)
		hand := false
		for o := dirac.Obj(0); int(o) < s.NumObjs(); o++ {
			visible := !s.Hidden(o, d.Player)
			if off.seen[o] != visible {
				t.Fatalf("off: object %d seen %v, visible %v", o, off.seen[o], visible)
			}
			if on.seen[o] && !namedBy(d, o) {
				t.Fatalf("on: object %d keyed by index, but no option of the root names it", o)
			}
			for _, a := range d.Options[:d.N] {
				switch a.Kind() {
				case dirac.AkCast, dirac.AkActivate, dirac.AkPlayLand:
					if dirac.Obj(a.Source()) == o && !on.seen[o] {
						t.Fatalf("on: object %d, the source of root option %v, is keyed by card", o, a)
					}
				}
			}
			hand = hand || visible && !on.seen[o] && s.ObjZone(o) == kop.ZoneHand
		}
		if hand {
			narrowed++
		}
		return hand
	})
	if narrowed == 0 {
		t.Fatal("no root left a hand card it shows the seat unnamed")
	}
}

// TestGorgeVocabDedupsSameNamedPicksInAWalk: under GorgeVocab a walk's pick
// among hand cards the root decision does not name keeps one candidate per
// card (azmcts nameKeys keeps the first of the candidates sharing a key); at
// the root, and off, every pick is a candidate.
func TestGorgeVocabDedupsSameNamedPicksInAWalk(t *testing.T) {
	var on, off *Searcher
	merged := 0
	none := &dirac.Decision{}
	landWalkGames(t, 400, func(s *dirac.State, d *dirac.Decision) bool {
		if d.Kind != dirac.DkChoose || d.N < 3 || int(d.N) > MaxCands {
			return false
		}
		cards := map[uint16]bool{} // membership only
		for _, a := range d.Options[:d.N] {
			if a.Kind() != dirac.AkChoose || s.ObjZone(dirac.Obj(a.Source())) != kop.ZoneHand {
				return false
			}
			cards[uint16(s.ObjCard(dirac.Obj(a.Source())))] = true
		}
		if len(cards) == int(d.N) || len(cards) < 2 {
			return false // no two picks share a card
		}
		if on == nil {
			full := func(o *Options) { o.Kinds = FullKinds(); o.Limit = MaxCands }
			on = landSearcher(s.Table(), func(o *Options) { full(o); o.GorgeVocab = true })
			off = landSearcher(s.Table(), full)
		}
		n := func(sr *Searcher, root bool) int {
			rootAt(sr, s, none)
			sr.atRoot = root
			var pt point
			if !sr.buildPoint(s, d, 0, &pt) {
				t.Fatalf("no point over %d hand picks", d.N)
			}
			return pt.n
		}
		if got := n(off, false); got != int(d.N) {
			t.Fatalf("off: %d candidates over %d picks", got, d.N)
		}
		if got := n(on, true); got != int(d.N) {
			t.Fatalf("on, at the root: %d candidates over %d picks", got, d.N)
		}
		if got := n(on, false); got != len(cards) {
			t.Fatalf("on, in a walk: %d candidates over %d picks of %d cards", got, d.N, len(cards))
		}
		merged++
		return true
	})
	if merged == 0 {
		t.Fatal("no hand pick offered two cards of one name")
	}
}

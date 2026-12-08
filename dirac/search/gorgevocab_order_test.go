package search

import (
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// inHandOrder reports whether the objects acts name lie in rising hand
// positions.
func inHandOrder(s *dirac.State, acts []dirac.Action) bool {
	return slices.IsSortedFunc(acts, func(a, b dirac.Action) int {
		return int(s.FeatZoneIndex(dirac.Obj(a.Source()))) - int(s.FeatZoneIndex(dirac.Obj(b.Source())))
	})
}

// TestGorgeVocabOrdersCastsAsGorge: under GorgeVocab a priority point lists,
// after the bot's pass, its hand casts in hand order (gorge's legal walk,
// whose order azmcts keeps for its payment casts) and then its activations;
// off, in decision order.
func TestGorgeVocabOrdersCastsAsGorge(t *testing.T) {
	var on, off *Searcher
	reordered, behind := 0, 0
	landWalkGames(t, 400, func(s *dirac.State, d *dirac.Decision) bool {
		pass := passIndex(d)
		if d.Kind != dirac.DkPriority || d.Options[pass].Kind() != dirac.AkPass {
			return false
		}
		if on == nil {
			on = landSearcher(s.Table(), func(o *Options) { o.GorgeVocab = true })
			off = landSearcher(s.Table(), func(*Options) {})
		}
		var casts, acts []dirac.Action
		activationFirst := false
		for _, a := range d.Options[:d.N] {
			switch a.Kind() {
			case dirac.AkCast:
				if s.ObjZone(dirac.Obj(a.Source())) != kop.ZoneHand || on.gorgeDeclinesX(s, d, a) {
					return false
				}
				casts = append(casts, a)
				activationFirst = activationFirst || len(acts) > 0
			case dirac.AkActivate:
				acts = append(acts, a)
			case dirac.AkCastCasualty, dirac.AkCastConspire:
				return false
			}
		}
		if len(casts)+len(acts) < 2 || len(casts)+len(acts) >= MaxCands {
			return false
		}
		list := func(sr *Searcher) []dirac.Action {
			var pt point
			if !sr.priorityCands(s, d, pass, MaxCands, &pt) {
				t.Fatalf("no point over %d options", d.N)
			}
			out := make([]dirac.Action, pt.n)
			for i := range out {
				out[i] = dirac.Action(pt.acts[pt.off[i]])
			}
			return out
		}
		got, plain := list(on), list(off)
		if len(got) != len(plain) || len(got) < 1+len(casts) {
			return false // an activation budget dropped one
		}
		if c := got[1 : 1+len(casts)]; !inHandOrder(s, c) || slices.ContainsFunc(c, func(a dirac.Action) bool { return a.Kind() != dirac.AkCast }) {
			t.Fatalf("candidates %v, want the %d casts first, in hand order", got, len(casts))
		}
		if !inHandOrder(s, casts) {
			reordered++
			if inHandOrder(s, plain[1:1+len(casts)]) && plain[1].Kind() == dirac.AkCast {
				t.Fatalf("off: candidates %v are not in decision order", plain)
			}
		}
		if activationFirst {
			behind++
		}
		return reordered > 0
	})
	if reordered == 0 {
		t.Fatalf("no priority point told the orders apart (activations before casts: %d)", behind)
	}
}

// TestGorgeVocabOrdersHandPicksAsGorge: under GorgeVocab a pick among hand
// cards (a discard) lists the candidates after the bot's in hand order; off,
// in decision order.
func TestGorgeVocabOrdersHandPicksAsGorge(t *testing.T) {
	var on, off *Searcher
	moved := 0
	landWalkGames(t, 400, func(s *dirac.State, d *dirac.Decision) bool {
		if d.Kind != dirac.DkChoose || d.N < 3 || int(d.N) > MaxCands {
			return false
		}
		for _, a := range d.Options[:d.N] {
			if a.Kind() != dirac.AkChoose || s.ObjZone(dirac.Obj(a.Source())) != kop.ZoneHand {
				return false
			}
		}
		if on == nil {
			on = landSearcher(s.Table(), func(o *Options) { o.GorgeVocab = true })
			off = landSearcher(s.Table(), func(*Options) {})
		}
		rest := func(sr *Searcher) []dirac.Action {
			var pt point
			sr.single(s, d, 0, MaxCands, &pt)
			var out []dirac.Action
			for i := 1; i < pt.n; i++ {
				out = append(out, dirac.Action(pt.acts[pt.off[i]]))
			}
			return out
		}
		got, plain := rest(on), rest(off)
		if !slices.Equal(plain, d.Options[1:d.N]) {
			t.Fatalf("off: candidates %v, want decision order %v", plain, d.Options[1:d.N])
		}
		if !inHandOrder(s, got) {
			t.Fatalf("candidates %v are not in hand order", got)
		}
		if !slices.Equal(got, plain) {
			moved++
		}
		return moved > 0
	})
	if moved == 0 {
		t.Fatal("no hand pick told the orders apart")
	}
}

// TestGorgeVocabPassedFloatedPointSpendsTheMana: a world that passes a
// floated point answers a later unpaid {X} cast of that seat with the pass
// for the rest of the turn, as gorge's tapped sources do; another turn,
// another seat's answer and a point that is not floated keep the bot's.
func TestGorgeVocabPassedFloatedPointSpendsTheMana(t *testing.T) {
	var on, off *Searcher
	hits := 0
	gorgeVocabWalk(t, func(tbl *kop.Table, s *dirac.State, d *dirac.Decision) {
		x, pass := gorgeVocabXAt(tbl, s, d), passIndex(d)
		if x < 0 || hits >= 8 || d.Options[pass].Kind() != dirac.AkPass || s.FeatPoolPays(0, dirac.Obj(d.Options[x].Source()), 0) {
			return
		}
		hits++
		if on == nil {
			on = landSearcher(tbl, func(o *Options) { o.GorgeVocab = true })
			on.declinePlainX = true // the declined shape (Searcher.declinePlainX)
			off = landSearcher(tbl, func(*Options) {})
		}
		var w world
		w.s.CopyFrom(s)
		w.d = *d
		var pt point
		if !on.priorityCands(s, d, x, MaxCands, &pt) || !pt.floated {
			t.Fatalf("no floated point for the unpaid X cast")
		}
		if got := on.spentBot(&w, x); got != x {
			t.Fatalf("before any pass the bot's answer is %d, want the cast %d", got, x)
		}
		w.passFloated(&pt, 0) // the cast: nothing is spent for nothing
		if got := on.spentBot(&w, x); got != x {
			t.Fatalf("after the floated cast the bot's answer is %d, want the cast %d", got, x)
		}
		plain := pt
		plain.floated = false
		w.passFloated(&plain, 1)
		if got := on.spentBot(&w, x); got != x {
			t.Fatalf("after a pass of a point that is not floated the bot's answer is %d, want %d", got, x)
		}
		w.passFloated(&pt, 1)
		var c world
		c.copyFrom(&w)
		for _, v := range []*world{&w, &c} {
			if got := on.spentBot(v, x); got != pass {
				t.Fatalf("after the floated pass the bot's answer is %d, want the pass %d", got, pass)
			}
		}
		if got := off.spentBot(&w, x); got != x {
			t.Fatalf("GorgeVocab off: the bot's answer is %d, want the cast %d", got, x)
		}
		w.floatPass[0]-- // the pass was last turn
		if got := on.spentBot(&w, x); got != x {
			t.Fatalf("a turn later the bot's answer is %d, want the cast %d", got, x)
		}
	})
	if hits == 0 {
		t.Fatal("no decision offered an unpaid X cast")
	}
}

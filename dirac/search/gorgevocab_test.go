package search

import (
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

const gorgeVocabX = "Shivan Devastator" // {X}{R}

// gorgeVocabWalk plays random games of a mono-red deck holding an {X}
// creature, another creature and Seething Song (whose mana floats in the
// pool), and calls visit at every seat-0 priority decision.
func gorgeVocabWalk(t *testing.T, visit func(tbl *kop.Table, s *dirac.State, d *dirac.Decision)) {
	t.Helper()
	a := []cardset.Entry{
		{Name: "Mountain", Count: 24},
		{Name: gorgeVocabX, Count: 14},
		{Name: "Dragonmaster Outcast", Count: 10},
		{Name: "Seething Song", Count: 12},
	}
	tbl, da, db, err := cardsettest.Set(t, "cmd5").Matchup(a, a)
	if err != nil {
		t.Fatalf("matchup: %v", err)
	}
	for seed := uint64(1); seed <= 60; seed++ {
		s := dirac.NewConfig(tbl, da, db, seed, dirac.Config{})
		pol := dirac.NewRandomPolicy(seed ^ 0x78636173)
		var d dirac.Decision
		for i := 0; i < 2000; i++ {
			s.StepInto(&d)
			if d.Kind == dirac.DkNone {
				break
			}
			if d.Player == 0 && d.Kind == dirac.DkPriority {
				var c dirac.State
				c.CopyFrom(s)
				visit(tbl, &c, &d)
			}
			s.Apply(pol.Pick(&d))
		}
	}
}

// gorgeVocabXAt is the first option of d casting the {X} card, else -1.
func gorgeVocabXAt(tbl *kop.Table, s *dirac.State, d *dirac.Decision) int {
	for i := 0; i < int(d.N); i++ {
		a := d.Options[i]
		if a.Kind() == dirac.AkCast && tbl.Cards[s.ObjCard(dirac.Obj(a.Source()))].Name == gorgeVocabX {
			return i
		}
	}
	return -1
}

// pointHolds reports whether a candidate of pt plays a.
func pointHolds(pt *point, a dirac.Action) bool {
	return slices.Contains(pt.acts[:pt.off[pt.n]], uint32(a))
}

// TestGorgeVocabPriorityCands: Options.GorgeVocab leaves out exactly the {X}
// cast the floating pool does not pay (gorge offers a pool-paid one), at the
// root and in a walk, and off it changes nothing. An unpaid {X} cast as the
// bot's answer: at the root pass stands in (azmcts searches there), leaving a
// pass-only point unsearched; in a walk it is the point of that cast against
// the pass (gorge searches it once its mana floats). A paid one stays the
// bot's candidate.
func TestGorgeVocabPriorityCands(t *testing.T) {
	var on, off *Searcher
	paid, unpaid, rootStandIn, rootAlone := 0, 0, 0, 0
	gorgeVocabWalk(t, func(tbl *kop.Table, s *dirac.State, d *dirac.Decision) {
		if on == nil {
			on = landSearcher(tbl, func(o *Options) { o.GorgeVocab = true })
			on.declinePlainX = true // the declined shape (Searcher.declinePlainX)
			off = landSearcher(tbl, func(*Options) {})
		}
		x, pass := gorgeVocabXAt(tbl, s, d), passIndex(d)
		if x < 0 || d.Options[pass].Kind() != dirac.AkPass {
			return
		}
		xa := d.Options[x]
		pool := s.FeatPoolPays(0, dirac.Obj(xa.Source()), 0)
		if got := on.gorgeDeclinesX(s, d, xa); got == pool {
			t.Fatalf("pool pays %v: declined %v", pool, got)
		}
		if off.gorgeDeclinesX(s, d, xa) {
			t.Fatal("GorgeVocab off declines a cast")
		}
		for _, root := range []bool{false, true} {
			on.rootBuild, off.rootBuild = root, root
			var base, pt point
			if !off.priorityCands(s, d, pass, MaxCands, &base) || !pointHolds(&base, xa) {
				t.Fatalf("root %v: off, the X cast %v is no candidate", root, xa)
			}
			if !on.priorityCands(s, d, pass, MaxCands, &pt) || pointHolds(&pt, xa) != pool {
				t.Fatalf("root %v pool %v: X cast candidate %v", root, pool, pointHolds(&pt, xa))
			}
			var bp point
			ok := on.priorityCands(s, d, x, MaxCands, &bp)
			switch {
			case pool:
				paid++
				if !ok || dirac.Action(bp.acts[0]) != xa {
					t.Fatalf("root %v: the paid X cast is not the bot's candidate", root)
				}
			case !root:
				unpaid++
				if !ok || bp.n != 2 || !bp.floated || dirac.Action(bp.acts[0]) != xa || dirac.Action(bp.acts[1]) != d.Options[pass] {
					t.Fatalf("walk: ok %v floated %v, candidates %v, want the unpaid X cast against the pass", ok, bp.floated, bp.acts[:bp.off[bp.n]])
				}
			default:
				if !ok || pointHolds(&bp, xa) || dirac.Action(bp.acts[0]) != d.Options[pass] {
					t.Fatalf("root: ok %v, first candidate %v, want pass without the X cast", ok, dirac.Action(bp.acts[0]))
				}
				if bp.n > 1 {
					rootStandIn++
					return
				}
				rootAlone++
				var full point
				if on.buildPoint(s, d, x, &full) {
					t.Fatalf("root: a pass-only point is searched, so the bot's cast is not played")
				}
			}
		}
		on.rootBuild, off.rootBuild = false, false
	})
	if paid == 0 || unpaid == 0 || rootStandIn == 0 || rootAlone == 0 {
		t.Fatalf("cases unreached: pool-paid %d, unpaid walk %d, root stand-in %d, root pass-only %d", paid, unpaid, rootStandIn, rootAlone)
	}
}

// TestGorgeVocabJudgesTheManaCostOnly: of the casts of an {X} card the pool
// does not pay, GorgeVocab declines those charging its mana cost (plain,
// may-play) and keeps those charging another: a waived cost, an alternative
// cost named in the target byte, a flashback.
func TestGorgeVocabJudgesTheManaCostOnly(t *testing.T) {
	hits := 0
	gorgeVocabWalk(t, func(tbl *kop.Table, s *dirac.State, d *dirac.Decision) {
		x := gorgeVocabXAt(tbl, s, d)
		if x < 0 || hits >= 8 {
			return
		}
		src := d.Options[x].Source()
		if s.FeatPoolPays(0, dirac.Obj(src), 0) {
			return
		}
		hits++
		sr := landSearcher(tbl, func(o *Options) { o.GorgeVocab = true })
		// gorge's planner offers a plain {X} cast from the hand at its
		// smallest X (CR 107.1b), so GorgeVocab keeps it
		if sr.gorgeDeclinesX(s, d, dirac.MakeAction(dirac.AkCast, src, 0, 0)) {
			t.Fatal("plain cast: declined, want kept (gorge offers it at its smallest X)")
		}
		sr.declinePlainX = true // the declined shape (Searcher.declinePlainX)
		for _, c := range []struct {
			name string
			a    dirac.Action
			want bool
		}{
			{"plain", dirac.MakeAction(dirac.AkCast, src, 0, 0), true},
			{"may-play", dirac.MakeAction(dirac.AkCast, src, 0, dirac.FeatCastMayPlay), true},
			{"free may-play", dirac.MakeAction(dirac.AkCast, src, 0, dirac.FeatCastMayPlay|dirac.FeatCastFree), false},
			{"alternative cost", dirac.MakeAction(dirac.AkCast, src, 1, 0), false},
			{"flashback", dirac.MakeAction(dirac.AkCast, src, 0, 2), false},
		} {
			if got := sr.gorgeDeclinesX(s, d, c.a); got != c.want {
				t.Fatalf("%s cast: declined %v, want %v", c.name, got, c.want)
			}
		}
	})
	if hits == 0 {
		t.Fatal("no decision offered an unpaid X cast")
	}
}

// TestGorgeVocabForcedAndLazyPoints: the two other builders of a priority
// point honour the vocabulary. CardSimsForce does not append a declined cast
// again, and lazyPoint, which stands in an answer without asking the bot,
// refuses a decision holding one (the bot's answer decides whether it is a
// point).
func TestGorgeVocabForcedAndLazyPoints(t *testing.T) {
	hits := 0
	gorgeVocabWalk(t, func(tbl *kop.Table, s *dirac.State, d *dirac.Decision) {
		x, pass := gorgeVocabXAt(tbl, s, d), passIndex(d)
		// lazyPoint takes only a decision of passes, casts and activations
		other := slices.ContainsFunc(d.Options[:d.N], func(a dirac.Action) bool {
			k := a.Kind()
			return k != dirac.AkPass && k != dirac.AkCast && k != dirac.AkActivate
		})
		another := slices.ContainsFunc(d.Options[:d.N], func(a dirac.Action) bool {
			return a.Kind() == dirac.AkCast && tbl.Cards[s.ObjCard(dirac.Obj(a.Source()))].Name != gorgeVocabX
		})
		if x < 0 || hits >= 8 || other || !another || d.Options[pass].Kind() != dirac.AkPass {
			return
		}
		xa := d.Options[x]
		if s.FeatPoolPays(0, dirac.Obj(xa.Source()), 0) {
			return
		}
		hits++
		for _, vocab := range []bool{false, true} {
			o := DefaultOptions()
			o.Limit, o.PriorTopK = 16, 0
			o.GorgeVocab, o.CardSimsForce = vocab, true
			o.CardSims[0] = CardBudget{Name: gorgeVocabX, Sims: 100}
			sr := NewSearcher(o, &fakeNet{val: -1}, Heuristic{})
			sr.declinePlainX = true // the declined shape (Searcher.declinePlainX)
			sr.netPrior, sr.hint = true, -1
			for i := range sr.seen {
				sr.seen[i] = true // key each object apart, as at a root that saw them
			}

			var forced point
			forced.addSeq([]uint32{uint32(d.Options[pass])})
			sr.forceCards(s, d, &forced, false)
			if got := pointHolds(&forced, xa); got == vocab {
				t.Fatalf("GorgeVocab %v: forced X cast %v", vocab, got)
			}

			// a node holding every candidate of the pass-answered point
			var pt, lazy point
			if !sr.buildPoint(s, d, pass, &pt) {
				t.Fatalf("GorgeVocab %v: pass-answered point with %d options unsearched", vocab, d.N)
			}
			sr.hint = sr.t.newNode(&pt)
			if got := sr.lazyPoint(s, d, &lazy); got == vocab {
				t.Fatalf("GorgeVocab %v: lazyPoint %v", vocab, got)
			}
			sr.t.reset()
		}
	})
	if hits == 0 {
		t.Fatal("no decision offered an unpaid X cast")
	}
}

// TestGorgeVocabTargetOrder: under GorgeVocab a target point over players and
// permanents lists the candidates after the bot's in gorge's order (players
// by seat, then each seat's permanents in entry order); off, in decision
// order.
func TestGorgeVocabTargetOrder(t *testing.T) {
	var on, off *Searcher
	moved, entry := 0, 0
	landWalkGames(t, 400, func(s *dirac.State, d *dirac.Decision) bool {
		if d.Kind != dirac.DkTarget || d.N < 3 {
			return false
		}
		if on == nil {
			on = landSearcher(s.Table(), func(o *Options) { o.GorgeVocab = true })
			off = landSearcher(s.Table(), func(*Options) {})
		}
		var want []dirac.Action
		for p := range s.NumSeats() {
			if a := dirac.MakeAction(dirac.AkTarget, 0, dirac.PlayerCode(uint8(p)), 0); slices.Contains(d.Options[:d.N], a) {
				want = append(want, a)
			}
		}
		for p := range s.NumSeats() {
			var buf [dirac.MaxPerm]dirac.Obj
			prev := -1
			for _, o := range s.FeatBattlefield(uint8(p), buf[:0]) {
				a := dirac.MakeAction(dirac.AkTarget, 0, dirac.TCode(o), 0)
				if !slices.Contains(d.Options[:d.N], a) {
					continue
				}
				if int(o) < prev {
					entry++ // entry order is not object order here
				}
				prev = int(o)
				want = append(want, a)
			}
		}
		if len(want) != int(d.N) {
			return false // an option that is no player or permanent
		}
		bot := int(d.N) - 1
		order := func(sr *Searcher) []dirac.Action {
			var pt point
			sr.single(s, d, bot, MaxCands, &pt)
			out := make([]dirac.Action, pt.n)
			for i := range out {
				out[i] = dirac.Action(pt.acts[pt.off[i]])
			}
			return out
		}
		botFirstOf := func(l []dirac.Action) []dirac.Action {
			out := []dirac.Action{d.Options[bot]}
			for _, a := range l {
				if a != d.Options[bot] {
					out = append(out, a)
				}
			}
			return out[:min(len(out), MaxCands)]
		}
		plain, gorge := botFirstOf(d.Options[:d.N]), botFirstOf(want)
		if got := order(off); !slices.Equal(got, plain) {
			t.Fatalf("off: candidates %v, want decision order %v", got, plain)
		}
		if got := order(on); !slices.Equal(got, gorge) {
			t.Fatalf("on: candidates %v, want %v", got, gorge)
		}
		if !slices.Equal(plain, gorge) {
			moved++
		}
		return moved > 0 && entry > 0
	})
	if moved == 0 || entry == 0 {
		t.Fatalf("no target point told the orders apart: reordered %d, entry order off object order %d", moved, entry)
	}
}

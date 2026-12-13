package oracle

import "fmt"

// ordinal.go compares the two engines' decision counters: gorge's
// decision.Decision.Ordinal (the decisions answered before the pending one)
// and the kernel's State.SeqNo (State.Decisions). Both search ports fold that
// count into their per-decision seed (azmcts / dirac/search DecisionSeed), so
// a searched decision mirrors only while the counters agree.
//
// The kernel counts one decision per gorge decision: State.Apply is its one
// counting point, and a pick that leaves the same gorge decision open (the
// kernel poses gorge's multi-selects pick by pick) is not counted (dirac
// searchapi.go pickKeepsOpen). What it cannot count is a gorge answer beneath
// the canonical surface (Stats.Internal: a payment window, a mana colour
// ask, a lowering's or a scripted prefix's steps, another seat's pass inside
// a script): the kernel autopays and poses none of them, and the answers its
// own prefix scripts give are not counted either (dirac resolvePrefixStack).
// The check nets those out, so it holds the kernel to every decision both
// engines pose. A lowering's last step is the play itself, the kernel's cast,
// so each completed lowering (Stats.Lowered) is one canonical answer inside
// Internal.
//
// The census: this package's tests run the comparison in every lockstep game
// they play (ordinalCensus, set by TestMain), so every recording and seeded
// fixture the package replays fails on the first decision whose counters
// part, naming the gorge decision (Seq, Ordinal) and the kernel ask answered
// before it.

// ordinalCensus, when set, makes every LockstepLed game with a gorge reference
// and a counting kernel side compare the counters at each decision both sides
// agree on (ordinalTrack). This package's TestMain sets it before any test
// runs; nothing else writes it.
var ordinalCensus bool

// seqNoSide is a kernel side that exposes its decision counter.
type seqNoSide interface {
	SeqNo() uint32
}

// SeqNo is the kernel State's decision counter.
func (r *realSide) SeqNo() uint32 { return r.s.SeqNo() }

// beneathSurface is the number of gorge answers the kernel never poses.
func (g *GorgeSide) beneathSurface() uint64 {
	return uint64(g.Stats.Internal - g.Stats.Lowered)
}

// ordinalTrack is one game's counter comparison. It remembers the decision
// compared last, so a divergence names the ask whose answer moved one
// counter and not the other.
type ordinalTrack struct {
	n    *int
	prev ordinalAt
}

// ordinalAt is one compared decision: gorge's and the kernel's ask.
type ordinalAt struct {
	set       bool
	kind      string
	seq, ord  uint64
	kKind     uint8
	kSub      uint8
	kernelAsk bool
}

func (a ordinalAt) String() string {
	if !a.set {
		return "none"
	}
	s := fmt.Sprintf("gorge %s Seq %d Ordinal %d", a.kind, a.seq, a.ord)
	if a.kernelAsk {
		s += fmt.Sprintf(", kernel ask kind %d sub %d", a.kKind, a.kSub)
	}
	return s
}

// check reports an "ordinal" divergence when the gorge side's pending
// Ordinal, net of its answers beneath the canonical surface, is not the
// kernel's SeqNo. A kernel side with no counter is not compared.
func (o *ordinalTrack) check(ref *GorgeSide, k Side) *Divergence {
	ks, ok := k.(seqNoSide)
	gd := ref.Pending()
	if !ok || gd == nil {
		return nil
	}
	if o.n != nil {
		*o.n++
	}
	at := ordinalAt{set: true, kind: string(gd.Kind), seq: gd.Seq, ord: gd.Ordinal}
	if rs, ok := k.(*realSide); ok {
		at.kernelAsk, at.kKind, at.kSub = true, uint8(rs.d.Kind), uint8(rs.d.Sub)
	}
	under := ref.beneathSurface()
	if got := uint64(ks.SeqNo()); got+under != gd.Ordinal {
		return &Divergence{What: "ordinal", Field: string(gd.Kind),
			Detail: fmt.Sprintf("%s decision for p%d: gorge Ordinal %d (%d beneath the surface), kernel SeqNo %d; at %v; the decision compared before it: %v",
				gd.Kind, gd.Player, gd.Ordinal, under, got, at, o.prev)}
	}
	o.prev = at
	return nil
}

// OrdinalCheck is a RunConfig.Check: ordinalTrack's comparison at every
// decision both sides agree on. n, when set, counts the decisions compared.
func OrdinalCheck(n *int) func(ref *GorgeSide, k Side) *Divergence {
	o := &ordinalTrack{n: n}
	return o.check
}

// newCensus is a game's ordinal census, nil when ordinalCensus is off.
func newCensus() *ordinalTrack {
	if !ordinalCensus {
		return nil
	}
	return &ordinalTrack{}
}

// decisionChecks runs, at a decision both sides agree on, the ordinal census
// and then rc.Check, each only with a gorge reference. inSide names the side
// a panic in rc.Check is charged to.
func decisionChecks(rc *RunConfig, census *ordinalTrack, ref, ker Side, inSide *Side) *Divergence {
	g, ok := ref.(*GorgeSide)
	if !ok {
		return nil
	}
	if census != nil {
		if d := census.check(g, ker); d != nil {
			return d
		}
	}
	if rc.Check == nil {
		return nil
	}
	*inSide = ref
	d := rc.Check(g, ker)
	*inSide = nil
	return d
}

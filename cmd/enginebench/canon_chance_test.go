package main

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
)

func TestParseShuffleLine(t *testing.T) {
	g, r, err := parseShuffleLine("R\t7\t3\t1\t3\t2,0,1")
	if err != nil || g != 7 || r.seat != 1 || len(r.perm) != 3 || r.perm[0] != 2 {
		t.Fatalf("got %d %+v %v", g, r, err)
	}
	if _, r, err = parseShuffleLine("R\t7\t3\t0\t0\t"); err != nil || len(r.perm) != 0 {
		t.Fatalf("empty: %+v %v", r, err)
	}
	if _, _, err = parseShuffleLine("R\t7\t3\t0\t2\t1"); err == nil {
		t.Fatal("length mismatch accepted")
	}
	if _, r, err = parseShuffleLine("R\t7\t3\t1\t3\t2,0,1\t30,31,29"); err != nil || len(r.refs) != 3 || r.refs[2] != 29 {
		t.Fatalf("refs: %+v %v", r, err)
	}
	if _, _, err = parseShuffleLine("R\t7\t3\t1\t3\t2,0,1\t30,31"); err == nil {
		t.Fatal("refs length mismatch accepted")
	}
	if _, _, err = parseShuffleLine("R\t7"); err == nil {
		t.Fatal("short line accepted")
	}
}

func lib(n int) []rules.ShuffleCard {
	out := make([]rules.ShuffleCard, n)
	for i := range out {
		out[i] = rules.ShuffleCard{ID: state.ObjID(10 + i)}
	}
	return out
}

func TestPlannerArmsAndReplaysPerSeat(t *testing.T) {
	gs := &gameShuffles{queue: map[int][]shufRec{
		1: {{seat: 1, perm: []int{2, 0, 1}}},
	}}
	ctx := rules.ShuffleContext{Player: 1, Library: lib(3)}
	if d, _ := gs.plan(ctx); d != nil {
		t.Fatal("planned before the deal was over")
	}
	gs.arm()
	d, err := gs.plan(ctx)
	if err != nil || len(d) != 3 || d[0] != 12 || d[1] != 10 || d[2] != 11 {
		t.Fatalf("got %v %v", d, err)
	}
	if gs.planned != 2 || gs.unreproduced != 0 {
		t.Fatalf("planned %d unreproduced %d", gs.planned, gs.unreproduced)
	}
	// The queue is spent: the next shuffle of the seat is unreproduced.
	if d, _ = gs.plan(ctx); d != nil || gs.unreproduced != 1 {
		t.Fatalf("spent queue: %v %d", d, gs.unreproduced)
	}
}

func TestPlannerRefusesMismatches(t *testing.T) {
	gs := &gameShuffles{queue: map[int][]shufRec{
		0: {{seat: 0, perm: []int{0, 1}}, {seat: 0, perm: []int{0, 0, 1}}},
	}, armed: true}
	if d, err := gs.plan(rules.ShuffleContext{Player: 0, Library: lib(3)}); d != nil || err != nil || gs.unreproduced != 1 {
		t.Fatalf("length mismatch: %v %v %d", d, err, gs.unreproduced)
	}
	if d, err := gs.plan(rules.ShuffleContext{Player: 0, Library: lib(3)}); d != nil || err != nil || gs.unreproduced != 2 {
		t.Fatalf("not a permutation: %v %v %d", d, err, gs.unreproduced)
	}
}

func TestNilGameShufflesIsInert(t *testing.T) {
	var gs *gameShuffles
	gs.arm()
	s := &shufScript{byGame: map[uint32][]shufRec{}}
	if s.game(0) != nil {
		t.Fatal("a game with no records got planner state")
	}
}

// The leader's order decides which card each position takes, not the
// follower's own: here the follower holds ids 10,11,12 with refs 30,31,32 but
// the leader's library read 31,32,30 (its card 30 set aside at the other end).
func TestPlannerAppliesThePermutationToTheLeadersOrder(t *testing.T) {
	d := &canonDeal{nDealt: 12, dealt: make([]uint16, 12)}
	d.dealt[9], d.dealt[10], d.dealt[11] = 30, 31, 32
	gs := &gameShuffles{deal: d, armed: true, queue: map[int][]shufRec{
		0: {{seat: 0, perm: []int{2, 0, 1}, refs: []uint16{31, 32, 30}}},
	}}
	got, _ := gs.plan(rules.ShuffleContext{Player: 0, Library: lib(3)})
	// New position 0 holds old position 2 (ref 30, id 10), 1 holds ref 31
	// (id 11), 2 holds ref 32 (id 12).
	if len(got) != 3 || got[0] != 10 || got[1] != 11 || got[2] != 12 {
		t.Fatalf("order %v", got)
	}
	// A position keeps its ref: the card now first is called 31, then 32, 30.
	if d.dealt[9] != 31 || d.dealt[10] != 32 || d.dealt[11] != 30 {
		t.Fatalf("refs %v", d.dealt[9:])
	}
	// Refs that name cards the follower's library lacks are a miss.
	gs = &gameShuffles{deal: &canonDeal{nDealt: 12, dealt: make([]uint16, 12)}, armed: true, queue: map[int][]shufRec{
		0: {{seat: 0, perm: []int{0, 1, 2}, refs: []uint16{31, 32, 33}}},
	}}
	if d, _ := gs.plan(rules.ShuffleContext{Player: 0, Library: lib(3)}); d != nil || gs.unreproduced != 1 {
		t.Fatalf("accepted a foreign library: %v %d", d, gs.unreproduced)
	}
}

func TestParseBottomLine(t *testing.T) {
	_, r, err := parseShuffleLine("R\t7\t3\t0\t4\t2,1,0,3\t30,31,32,33\tb")
	if err != nil || !r.bottom || len(r.refs) != 4 || r.perm[0] != 2 {
		t.Fatalf("bottom: %+v %v", r, err)
	}
	for _, bad := range []string{
		"R\t7\t3\t0\t4\t2,1,0,0\t30,31,32,33\tb", // not a permutation
		"R\t7\t3\t0\t4\t2,1,0,3\t30,31,32,33\tx", // unknown trailer
		"R\t7\t3\t0\t4\t2,1,0,3\tb",              // no refs
	} {
		if _, _, err = parseShuffleLine(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// The draws the follower answers make gorge's Fisher-Yates pass (ids[i] swapped
// with ids[j], j <= i, i from the end) end in the leader's recorded order, and
// a bottom order gets its own draws only after the deal.
func TestChancePlannerReproducesABottomOrder(t *testing.T) {
	// The effect began with refs 30..33; the leader ended 32, 31, 30, 33.
	rec := shufRec{seat: 0, perm: []int{2, 1, 0, 3}, refs: []uint16{30, 31, 32, 33}, bottom: true}
	gs := &gameShuffles{bottoms: []shufRec{rec}}
	if v, _ := gs.chance(rules.ChanceContext{Bound: 4}); v != rules.ChanceUnplanned {
		t.Fatalf("answered before the deal: %d", v)
	}
	gs.armed = true
	ids := []uint16{30, 31, 32, 33}
	for i := len(ids) - 1; i > 0; i-- {
		j, err := gs.chance(rules.ChanceContext{Bound: i + 1})
		if err != nil || j < 0 || j > i {
			t.Fatalf("draw for bound %d: %d %v", i+1, j, err)
		}
		ids[i], ids[j] = ids[j], ids[i]
	}
	if want := []uint16{32, 31, 30, 33}; ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] || ids[3] != want[3] {
		t.Fatalf("order %v, want %v", ids, want)
	}
	if gs.planned != 3 || gs.unreproduced != 0 || gs.bottom != nil {
		t.Fatalf("planned %d, unreproduced %d, run %v", gs.planned, gs.unreproduced, gs.bottom)
	}
	// With no record left, a draw is declined.
	if v, _ := gs.chance(rules.ChanceContext{Bound: 6}); v != rules.ChanceUnplanned {
		t.Fatalf("answered a draw with no record: %d", v)
	}
	// A record for another count is a miss, and the draw is declined.
	gs = &gameShuffles{armed: true, bottoms: []shufRec{rec}}
	if v, _ := gs.chance(rules.ChanceContext{Bound: 3}); v != rules.ChanceUnplanned || gs.unreproduced != 1 {
		t.Fatalf("wrong count: %d, misses %d", v, gs.unreproduced)
	}
}

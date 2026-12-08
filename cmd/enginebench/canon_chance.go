// Shared library shuffles for the answer-script follower (-script).
//
// The leader writes every shuffle after the deal as a side record
//
//	R <game> <k> <seat> <len> <perm> [<refs> [b]]
//
// where perm lists, for each new position k, the old position of the card now
// there (CR 701.24a; comma-separated decimals, empty for an empty library),
// and refs, when present, lists the ref of the card at each old position as
// the leader's library stood at the shuffle. The follower's library may hold
// the same cards in another order (an engine may set a searched card aside
// where the other leaves it in place, and neither is a rule), so with refs the
// permutation is applied to the leader's order, found by ref.
// The follower's own generator would order that library differently, so the
// game would diverge for a reason that is not a rules difference. This file
// replays the leader's result through gorge's chance planner instead: the
// planner is armed once the deal is over and returns the leader's permutation
// for the next shuffle of the same seat. Everything else random after the deal
// (coin flips, random discards, other draws) still excludes the game.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
)

// shufRec is one leader shuffle result.
type shufRec struct {
	seat int
	perm []int
	// refs[j] is the leader's ref of the card at old position j; nil when the
	// record has none.
	refs []uint16
	// bottom marks a put-on-the-bottom-in-a-random-order result (CR 401.4,
	// the trailing "b"): refs then name the cards in the order the effect
	// began with and perm[j] is the place there of the card now jth.
	bottom bool
}

// shufScript is the shuffle results of every game of a script, in order.
type shufScript struct {
	byGame map[uint32][]shufRec
}

// loadShuffleScript reads the R records of a leader trace. A path of "" or a
// trace with none yields a script no game finds records in.
func loadShuffleScript(path string) (*shufScript, error) {
	s := &shufScript{byGame: map[uint32][]shufRec{}}
	if path == "" {
		return s, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "R\t") {
			continue
		}
		g, rec, err := parseShuffleLine(line)
		if err != nil {
			return nil, err
		}
		s.byGame[g] = append(s.byGame[g], rec)
	}
	return s, sc.Err()
}

// parseShuffleLine reads one R record.
func parseShuffleLine(line string) (uint32, shufRec, error) {
	p := strings.Split(line, "\t")
	if len(p) < 6 || len(p) > 8 || (len(p) == 8 && p[7] != "b") {
		return 0, shufRec{}, fmt.Errorf("shuffle record has %d fields: %q", len(p), line)
	}
	g, err1 := strconv.ParseUint(p[1], 10, 32)
	seat, err2 := strconv.Atoi(p[3])
	n, err3 := strconv.Atoi(p[4])
	if e := firstErr(err1, err2, err3); e != nil {
		return 0, shufRec{}, fmt.Errorf("shuffle record %q: %v", line, e)
	}
	perm := make([]int, 0, n)
	if p[5] != "" {
		for _, w := range strings.Split(p[5], ",") {
			v, err := strconv.Atoi(w)
			if err != nil {
				return 0, shufRec{}, fmt.Errorf("shuffle record %q: %v", line, err)
			}
			perm = append(perm, v)
		}
	}
	if len(perm) != n {
		return 0, shufRec{}, fmt.Errorf("shuffle record %q: %d positions, length %d", line, len(perm), n)
	}
	rec := shufRec{seat: seat, perm: perm}
	if len(p) >= 7 {
		for _, w := range strings.Split(p[6], ",") {
			v, err := strconv.ParseUint(w, 10, 16)
			if err != nil {
				return 0, shufRec{}, fmt.Errorf("shuffle record %q: %v", line, err)
			}
			rec.refs = append(rec.refs, uint16(v))
		}
		if len(rec.refs) != n {
			return 0, shufRec{}, fmt.Errorf("shuffle record %q: %d refs, length %d", line, len(rec.refs), n)
		}
	}
	if len(p) == 8 {
		seen := make([]bool, n)
		for _, v := range perm {
			if v < 0 || v >= n || seen[v] {
				return 0, shufRec{}, fmt.Errorf("bottom record %q: not a permutation", line)
			}
			seen[v] = true
		}
		if len(rec.refs) != n {
			return 0, shufRec{}, fmt.Errorf("bottom record %q: %d refs, length %d", line, len(rec.refs), n)
		}
		rec.bottom = true
	}
	return uint32(g), rec, nil
}

// game gives one game's follower state, nil when the game has no records (its
// engine is then built exactly as before).
func (s *shufScript) game(g uint32) *gameShuffles {
	if s == nil || len(s.byGame[g]) == 0 {
		return nil
	}
	gs := &gameShuffles{queue: map[int][]shufRec{}}
	for _, r := range s.byGame[g] {
		if r.bottom {
			gs.bottoms = append(gs.bottoms, r)
			continue
		}
		gs.queue[r.seat] = append(gs.queue[r.seat], r)
	}
	return gs
}

// gameShuffles is the planner state of one game. Every method accepts nil.
type gameShuffles struct {
	queue        map[int][]shufRec
	bottoms      []shufRec // the leader's bottom orders, in the order its effects ran
	bottom       *bottomRun
	armed        bool
	planned      uint64 // generator draws the forced permutations consume
	unreproduced int
	first        string // the first shuffle that could not be reproduced
	// deal is the game's ref table. The leader names a library card by the
	// position it was dealt to, and its shuffle moves cards between those
	// positions, so after a shuffle the card now at position k carries the
	// ref of the card that was at position k before it (relabel).
	deal *canonDeal
}

// newEngine builds the game's engine: rules.New unless the leader shared
// shuffles for it.
func (c *canonGame) newEngine(cfg rules.Config) *rules.Engine {
	if c.shuf == nil {
		return rules.New(cfg)
	}
	c.shuf.deal = c.deal
	e, err := rules.NewHypotheticalChancePlanned(cfg, nil, c.shuf.plan, c.shuf.chance)
	if err != nil {
		// Unreachable with an empty prefix; fall back to the ordinary engine.
		c.shuf = nil
		return rules.New(cfg)
	}
	return e
}

// arm starts answering shuffles, called when the deal is over.
func (gs *gameShuffles) arm() {
	if gs != nil {
		gs.armed = true
	}
}

// plan is the rules.ShufflePlanner. It never returns an error (the engine
// would panic): a shuffle it cannot answer is counted and shuffled normally.
func (gs *gameShuffles) plan(ctx rules.ShuffleContext) ([]state.ObjID, error) {
	if !gs.armed {
		return nil, nil
	}
	seat := int(ctx.Player)
	q := gs.queue[seat]
	if len(q) == 0 {
		gs.miss(fmt.Sprintf("seat %d shuffle %d has no leader record", seat, ctx.Ordinal))
		return nil, nil
	}
	rec := q[0]
	gs.queue[seat] = q[1:]
	if len(rec.perm) != len(ctx.Library) {
		gs.miss(fmt.Sprintf("seat %d shuffle %d: leader library %d, here %d", seat, ctx.Ordinal, len(rec.perm), len(ctx.Library)))
		return nil, nil
	}
	if len(rec.perm) == 0 {
		return nil, nil
	}
	desired := make([]state.ObjID, len(rec.perm))
	seen := make([]bool, len(rec.perm))
	for k, old := range rec.perm {
		if old < 0 || old >= len(rec.perm) || seen[old] {
			gs.miss(fmt.Sprintf("seat %d shuffle %d: not a permutation", seat, ctx.Ordinal))
			return nil, nil
		}
		seen[old] = true
		desired[k] = ctx.Library[old].ID
	}
	if rec.refs != nil {
		if !gs.byLeaderOrder(ctx.Library, rec, desired) {
			gs.miss(fmt.Sprintf("seat %d shuffle %d: the leader's library is not this one", seat, ctx.Ordinal))
			return nil, nil
		}
		gs.planned += uint64(len(rec.perm) - 1)
		return desired, nil
	}
	if !gs.relabel(ctx.Library, desired) {
		gs.miss(fmt.Sprintf("seat %d shuffle %d: a library card has no dealt ref", seat, ctx.Ordinal))
		return nil, nil
	}
	// forcePermutation consumes len-1 generator draws.
	gs.planned += uint64(len(rec.perm) - 1)
	return desired, nil
}

// relabel gives the card the shuffle puts at position k the ref of the card
// that was at position k before it, which is how the leader's refs read after
// its shuffle (a library position keeps its ref; the cards move). A library
// holds only dealt cards; false when one is not, and nothing is changed.
func (gs *gameShuffles) relabel(before []rules.ShuffleCard, after []state.ObjID) bool {
	d := gs.deal
	if d == nil {
		return true
	}
	old := make([]uint16, len(before))
	for k, c := range before {
		i := int(c.ID)
		if i < 1 || i > d.nDealt || i > len(d.dealt) || int(after[k]) < 1 || int(after[k]) > len(d.dealt) {
			return false
		}
		old[k] = d.dealt[i-1]
	}
	for k, id := range after {
		d.dealt[int(id)-1] = old[k]
	}
	return true
}

// byLeaderOrder fills desired from the leader's pre-shuffle order: the card
// the shuffle puts at position k is the one the leader called refs[perm[k]],
// and it is called refs[k] from then on (a library position keeps its ref).
// False, with nothing changed, when this library is not the leader's cards.
func (gs *gameShuffles) byLeaderOrder(before []rules.ShuffleCard, rec shufRec, desired []state.ObjID) bool {
	d := gs.deal
	if d == nil {
		return false
	}
	byRef := make(map[uint16]state.ObjID, len(before))
	for _, c := range before {
		i := int(c.ID)
		if i < 1 || i > d.nDealt || i > len(d.dealt) {
			return false
		}
		byRef[d.dealt[i-1]] = c.ID
	}
	if len(byRef) != len(rec.refs) {
		return false
	}
	for k, old := range rec.perm {
		id, ok := byRef[rec.refs[old]]
		if !ok {
			return false
		}
		desired[k] = id
	}
	for k, id := range desired {
		d.dealt[int(id)-1] = rec.refs[k]
	}
	return true
}

// bottomRun is one bottom order being answered: gorge's effect draws a
// Fisher-Yates pass over the cards (ids[i] swapped with ids[j], j in [0,i],
// for i from n-1 down to 1), so the draws that reach the leader's order are
// the places in cur of the card wanted at each position from the end.
type bottomRun struct {
	rec  shufRec
	cur  []uint16 // the refs in effect order, as the swaps leave them
	next int      // the position the next draw settles
}

// chance is the rules.ChancePlanner: it answers the draws of a bottom order
// the leader shared and declines every other (the engine's own value stands, as
// before the deal and for a random result nobody shared, which the draw count
// then reports). It never returns an error.
func (gs *gameShuffles) chance(ctx rules.ChanceContext) (int, error) {
	if !gs.armed {
		return rules.ChanceUnplanned, nil
	}
	if gs.bottom == nil {
		if len(gs.bottoms) == 0 {
			return rules.ChanceUnplanned, nil
		}
		rec := gs.bottoms[0]
		gs.bottoms = gs.bottoms[1:]
		if len(rec.perm) != ctx.Bound || len(rec.refs) != ctx.Bound {
			gs.miss(fmt.Sprintf("bottom order of %d cards, first draw bound %d", len(rec.perm), ctx.Bound))
			return rules.ChanceUnplanned, nil
		}
		gs.bottom = &bottomRun{rec: rec, cur: append([]uint16(nil), rec.refs...), next: ctx.Bound - 1}
	}
	b := gs.bottom
	if ctx.Bound != b.next+1 {
		gs.miss(fmt.Sprintf("bottom order draw bound %d, want %d", ctx.Bound, b.next+1))
		gs.bottom = nil
		return rules.ChanceUnplanned, nil
	}
	want := b.rec.refs[b.rec.perm[b.next]]
	j := 0
	for j < b.next && b.cur[j] != want {
		j++
	}
	b.cur[j], b.cur[b.next] = b.cur[b.next], b.cur[j]
	b.next--
	if b.next == 0 {
		gs.bottom = nil
	}
	gs.planned++
	return j, nil
}

func (gs *gameShuffles) miss(why string) {
	gs.unreproduced++
	if gs.first == "" {
		gs.first = why
	}
}

// chanceStray says whether a random result the leader did not share has
// happened since the deal, and what to call it. drawsNow is the engine's
// generator draw count.
func (c *canonGame) chanceStray() (string, bool) {
	if c.shuf != nil && c.shuf.unreproduced > 0 {
		return "random result after the deal (shuffle not reproduced: " + c.shuf.first + ")", true
	}
	now := c.e.RNGDraws()
	var planned uint64
	if c.shuf != nil {
		planned = c.shuf.planned
	}
	if now-planned != c.chance0 {
		return fmt.Sprintf("random result after the deal (rng draws %d to %d)", c.chance0, now-planned), true
	}
	return "", false
}

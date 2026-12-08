// Fixed policy, scripted start loader, and per-game digest writer for
// cross-engine Commander pod benchmarking.
//
// NOTE: Numbers collected on a loaded machine are not valid benchmark results.
// Measure only on an idle machine through scripts/perf-compare.sh.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/adams-shaun/gorge/bots/botpolicy"
	"github.com/adams-shaun/gorge/bots/heuristic"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
	"github.com/adams-shaun/gorge/testkit/bench"
)

// maxFixedActivations is the maximum number of non-mana activated abilities
// the fixed policy activates per turn per seat.
const maxFixedActivations = 4

// digestRow is one game's cross-engine comparison digest:
// seed, turns, lands, casts, attackers, final life totals, winner.
type digestRow struct {
	Seed      uint64
	Turns     int
	Lands     int
	Casts     int
	Attackers int
	Life      []int32
	Winner    int
}

// format returns the single tab-separated line written to -digest:
// seed\tturns\tlands\tcasts\tattackers\tlife0,life1,...\twinner
func (d digestRow) format() string {
	lifeParts := make([]string, len(d.Life))
	for i, l := range d.Life {
		lifeParts[i] = strconv.FormatInt(int64(l), 10)
	}
	return fmt.Sprintf("%d\t%d\t%d\t%d\t%d\t%s\t%d",
		d.Seed, d.Turns, d.Lands, d.Casts, d.Attackers,
		strings.Join(lifeParts, ","), d.Winner)
}

// startSeatJSON is one seat's scripted start in a -start file.
type startSeatJSON struct {
	Hand        []int  `json:"hand"`
	Library     []int  `json:"library"`
	Battlefield []int  `json:"battlefield,omitempty"`
	Graveyard   []int  `json:"graveyard,omitempty"`
	Exile       []int  `json:"exile,omitempty"`
	Life        *int32 `json:"life,omitempty"`
}

// startEntryJSON is one game's scripted start: opening hands, library orders,
// and optional first player (0-based seat index).
type startEntryJSON struct {
	Seed        *uint64         `json:"seed,omitempty"`
	FirstPlayer *int            `json:"first_player,omitempty"`
	Seats       []startSeatJSON `json:"seats"`
}

// startFile holds one or more scripted starts loaded from -start FILE.
// canon is set when the file holds canonical start lines (canon.go), which
// entries then also carries in the older shape.
type startFile struct {
	entries []startEntryJSON
	bySeed  map[uint64]int
	canon   *canonStartFile
}

// loadStartFile parses a -start file containing a single JSON object, a JSON
// array of start objects, or newline-delimited JSON objects (JSONL).
func loadStartFile(path string) (*startFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%s: empty start file", path)
	}
	var firstData []byte
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		firstData = line
		break
	}
	var entries []startEntryJSON
	var canon *canonStartFile
	if xcanon.IsStartLine(firstData) {
		if canon, err = parseCanonStartFile(path, raw); err != nil {
			return nil, err
		}
		entries = canon.entries()
		trimmed = nil
	}
	switch {
	case trimmed == nil:
	case trimmed[0] == '[':
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	case trimmed[0] == '{':
		var single startEntryJSON
		if err := json.Unmarshal(trimmed, &single); err == nil {
			entries = []startEntryJSON{single}
		} else {
			sc := bufio.NewScanner(bytes.NewReader(trimmed))
			sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			lineNo := 0
			for sc.Scan() {
				lineNo++
				line := strings.TrimSpace(sc.Text())
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				var e startEntryJSON
				if jerr := json.Unmarshal([]byte(line), &e); jerr != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, jerr)
				}
				entries = append(entries, e)
			}
			if serr := sc.Err(); serr != nil {
				return nil, fmt.Errorf("%s: %w", path, serr)
			}
		}
	default:
		return nil, fmt.Errorf("%s: expected JSON object or array", path)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s: no start entries", path)
	}
	sf := &startFile{entries: entries, bySeed: map[uint64]int{}, canon: canon}
	for i, e := range entries {
		if e.Seed != nil {
			sf.bySeed[*e.Seed] = i
		}
	}
	return sf, nil
}

// forGame returns the StartSpec and optional first player for game index g and
// logical seed. If an entry carries a matching seed it is used; otherwise
// entry g % len(entries) is used.
func (sf *startFile) forGame(g int, seed uint64) (*rules.StartSpec, *int) {
	if sf == nil || len(sf.entries) == 0 {
		return nil, nil
	}
	idx := g % len(sf.entries)
	if m, ok := sf.bySeed[seed]; ok {
		idx = m
	}
	e := sf.entries[idx]
	spec := &rules.StartSpec{Seats: make([]rules.StartSeat, len(e.Seats))}
	for i, s := range e.Seats {
		spec.Seats[i] = rules.StartSeat{
			Hand:        append([]int(nil), s.Hand...),
			Library:     append([]int(nil), s.Library...),
			Battlefield: append([]int(nil), s.Battlefield...),
			Graveyard:   append([]int(nil), s.Graveyard...),
			Exile:       append([]int(nil), s.Exile...),
			Life:        s.Life,
		}
	}
	return spec, e.FirstPlayer
}

// loadSeedList reads one uint64 seed per non-empty, non-comment line.
func loadSeedList(path string) ([]uint64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []uint64
	sc := bufio.NewScanner(bytes.NewReader(raw))
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		v, err := strconv.ParseUint(line, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: bad seed %q: %w", path, lineNo, line, err)
		}
		out = append(out, v)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: empty seed list", path)
	}
	return out, nil
}

// fixedStats summarizes a fixed-policy run.
type fixedStats struct {
	Games, Turns, Decisions, Stalls, Fallbacks int
	Lands, Casts, Attackers                    int
	Wins                                       []int
	StallKinds                                 map[string]int
	Panics                                     []string `json:",omitempty"`
}

// fixedPolicy implements the deterministic cross-engine Commander policy:
//   - auto-pay always;
//   - keep opening hands;
//   - return commander to command zone on CR 903.9 asks;
//   - lowest-slot land at first precombat-main priority (active, empty stack);
//   - commander cast whenever listed at own main phase with empty stack;
//   - lowest-slot castable spell at postcombat main (active, empty stack);
//   - first listed non-mana ability at postcombat main when nothing is castable,
//     at most 4 per turn;
//   - attack with everything at the lowest live opponent;
//   - never block;
//   - first listed target, mode, order, or choice.
//
// A card's slot is seat*100 + library position after the deal (opening hand
// 0..h-1, then library top-to-bottom h..h+l-1, then command zone).
type fixedPolicy struct {
	slots       map[state.ObjID]int
	landTurn    []int32
	actsTurn    []int32
	actsCount   []int
	firstPlayer *int
}

func newFixedPolicy(seats int, firstPlayer *int) *fixedPolicy {
	lt := make([]int32, seats)
	at := make([]int32, seats)
	for i := range lt {
		lt[i] = -1
		at[i] = -1
	}
	return &fixedPolicy{
		slots:       make(map[state.ObjID]int, seats*100),
		landTurn:    lt,
		actsTurn:    at,
		actsCount:   make([]int, seats),
		firstPlayer: firstPlayer,
	}
}

// initSlots assigns every initial deck object its deterministic post-deal slot
// seat*100 + pos (hand first, then library top-to-bottom, then command zone).
func (fp *fixedPolicy) initSlots(g *state.Game) {
	for p := range g.Players {
		pid := state.PlayerID(p)
		pos := 0
		for _, id := range g.Zone(state.ZHand, pid) {
			fp.slots[id] = p*100 + pos
			pos++
		}
		for _, id := range g.Zone(state.ZLibrary, pid) {
			fp.slots[id] = p*100 + pos
			pos++
		}
		for _, id := range g.Zone(state.ZCommand, pid) {
			fp.slots[id] = p*100 + pos
			pos++
		}
	}
}

func (fp *fixedPolicy) slotOf(id state.ObjID) int {
	if s, ok := fp.slots[id]; ok {
		return s
	}
	return 100000 + int(id)
}

type fixedActionKind uint8

const (
	actNone fixedActionKind = iota
	actLand
	actCast
	actAttack
	actAbility
)

// decide selects the fixed policy's deterministic Intent for decision d.
func (fp *fixedPolicy) decide(e *rules.Engine, d *decision.Decision) (decision.Intent, fixedActionKind) {
	switch d.Kind {
	case decision.KMulligan:
		for i := range d.Options {
			if d.Options[i].Kind == "keep" {
				return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}, actNone
			}
		}
		return firstValidIntent(d), actNone

	case decision.KStartingPlayer:
		if fp.firstPlayer != nil {
			for i := range d.Options {
				if int(d.Options[i].Player) == *fp.firstPlayer {
					return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}, actNone
				}
			}
		}
		return firstValidIntent(d), actNone

	case decision.KCommanderZone:
		for i := range d.Options {
			if d.Options[i].Kind == "command_zone" {
				return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}, actNone
			}
		}
		return firstValidIntent(d), actNone

	case decision.KBlockers:
		// Never block.
		return decision.Intent{Seq: d.Seq, Player: d.Player}, actNone

	case decision.KAttackers:
		return fp.decideAttackers(e, d), actAttack

	case decision.KPriority:
		return fp.decidePriority(e, d)

	default:
		return firstValidIntent(d), actNone
	}
}

// decideAttackers declares every legal attacker at the lowest-numbered live
// opponent (ordered by lowest card slot).
func (fp *fixedPolicy) decideAttackers(e *rules.Engine, d *decision.Decision) decision.Intent {
	var lowestOpp state.PlayerID
	hasLowestOpp := false
	for p := range e.G.Players {
		pid := state.PlayerID(p)
		if pid != d.Player && !e.G.Players[p].Lost {
			lowestOpp = pid
			hasLowestOpp = true
			break
		}
	}
	type pick struct {
		optIdx int
		slot   int
		group  string
	}
	// Choose one option per attacker object, preferring the lowest live
	// opponent player (Battle == 0), then lowest live opponent player
	// available for that attacker, then any non-player defender.
	byAttacker := map[state.ObjID]int{}
	byRank := map[state.ObjID]int{}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind == "concede" || o.Obj == 0 {
			continue
		}
		rank := 1000 + int(o.Player)
		if o.Battle == 0 {
			if hasLowestOpp && o.Player == lowestOpp {
				rank = 0
			} else if int(o.Player) < len(e.G.Players) && !e.G.Players[o.Player].Lost {
				rank = 1 + int(o.Player)
			}
		}
		prev, exists := byRank[o.Obj]
		if !exists || rank < prev {
			byRank[o.Obj] = rank
			byAttacker[o.Obj] = i
		}
	}
	picks := make([]pick, 0, len(byAttacker))
	for obj, idx := range byAttacker {
		picks = append(picks, pick{optIdx: idx, slot: fp.slotOf(obj), group: d.Options[idx].Group})
	}
	sort.Slice(picks, func(i, j int) bool {
		if picks[i].slot != picks[j].slot {
			return picks[i].slot < picks[j].slot
		}
		return picks[i].optIdx < picks[j].optIdx
	})
	limit := len(picks)
	if d.Max > 0 && d.Max < limit {
		limit = d.Max
	}
	var used map[string]int
	choices := make([]int, 0, limit)
	for _, pk := range picks {
		if len(choices) >= limit {
			break
		}
		if pk.group != "" {
			if used == nil {
				used = map[string]int{}
			}
			if !d.GroupAdmits(used, pk.group) {
				continue
			}
			used[pk.group]++
		}
		choices = append(choices, pk.optIdx)
	}
	return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: choices}
}

func (fp *fixedPolicy) decidePriority(e *rules.Engine, d *decision.Decision) (decision.Intent, fixedActionKind) {
	passIdx := -1
	for i := range d.Options {
		if d.Options[i].Kind == "pass" {
			passIdx = i
			break
		}
	}
	pass := func() (decision.Intent, fixedActionKind) {
		if passIdx >= 0 {
			return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{passIdx}}, actNone
		}
		return firstValidIntent(d), actNone
	}
	if d.Player != e.G.Active || len(e.G.Stack) != 0 {
		return pass()
	}
	p := int(d.Player)
	turn := e.G.Turn
	step := e.G.Step

	if step == state.StepMain1 {
		if fp.landTurn[p] != turn {
			fp.landTurn[p] = turn
			bestIdx := -1
			bestSlot := 0
			for i := range d.Options {
				o := &d.Options[i]
				if o.Kind != "play_land" {
					continue
				}
				sl := fp.slotOf(o.Obj)
				if bestIdx < 0 || sl < bestSlot {
					bestIdx = i
					bestSlot = sl
				}
			}
			if bestIdx >= 0 {
				return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{bestIdx}}, actLand
			}
			return pass()
		}
		// Subsequent Main1 priority with empty stack: commander when listed.
		if in, ok := fp.commanderCastIntent(e, d); ok {
			return in, actCast
		}
		return pass()
	}

	if step == state.StepMain2 {
		// 1. Commander when listed.
		if in, ok := fp.commanderCastIntent(e, d); ok {
			return in, actCast
		}
		// 2. Lowest-slot castable spell (auto-pay always).
		if in, ok := fp.lowestCastIntent(d); ok {
			return in, actCast
		}
		// 3. First listed non-mana ability, at most 4 per turn.
		if fp.actsTurn[p] != turn {
			fp.actsTurn[p] = turn
			fp.actsCount[p] = 0
		}
		if fp.actsCount[p] < maxFixedActivations {
			for i := range d.Options {
				if d.Options[i].Kind == "ability" {
					fp.actsCount[p]++
					return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}, actAbility
				}
			}
		}
		return pass()
	}

	return pass()
}

// commanderCastIntent returns the intent casting the active seat's commander
// from the command zone when offered (preferring an auto-pay PaymentAction).
func (fp *fixedPolicy) commanderCastIntent(e *rules.Engine, d *decision.Decision) (decision.Intent, bool) {
	for i := range d.PaymentActions {
		a := &d.PaymentActions[i]
		if len(a.Plans) > 0 && a.Cast.Origin == "command_zone" {
			return decision.Intent{
				Seq:    d.Seq,
				Player: d.Player,
				Payment: &decision.PaymentSelection{
					ActionID: a.ID,
					Plan:     decision.ClonePaymentPlan(a.Plans[0]),
				},
			}, true
		}
	}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "cast" {
			continue
		}
		if obj := e.G.Obj(o.Obj); obj != nil && obj.Zone == state.ZCommand {
			if plan := firstPayable(d, o.Obj); plan >= 0 && o.AltCostIndex == 0 && o.Mode == "" {
				a := &d.PaymentActions[plan]
				return decision.Intent{
					Seq:    d.Seq,
					Player: d.Player,
					Payment: &decision.PaymentSelection{
						ActionID: a.ID,
						Plan:     decision.ClonePaymentPlan(a.Plans[0]),
					},
				}, true
			}
			return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}, true
		}
	}
	return decision.Intent{}, false
}

// lowestCastIntent picks the lowest-slot castable spell offered on d (auto-pay
// PaymentAction preferred when present, else legacy cast option).
func (fp *fixedPolicy) lowestCastIntent(d *decision.Decision) (decision.Intent, bool) {
	bestSlot := 0
	bestOpt := -1
	bestPlan := -1
	seenObj := map[state.ObjID]bool{}

	for i := range d.PaymentActions {
		a := &d.PaymentActions[i]
		if len(a.Plans) == 0 || seenObj[a.Cast.Object] {
			continue
		}
		seenObj[a.Cast.Object] = true
		sl := fp.slotOf(a.Cast.Object)
		if (bestOpt < 0 && bestPlan < 0) || sl < bestSlot {
			bestSlot = sl
			bestOpt = -1
			bestPlan = i
		}
	}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "cast" {
			continue
		}
		if o.AltCostIndex == 0 && o.Mode == "" && seenObj[o.Obj] {
			continue
		}
		sl := fp.slotOf(o.Obj)
		if (bestOpt < 0 && bestPlan < 0) || sl < bestSlot {
			bestSlot = sl
			bestOpt = i
			bestPlan = -1
		}
	}
	if bestPlan >= 0 {
		a := &d.PaymentActions[bestPlan]
		return decision.Intent{
			Seq:    d.Seq,
			Player: d.Player,
			Payment: &decision.PaymentSelection{
				ActionID: a.ID,
				Plan:     decision.ClonePaymentPlan(a.Plans[0]),
			},
		}, true
	}
	if bestOpt >= 0 {
		return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{bestOpt}}, true
	}
	return decision.Intent{}, false
}

// firstValidIntent returns the first listed legal subset of options (first
// target, mode, order, or choice).
func firstValidIntent(d *decision.Decision) decision.Intent {
	want := d.Min
	if want == 0 && d.Max > 0 && len(d.Options) > 0 && d.Kind != decision.KArrange {
		want = 1
	}
	if want <= 0 {
		return decision.Intent{Seq: d.Seq, Player: d.Player}
	}
	var used map[string]int
	ch := make([]int, 0, want)
	for i := range d.Options {
		if len(ch) == want {
			break
		}
		o := &d.Options[i]
		if o.Kind == "concede" {
			continue
		}
		if o.Group != "" {
			if used == nil {
				used = map[string]int{}
			}
			if !d.GroupAdmits(used, o.Group) {
				continue
			}
			used[o.Group]++
		}
		ch = append(ch, i)
	}
	return decision.Intent{Seq: d.Seq, Player: d.Player, Choices: ch}
}

// playFixedGame plays one Commander game under the fixed policy and returns
// its per-game digest row.
func playFixedGame(cfg rules.Config, logicalSeed uint64, firstPlayer *int, st *fixedStats, pool *bench.SparePool) digestRow {
	if firstPlayer != nil {
		cfg.Seed = rules.SeedForStarter(cfg.Seed, len(cfg.Decks), *firstPlayer)
	}
	var spare *rules.Spare
	if pool != nil {
		spare = pool.Get()
		cfg.Spare = spare
	}
	e := rules.New(cfg)
	fp := newFixedPolicy(len(cfg.Decks), firstPlayer)
	fb := make([]*heuristic.Bot, len(cfg.Decks))
	board := botpolicy.NewBoard(len(cfg.Decks))

	var lands, casts, attackers int
	stall := ""
	func() {
		defer func() {
			if x := recover(); x != nil {
				stall = "panic"
				if len(st.Panics) < maxPanics {
					st.Panics = append(st.Panics, fmt.Sprintf("seed=%d turn=%d: %v", logicalSeed, e.G.Turn, x))
				}
			}
		}()
		e.Advance()
		fp.initSlots(e.G)
		n := 0
		for !e.G.Over && e.Pending() != nil {
			if e.G.Turn >= maxTurns {
				stall = "turns"
				return
			}
			if n >= maxIntents {
				stall = "intents"
				return
			}
			d := e.Pending()
			if d.Kind == decision.KPriority {
				e.EnsurePaymentActions()
			}
			in, kind := fp.decide(e, d)
			err := e.Submit(in)
			if err != nil {
				// Deterministic fallback if a corner-case decision rejects the
				// first-listed pick (e.g., optional/group constraint): try
				// empty (if Min==0), then each single option, then heuristic.
				ok := false
				if d.Min == 0 && len(in.Choices) > 0 {
					in = decision.Intent{Seq: d.Seq, Player: d.Player}
					kind = actNone
					if e.Submit(in) == nil {
						ok = true
					}
				}
				if !ok && d.Min <= 1 && d.Max >= 1 {
					for i := range d.Options {
						if d.Options[i].Kind == "concede" {
							continue
						}
						alt := decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}
						if e.Submit(alt) == nil {
							in = alt
							kind = actNone
							ok = true
							break
						}
					}
				}
				if !ok {
					p := int(d.Player)
					if fb[p] == nil {
						fb[p] = heuristic.NewBot(cfg.Seed ^ uint64(p+1)).EnableAutoPayMana()
					}
					b := botpolicy.BoardFromGameInto(e.G, e, d.Player, &board)
					hin, herr := fb[p].DecideBoard(context.Background(), b, *d)
					if herr != nil || e.Submit(hin) != nil {
						stall = "stuck"
						return
					}
					in = hin
					kind = actNone
					st.Fallbacks++
				}
			}
			switch kind {
			case actLand:
				lands++
			case actCast:
				casts++
			case actAttack:
				attackers += len(in.Choices)
			}
			st.Decisions++
			n++
		}
	}()

	life := make([]int32, len(e.G.Players))
	for i := range e.G.Players {
		life[i] = e.G.Players[i].Life
	}
	winner := -1
	if stall == "" && e.G.Over && !e.G.Draw {
		winner = int(e.G.Winner)
	}
	st.Games++
	st.Turns += int(e.G.Turn)
	st.Lands += lands
	st.Casts += casts
	st.Attackers += attackers
	if stall != "" {
		st.Stalls++
		if st.StallKinds == nil {
			st.StallKinds = map[string]int{}
		}
		st.StallKinds[stall]++
	} else if winner >= 0 {
		for len(st.Wins) < len(e.G.Players) {
			st.Wins = append(st.Wins, 0)
		}
		st.Wins[winner]++
	}
	if stall != "panic" && pool != nil {
		pool.Put(spare, e)
	}
	return digestRow{
		Seed:      logicalSeed,
		Turns:     int(e.G.Turn),
		Lands:     lands,
		Casts:     casts,
		Attackers: attackers,
		Life:      life,
		Winner:    winner,
	}
}

// fixedRunOpts configures runFixed.
type fixedRunOpts struct {
	pair       string
	baseSeed   uint64
	seeds      []uint64
	secs       float64
	games      int // >= 0: exact game count; < 0: timed by secs
	start      *startFile
	digestPath string
}

func runFixed(r *result, w workload, opts fixedRunOpts) error {
	r.Row = "fixed"
	r.Pair = opts.pair
	config, err := w.games(opts.pair, opts.baseSeed)
	if err != nil {
		return err
	}
	seedFor := func(g int) uint64 {
		if len(opts.seeds) > 0 {
			return opts.seeds[g%len(opts.seeds)]
		}
		return opts.baseSeed + uint64(g)
	}
	var digests []string
	var st fixedStats

	if opts.games == 0 {
		if opts.digestPath != "" {
			if err := os.WriteFile(opts.digestPath, nil, 0o644); err != nil {
				return err
			}
		}
		r.Detail = st
		return nil
	}

	if opts.games < 0 {
		var warm fixedStats
		for g := 0; g < warmGames; g++ {
			lseed := seedFor(g)
			cfg := config(g)
			cfg.Seed = lseed
			var fp *int
			if opts.start != nil {
				cfg.Start, fp = opts.start.forGame(g, lseed)
			}
			playFixedGame(cfg, lseed, fp, &warm, &sparePool)
		}
	}

	t0, c0 := time.Now(), cpuNow()
	for g := 0; ; g++ {
		if opts.games > 0 {
			if g >= opts.games {
				break
			}
		} else if cpuNow()-c0 >= opts.secs {
			break
		}
		lseed := seedFor(g)
		cfg := config(g)
		cfg.Seed = lseed
		var fp *int
		if opts.start != nil {
			cfg.Start, fp = opts.start.forGame(g, lseed)
		}
		row := playFixedGame(cfg, lseed, fp, &st, &sparePool)
		if opts.digestPath != "" {
			digests = append(digests, row.format())
		}
	}
	el, cpu := time.Since(t0).Seconds(), cpuNow()-c0
	if cpu > 0 {
		fill(r, el, cpu, st.Games, st.Turns, st.Decisions, st.Stalls)
	} else {
		r.Secs, r.CPU = el, cpu
		r.Games, r.Turns, r.Decisions, r.Stalls = st.Games, st.Turns, st.Decisions, st.Stalls
	}
	r.Detail = st
	if opts.digestPath != "" {
		var buf strings.Builder
		for _, line := range digests {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
		if err := os.WriteFile(opts.digestPath, []byte(buf.String()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

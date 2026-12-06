// Fixed policy, scripted start loader, and per-game digest writer for
// cross-engine Commander pod benchmarking in dirac/cmd/dpod.
//
// NOTE: Numbers collected on a loaded machine are not valid benchmark results.
// Measure only on an idle machine through scripts/perf-compare.sh.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/engine/deck"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

const (
	policyFixed         = "fixed"
	maxFixedActivations = 4
)

// digestRow is one game's cross-engine comparison digest:
// seed, turns, lands, casts, attackers, final life totals, winner.
type digestRow struct {
	Seed      uint64
	Turns     int
	Lands     int
	Casts     int
	Attackers int
	Life      []int
	Winner    int
}

// format returns the single tab-separated line written to -digest:
// seed\tturns\tlands\tcasts\tattackers\tlife0,life1[,...]\twinner
func (d digestRow) format() string {
	lifeParts := make([]string, len(d.Life))
	for i, l := range d.Life {
		lifeParts[i] = strconv.Itoa(l)
	}
	return fmt.Sprintf("%d\t%d\t%d\t%d\t%d\t%s\t%d",
		d.Seed, d.Turns, d.Lands, d.Casts, d.Attackers,
		strings.Join(lifeParts, ","), d.Winner)
}

type startSeatJSON struct {
	Hand        []int  `json:"hand"`
	Library     []int  `json:"library"`
	Battlefield []int  `json:"battlefield,omitempty"`
	Graveyard   []int  `json:"graveyard,omitempty"`
	Exile       []int  `json:"exile,omitempty"`
	Life        *int32 `json:"life,omitempty"`
}

type startEntryJSON struct {
	Seed        *uint64         `json:"seed,omitempty"`
	FirstPlayer *int            `json:"first_player,omitempty"`
	Seats       []startSeatJSON `json:"seats"`
}

type startFile struct {
	entries []startEntryJSON
	bySeed  map[uint64]int
	canon   *canonStartFile
}

// loadStartFile parses a -start file containing canonical start lines (JSONL),
// a single JSON object, a JSON array of start objects, or newline-delimited
// JSON objects (JSONL).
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

// forGame returns the dirac.Start and optional first player for game index g
// and logical seed.
func (sf *startFile) forGame(g int, seed uint64) (*dirac.Start, *int) {
	if sf == nil || len(sf.entries) == 0 {
		return nil, nil
	}
	idx := g % len(sf.entries)
	if m, ok := sf.bySeed[seed]; ok {
		idx = m
	}
	e := sf.entries[idx]
	st := &dirac.Start{Seats: make([]dirac.StartSeat, len(e.Seats))}
	for i, s := range e.Seats {
		st.Seats[i] = dirac.StartSeat{
			Hand:        append([]int(nil), s.Hand...),
			Library:     append([]int(nil), s.Library...),
			Battlefield: append([]int(nil), s.Battlefield...),
			Graveyard:   append([]int(nil), s.Graveyard...),
			Exile:       append([]int(nil), s.Exile...),
			Life:        s.Life,
		}
	}
	return st, e.FirstPlayer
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

// seedForStarter returns the first seed >= seed whose CR 103.1 toss names
// seat want in a game of seats seats, matching gorge's rules.SeedForStarter.
func seedForStarter(seed uint64, seats, want int) uint64 {
	if seats <= 0 || want < 0 || want >= seats {
		return seed
	}
	for s := seed; ; s++ {
		r := dirac.NewRand(s, s^0x9e3779b97f4a7c15)
		if r.IntN(seats) == want {
			return s
		}
	}
}

// parseTwoSeatDeck reads a non-Commander deck file (.dck, .json, or .txt)
// for --seats 2 play.
func parseTwoSeatDeck(path string) (deck.File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return deck.File{}, err
	}
	if strings.EqualFold(filepath.Ext(path), ".json") {
		f, err := deck.Parse(raw)
		if err != nil {
			return deck.File{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		return f, nil
	}
	var f deck.File
	f.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "NAME:") {
			continue
		}
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "commander:") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if strings.EqualFold(line, "[sideboard]") {
				break
			}
			continue
		}
		if low == "sideboard" {
			break
		}
		if low == "deck" || low == "main" || low == "commander" {
			continue
		}
		cnt := 1
		name := line
		if sp := strings.IndexByte(line, ' '); sp > 0 {
			if n, err := strconv.Atoi(strings.TrimSuffix(line[:sp], "x")); err == nil && n > 0 {
				cnt = n
				name = strings.TrimSpace(line[sp+1:])
			}
		}
		if strings.HasPrefix(name, "[") {
			if j := strings.IndexByte(name, ']'); j >= 0 {
				name = strings.TrimSpace(name[j+1:])
			}
		}
		if j := strings.IndexByte(name, '|'); j >= 0 {
			name = strings.TrimSpace(name[:j])
		}
		if name != "" {
			f.Cards = append(f.Cards, deck.Entry{Name: name, Count: cnt})
		}
	}
	if err := sc.Err(); err != nil {
		return deck.File{}, err
	}
	return f, nil
}

// parseTextCommanderDeck reads a plain-text Commander decklist (.txt).
func parseTextCommanderDeck(path string) (deck.File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return deck.File{}, err
	}
	var f deck.File
	f.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	f.Format = "commander"
	inCmd := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "commander:") {
			f.Commander = strings.TrimSpace(line[len("commander:"):])
			continue
		}
		if low == "commander" || low == "[commander]" {
			inCmd = true
			continue
		}
		if low == "deck" || low == "[deck]" || low == "[main]" || low == "main" {
			inCmd = false
			continue
		}
		if low == "sideboard" || low == "[sideboard]" {
			break
		}
		cnt := 1
		name := line
		if sp := strings.IndexByte(line, ' '); sp > 0 {
			if n, err := strconv.Atoi(strings.TrimSuffix(line[:sp], "x")); err == nil && n > 0 {
				cnt = n
				name = strings.TrimSpace(line[sp+1:])
			}
		}
		if strings.HasPrefix(name, "[") {
			if j := strings.IndexByte(name, ']'); j >= 0 {
				name = strings.TrimSpace(name[j+1:])
			}
		}
		if j := strings.IndexByte(name, '|'); j >= 0 {
			name = strings.TrimSpace(name[:j])
		}
		if inCmd && f.Commander == "" {
			f.Commander = name
			inCmd = false
		}
		f.Cards = append(f.Cards, deck.Entry{Name: name, Count: cnt})
	}
	if err := sc.Err(); err != nil {
		return deck.File{}, err
	}
	if f.Commander == "" && len(f.Cards) > 0 {
		f.Commander = f.Cards[0].Name
	}
	return f, nil
}

type fixedActionKind uint8

const (
	actNone fixedActionKind = iota
	actLand
	actCast
	actAttack
	actAbility
)

// isFixedCastKind reports whether k is a spell cast action in dirac.
func isFixedCastKind(k dirac.ActionKind) bool {
	switch k {
	case dirac.AkCast, dirac.AkCastCasualty, dirac.AkCastConspire,
		dirac.AkBestow, dirac.AkMutate, dirac.AkSneak, dirac.AkWebSling, dirac.AkMayFlash:
		return true
	}
	return false
}

// fixedPolicy implements the deterministic cross-engine Commander policy with
// zero per-decision allocations:
//   - auto-pay always (dirac.SurfaceAutopay);
//   - keep opening hands;
//   - return commander to command zone on CR 903.9 asks;
//   - lowest-slot land at first precombat-main priority (active, empty stack);
//   - commander cast whenever listed at own main phase with empty stack;
//   - lowest-slot castable spell at postcombat main (active, empty stack);
//   - first listed ability at postcombat main when nothing is castable,
//     at most 4 per turn;
//   - attack with everything at the lowest live opponent;
//   - never block;
//   - first listed target, mode, order, or choice.
type fixedPolicy struct {
	slots     [dirac.MaxObj]int
	landTurn  [dirac.MaxSeats]int
	actsTurn  [dirac.MaxSeats]int
	actsCount [dirac.MaxSeats]int
}

// reset assigns post-deal slots (seat*100 + position after the deal) from a
// fresh genesis projection without allocating.
func (fp *fixedPolicy) reset(s *dirac.State, proj *dirac.Projection) {
	for i := range fp.slots {
		fp.slots[i] = -1
	}
	for i := range fp.landTurn {
		fp.landTurn[i] = -1
		fp.actsTurn[i] = -1
		fp.actsCount[i] = 0
	}
	s.Project(proj)
	nobj := int(proj.NObj)
	if nobj > len(fp.slots) {
		nobj = len(fp.slots)
	}
	for o := 0; o < nobj; o++ {
		po := &proj.Objs[o]
		if po.Token || int(po.Owner) >= dirac.MaxSeats {
			continue
		}
		p := int(po.Owner)
		handN := int(proj.HandN[p])
		libN := int(proj.LibN[p])
		switch po.Zone {
		case kop.ZoneHand:
			fp.slots[o] = p*100 + int(po.ZoneIdx)
		case kop.ZoneLibrary:
			fp.slots[o] = p*100 + handN + int(po.ZoneIdx)
		case kop.ZoneCommand:
			fp.slots[o] = p*100 + handN + libN
		}
	}
}

func (fp *fixedPolicy) slotOf(o dirac.Obj) int {
	if int(o) < len(fp.slots) && fp.slots[o] >= 0 {
		return fp.slots[o]
	}
	return 100000 + int(o)
}

func (fp *fixedPolicy) pick(s *dirac.State, d *dirac.Decision) (dirac.Action, fixedActionKind) {
	n := int(d.N)
	if n == 0 {
		return 0, actNone
	}
	switch d.Kind {
	case dirac.DkMulligan:
		for i := 0; i < n; i++ {
			if d.Options[i].Kind() == dirac.AkKeep {
				return d.Options[i], actNone
			}
		}
		return d.Options[0], actNone

	case dirac.DkBlockers:
		// Never block.
		for i := 0; i < n; i++ {
			if d.Options[i].Kind() == dirac.AkDone {
				return d.Options[i], actNone
			}
		}
		return d.Options[0], actNone

	case dirac.DkAttackers:
		return fp.pickAttacker(s, d)

	case dirac.DkPriority:
		return fp.pickPriority(s, d)

	case dirac.DkChoose:
		if d.Sub == dirac.ChCommanderZone {
			for i := 0; i < n; i++ {
				if d.Options[i].Mode() == 0 {
					return d.Options[i], actNone
				}
			}
		}
		return d.Options[0], actNone

	default:
		// DkTarget, DkModes, DkTriggerOrder: first listed.
		return d.Options[0], actNone
	}
}

func (fp *fixedPolicy) pickAttacker(s *dirac.State, d *dirac.Decision) (dirac.Action, fixedActionKind) {
	n := int(d.N)
	ns := int(s.NumSeats())
	lowestOpp := -1
	for q := 0; q < ns; q++ {
		if uint8(q) != d.Player && !s.FeatLost(uint8(q)) {
			lowestOpp = q
			break
		}
	}
	bestIdx := -1
	bestRank := 0
	bestSlot := 0
	doneIdx := -1
	for i := 0; i < n; i++ {
		a := d.Options[i]
		if a.Kind() == dirac.AkDone {
			doneIdx = i
			continue
		}
		if a.Kind() != dirac.AkAttack {
			continue
		}
		tgt := a.Target()
		rank := 1000
		if lowestOpp >= 0 && tgt == dirac.PlayerCode(uint8(lowestOpp)) {
			rank = 0
		} else {
			for q := 0; q < ns; q++ {
				if uint8(q) != d.Player && !s.FeatLost(uint8(q)) && tgt == dirac.PlayerCode(uint8(q)) {
					rank = 1 + q
					break
				}
			}
		}
		sl := fp.slotOf(dirac.Obj(a.Source()))
		if bestIdx < 0 || rank < bestRank || (rank == bestRank && sl < bestSlot) {
			bestIdx = i
			bestRank = rank
			bestSlot = sl
		}
	}
	if bestIdx >= 0 {
		return d.Options[bestIdx], actAttack
	}
	if doneIdx >= 0 {
		return d.Options[doneIdx], actNone
	}
	return d.Options[0], actNone
}

func (fp *fixedPolicy) pickPriority(s *dirac.State, d *dirac.Decision) (dirac.Action, fixedActionKind) {
	n := int(d.N)
	pass := d.Options[0]
	for i := 0; i < n; i++ {
		if d.Options[i].Kind() == dirac.AkPass {
			pass = d.Options[i]
			break
		}
	}
	if d.Player != s.ActivePlayer() || s.StackLen() != 0 {
		return pass, actNone
	}
	p := int(d.Player)
	turn := s.Turn()
	step := s.StepNow()

	if step == kop.StepMain1 {
		if fp.landTurn[p] != turn {
			fp.landTurn[p] = turn
			bestIdx := -1
			bestSlot := 0
			for i := 0; i < n; i++ {
				a := d.Options[i]
				if a.Kind() != dirac.AkPlayLand {
					continue
				}
				sl := fp.slotOf(dirac.Obj(a.Source()))
				if bestIdx < 0 || sl < bestSlot {
					bestIdx = i
					bestSlot = sl
				}
			}
			if bestIdx >= 0 {
				return d.Options[bestIdx], actLand
			}
			return pass, actNone
		}
		// Subsequent Main1 priority with empty stack: commander when listed.
		for i := 0; i < n; i++ {
			a := d.Options[i]
			if isFixedCastKind(a.Kind()) && s.ObjZone(dirac.Obj(a.Source())) == kop.ZoneCommand {
				return a, actCast
			}
		}
		return pass, actNone
	}

	if step == kop.StepMain2 {
		// 1. Commander when listed.
		for i := 0; i < n; i++ {
			a := d.Options[i]
			if isFixedCastKind(a.Kind()) && s.ObjZone(dirac.Obj(a.Source())) == kop.ZoneCommand {
				return a, actCast
			}
		}
		// 2. Lowest-slot castable spell.
		bestIdx := -1
		bestSlot := 0
		for i := 0; i < n; i++ {
			a := d.Options[i]
			if !isFixedCastKind(a.Kind()) {
				continue
			}
			sl := fp.slotOf(dirac.Obj(a.Source()))
			if bestIdx < 0 || sl < bestSlot {
				bestIdx = i
				bestSlot = sl
			}
		}
		if bestIdx >= 0 {
			return d.Options[bestIdx], actCast
		}
		// 3. First listed ability, at most 4 per turn.
		if fp.actsTurn[p] != turn {
			fp.actsTurn[p] = turn
			fp.actsCount[p] = 0
		}
		if fp.actsCount[p] < maxFixedActivations {
			for i := 0; i < n; i++ {
				if d.Options[i].Kind() == dirac.AkActivate {
					fp.actsCount[p]++
					return d.Options[i], actAbility
				}
			}
		}
		return pass, actNone
	}

	return pass, actNone
}

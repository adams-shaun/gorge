// Answer-script lockstep driver support (-script and -lslog; D13).
//
// A leader engine plays the deal normally and writes its canonical trace. The
// D records of that trace are the script: for every canonical decision k of
// game g, the leader's option count, option hash and chosen canonical action
// code. This file lets a follower engine consume that script decision by
// decision at the same time:
//
//   - at every posed canonical decision the follower compares its own option
//     set (count and FNV-1a option hash) with the leader's k-th, which is the
//     per-decision option-set comparison lockstep needs;
//   - when the sets match it submits the leader's exact answer, by canonical
//     action code, so both engines play one line past any benign encoding
//     difference instead of diverging forever at the first one;
//   - when they differ it records the class and still submits the leader's
//     answer where that code exists on its side, so deeper differences keep
//     surfacing instead of stopping at the first.
//
// Alignment is by k, the canonical posed-decision ordinal, exactly as in the
// traces: a one-option decision is elided by both engines and does not advance
// k, so an elision never consumes a script row. The two engines elide
// different numbers of internal decisions, which is why k cannot be derived
// from native steps.
//
// The public-state comparison stays in the traces: both engines write the same
// S/B/E records, so a projection or bot-view difference at k is a state
// difference found by the same first-difference walk.
//
// This is a driver, not an engine: it changes what answer is submitted, never
// what the engine offers.
package main

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/internal/xcanon"
)

// lsRow is one leader decision from a script file.
type lsRow struct {
	game    uint32
	k       uint32
	kind    uint8
	purpose uint64
	n       uint16
	hash    uint64
	code    uint64
}

// lsStatus names what happened at one follower decision.
const (
	lsMatch       = "match"        // option sets equal, the leader's answer submitted
	lsOptions     = "options"      // same k, a different option set
	lsMissingCode = "missing-code" // same option set, the leader's action code absent here
	lsNoRow       = "no-row"       // the follower posed a decision the leader did not
	lsLeaderExtra = "leader-extra" // counted at exit: leader rows no follower decision reached
	lsElided      = "elided"       // one option: neither side advances k
)

// lsScript is a leader answer script plus the per-decision log.
type lsScript struct {
	byGame map[uint32]map[uint32]*lsRow
	used   map[uint32]map[uint32]bool
	w      *bufio.Writer
	first  map[uint32]bool
	counts map[string]int
}

// openLSScript reads a leader trace (or a bare D-record file) and opens the log.
func openLSScript(scriptPath, logPath string) (*lsScript, error) {
	s := &lsScript{
		byGame: map[uint32]map[uint32]*lsRow{}, used: map[uint32]map[uint32]bool{},
		first: map[uint32]bool{}, counts: map[string]int{},
	}
	if scriptPath != "" {
		f, err := os.Open(scriptPath)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "D\t") {
				continue
			}
			p := strings.Split(line, "\t")
			if len(p) < 10 {
				return nil, fmt.Errorf("script line has %d fields: %q", len(p), line)
			}
			g, err1 := strconv.ParseUint(p[1], 10, 32)
			k, err2 := strconv.ParseUint(p[2], 10, 32)
			kind, err3 := strconv.ParseUint(p[4], 10, 8)
			purpose, err4 := strconv.ParseUint(p[5], 16, 64)
			n, err5 := strconv.ParseUint(p[6], 10, 16)
			hash, err6 := strconv.ParseUint(p[7], 16, 64)
			code, err7 := strconv.ParseUint(p[9], 16, 64)
			if e := firstErr(err1, err2, err3, err4, err5, err6, err7); e != nil {
				return nil, fmt.Errorf("script line %q: %v", line, e)
			}
			r := &lsRow{game: uint32(g), k: uint32(k), kind: uint8(kind), purpose: purpose,
				n: uint16(n), hash: hash, code: code}
			if s.byGame[r.game] == nil {
				s.byGame[r.game] = map[uint32]*lsRow{}
				s.used[r.game] = map[uint32]bool{}
			}
			s.byGame[r.game][r.k] = r
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	if logPath != "" {
		f, err := os.Create(logPath)
		if err != nil {
			return nil, err
		}
		s.w = bufio.NewWriterSize(f, 1<<20)
	}
	return s, nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// close flushes the log and writes the per-class counts, including the leader
// decisions no follower decision ever reached (leader-extra).
func (s *lsScript) close() {
	if s.w == nil {
		return
	}
	games := make([]int, 0, len(s.byGame))
	for g := range s.byGame {
		games = append(games, int(g))
	}
	sort.Ints(games)
	for _, gi := range games {
		g := uint32(gi)
		for k := range s.byGame[g] {
			if !s.used[g][k] {
				s.counts[lsLeaderExtra]++
			}
		}
	}
	s.counts[lsElided] -= 0
	keys := make([]string, 0, len(s.counts))
	for k := range s.counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(s.w, "C\t%s\t%d\n", k, s.counts[k])
	}
	s.w.Flush()
}

func (s *lsScript) log(format string, a ...any) {
	if s.w != nil {
		fmt.Fprintf(s.w, format+"\n", a...)
	}
}

// codeIndex returns the index of code in opts, or -1.
func codeIndex(opts []uint64, code uint64) int {
	for i, o := range opts {
		if o == code {
			return i
		}
	}
	return -1
}

// override returns the answer the follower submits: the leader's, by canonical
// code, where it exists; otherwise the follower's own policy answer.
func (s *lsScript) override(game, k uint32, kind uint8, purpose uint64, opts []uint64, pol uint16) uint16 {
	h := xcanon.OptionsHash(opts)
	n := uint16(len(opts))
	row, ok := s.byGame[game][k]
	status, note := lsNoRow, ""
	out := pol
	if ok {
		s.used[game][k] = true
		note = fmt.Sprintf("lead-n=%d lead-hash=%016x lead-code=%016x", row.n, row.hash, row.code)
		status = lsMatch
		if row.n != n || row.hash != h {
			status = lsOptions
		}
		if j := codeIndex(opts, row.code); j >= 0 {
			out = uint16(j)
		} else if status == lsMatch {
			status = lsMissingCode
			note += " leader-code-absent"
		} else {
			note += " leader-code-absent"
		}
	}
	s.counts[status]++
	if !s.first[game] && (status == lsOptions || status == lsMissingCode || status == lsNoRow) {
		s.first[game] = true
	}
	s.log("L\t%d\t%d\t%d\t%016x\t%d\t%016x\t%016x\t%d\t%s\t%s",
		game, k, kind, purpose, n, h, uint64(out), opts[out], status, note)
	return out
}

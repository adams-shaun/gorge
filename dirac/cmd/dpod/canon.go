// Canonical-policy adapter for dirac/cmd/dpod: plays a shared canonical start
// file under canon-fixed, canon-random or canon-heuristic and writes the
// canonical trace format (internal/xcanon), matching cmd/enginebench/canon.go.
//
// Grain rules as implemented:
//
//   - Dirac always auto-pays (dirac.SurfaceAutopay); mana abilities are never
//     listed as options.
//   - Single-option decisions are elided and counted (both kernel-elided
//     decisions and adapter-elided decisions).
//   - Attackers and blockers are posed one creature at a time in ascending
//     canonical ref.
//   - Cast choices follow dirac's CR 601.2 order (modes, X, targets).
//   - A scry's or surveil's arrange is the same pick list cmd/enginebench
//     poses, of the cards that leave the top; any other arrange, and a full
//     ordering, has no canonical form.
//   - Trigger order is one placement per decision.
//   - Any inexpressible decision stops the game with X ... unencodable.
//   - A kernel capacity stall stops the game with X ... stall (never a pass).
//
// k, the canonical ordinal, counts posed canonical decisions (elided decisions
// do not advance it). S records are written at game start, before every posed
// priority decision, and at normal game end; X records carry the current k.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"runtime/debug"
	"sort"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

const (
	policyCanonFixed     = "canon-fixed"
	policyCanonRandom    = "canon-random"
	policyCanonHeuristic = xcanon.CanonHeuristicName
)

func isCanonPolicy(p string) bool {
	return p == policyCanonFixed || p == policyCanonRandom || p == policyCanonHeuristic
}

// canonCommit is stamped by -ldflags "-X main.canonCommitStamp=<sha>" or read
// from Go build info's vcs.revision.
var canonCommitStamp string

func canonCommit() string {
	if canonCommitStamp != "" {
		return canonCommitStamp
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		rev, dirty := "", false
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		if rev != "" {
			if dirty {
				rev += "-dirty"
			}
			return rev
		}
	}
	return "unknown"
}

// canonRunOpts configures runCanon.
type canonRunOpts struct {
	policy  string // canon-fixed | canon-random | canon-heuristic
	start   *canonStartFile
	facts   *canonFacts
	games   int // >= 0 caps the games played; < 0 plays every start line
	trace   string
	verbose bool
}

// canonStats summarizes a canonical run.
type canonStats struct {
	Games              int            `json:"games"`
	Turns              int            `json:"turns"`
	CanonicalDecisions int            `json:"canonical_decisions"`
	NativeDecisions    int            `json:"native_decisions"`
	Elided             int            `json:"elided"`
	Stalls             int            `json:"stalls"`
	StallKinds         map[string]int `json:"stall_kinds,omitempty"`
	Unencodable        int            `json:"unencodable"`
	Refused            int            `json:"refused"`
	Chance             int            `json:"chance"`
	Errors             int            `json:"errors"`
	Wins               [podSeats]int  `json:"wins"`
	StopDetails        []string       `json:"stop_details,omitempty"`
}

// canonSink writes trace lines and folds digest lines (D, S, E) into the
// game's rolling digest.
type canonSink struct {
	w    *bufio.Writer
	roll uint64
}

func (s *canonSink) line(b []byte) {
	if xcanon.IsDigestLine(b) {
		s.roll = xcanon.Rolling(s.roll, b)
	}
	if s.w != nil {
		s.w.Write(b)
		s.w.WriteByte('\n')
	}
}

// cand is one canonical option and the kernel action that answers it.
type cand struct {
	code uint64
	act  dirac.Action
	noOp bool // ActNoAttack / ActNoBlock: decline this creature without applying to dirac
}

// canonGame runs one game under a canonical policy.
type canonGame struct {
	deal      *canonDeal
	s         dirac.State
	d         dirac.Decision
	kp        dirac.Projection
	refs      refTracker
	game      uint32
	seed      uint64
	pol       []xcanon.CanonPolicy
	facts     *canonFacts
	heuristic bool
	sink      *canonSink
	verbose   bool
	st        *canonStats

	haveDec      bool
	k            uint32
	canon        uint32
	native       uint32
	elided       uint32
	stopped      bool
	ctxAct       uint8
	ctxSrc       dirac.Obj
	chance0      uint64
	noted        bool
	line         []byte
	pbuf         []byte
	vbuf         []byte
	optsBuf      []uint64
	view         xcanon.BotView
	bfObjs       []bfObj
	handObjs     []dirac.Obj
	declCached   bool
	declFactsErr string

	// arrangeNext is the rest of an arrange's kernel answer (canon_decide.go's
	// arrange): the kernel re-poses the ask once per kept card.
	arrangeNext []dirac.Action
}

func (c *canonGame) emit() { c.sink.line(c.line) }

func (c *canonGame) exception(class, detail string) {
	c.line = xcanon.AppendException(c.line[:0], c.game, c.k, class, detail)
	c.emit()
}

func (c *canonGame) stop(class, detail string) {
	if c.stopped {
		return
	}
	c.stopped = true
	c.exception(class, detail)
	switch class {
	case xcanon.ClassStall:
		c.st.Stalls++
		if c.st.StallKinds == nil {
			c.st.StallKinds = map[string]int{}
		}
		c.st.StallKinds[detail]++
	case xcanon.ClassUnencodable:
		c.st.Unencodable++
	default:
		c.st.Errors++
	}
	if len(c.st.StopDetails) < 16 {
		c.st.StopDetails = append(c.st.StopDetails, fmt.Sprintf("game %d k %d %s: %s", c.game, c.k, class, detail))
	}
}

func (c *canonGame) ref(o dirac.Obj) uint16 {
	r, ok := c.refs.objRefOf(o)
	if !ok {
		c.stop(xcanon.ClassUnencodable, fmt.Sprintf("object %d has no canonical ref", o))
	}
	return r
}

func (c *canonGame) ownerFlags(o dirac.Obj) uint8 {
	if o == dirac.NoObj || int(o) >= int(c.kp.NObj) {
		return 0
	}
	return xcanon.OwnerFlag(int(c.kp.Objs[o].Owner))
}

func (c *canonGame) emitSync() {
	p := c.refs.project(&c.s, &c.kp)
	c.emitSyncProjection(&p)
}

// emitSyncView writes the S record of the projection the bot view already
// built, saving a second projection of the same state (grain rule 8: the S
// bytes are the same either way when the projection's priority seat is the
// state's).
func (c *canonGame) emitSyncView() { c.emitSyncProjection(&c.view.Projection) }

// emitSyncProjection writes the S record (and, verbose, its P record) of p at
// the current k. An S record is a digest line, so the bytes are built even in
// perf mode.
func (c *canonGame) emitSyncProjection(p *xcanon.Projection) {
	c.pbuf = p.AppendBytes(c.pbuf[:0])
	c.line = xcanon.AppendSync(c.line[:0], xcanon.SyncRec{
		Game: c.game, K: c.k, ProjectionHash: xcanon.FNV1a64(c.pbuf),
	})
	c.emit()
	if c.verbose {
		c.line = xcanon.AppendProjectionBytes(c.line[:0], c.game, c.k, c.pbuf)
		c.emit()
	}
}

func (c *canonGame) ctx(seat uint8) xcanon.CanonCtx {
	cx := xcanon.CanonCtx{
		Seed:       c.seed,
		Seat:       seat,
		K:          c.k,
		Turn:       c.kp.Turn,
		Step:       canonStep(c.kp.Step),
		Active:     c.kp.Active,
		StackEmpty: c.kp.NStack == 0,
	}
	for p := 0; p < c.deal.nSeats && p < xcanon.MaxSeats; p++ {
		if !c.s.FeatLost(uint8(p)) {
			cx.Live |= 1 << uint(p)
		}
		n := len(c.deal.start.Seats[p].Commanders)
		if n > 255 {
			n = 255
		}
		cx.Commanders[p] = uint8(n)
	}
	return cx
}

// purpose is the canonical purpose of the pending decision (grain rule 10):
// Pack(CAST/ACTIVATE, sourceRef, 0, 0, ownerFlag) while a cast or activation
// is in progress; Pack(ORDER, triggerSourceRef, 0, 0, ownerFlag) for target
// and mode choices while a triggered ability is put on the stack; 0 otherwise.
func (c *canonGame) purpose() uint64 {
	if _, _, _, building := c.s.Building(); !building {
		return 0
	}
	if _, _, ok := c.s.BuildingCast(); !ok {
		c.ctxAct, c.ctxSrc = 0, dirac.NoObj
		return 0
	}
	if top := int(c.kp.NStack) - 1; top >= 0 && c.kp.Stack[top].Kind == 2 {
		c.ctxAct, c.ctxSrc = 0, dirac.NoObj
		if c.d.Kind != dirac.DkTarget && c.d.Kind != dirac.DkModes {
			return 0
		}
		src := c.s.FeatSource()
		if src == dirac.NoObj {
			src = c.kp.Stack[top].Source
		}
		if src == dirac.NoObj {
			return 0
		}
		return xcanon.Pack(xcanon.ActOrder, c.ref(src), 0, 0, c.ownerFlags(src))
	}
	if c.ctxAct == 0 {
		return 0
	}
	src := c.ctxSrc
	if src == dirac.NoObj {
		src = c.s.FeatSource()
	}
	if src == dirac.NoObj {
		return 0
	}
	return xcanon.Pack(c.ctxAct, c.ref(src), 0, 0, c.ownerFlags(src))
}

// pose sorts cands, elides a single-option decision, or asks the policy and
// writes the D (and, for priority, preceding S; for canon-heuristic, B) records.
func (c *canonGame) pose(kind uint8, purpose uint64, cands []cand) (cand, bool) {
	return c.poseDeclared(kind, purpose, cands, nil)
}

// poseDeclared poses a canonical decision with the picks already made in the
// current attack or block declaration.
func (c *canonGame) poseDeclared(kind uint8, purpose uint64, cands []cand, declared []xcanon.Pick) (cand, bool) {
	if c.stopped {
		return cand{}, false
	}
	if len(cands) == 0 {
		c.stop(xcanon.ClassUnencodable, fmt.Sprintf("decision kind %d has no canonical option (%d kernel options)", c.d.Kind, c.d.N))
		return cand{}, false
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].code < cands[j].code })
	for i := 1; i < len(cands); i++ {
		if cands[i].code == cands[i-1].code {
			c.stop(xcanon.ClassUnencodable, fmt.Sprintf("decision kind %d: two options share canonical action %016x", c.d.Kind, cands[i].code))
			return cand{}, false
		}
	}
	if len(cands) == 1 {
		c.elided++
		return cands[0], true
	}
	c.optsBuf = c.optsBuf[:0]
	for _, x := range cands {
		c.optsBuf = append(c.optsBuf, x.code)
	}
	seat := c.d.Player
	var chosen uint16
	var viewHash uint64
	if c.heuristic {
		var v *xcanon.BotView
		isDecl := kind == xcanon.KindAttack || kind == xcanon.KindBlock
		if isDecl && c.declCached && c.view.Seat == seat {
			if c.declFactsErr != "" {
				c.stop(xcanon.ClassUnencodable, c.declFactsErr)
				return cand{}, false
			}
			c.view.Declared = append(c.view.Declared[:0], declared...)
			v = &c.view
		} else {
			v = c.botView(seat, c.optsBuf, declared)
			if v == nil || c.stopped {
				return cand{}, false
			}
			if isDecl {
				c.declCached = true
				c.declFactsErr = ""
			}
		}
		if c.sink.w != nil { // B and U never enter the perf-mode digest
			c.vbuf = v.AppendBytes(c.vbuf[:0])
			viewHash = xcanon.FNV1a64(c.vbuf)
		}
		chosen = xcanon.CanonHeuristic(v, c.optsBuf, kind, purpose, c.seed)
	} else {
		cx := c.ctx(seat)
		chosen = c.pol[seat].Pick(c.optsBuf, kind, purpose, &cx)
	}
	if int(chosen) >= len(cands) {
		c.stop(xcanon.ClassError, fmt.Sprintf("policy chose %d of %d options", chosen, len(cands)))
		return cand{}, false
	}
	if kind == xcanon.KindPriority {
		if c.heuristic && c.view.Projection.Priority == c.kp.Prio {
			c.emitSyncView()
		} else {
			c.emitSync()
		}
	}
	if c.heuristic && c.sink.w != nil {
		c.line = xcanon.AppendBotView(c.line[:0], c.game, c.k, viewHash)
		c.emit()
	}
	c.line = xcanon.AppendDecision(c.line[:0], xcanon.DecisionRec{
		Game: c.game, K: c.k, Seat: seat, Kind: kind, Purpose: purpose,
		N: uint16(len(cands)), OptionsHash: xcanon.OptionsHash(c.optsBuf),
		Chosen: chosen, Action: cands[chosen].code,
	})
	c.emit()
	if c.verbose {
		c.line = xcanon.AppendOptions(c.line[:0], c.game, c.k, c.optsBuf)
		c.emit()
		if c.heuristic {
			c.line = xcanon.AppendViewBytes(c.line[:0], c.game, c.k, c.vbuf)
			c.emit()
		}
	}
	c.k++
	c.canon++
	return cands[chosen], true
}

func (c *canonGame) apply(a dirac.Action) {
	if c.stopped {
		return
	}
	c.s.Apply(a)
	c.native++
	c.haveDec = false
}

func (c *canonGame) stepOne() bool {
	if c.stopped {
		return false
	}
	c.s.StepOne(&c.d)
	if why := c.s.StallReason(); why != dirac.StallNone {
		c.stop(xcanon.ClassStall, dirac.StallName(why))
		return false
	}
	c.s.Project(&c.kp)
	c.refs.sync(&c.s, &c.kp)
	if c.refs.overflow {
		c.stop(xcanon.ClassUnencodable, "created object ref overflow")
		return false
	}
	c.haveDec = true
	return true
}

func (c *canonGame) play() {
	if c.deal.ct.refused != "" {
		c.st.Refused++
		c.stop(xcanon.ClassError, "refused: "+c.deal.ct.refused)
		c.line = xcanon.AppendEnd(c.line[:0], xcanon.EndRec{
			Game: c.game, Winner: -1,
		})
		c.emit()
		c.st.Games++
		return
	}
	c.refs.init(c.deal)
	c.arrangeNext = c.arrangeNext[:0]
	c.ctxSrc = dirac.NoObj
	func() {
		defer func() {
			if x := recover(); x != nil {
				c.stop(xcanon.ClassPanic, xcanon.PanicDetail(uint32(c.s.Turn()), x))
			}
		}()
		c.s.InitNStart(c.deal.ct.tbl, c.deal.decks, uint8(c.deal.nSeats), c.deal.gseed, c.deal.cfg, c.deal.kStart)
		if why := c.s.StallReason(); why != dirac.StallNone {
			c.stop(xcanon.ClassStall, dirac.StallName(why))
			return
		}
		c.chance0 = c.s.RNGDraws()
		if !c.stepOne() {
			return
		}
		if err := c.deal.checkDealt(&c.kp); err != nil {
			c.stop(xcanon.ClassError, "start: "+err.Error())
			return
		}
		c.emitSync()
		c.loop()
	}()
	over, win := c.s.Terminal()
	if !c.stopped && over {
		c.s.Project(&c.kp)
		c.refs.sync(&c.s, &c.kp)
		c.emitSync()
	}
	winner := int8(-1)
	if over && win >= 0 && !c.stopped {
		winner = win
		if int(win) < len(c.st.Wins) {
			c.st.Wins[win]++
		}
	}
	var skipped uint32
	for p := 0; p < c.deal.nSeats; p++ {
		skipped += uint32(c.s.Skipped[p])
	}
	c.elided += skipped
	turns := uint32(c.s.Turn())
	c.line = xcanon.AppendEnd(c.line[:0], xcanon.EndRec{
		Game: c.game, Winner: winner, Turns: turns,
		CanonicalDecisions: c.canon, NativeDecisions: c.native, Elided: c.elided,
	})
	c.emit()
	c.st.Games++
	c.st.Turns += int(turns)
	c.st.CanonicalDecisions += int(c.canon)
	c.st.NativeDecisions += int(c.native)
	c.st.Elided += int(c.elided)
}

func (c *canonGame) loop() {
	for !c.stopped {
		if !c.haveDec {
			if !c.stepOne() {
				return
			}
		}
		if c.d.Kind == dirac.DkNone {
			if over, _ := c.s.Terminal(); !over {
				c.stop(xcanon.ClassStall, "unfinished")
			}
			return
		}
		if c.s.Turn() >= maxTurns {
			c.stop(xcanon.ClassStall, "turns")
			return
		}
		if c.native >= maxIntent {
			c.stop(xcanon.ClassStall, "intents")
			return
		}
		if !c.noted && c.s.RNGDraws() != c.chance0 {
			c.noted = true
			c.st.Chance++
			c.exception(xcanon.ClassChance, fmt.Sprintf("random result after the deal (rng draws %d to %d)", c.chance0, c.s.RNGDraws()))
		}
		if c.s.Elides(&c.d) {
			switch c.d.Kind {
			case dirac.DkPriority, dirac.DkMulligan, dirac.DkAttackers, dirac.DkBlockers, dirac.DkTriggerOrder:
				c.ctxAct, c.ctxSrc = 0, dirac.NoObj
			}
			c.s.Elide(&c.d)
			c.haveDec = false
			continue
		}
		c.handle()
	}
}

// runCanon plays the canonical start lines under canon-fixed, canon-random or
// canon-heuristic, writes the trace (when o.trace is set), and fills sum
// (including trace_hash).
func runCanon(sum *summary, reg *cards.Registry, deckDir string, o canonRunOpts) error {
	heuristic := o.policy == policyCanonHeuristic
	if heuristic && o.facts == nil {
		return fmt.Errorf("-policy %s needs -facts", policyCanonHeuristic)
	}
	mk := func() xcanon.CanonPolicy { return xcanon.NewCanonFixed() }
	if o.policy == policyCanonRandom {
		mk = func() xcanon.CanonPolicy { return xcanon.CanonRandom{} }
	}
	n := len(o.start.games)
	if o.games >= 0 && o.games < n {
		n = o.games
	}
	lib, err := buildCanonLibrary(reg, deckDir, o.start.games[:n])
	if err != nil {
		return err
	}
	deals := make([]*canonDeal, n)
	for g := 0; g < n; g++ {
		if deals[g], err = resolveCanonDeal(lib, &o.start.games[g]); err != nil {
			return err
		}
	}
	sink := &canonSink{}
	var out *os.File
	if o.trace != "" {
		if out, err = os.Create(o.trace); err != nil {
			return err
		}
		defer out.Close()
		sink.w = bufio.NewWriterSize(out, 1<<20)
		hsum := sha256.Sum256(o.start.raw)
		hdr := xcanon.AppendHeader(nil, xcanon.Header{
			Engine: "dirac", Commit: canonCommit(), Policy: o.policy, View: xcanon.ViewMasked,
			Start: hex.EncodeToString(hsum[:]), Seats: len(o.start.games[0].Seats),
		})
		sink.w.Write(hdr)
		sink.w.WriteByte('\n')
	}
	var st canonStats
	fold := xcanon.FNV1aOffset
	c0 := cpuNow()
	for g := 0; g < n; g++ {
		sg := deals[g].start
		c := &canonGame{
			deal: deals[g], game: sg.Game, seed: sg.Seed,
			facts: o.facts, heuristic: heuristic,
			sink: sink, verbose: o.verbose, st: &st,
		}
		if !heuristic {
			c.pol = make([]xcanon.CanonPolicy, len(sg.Seats))
			for s := range c.pol {
				c.pol[s] = mk()
				c.pol[s].Reset(sg.Seed, uint8(s))
			}
		}
		sink.roll = xcanon.RollingInit
		c.play()
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], sink.roll)
		fold = xcanon.FNV1a64Update(fold, b[:])
	}
	sum.Policy = o.policy
	sum.Games = st.Games
	sum.Turns = int64(st.Turns)
	sum.Decisions = int64(st.CanonicalDecisions)
	sum.CPUSeconds = cpuNow() - c0
	sum.Stalls = st.Stalls
	sum.StallKinds = st.StallKinds
	sum.Errors = st.Errors
	sum.Wins = st.Wins
	sum.TraceHash = fmt.Sprintf("%016x", fold)
	sum.Detail = st
	if sink.w != nil {
		if err := sink.w.Flush(); err != nil {
			return err
		}
	}
	return nil
}

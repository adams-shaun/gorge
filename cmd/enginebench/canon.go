// The canonical-policy row: gorge plays a shared start under canon-fixed,
// canon-random or canon-heuristic and writes the same trace every engine of the
// cross-engine comparison writes (design: the gaussian repository's
// tools/xengine/ and crates/gx-oracle/src/{canon,trace}.rs; vocabulary:
// internal/xcanon).
//
// One canonical decision is asked at a time; gorge's own decisions that no
// canonical decision names (payment windows, the starting-player ask) are
// answered here, beneath the canonical surface. Grain rules as implemented:
//
//   - Mana abilities are never options; a cast is offered through its
//     auto-pay payment plan (decision.PaymentAction with plans) when one is
//     available (choosing the plan matching the canonical payment rule, else
//     the minimal offered plan, counted in PaymentNotes), or directly from a
//     "cast" option no PaymentAction covers (such as a {0}-cost spell). A
//     PaymentAction with no plan covers its option without offering it: the
//     spell is unpayable and is not offered twice.
//   - A decision with one option is elided and counted.
//   - Attackers and blockers are asked one creature at a time in ascending
//     ref; gorge's whole declaration is built from the picks, and its bot view
//     is built once per declaration (the state does not move until every pick
//     is submitted).
//   - Cast choices come in gorge's own order (modes, X, targets, which is the
//     CR 601.2 order); a multi-pick ask is one canonical decision per pick,
//     with a done option once the minimum is met.
//   - A scry's or surveil's arrange is a pick list too, of the cards that leave
//     the top (the pile B gaussian's pick names); any other arrange, and a full
//     ordering, has no canonical form.
//   - Trigger order is one placement per decision.
//   - A decision with no canonical form stops the game with an X unencodable
//     record.
//   - With -pay-follow a cast is begun with Intent.Announce instead, so gorge
//     poses its CR 601.2g window and the driver pays that window from a leader
//     trace's M records; the header then carries pay=follow
//     (canon_payfollow.go).
//
// k, the canonical ordinal, counts the decisions posed (elided ones do not
// advance it). S records are written at the game's start, before every posed
// priority decision, and at the game's end; every X record carries the k of
// the next decision to be posed.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
	"github.com/adams-shaun/gorge/testkit/bench"
)

// canonRunOpts configures runCanon.
type canonRunOpts struct {
	pair    string
	policy  string // canon-fixed | canon-random | canon-heuristic
	start   *canonStartFile
	facts   *canonFacts
	games   int // >= 0 caps the games played; < 0 plays every start line
	trace   string
	verbose bool
	// pay turns on payment recording (-pay-trace): the run leads, so it
	// writes one M record per payment it made (canon_pay.go).
	pay bool
	// payFollow is the leader trace to follow (-pay-follow): every payment
	// is made from its M records (canon_payfollow.go). Empty means no
	// follower, and the run pays its own way as a leader does.
	payFollow string
	// script is the leader trace (D records) whose answers this run submits,
	// decision by decision (-script; lockstep.go). Empty means no lockstep.
	script string
	// lslog is the per-decision lockstep log (-lslog; lockstep.go).
	lslog string
	// payMin forces the canonical-minimum payment through the announce
	// window (-pay-min; paymin.go).
	payMin bool
}

// canonStats summarizes a canonical run.
type canonStats struct {
	Games              int
	Turns              int
	CanonicalDecisions int
	NativeDecisions    int
	Elided             int
	Stalls             int
	Unencodable        int
	Chance             int
	PaymentNotes       int
	PayRecords         int
	PayUnknown         int
	// PayPolicyDiff counts the followed casts whose own first plan tapped a
	// different set of sources than the leader's (canon_payfollow.go).
	PayPolicyDiff int
	// Follow counts the X follow records written: a payment the follower
	// could not take (design §4.1).
	Follow int
	// PayOfferDiff counts the windows whose leader OFFERED a different source
	// set than this side does (XPAY5, report-only; canon_offer.go).
	PayOfferDiff int
	// PayMinFallbacks counts the CR 601.2g windows the -pay-min driver could
	// not plan and answered with auto-fill (paymin.go).
	PayMinFallbacks int
	Errors          int
	StopDetails     []string `json:",omitempty"`
}

// canonSink writes a game's trace lines and folds the digest lines (D, S, E)
// into the game's rolling digest.
type canonSink struct {
	w    *bufio.Writer
	roll uint64
	// offerDiffs holds the follower's offered-set differences (XPAY5), written
	// beside the trace as <trace>.offer.tsv: one "g k seat leader follower"
	// line each, report-only.
	offerDiffs []string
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

// cand is one canonical option of a decision and what answers it in gorge.
type cand struct {
	code uint64
	idx  int // gorge option index (or pick index), -1 for done
	aux  int // plan index of a cast
}

// canonGame is one game under a canonical policy.
type canonGame struct {
	deal      *canonDeal
	e         *rules.Engine
	game      uint32
	seed      uint64
	pol       []xcanon.CanonPolicy
	facts     *canonFacts
	heuristic bool
	sink      *canonSink
	verbose   bool
	st        *canonStats

	k           uint32
	canon       uint32
	native      uint32
	elided      uint32
	declCached  bool // the bot view of the open declaration is cached
	stopped     bool
	ctxAct      uint8
	ctxSrc      state.ObjID
	ctxStackTop state.ObjID
	chance0     uint64
	shuf        *gameShuffles // leader's shuffles after the deal (canon_chance.go)
	noted       bool
	line        []byte
	pbuf        []byte
	vbuf        []byte
	optsBuf     []uint64
	view        xcanon.BotView
	proj        canonProjector
	bfObjs      []bfObj

	// Answer script and forced-minimum payment state (lockstep.go, paymin.go).
	ls      *lsScript
	payMin  bool // -pay-min: pay through the announce window to the canonical minimum
	payCard state.ObjID
	payPlan []payStep
	// orderPlaced is how many triggers of the trigger-order sequence being
	// posed are already placed (canon_decide.go triggerOrder). gorge stacks
	// them only after the last placement; the canonical view has each one on
	// the stack as it is placed (CR 603.3b), so botView shows them.
	orderPlaced     int
	stackBuf        []uint16
	payMinFallbacks int
	// res is a triggered ability's optional mana cost being paid by hand
	// under -pay-min (canon_respay.go).
	res resPay

	// Payment recording (canon_pay.go). payTrace is -pay-trace; nothing is
	// read from the log or buffered when it is false. payMark is the payment
	// in progress, and psteps/pparts/payUnits/payOrd* the recorder's reusable
	// state.
	payTrace  bool
	payMark   payMark
	follow    *payFollow
	psteps    []byte
	pparts    []byte
	payUnits  [6]int32
	payOrdSet bool
	payOrdK   uint32
	payOrdN   uint16
}

// emit writes the record in c.line to the sink.
func (c *canonGame) emit() { c.sink.line(c.line) }

func (c *canonGame) exception(class, detail string) {
	c.line = xcanon.AppendException(c.line[:0], c.game, c.k, class, detail)
	c.emit()
}

// stop ends the game with an X record of class (unencodable, error, stall, panic).
func (c *canonGame) stop(class, detail string) {
	if c.stopped {
		return
	}
	c.stopped = true
	c.exception(class, detail)
	switch class {
	case xcanon.ClassStall:
		c.st.Stalls++
	case xcanon.ClassUnencodable:
		c.st.Unencodable++
	case xcanon.ClassFollow:
		c.st.Follow++
	default:
		c.st.Errors++
	}
	if len(c.st.StopDetails) < 16 {
		c.st.StopDetails = append(c.st.StopDetails, fmt.Sprintf("game %d k %d %s: %s", c.game, c.k, class, detail))
	}
}

func (c *canonGame) ref(id state.ObjID) uint16 {
	r, ok := c.deal.ref(id)
	if !ok {
		c.stop(xcanon.ClassUnencodable, fmt.Sprintf("object %d has no canonical ref", id))
	}
	return r
}

// divisionBefore orders the attackers whose combat damage division is asked in
// one pass (rules.Config.CombatDivisionOrder): ascending canonical ref, the
// order the other engine asks in. An object with no ref sorts after every
// object that has one, by ObjID. It reads the ref map without stopping the game.
func (c *canonGame) divisionBefore(a, b state.ObjID) bool {
	ra, oka := c.deal.ref(a)
	rb, okb := c.deal.ref(b)
	switch {
	case oka && okb:
		if ra != rb {
			return ra < rb
		}
	case oka != okb:
		return oka
	}
	return a < b
}

// ownerFlags is the flags byte naming the owner of object id.
func (c *canonGame) ownerFlags(id state.ObjID) uint8 {
	if o := c.e.G.Obj(id); o != nil {
		return xcanon.OwnerFlag(int(o.Owner))
	}
	return 0
}

// emitSync writes an S record (and, verbose, its P record) at the current k,
// projecting the current state.
func (c *canonGame) emitSync() {
	p := c.proj.project(c.deal, c.e.G)
	c.emitSyncProjection(&p)
}

// emitGameOverSync writes the game's last S record. No player has priority
// once the game is over (CR 104.2a: the game ends immediately), so the
// canonical projection names the active seat there, whoever gorge last passed
// priority to (CR 800.4a passes it on when the leaving player held it).
func (c *canonGame) emitGameOverSync() {
	p := c.proj.project(c.deal, c.e.G)
	p.Priority = p.Active
	c.emitSyncProjection(&p)
}

// emitSyncView writes the S record of the projection the bot view already
// built, saving a second projection of the same state.
func (c *canonGame) emitSyncView() { c.emitSyncProjection(&c.view.Projection) }

// emitSyncProjection writes the S record (and, verbose, its P record) of p at
// the current k.
func (c *canonGame) emitSyncProjection(p *xcanon.Projection) {
	c.pbuf = p.AppendBytes(c.pbuf[:0])
	c.line = xcanon.AppendSync(c.line[:0], xcanon.SyncRec{Game: c.game, K: c.k, ProjectionHash: xcanon.FNV1a64(c.pbuf)})
	c.emit()
	if c.verbose {
		c.line = xcanon.AppendProjectionBytes(c.line[:0], c.game, c.k, c.pbuf)
		c.emit()
	}
}

// ctx is the policy context at the current state.
func (c *canonGame) ctx(seat state.PlayerID) xcanon.CanonCtx {
	g := c.e.G
	cx := xcanon.CanonCtx{
		Seed:       c.seed,
		Seat:       uint8(seat),
		K:          c.k,
		Turn:       clampU16(g.Turn),
		Step:       canonStep(g.Step),
		Active:     uint8(g.Active),
		StackEmpty: len(g.Stack) == 0,
	}
	for p := range g.Players {
		if p < xcanon.MaxSeats {
			if !g.Players[p].Lost {
				cx.Live |= 1 << uint(p)
			}
			n := len(g.Players[p].Commanders)
			if n > 255 {
				n = 255
			}
			cx.Commanders[p] = uint8(n)
		}
	}
	return cx
}

// triggerTopAfterCtx reports whether the triggered ability at topID could
// have been placed after any recorded cast/activation context rather than
// already sitting on the stack when the player chose that cast/activation.
func (c *canonGame) triggerTopAfterCtx(topID state.ObjID) bool {
	if c.ctxAct == 0 || c.ctxSrc == 0 {
		return true
	}
	if c.ctxStackTop != 0 && topID == c.ctxStackTop {
		return false
	}
	stack := c.e.G.Stack
	switch c.ctxAct {
	case xcanon.ActCast:
		o := c.e.G.Obj(c.ctxSrc)
		return o != nil && o.Zone == state.ZStack && o.ID != topID
	case xcanon.ActActivate:
		for i := len(stack) - 2; i >= 0; i-- {
			if o := c.e.G.Obj(stack[i]); o != nil && o.Source == c.ctxSrc && state.StackKindOf(c.e.G, o) == state.StackKindActivated {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// triggerPlacementSource reports whether d is a target or mode choice made
// while a triggered ability is being put on the stack, and returns that
// trigger's source permanent (or 0 if source-less).
func (c *canonGame) triggerPlacementSource(d *decision.Decision) (state.ObjID, bool) {
	if c.e == nil || c.e.G == nil {
		return 0, false
	}
	if rules.TapePosed(c.e) || c.e.Suspended() {
		return 0, false
	}
	if d.Kind == decision.KTarget || d.Kind == decision.KModes {
		if d.Source != 0 {
			if o := c.e.G.Obj(d.Source); o != nil && o.Zone == state.ZStack && state.StackKindOf(c.e.G, o) == state.StackKindTriggered {
				return o.Source, true
			}
		}
	}
	if d.Kind == decision.KModes && d.ResumeKind == "modes" && len(c.e.G.Stack) > 0 {
		top := c.e.G.Obj(c.e.G.Stack[len(c.e.G.Stack)-1])
		if top != nil && state.StackKindOf(c.e.G, top) == state.StackKindTriggered {
			if (d.Source == 0 || d.Source == top.Source) && c.triggerTopAfterCtx(top.ID) {
				return top.Source, true
			}
		}
	}
	return 0, false
}

// isCastChoose reports whether a KChoose decision d belongs to the active
// cast or activation (c.ctxAct / c.ctxSrc) rather than an interrupting
// replacement, state-based, or non-cast choice. "divide" is CR 601.2d's
// division, which grain rule 5 puts in the cast's own order of choices.
func (c *canonGame) isCastChoose(d *decision.Decision) bool {
	if d.ResumeKind != "" || len(d.Options) == 0 {
		return false
	}
	if d.Source != 0 && d.Source != c.ctxSrc {
		return false
	}
	switch d.Options[0].Kind {
	case "x", "discard", "sacrifice", "exile", "tapcost", "type", "yes", "no", "divide":
		return true
	default:
		return false
	}
}

// purpose is the canonical purpose of decision d (grain rule 10):
// Pack(CAST/ACTIVATE, sourceRef, 0, 0, ownerFlag) while a cast or activation
// is in progress; Pack(ORDER, triggerSourceRef, 0, 0, ownerFlag) for target
// and mode choices while a triggered ability is put on the stack; 0 otherwise.
func (c *canonGame) purpose(d *decision.Decision) uint64 {
	if p := c.trigPosing(); p != nil { // gap G7: posed as placed (canon_trigplan.go)
		c.ctxAct, c.ctxSrc, c.ctxStackTop = 0, 0, 0
		if p.src == 0 {
			return 0
		}
		return xcanon.Pack(xcanon.ActOrder, c.ref(p.src), 0, 0, c.ownerFlags(p.src))
	}
	if c.e != nil && (rules.TapePosed(c.e) || c.e.Suspended()) {
		c.ctxAct, c.ctxSrc, c.ctxStackTop = 0, 0, 0
		return 0
	}
	if src, ok := c.triggerPlacementSource(d); ok {
		c.ctxAct, c.ctxSrc, c.ctxStackTop = 0, 0, 0
		if src == 0 {
			return 0
		}
		return xcanon.Pack(xcanon.ActOrder, c.ref(src), 0, 0, c.ownerFlags(src))
	}
	switch d.Kind {
	case decision.KCommanderZone, decision.KTriggerOptional:
		return 0
	case decision.KModes:
		if d.ResumeKind == "mana_unless" {
			return 0
		}
	case decision.KChoose:
		if len(d.Options) > 0 && d.Options[0].Kind == "keep" {
			c.ctxAct, c.ctxSrc, c.ctxStackTop = 0, 0, 0
			return 0
		}
		if !c.isCastChoose(d) {
			return 0
		}
	}
	if c.ctxAct == 0 || c.ctxSrc == 0 {
		return 0
	}
	return xcanon.Pack(c.ctxAct, c.ref(c.ctxSrc), 0, 0, c.ownerFlags(c.ctxSrc))
}

// pose poses the canonical decision whose options are cands, or elides it
// when it has one. It returns the chosen candidate, or false when the game
// stopped.
func (c *canonGame) pose(d *decision.Decision, kind uint8, purpose uint64, cands []cand) (cand, bool) {
	return c.poseDeclared(d, kind, purpose, cands, nil)
}

// poseDeclared poses a canonical decision with the picks already made in the
// current attack or block declaration.
func (c *canonGame) poseDeclared(d *decision.Decision, kind uint8, purpose uint64, cands []cand, declared []xcanon.Pick) (cand, bool) {
	if c.stopped {
		return cand{}, false
	}
	if len(cands) == 0 {
		c.stop(xcanon.ClassUnencodable, fmt.Sprintf("%s decision has no canonical option (%d gorge options)", d.Kind, len(d.Options)))
		return cand{}, false
	}
	c.shapeUnmask(cands)
	sort.Slice(cands, func(i, j int) bool { return cands[i].code < cands[j].code })
	for i := 1; i < len(cands); i++ {
		if cands[i].code == cands[i-1].code {
			c.stop(xcanon.ClassUnencodable, fmt.Sprintf("%s decision: two options share canonical action %016x", d.Kind, cands[i].code))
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
	var chosen uint16
	var viewHash uint64
	if c.heuristic {
		v := c.declaredView(d.Player, kind, declared)
		if v == nil || c.stopped {
			return cand{}, false
		}
		if c.sink.w != nil { // B and U never enter the perf-mode digest
			c.vbuf = v.AppendBytes(c.vbuf[:0])
			viewHash = xcanon.FNV1a64(c.vbuf)
		}
		chosen = xcanon.CanonHeuristic(v, c.optsBuf, kind, purpose, c.seed)
	} else {
		cx := c.ctx(d.Player)
		chosen = c.pol[d.Player].Pick(c.optsBuf, kind, purpose, &cx)
	}
	if c.ls != nil {
		chosen = c.ls.override(c.game, c.k, kind, purpose, c.optsBuf, chosen)
	}
	if int(chosen) >= len(cands) {
		c.stop(xcanon.ClassError, fmt.Sprintf("policy chose %d of %d options", chosen, len(cands)))
		return cand{}, false
	}
	if kind == xcanon.KindPriority {
		if c.heuristic && c.view.Projection.Priority == uint8(c.e.G.Priority) {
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
		Game: c.game, K: c.k, Seat: uint8(d.Player), Kind: kind, Purpose: purpose,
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

// declaredView builds the bot view of a declaration pick, reusing the view
// cached before the declaration's first pick (grain rule 7) and updating only
// its picks.
func (c *canonGame) declaredView(seat state.PlayerID, kind uint8, declared []xcanon.Pick) *xcanon.BotView {
	isDecl := kind == xcanon.KindAttack || kind == xcanon.KindBlock
	if !isDecl || !c.declCached {
		v := c.botView(seat, c.optsBuf, declared)
		if v != nil && isDecl {
			c.declCached = true
		}
		return v
	}
	c.view.Declared = append(c.view.Declared[:0], declared...)
	return &c.view
}

// submit answers gorge's pending decision.
func (c *canonGame) submit(d *decision.Decision, in decision.Intent) bool {
	if c.stopped {
		return false
	}
	if d.Kind == decision.KPriority {
		if c.ctxAct != 0 && c.e != nil && c.e.G != nil && len(c.e.G.Stack) > 0 {
			c.ctxStackTop = c.e.G.Stack[len(c.e.G.Stack)-1]
		} else {
			c.ctxStackTop = 0
		}
	}
	if err := c.e.Submit(in); err != nil {
		c.stop(xcanon.ClassUnencodable, fmt.Sprintf("gorge refused the %s answer: %v", d.Kind, err))
		return false
	}
	if !c.followQuiet() {
		c.native++
	}
	// Mint created refs at every decision point, the granularity dirac's own
	// refTracker.sync runs at (canon_state.go's syncCreated).
	c.deal.syncCreated()
	return true
}

// choose answers d with the given option indices.
func (c *canonGame) choose(d *decision.Decision, idx ...int) bool {
	if p := c.trigPosing(); p != nil { // a clone's ask: record (canon_trigplan.go)
		p.rec, p.recOK = append([]int(nil), idx...), true
		return true
	}
	return c.submit(d, decision.Intent{Seq: d.Seq, Player: d.Player, Choices: idx})
}

// internal answers the decisions no canonical decision names: the
// starting-player ask, the payment windows (the cast or ability cost is paid
// by gorge's auto-fill) and the colour asks of a mana ability being paid.
func (c *canonGame) internal(d *decision.Decision) bool {
	if c.resInternal(d) {
		return true
	}
	if c.followOn() && followIsWindow(d) {
		// A follower pays from the leader's script, never from auto-fill or
		// option 0 (canon_payfollow.go).
		c.followWindow(d)
		return true
	}
	switch {
	case d.Kind == decision.KStartingPlayer:
		pick := 0
		for i := range d.Options {
			if int(d.Options[i].Player) == int(c.deal.start.First) {
				pick = i
				break
			}
		}
		c.choose(d, pick)
		return true
	case d.ManaPayment != nil || d.PaymentFallback != nil:
		if c.payMin && announcedWindow(d) {
			return c.payMinWindow(d)
		}
		for i := range d.Options {
			if d.Options[i].Kind == decision.OptAutoFill {
				c.payBeginWindow(d)
				c.choose(d, i)
				return true
			}
		}
		c.stop(xcanon.ClassUnencodable, "payment window without an auto-fill option")
		return true
	case d.Kind == decision.KChoose && len(d.Options) > 0:
		allMana := true
		for i := range d.Options {
			if d.Options[i].Kind != "mana" {
				allMana = false
			}
		}
		if k := d.Options[0].Kind; allMana || k == "block_mana" || k == "attack_mana" {
			c.payBeginWindow(d)
			c.choose(d, 0)
			return true
		}
	}
	return false
}

// play plays one game to its end, a stop or a cap.
func (c *canonGame) play(pool *bench.SparePool) {
	cfg := c.deal.cfg
	var spare *rules.Spare
	if pool != nil {
		spare = pool.Get()
		cfg.Spare = spare
	}
	if !c.heuristic {
		// Needs gorge's rules.Config.CombatDivisionOrder (branch xe/r4-division-order).
		cfg.CombatDivisionOrder = c.divisionBefore
	}
	// CR 510.1c: the attacker's controller always divides; gorge's default cap
	// of 128 options would assign a larger division itself.
	cfg.MaxDivisionOptions = maxDivisionOptions
	c.e = c.newEngine(cfg)
	panicked := false
	func() {
		defer func() {
			if x := recover(); x != nil {
				panicked = true
				c.stop(xcanon.ClassPanic, xcanon.PanicDetail(uint32(c.e.G.Turn), x))
			}
		}()
		c.e.Advance()
		c.deal.g = c.e.G
		if err := c.deal.checkDealt(c.e.G); err != nil {
			c.stop(xcanon.ClassError, "start: "+err.Error())
			return
		}
		for !c.stopped && !c.e.G.Over {
			d := c.e.Pending()
			if d == nil || d.Kind != decision.KStartingPlayer {
				break
			}
			c.internal(d)
		}
		c.chance0 = c.e.RNGDraws()
		c.shuf.arm()
		if !c.stopped {
			c.emitSync()
		}
		c.loop()
	}()
	c.paySettle(nil)
	if c.followOn() {
		c.followSettle(nil)
	}
	g := c.e.G
	if !c.stopped && g.Over {
		c.emitGameOverSync()
	}
	winner := int8(-1)
	if g.Over && !g.Draw && !c.stopped {
		winner = int8(g.Winner)
	}
	c.line = xcanon.AppendEnd(c.line[:0], xcanon.EndRec{
		Game: c.game, Winner: winner, Turns: uint32(g.Turn),
		CanonicalDecisions: c.canon, NativeDecisions: c.native, Elided: c.elided,
	})
	c.emit()
	c.st.Games++
	c.st.Turns += int(g.Turn)
	c.st.CanonicalDecisions += int(c.canon)
	c.st.NativeDecisions += int(c.native)
	c.st.Elided += int(c.elided)
	if !panicked && pool != nil {
		pool.Put(spare, c.e)
	}
}

func (c *canonGame) loop() {
	for !c.stopped {
		g := c.e.G
		if g.Over {
			return
		}
		d := c.e.Pending()
		if d == nil {
			c.stop(xcanon.ClassError, "no pending decision in a live game")
			return
		}
		if g.Turn >= maxTurns {
			c.stop(xcanon.ClassStall, "turns")
			return
		}
		if c.native >= maxIntents {
			c.stop(xcanon.ClassStall, "intents")
			return
		}
		if why, stray := c.chanceStray(); !c.noted && stray {
			c.noted = true
			c.st.Chance++
			c.exception(xcanon.ClassChance, why)
		}
		c.paySettle(d)
		if c.followOn() {
			c.followSettle(d)
		}
		if c.stopped {
			return
		}
		if c.internal(d) {
			continue
		}
		c.handle(d)
	}
}

// runCanon plays the canonical start lines under the canonical policy and
// writes the trace. The result's trace_hash folds every game's rolling
// digest, in game order, into one FNV-1a 64: for each game, the eight
// little-endian bytes of its digest (xcanon.Rolling over its D, S and E
// lines) are hashed after the previous games'.
func runCanon(r *result, w workload, o canonRunOpts) error {
	r.Row = "canon"
	r.Pair = o.pair
	r.Policy = o.policy
	heuristic := o.policy == xcanon.CanonHeuristicName
	if heuristic && o.facts == nil {
		return fmt.Errorf("-policy %s needs -facts", xcanon.CanonHeuristicName)
	}
	mk := func() xcanon.CanonPolicy { return xcanon.NewCanonFixed() }
	if o.policy == "canon-random" {
		mk = func() xcanon.CanonPolicy { return xcanon.CanonRandom{} }
	}
	pod, err := w.podForCanon(o.pair)
	if err != nil {
		return err
	}
	// The follower's script is the leader trace read once, before the first
	// game (canon_payfollow.go).
	var script *payScript
	if o.payFollow != "" {
		if script, err = loadPayScript(o.payFollow); err != nil {
			return err
		}
	}
	n := len(o.start.games)
	if o.games >= 0 && o.games < n {
		n = o.games
	}
	deals := make([]*canonDeal, n)
	for g := 0; g < n; g++ {
		if deals[g], err = resolveDeal(w, pod, &o.start.games[g]); err != nil {
			return err
		}
	}
	lss, err := openLSScript(o.script, o.lslog)
	if err != nil {
		return err
	}
	defer lss.close()
	shufs, err := loadShuffleScript(o.script)
	if err != nil {
		return err
	}
	sink := &canonSink{}
	var out *os.File
	if o.trace != "" {
		if out, err = os.Create(o.trace); err != nil {
			return err
		}
		defer out.Close()
		sink.w = bufio.NewWriterSize(out, 1<<20)
		sum := sha256.Sum256(o.start.raw)
		commit := r.Commit
		if commit == "" {
			commit = "unknown"
		}
		hdr := xcanon.AppendHeader(nil, xcanon.Header{
			Engine: "gorge", Commit: commit, Policy: o.policy, View: xcanon.ViewMasked,
			Start: hex.EncodeToString(sum[:]), Seats: len(o.start.games[0].Seats),
			Pay: payHeader(o.pay, script != nil),
		})
		sink.w.Write(hdr)
		sink.w.WriteByte('\n')
	}
	var st canonStats
	fold := xcanon.FNV1aOffset
	t0, c0 := time.Now(), cpuNow()
	for g := 0; g < n; g++ {
		sg := deals[g].start
		c := &canonGame{
			deal: deals[g], game: sg.Game, seed: sg.Seed,
			facts: o.facts, heuristic: heuristic,
			sink: sink, verbose: o.verbose, st: &st, payTrace: o.pay,
			ls: lss, payMin: o.payMin,
		}
		c.shuf = shufs.game(sg.Game)
		if script != nil {
			c.follow = newPayFollow(script)
		}
		if !heuristic {
			c.pol = make([]xcanon.CanonPolicy, len(sg.Seats))
			for s := range c.pol {
				c.pol[s] = mk()
				c.pol[s].Reset(sg.Seed, uint8(s))
			}
		}
		sink.roll = xcanon.RollingInit
		c.play(&sparePool)
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], sink.roll)
		fold = xcanon.FNV1a64Update(fold, b[:])
	}
	el, cpu := time.Since(t0).Seconds(), cpuNow()-c0
	if cpu > 0 {
		fill(r, el, cpu, st.Games, st.Turns, st.CanonicalDecisions, st.Stalls)
	} else {
		r.Secs, r.CPU = el, cpu
		r.Games, r.Turns, r.Decisions, r.Stalls = st.Games, st.Turns, st.CanonicalDecisions, st.Stalls
	}
	r.TraceHash = fmt.Sprintf("%016x", fold)
	r.Detail = st
	if sink.w != nil {
		if err := sink.w.Flush(); err != nil {
			return err
		}
	}
	// XPAY5: the follower's offered-set differences go beside the trace, never
	// into it (they are report data, not a parity record). The file exists for
	// every follower run, empty when the two sides agreed.
	if o.payFollow != "" && o.trace != "" {
		if err := writeOfferDiffs(o.trace+".offer.tsv", sink.offerDiffs); err != nil {
			return err
		}
	}
	return nil
}

// writeOfferDiffs writes the follower's offered-set differences: a header line,
// then one row per window that differed (XPAY5).
func writeOfferDiffs(path string, lines []string) error {
	var b strings.Builder
	b.WriteString("#\tg\tk\tseat\tref-only-leader\tref-only-follower\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

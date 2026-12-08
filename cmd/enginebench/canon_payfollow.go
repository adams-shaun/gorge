// Following a leader's payments (-pay-follow): design §4.2 and §4.3, lane
// XPAY3b of the cross-engine parity program (D13).
//
// A leader run (-pay-trace, canon_pay.go) writes one M record per payment it
// made. A follower run reads those records once, sorts them by
// (game, k, seat, purpose, n) and answers every payment window from the row it
// finds, so two legal payments that differ stop being a difference (CR 601.2g,
// 601.2h, 605.3a). Gorge can only pay by hand through its own announce-then-pay
// path: the cast is begun with Intent.Announce and carries no payment witness,
// so the engine poses the CR 601.2g window after the cast's modes, targets and
// X, and that window offers one "mana" option per (source, ability, colour)
// which announcedActivate resolves exactly (engine/rules/announce_pay.go). The
// two window shapes a driver can meet without a plan -- the legacy "activate"
// window and the block/attack tax asks -- are answered by source ref the same
// way.
//
// Whatever the follower cannot follow is an X record of class follow: a real
// first difference (design §4.1). There is no greedy fallback, because a
// fallback would bring back exactly the payment noise this design removes.
// pay_policy_diff counts the casts where gorge's own first plan tapped a
// different source set than the leader: the old noise as a statistic of the
// run, never a difference.
//
// Reading the script happens once, before the first game. A window costs one
// binary search and no allocation unless it has to probe several fixed-yield
// abilities of one source, which resolves each on Engine.Clone() and reads the
// ManaAdd out of the clone's log (design §4.3 step 3).
package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// payManaTypes is the number of mana types a step or a pool counts, one count
// per type in WUBRGC order (CR 106.1), the M grammar's spelling.
const payManaTypes = 6

// followStep is one step of a leader's payment, in activation order: a mana
// step ("ref/WUBRGC") or a part of the cost the mana window does not pose.
type followStep struct {
	// ref is the source of a mana step, or the object a non-mana part moved.
	ref uint16
	// mana is what a mana step made, one count per type in WUBRGC order.
	mana [payManaTypes]int32
	// tag is empty for a mana step, else the part's tag: tap, exile, sac,
	// life or unknown.
	tag string
	// life is the life a "life" part paid.
	life int32
}

// parseFollowSteps decodes an M record's steps field (the grammar ParsePay
// already checked): a comma list of "ref/WUBRGC" mana steps and "~tag[:arg]"
// parts, or "-" for a payment that moved nothing named.
//
// A part the mana window does not pose (a convoke tap, a delve exile, a
// sacrifice, life for a Phyrexian pip) is kept in the list but skipped when
// the window takes its next step: gorge settles it through the cast's own
// canonical decisions or inside its payment, on both sides of the comparison.
func parseFollowSteps(s string) ([]followStep, error) {
	if s == "-" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	out := make([]followStep, 0, len(parts))
	for _, part := range parts {
		if rest, ok := strings.CutPrefix(part, "~"); ok {
			tag, arg, hasArg := strings.Cut(rest, ":")
			if !hasArg {
				if tag != "unknown" {
					return nil, fmt.Errorf("step %q has no argument", part)
				}
				// The bare "~unknown": a part of the payment the leader could
				// not name, and so a part this window cannot take.
				out = append(out, followStep{tag: tag})
				continue
			}
			step := followStep{tag: tag}
			if tag == "life" {
				n, err := strconv.ParseInt(arg, 10, 32)
				if err != nil {
					return nil, fmt.Errorf("step %q: %w", part, err)
				}
				step.life = int32(n)
			} else {
				r, err := strconv.ParseUint(arg, 16, 16)
				if err != nil {
					return nil, fmt.Errorf("step %q: %w", part, err)
				}
				step.ref = uint16(r)
			}
			out = append(out, step)
			continue
		}
		refText, counts, ok := strings.Cut(part, "/")
		if !ok {
			return nil, fmt.Errorf("step %q is not ref/counts", part)
		}
		r, err := strconv.ParseUint(refText, 16, 16)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", part, err)
		}
		step := followStep{ref: uint16(r)}
		for i := 0; i < payManaTypes && i < len(counts); i++ {
			n, err := strconv.ParseInt(counts[i:i+1], 16, 32)
			if err != nil {
				return nil, fmt.Errorf("step %q: %w", part, err)
			}
			step.mana[i] = int32(n)
		}
		out = append(out, step)
	}
	return out, nil
}

// budget is what the follower compares a step against: the mana one activation
// makes.
func (s followStep) budget() [payManaTypes]int32 { return s.mana }

// colour is the single colour a step makes, or 0 when it makes none or more
// than one: the ManaSymbol an announced-window option must carry.
func (s followStep) colour() byte {
	const symbols = "WUBRGC"
	col := byte(0)
	for i := 0; i < payManaTypes; i++ {
		if s.mana[i] == 0 {
			continue
		}
		if col != 0 {
			return 0
		}
		col = symbols[i]
	}
	return col
}

// payWindowKey is the window a payment belongs to: the leader groups its
// ordinals within (game, k), and the purpose names the cast or activation.
type payWindowKey struct {
	game uint32
	k    uint32
	seat uint8
	n    uint16
}

// payKey is the full search key of one M record, (game, k, seat, purpose, n).
type payKey struct {
	game    uint32
	k       uint32
	seat    uint8
	purpose uint64
	n       uint16
}

func lessPayKey(a, b payKey) bool {
	if a.game != b.game {
		return a.game < b.game
	}
	if a.k != b.k {
		return a.k < b.k
	}
	if a.seat != b.seat {
		return a.seat < b.seat
	}
	if a.purpose != b.purpose {
		return a.purpose < b.purpose
	}
	return a.n < b.n
}

// payFound is what a window lookup found.
type payFound int

const (
	// payFoundRow is the record of this window.
	payFoundRow payFound = iota
	// payFoundPurpose is a record for this (game, k, seat, n) whose purpose
	// names another cast or activation: the leader and the follower disagree
	// about which one opened the window (design §4.3 step 1).
	payFoundPurpose
	// payFoundNone is no record of this window at all.
	payFoundNone
)

// payScript is every M record of one leader trace, sorted by
// (game, k, seat, purpose, n), with a second index by (game, seat, purpose) for
// the cast a pay_policy_diff is counted on (its payment's k is not known yet at
// the priority answer).
type payScript struct {
	rows   []xcanon.PayRec
	byCast []int
}

// loadPayScript reads every M line of a leader trace. A trace with no M record
// is an empty script, and every payment then stops with no-script.
func loadPayScript(path string) (*payScript, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := &payScript{}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "M\t") {
			continue
		}
		rec, err := xcanon.ParsePay(line)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		s.rows = append(s.rows, rec)
	}
	s.sort()
	return s, nil
}

// sort orders the rows by (game, k, seat, purpose, n) and builds the
// (game, seat, purpose) index.
func (s *payScript) sort() {
	sort.SliceStable(s.rows, func(i, j int) bool {
		return lessPayKey(recKey(&s.rows[i]), recKey(&s.rows[j]))
	})
	s.byCast = make([]int, len(s.rows))
	for i := range s.byCast {
		s.byCast[i] = i
	}
	sort.SliceStable(s.byCast, func(i, j int) bool {
		a, b := &s.rows[s.byCast[i]], &s.rows[s.byCast[j]]
		if a.Game != b.Game {
			return a.Game < b.Game
		}
		if a.Seat != b.Seat {
			return a.Seat < b.Seat
		}
		return a.Purpose < b.Purpose
	})
}

func recKey(r *xcanon.PayRec) payKey {
	return payKey{game: r.Game, k: r.K, seat: r.Seat, purpose: r.Purpose, n: r.N}
}

// find looks a payment window up by its key. A row for the same
// (game, k, seat, n) under another purpose is reported as such, with the
// purpose the leader recorded.
func (s *payScript) find(key payKey) (*xcanon.PayRec, payFound, uint64) {
	lo := sort.Search(len(s.rows), func(i int) bool { return !lessPayKey(recKey(&s.rows[i]), key) })
	if lo < len(s.rows) && recKey(&s.rows[lo]) == key {
		return &s.rows[lo], payFoundRow, 0
	}
	window := payWindowKey{game: key.game, k: key.k, seat: key.seat}
	at := sort.Search(len(s.rows), func(i int) bool {
		r := &s.rows[i]
		w := payWindowKey{game: r.Game, k: r.K, seat: r.Seat}
		return !lessPayWindow(w, window)
	})
	for i := at; i < len(s.rows); i++ {
		r := &s.rows[i]
		if (payWindowKey{game: r.Game, k: r.K, seat: r.Seat}) != window {
			break
		}
		if r.N == key.n {
			return nil, payFoundPurpose, r.Purpose
		}
	}
	return nil, payFoundNone, 0
}

func lessPayWindow(a, b payWindowKey) bool {
	if a.game != b.game {
		return a.game < b.game
	}
	if a.k != b.k {
		return a.k < b.k
	}
	return a.seat < b.seat
}

// byPurpose finds the payment of the cast named by purpose in game and seat:
// the row a pay_policy_diff is counted against, looked up before the payment's
// k is known.
func (s *payScript) byPurpose(game uint32, seat uint8, purpose uint64) *xcanon.PayRec {
	lo := sort.Search(len(s.byCast), func(i int) bool {
		r := &s.rows[s.byCast[i]]
		if r.Game != game {
			return r.Game >= game
		}
		if r.Seat != seat {
			return r.Seat >= seat
		}
		return r.Purpose >= purpose
	})
	if lo >= len(s.byCast) {
		return nil
	}
	r := &s.rows[s.byCast[lo]]
	if r.Game != game || r.Seat != seat || r.Purpose != purpose {
		return nil
	}
	return r
}

// manaRefs is the ref of every mana step of a record, sorted: the source set a
// plan is compared against.
func manaRefs(rec *xcanon.PayRec) []uint16 {
	steps, err := parseFollowSteps(rec.Steps)
	if err != nil {
		return nil
	}
	refs := make([]uint16, 0, len(steps))
	for _, s := range steps {
		if s.tag == "" {
			refs = append(refs, s.ref)
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i] < refs[j] })
	return refs
}

// payFollow is one game's follower: the leader's script and the payment it is
// paying right now.
type payFollow struct {
	script *payScript
	// open is the payment the follower is in the middle of paying.
	open    bool
	row     *xcanon.PayRec
	steps   []followStep
	step    int // the next step to take
	last    followStep
	haveLst bool
	payer   state.PlayerID
	card    state.ObjID
	// quiet is set while a cast's own payment is being paid: the leader pays
	// it with one plan answer and the follower with one per source, so those
	// answers are not counted as native intents and the E records agree.
	quiet bool
	// verify is the step whose mana the log has not been read back for yet.
	verify bool
	at     int
	mana   [payManaTypes]int32
	// n is the ordinal of the next payment in k, and k the k it counts in.
	n  uint16
	nk uint32
}

// newPayFollow is a follower over script, with no payment open.
func newPayFollow(script *payScript) *payFollow { return &payFollow{script: script} }

// followOn reports whether this run follows a leader's payments.
func (c *canonGame) followOn() bool { return c.follow != nil }

// followStop ends the game with an X record of class follow (design §4.1).
func (c *canonGame) followStop(detail string) { c.stop(xcanon.ClassFollow, detail) }

// followIsWindow reports whether d is a payment window this follower answers:
// the announced CR 601.2g window and its colour ask, a plan's fallback window
// (which gorge asks with "activate" options, so its sources are taken by ref
// like any other), and the block and attack tax asks.
//
// The bare legacy "activate" window -- a cast no payment plan covers -- is not
// one, because the leader's driver stops on it unencodable, so there is no
// record to follow and a follower that answered it would report a difference
// the leader never made.
//
// A mana ability's "unless" ask (a KModes decision) is not one either: it is a
// canonical mode decision both runs answer with the same policy, and gorge pays
// that cost inside the answer, so there is no window to drive (see the lane's
// PR body).
func followIsWindow(d *decision.Decision) bool {
	if d.ManaPayment != nil || d.PaymentFallback != nil {
		return true
	}
	if d.Kind != decision.KChoose || len(d.Options) == 0 {
		return false
	}
	switch d.Options[0].Kind {
	case "mana", "block_mana", "attack_mana",
		decision.OptAutoFill, decision.OptUndoTap, decision.OptCancelCast:
		return true
	}
	return false
}

// followIsColourAsk reports whether d is the colour ask of a mana ability being
// paid inside a window: a KChoose made only of "mana" options, with no window
// readout. It is answered from the step in flight, never from the script,
// because the step is already being taken (design §4.3 step 3e).
func followIsColourAsk(d *decision.Decision) bool {
	if d.ManaPayment != nil || d.Kind != decision.KChoose || len(d.Options) == 0 {
		return false
	}
	for i := range d.Options {
		if d.Options[i].Kind != "mana" {
			return false
		}
	}
	return true
}

// followSettle closes the open payment at the first decision that is not its
// own window (or at the end of the game), then checks what the close of a
// payment owes: every scripted step was taken, and the pool is the leader's
// (design §4.3 steps 4).
func (c *canonGame) followSettle(d *decision.Decision) {
	f := c.follow
	if !f.open {
		return
	}
	if d != nil && c.followContinues(d) {
		return
	}
	if !c.followVerify() {
		return
	}
	if _, ok := f.nextMana(); ok {
		c.followClose()
		c.followStop("extra-step")
		return
	}
	got, want := c.payPool(f.payer), f.row.Pool
	c.followClose()
	if got == want {
		return
	}
	if followPoolTotal(got) != followPoolTotal(want) {
		c.followStop("pool")
		return
	}
	c.followStop("pool-mix")
}

// followContinues reports whether d belongs to the payment in progress rather
// than closing it: a window of the same seat, and -- when both name the spell
// being paid for -- of the same spell.
func (c *canonGame) followContinues(d *decision.Decision) bool {
	f := c.follow
	if !followIsWindow(d) || d.Player != f.payer {
		return false
	}
	if d.ManaPayment != nil && f.card != 0 && d.ManaPayment.Card != f.card {
		return false
	}
	return true
}

// followWindow answers one payment window from the script: the readout's cost
// on the first window of a payment, then one step per window, and the colour of
// the step in flight for a colour ask inside it.
func (c *canonGame) followWindow(d *decision.Decision) {
	f := c.follow
	if !f.open && !c.followOpen(d) {
		return
	}
	if followIsColourAsk(d) {
		c.followColour(d)
		return
	}
	if !c.followVerify() {
		return
	}
	step, ok := f.nextMana()
	if !ok {
		// The pool does not pay what the script's last step should have made.
		c.followStop("short")
		return
	}
	c.followTake(d, step)
}

// followOpen looks the window's record up and takes the window's ordinal. The
// three things it checks now are the three the close of the window would
// otherwise only discover late: the record exists, its purpose is this cast or
// activation, and the locked cost is the leader's (design §4.3 steps 1 and 2).
func (c *canonGame) followOpen(d *decision.Decision) bool {
	f := c.follow
	if f.nk != c.k {
		f.nk, f.n = c.k, 0
	}
	key := payKey{game: c.game, k: c.k, seat: uint8(d.Player), purpose: c.payPurpose(), n: f.n}
	rec, found, other := f.script.find(key)
	switch found {
	case payFoundPurpose:
		c.followStop(fmt.Sprintf("script-mismatch p%016x", other))
		return false
	case payFoundNone:
		c.followStop(fmt.Sprintf("no-script (game %d k %d seat %d, %d records read)",
			c.game, c.k, d.Player, len(f.script.rows)))
		return false
	}
	steps, err := parseFollowSteps(rec.Steps)
	if err != nil {
		c.followStop("script " + err.Error())
		return false
	}
	f.open, f.row, f.steps = true, rec, steps
	f.step, f.verify = 0, false
	f.payer = d.Player
	f.quiet = xcanon.Unpack(c.payPurpose()).Act == xcanon.ActCast
	f.card = 0
	if d.ManaPayment != nil {
		f.card = d.ManaPayment.Card
		if got, want := payCost(d.ManaPayment.Cost), rec.Cost; got != want {
			f.open = false
			c.followStop("cost " + got + " vs " + want)
			return false
		}
	}
	f.n++
	c.followOfferDiff(d, rec)
	return true
}

// nextMana is the next step the window takes, skipping the parts of the cost
// the mana window does not pose. ok is false when the scripted mana is used up.
func (f *payFollow) nextMana() (followStep, bool) {
	for f.step < len(f.steps) {
		s := f.steps[f.step]
		if s.tag == "" {
			return s, true
		}
		f.step++
	}
	return followStep{}, false
}

// followVerify reads the step in flight back out of the log: the mana the
// window's answer made must be the mana the leader's step made. Gorge records
// its own payments the same way (canon_pay.go), so a step that cannot be read
// back is a wrong payment, not a wrong record.
func (c *canonGame) followVerify() bool {
	f := c.follow
	if !f.verify {
		return true
	}
	f.verify = false
	if c.e == nil || c.e.L == nil {
		return true
	}
	var got [payManaTypes]int32
	for i := f.at; i < len(c.e.L.Events); i++ {
		e := &c.e.L.Events[i]
		if e.Kind != events.ManaAdd || int(e.Player) != int(f.payer) || e.Amount <= 0 {
			continue
		}
		got[payManaSlot(e.Counter)] += e.Amount
	}
	if got != f.mana {
		c.followStop(fmt.Sprintf("wrong-mana %04x", f.last.ref))
		return false
	}
	return true
}

// followColour answers the colour ask of the mana ability in flight with the
// step's colour (design §4.3 step 3e). Such an ask appears before the ability
// adds its mana, so it never consumes a step and never starts the verify.
func (c *canonGame) followColour(d *decision.Decision) {
	f := c.follow
	if !f.haveLst {
		c.followStop("wrong-mana 0000")
		return
	}
	col := f.last.colour()
	if col == 0 || d.Min > 1 {
		c.followStop(fmt.Sprintf("wrong-mana %04x", f.last.ref))
		return
	}
	for i := range d.Options {
		if sym := d.Options[i].ManaSymbol; len(sym) == 1 && sym[0] == col {
			c.payBeginWindow(d)
			c.choose(d, i)
			return
		}
	}
	c.followStop(fmt.Sprintf("wrong-mana %04x", f.last.ref))
}

// followManaKind reports whether an option kind activates a mana source.
func followManaKind(kind string) bool {
	switch kind {
	case "mana", "activate", "block_mana", "attack_mana":
		return true
	}
	return false
}

// followTake takes one scripted step: the offered option of that source which
// makes the step's mana, in the order the leader activated (design §4.3
// step 3).
func (c *canonGame) followTake(d *decision.Decision, s followStep) {
	col := s.colour()
	var offered, cands []int
	for i := range d.Options {
		o := &d.Options[i]
		if o.Obj == 0 || !followManaKind(o.Kind) || c.ref(o.Obj) != s.ref {
			continue
		}
		offered = append(offered, i)
		// An announced-window option names the colour it makes; an option of
		// another colour cannot be this step. No symbol at all is a source
		// whose yield is only known once it runs.
		sym := o.ManaSymbol
		if len(sym) == 0 || (col != 0 && len(sym) == 1 && sym[0] == col) {
			cands = append(cands, i)
		}
	}
	if c.stopped {
		return
	}
	if len(offered) == 0 {
		c.followStop(fmt.Sprintf("not-offered %04x", s.ref))
		return
	}
	if len(cands) == 0 {
		c.followStop(fmt.Sprintf("wrong-mana %04x", s.ref))
		return
	}
	pick := cands[0]
	if len(cands) > 1 {
		pick = -1
		for _, i := range cands {
			if c.followProbe(d, i, s) {
				pick = i
				break
			}
		}
		if pick < 0 {
			c.followStop(fmt.Sprintf("wrong-mana %04x", s.ref))
			return
		}
	}
	c.payBeginWindow(d)
	c.followArm(s)
	c.choose(d, pick)
}

// followArm records the step the answer is about to take: the verify reads its
// mana back out of the log once the ability has run.
func (c *canonGame) followArm(s followStep) {
	f := c.follow
	f.last, f.haveLst = s, true
	f.mana = s.budget()
	f.step++
	f.verify = true
	f.at = 0
	if c.e != nil && c.e.L != nil {
		f.at = len(c.e.L.Events)
	}
}

// followProbe reports whether answering option i would make the step's mana,
// by answering it on a clone and reading the ManaAdd the clone's log gains
// (design §4.3 step 3). It never touches the game being played.
func (c *canonGame) followProbe(d *decision.Decision, i int, s followStep) bool {
	if c.e == nil || c.e.L == nil {
		return false
	}
	clone := c.e.Clone()
	if clone == nil || clone.L == nil {
		return false
	}
	at := len(clone.L.Events)
	if err := clone.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}); err != nil {
		return false
	}
	var got [payManaTypes]int32
	for j := at; j < len(clone.L.Events); j++ {
		e := &clone.L.Events[j]
		if e.Kind != events.ManaAdd || int(e.Player) != int(d.Player) || e.Amount <= 0 {
			continue
		}
		got[payManaSlot(e.Counter)] += e.Amount
	}
	return got == s.budget()
}

// followQuiet reports whether the answer about to be submitted is one step of a
// followed cast's own payment: the leader paid that cast with one intent and the
// follower with one per source, and the E record's native-intent count must see
// the same payment on both sides.
func (c *canonGame) followQuiet() bool {
	return c.follow != nil && c.follow.open && c.follow.quiet
}

// followClose ends the payment in progress.
func (c *canonGame) followClose() {
	f := c.follow
	f.open, f.row, f.steps = false, nil, nil
	f.step, f.haveLst, f.verify, f.quiet = 0, false, false, false
}

// followPoolTotal sums every count of a pool field, both groups: the totals a
// pool and a pool-mix differ on (design §4.3 step 4).
func followPoolTotal(s string) int {
	total := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			total += int(c - '0')
		case c >= 'a' && c <= 'f':
			total += int(c-'a') + 10
		}
	}
	return total
}

// followPlanDiff counts pay_policy_diff when the payment action's own first
// plan taps a different set of sources than the leader's payment of the same
// cast: the old payment noise, as a statistic of the run and never a difference
// (design §4.3 step 5).
func (c *canonGame) followPlanDiff(seat state.PlayerID, pa *decision.PaymentAction) {
	purpose := xcanon.Pack(xcanon.ActCast, c.ref(pa.Cast.Object), 0, 0, c.ownerFlags(pa.Cast.Object))
	var own []uint16
	if len(pa.Plans) > 0 {
		own = make([]uint16, 0, len(pa.Plans[0].Activations))
		for i := range pa.Plans[0].Activations {
			own = append(own, c.ref(pa.Plans[0].Activations[i].Source))
		}
	}
	sort.Slice(own, func(i, j int) bool { return own[i] < own[j] })
	rec := c.follow.script.byPurpose(c.game, uint8(seat), purpose)
	if rec == nil {
		if len(own) != 0 {
			c.st.PayPolicyDiff++
		}
		return
	}
	want := manaRefs(rec)
	same := len(own) == len(want)
	for i := 0; same && i < len(own); i++ {
		same = own[i] == want[i]
	}
	if !same {
		c.st.PayPolicyDiff++
	}
}

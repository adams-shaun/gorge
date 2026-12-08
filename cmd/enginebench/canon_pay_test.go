// Tests for the -pay-trace payment recorder (canon_pay.go): a planned cast's
// payment read back out of the event log, an activation's payment recorded the
// same way, and a run without the flag writing byte-identical bytes.
//
// The fixtures are hand-built cards and a scripted start (no card corpus
// needed), so the two payments a test asserts on are a fixed, tiny game: seat 0
// opens with two untapped lands on the battlefield and one two-pip sorcery in
// hand, and a {U} activated ability is the only other thing to pay for.
package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

const (
	// payIsle is one blue mana from a tap.
	payIsle = "Name:Test Isle\nTypes:Basic Land Island\nA:AB$ Mana | Cost$ T | Produced$ U | SpellDescription$ Blue mana.\nOracle:x\n"
	// payWidget costs {U}{U}, so paying it is two separate land activations:
	// the smallest payment two steps can be.
	payWidget = "Name:Test Widget\nManaCost:U U\nTypes:Sorcery\nOracle:x\n"
	// payEngine is a permanent whose activation costs {U}: the payment an
	// activation makes, which gorge settles inside the answer that activates
	// it (an activation never poses the announced mana window -- that window
	// belongs to a cast).
	payEngine = "Name:Test Engine\nManaCost:1\nTypes:Artifact\nA:AB$ GainLife | Cost$ U | LifeAmount$ 1 | SpellDescription$ Gain 1 life.\nOracle:x\n"
)

// payTestCard parses one hand-written card.
func payTestCard(t *testing.T, src string) *cards.Card {
	t.Helper()
	c, diags := cards.ParseBytes("pay.txt", []byte(src))
	if len(diags) != 0 {
		t.Fatalf("card diagnostics: %v", diags)
	}
	c.Link()
	for _, f := range c.Faces {
		f.ApplyIntrinsics()
	}
	return c
}

// payTestDeal is one scripted two-seat game: seat 0's deck is the fixture, and
// the deal names which of its cards open in hand and on the battlefield.
type payTestDeal struct {
	c     *canonGame
	start *xcanon.StartGame
	buf   *bytes.Buffer
	// onDeal runs once the engine has dealt, before the first decision: a
	// follower test mints refs for a seat the fixture leaves to the engine's
	// own deal, so its payments can be followed too.
	onDeal func()
}

// payTestGame builds the deal and the canonical game over it. Seat 1's deck is
// the same list and its position is the default one, so it has nothing to do.
func payTestGame(t *testing.T, deck []*cards.Card, hand, battlefield []int, payTrace bool) *payTestDeal {
	t.Helper()
	const seats = 2
	taken := make([]bool, len(deck))
	for _, i := range append(append([]int{}, hand...), battlefield...) {
		if i < 0 || i >= len(deck) || taken[i] {
			t.Fatalf("fixture card %d is out of range or dealt twice", i)
		}
		taken[i] = true
	}
	// Every other card is the library, below the battlefield cards (which are
	// placed on the battlefield even though their deal position is a library
	// one: a scripted start places a card once, best zone first).
	library := append([]int{}, battlefield...)
	for i := range deck {
		if !taken[i] {
			library = append(library, i)
		}
	}
	life := int32(20)
	cfg := rules.Config{
		Seed: rules.SeedForStarter(1, seats, 0), Names: []string{"a", "b"},
		Decks:        [][]*cards.Card{deck, deck},
		StartingLife: 20, Mulligans: 0,
		Start: &rules.StartSpec{Seats: []rules.StartSeat{
			{Hand: hand, Battlefield: battlefield, Library: library, Life: &life},
			{Life: &life},
		}},
	}
	sg := &xcanon.StartGame{Schema: 1, Game: 0, Seed: 1, First: 0, Life: 20,
		Seats: []xcanon.StartSeat{{Deck: "a.json"}, {Deck: "b.json"}}}
	for _, v := range hand {
		sg.Seats[0].Hand = append(sg.Seats[0].Hand, uint16(v))
	}
	for _, v := range library {
		sg.Seats[0].Library = append(sg.Seats[0].Library, uint16(v))
	}
	n := seats * len(deck)
	d := &canonDeal{cfg: cfg, start: sg, firstObj: make([]state.ObjID, seats), nDealt: n}
	d.firstObj[0] = 1
	d.firstObj[1] = state.ObjID(len(deck) + 1)
	d.dealt = make([]uint16, n)
	for p := range sg.Seats {
		for pos, idx := range sg.Seats[p].Cards() {
			d.dealt[int(d.firstObj[p])-1+int(idx)] = xcanon.DealtRef(uint8(p), uint8(pos))
		}
	}
	buf := &bytes.Buffer{}
	c := &canonGame{deal: d, game: 0, seed: 1, st: &canonStats{}, payTrace: payTrace,
		sink: &canonSink{w: bufio.NewWriter(buf)}}
	c.pol = make([]xcanon.CanonPolicy, seats)
	for s := range c.pol {
		c.pol[s] = xcanon.NewCanonFixed()
		c.pol[s].Reset(sg.Seed, uint8(s))
	}
	return &payTestDeal{c: c, start: sg, buf: buf}
}

// ref is card index's canonical ref: its position in the seat's deal.
func (d *payTestDeal) ref(t *testing.T, seat, card int) uint16 {
	t.Helper()
	for pos, idx := range d.start.Seats[seat].Cards() {
		if int(idx) == card {
			return xcanon.DealtRef(uint8(seat), uint8(pos))
		}
	}
	t.Fatalf("card %d of seat %d is not dealt", card, seat)
	return 0
}

// play runs the game to its end through the same hooks loop() and play() call,
// so a test can also see the payment plans the driver was offered -- the
// witness the first record is compared against. It returns the trace lines and
// the first offered plan (nil when the game offered none).
func (d *payTestDeal) play(t *testing.T) (lines []string, plan *decision.PaymentPlan) {
	t.Helper()
	c := d.c
	c.e = rules.New(c.deal.cfg)
	c.e.Advance()
	c.deal.g = c.e.G
	if err := c.deal.checkDealt(c.e.G); err != nil {
		t.Fatalf("deal: %v", err)
	}
	if d.onDeal != nil {
		d.onDeal()
	}
	c.emitSync()
	for !c.stopped && !c.e.G.Over {
		pending := c.e.Pending()
		if pending == nil {
			t.Fatal("no pending decision in a live game")
		}
		if plan == nil && pending.Kind == decision.KPriority {
			// The plan extension is lazy: the driver builds it off the ask
			// (canon_decide.go's priority), so the test must ask too.
			c.e.EnsurePaymentActions()
			for i := range pending.PaymentActions {
				if len(pending.PaymentActions[i].Plans) > 0 {
					p := decision.ClonePaymentPlan(pending.PaymentActions[i].Plans[0])
					plan = &p
					break
				}
			}
		}
		c.paySettle(pending)
		if c.followOn() {
			c.followSettle(pending)
		}
		if c.stopped {
			break
		}
		if c.internal(pending) {
			continue
		}
		c.handle(pending)
	}
	if c.followOn() {
		c.followSettle(nil)
	}
	return d.traceLines(t), plan
}

// traceLines flushes the trace sink and splits it into lines (header first,
// though a hand-driven game writes none).
func (d *payTestDeal) traceLines(t *testing.T) []string {
	t.Helper()
	if err := d.c.sink.w.Flush(); err != nil {
		t.Fatal(err)
	}
	return strings.Split(d.buf.String(), "\n")
}

// payRecords returns the M records of a trace, parsed.
func payRecords(t *testing.T, lines []string) []xcanon.PayRec {
	t.Helper()
	var out []xcanon.PayRec
	for _, line := range lines {
		if !strings.HasPrefix(line, "M\t") {
			continue
		}
		rec, err := xcanon.ParsePay(line)
		if err != nil {
			t.Fatalf("ParsePay(%q): %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

// payAmount is the M grammar's "WUBRGC" spelling of a mana vector.
func payAmount(m decision.ManaAmount) string {
	var b strings.Builder
	for i := 0; i < 6; i++ {
		b.WriteByte("0123456789abcdef"[m[i]&0xF])
	}
	return b.String()
}

// TestPlannedCastWritesOneMRecordFromTheLog is the red test of the lane: a
// planned two-pip cast under -pay-trace writes one M record whose steps are the
// two lands the log shows gorge tapping (each one {U}), whose cost is the plan's
// locked cost and whose pool is the plan's PoolAfter.
func TestPlannedCastWritesOneMRecordFromTheLog(t *testing.T) {
	isle, widget := payTestCard(t, payIsle), payTestCard(t, payWidget)
	deck := make([]*cards.Card, 40)
	deck[0] = widget
	for i := 1; i < len(deck); i++ {
		deck[i] = isle
	}
	d := payTestGame(t, deck, []int{0, 4, 5, 6, 7, 8, 9}, []int{2, 3}, true)
	lines, plan := d.play(t)
	if plan == nil {
		t.Fatalf("[expect] the driver is offered a payment plan for the two-pip cast, got none:\n%s",
			strings.Join(lines, "\n"))
	}
	recs := payRecords(t, lines)
	if len(recs) == 0 {
		t.Fatalf("[expect] one M record for the planned cast, got none:\n%s", strings.Join(lines, "\n"))
	}
	rec := recs[0]
	if u := xcanon.Unpack(rec.Purpose); u.Act != xcanon.ActCast {
		t.Fatalf("[expect] the first record to be a cast, got purpose %016x (%+v)", rec.Purpose, u)
	}
	if got, want := rec.Cost, payCost(plan.Cost); got != want {
		t.Fatalf("[expect] cost %q (the plan's locked cost), got %q", want, got)
	}
	if got, want := rec.Pool, payAmount(plan.PoolAfter); got != want {
		t.Fatalf("[expect] pool %q (the plan's PoolAfter), got %q", want, got)
	}
	// The steps are the two lands seat 0 opens with, in activation order, each
	// making one blue mana.
	want := map[uint16]bool{d.ref(t, 0, 2): true, d.ref(t, 0, 3): true}
	steps := strings.Split(rec.Steps, ",")
	if len(steps) != 2 {
		t.Fatalf("[expect] two steps (one per land), got %q", rec.Steps)
	}
	for _, step := range steps {
		ref, counts, ok := strings.Cut(step, "/")
		if !ok || len(ref) != 4 || counts != "010000" {
			t.Fatalf("[expect] a step ref/010000 for {U}, got %q", step)
		}
		r := uint16(0)
		for i := 0; i < 4; i++ {
			r = r<<4 | uint16(strings.IndexByte("0123456789abcdef", ref[i]))
		}
		if !want[r] {
			t.Fatalf("[expect] step %q to be one of the two untapped lands, got neither", step)
		}
		delete(want, r)
	}
	if len(want) != 0 {
		t.Fatalf("[expect] both lands tapped, %d missing", len(want))
	}
	if c := d.c.st; c.PayUnknown != 0 {
		t.Fatalf("[expect] no ~unknown step in a plain two-land payment, got %d", c.PayUnknown)
	}
}

// TestActivationPaymentIsRecordedTheSameWay checks that an activated ability's
// payment is recorded by the same log walk: gorge pays an activation inside the
// answer that activates it, so the record carries the activation's purpose, the
// source's step and the cost the engine locked.
func TestActivationPaymentIsRecordedTheSameWay(t *testing.T) {
	isle, engine := payTestCard(t, payIsle), payTestCard(t, payEngine)
	deck := make([]*cards.Card, 40)
	deck[0] = engine
	for i := 1; i < len(deck); i++ {
		deck[i] = isle
	}
	d := payTestGame(t, deck, []int{4, 5, 6, 7, 8, 9, 10}, []int{2, 0}, true)
	lines, _ := d.play(t)
	recs := payRecords(t, lines)
	if len(recs) == 0 {
		t.Fatalf("[expect] the activation's payment recorded, got no M record:\n%s", strings.Join(lines, "\n"))
	}
	rec := recs[0]
	u := xcanon.Unpack(rec.Purpose)
	if u.Act != xcanon.ActActivate {
		t.Fatalf("[expect] an activation, got purpose %016x (%+v)", rec.Purpose, u)
	}
	if want := d.ref(t, 0, 0); u.A != want {
		t.Fatalf("[expect] purpose to name the activated permanent (ref %04x), got %04x", want, u.A)
	}
	if rec.Cost == "" || rec.Cost == "00/000000" {
		t.Fatalf("[expect] the activation's {U} cost, got %q", rec.Cost)
	}
	if d.c.st.PayUnknown != 0 {
		t.Fatalf("[expect] no ~unknown step, got %d of %d records", d.c.st.PayUnknown, d.c.st.PayRecords)
	}
}

// payCorpusTrace plays one corpus game under -pay-trace on or off and returns
// its trace lines.
func payCorpusTrace(t *testing.T, w workload, start *canonStartFile, pay bool) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pay.trace")
	var r result
	if err := runCanon(&r, w, canonRunOpts{
		pair: "fdc-common", policy: "canon-fixed", start: start,
		games: 1, trace: path, pay: pay,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

// TestNoMRecordWithoutTheFlag checks that -pay-trace is invisible unless asked
// for: the same game under both flags differs only in the header's pay key and
// the M records, and every record is one the grammar accepts.
func TestNoMRecordWithoutTheFlag(t *testing.T) {
	w, pod := canonTestPod(t)
	startPath := filepath.Join(t.TempDir(), "start.jsonl")
	writeCanonStarts(t, startPath, canonTestStarts(pod, 1))
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	plain := payCorpusTrace(t, w, sf.canon, false)
	paying := payCorpusTrace(t, w, sf.canon, true)
	if !strings.Contains(plain[0], " seats=") || strings.Contains(plain[0], " pay=") {
		t.Fatalf("a run without -pay-trace must write no pay key: %q", plain[0])
	}
	if !strings.HasSuffix(paying[0], " pay=lead") {
		t.Fatalf("[expect] the header of a lead run to end pay=lead: %q", paying[0])
	}
	var kept []string
	records := 0
	for _, line := range paying[1:] {
		if strings.HasPrefix(line, "M\t") {
			if _, err := xcanon.ParsePay(line); err != nil {
				t.Fatalf("[expect] every record to parse, %q: %v", line, err)
			}
			records++
			continue
		}
		kept = append(kept, line)
	}
	if records == 0 {
		t.Fatal("[expect] a corpus game to pay for something, got no M record")
	}
	want := strings.Join(plain[1:], "\n")
	if got := strings.Join(kept, "\n"); got != want {
		t.Fatalf("[expect] recording to change nothing but the added M records, the traces differ")
	}
}

// TestTaxWindowRecordsTheAmountItAsked checks a tax window's record: an attack
// or block tax belongs to no cast, so its purpose is 0, and its cost is the
// amount the window asked -- a generic one, since every "pay {N} or else" tax
// is charged in generic mana. The fixture is the first corpus game, whose seat 0
// pays an attack tax of {2} per attacker with one land per unit.
func TestTaxWindowRecordsTheAmountItAsked(t *testing.T) {
	w, pod := canonTestPod(t)
	startPath := filepath.Join(t.TempDir(), "start.jsonl")
	writeCanonStarts(t, startPath, canonTestStarts(pod, 1))
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := payCorpusTrace(t, w, sf.canon, true)
	taxes := 0
	for _, rec := range payRecords(t, lines) {
		if rec.Purpose != 0 {
			continue
		}
		taxes++
		generic, mana, ok := strings.Cut(rec.Cost, "/")
		if !ok || len(generic) != 2 || mana != "000000" {
			t.Fatalf("[expect] a tax record's cost to be generic only (gg/000000), got %q", rec.Cost)
		}
		if generic == "00" {
			t.Fatalf("[expect] the tax window's amount asked, got no generic units in %q", rec.Cost)
		}
		// The tax is {2} per attacker, so a window with two attackers asks {4}:
		// the amount is a multiple of two, and one land pays each unit.
		amount, err := strconv.ParseUint(generic, 16, 8)
		if err != nil || amount%2 != 0 {
			t.Fatalf("[expect] a multiple of the {2} the window asked, got %q", rec.Cost)
		}
		if strings.Contains(rec.Steps, "~unknown") {
			t.Fatalf("[expect] the two lands that paid, got %q", rec.Steps)
		}
		if n := len(strings.Split(rec.Steps, ",")); uint64(n) != amount {
			t.Fatalf("[expect] %d mana steps for {%d}, got %d in %q", amount, amount, n, rec.Steps)
		}
	}
	if taxes == 0 {
		t.Fatalf("[expect] the fixture game to pay an attack tax, got no purpose-0 record")
	}
}

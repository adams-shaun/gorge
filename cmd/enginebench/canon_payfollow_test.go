// Tests for the follower (-pay-follow, canon_payfollow.go): the leader's
// recorded sources are the ones gorge taps, a source the window does not offer
// stops the run instead of paying something else, a flexible source makes the
// leader's colour, and a follower of gorge's own trace reproduces it byte for
// byte.
//
// The fixtures are hand-built cards and a scripted start (no card corpus
// needed), except the last test, which plays the corpus pod the canonical row
// uses when a card corpus is present.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// payDual is a land that makes blue or red: the announced window offers one
// option per colour (its ManaSymbol), which is the choice a follower has to
// make from the leader's step alone.
const payDual = "Name:Test Lake\nTypes:Land\nA:AB$ Mana | Cost$ T | Produced$ Combo U R | SpellDescription$ Blue or red mana.\nOracle:x\n"

// payPebble costs {1}, which one two-colour land pays in either colour: the
// colour is the leader's to choose and the follower's to repeat.
const payPebble = "Name:Test Pebble\nManaCost:1\nTypes:Sorcery\nOracle:x\n"

// newTestPayScript is a follower script over recs, sorted the way a loaded
// leader trace is.
func newTestPayScript(recs ...xcanon.PayRec) *payScript {
	s := &payScript{rows: recs}
	s.sort()
	return s
}

// payFollowGame is the follower game over a fixture, driven by script: seat 0's
// cards are scripted and seat 1's own deal gets refs, so both seats' payments
// can be followed.
func payFollowGame(t *testing.T, deck []*cards.Card, hand, battlefield []int, script *payScript) *payTestDeal {
	t.Helper()
	d := payTestGame(t, deck, hand, battlefield, true)
	d.onDeal = func() { payDealSeatOne(t, d) }
	d.c.follow = newPayFollow(script)
	return d
}

// payDealSeatOne mints the dealt refs of a seat payTestGame leaves to the
// engine's own deal (it scripts seat 0 only), so that seat's payments are
// recorded and followed like any other. The leader and the follower mint them
// from the same zones in the same order, so both runs agree on every ref.
func payDealSeatOne(t *testing.T, d *payTestDeal) {
	t.Helper()
	g := d.c.e.G
	pos := 0
	for _, zone := range []state.Zone{state.ZHand, state.ZLibrary} {
		for _, id := range g.Zone(zone, 1) {
			if int(id) < 1 || int(id) > len(d.c.deal.dealt) {
				t.Fatalf("seat 1's object %d is outside the deal", id)
			}
			d.c.deal.dealt[int(id)-1] = xcanon.DealtRef(1, uint8(pos))
			pos++
		}
	}
}

// payIsleDeck is the standard fixture deck: card 0 is the spell, every other
// card is an Island.
func payIsleDeck(t *testing.T, spell *cards.Card, land string) []*cards.Card {
	t.Helper()
	isle := payTestCard(t, land)
	deck := make([]*cards.Card, 40)
	deck[0] = spell
	for i := 1; i < len(deck); i++ {
		deck[i] = isle
	}
	return deck
}

// stepRefs is the source of every mana step of an M record's steps field.
func stepRefs(t *testing.T, steps string) []uint16 {
	t.Helper()
	parsed, err := parseFollowSteps(steps)
	if err != nil {
		t.Fatalf("steps %q: %v", steps, err)
	}
	var refs []uint16
	for _, s := range parsed {
		if s.tag == "" {
			refs = append(refs, s.ref)
		}
	}
	return refs
}

// tappedOnce reports whether the log holds a Tap of the object of a battlefield
// card. The object itself says nothing once the game is over (its zone is
// ceased), and a tap is exactly what the payment recorded.
func tappedOnce(t *testing.T, d *payTestDeal, card int) bool {
	t.Helper()
	if d.c.e == nil || d.c.e.L == nil {
		t.Fatalf("card %d: no event log", card)
	}
	id := d.c.deal.firstObj[0] + state.ObjID(card)
	for i := range d.c.e.L.Events {
		if e := &d.c.e.L.Events[i]; e.Kind == events.Tap && e.Obj == id {
			return true
		}
	}
	return false
}

// onlyRecord is the single M record of a trace.
func onlyRecord(t *testing.T, lines []string) xcanon.PayRec {
	t.Helper()
	recs := payRecords(t, lines)
	if len(recs) != 1 {
		t.Fatalf("[expect] one recorded payment, got %d:\n%s", len(recs), strings.Join(lines, "\n"))
	}
	return recs[0]
}

// seatRecord is the first M record of a seat: the payment this test rewrites.
func seatRecord(t *testing.T, lines []string, seat uint8) xcanon.PayRec {
	t.Helper()
	for _, rec := range payRecords(t, lines) {
		if rec.Seat == seat {
			return rec
		}
	}
	t.Fatalf("[expect] a recorded payment by seat %d:\n%s", seat, strings.Join(lines, "\n"))
	return xcanon.PayRec{}
}

// noFollowStop fails the test when the run wrote an X record or counted a
// follow stop: a follower that could not take a step must never look like a
// pass.
func noFollowStop(t *testing.T, d *payTestDeal, lines []string) {
	t.Helper()
	for _, line := range lines {
		if strings.HasPrefix(line, "X\t") {
			t.Fatalf("[expect] no X record, got %q", line)
		}
	}
	if n := d.c.st.Follow; n != 0 {
		t.Fatalf("[expect] no follow stop, got %d (%v)", n, d.c.st.StopDetails)
	}
}

// TestFollowerPaysTheScriptedSourcesThroughTheAnnouncedWindow is the lane's
// test: the driver cannot submit a plan gorge did not offer, so it begins the
// cast with Intent.Announce and pays the CR 601.2g window from the leader's
// record. Three untapped lands, a two-pip spell: gorge's own plan taps the two
// lowest refs, and the record names the last two.
func TestFollowerPaysTheScriptedSourcesThroughTheAnnouncedWindow(t *testing.T) {
	widget := payTestCard(t, payWidget)
	deck := payIsleDeck(t, widget, payIsle)
	hand, battlefield := []int{0, 5, 6, 7, 8, 9, 10}, []int{1, 2, 3}
	lead := payTestGame(t, deck, hand, battlefield, true)
	lead.onDeal = func() { payDealSeatOne(t, lead) }
	leadLines, plan := lead.play(t)
	if plan == nil {
		t.Fatalf("[expect] the leader to be offered a plan for the two-pip cast:\n%s", strings.Join(leadLines, "\n"))
	}
	own := stepRefs(t, seatRecord(t, leadLines, 0).Steps)
	if len(own) != 2 {
		t.Fatalf("[expect] the leader's own payment to be two lands, got %v", own)
	}
	// The script: the middle and the last land, in that order, one blue each.
	scripted := []uint16{lead.ref(t, 0, 2), lead.ref(t, 0, 3)}
	if sameRefs(own, scripted) {
		t.Fatalf("[expect] the script to name another source set than the leader's own plan, got the same")
	}
	steps := payStepColour(scripted[0], 'U') + "," + payStepColour(scripted[1], 'U')
	recs := payRecords(t, leadLines)
	for i := range recs {
		if recs[i].Seat == 0 {
			recs[i].Steps = steps
		}
	}

	d := payFollowGame(t, deck, hand, battlefield, newTestPayScript(recs...))
	lines, _ := d.play(t)
	noFollowStop(t, d, lines)
	// Exactly the scripted lands were tapped, and the leader's own first
	// source was left alone.
	if !tappedOnce(t, d, 2) || !tappedOnce(t, d, 3) {
		t.Fatalf("[expect] the scripted lands (cards 2 and 3) tapped, got card2=%v card3=%v",
			tappedOnce(t, d, 2), tappedOnce(t, d, 3))
	}
	if tappedOnce(t, d, 1) {
		t.Fatalf("[expect] card 1 (the leader's own first source) to stay untapped")
	}
	// The cast resolved: the log moves the spell off the stack into its owner's
	// graveyard (the zones are ceased once the game is over, so the log is the
	// record of what happened).
	if !resolvedToGraveyard(t, d.c.deal.firstObj[0], d.c.e.L.Events) {
		t.Fatalf("[expect] the cast to resolve into the graveyard")
	}
	// The follower's own record is the script it was given, and its own plan
	// tapped another set: the old payment noise, counted and never a stop.
	if got := seatRecord(t, lines, 0).Steps; got != steps {
		t.Fatalf("[expect] the follower's own record to be %q, got %q", steps, got)
	}
	if n := d.c.st.PayPolicyDiff; n < 1 {
		t.Fatalf("[expect] pay_policy_diff to count the cast's own plan tapping another set, got %d", n)
	}
}

// TestASourceOnlyTheLeaderOffersIsCounted is XPAY5's test: the record's offer
// trailer names a source this window does not offer, so the two sides disagree
// about which other sources could have paid. The window still follows the
// record exactly, so there is no X record: a wrongly offered source is a report
// line and a count, never a class, and the follower must not stop for it
// (design section 2 option (c), section 6).
func TestASourceOnlyTheLeaderOffersIsCounted(t *testing.T) {
	widget := payTestCard(t, payWidget)
	deck := payIsleDeck(t, widget, payIsle)
	hand, battlefield := []int{0, 5, 6, 7, 8, 9, 10}, []int{1, 2, 3}
	lead := payTestGame(t, deck, hand, battlefield, true)
	lead.onDeal = func() { payDealSeatOne(t, lead) }
	leadLines, _ := lead.play(t)
	recs := payRecords(t, leadLines)
	// A planned cast offers plans, not a source list, so its record carries no
	// offer trailer and there is nothing to compare: the count stays 0.
	same := payFollowGame(t, deck, hand, battlefield, newTestPayScript(recs...))
	sameLines, _ := same.play(t)
	noFollowStop(t, same, sameLines)
	if n := same.c.st.PayOfferDiff; n != 0 {
		t.Fatalf("[expect] no offer trailer to compare, got pay_offer_diff %d", n)
	}

	// The leader's window offered one more source than this side does: a land
	// the leader had untapped and the follower had not (CR 302.6 is what a
	// summoning-sick source would break).
	const extra = "0bad:U"
	for i := range recs {
		if recs[i].Seat != 0 {
			continue
		}
		if recs[i].Offer == "" || recs[i].Offer == "-" {
			recs[i].Offer = extra
		} else {
			recs[i].Offer += "," + extra
		}
	}
	d := payFollowGame(t, deck, hand, battlefield, newTestPayScript(recs...))
	lines, _ := d.play(t)
	noFollowStop(t, d, lines)
	if n := d.c.st.PayOfferDiff; n != 1 {
		t.Fatalf("[expect] pay_offer_diff 1, got %d (%v)", n, d.c.sink.offerDiffs)
	}
	got := d.c.sink.offerDiffs
	if len(got) != 1 {
		t.Fatalf("[expect] one offer line, got %v", got)
	}
	f := strings.Split(got[0], "\t")
	if len(f) != 5 || f[3] != extra || f[4] == "-" {
		t.Fatalf("[expect] the leader's extra %q in field 4 and this side's own extras beside it, got %q",
			extra, got[0])
	}
}

// TestAnUnofferedScriptedSourceStopsWithFollowNotOffered checks the refusal: the
// record names its source twice, so the second step asks for a source the first
// step already tapped. The window does not offer it, and the run stops with
// X follow instead of paying from another source.
func TestAnUnofferedScriptedSourceStopsWithFollowNotOffered(t *testing.T) {
	widget := payTestCard(t, payWidget)
	deck := payIsleDeck(t, widget, payIsle)
	hand, battlefield := []int{0, 5, 6, 7, 8, 9, 10}, []int{1, 2, 3}
	lead := payTestGame(t, deck, hand, battlefield, true)
	lead.onDeal = func() { payDealSeatOne(t, lead) }
	leadLines, _ := lead.play(t)
	rec := seatRecord(t, leadLines, 0)
	own := stepRefs(t, rec.Steps)
	if len(own) != 2 {
		t.Fatalf("[expect] the leader's own payment to be two lands, got %q", rec.Steps)
	}
	once := payStepColour(own[0], 'U')
	recs := payRecords(t, leadLines)
	for i := range recs {
		if recs[i].Seat == 0 {
			recs[i].Steps = once + "," + once
		}
	}

	d := payFollowGame(t, deck, hand, battlefield, newTestPayScript(recs...))
	lines, _ := d.play(t)
	if !hasFollowStop(t, lines, "not-offered") {
		t.Fatalf("[expect] X follow not-offered %04x, got:\n%s", own[0], strings.Join(lines, "\n"))
	}
}

// TestAFlexibleSourcePaysTheScriptedColour checks the ManaSymbol choice: one
// two-colour land pays a {1} spell in either colour, gorge's own plan settles
// one colour and the record names the other, and the follower makes the
// recorded colour.
func TestAFlexibleSourcePaysTheScriptedColour(t *testing.T) {
	pebble := payTestCard(t, payPebble)
	deck := payIsleDeck(t, pebble, payDual)
	hand, battlefield := []int{0, 4, 5, 6, 7, 8, 9}, []int{1}
	lead := payTestGame(t, deck, hand, battlefield, true)
	lead.onDeal = func() { payDealSeatOne(t, lead) }
	leadLines, _ := lead.play(t)
	rec := seatRecord(t, leadLines, 0)
	own := stepRefs(t, rec.Steps)
	if len(own) != 1 {
		t.Fatalf("[expect] the land to be the payment's only step, got %q", rec.Steps)
	}
	// gorge's own plan settles the colour one way; the script settles it the
	// other, so following the script has to show.
	leader := stepColour(t, rec.Steps)
	theirs := byte('U')
	if leader == theirs {
		theirs = 'R'
	}
	want := payStepColour(own[0], theirs)
	recs := payRecords(t, leadLines)
	for i := range recs {
		if recs[i].Seat == 0 {
			recs[i].Steps = want
		}
	}

	d := payFollowGame(t, deck, hand, battlefield, newTestPayScript(recs...))
	lines, _ := d.play(t)
	noFollowStop(t, d, lines)
	if got := seatRecord(t, lines, 0).Steps; got != want {
		t.Fatalf("[expect] the follower's own record to make %c (%q), got %q", theirs, want, got)
	}
}

// TestSelfFollowReproducesTheLeaderTrace is the guard that the announce path
// itself adds no noise: gorge records a trace, gorge follows it, and every line
// but the header (whose pay key names the role) is the leader's -- D, S, E, M
// and an identical X included. A difference here is an announce-path finding,
// never something to paper over.
func TestSelfFollowReproducesTheLeaderTrace(t *testing.T) {
	w, pod := canonTestPod(t)
	startPath := filepath.Join(t.TempDir(), "start.jsonl")
	writeCanonStarts(t, startPath, canonTestStarts(pod, 4))
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	leadPath := filepath.Join(t.TempDir(), "lead.trace")
	lead := payRunTrace(t, w, sf.canon, leadPath, "", 4)
	follow := payRunTrace(t, w, sf.canon, leadPath, leadPath, 4)
	if !strings.HasSuffix(lead[0], " pay=lead") {
		t.Fatalf("[expect] the leader's header to end pay=lead: %q", lead[0])
	}
	if !strings.HasSuffix(follow[0], " pay=follow") {
		t.Fatalf("[expect] the follower's header to end pay=follow: %q", follow[0])
	}
	records := 0
	for i := 1; i < len(lead) && i < len(follow); i++ { // index 0 is the header, whose pay key differs by design
		if strings.HasPrefix(lead[i], "M\t") {
			records++
		}
		if lead[i] != follow[i] {
			t.Fatalf("[expect] line %d to be the leader's:\nleader   %q\nfollower %q", i+1, lead[i], follow[i])
		}
	}
	if len(lead) != len(follow) {
		t.Fatalf("[expect] the follower's trace to hold the leader's %d lines, got %d:\nleader tail   %q\nfollower tail %q",
			len(lead), len(follow), tail(lead), tail(follow))
	}
	if records == 0 {
		t.Fatalf("[expect] the fixture games to pay for something, got no M record")
	}
}

// tail is the last line of a trace, for a length failure's message.
func tail(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// payRunTrace plays the corpus starts once, writing its trace to tracePath and
// following followPath when that is not empty, and returns the trace's lines.
func payRunTrace(t *testing.T, w workload, start *canonStartFile, tracePath, followPath string, games int) []string {
	t.Helper()
	opts := canonRunOpts{
		pair: "fdc-common", policy: "canon-fixed", start: start,
		games: games, trace: tracePath, pay: true, payFollow: followPath,
	}
	var r result
	if err := runCanon(&r, w, opts); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

// payStepText is one M step making one unit of the colour at index col (WUBRGC
// order), the grammar's "RRRR/WUBRGC".
func payStepText(ref uint16, col int) string {
	var b strings.Builder
	const digits = "0123456789abcdef"
	for shift := 12; shift >= 0; shift -= 4 {
		b.WriteByte(digits[(ref>>uint(shift))&0x0F])
	}
	b.WriteByte('/')
	for i := 0; i < 6; i++ {
		if i == col {
			b.WriteByte('1')
			continue
		}
		b.WriteByte('0')
	}
	return b.String()
}

// payStepColour is payStepText for a colour symbol.
func payStepColour(ref uint16, sym byte) string {
	return payStepText(ref, strings.IndexByte("WUBRGC", sym))
}

// resolvedToGraveyard reports whether the log moved obj from the stack into its
// owner's graveyard: a spell resolving (CR 608.2).
func resolvedToGraveyard(t *testing.T, obj state.ObjID, evs []events.Event) bool {
	t.Helper()
	for i := range evs {
		if e := &evs[i]; e.Kind == events.MoveZone && e.Obj == obj &&
			e.From == state.ZStack && e.To == state.ZGraveyard {
			return true
		}
	}
	return false
}

// stepColour is the single colour one mana step of an M record makes.
func stepColour(t *testing.T, steps string) byte {
	t.Helper()
	parsed, err := parseFollowSteps(steps)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("steps %q: want one step, got %v (%v)", steps, parsed, err)
	}
	col := parsed[0].colour()
	if col == 0 {
		t.Fatalf("[expect] the step %q to make exactly one colour", steps)
	}
	return col
}

// sameRefs reports whether two ref lists hold the same set.
func sameRefs(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	used := make([]bool, len(b))
	for _, x := range a {
		found := false
		for i, y := range b {
			if !used[i] && x == y {
				used[i], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// hasFollowStop reports whether the trace holds an X follow record whose detail
// starts with detail.
func hasFollowStop(t *testing.T, lines []string, detail string) bool {
	t.Helper()
	for _, line := range lines {
		f := strings.Split(line, "\t")
		if len(f) >= 5 && f[0] == "X" && f[3] == xcanon.ClassFollow && strings.HasPrefix(f[4], detail) {
			return true
		}
	}
	return false
}

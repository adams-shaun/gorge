// Tests for the canonical forms of dirac's "division" and "unless"/"ordinary"
// chooses: a hand-built decision stands in for the kernel's ask, so no card
// corpus or live game is needed.
package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// highestPolicy picks the last sorted canonical option, so a division can give
// all of its damage to the first recipient in a test.
type highestPolicy struct{}

func (highestPolicy) Reset(uint64, uint8) {}

func (highestPolicy) Pick(options []uint64, kind uint8, purpose uint64, cx *xcanon.CanonCtx) uint16 {
	if len(options) == 0 {
		return 0
	}
	return uint16(len(options) - 1)
}

func newTestDiracCanonGame() (*canonGame, *bytes.Buffer) {
	var buf bytes.Buffer
	c := &canonGame{
		deal: &canonDeal{
			start:  &xcanon.StartGame{Seats: make([]xcanon.StartSeat, 2)},
			nSeats: 2,
			ct:     &canonTable{},
		},
		pol:     []xcanon.CanonPolicy{highestPolicy{}, highestPolicy{}},
		sink:    &canonSink{w: bufio.NewWriter(&buf)},
		verbose: true,
		st:      &canonStats{},
	}
	return c, &buf
}

// TestChooseDividePosesRecipients feeds a hand-built 3-damage/two-recipient
// division (four kernel options) and checks the canonical sequence: one
// NUMBER decision over 0..3 for the first recipient, the last recipient elided
// with the rest, and the native answer naming split index 3 (3/0).
func TestChooseDividePosesRecipients(t *testing.T) {
	c, buf := newTestDiracCanonGame()
	c.d = dirac.Decision{Kind: dirac.DkChoose, Sub: dirac.ChDivide, Player: 0, N: 4}
	for i := 0; i < 4; i++ {
		c.d.Options[i] = dirac.MakeAction(dirac.AkChoose, 0, 0, uint8(i))
	}
	rank, ok := c.poseDivision(2, 3)
	if !ok {
		t.Fatalf("poseDivision stopped: %s", c.st.StopDetails)
	}
	_ = c.sink.w.Flush()

	decs := parseDiracDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d canonical decisions, want 1 (the last recipient is elided):\n%s", len(decs), buf.String())
	}
	got := decs[0]
	if got.kind != xcanon.KindChoose {
		t.Fatalf("decision kind = %d, want CHOOSE", got.kind)
	}
	if len(got.opts) != 4 {
		t.Fatalf("options = %d, want 4 (numbers 0..3)", len(got.opts))
	}
	for i, o := range got.opts {
		u := xcanon.Unpack(o)
		if u.Act != xcanon.ActNumber || int(u.X) != i {
			t.Fatalf("option %d = %+v, want NUMBER %d", i, u, i)
		}
	}
	if u := xcanon.Unpack(got.action); u.Act != xcanon.ActNumber || u.X != 3 {
		t.Fatalf("chosen = %+v, want NUMBER 3 (3 damage to the first recipient)", u)
	}
	if c.elided != 1 {
		t.Fatalf("elided = %d, want 1 (the last recipient takes the rest)", c.elided)
	}
	if rank != 3 {
		t.Fatalf("split rank = %d, want 3", rank)
	}
	a, ok := divisionOption(&c.d, rank)
	if !ok || int(a.Mode()) != 3 {
		t.Fatalf("native option for rank 3 = %d, %v; want mode 3", a.Mode(), ok)
	}
	var split [dirac.MaxPerm]uint8
	dirac.SplitAt(3, 2, int(a.Mode()), split[:2])
	if split[0] != 3 || split[1] != 0 {
		t.Fatalf("native split = %v, want [3 0]", split[:2])
	}
}

// TestChooseUnlessIsYesNo feeds dirac's discard-unless election and checks the
// canonical pair: "unless" is YES, "ordinary" is NO.
func TestChooseUnlessIsYesNo(t *testing.T) {
	c, _ := newTestDiracCanonGame()
	c.d = dirac.Decision{Kind: dirac.DkChoose, Sub: dirac.ChGenDiscUnless, Player: 0, N: 2}
	c.d.Options[0] = dirac.MakeAction(dirac.AkChoose, 0, 0, 1) // unless
	c.d.Options[1] = dirac.MakeAction(dirac.AkChoose, 0, 0, 0) // ordinary
	cands, ok := c.chooseCands()
	if !ok {
		t.Fatalf("chooseCands stopped: %s", c.st.StopDetails)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want 2 (YES and NO)", len(cands))
	}
	if u := xcanon.Unpack(cands[0].code); u.Act != xcanon.ActYes {
		t.Fatalf("unless = %+v, want YES", u)
	}
	if u := xcanon.Unpack(cands[1].code); u.Act != xcanon.ActNo {
		t.Fatalf("ordinary = %+v, want NO", u)
	}
}

// scriptPolicy answers each canonical decision with the next act in acts,
// taking the first option of that act (PICK of the lowest card, DONE, ...).
type scriptPolicy struct {
	acts []uint8
	n    int
}

func (p *scriptPolicy) Reset(uint64, uint8) {}

func (p *scriptPolicy) Pick(options []uint64, kind uint8, purpose uint64, cx *xcanon.CanonCtx) uint16 {
	if p.n >= len(p.acts) {
		return 0
	}
	act := p.acts[p.n]
	p.n++
	for i, o := range options {
		if xcanon.Unpack(o).Act == act {
			return uint16(i)
		}
	}
	return 0
}

// newTestDiracArrangeGame is a two-card game whose dealt refs resolve, with the
// policy scripted by acts.
func newTestDiracArrangeGame(acts ...uint8) (*canonGame, *bytes.Buffer) {
	c, buf := newTestDiracCanonGame()
	c.deal.nDealt = 2
	c.deal.dealt = []uint16{xcanon.DealtRef(0, 0), xcanon.DealtRef(0, 1)}
	c.refs.init(c.deal)
	c.pol[0] = &scriptPolicy{acts: acts}
	return c, buf
}

// surveilAsk is the kernel's scry/surveil arrange over two cards: one AkChoose
// per card still on offer and Done, which sends the rest to pile B.
func surveilAsk() *dirac.Decision {
	d := &dirac.Decision{Kind: dirac.DkChoose, Sub: dirac.ChArrange, Player: 0, N: 3}
	d.Options[0] = dirac.MakeAction(dirac.AkChoose, dirac.TCode(0), 0, 0)
	d.Options[1] = dirac.MakeAction(dirac.AkChoose, dirac.TCode(1), 0, 0)
	d.Options[2] = dirac.MakeAction(dirac.AkDone, 0, 0, 0)
	return d
}

// TestArrangePosesPicks feeds dirac's scry/surveil arrange (two cards offered,
// Done among the options: pile B "bottom" here, "graveyard" for a surveil) and
// checks the pick list gaussian poses for the same rule. A canonical PICK names
// the card that LEAVES the top -- pile B, the set gaussian's own pick denotes
// (scenarios/701/surveil-puts-the-chosen-cards-into-the-graveyard.scn) -- and
// the kernel asks the other way round: each AkChoose keeps a card on top and
// Done sends the rest to pile B, so the answer derived from one pick is the
// UNPICKED card kept on top, then Done.
func TestArrangePosesPicks(t *testing.T) {
	c, buf := newTestDiracArrangeGame(xcanon.ActPick, xcanon.ActDone)
	c.d = *surveilAsk()
	ans, ok := c.arrangeAnswers()
	_ = c.sink.w.Flush()
	if !ok {
		t.Fatalf("arrangeAnswers stopped: %s", c.st.StopDetails)
	}

	decs := parseDiracDecisionsWithOpts(t, buf.String())
	if len(decs) != 2 {
		t.Fatalf("posed %d canonical decisions, want 2 (one per pick):\n%s", len(decs), buf.String())
	}
	first := decs[0]
	if first.kind != xcanon.KindChoose {
		t.Fatalf("decision kind = %d, want CHOOSE", first.kind)
	}
	if len(first.opts) != 3 {
		t.Fatalf("first options = %d, want 3 (two PICKs and DONE)", len(first.opts))
	}
	for i := 0; i < 2; i++ {
		if u := xcanon.Unpack(first.opts[i]); u.Act != xcanon.ActPick || u.A != xcanon.DealtRef(0, uint8(i)) {
			t.Fatalf("first option %d = %+v, want PICK of dealt card %d", i, u, i)
		}
	}
	if u := xcanon.Unpack(first.opts[2]); u.Act != xcanon.ActDone {
		t.Fatalf("first option 2 = %+v, want DONE", u)
	}
	if u := xcanon.Unpack(first.action); u.Act != xcanon.ActPick || u.A != xcanon.DealtRef(0, 0) {
		t.Fatalf("first chosen = %+v, want the PICK of card 1", u)
	}
	second := decs[1]
	if len(second.opts) != 2 {
		t.Fatalf("second options = %d, want 2 (the remaining PICK and DONE)", len(second.opts))
	}
	if u := xcanon.Unpack(second.action); u.Act != xcanon.ActDone {
		t.Fatalf("second chosen = %+v, want DONE", u)
	}
	// Pile A = the cards the picks did not take, in the order the ask offered
	// them: card 2 stays on top, then Done sends card 1 (pile B) away.
	if len(ans) != 2 || ans[0].Kind() != dirac.AkChoose || ans[0].Source() != dirac.TCode(1) {
		t.Fatalf("native answer = %v, want [AkChoose card 1, AkDone]", ans)
	}
	if ans[1].Kind() != dirac.AkDone {
		t.Fatalf("native answer[1] = %v, want Done (card 1 leaves)", ans[1])
	}
}

// TestArrangeDoneKeepsEveryCard answers DONE first: no card leaves, so every
// card stays on top in offered order and no Done follows (nothing is left).
func TestArrangeDoneKeepsEveryCard(t *testing.T) {
	c, _ := newTestDiracArrangeGame(xcanon.ActDone)
	c.d = *surveilAsk()
	ans, ok := c.arrangeAnswers()
	if !ok {
		t.Fatalf("arrangeAnswers stopped: %s", c.st.StopDetails)
	}
	if len(ans) != 2 || ans[0].Kind() != dirac.AkChoose || ans[0].Source() != dirac.TCode(0) || ans[1].Source() != dirac.TCode(1) {
		t.Fatalf("native answer = %v, want [AkChoose card 0, AkChoose card 1]", ans)
	}
	if ans[1].Kind() != dirac.AkChoose {
		t.Fatalf("native answer[1] = %v, want the kept card, never Done", ans[1])
	}
}

// TestArrangeFullOrderStops keeps the stop for an arrange that is no pick list:
// a rearrange orders every card and offers no Done.
func TestArrangeFullOrderStops(t *testing.T) {
	c, _ := newTestDiracArrangeGame()
	d := &dirac.Decision{Kind: dirac.DkChoose, Sub: dirac.ChArrange, Player: 0, N: 2}
	d.Options[0] = dirac.MakeAction(dirac.AkChoose, dirac.TCode(0), 0, 0)
	d.Options[1] = dirac.MakeAction(dirac.AkChoose, dirac.TCode(1), 0, 0)
	c.d = *d
	if _, ok := c.arrangeAnswers(); ok || !c.stopped {
		t.Fatalf("arrangeAnswers = %v, stopped = %v; want an unencodable stop", ok, c.stopped)
	}
	detail := strings.Join(c.st.StopDetails, "; ")
	if !strings.Contains(detail, "is a full order") {
		t.Fatalf("stop detail = %q, want it to name the full order", detail)
	}
}

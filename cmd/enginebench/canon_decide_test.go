// Tests for the canonical forms of gorge's "arrange", "division", "divide"
// and "unless"/"ordinary" asks: a hand-built decision stands in for the
// engine's ask, so no card corpus or live game is needed.
package main

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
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

// TestArrangePosesDestinationsThenOrder feeds a scry-like arrange (three cards,
// pile B "bottom", Min 1, Max 2) and checks the contract's ARRANGE phases: one
// destination decision per card in canonical ref order, then the kept cards'
// order as NEXT_ON_TOP picks. The policy takes the highest option, so the first
// two cards go to the bottom and the third stays; a forced destination is one
// option and elides.
func TestArrangePosesDestinationsThenOrder(t *testing.T) {
	c, buf := newTestCanonGame(3)
	c.pol[0] = highestPolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KArrange, Min: 1, Max: 2,
		Options: []decision.Option{
			{Index: 0, Kind: "bottom", Obj: state.ObjID(1)},
			{Index: 1, Kind: "bottom", Obj: state.ObjID(2)},
			{Index: 2, Kind: "bottom", Obj: state.ObjID(3)},
		},
	}
	keep, ok := c.arrange(d)
	_ = c.sink.w.Flush()
	if !ok {
		t.Fatalf("arrange stopped: %s", c.st.StopDetails)
	}

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 2 {
		t.Fatalf("posed %d canonical decisions, want 2 (the third card's destination is forced):\n%s", len(decs), buf.String())
	}
	for i, dec := range decs {
		if dec.kind != xcanon.KindArrange {
			t.Fatalf("decision %d kind = %d, want ARRANGE", i, dec.kind)
		}
	}
	// Card 1's decision offers TOP and BOTTOM; BOTTOM sorts last, so the
	// policy's highest option sends card 1 to the bottom.
	want := []xcanon.Unpacked{
		{Act: xcanon.ActTop, A: xcanon.DealtRef(0, 0)},
		{Act: xcanon.ActBottom, A: xcanon.DealtRef(0, 0)},
	}
	if len(decs[0].opts) != len(want) {
		t.Fatalf("card 1 options = %d, want %d", len(decs[0].opts), len(want))
	}
	for i, o := range decs[0].opts {
		if got := xcanon.Unpack(o); got != want[i] {
			t.Fatalf("card 1 option %d = %+v, want %+v", i, got, want[i])
		}
	}
	if u := xcanon.Unpack(decs[0].action); u.Act != xcanon.ActBottom {
		t.Fatalf("card 1 chosen = %+v, want BOTTOM", u)
	}
	// Card 2 is the last card that may stay, so its decision still offers both.
	if len(decs[1].opts) != 2 {
		t.Fatalf("card 2 options = %d, want 2:\n%s", len(decs[1].opts), buf.String())
	}
	if u := xcanon.Unpack(decs[1].opts[0]); u.A != xcanon.DealtRef(0, 1) {
		t.Fatalf("card 2 option 0 names 0x%x, want card 2", u.A)
	}
	if c.elided != 1 {
		t.Fatalf("elided = %d, want 1 (the last card must stay, so its one destination is elided)", c.elided)
	}
	// Only card 3 stays, so the kept-order phase has no decision to pose.
	if len(keep) != 1 || keep[0] != 2 {
		t.Fatalf("native answer = %v, want [2] (the card that stayed)", keep)
	}
}

// TestArrangeOrdersTheKeptCards feeds a surveil-like arrange (three cards, pile
// B "graveyard", Min == Max == 2) whose first card leaves and whose two kept
// cards are ordered by the policy's highest NEXT_ON_TOP pick: the second kept
// card first, the remaining one last (elided).
func TestArrangeOrdersTheKeptCards(t *testing.T) {
	c, buf := newTestCanonGame(3)
	c.pol[0] = highestPolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KArrange, Min: 2, Max: 2,
		Options: []decision.Option{
			{Index: 0, Kind: "graveyard", Obj: state.ObjID(1)},
			{Index: 1, Kind: "graveyard", Obj: state.ObjID(2)},
			{Index: 2, Kind: "graveyard", Obj: state.ObjID(3)},
		},
	}
	keep, ok := c.arrange(d)
	_ = c.sink.w.Flush()
	if !ok {
		t.Fatalf("arrange stopped: %s", c.st.StopDetails)
	}

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 2 {
		t.Fatalf("posed %d canonical decisions, want 2 (card 1's destination and the kept order):\n%s", len(decs), buf.String())
	}
	if len(decs[0].opts) != 2 {
		t.Fatalf("card 1 options = %d, want TOP and GRAVEYARD", len(decs[0].opts))
	}
	if u := xcanon.Unpack(decs[0].opts[1]); u.Act != xcanon.ActGraveyard || u.A != xcanon.DealtRef(0, 0) {
		t.Fatalf("card 1 option 1 = %+v, want GRAVEYARD of card 1", u)
	}
	if u := xcanon.Unpack(decs[0].action); u.Act != xcanon.ActGraveyard {
		t.Fatalf("card 1 chosen = %+v, want GRAVEYARD", u)
	}
	// The kept order: cards 2 and 3 are offered as NEXT_ON_TOP; the highest
	// option (card 3) is next on top, and card 2 takes the last position.
	if len(decs[1].opts) != 2 {
		t.Fatalf("kept-order options = %d, want 2:\n%s", len(decs[1].opts), buf.String())
	}
	if u := xcanon.Unpack(decs[1].opts[0]); u.Act != xcanon.ActNextOnTop || u.A != xcanon.DealtRef(0, 1) {
		t.Fatalf("kept-order option 0 = %+v, want NEXT_ON_TOP of card 2", u)
	}
	if u := xcanon.Unpack(decs[1].action); u.Act != xcanon.ActNextOnTop || u.A != xcanon.DealtRef(0, 2) {
		t.Fatalf("kept-order chosen = %+v, want NEXT_ON_TOP of card 3", u)
	}
	if c.elided != 2 {
		t.Fatalf("elided = %d, want 2 (cards 2 and 3 must stay; the last position)", c.elided)
	}
	if len(keep) != 2 || keep[0] != 2 || keep[1] != 1 {
		t.Fatalf("native answer = %v, want [2 1] (card 3 next on top, card 2 last)", keep)
	}
}

// TestArrangeUnencodableKinds keeps the stop for the arranging asks the
// contract's destinations cannot name: another pile B, and a pile B that stays
// in the library ("", "top") with cards left over, which is no destination the
// contract has. A full order (Min == Max == the cards offered, pile B empty) is
// encodable: every card is TOP and the kept-order phase gives the order.
func TestArrangeUnencodableKinds(t *testing.T) {
	cases := []struct {
		name string
		kind string
		min  int
		max  int
		want string
	}{
		{"dig bottom", "dig_bottom", 2, 2, "pile B \"dig_bottom\""},
		{"hideaway bottom", "hideaway_bottom", 2, 2, "pile B \"hideaway_bottom\""},
		{"exile", "exile", 1, 1, "pile B \"exile\""},
		{"hand", "hand", 1, 1, "pile B \"hand\""},
		{"rearrange", "", 0, 1, "pile B \"\" and a non-empty pile B"},
		{"top", "top", 0, 1, "pile B \"top\""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTestCanonGame(2)
			d := &decision.Decision{
				Player: 0, Kind: decision.KArrange, Min: tc.min, Max: tc.max,
				Options: []decision.Option{
					{Index: 0, Kind: tc.kind, Obj: state.ObjID(1)},
					{Index: 1, Kind: tc.kind, Obj: state.ObjID(2)},
				},
			}
			if _, ok := c.arrange(d); ok || !c.stopped {
				t.Fatalf("arrange = %v, stopped = %v; want an unencodable stop", ok, c.stopped)
			}
			detail := strings.Join(c.st.StopDetails, "; ")
			if !strings.Contains(detail, tc.want) {
				t.Fatalf("stop detail = %q, want it to name %q", detail, tc.want)
			}
		})
	}
}

// TestArrangeFullOrderIsAllTop feeds the full ordering a RearrangeTopOfLibrary
// poses (Min == Max == every card, pile B empty): every card's destination is
// TOP, so phase one elides for each, and the kept-order phase is the whole
// answer.
func TestArrangeFullOrderIsAllTop(t *testing.T) {
	c, buf := newTestCanonGame(2)
	c.pol[0] = highestPolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KArrange, Min: 2, Max: 2,
		Options: []decision.Option{
			{Index: 0, Kind: "", Obj: state.ObjID(1)},
			{Index: 1, Kind: "", Obj: state.ObjID(2)},
		},
	}
	keep, ok := c.arrange(d)
	_ = c.sink.w.Flush()
	if !ok {
		t.Fatalf("arrange stopped: %s", c.st.StopDetails)
	}
	if len(keep) != 2 {
		t.Fatalf("native answer = %v, want both cards", keep)
	}
	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d canonical decisions, want 1 (the order; both destinations elide):\n%s", len(decs), buf.String())
	}
	if decs[0].kind != xcanon.KindArrange || len(decs[0].opts) != 2 {
		t.Fatalf("order decision = kind %d with %d options, want ARRANGE with 2", decs[0].kind, len(decs[0].opts))
	}
	if u := xcanon.Unpack(decs[0].action); u.Act != xcanon.ActNextOnTop || u.A != xcanon.DealtRef(0, 1) {
		t.Fatalf("chosen = %+v, want NEXT_ON_TOP of card 2", u)
	}
	if keep[0] != 1 || keep[1] != 0 {
		t.Fatalf("native answer = %v, want [1 0] (card 2 next on top)", keep)
	}
}

// chose returns the canonical action the policy chose, for a one-decision test.
func chose(t *testing.T, got parsedCanonDec) xcanon.Unpacked {
	t.Helper()
	return xcanon.Unpack(got.action)
}

// boardObject adds a battlefield object of the test engine, as a card-less
// stand-in for a permanent (the division code reads only the combat fields).
func boardObject(t *testing.T, g *state.Game, owner state.PlayerID) state.ObjID {
	t.Helper()
	card, diags := cards.ParseBytes("division.card", []byte("Name:Test Creature\nTypes:Creature\nPT:2/2\nOracle:x\n"))
	if len(diags) > 0 {
		t.Fatalf("card text: %v", diags)
	}
	o := g.AddObject(card, owner)
	o.Zone = state.ZBattlefield
	return o.ID
}

// TestChooseDivisionPosesPoints feeds a 3-damage combat division (CR 510.1c)
// between two blockers: one ASSIGN decision per point, both recipients offered
// in ascending canonical ref order, and the policy's highest option (the
// higher-ref blocker) taking all three, which is gorge's last composition.
func TestChooseDivisionPosesPoints(t *testing.T) {
	c, buf := newTestCanonGame(3)
	c.pol[0] = highestPolicy{}
	g := c.e.G
	att := boardObject(t, g, 0)
	blk1 := boardObject(t, g, 1)
	blk2 := boardObject(t, g, 1)
	o := g.Obj(att)
	o.IsAttacking = true
	o.Attacking = 1
	o.BlockedBy = []state.ObjID{blk1, blk2}
	if r, ok := c.deal.ref(blk1); !ok || r != xcanon.DealtRef(0, 1) {
		t.Fatalf("blocker 1 ref = 0x%x (%v), want 0x%x", r, ok, xcanon.DealtRef(0, 1))
	}
	d := &decision.Decision{
		Player: 0, Kind: decision.KChoose, Min: 1, Max: 1, Source: att,
		Options: []decision.Option{
			{Index: 0, Kind: "division", Obj: att, Amount: 3},
			{Index: 1, Kind: "division", Obj: att, Amount: 2},
			{Index: 2, Kind: "division", Obj: att, Amount: 1},
			{Index: 3, Kind: "division", Obj: att, Amount: 0},
		},
	}
	c.choosing(d)
	_ = c.sink.w.Flush()

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 3 {
		t.Fatalf("posed %d canonical decisions, want 3 (one point each):\n%s", len(decs), buf.String())
	}
	for i, dec := range decs {
		if dec.kind != xcanon.KindDivision {
			t.Fatalf("decision %d kind = %d, want DIVISION", i, dec.kind)
		}
		if len(dec.opts) != 2 {
			t.Fatalf("decision %d options = %d, want 2 recipients", i, len(dec.opts))
		}
		want := []xcanon.Unpacked{
			{Act: xcanon.ActAssign, B: xcanon.DealtRef(0, 1), Flags: xcanon.OwnerFlag(1)},
			{Act: xcanon.ActAssign, B: xcanon.DealtRef(0, 2), Flags: xcanon.OwnerFlag(1)},
		}
		for j, opt := range dec.opts {
			if got := xcanon.Unpack(opt); got != want[j] {
				t.Fatalf("decision %d option %d = %+v, want %+v", i, j, got, want[j])
			}
		}
		if u := xcanon.Unpack(dec.action); u.Act != xcanon.ActAssign || u.B != xcanon.DealtRef(0, 2) {
			t.Fatalf("decision %d chosen = %+v, want ASSIGN of the higher-ref blocker", i, u)
		}
	}
	// The split 0/3 is the last of gorge's compositions, so the answer is
	// option 3. The engine has no pending decision, so the submit stops the
	// game with its own refusal -- the pose is what this test reads.
	if detail := strings.Join(c.st.StopDetails, "; "); !strings.Contains(detail, "option 3") && !strings.Contains(detail, "refused") {
		t.Fatalf("stop detail = %q, want the native answer to name gorge option 3", detail)
	}
}

// TestChooseDividePosesExcessPoints feeds CR 601.2d's division among three
// targets of a cast (two objects and a player, two points above the floor):
// one ASSIGN decision per excess point over the targets in canonical ref order,
// with a seat ref for the player, and the answer one option index per pick.
func TestChooseDividePosesExcessPoints(t *testing.T) {
	c, buf := newTestCanonGame(3)
	c.pol[0] = highestPolicy{}
	g := c.e.G
	t1 := boardObject(t, g, 0)
	t2 := boardObject(t, g, 0)
	d := &decision.Decision{
		Player: 0, Kind: decision.KChoose, Min: 2, Max: 2, Repeatable: true,
		Options: []decision.Option{
			{Index: 0, Kind: "divide", Obj: t1},
			{Index: 1, Kind: "divide", Obj: t2},
			{Index: 2, Kind: "divide", Player: 1},
		},
	}
	c.choosing(d)
	_ = c.sink.w.Flush()

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 2 {
		t.Fatalf("posed %d canonical decisions, want 2 (Min == Max == 2 excess points):\n%s", len(decs), buf.String())
	}
	for i, dec := range decs {
		if dec.kind != xcanon.KindDivision {
			t.Fatalf("decision %d kind = %d, want DIVISION", i, dec.kind)
		}
		if len(dec.opts) != 3 {
			t.Fatalf("decision %d options = %d, want 3 targets", i, len(dec.opts))
		}
		// The seat ref sorts below every dealt ref, so the player target is
		// option 0 and the two objects follow in ascending ref order.
		want := []xcanon.Unpacked{
			{Act: xcanon.ActAssign, B: xcanon.SeatRef(1)},
			{Act: xcanon.ActAssign, B: xcanon.DealtRef(0, 0), Flags: xcanon.OwnerFlag(0)},
			{Act: xcanon.ActAssign, B: xcanon.DealtRef(0, 1), Flags: xcanon.OwnerFlag(0)},
		}
		for j, opt := range dec.opts {
			if got := xcanon.Unpack(opt); got != want[j] {
				t.Fatalf("decision %d option %d = %+v, want %+v", i, j, got, want[j])
			}
		}
		if u := xcanon.Unpack(dec.action); u.Act != xcanon.ActAssign || u.B != xcanon.DealtRef(0, 1) {
			t.Fatalf("decision %d chosen = %+v, want ASSIGN of the last target", i, u)
		}
	}
}

// TestChooseUnlessIsPayOrDecline feeds the discard-unless election and checks
// the contract's UNLESS pair: PAY for "unless", DECLINE for "ordinary".
func TestChooseUnlessIsPayOrDecline(t *testing.T) {
	c, buf := newTestCanonGame(1)
	c.pol[0] = highestPolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KChoose, Min: 1, Max: 1,
		Options: []decision.Option{
			{Index: 0, Kind: "unless", Player: 0},
			{Index: 1, Kind: "ordinary", Player: 0},
		},
	}
	c.choosing(d)
	_ = c.sink.w.Flush()

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d canonical decisions, want 1:\n%s", len(decs), buf.String())
	}
	got := decs[0]
	if got.kind != xcanon.KindUnless {
		t.Fatalf("decision kind = %d, want UNLESS", got.kind)
	}
	if len(got.opts) != 2 {
		t.Fatalf("options = %d, want 2 (PAY and DECLINE)", len(got.opts))
	}
	if u := xcanon.Unpack(got.opts[0]); u.Act != xcanon.ActPay {
		t.Fatalf("option 0 = %+v, want PAY (unless)", u)
	}
	if u := xcanon.Unpack(got.opts[1]); u.Act != xcanon.ActDecline {
		t.Fatalf("option 1 = %+v, want DECLINE (ordinary)", u)
	}
	if u := xcanon.Unpack(got.action); u.Act != xcanon.ActDecline {
		t.Fatalf("chosen = %+v, want DECLINE (the policy's highest option)", u)
	}
}

// TestChooseGiftPromiseIsDeclineAndOneTargetPerOpponent feeds CR 702.174a's
// gift promise as it is cast: a decline and one promise per opponent. The
// contract poses DECLINE and one TARGET of the opponent's seat, the same list
// the gaussian adapter poses for its CHOOSE 0 and CHOOSE seat+1.
func TestChooseGiftPromiseIsDeclineAndOneTargetPerOpponent(t *testing.T) {
	c, buf := newTestCanonGame(3)
	c.pol[0] = highestPolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KChoose, Min: 1, Max: 1,
		Options: []decision.Option{
			{Index: 0, Kind: "gift_decline"},
			{Index: 1, Kind: "gift_promise", Player: 1},
			{Index: 2, Kind: "gift_promise", Player: 2},
		},
	}
	c.choosing(d)
	_ = c.sink.w.Flush()

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d canonical decisions, want 1:\n%s", len(decs), buf.String())
	}
	got := decs[0]
	if got.kind != xcanon.KindChoose {
		t.Fatalf("decision kind = %d, want CHOOSE", got.kind)
	}
	want := []xcanon.Unpacked{
		{Act: xcanon.ActDecline},
		{Act: xcanon.ActTarget, B: xcanon.SeatRef(1)},
		{Act: xcanon.ActTarget, B: xcanon.SeatRef(2)},
	}
	if len(got.opts) != len(want) {
		t.Fatalf("options = %d, want %d:\n%s", len(got.opts), len(want), buf.String())
	}
	seen := map[xcanon.Unpacked]bool{}
	for _, opt := range got.opts {
		seen[xcanon.Unpack(opt)] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("option %+v missing from %+v", w, got.opts)
		}
	}
	// The hand-built ask is not pending in the engine, so the answer's own
	// refusal ends the game here; the pose is what this test reads.
}

// TestTargetWithDivideTotalIsEncodable checks that a KTarget carrying
// DivideTotal (CR 601.2d) is the ordinary target pick list: the total only
// announces that the cast's own "divide" ask follows.
func TestTargetWithDivideTotalIsEncodable(t *testing.T) {
	c, buf := newTestCanonGame(2)
	c.pol[0] = highestPolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KTarget, Min: 1, Max: 1, DivideTotal: 3,
		Options: []decision.Option{
			{Index: 0, Kind: "creature", Obj: state.ObjID(1)},
			{Index: 1, Kind: "creature", Obj: state.ObjID(2)},
		},
	}
	c.handle(d)
	_ = c.sink.w.Flush()
	if detail := strings.Join(c.st.StopDetails, "; "); strings.Contains(detail, "divided target") {
		t.Fatalf("divided target ask stopped with the removed class: %s", detail)
	}
	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 || decs[0].kind != xcanon.KindChoose {
		t.Fatalf("posed %d decisions, want one CHOOSE target decision:\n%s", len(decs), buf.String())
	}
}

// blockThenDecline answers the first block decision with a BLOCK and every
// later one with the last option (DONE sorts last): it starts a blocking team
// and then closes the list whenever the list allows.
type blockThenDecline struct{ block bool }

func (p *blockThenDecline) Reset(uint64, uint8) {}

func (p *blockThenDecline) Pick(options []uint64, kind uint8, purpose uint64, cx *xcanon.CanonCtx) uint16 {
	if kind == xcanon.KindBlock && !p.block {
		p.block = true
		for i, o := range options {
			if xcanon.Unpack(o).Act == xcanon.ActBlock {
				return uint16(i)
			}
		}
	}
	return uint16(len(options) - 1) // DONE sorts last
}

// middlePolicy answers with the second option when a decision offers three or
// more, so a trigger order of three occurrences places the middle one first.
type middlePolicy struct{}

func (middlePolicy) Reset(uint64, uint8) {}

func (middlePolicy) Pick(options []uint64, kind uint8, purpose uint64, cx *xcanon.CanonCtx) uint16 {
	if len(options) > 2 {
		return 1
	}
	return uint16(len(options) - 1)
}

// TestBlockersArePosedAsOnePickList feeds one Menace attacker (MinBlockers 2:
// CR 509.1a, CR 702.110b) with two creatures that can block it (issue #3117).
// The declaration is one pick list of BLOCK pairs plus DONE, never a per-creature
// ask with a decline: the first decision lists both pairs and DONE, and the
// policy's BLOCK is taken. The list is then posed again with DONE withheld (the
// attacker holds one blocker, short of its floor), so the second creature's pair
// is the only option and is elided, and the last list holds DONE alone, also
// elided.
func TestBlockersArePosedAsOnePickList(t *testing.T) {
	c, buf := newTestCanonGame(3)
	pol := &blockThenDecline{}
	c.pol[0] = pol
	d := &decision.Decision{
		Player: 0, Kind: decision.KBlockers,
		Options: []decision.Option{
			{Index: 0, Kind: "block", Obj: state.ObjID(1), Attacker: state.ObjID(3), MinBlockers: 2},
			{Index: 1, Kind: "block", Obj: state.ObjID(2), Attacker: state.ObjID(3), MinBlockers: 2},
		},
	}
	c.blockers(d)
	_ = c.sink.w.Flush()

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d canonical decisions, want 1 (the later lists have one option each):\n%s", len(decs), buf.String())
	}
	got := decs[0]
	if len(got.opts) != 3 {
		t.Fatalf("first list = %d options, want 3 (two BLOCK pairs and DONE):\n%s", len(got.opts), buf.String())
	}
	for i, blocker := range []uint16{xcanon.DealtRef(0, 0), xcanon.DealtRef(0, 1)} {
		if u := xcanon.Unpack(got.opts[i]); u.Act != xcanon.ActBlock || u.A != blocker || u.B != xcanon.DealtRef(0, 2) {
			t.Fatalf("option %d = %+v, want BLOCK of blocker 0x%x against attacker 0x%x", i, u, blocker, xcanon.DealtRef(0, 2))
		}
	}
	if u := xcanon.Unpack(got.opts[2]); u.Act != xcanon.ActDone {
		t.Fatalf("option 2 = %+v, want DONE", u)
	}
	for _, o := range got.opts {
		if xcanon.Unpack(o).Act == xcanon.ActNoBlock {
			t.Fatalf("NO_BLOCK is retired, listed in %016x", o)
		}
	}
	if u := chose(t, got); u.Act != xcanon.ActBlock {
		t.Fatalf("chosen = %+v, want BLOCK", u)
	}
	if c.elided != 2 {
		t.Fatalf("elided = %d, want 2 (the second creature's pair, then DONE alone)", c.elided)
	}
}

// TestBlockersAfterAPickListOnlyTheOwedAttacker is the two-step walk: after the
// first blocker takes the Menace attacker the seat owes its second blocker
// (CR 702.111b), so the engine's next list holds that attacker's pairs only. The
// other attacker's pairs must not stay in the list (the FDN spot run listed one
// pair more than gaussian after a pick).
func TestBlockersAfterAPickListOnlyTheOwedAttacker(t *testing.T) {
	c, buf := newTestCanonGame(4)
	c.pol[0] = &blockThenDecline{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KBlockers,
		Options: []decision.Option{
			{Index: 0, Kind: "block", Obj: state.ObjID(1), Attacker: state.ObjID(3), MinBlockers: 2},
			{Index: 1, Kind: "block", Obj: state.ObjID(2), Attacker: state.ObjID(3), MinBlockers: 2},
			{Index: 2, Kind: "block", Obj: state.ObjID(2), Attacker: state.ObjID(4)},
			{Index: 3, Kind: "block", Obj: state.ObjID(1), Attacker: state.ObjID(4)},
		},
	}
	c.blockers(d)
	_ = c.sink.w.Flush()
	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d decisions, want 1 (the owed second blocker is the only pair left, elided):\n%s", len(decs), buf.String())
	}
	if c.elided < 1 {
		t.Fatalf("elided = %d, want the owed second blocker's single-pair list elided", c.elided)
	}
}

// TestBlockersLoneBlockerOfAMenaceAttackerNotListed: the creatures 1 and 2 may
// block plain attacker 4, only creature 2 may block the unblocked Menace
// attacker 5. After 1 takes 4, creature 2 is the last unpicked creature, so no
// second blocker remains for 5 and the pair (2, 5) leaves the list (CR 702.111b,
// 509.1b; gaussian's can_block). The second list is (2, 4) and DONE.
func TestBlockersLoneBlockerOfAMenaceAttackerNotListed(t *testing.T) {
	c, buf := newTestCanonGame(5)
	c.pol[0] = &blockThenDecline{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KBlockers,
		Options: []decision.Option{
			{Index: 0, Kind: "block", Obj: state.ObjID(1), Attacker: state.ObjID(4)},
			{Index: 1, Kind: "block", Obj: state.ObjID(2), Attacker: state.ObjID(4)},
			{Index: 2, Kind: "block", Obj: state.ObjID(2), Attacker: state.ObjID(5), MinBlockers: 2},
		},
	}
	c.blockers(d)
	_ = c.sink.w.Flush()
	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 2 {
		t.Fatalf("posed %d decisions, want 2:\n%s", len(decs), buf.String())
	}
	if len(decs[1].opts) != 2 {
		t.Fatalf("second list = %d options, want 2 ((2,4) and DONE; (2,5) has no second blocker):\n%s", len(decs[1].opts), buf.String())
	}
}

// TestTriggerOrderOccurrencesAreConsecutive feeds three simultaneous triggers
// of one source and places the middle one first. The canonical ORDER's x is the
// occurrence of that source among the options the decision offers (canon grain
// rule 6: one placement per decision), so after the first placement the two
// remaining occurrences are 0 and 1 -- not 0 and 2, the positions they held in
// the original three, which is what a count over d.Options yields.
func TestTriggerOrderOccurrencesAreConsecutive(t *testing.T) {
	c, buf := newTestCanonGame(1)
	c.pol[0] = middlePolicy{}
	d := &decision.Decision{
		Player: 0, Kind: decision.KTriggerOrder,
		Options: []decision.Option{
			{Index: 0, Kind: "order", Obj: state.ObjID(1)},
			{Index: 1, Kind: "order", Obj: state.ObjID(1)},
			{Index: 2, Kind: "order", Obj: state.ObjID(1)},
		},
	}
	c.triggerOrder(d)
	_ = c.sink.w.Flush()

	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 2 {
		t.Fatalf("posed %d canonical decisions, want 2 (one placement per decision, the last elided):\n%s", len(decs), buf.String())
	}
	if len(decs[0].opts) != 3 {
		t.Fatalf("first placement lists %d options, want 3:\n%s", len(decs[0].opts), buf.String())
	}
	for i, o := range decs[0].opts {
		if u := xcanon.Unpack(o); u.Act != xcanon.ActOrder || u.X != uint16(i) {
			t.Fatalf("first placement option %d = %+v, want ORDER x=%d", i, u, i)
		}
	}
	if len(decs[1].opts) != 2 {
		t.Fatalf("second placement lists %d options, want 2:\n%s", len(decs[1].opts), buf.String())
	}
	for i, o := range decs[1].opts {
		if u := xcanon.Unpack(o); u.Act != xcanon.ActOrder || u.A != xcanon.DealtRef(0, 0) || u.X != uint16(i) {
			t.Fatalf("second placement option %d = %+v, want ORDER of 0x%x x=%d", i, u, xcanon.DealtRef(0, 0), i)
		}
	}
	if c.elided != 1 {
		t.Fatalf("elided = %d, want 1 (the last occurrence is a single option)", c.elided)
	}
}

// A trigger removed as it is put (no legal target, CR 603.3d) is not on the
// stack, so the view shows (and mints a created ref for) only the placements
// that stay: gaussian puts each trigger as it is ordered and drops that one.
func TestPlacedStackSkipsRemovedTriggers(t *testing.T) {
	c, _ := newTestCanonGame(1)
	p := c.trigPlanBegin()
	p.alive = []bool{false, false, true}
	next := c.deal.created.next
	for _, tc := range []struct {
		placed int
		want   []uint16
	}{
		{0, nil},
		{2, nil},
		{3, []uint16{xcanon.CreatedRef(next)}},
	} {
		c.orderPlaced = tc.placed
		got := c.placedStack(nil)
		if len(got) != len(tc.want) {
			t.Fatalf("placed %d: stack %v, want %v", tc.placed, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("placed %d: stack %v, want %v", tc.placed, got, tc.want)
			}
		}
	}
}

// A 15-power attacker over 3 blockers has C(17,2) = 136 splits, over gorge's
// default cap of 128: the follower sets Config.MaxDivisionOptions, so the
// count is exact and the division is a canonical decision (CR 510.1c).
func TestCompositionCountIsExactPastGorgesDefaultCap(t *testing.T) {
	if got := compositionCount(15, 3); got != 136 {
		t.Fatalf("compositionCount(15, 3) = %d, want 136", got)
	}
	if got := compositionCount(7, 5); got != 330 {
		t.Fatalf("compositionCount(7, 5) = %d, want 330", got)
	}
}

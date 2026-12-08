// Payment recording for -pay-trace: the `M` records a lead run writes, so a
// follower run can repeat the leader's payments (design §4.4, lane XPAY3a of
// the cross-engine parity program, D13).
//
// A payment is recorded by OBSERVING gorge's own event log, never by reading
// the plan back: the same code covers a planned cast (the PaymentSelection the
// priority answer carries), an activation answered from priority, and a mana
// or tax window (the auto-fill and fallback windows, block/attack and the
// "unless" ask). Every payment is then recorded the same way, and no answer
// changes: nothing here is read back by the engine.
//
// The log is the whole truth about a payment because every state change is an
// event: a mana ability's Tap and its ManaAdd, a convoke tap that makes no
// mana, a delve exile, the life a cost takes, and the negative ManaAdd that
// spends the pool. events.Event.ManaAdd carries no source object (its Obj is
// unset, see events.ManaAdd's own doc), so a ManaAdd belongs to the Tap that
// precedes it -- activation order is log order.
//
// Recording allocates only when the flag is on: every entry point returns
// before touching the log or a buffer when canonGame.payTrace is false, so a
// run without -pay-trace is byte-identical and pays nothing.
package main

import (
	"strconv"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// payMark is one payment in progress: the event-log length it started at, who
// paid, and the purpose and locked cost known when it started.
type payMark struct {
	// on is false when no payment is in progress.
	on bool
	// at is len(e.L.Events) when the payment's answer was submitted; the
	// record is read from e.L.Events[at:] when the payment ends.
	at int
	// payer is the seat whose mana, life and cards the payment came from.
	payer state.PlayerID
	// purpose is grain rule 10's value for the cast or activation (from
	// payPurpose), 0 for a tax window that belongs to no cast.
	purpose uint64
	// cost is the locked cost "gg/WUBRGC" the payment started with. Empty
	// when the ask carries none (a window on an unpriced cost), and then the
	// units the payment moved name the amount asked.
	cost string
	// spell is the object a cast put on the stack (0 for an activation or a
	// window); src is the permanent an activation activated (0 for a cast or
	// a window). wait holds the payment open until something is actually
	// paid, because a cast pays at CR 601.2g, after its modes, targets and X,
	// and an activation the same way.
	spell state.ObjID
	src   state.ObjID
	wait  bool
	// offer is XPAY5's offered-source set, read at the payment's first pose
	// (canon_offer.go). Empty means the payment showed no source list at all
	// (an activation gorge pays inside the priority answer), and then no offer
	// trailer is written and the follower has nothing to compare.
	offer string
}

// payOn reports whether the recorder is armed for this run (-pay-trace) and
// the engine has a log to read.
func (c *canonGame) payOn() bool { return c.payTrace && c.e != nil && c.e.L != nil }

// payBeginPlan marks the payment of a planned cast: the priority answer that
// submits the PaymentSelection (canon_decide.go) pays the plan's cost, and the
// plan says whether it expects mana activations at all (a {0} cost pays none).
func (c *canonGame) payBeginPlan(d *decision.Decision, pa *decision.PaymentAction, plan *decision.PaymentPlan) {
	if !c.payOn() || c.payMark.on || c.stopped {
		return
	}
	c.payMark = payMark{
		on:      true,
		at:      len(c.e.L.Events),
		payer:   d.Player,
		purpose: xcanon.Pack(xcanon.ActCast, c.ref(pa.Cast.Object), 0, 0, c.ownerFlags(pa.Cast.Object)),
		cost:    payCost(plan.Cost),
		// XPAY5: a plan decision offers plans, not a source list, so no offer set
		// is recorded here. A window the cast then opens fills one in
		// (payBeginWindow), and that is the set a follower can compare.
		spell: pa.Cast.Object,
		wait:  len(plan.Activations) > 0,
	}
}

// payBeginCast marks the payment of a cast the priority answer makes directly,
// with no plan (a {0} spell, or one no PaymentAction covers). The cost is
// unpriced here; a window the cast then opens fills it in (payBeginWindow).
func (c *canonGame) payBeginCast(d *decision.Decision, id state.ObjID) {
	if !c.payOn() || c.payMark.on || c.stopped {
		return
	}
	c.payMark = payMark{
		on:      true,
		at:      len(c.e.L.Events),
		payer:   d.Player,
		purpose: xcanon.Pack(xcanon.ActCast, c.ref(id), 0, 0, c.ownerFlags(id)),
		spell:   id,
		wait:    true,
	}
}

// payBeginAbility marks the payment of an activation answered from priority.
// Gorge pays an activation's cost inside that answer (it poses no mana window
// for an ability), so this is the only place its payment can be observed.
func (c *canonGame) payBeginAbility(d *decision.Decision, src state.ObjID) {
	if !c.payOn() || c.payMark.on || c.stopped {
		return
	}
	c.payMark = payMark{
		on:      true,
		at:      len(c.e.L.Events),
		payer:   d.Player,
		purpose: xcanon.Pack(xcanon.ActActivate, c.ref(src), 0, 0, c.ownerFlags(src)),
		src:     src,
		wait:    true,
	}
}

// payBeginWindow marks the payment a mana or tax window's answer makes: the
// auto-fill window and the fallback window, a block/attack tax, and the
// "unless" payment ask.
//
// A payment already in progress is not restarted -- the colour ask inside it, a
// tax's per-source asks, and a fallback to the manual window after a cast are
// all the same payment -- but a window that names a locked cost fills in one
// the mark had none for.
func (c *canonGame) payBeginWindow(d *decision.Decision) {
	if !c.payOn() || c.stopped {
		return
	}
	if d.ManaPayment != nil && c.payMark.on && c.payMark.cost == "" {
		c.payMark.cost = payCost(d.ManaPayment.Cost)
		if c.payMark.offer == "" {
			c.payMark.offer = offerText(c.offerOfOptions(d, offerUsable(d.ManaPayment.Cost)))
		}
		return
	}
	if c.payMark.on {
		return
	}
	m := payMark{on: true, at: len(c.e.L.Events), payer: d.Player, purpose: c.payPurpose()}
	if d.ManaPayment != nil {
		m.cost = payCost(d.ManaPayment.Cost)
		m.offer = offerText(c.offerOfOptions(d, offerUsable(d.ManaPayment.Cost)))
	} else {
		// A window with no readable cost (a "pay or else" ask): every type the
		// options can make, since the cost cannot rule any of them out.
		m.offer = offerText(c.offerOfOptions(d, 1<<offerTypes-1))
	}
	c.payMark = m
}

// payBeginUnless marks the payment an "unless" ask is about: the payer may pay
// a cost instead of the ability's effect. purpose() clears the cast/activation
// context for that ask (canon.go), so the payment belongs to no cast on the
// canonical surface and the record's purpose is 0, like a tax window's. A
// decline pays nothing and writes nothing.
func (c *canonGame) payBeginUnless(d *decision.Decision) {
	if d.ResumeKind != "mana_unless" || !c.payOn() || c.payMark.on || c.stopped {
		return
	}
	c.ctxAct, c.ctxSrc, c.ctxStackTop = 0, 0, 0
	c.payBeginWindow(d)
}

// payPurpose is grain rule 10's value for the cast or activation whose payment
// this is -- what canonGame.purpose reports for that cast's own choices
// (canon.go). A tax window that belongs to no cast carries 0.
func (c *canonGame) payPurpose() uint64 {
	if c.ctxAct == 0 || c.ctxSrc == 0 {
		return 0
	}
	return xcanon.Pack(c.ctxAct, c.ref(c.ctxSrc), 0, 0, c.ownerFlags(c.ctxSrc))
}

// paySettle ends the marked payment at the first decision posed after it, and
// writes its M record. d is the decision about to be answered, or nil when the
// game is over (a payment can be a game's last act).
//
// The payment is not over while the engine still asks about it (another mana
// window, a colour ask, a tax's next source), nor -- for a cast or activation
// that has not paid anything yet -- while the spell or ability is still being
// announced: it pays at CR 601.2g, after its modes, targets and X.
func (c *canonGame) paySettle(d *decision.Decision) {
	m := c.payMark
	if !m.on {
		return
	}
	if d != nil {
		if payAsksMana(d) {
			return
		}
		if m.wait && !c.payMoved(&m) && c.payStillComing(&m) {
			return
		}
	}
	c.payMark = payMark{}
	steps, moved, unknown := c.payRead(&m)
	if !moved {
		// Reversed or declined: nothing was paid, so there is nothing to
		// repeat and no record.
		return
	}
	cost := m.cost
	if cost == "" {
		cost = payCostFromUnits(c.payUnits)
	}
	c.line = xcanon.AppendPay(c.line[:0], xcanon.PayRec{
		Game:    c.game,
		K:       c.k,
		Seat:    uint8(m.payer),
		Purpose: m.purpose,
		N:       c.payOrdinal(),
		Steps:   string(steps),
		Cost:    cost,
		Pool:    c.payPool(m.payer),
		Offer:   m.offer,
	})
	c.emit()
	c.st.PayRecords++
	c.st.PayUnknown += unknown
}

// payOrdinal numbers the payments recorded at one canonical decision count:
// the n of the M grammar, counting from 0 within (game, k).
func (c *canonGame) payOrdinal() uint16 {
	if !c.payOrdSet || c.k != c.payOrdK {
		c.payOrdSet, c.payOrdK, c.payOrdN = true, c.k, 0
	} else {
		c.payOrdN++
	}
	return c.payOrdN
}

// payAsksMana reports whether d is itself an ask about a payment in progress:
// the announced mana window, a fallback to the manual window, a "mana" /
// "block_mana" / "attack_mana" choose (the window's per-ability asks, and the
// block and attack tax's own source asks), or an "unless" ask the payer's own
// mana ability raised while it is being paid.
func payAsksMana(d *decision.Decision) bool {
	if d.ManaPayment != nil || d.PaymentFallback != nil {
		return true
	}
	if d.Kind == decision.KModes {
		return d.ResumeKind == "mana_unless"
	}
	if d.Kind != decision.KChoose || len(d.Options) == 0 {
		return false
	}
	switch d.Options[0].Kind {
	case "mana", "block_mana", "attack_mana":
		return true
	}
	return false
}

// payStillComing reports whether the marked cast or activation is still being
// announced, so its payment has not happened yet: the spell is still on the
// stack, or an activated ability of the marked source still is.
func (c *canonGame) payStillComing(m *payMark) bool {
	if m.spell != 0 {
		o := c.e.G.Obj(m.spell)
		return o != nil && o.Zone == state.ZStack
	}
	if m.src == 0 {
		return false
	}
	for _, id := range c.e.G.Stack {
		if o := c.e.G.Obj(id); o != nil && o.Source == m.src &&
			state.StackKindOf(c.e.G, o) == state.StackKindActivated {
			return true
		}
	}
	return false
}

// payMoved reports whether anything has been paid since the mark: mana made or
// spent, life, or a card a cost moved. A cast whose payment has not started yet
// has none of these. It reads the same walk the record does, so "nothing paid
// yet" and "nothing to record" can never disagree.
func (c *canonGame) payMoved(m *payMark) bool {
	_, moved, _ := c.payRead(m)
	return moved
}

// payOwn reports whether the object an event names belongs to the payer: the
// only test available for the events that carry no Player (events.Tap and a
// cost's MoveZone). An object the game no longer holds belongs to nobody, so
// the part is read as the payer's own -- a payment is the only thing happening
// between the mark and its end, and a step that cannot be attributed is better
// written than dropped.
func (c *canonGame) payOwn(e *events.Event, payer state.PlayerID) bool {
	if o := c.e.G.Obj(e.Obj); o != nil {
		return o.Owner == payer
	}
	return true
}

// payCostMove reports whether a zone move is part of a cost: a card leaving a
// graveyard for exile (delve, CR 702.66a) or a permanent sacrificed (CR 701.3a).
func payCostMove(e *events.Event) bool {
	if e.From == state.ZGraveyard && e.To == state.ZExile {
		return true
	}
	return e.From == state.ZBattlefield && e.To == state.ZGraveyard
}

// payRead reads the events the payment produced and appends the M record's
// steps into the recorder's buffer, in activation order:
//
//   - a Tap followed by the ManaAdd(s) it made is one step "ref/WUBRGC";
//   - a Tap that made no mana is a non-mana part of the cost "~tap:ref"
//     (convoke, improvise, a tap cost);
//   - a graveyard-to-exile move is a delve cost "~exile:ref";
//   - a battlefield permanent that left for its owner's graveyard is a
//     sacrifice "~sac:ref" (CR 701.3a: the cost's own victim). A source whose
//     own mana ability's cost sacrifices THAT source keeps the mana of the
//     activation it is part of, and the sacrifice is written as a part after
//     that step: the ability is one activation (CR 605.3a), so ending the step
//     at the sacrifice would drop the mana the ability makes into "~unknown";
//   - life paid is "~life:N".
//
// Anything else the payer spent is "~unknown" and counted: a record that is
// incomplete must say so, never be silently short. moved reports whether the
// payment did anything at all.
//
// The read stops at the first Resolve event: a payment is made while its spell
// or ability is still on the stack, so a resolution in the slice means the
// payment is over and what follows belongs to the resolution, not the cost.
func (c *canonGame) payRead(m *payMark) (steps []byte, moved bool, unknown int) {
	c.psteps = c.psteps[:0]
	c.pparts = c.pparts[:0]
	c.payUnits = [6]int32{}
	var open state.ObjID
	var counts [6]int32
	var life int32
	sep := func() {
		if len(c.psteps) > 0 {
			c.psteps = append(c.psteps, ',')
		}
	}
	flush := func() {
		if open == 0 {
			return
		}
		r, ok := c.deal.ref(open)
		sep()
		switch {
		case !ok || r == xcanon.RefNone:
			c.psteps = append(c.psteps, "~unknown"...)
			unknown++
		case counts != [6]int32{}:
			c.psteps = payAppendStep(c.psteps, r, counts)
		default:
			// A Tap that made no mana: a convoke, improvise or tap cost.
			c.psteps = append(c.psteps, "~tap:"...)
			c.psteps = payAppendRef(c.psteps, r)
		}
		// The parts of the step that happened before its mana did (a source
		// sacrificed to pay for its own ability).
		c.psteps = append(c.psteps, c.pparts...)
		c.pparts = c.pparts[:0]
		open, counts = 0, [6]int32{}
	}
	drop := func() {
		sep()
		c.psteps = append(c.psteps, "~unknown"...)
		unknown++
	}
	for i := m.at; i < len(c.e.L.Events); i++ {
		e := &c.e.L.Events[i]
		// The declaration ends a tax's payment: the attackers' or blockers'
		// own taps that follow it are not part of the cost.
		if e.Kind == events.Resolve || e.Kind == events.DeclareAttackers || e.Kind == events.DeclareBlockers {
			break
		}
		// events.Tap and a cost's MoveZone carry no Player (only ManaAdd and
		// LifeChange name the seat), so a Tap counts when the permanent it
		// taps is the payer's and a move when the card that moved is;
		// everything else is filtered by the seat it names.
		switch e.Kind {
		case events.Tap:
			if !c.payOwn(e, m.payer) {
				continue
			}
			flush()
			open, moved = e.Obj, true
		case events.ManaAdd:
			if int(e.Player) != int(m.payer) {
				continue
			}
			switch {
			case e.Amount > 0:
				if open == 0 {
					// Mana from a source this log does not name.
					drop()
				} else {
					counts[payManaSlot(e.Counter)] += e.Amount
				}
				c.payUnits[payManaSlot(e.Counter)] += e.Amount
				moved = true
			case e.Amount < 0:
				moved = true
			}
		case events.LifeChange:
			if int(e.Player) != int(m.payer) {
				continue
			}
			if e.Amount < 0 {
				life += -e.Amount
				moved = true
			}
		case events.MoveZone:
			if !payCostMove(e) || !c.payOwn(e, m.payer) {
				continue
			}
			tag := "~sac:"
			if e.From == state.ZGraveyard {
				tag = "~exile:"
			}
			r, ok := c.deal.ref(e.Obj)
			if open != 0 && e.Obj == open && ok && r != xcanon.RefNone {
				// The source pays for its own ability: the step ends when its
				// mana has been counted, not here (see the doc comment).
				c.pparts = append(c.pparts, ',')
				c.pparts = append(c.pparts, tag...)
				c.pparts = payAppendRef(c.pparts, r)
				moved = true
				continue
			}
			flush()
			if ok && r != xcanon.RefNone {
				sep()
				c.psteps = append(c.psteps, tag...)
				c.psteps = payAppendRef(c.psteps, r)
			} else {
				drop()
			}
			moved = true
		}
	}
	flush()
	if life > 0 {
		sep()
		c.psteps = append(c.psteps, "~life:"...)
		c.psteps = strconv.AppendInt(c.psteps, int64(life), 10)
	}
	if len(c.psteps) == 0 {
		c.psteps = append(c.psteps, '-')
	}
	return c.psteps, moved, unknown
}

// payPool formats the payer's pool after the payment: six hex digits, one per
// mana type in W/U/B/R/G/C order, for the mana it may spend anywhere, and then
// -- only when the seat still holds restricted units -- a second group
// prefixed "r" for them (the M grammar's restricted group).
//
// Gorge tracks a batch's spend restriction in state.Player.RestrictedMana,
// whose Valid field names the restriction the batch's units carry (an empty
// Valid is a batch that only carries provenance, spendable anywhere). A
// restricted unit is therefore counted in the "r" group and taken out of the
// unrestricted one, so the two groups partition the pool.
func (c *canonGame) payPool(p state.PlayerID) string {
	var pool [6]int32
	var restricted [6]int32
	if int(p) < len(c.e.G.Players) {
		pl := &c.e.G.Players[p]
		pool = pl.Pool
		for i := range pl.RestrictedMana {
			b := &pl.RestrictedMana[i]
			if b.Valid == "" || b.Amount <= 0 {
				continue
			}
			restricted[payManaSlot(b.Color)] += b.Amount
		}
	}
	var b []byte
	any := false
	for i := 0; i < 6; i++ {
		free := pool[i] - restricted[i]
		if free < 0 {
			free = 0
		}
		b = payAppendNibble(b, free)
		any = any || restricted[i] > 0
	}
	if any {
		b = append(b, ',', 'r')
		for i := 0; i < 6; i++ {
			b = payAppendNibble(b, restricted[i])
		}
	}
	return string(b)
}

// payCost formats a locked cost as the M grammar's "gg/WUBRGC": two hex digits
// of generic, then the six colour counts.
func payCost(cost decision.PaymentCost) string {
	b := make([]byte, 0, 9)
	b = payAppendNibble(b, int32(cost.Generic/16))
	b = payAppendNibble(b, int32(cost.Generic%16))
	b = append(b, '/')
	for i := 0; i < 6; i++ {
		b = payAppendNibble(b, int32(cost.Mana[i]))
	}
	return string(b)
}

// payCostFromUnits names a payment's amount when the ask carried no locked cost
// (a window on an unpriced cost): the units the payment moved, as generic mana.
// Such an ask is a "{N}: pay or else" tax, whose amount is generic by
// construction.
func payCostFromUnits(units [6]int32) string {
	var total int32
	for i := range units {
		total += units[i]
	}
	b := make([]byte, 0, 9)
	b = payAppendNibble(b, total/16)
	b = payAppendNibble(b, total%16)
	return string(append(b, "/000000"...))
}

// payAppendStep appends one mana step "RRRR/WUBRGC".
func payAppendStep(dst []byte, ref uint16, counts [6]int32) []byte {
	dst = payAppendRef(dst, ref)
	dst = append(dst, '/')
	for i := 0; i < 6; i++ {
		dst = payAppendNibble(dst, counts[i])
	}
	return dst
}

// payAppendRef appends a canonical object ref as four lower-case hex digits.
func payAppendRef(dst []byte, ref uint16) []byte {
	const digits = "0123456789abcdef"
	for shift := 12; shift >= 0; shift -= 4 {
		dst = append(dst, digits[(ref>>uint(shift))&0x0F])
	}
	return dst
}

// payAppendNibble appends one mana count as a single hex digit. The M grammar
// gives each count one hex digit, so a count past 15 is written as f: a
// saturating digit is a wrong count, a wrapped one is a wrong payment.
func payAppendNibble(dst []byte, v int32) []byte {
	const digits = "0123456789abcdef"
	if v < 0 {
		v = 0
	}
	if v > 15 {
		v = 15
	}
	return append(dst, digits[v])
}

// payManaSlot is the pool slot a ManaAdd counter credits, mirroring events'
// own manaAddSlot: a snow "S<colour>", a typed "<Tag><colour>", the composed
// snow-artifact "SArtifact<colour>", a bare WUBRGC letter, or colourless for
// the empty default.
func payManaSlot(counter string) int {
	if len(counter) == 2 && counter[0] == 'S' {
		return state.ManaIndex(counter[1])
	}
	if _, slot, ok := state.TypedManaCounter(counter); ok {
		return slot
	}
	if slot, ok := state.SnowTypedCounter(counter); ok {
		return slot
	}
	if counter != "" {
		return state.ManaIndex(counter[0])
	}
	return state.MC
}

// payHeader is the trace header's pay key: "follow" on a follower run, "lead"
// on a recording run, and empty (no key at all) otherwise, so a run without
// either flag writes a header byte-identical to the older format.
func payHeader(on, follow bool) string {
	switch {
	case follow:
		return xcanon.PayFollow
	case on:
		return xcanon.PayLead
	}
	return ""
}

// The canonical decisions of the canonical-policy row: how each gorge
// decision becomes canonical options, and how the chosen option answers it
// (see canon.go for the grain rules).
package main

import (
	"fmt"
	"sort"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

func (c *canonGame) unencodable(format string, args ...any) {
	c.stop(xcanon.ClassUnencodable, fmt.Sprintf(format, args...))
}

// handle poses and answers one gorge decision that is not internal.
func (c *canonGame) handle(d *decision.Decision) {
	if c.trigAnswer(d) || c.shapePick(d) {
		return
	}
	if resolutionMay(d) {
		c.mayYesNo(d)
		return
	}
	switch d.Kind {
	case decision.KPriority:
		if c.shapeStep(d) {
			return
		}
		c.addShapeCasts(d)
		c.priority(d)
	case decision.KAttackers:
		c.attackers(d)
	case decision.KBlockers:
		c.blockers(d)
	case decision.KMulligan:
		c.mulligan(d)
	case decision.KTriggerOrder:
		c.triggerOrder(d)
	case decision.KCommanderZone:
		c.yesNo(d, "command_zone", "leave")
	case decision.KTriggerOptional:
		c.yesNo(d, "yes", "no")
	case decision.KTarget:
		// DivideTotal (CR 601.2d) is informational: it announces the division
		// the cast's own "divide" ask poses next, which is a DIVISION sequence.
		c.pickList(d, func(i int) (uint64, bool) {
			o := &d.Options[i]
			if o.Obj == 0 {
				return xcanon.Pack(xcanon.ActTarget, 0, xcanon.SeatRef(uint8(o.Player)), 0, 0), true
			}
			return xcanon.Pack(xcanon.ActTarget, 0, c.ref(o.Obj), 0, c.ownerFlags(o.Obj)), true
		})
	case decision.KModes:
		if wardElection(d) {
			c.unlessModes(d)
			return
		}
		c.payBeginUnless(d)
		c.pickList(d, func(i int) (uint64, bool) {
			o := &d.Options[i]
			if o.Kind == "discard" {
				return xcanon.Pack(xcanon.ActPick, c.ref(o.Obj), 0, 0, c.ownerFlags(o.Obj)), true
			}
			x := modeOrdinal(d, o)
			if x < 0 || x > 0xFFFF {
				return 0, false
			}
			return xcanon.Pack(xcanon.ActMode, 0, 0, uint16(x), 0), true
		})
	case decision.KChoose:
		c.choosing(d)
	case decision.KArrange:
		c.arrange(d)
	default:
		c.unencodable("%s decision has no canonical form", d.Kind)
	}
}

// yesNo poses a two-way ask: the yes option and the no option.
func (c *canonGame) yesNo(d *decision.Decision, yes, no string) {
	var cands []cand
	for i := range d.Options {
		switch d.Options[i].Kind {
		case yes:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActYes, 0, 0, 0, 0), idx: i})
		case no:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNo, 0, 0, 0, 0), idx: i})
		case "trigger_cost_pay_manual":
			// Paying by hand is the manual tap path, never an option.
		default:
			c.unencodable("%s decision with an option of kind %q", d.Kind, d.Options[i].Kind)
			return
		}
	}
	if ch, ok := c.pose(d, xcanon.KindChoose, c.purpose(d), cands); ok {
		if c.resPayElect(d, ch.idx) {
			return
		}
		c.choose(d, ch.idx)
	}
}

// unless poses CR 118.12's "unless you pay" election as the contract's UNLESS
// pair: PAY for gorge's "unless" option and DECLINE for "ordinary" (the
// "discard two cards unless you discard an artifact card" election of
// CR 701.9b). The payment a PAY leads to is the engine's own payment window,
// which the canonical payment decisions already cover.
func (c *canonGame) unless(d *decision.Decision) {
	var cands []cand
	for i := range d.Options {
		switch d.Options[i].Kind {
		case "unless":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPay, 0, 0, 0, 0), idx: i})
		case "ordinary":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDecline, 0, 0, 0, 0), idx: i})
		default:
			c.unencodable("unless decision with an option of kind %q", d.Options[i].Kind)
			return
		}
	}
	if ch, ok := c.pose(d, xcanon.KindUnless, c.purpose(d), cands); ok {
		c.choose(d, ch.idx)
	}
}

// choosing is a KChoose ask, by the kind its options share.
func (c *canonGame) choosing(d *decision.Decision) {
	if len(d.Options) == 0 {
		c.unencodable("choose decision without options")
		return
	}
	switch kind := d.Options[0].Kind; kind {
	case "yes", "no":
		c.yesNo(d, "yes", "no")
	case "trigger_cost_pay", "trigger_cost_decline":
		c.yesNo(d, "trigger_cost_pay", "trigger_cost_decline")
	case "unless", "ordinary":
		c.unless(d)
	case "division":
		c.division(d)
	case "divide":
		c.divide(d)
	case "type":
		c.chooseType(d)
	case "color", "dungeon", "room":
		// An enumerated value: the ordinal of the option, as a mode.
		c.pickList(d, func(i int) (uint64, bool) {
			o := &d.Options[i]
			if o.Index < 0 || o.Index > 0xFFFF {
				return 0, false
			}
			return xcanon.Pack(xcanon.ActMode, 0, 0, uint16(o.Index), 0), true
		})
	case "gift_decline", "gift_promise":
		c.giftPromise(d)
	case "altaddcost":
		c.altAddCost(d)
	case "x":
		c.pickList(d, func(i int) (uint64, bool) {
			a := d.Options[i].Amount
			if a < 0 || a > 0xFFFF {
				return 0, false
			}
			return xcanon.Pack(xcanon.ActNumber, 0, 0, uint16(a), 0), true
		})
	case "discard", "sacrifice", "exile", "keep", "search", "dig", "hideaway", "hand_move", "tapcost", "clone", "hidden_pick":
		c.pickList(d, func(i int) (uint64, bool) {
			o := &d.Options[i]
			if o.Obj == 0 {
				return 0, false
			}
			return xcanon.Pack(xcanon.ActPick, c.ref(o.Obj), 0, 0, c.ownerFlags(o.Obj)), true
		})
	case "activate":
		if !c.shapeWindow(d) {
			c.unencodable("choose decision of kind %q", kind)
		}
	default:
		if !c.flexPip(d, kind) {
			c.unencodable("choose decision of kind %q", kind)
		}
	}
}

// giftPromise poses CR 702.174a's gift promise as a spell is cast: DECLINE for
// "don't promise a gift" and one TARGET of the opponent's seat per promise, the
// list gaussian's CHOOSE 0 and CHOOSE seat+1 encode to.
func (c *canonGame) giftPromise(d *decision.Decision) {
	cands := make([]cand, 0, len(d.Options))
	for i := range d.Options {
		switch d.Options[i].Kind {
		case "gift_decline":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDecline, 0, 0, 0, 0), idx: i})
		case "gift_promise":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActTarget, 0, xcanon.SeatRef(uint8(d.Options[i].Player)), 0, 0), idx: i})
		default:
			c.unencodable("gift decision with an option of kind %q", d.Options[i].Kind)
			return
		}
	}
	if ch, ok := c.pose(d, xcanon.KindChoose, c.purpose(d), cands); ok {
		c.choose(d, ch.idx)
	}
}

// division poses gorge's single per-attacker damage-division ask as the
// contract's DIVISION sequence (CR 510.1c): one ASSIGN decision per point of
// the damage, each offering the recipients in canonical ref order, and the
// picks' counts over the engine's own recipient order ARE the split. Gorge
// offers one option per nonnegative composition of the total, Amount the first
// recipient's share and the options in lexicographic order of the shares, so
// the chosen counts' rank names the gorge option.
func (c *canonGame) division(d *decision.Decision) {
	if len(d.Options) == 0 {
		c.unencodable("division decision without options")
		return
	}
	if c.divisionInOrder(d) {
		return
	}
	if recips, splits, ok := c.e.PendingCombatDivision(); ok {
		c.divisionTable(d, recips, splits)
		return
	}
	recipients, ok := c.divisionRecipients(d.Options[0].Obj)
	if !ok {
		c.unencodable("division decision: object %d has no damage recipients", d.Options[0].Obj)
		return
	}
	total := 0
	for i := range d.Options {
		if a := d.Options[i].Amount; a > total {
			total = a
		}
	}
	if total < 1 {
		// No damage to divide: the ask's one option (every recipient at 0) is
		// the answer, and no point is a canonical decision.
		c.choose(d, 0)
		return
	}
	if got := compositionCount(total, len(recipients)); got != len(d.Options) {
		c.unencodable("division decision of %d options does not split %d damage over %d recipients",
			len(d.Options), total, len(recipients))
		return
	}
	// Every point offers every recipient: ASSIGN codes sort by ref, so the
	// option list is the recipients in canonical ref order on each decision.
	cands := make([]cand, 0, len(recipients))
	for i, id := range recipients {
		cands = append(cands, cand{code: xcanon.Pack(xcanon.ActAssign, 0, c.ref(id), 0, c.ownerFlags(id)), idx: i})
	}
	if c.stopped {
		return
	}
	shares := make([]int, len(recipients))
	for point := 0; point < total; point++ {
		ch, ok := c.pose(d, xcanon.KindDivision, c.purpose(d), cands)
		if !ok {
			return
		}
		shares[ch.idx]++
	}
	c.choose(d, splitRank(shares, total))
}

// divide poses CR 601.2d's division among the targets of a cast or an ability
// as the same DIVISION sequence: each target takes one point first, and the
// ask's Min == Max are the points above that floor, one ASSIGN decision per
// such point over the targets in canonical ref order. The gorge answer is one
// option index per pick -- the ask is Repeatable, so a repeated index adds
// another point to that target.
func (c *canonGame) divide(d *decision.Decision) {
	if d.Min <= 0 || d.Min != d.Max {
		c.unencodable("divide decision with Min %d and Max %d has no point count", d.Min, d.Max)
		return
	}
	cands := make([]cand, 0, len(d.Options))
	for i := range d.Options {
		o := &d.Options[i]
		if o.Obj == 0 {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActAssign, 0, xcanon.SeatRef(uint8(o.Player)), 0, 0), idx: i})
			continue
		}
		cands = append(cands, cand{code: xcanon.Pack(xcanon.ActAssign, 0, c.ref(o.Obj), 0, c.ownerFlags(o.Obj)), idx: i})
	}
	if c.stopped {
		return
	}
	picks := make([]int, 0, d.Min)
	for point := 0; point < d.Min; point++ {
		ch, ok := c.pose(d, xcanon.KindDivision, c.purpose(d), cands)
		if !ok {
			return
		}
		picks = append(picks, ch.idx)
	}
	c.choose(d, picks...)
}

// divisionRecipients is what a damage division goes to, in the engine's own
// order: a band blocker's blocked attackers, otherwise the damage-dealer's
// live blockers (gorge's divisionRecipients, read off the state the ask was
// posed in). False when the object has no recipient at all.
func (c *canonGame) divisionRecipients(id state.ObjID) ([]state.ObjID, bool) {
	o := c.e.G.Obj(id)
	if o == nil {
		return nil, false
	}
	if o.IsBlocking && !o.IsAttacking {
		var attackers []state.ObjID
		for _, aid := range c.e.G.Zone(state.ZBattlefield, c.e.G.Active) {
			a := c.e.G.Obj(aid)
			if a == nil || !a.IsAttacking {
				continue
			}
			for _, bid := range a.BlockedBy {
				if bid == id {
					if b := c.e.G.Obj(bid); b != nil && b.Zone == state.ZBattlefield {
						attackers = append(attackers, aid)
					}
					break
				}
			}
		}
		if len(attackers) > 1 {
			return attackers, true
		}
	}
	var blockers []state.ObjID
	for _, bid := range o.BlockedBy {
		if b := c.e.G.Obj(bid); b != nil && b.Zone == state.ZBattlefield {
			blockers = append(blockers, bid)
		}
	}
	return blockers, len(blockers) > 0
}

// maxDivisionOptions is the option cap both engines apply to one division ask:
// gorge's rules.Config.MaxDivisionOptions is set to it (canon.go), so a large
// division is asked, not assigned (CR 510.1c).
const maxDivisionOptions = 1 << 20

// compositionCount is C(p+n-1, n-1): the number of ways p damage divides
// among n recipients, saturating above the engines' option cap.
func compositionCount(p, n int) int {
	if n <= 1 {
		return 1
	}
	if p < 0 {
		return 0
	}
	k := n - 1
	total := p + k
	if k > total-k {
		k = total - k
	}
	res := 1
	for i := 1; i <= k; i++ {
		res = res * (total - k + i) / i
		if res > maxDivisionOptions {
			return maxDivisionOptions + 1
		}
	}
	return res
}

// splitRank is the lexicographic rank of shares among the compositions of
// total, the order both engines enumerate a division's options in.
func splitRank(shares []int, total int) int {
	rank, rem := 0, total
	for i := 0; i < len(shares)-1; i++ {
		for v := 0; v < shares[i]; v++ {
			rank += compositionCount(rem-v, len(shares)-i-1)
		}
		rem -= shares[i]
	}
	return rank
}

// budget tracks the cumulative budgets a decision may carry: MaxSum and
// MaxSum2 over Option.Value and Value2 (an attack tax, a total mana value),
// and PayerLife over the options' life charges.
type budget struct {
	d         *decision.Decision
	sum, sum2 int
	life      int
}

func lifeCharge(o *decision.Option) int { return o.CostLife + 2*o.CostPhyrexian }

func (b *budget) admits(o *decision.Option) bool {
	if b.d.HasBudget() && b.sum+o.Value > b.d.MaxSum {
		return false
	}
	if b.d.HasBudget2() && b.sum2+o.Value2 > b.d.MaxSum2 {
		return false
	}
	return lifeCharge(o) == 0 || b.life+lifeCharge(o) <= int(b.d.PayerLife)
}

func (b *budget) take(o *decision.Option) {
	b.sum += o.Value
	b.sum2 += o.Value2
	b.life += lifeCharge(o)
}

// pickList poses a multi-pick ask as one canonical decision per pick: every
// option not yet taken (and admitted by its exclusivity group), plus done
// once the minimum is met. The picks, in order, answer the gorge decision.
func (c *canonGame) pickList(d *decision.Decision, mk func(i int) (uint64, bool)) {
	limit := d.Max
	if limit <= 0 || limit > len(d.Options) {
		limit = len(d.Options)
	}
	var chosen []int
	taken := make([]bool, len(d.Options))
	var used map[string]int
	bud := budget{d: d}
	for len(chosen) < limit && !c.stopped {
		var cands []cand
		for i := range d.Options {
			o := &d.Options[i]
			if taken[i] || o.Kind == "concede" {
				continue
			}
			if (o.Group != "" && !d.GroupAdmits(used, o.Group)) || !bud.admits(o) {
				continue
			}
			code, ok := mk(i)
			if !ok {
				c.unencodable("%s decision: option %d has no canonical form", d.Kind, i)
				return
			}
			cands = append(cands, cand{code: code, idx: i})
		}
		if len(cands) == 0 {
			break
		}
		// DONE ends the picks once the minimum count and the cumulative
		// floor (Decision.MinSum, a crew's total power, CR 702.122a) are met.
		if len(chosen) >= d.Min && (d.MinSum <= 0 || bud.sum >= d.MinSum || (d.AllowNone && len(chosen) == 0)) {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDone, 0, 0, 0, 0), idx: -1})
		}
		ch, ok := c.pose(d, xcanon.KindChoose, c.purpose(d), cands)
		if !ok {
			return
		}
		if ch.idx < 0 {
			break
		}
		taken[ch.idx] = true
		bud.take(&d.Options[ch.idx])
		chosen = append(chosen, ch.idx)
		if g := d.Options[ch.idx].Group; g != "" {
			if used == nil {
				used = map[string]int{}
			}
			used[g]++
		}
	}
	if !c.stopped {
		c.choose(d, chosen...)
	}
}

// arrange poses a library-arranging ask (KArrange; CR 701.22 scry, CR 701.25
// surveil) as the contract's two ARRANGE phases: one decision per card in
// ascending canonical ref naming the destination that card may take (TOP, or
// pile B's BOTTOM / GRAVEYARD), then one decision per position of the kept
// cards, a NEXT_ON_TOP pick, the last position elided. Returns the gorge answer
// -- pile A, the kept options in the order the picks gave them -- and false once
// the game stopped.
//
// Gorge's Min/Max bound pile A, so a card is offered TOP only while pile A has
// room and its pile-B destination only while the cards still to ask can meet
// Min; a destination the bounds force is the decision's one option and elides.
// A pile B that stays in the library ("", "top") has no destination in the
// contract, so only a full order (pile B empty, Min == Max == every card) is
// encodable there; the all-to-bottom kinds ("hideaway_bottom", "dig_bottom")
// take their answer order at the BOTTOM, which the kept-cards phase cannot
// name. Everything else stops unencodable with the kind named.
func (c *canonGame) arrange(d *decision.Decision) ([]int, bool) {
	n := len(d.Options)
	pile := ""
	for i := range d.Options {
		kind := d.Options[i].Kind
		if i == 0 {
			pile = kind
		} else if kind != pile {
			c.unencodable("arrange decision with pile B kinds %q and %q", pile, kind)
			return nil, false
		}
	}
	if n == 0 {
		// Nothing to arrange: no decision (CR 701.22b, an empty library).
		c.choose(d)
		return nil, !c.stopped
	}
	var away uint8
	switch pile {
	case "bottom":
		away = xcanon.ActBottom
	case "graveyard":
		away = xcanon.ActGraveyard
	case "", "top":
		// Pile B stays in the library beneath pile A, which is no destination
		// the contract has: only a full order (pile B empty) is encodable, and
		// then every card's destination is TOP and phase one elides for each.
		if d.Min != n || d.Max != n {
			c.unencodable("arrange decision with pile B %q and a non-empty pile B has no canonical form", pile)
			return nil, false
		}
	default:
		c.unencodable("arrange decision with pile B %q has no canonical form", pile)
		return nil, false
	}
	// The cards in ascending canonical ref, each carrying the gorge option it
	// is, so the phases below never re-read the ask.
	type card struct {
		opt int
		ref uint16
		own uint8
	}
	cards := make([]card, 0, n)
	for i := range d.Options {
		o := &d.Options[i]
		if o.Obj == 0 {
			c.unencodable("arrange decision: option %d names no card", i)
			return nil, false
		}
		cards = append(cards, card{opt: i, ref: c.ref(o.Obj), own: c.ownerFlags(o.Obj)})
	}
	if c.stopped {
		return nil, false
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].ref != cards[j].ref {
			return cards[i].ref < cards[j].ref
		}
		return cards[i].opt < cards[j].opt
	})
	// Phase one: the destination of each card, in ref order. A card is offered
	// TOP while pile A has room, and its pile-B destination while the cards
	// still to ask can meet Min; a forced destination is the one option.
	kept := make([]card, 0, n)
	for at, cd := range cards {
		cands := make([]cand, 0, 2)
		if len(kept) < d.Max {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActTop, cd.ref, 0, 0, cd.own), idx: cd.opt})
		}
		if away != 0 && len(kept)+n-at-1 >= d.Min {
			cands = append(cands, cand{code: xcanon.Pack(away, cd.ref, 0, 0, cd.own), idx: cd.opt})
		}
		ch, ok := c.pose(d, xcanon.KindArrange, c.purpose(d), cands)
		if !ok {
			return nil, false
		}
		if xcanon.Unpack(ch.code).Act == xcanon.ActTop {
			kept = append(kept, cd)
		}
	}
	// Phase two: the kept cards' order, one position per decision, the last
	// position elided -- the only card left takes it.
	order := make([]int, 0, len(kept))
	placed := make([]bool, len(kept))
	for pos := 0; pos < len(kept); pos++ {
		if pos == len(kept)-1 {
			for i, was := range placed {
				if !was {
					order = append(order, kept[i].opt)
				}
			}
			break
		}
		cands := make([]cand, 0, len(kept)-pos)
		for i, cd := range kept {
			if placed[i] {
				continue
			}
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNextOnTop, cd.ref, 0, 0, cd.own), idx: i})
		}
		ch, ok := c.pose(d, xcanon.KindArrange, c.purpose(d), cands)
		if !ok {
			return nil, false
		}
		placed[ch.idx] = true
		order = append(order, kept[ch.idx].opt)
	}
	c.choose(d, order...)
	return order, true
}

// triggerOrder places the simultaneous triggers one per decision; the first
// placed is first in gorge's order (and resolves last). A placement's options
// are the triggers not placed yet, so the occurrence number in ORDER's x counts
// over THAT list, per source, from 0: an occurrence is the position among the
// options the decision offers (canon grain rules 3 and 6), which is also how
// gaussian numbers them. Counting over every option of the ask instead would
// skip a value after a placement (three triggers of one source leave 0 and 2,
// not 0 and 1).
func (c *canonGame) triggerOrder(d *decision.Decision) {
	c.ctxAct, c.ctxSrc = 0, 0
	remaining := make([]int, len(d.Options))
	for i := range d.Options {
		remaining[i] = i
	}
	var order []int
	plan := c.trigPlanBegin()
	for len(remaining) > 0 && !c.stopped {
		cands := make([]cand, 0, len(remaining))
		occ := make(map[uint16]uint16, len(remaining))
		for _, i := range remaining {
			o := &d.Options[i]
			r := c.ref(o.Obj)
			n := occ[r]
			occ[r] = n + 1
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActOrder, r, 0, n, c.ownerFlags(o.Obj)), idx: i})
		}
		c.orderPlaced = len(order)
		ch, ok := c.pose(d, xcanon.KindOrder, 0, cands)
		c.orderPlaced = 0
		if !ok {
			return
		}
		order = append(order, ch.idx)
		for j, i := range remaining {
			if i == ch.idx {
				remaining = append(remaining[:j], remaining[j+1:]...)
				break
			}
		}
		c.planPlacement(d, plan, order, remaining)
	}
	if !c.stopped {
		c.choose(d, order...)
	}
}

func (c *canonGame) mulligan(d *decision.Decision) {
	c.ctxAct, c.ctxSrc = 0, 0
	var cands []cand
	for i := range d.Options {
		switch d.Options[i].Kind {
		case "keep":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActKeep, 0, 0, 0, 0), idx: i})
		case "mulligan":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMulligan, 0, 0, 0, 0), idx: i})
		default:
			c.unencodable("mulligan decision with an option of kind %q", d.Options[i].Kind)
			return
		}
	}
	if ch, ok := c.pose(d, xcanon.KindMulligan, 0, cands); ok {
		c.choose(d, ch.idx)
	}
}

// attackerOptions groups the options of an attack or block declaration by
// creature, in ascending ref.
type creatureOpts struct {
	obj  state.ObjID
	ref  uint16
	opts []int
}

func (c *canonGame) byCreature(d *decision.Decision) []creatureOpts {
	var out []creatureOpts
	at := map[state.ObjID]int{}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind == "concede" || o.Obj == 0 {
			continue
		}
		j, ok := at[o.Obj]
		if !ok {
			j = len(out)
			at[o.Obj] = j
			out = append(out, creatureOpts{obj: o.Obj, ref: c.ref(o.Obj)})
		}
		out[j].opts = append(out[j].opts, i)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ref < out[j].ref })
	return out
}

// attackers asks one creature at a time: attack a defender, or not.
func (c *canonGame) attackers(d *decision.Decision) {
	c.ctxAct, c.ctxSrc = 0, 0
	c.declCached = false
	defer func() { c.declCached = false }()
	var picks []int
	var declared []xcanon.Pick
	var used map[string]int
	bud := budget{d: d}
	for _, cr := range c.byCreature(d) {
		var cands []cand
		required := false
		for _, i := range cr.opts {
			o := &d.Options[i]
			required = required || o.Required
			if (d.Max > 0 && len(picks) >= d.Max) || (o.Group != "" && !d.GroupAdmits(used, o.Group)) || !bud.admits(o) {
				continue
			}
			def, flags := xcanon.SeatRef(uint8(o.Player)), uint8(0)
			if o.Battle != 0 {
				def, flags = c.ref(o.Battle), c.ownerFlags(o.Battle)
			}
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActAttack, cr.ref, def, 0, flags), idx: i})
		}
		if !required || len(cands) == 0 {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNoAttack, cr.ref, 0, 0, 0), idx: -1})
		}
		ch, ok := c.poseDeclared(d, xcanon.KindAttack, 0, cands, declared)
		if !ok {
			return
		}
		if ch.idx >= 0 {
			bud.take(&d.Options[ch.idx])
			picks = append(picks, ch.idx)
			if g := d.Options[ch.idx].Group; g != "" {
				if used == nil {
					used = map[string]int{}
				}
				used[g]++
			}
			u := xcanon.Unpack(ch.code)
			declared = append(declared, xcanon.Pick{Creature: u.A, Other: u.B})
		}
	}
	c.choose(d, picks...)
}

// blockers poses the block declaration as one pick list: a BLOCK (blocker,
// attacker) option for every pair legal now, then DONE while the declaration can
// close (issue #3117; gaussian's combat::block lists the same). A pick takes the
// pair and poses the list again; DONE ends it. The pairs legal now are the block
// options of the creatures not yet picked, inside d.Max, the payer's budget and
// the used exclusivity groups. DONE is offered unless a creature with a BlockMust
// duty (CR 509.1c) still has an admissible block, or an attacker holds fewer
// blockers than its CR 509.1a floor (MinBlockers; 2 for Menace, CR 702.110b): a
// list that cannot close there (a lone Menace blocker) has no DONE and ends the
// trace, as the engine would refuse the declaration.
func (c *canonGame) blockers(d *decision.Decision) {
	c.ctxAct, c.ctxSrc = 0, 0
	c.declCached = false
	defer func() { c.declCached = false }()
	var picks []int
	var declared []xcanon.Pick
	var used map[string]int
	bud := budget{d: d}
	creatures := c.byCreature(d)
	minB := blockMinimums(d, c.e)
	assigned := map[state.ObjID]int{}
	picked := map[state.ObjID]bool{}
	for {
		var cands []cand
		duty := false
		for _, cr := range creatures {
			if picked[cr.obj] {
				continue
			}
			flags := c.ownerFlags(cr.obj)
			must, any := false, false
			for _, i := range cr.opts {
				o := &d.Options[i]
				must = must || o.BlockMust
				if (d.Max > 0 && len(picks) >= d.Max) || (o.Group != "" && !d.GroupAdmits(used, o.Group)) || !bud.admits(o) {
					continue
				}
				// A pair onto an unblocked attacker with a floor above one is
				// listed only while another creature not yet picked may also
				// block it (CR 702.111b, 509.1b; gaussian's can_block).
				if assigned[o.Attacker] == 0 && minB[o.Attacker] >= 2 && !c.otherMayBlock(creatures, picked, cr.obj, o.Attacker, d) {
					continue
				}
				any = true
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActBlock, cr.ref, c.ref(o.Attacker), 0, flags), idx: i})
			}
			duty = duty || (must && any)
		}
		// An attacker holding fewer blockers than its floor takes the seat's
		// next block and the seat cannot finish before it (CR 702.111b): the
		// engine lists only that attacker's pairs then (gaussian's
		// combat::block owed_menace), so the other pairs leave the list.
		short := false
		for atk, n := range assigned {
			short = short || n < minB[atk]
		}
		if short {
			kept := cands[:0]
			for _, cd := range cands {
				atk := d.Options[cd.idx].Attacker
				if cd.idx >= 0 && assigned[atk] > 0 && assigned[atk] < minB[atk] {
					kept = append(kept, cd)
				}
			}
			cands = kept
		}
		if !duty && !short {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDone, 0, 0, 0, 0), idx: -1})
		}
		ch, ok := c.poseDeclared(d, xcanon.KindBlock, 0, cands, declared)
		if !ok {
			return
		}
		if ch.idx < 0 {
			break
		}
		o := &d.Options[ch.idx]
		bud.take(o)
		assigned[o.Attacker]++
		picked[o.Obj] = true
		picks = append(picks, ch.idx)
		if g := o.Group; g != "" {
			if used == nil {
				used = map[string]int{}
			}
			used[g]++
		}
		u := xcanon.Unpack(ch.code)
		declared = append(declared, xcanon.Pick{Creature: u.A, Other: u.B})
	}
	c.choose(d, picks...)
}

// otherMayBlock reports whether a creature other than self, not yet picked, has
// a block option onto atk (pair legality only, not the budget).
func (c *canonGame) otherMayBlock(creatures []creatureOpts, picked map[state.ObjID]bool, self, atk state.ObjID, d *decision.Decision) bool {
	for _, cr := range creatures {
		if cr.obj == self || picked[cr.obj] {
			continue
		}
		for _, i := range cr.opts {
			if d.Options[i].Attacker == atk {
				return true
			}
		}
	}
	return false
}

// blockMinimums is, per attacker, the CR 509.1a floor on how many creatures
// must block it: the largest MinBlockers its block options declare, and 2 for a
// Menace attacker (CR 702.110b), which the engine enforces whether or not the
// ask publishes the bound on the wire.
func blockMinimums(d *decision.Decision, e *rules.Engine) map[state.ObjID]int {
	out := map[state.ObjID]int{}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Attacker == 0 {
			continue
		}
		if o.MinBlockers > out[o.Attacker] {
			out[o.Attacker] = o.MinBlockers
		}
		if out[o.Attacker] < 2 && e != nil && e.G != nil && e.G.Obj(o.Attacker) != nil && e.HasKeyword(o.Attacker, "Menace") {
			out[o.Attacker] = 2
		}
	}
	return out
}

// abilityOrdinal is the position of the option's ability among the object's
// printed non-mana activated abilities.
func (c *canonGame) abilityOrdinal(o *decision.Option) (uint16, bool) {
	obj := c.e.G.Obj(o.Obj)
	if obj == nil || o.Ability < 0 || o.Keyword != "" {
		return 0, false
	}
	n := 0
	for i := 0; i < o.Ability; i++ {
		pa, ok := obj.PileAbilityAt(i)
		if !ok || pa.SA.Kind != "AB" || cards.IsManaAbilitySA(pa.SA) {
			continue
		}
		n++
	}
	return uint16(n), true
}

// kickedMode reports whether a cast's Mode is the one-kicker cast, which the
// contract lists as its own option (xcanon.FlagKicked, CR 601.2b, 702.33a);
// the per-part kickers of an and/or kicker are not (they stay the plain code).
func kickedMode(mode string) bool { return mode == "kicked" }

// castCode is the canonical code of a cast: the plain code, plus FlagKicked
// for the kicked cast gorge lists as a second cast option.
func castCode(ref, x uint16, kicked bool, owner uint8) uint64 {
	if kicked {
		owner |= xcanon.FlagKicked
	}
	return xcanon.Pack(xcanon.ActCast, ref, 0, x, owner)
}

// priority poses the priority decision: pass, play a land, cast through an
// auto-pay plan (or directly for uncovered casts such as {0}-cost spells), or
// activate a non-mana ability.
func (c *canonGame) priority(d *decision.Decision) {
	c.ctxAct, c.ctxSrc = 0, 0
	c.e.EnsurePaymentActions()
	c.addKickedCasts(d)
	type castKey struct {
		obj    state.ObjID
		x      uint16
		kicked bool
	}
	var coveredOpt map[int]bool
	var coveredCast map[castKey]bool
	var cands []cand
	for i := range d.PaymentActions {
		pa := &d.PaymentActions[i]
		x := uint16(pa.Cast.Face)
		if pa.BaseOptionIndex != nil && x == 0 {
			if b := *pa.BaseOptionIndex; b >= 0 && b < len(d.Options) {
				x = uint16(d.Options[b].AltCostIndex)
			}
		}
		kicked := kickedMode(pa.Cast.Mode)
		// Record the coverage of every PaymentAction first: an action with no
		// plan pays nothing, so the option it covers is not offered directly
		// either (XP-1314 #23).
		if pa.BaseOptionIndex != nil {
			if coveredOpt == nil {
				coveredOpt = map[int]bool{}
			}
			coveredOpt[*pa.BaseOptionIndex] = true
		}
		if coveredCast == nil {
			coveredCast = map[castKey]bool{}
		}
		coveredCast[castKey{obj: pa.Cast.Object, x: x, kicked: kicked}] = true
		if len(pa.Plans) == 0 {
			continue
		}
		cands = append(cands, cand{code: castCode(c.ref(pa.Cast.Object), x, kicked, c.ownerFlags(pa.Cast.Object)), idx: -1, aux: i})
	}
	for i := range d.Options {
		o := &d.Options[i]
		switch o.Kind {
		case "pass":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPass, 0, 0, 0, 0), idx: i})
		case "play_land":
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPlayLand, c.ref(o.Obj), 0, 0, c.ownerFlags(o.Obj)), idx: i})
		case "ability":
			x, ok := c.abilityOrdinal(o)
			if !ok {
				c.unencodable("ability option %q of object %d has no printed ordinal", o.Label, o.Obj)
				return
			}
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActActivate, c.ref(o.Obj), 0, x, c.ownerFlags(o.Obj)), idx: i})
		case "cast":
			x := uint16(o.AltCostIndex)
			kicked := kickedMode(o.Mode)
			if coveredOpt[i] || coveredCast[castKey{obj: o.Obj, x: x, kicked: kicked}] {
				continue
			}
			cands = append(cands, cand{code: castCode(c.ref(o.Obj), x, kicked, c.ownerFlags(o.Obj)), idx: i, aux: -1})
		case "activate", "concede":
			// A mana ability is never an option; conceding is no play.
		default:
			c.unencodable("priority option of kind %q", o.Kind)
			return
		}
	}
	if c.stopped {
		return
	}
	ch, ok := c.pose(d, xcanon.KindPriority, 0, cands)
	if !ok {
		return
	}
	u := xcanon.Unpack(ch.code)
	if u.Act == xcanon.ActCast {
		if ch.aux >= 0 {
			pa := &d.PaymentActions[ch.aux]
			c.ctxAct, c.ctxSrc = xcanon.ActCast, pa.Cast.Object
			if c.payMin {
				if c.shapeBegin(d, pa) {
					return
				}
				// announce-then-pay: the engine poses the CR 601.2g window and
				// payMinWindow answers it with the canonical-minimum set.
				c.payPlan = nil
				c.submit(d, decision.Intent{Seq: d.Seq, Player: d.Player,
					Announce: &decision.AnnounceSelection{ActionID: pa.ID}})
				return
			}
			if c.followOn() {
				// A follower cannot submit a plan gorge did not offer, so it
				// begins the cast with no payment witness and pays in the CR
				// 601.2g window gorge then poses (canon_payfollow.go).
				c.followPlanDiff(d.Player, pa)
				// The payment is a planned cast's in everything but the
				// witness, so the record keeps the plan's locked cost: a
				// cast the floating pool pays opens no window to fill it in.
				c.payBeginPlan(d, pa, &pa.Plans[0])
				c.submit(d, decision.Intent{Seq: d.Seq, Player: d.Player,
					Announce: &decision.AnnounceSelection{ActionID: pa.ID}})
				return
			}
			pi, matched := c.canonicalPlanFor(d.Player, pa)
			if !matched {
				c.st.PaymentNotes++
			}
			c.payBeginPlan(d, pa, &pa.Plans[pi])
			c.submit(d, decision.Intent{
				Seq: d.Seq, Player: d.Player,
				Payment: &decision.PaymentSelection{ActionID: pa.ID, Plan: decision.ClonePaymentPlan(pa.Plans[pi])},
			})
			return
		}
		c.ctxAct, c.ctxSrc = xcanon.ActCast, d.Options[ch.idx].Obj
		c.payBeginCast(d, d.Options[ch.idx].Obj)
		c.choose(d, ch.idx)
		return
	}
	if u.Act == xcanon.ActActivate {
		c.ctxAct, c.ctxSrc = xcanon.ActActivate, d.Options[ch.idx].Obj
		c.payBeginAbility(d, d.Options[ch.idx].Obj)
	}
	c.choose(d, ch.idx)
}

// planRank is the canonical payment key of an offered plan or candidate subset
// (XP-pay-a): fewest battlefield creature sources, fewest distinct activated
// sources, then the ascending list of their canonical refs compared
// lexicographically.
type planRank struct {
	creatures int
	sources   int
	refs      []uint16
}

func lessPlanRank(a, b planRank) bool {
	if a.creatures != b.creatures {
		return a.creatures < b.creatures
	}
	if a.sources != b.sources {
		return a.sources < b.sources
	}
	n := len(a.refs)
	if len(b.refs) < n {
		n = len(b.refs)
	}
	for i := 0; i < n; i++ {
		if a.refs[i] != b.refs[i] {
			return a.refs[i] < b.refs[i]
		}
	}
	return len(a.refs) < len(b.refs)
}

// isBattlefieldCreature reports whether id is a creature on the battlefield
// according to the engine's current layer-derived types.
func (c *canonGame) isBattlefieldCreature(id state.ObjID) bool {
	if c.e == nil || c.e.G == nil {
		return false
	}
	o := c.e.G.Obj(id)
	if o == nil || o.Zone != state.ZBattlefield {
		return false
	}
	if c.e.L == nil {
		return o.Face() != nil && o.Face().IsCreature()
	}
	return c.e.IsCreature(id)
}

func (c *canonGame) rankPlan(p *decision.PaymentPlan) planRank {
	seen := make([]state.ObjID, 0, len(p.Activations))
	refs := make([]uint16, 0, len(p.Activations))
	creatures := 0
	for i := range p.Activations {
		src := p.Activations[i].Source
		dup := false
		for _, prev := range seen {
			if prev == src {
				dup = true
				break
			}
		}
		if !dup {
			// 2(a): fewest creature sources. One creature activated twice is
			// one creature source, the count hasBetterCanonicalSubset
			// reaches by deduping objects, so count it only here.
			if c.isBattlefieldCreature(src) {
				creatures++
			}
			seen = append(seen, src)
			refs = append(refs, c.ref(src))
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i] < refs[j] })
	return planRank{creatures: creatures, sources: len(seen), refs: refs}
}

// planSource is one distinct mana source appearing in any offered plan of a
// PaymentAction, together with each distinct mana vector it produces across
// those plans.
type planSource struct {
	id       state.ObjID
	ref      uint16
	creature bool
	alts     []decision.ManaAmount
	maxCol   [6]int64
	maxTot   int64
}

// canPayCost reports whether pool (floating pool plus activated sources, with
// surplus and secondary colours retained in the pool) pays cost.
func canPayCost(cost decision.PaymentCost, pool [6]int64) bool {
	var surplus int64
	for col := 0; col < 6; col++ {
		need := int64(cost.Mana[col])
		if pool[col] < need {
			return false
		}
		surplus += pool[col] - need
	}
	return surplus >= int64(cost.Generic)
}

const maxCanonPlanSearchNodes = 4096

// hasBetterCanonicalSubset reports whether any subset of sources (each tapped
// at most once, choosing one of its offered production alternatives), combined
// with floatPool, pays cost with a planRank strictly less than best.
func hasBetterCanonicalSubset(sources []planSource, floatPool [6]int64, cost decision.PaymentCost, best planRank) bool {
	n := len(sources)
	remCol := make([][6]int64, n+1)
	remTot := make([]int64, n+1)
	for i := n - 1; i >= 0; i-- {
		for col := 0; col < 6; col++ {
			remCol[i][col] = remCol[i+1][col] + sources[i].maxCol[col]
		}
		remTot[i] = remTot[i+1] + sources[i].maxTot
	}
	costTot := int64(cost.Generic)
	for col := 0; col < 6; col++ {
		costTot += int64(cost.Mana[col])
	}
	var floatTot int64
	for col := 0; col < 6; col++ {
		floatTot += floatPool[col]
	}
	nodes := maxCanonPlanSearchNodes
	picked := make([]uint16, 0, n)
	var dfs func(idx, creatures int, pool [6]int64, poolTot int64) bool
	dfs = func(idx, creatures int, pool [6]int64, poolTot int64) bool {
		if canPayCost(cost, pool) {
			return lessPlanRank(planRank{creatures: creatures, sources: len(picked), refs: picked}, best)
		}
		if idx >= n || nodes <= 0 {
			return false
		}
		if creatures > best.creatures || (creatures == best.creatures && len(picked) >= best.sources) {
			return false
		}
		if poolTot+remTot[idx] < costTot {
			return false
		}
		for col := 0; col < 6; col++ {
			if pool[col]+remCol[idx][col] < int64(cost.Mana[col]) {
				return false
			}
		}
		nodes--
		s := &sources[idx]
		nextC := creatures
		if s.creature {
			nextC++
		}
		if nextC < best.creatures || (nextC == best.creatures && len(picked)+1 <= best.sources) {
			picked = append(picked, s.ref)
			for _, alt := range s.alts {
				np := pool
				nt := poolTot
				for col := 0; col < 6; col++ {
					v := int64(alt[col])
					np[col] += v
					nt += v
				}
				if dfs(idx+1, nextC, np, nt) {
					picked = picked[:len(picked)-1]
					return true
				}
			}
			picked = picked[:len(picked)-1]
		}
		return dfs(idx+1, creatures, pool, poolTot)
	}
	return dfs(0, 0, floatPool, floatTot)
}

// canonicalPlan picks the payment plan of pa for the current priority player
// that matches the canonical payment rule.
func (c *canonGame) canonicalPlan(pa *decision.PaymentAction) (int, bool) {
	var player state.PlayerID
	if c.e != nil && c.e.G != nil {
		player = c.e.G.Priority
	}
	return c.canonicalPlanFor(player, pa)
}

// canonicalPlanFor picks the offered payment plan of pa minimal under the
// canonical payment rule: (battlefield creatures activated, distinct activated
// sources, ascending source refs lexicographic). Floating pool mana and
// surplus/secondary mana from multi-mana sources are accounted for when
// checking whether the union of offered sources admits a strictly better
// canonical subset than any offered plan; if so, it returns the minimal
// offered plan and false (counted in PaymentNotes without emitting an X
// record).
func (c *canonGame) canonicalPlanFor(player state.PlayerID, pa *decision.PaymentAction) (int, bool) {
	if len(pa.Plans) == 0 {
		return 0, false
	}
	if len(pa.Plans) == 1 {
		return 0, true
	}
	bestIdx := 0
	bestRank := c.rankPlan(&pa.Plans[0])
	for i := 1; i < len(pa.Plans); i++ {
		r := c.rankPlan(&pa.Plans[i])
		if lessPlanRank(r, bestRank) {
			bestIdx = i
			bestRank = r
		}
	}
	var sources []planSource
	for i := range pa.Plans {
		for j := range pa.Plans[i].Activations {
			a := &pa.Plans[i].Activations[j]
			si := -1
			for k := range sources {
				if sources[k].id == a.Source {
					si = k
					break
				}
			}
			if si < 0 {
				si = len(sources)
				sources = append(sources, planSource{
					id:       a.Source,
					ref:      c.ref(a.Source),
					creature: c.isBattlefieldCreature(a.Source),
				})
			}
			s := &sources[si]
			dup := false
			for _, prev := range s.alts {
				if prev == a.Produces {
					dup = true
					break
				}
			}
			if !dup {
				s.alts = append(s.alts, a.Produces)
				var tot int64
				for col := 0; col < 6; col++ {
					v := int64(a.Produces[col])
					if v > s.maxCol[col] {
						s.maxCol[col] = v
					}
					tot += v
				}
				if tot > s.maxTot {
					s.maxTot = tot
				}
			}
		}
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].ref != sources[j].ref {
			return sources[i].ref < sources[j].ref
		}
		return sources[i].id < sources[j].id
	})
	var floatPool [6]int64
	if c.e != nil && c.e.G != nil && int(player) < len(c.e.G.Players) {
		pl := c.e.G.Players[player].Pool
		for i := 0; i < 6; i++ {
			if pl[i] > 0 {
				floatPool[i] = int64(pl[i])
			}
		}
	}
	if hasBetterCanonicalSubset(sources, floatPool, pa.Plans[0].Cost, bestRank) {
		return bestIdx, false
	}
	return bestIdx, true
}

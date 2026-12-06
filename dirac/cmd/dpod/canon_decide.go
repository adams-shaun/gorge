// Canonical decision translation for dirac's adapter (canon.go): maps each
// dirac.Decision into canonical options under the grain rules and applies the
// chosen kernel action.
package main

import (
	"fmt"
	"sort"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/canon"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

func (c *canonGame) unencodable(format string, args ...any) {
	c.stop(xcanon.ClassUnencodable, fmt.Sprintf(format, args...))
}

func (c *canonGame) translator() *canon.Translator {
	tr := c.deal.ct.tr
	tr.S = &c.s
	tr.D = &c.d
	tr.KP = &c.kp
	return &tr
}

// handle translates and answers the pending kernel decision in c.d.
func (c *canonGame) handle() {
	if len(c.arrangeNext) > 0 {
		// The kernel re-poses a scry or surveil's arrange ask once per kept card
		// (canon_decide.go's arrange): the rest of its answer follows here.
		if c.d.Kind != dirac.DkChoose || c.translator().DKind() != canon.DArrange {
			c.stop(xcanon.ClassError, "arrange answer left over")
			return
		}
		c.arrangeStep()
		return
	}
	switch c.d.Kind {
	case dirac.DkPriority:
		c.priority()
	case dirac.DkAttackers:
		c.attackers()
	case dirac.DkBlockers:
		c.blockers()
	case dirac.DkMulligan:
		c.mulligan()
	case dirac.DkTriggerOrder:
		c.triggerOrder()
	case dirac.DkTarget:
		c.target()
	case dirac.DkModes:
		c.modes()
	case dirac.DkChoose:
		c.choose()
	default:
		c.unencodable("decision kind %d has no canonical form", c.d.Kind)
	}
}

// isCastAction reports whether k is a kernel spell-cast action.
func isCastAction(k dirac.ActionKind) bool {
	return isFixedCastKind(k)
}

// abilityOrdinal returns the ordinal of a printed non-mana activated ability
// on obj's current face, matching cmd/enginebench's abilityOrdinal.
func (c *canonGame) abilityOrdinal(tr *canon.Translator, a dirac.Action) (uint16, bool) {
	mode := a.Mode()
	if mode&0x80 != 0 {
		return 0, false
	}
	ca := tr.Action(a)
	if ca.Kind() != canon.ActActivate {
		return 0, false
	}
	faceAb := ca.Mode()
	if faceAb >= canon.CyclingAltBit {
		return 0, false
	}
	obj := dirac.Obj(a.Source())
	cid := c.s.ObjCard(obj)
	tbl := c.deal.ct.tbl
	if int(cid) >= len(tbl.Cards) {
		return 0, false
	}
	var gc *cards.Card
	var ok bool
	if tbl.Cards[cid].Types&kop.TToken != 0 {
		gc, ok = c.deal.reg.Token(tbl.Cards[cid].Name)
	} else if int(cid) < len(tr.GName) {
		gc, ok = c.deal.reg.Lookup(tr.GName[cid])
	}
	if !ok || gc == nil {
		return 0, false
	}
	fi := int(tbl.Cards[cid].Face)
	if tbl.Cards[cid].FaceMode == kop.FacePrototype {
		fi = 0
	}
	if fi < 0 || fi >= len(gc.Faces) || gc.Faces[fi] == nil {
		return 0, false
	}
	abs := gc.Faces[fi].Abilities
	if int(faceAb) >= len(abs) {
		return 0, false
	}
	n := 0
	for i := 0; i < int(faceAb); i++ {
		sa := abs[i]
		if sa.Kind != "AB" || cards.IsManaAbilitySA(sa) {
			continue
		}
		n++
	}
	return uint16(n), true
}

// castExtra extracts the canonical x operand (face or alternative-cost index)
// for a kernel cast action.
func castExtra(tr *canon.Translator, a dirac.Action) uint16 {
	ca := tr.Action(a)
	switch ca.Kind() {
	case canon.ActCastFace:
		return uint16(ca.Mode() >> 4)
	case canon.ActCast:
		return uint16(canon.CastAlt(ca))
	case canon.ActCastCasualty, canon.ActCastImpended, canon.ActCastKickedAlt:
		return uint16(ca.Mode() >> 4)
	}
	return 0
}

// priority poses a priority decision: pass, play land, cast (dirac auto-pays),
// or activate a non-mana ability.
func (c *canonGame) priority() {
	c.ctxAct, c.ctxSrc = 0, dirac.NoObj
	tr := c.translator()
	n := int(c.d.N)
	cands := make([]cand, 0, n)
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		src := dirac.Obj(a.Source())
		switch k := a.Kind(); {
		case k == dirac.AkPass:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPass, 0, 0, 0, 0), act: a})
		case k == dirac.AkPlayLand:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPlayLand, c.ref(src), 0, 0, c.ownerFlags(src)), act: a})
		case k == dirac.AkActivate:
			x, ok := c.abilityOrdinal(tr, a)
			if !ok {
				c.unencodable("ability option mode %d of object %d has no printed ordinal", a.Mode(), src)
				return
			}
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActActivate, c.ref(src), 0, x, c.ownerFlags(src)), act: a})
		case isCastAction(k):
			x := castExtra(tr, a)
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActCast, c.ref(src), 0, x, c.ownerFlags(src)), act: a})
		default:
			c.unencodable("priority action kind %d has no canonical form", k)
			return
		}
	}
	if c.stopped {
		return
	}
	ch, ok := c.pose(xcanon.KindPriority, 0, cands)
	if !ok {
		return
	}
	u := xcanon.Unpack(ch.code)
	if u.Act == xcanon.ActCast {
		c.ctxAct, c.ctxSrc = xcanon.ActCast, dirac.Obj(ch.act.Source())
	} else if u.Act == xcanon.ActActivate {
		c.ctxAct, c.ctxSrc = xcanon.ActActivate, dirac.Obj(ch.act.Source())
	}
	c.apply(ch.act)
}

func (c *canonGame) mulligan() {
	c.ctxAct, c.ctxSrc = 0, dirac.NoObj
	n := int(c.d.N)
	cands := make([]cand, 0, n)
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		switch a.Kind() {
		case dirac.AkKeep:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActKeep, 0, 0, 0, 0), act: a})
		case dirac.AkMulligan:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMulligan, 0, 0, 0, 0), act: a})
		default:
			c.unencodable("mulligan action kind %d has no canonical form", a.Kind())
			return
		}
	}
	if ch, ok := c.pose(xcanon.KindMulligan, 0, cands); ok {
		c.apply(ch.act)
	}
}

// triggerOrder poses one placement of the simultaneous triggers. The kernel
// numbers a trigger row by its position in the whole pending set, so the row
// keeps its old number after an earlier placement has left the ask; ORDER's x is
// the occurrence among the options THIS decision offers (canon grain rules 3 and
// 6), counted per source from 0, which is also how gaussian numbers them.
func (c *canonGame) triggerOrder() {
	c.ctxAct, c.ctxSrc = 0, dirac.NoObj
	n := int(c.d.N)
	cands := make([]cand, 0, n)
	occ := make(map[uint16]uint16, n)
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		if a.Kind() != dirac.AkOrder {
			c.unencodable("trigger order action kind %d has no canonical form", a.Kind())
			return
		}
		src := dirac.Obj(a.Source())
		r := c.ref(src)
		k := occ[r]
		occ[r] = k + 1
		cands = append(cands, cand{
			code: xcanon.Pack(xcanon.ActOrder, r, 0, k, c.ownerFlags(src)),
			act:  a,
		})
	}
	if ch, ok := c.pose(xcanon.KindOrder, 0, cands); ok {
		c.apply(ch.act)
	}
}

func (c *canonGame) target() {
	n := int(c.d.N)
	cands := make([]cand, 0, n)
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		if a.Kind() == dirac.AkDone || (a.Kind() == dirac.AkTarget && a.Target() == dirac.NoTarget) {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDone, 0, 0, 0, 0), act: a})
			continue
		}
		if a.Kind() != dirac.AkTarget {
			c.unencodable("target action kind %d has no canonical form", a.Kind())
			return
		}
		tgt := a.Target()
		switch {
		case dirac.IsObjTarget(tgt):
			obj := dirac.Obj(tgt)
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActTarget, 0, c.ref(obj), 0, c.ownerFlags(obj)), act: a})
		case tgt >= dirac.PlayerTarget0 && tgt <= dirac.PlayerTarget0+(dirac.MaxSeats-1):
			seat := dirac.CodeSeat(tgt)
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActTarget, 0, xcanon.SeatRef(seat), 0, 0), act: a})
		default:
			if idx, ok := dirac.StackTargetIndex(tgt); ok {
				r, rok := c.refs.stackRefAt(idx)
				if !rok {
					c.unencodable("stack target index %d has no canonical ref", idx)
					return
				}
				owner := uint8(0)
				if idx < int(c.kp.NStack) {
					owner = xcanon.OwnerFlag(int(c.kp.Stack[idx].Ctrl))
				}
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActTarget, 0, r, 0, owner), act: a})
				continue
			}
			c.unencodable("target code %d has no canonical form", tgt)
			return
		}
	}
	if c.stopped {
		return
	}
	if ch, ok := c.pose(xcanon.KindChoose, c.purpose(), cands); ok {
		c.apply(ch.act)
	}
}

func (c *canonGame) modes() {
	tr := c.translator()
	n := int(c.d.N)
	cands := make([]cand, 0, n)
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		if a.Kind() == dirac.AkDone {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDone, 0, 0, 0, 0), act: a})
			continue
		}
		if a.Kind() != dirac.AkMode {
			c.unencodable("modes action kind %d has no canonical form", a.Kind())
			return
		}
		ca := tr.Action(a)
		cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMode, 0, 0, uint16(ca.Mode()), 0), act: a})
	}
	if ch, ok := c.pose(xcanon.KindChoose, c.purpose(), cands); ok {
		c.apply(ch.act)
	}
}

// choose translates a DkChoose decision using dirac/canon's gorge-aligned
// vocabulary so every sub-kind matches cmd/enginebench's canonical encoding.
func (c *canonGame) choose() {
	n := int(c.d.N)
	if n == 0 {
		c.unencodable("choose decision without options")
		return
	}
	if c.d.Sub == dirac.ChDivide {
		c.divide()
		return
	}
	if c.translator().DKind() == canon.DArrange {
		c.arrange()
		return
	}
	cands, ok := c.chooseCands()
	if !ok {
		return
	}
	if ch, ok := c.pose(xcanon.KindChoose, c.purpose(), cands); ok {
		c.apply(ch.act)
	}
}

// chooseCands translates the pending DkChoose's options into canonical
// candidates (division is answered by divide, and an arrange by arrange, before
// this).
func (c *canonGame) chooseCands() ([]cand, bool) {
	n := int(c.d.N)
	tr := c.translator()
	if tr.DKind() == canon.DArrange {
		// choose() routes an arrange to arrange(); only a direct call lands here.
		c.unencodable("arrange decision reached the choose candidates")
		return nil, false
	}
	// Mana-colour choices (matching gorge's internal "mana" choose handling)
	// are answered beneath the canonical surface.
	allMana := true
	for i := 0; i < n; i++ {
		ca := tr.Action(c.d.Options[i])
		if ca.Kind() < canon.ActChoose {
			allMana = false
			break
		}
		idx := int(ca.Kind() - canon.ActChoose)
		if idx >= len(canon.ChooseKinds) || canon.ChooseKinds[idx] != "mana" {
			allMana = false
			break
		}
	}
	if allMana {
		c.apply(c.d.Options[0])
		return nil, true
	}

	cands := make([]cand, 0, n)
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		if a.Kind() == dirac.AkDone {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDone, 0, 0, 0, 0), act: a})
			continue
		}
		ca := tr.Action(a)
		k := ca.Kind()
		switch {
		case k == canon.ActYes:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActYes, 0, 0, 0, 0), act: a})
		case k == canon.ActNo:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNo, 0, 0, 0, 0), act: a})
		case k == canon.ActCommanderZone:
			if ca.Mode() == 0 {
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActYes, 0, 0, 0, 0), act: a})
			} else {
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNo, 0, 0, 0, 0), act: a})
			}
		case k == canon.ActMode:
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMode, 0, 0, uint16(ca.Mode()), 0), act: a})
		case k >= canon.ActChoose && int(k-canon.ActChoose) < len(canon.ChooseKinds):
			name := canon.ChooseKinds[k-canon.ActChoose]
			switch name {
			case "yes", "trigger_cost_pay", "unless":
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActYes, 0, 0, 0, 0), act: a})
			case "no", "trigger_cost_decline", "ordinary":
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNo, 0, 0, 0, 0), act: a})
			case "color", "dungeon", "room":
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMode, 0, 0, uint16(ca.Mode()), 0), act: a})
			case "type":
				val := uint16(ca.Tgt())<<8 | uint16(ca.Mode())
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMode, 0, 0, val, 0), act: a})
			case "x":
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNumber, 0, 0, uint16(ca.Mode()), 0), act: a})
			case "discard", "sacrifice", "exile", "keep", "search", "dig", "hideaway", "hand_move", "tapcost", "clone":
				if ca.Src() == canon.RefNone {
					c.unencodable("choose %q option has no object", name)
					return nil, false
				}
				obj := dirac.Obj(ca.Src())
				cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPick, c.ref(obj), 0, 0, c.ownerFlags(obj)), act: a})
			default:
				c.unencodable("choose decision of kind %q", name)
				return nil, false
			}
		default:
			c.unencodable("choose decision sub %d (canon kind %d) has no canonical form", c.d.Sub, k)
			return nil, false
		}
	}
	if c.stopped {
		return nil, false
	}
	return cands, true
}

// arrange poses a scry's or surveil's arrange ask (ChArrange, pile B "bottom"
// or "graveyard") as the pick list cmd/enginebench's arrange poses and
// gaussian's scry/surveil pick denotes (CR 701.22a, 701.25a): one CHOOSE
// decision per pick, every card not yet taken as a PICK, plus done once the
// pile-B minimum is met. A canonical PICK names a card that LEAVES the top
// (pile B, the graveyard for a surveil); the kernel asks the other way round,
// each AkChoose keeping the next card on top and Done sending the rest to pile
// B in library order, so the answer derived from the picks is the kept cards
// in the order the ask offered them, then Done.
//
// The ask itself is the bound: it offers Done while any card is unpicked, so
// any subset may leave (pick min 0, max every card). A rearrange (a full order
// over every card) offers no Done and an owner placement
// ("library_placement") or a dig's rest ("dig_bottom", "top") is another pile
// B altogether, so all three stop unencodable with the kind named. The kernel
// re-poses the ask after every kept card: arrangeStep applies the rest of this
// answer.
func (c *canonGame) arrange() {
	ans, ok := c.arrangeAnswers()
	if !ok {
		return
	}
	c.arrangeNext = append(c.arrangeNext[:0], ans[1:]...)
	c.apply(ans[0])
}

// arrangeStep applies the next answer of the arrange arrange() started. The
// ask must still offer it: a card that left the library in between cannot be
// answered (the kernel never poses that, so it is a driver bug, not a rule).
func (c *canonGame) arrangeStep() {
	if len(c.arrangeNext) == 0 {
		c.stop(xcanon.ClassError, "arrange answer exhausted")
		return
	}
	a := c.arrangeNext[0]
	c.arrangeNext = c.arrangeNext[1:]
	for i := 0; i < int(c.d.N); i++ {
		if c.d.Options[i] == a {
			c.apply(a)
			return
		}
	}
	c.unencodable("the arrange ask no longer offers the answered card")
}

// arrangeAnswers poses the canonical pick list of the pending arrange and
// returns the kernel actions that answer it: the kept cards in offered order,
// then Done when any card leaves.
func (c *canonGame) arrangeAnswers() ([]dirac.Action, bool) {
	n := int(c.d.N)
	if n == 0 {
		c.unencodable("arrange decision without options")
		return nil, false
	}
	kind := "bottom"
	switch {
	case c.s.FeatArrangeGraveyard():
		kind = "graveyard"
	case c.s.FeatArrangeDig():
		c.unencodable("arrange decision with pile B %q has no canonical form", "dig_bottom")
		return nil, false
	case c.s.FeatArrangeDigTop():
		c.unencodable("arrange decision with pile B %q has no canonical form", "top")
		return nil, false
	case c.s.FeatArrangePlace():
		c.unencodable("arrange decision with pile B %q has no canonical form", "library_placement")
		return nil, false
	}
	tr := c.translator()
	cards := make([]dirac.Action, 0, n)
	done := dirac.MakeAction(dirac.AkDone, 0, 0, 0)
	// The ask offers Done while any card is unpicked; a rearrange never does.
	doneOffered := false
	for i := 0; i < n; i++ {
		a := c.d.Options[i]
		if a.Kind() == dirac.AkDone {
			doneOffered = true
			continue
		}
		ca := tr.Action(a)
		if ca.Kind() != canon.ActArrange || ca.Src() == canon.RefNone {
			c.unencodable("arrange decision with pile B %q: option %d is no card pick", kind, i)
			return nil, false
		}
		cards = append(cards, a)
	}
	if !doneOffered {
		c.unencodable("arrange decision with pile B %q and no done is a full order", kind)
		return nil, false
	}
	if len(cards) == 0 {
		c.unencodable("arrange decision with pile B %q offers no card", kind)
		return nil, false
	}
	taken := make([]bool, len(cards))
	picked := 0
	for picked < len(cards) && !c.stopped {
		cands := make([]cand, 0, len(cards)-picked+1)
		for i, a := range cards {
			if taken[i] {
				continue
			}
			obj := dirac.Obj(a.Source())
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActPick, c.ref(obj), 0, 0, c.ownerFlags(obj)), act: a})
		}
		cands = append(cands, cand{code: xcanon.Pack(xcanon.ActDone, 0, 0, 0, 0), act: done})
		ch, ok := c.pose(xcanon.KindChoose, c.purpose(), cands)
		if !ok {
			return nil, false
		}
		if ch.act.Kind() == dirac.AkDone {
			break
		}
		for i, a := range cards {
			if a == ch.act && !taken[i] {
				taken[i] = true
				picked++
				break
			}
		}
	}
	if c.stopped {
		return nil, false
	}
	ans := make([]dirac.Action, 0, len(cards)+1)
	for i, a := range cards {
		if !taken[i] {
			ans = append(ans, a)
		}
	}
	if picked > 0 {
		ans = append(ans, done)
	}
	return ans, true
}

// divide poses dirac's single per-attacker damage-division ask (one option per
// full split, mode the split index) as the canonical per-recipient sequence
// gaussian uses (CR 510.1c): one NUMBER decision per recipient in the order the
// engine asks, 0..the damage left, the last taking the rest (one option, so
// elided). The chosen shares' lexicographic rank names the kernel option.
func (c *canonGame) divide() {
	var blockers [dirac.MaxPerm]dirac.Obj
	n, damage := c.s.FeatDivision(&blockers)
	if n < 2 || damage < 1 {
		c.unencodable("division of %d damage among %d recipients has no canonical form", damage, n)
		return
	}
	rank, ok := c.poseDivision(n, damage)
	if !ok {
		return
	}
	a, ok := divisionOption(&c.d, rank)
	if !ok {
		c.unencodable("division split %d is not offered", rank)
		return
	}
	c.apply(a)
}

// poseDivision poses the canonical per-recipient sequence for n recipients and
// damage total, and returns the lexicographic rank of the chosen split.
func (c *canonGame) poseDivision(n, damage int) (int, bool) {
	shares := make([]int, n)
	rem := damage
	for i := 0; i < n; i++ {
		lo, hi := 0, rem
		if i == n-1 {
			lo = rem
		}
		cands := make([]cand, 0, hi-lo+1)
		for v := lo; v <= hi; v++ {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNumber, 0, 0, uint16(v), 0)})
		}
		ch, ok := c.pose(xcanon.KindChoose, c.purpose(), cands)
		if !ok {
			return 0, false
		}
		shares[i] = int(xcanon.Unpack(ch.code).X)
		rem -= shares[i]
	}
	return splitRank(shares, damage), true
}

// divisionOption returns the kernel action whose split index is rank.
func divisionOption(d *dirac.Decision, rank int) (dirac.Action, bool) {
	for i := 0; i < int(d.N); i++ {
		if int(d.Options[i].Mode()) == rank {
			return d.Options[i], true
		}
	}
	return 0, false
}

// maxDivisionOptions is the option cap both engines apply to one division ask.
const maxDivisionOptions = 128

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

type combatCreature struct {
	obj dirac.Obj
	ref uint16
}

func (c *canonGame) undecidedCreatures(kind dirac.ActionKind, decided []bool) ([]combatCreature, dirac.Action, bool) {
	var seen [dirac.MaxObj]bool
	var out []combatCreature
	var doneAct dirac.Action
	hasDone := false
	for i := 0; i < int(c.d.N); i++ {
		a := c.d.Options[i]
		if a.Kind() == dirac.AkDone {
			doneAct = a
			hasDone = true
			continue
		}
		if a.Kind() != kind {
			continue
		}
		obj := dirac.Obj(a.Source())
		if int(obj) >= dirac.MaxObj || decided[obj] || seen[obj] {
			continue
		}
		seen[obj] = true
		out = append(out, combatCreature{obj: obj, ref: c.ref(obj)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ref < out[j].ref })
	return out, doneAct, hasDone
}

// attackers decomposes dirac's multi-step attacker declaration into one
// canonical decision per creature in ascending ref order.
func (c *canonGame) attackers() {
	c.ctxAct, c.ctxSrc = 0, dirac.NoObj
	var decided [dirac.MaxObj]bool
	var declared []xcanon.Pick
	c.declCached = false
	c.declFactsErr = ""
	defer func() {
		c.declCached = false
		c.declFactsErr = ""
	}()
	for !c.stopped && c.d.Kind == dirac.DkAttackers {
		crs, doneAct, hasDone := c.undecidedCreatures(dirac.AkAttack, decided[:])
		if c.stopped {
			return
		}
		if len(crs) == 0 {
			if !hasDone {
				c.unencodable("attackers declaration has no done option after all creatures decided")
				return
			}
			c.apply(doneAct)
			return
		}
		cr := crs[0]
		decided[cr.obj] = true
		var cands []cand
		for i := 0; i < int(c.d.N); i++ {
			a := c.d.Options[i]
			if a.Kind() != dirac.AkAttack || dirac.Obj(a.Source()) != cr.obj {
				continue
			}
			tgt := a.Target()
			var defRef uint16
			var flags uint8
			if dirac.IsObjTarget(tgt) {
				defObj := dirac.Obj(tgt)
				defRef = c.ref(defObj)
				flags = c.ownerFlags(defObj)
			} else if tgt >= dirac.PlayerTarget0 && tgt <= dirac.PlayerTarget0+(dirac.MaxSeats-1) {
				defRef = xcanon.SeatRef(dirac.CodeSeat(tgt))
			} else {
				c.unencodable("attack target code %d has no canonical form", tgt)
				return
			}
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActAttack, cr.ref, defRef, 0, flags), act: a})
		}
		if c.stopped {
			return
		}
		required := c.s.MustAttack(cr.obj) || (!hasDone && len(crs) == 1)
		if !required || len(cands) == 0 {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNoAttack, cr.ref, 0, 0, 0), act: 0, noOp: true})
		}
		ch, ok := c.poseDeclared(xcanon.KindAttack, 0, cands, declared)
		if !ok {
			return
		}
		if ch.noOp {
			continue
		}
		if c.heuristic && !c.declCached && len(crs) > 1 {
			c.cacheDeclView(c.d.Player)
		}
		u := xcanon.Unpack(ch.code)
		declared = append(declared, xcanon.Pick{Creature: u.A, Other: u.B})
		c.apply(ch.act)
		if !c.stepOne() {
			return
		}
	}
}

// blockers decomposes dirac's multi-step blocker declaration into one
// canonical decision per creature in ascending ref order. A declaration holds
// one defending seat's picks: the kernel asks each defending player in turn, so
// the loop stops at the seat it opened on and the caller's dispatch re-enters
// here for the next defender with a fresh declared list (grain rule 7).
//
// An attacker whose CR 509.1a floor (MinBlockers, Menace included) the walk can
// reach only with creatures still to come is not started on one blocker: the
// walk has no second pass, so the creature that starts a blocking team binds the
// ones still to be asked, which are then posed with the BLOCK alone. A
// declaration that leaves the attacker one blocker short is refused by the
// kernel and ends the trace.
func (c *canonGame) blockers() {
	c.ctxAct, c.ctxSrc = 0, dirac.NoObj
	var decided [dirac.MaxObj]bool
	var declared []xcanon.Pick
	seat := c.d.Player
	assigned := map[dirac.Obj]int{}
	c.declCached = false
	c.declFactsErr = ""
	defer func() {
		c.declCached = false
		c.declFactsErr = ""
	}()
	for !c.stopped && c.d.Kind == dirac.DkBlockers && c.d.Player == seat {
		crs, doneAct, hasDone := c.undecidedCreatures(dirac.AkBlock, decided[:])
		if c.stopped {
			return
		}
		if len(crs) == 0 {
			if !hasDone {
				c.unencodable("blockers declaration has no done option after all creatures decided")
				return
			}
			c.apply(doneAct)
			return
		}
		cr := crs[0]
		decided[cr.obj] = true
		crFlags := c.ownerFlags(cr.obj)
		// admissible is a block of atk the walk may take now: one that leaves
		// the attacker's floor reachable by the creatures still to be asked.
		admissible := func(atk dirac.Obj) bool {
			m := c.s.MinBlockersOf(atk)
			return m <= 1 || assigned[atk]+1+c.blockersAfter(crs[1:], atk) >= m
		}
		reserve := c.reserveBlocker(cr, assigned, admissible)
		var cands []cand
		for i := 0; i < int(c.d.N); i++ {
			a := c.d.Options[i]
			if a.Kind() != dirac.AkBlock || dirac.Obj(a.Source()) != cr.obj {
				continue
			}
			atkObj := dirac.Obj(a.Target())
			if reserve != dirac.NoObj && atkObj != reserve {
				continue
			}
			if !admissible(atkObj) {
				continue
			}
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActBlock, cr.ref, c.ref(atkObj), 0, crFlags), act: a})
		}
		if c.stopped {
			return
		}
		required := !hasDone && len(crs) == 1
		if reserve == dirac.NoObj && (!required || len(cands) == 0) {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActNoBlock, cr.ref, 0, 0, crFlags), act: 0, noOp: true})
		}
		ch, ok := c.poseDeclared(xcanon.KindBlock, 0, cands, declared)
		if !ok {
			return
		}
		if ch.noOp {
			continue
		}
		if c.heuristic && !c.declCached && len(crs) > 1 {
			c.cacheDeclView(c.d.Player)
		}
		assigned[dirac.Obj(ch.act.Target())]++
		u := xcanon.Unpack(ch.code)
		declared = append(declared, xcanon.Pick{Creature: u.A, Other: u.B})
		c.apply(ch.act)
		if !c.stepOne() {
			return
		}
	}
}

// blockersAfter counts the creatures still to be asked that have a block option
// against attacker, i.e. the creatures that could still be assigned to it.
func (c *canonGame) blockersAfter(later []combatCreature, atk dirac.Obj) int {
	n := 0
	for _, cr := range later {
		for i := 0; i < int(c.d.N); i++ {
			a := c.d.Options[i]
			if a.Kind() == dirac.AkBlock && dirac.Obj(a.Source()) == cr.obj && dirac.Obj(a.Target()) == atk {
				n++
				break
			}
		}
	}
	return n
}

// reserveBlocker is the attacker this creature must block, or dirac.NoObj when
// it may decline: the walk has already assigned the attacker a blocker but not
// yet reached its CR 509.1a floor, so declining here would leave it one blocker
// short and the kernel would refuse the whole declaration. The lowest canonical
// ref wins when one creature could fill either of two short attackers.
func (c *canonGame) reserveBlocker(cr combatCreature, assigned map[dirac.Obj]int, admissible func(dirac.Obj) bool) dirac.Obj {
	reserve := dirac.NoObj
	var reserveRef uint16
	for i := 0; i < int(c.d.N); i++ {
		a := c.d.Options[i]
		if a.Kind() != dirac.AkBlock || dirac.Obj(a.Source()) != cr.obj {
			continue
		}
		atk := dirac.Obj(a.Target())
		if assigned[atk] == 0 || assigned[atk] >= c.s.MinBlockersOf(atk) {
			continue
		}
		if !admissible(atk) {
			continue
		}
		r := c.ref(atk)
		if reserve == dirac.NoObj || r < reserveRef {
			reserve, reserveRef = atk, r
		}
	}
	return reserve
}

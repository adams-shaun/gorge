// The offered-source set at a payment window (D13, XPAY5; design
// xpar-payment-design-1204.md section 2 option (c) and section 6).
//
// Following the leader checks that the follower ACCEPTS the leader's payment.
// It does not check that the two engines agree on which other sources could
// have paid: a source wrongly offered (a summoning-sick creature's {T} ability,
// CR 302.6; mana whose restriction forbids this spell, CR 106.6) or wrongly
// withheld only shows up when some leader happens to pick it. So each side
// computes, at the window's first pose, the sorted set of (ref, mana type) it
// offers, the leader writes its own into the M record's optional offer trailer
// (canon_pay.go) and the follower compares the two.
//
// Report-only. A difference is a statistic (PayOfferDiff) and one
// <trace>.offer.tsv line. It is never an X, never a class and never stops a
// game: which sources a window offers is each engine's own surface, and the
// design's gate rule keeps a new check report-only for a week before it can
// become a class.
//
// Gorge already drops mana its window cannot spend (engine/rules/announce_pay.go,
// CR 106.6), so the set is read off the offered options; a window that shows no
// source list at all (an activation answered straight from priority) writes no
// offer trailer, and the follower then has nothing to compare.
package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// offerTypes is the number of mana types a set entry names, one per type in
// WUBRGC order (CR 106.1), the M grammar's spelling.
const offerTypes = 6

// offerSymbols is the type letter of each index, in the same order.
const offerSymbols = "WUBRGC"

// offerEntry is one source a window offers, with one mana type it can make.
type offerEntry struct {
	ref uint16
	ty  int
}

// offerUsable is the set of mana types a locked cost can spend, as a bitmask: a
// typed pip of the cost, or every type when it holds a generic pip (CR 106.6,
// 107.4b).
func offerUsable(cost decision.PaymentCost) uint32 {
	if cost.Generic > 0 {
		return 1<<offerTypes - 1
	}
	var mask uint32
	for i := 0; i < offerTypes; i++ {
		if cost.Mana[i] > 0 {
			mask |= 1 << i
		}
	}
	return mask
}

// offerText spells a set the way the M record's offer trailer does: sorted
// entries "ref:symbol" separated by commas, or "-" when the set is empty.
func offerText(set []offerEntry) string {
	if len(set) == 0 {
		return "-"
	}
	var b strings.Builder
	for i, e := range set {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%04x:%c", e.ref, offerSymbols[e.ty])
	}
	return b.String()
}

// sortOffer sorts a set by (ref, type) and drops duplicates, so two sets that
// hold the same sources spell the same bytes.
func sortOffer(set []offerEntry) []offerEntry {
	sort.Slice(set, func(i, j int) bool {
		if set[i].ref != set[j].ref {
			return set[i].ref < set[j].ref
		}
		return set[i].ty < set[j].ty
	})
	out := set[:0]
	for i, e := range set {
		if i > 0 && e == set[i-1] {
			continue
		}
		out = append(out, e)
	}
	return out
}

// parseOfferText reads an offer trailer's value (the trace grammar has already
// checked it). An entry this cannot read is skipped: the set is report data.
func parseOfferText(s string) []offerEntry {
	if s == "-" || s == "" {
		return nil
	}
	var out []offerEntry
	for _, entry := range strings.Split(s, ",") {
		refText, sym, ok := strings.Cut(entry, ":")
		if !ok || len(refText) != 4 || len(sym) != 1 {
			continue
		}
		ty := strings.IndexByte(offerSymbols, sym[0])
		if ty < 0 {
			continue
		}
		ref, err := strconv.ParseUint(refText, 16, 16)
		if err != nil {
			continue
		}
		out = append(out, offerEntry{ref: uint16(ref), ty: ty})
	}
	return sortOffer(out)
}

// sameOffer reports whether two sorted sets hold the same entries.
func sameOffer(a, b []offerEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// offerDiff names what each side offers alone: the leader's extras and the
// follower's, each spelled the way the offer trailer is.
func offerDiff(follower, leader []offerEntry) (onlyLeader, onlyFollower string) {
	var l, f []offerEntry
	for _, e := range leader {
		if !hasOffer(follower, e) {
			l = append(l, e)
		}
	}
	for _, e := range follower {
		if !hasOffer(leader, e) {
			f = append(f, e)
		}
	}
	return offerText(l), offerText(f)
}

// hasOffer reports whether a sorted set holds e.
func hasOffer(set []offerEntry, e offerEntry) bool {
	for _, x := range set {
		if x == e {
			return true
		}
	}
	return false
}

// offerOfOptions is the set a payment window offers, read off its options: one
// mana-ish option per (source, ability, colour) in the announced window, and
// one per source in the legacy "activate" and the block/attack tax windows.
//
// A colour option names its colour; a fixed-yield source does not, and its
// types are read the only way the rules allow without guessing -- by answering
// the option on a clone and reading the mana it adds (the same probe
// canon_payfollow.go uses to pick a step). A source the probe cannot settle
// counts as making every type the cost can use, never as making none: an
// offered source is never silently dropped from the set.
func (c *canonGame) offerOfOptions(d *decision.Decision, usable uint32) []offerEntry {
	if d == nil || usable == 0 {
		return nil
	}
	var out []offerEntry
	for i := range d.Options {
		o := &d.Options[i]
		if o.Obj == 0 || !followManaKind(o.Kind) {
			continue
		}
		ref, ok := c.offerRef(o.Obj)
		if !ok {
			continue
		}
		mask, ok := c.offerOptionMask(d, i)
		if !ok {
			// A legacy "activate" window lists every activatable permanent, so
			// an option that adds no mana is not a mana source at all.
			continue
		}
		if mask == 0 {
			mask = usable
		}
		mask &= usable
		for ty := 0; ty < offerTypes; ty++ {
			if mask&(1<<ty) != 0 {
				out = append(out, offerEntry{ref: ref, ty: ty})
			}
		}
	}
	return sortOffer(out)
}

// offerOptionMask is the mana types one window option can make: its colour
// symbol when it names one, else what answering it on a clone adds. ok is false
// for an option of a legacy "activate" window that adds no mana (that window
// lists every activatable permanent, not only the mana sources).
func (c *canonGame) offerOptionMask(d *decision.Decision, i int) (uint32, bool) {
	o := &d.Options[i]
	if len(o.ManaSymbol) == 1 {
		if ty := strings.IndexByte(offerSymbols, o.ManaSymbol[0]); ty >= 0 {
			return 1 << ty, true
		}
	}
	if mask, ok := c.probeOfferTypes(d, i); ok {
		return mask, true
	}
	// A window that offers only mana sources ("mana", "block_mana",
	// "attack_mana") keeps the option and counts every type the cost can use; an
	// "activate" window does not, because its options are every ability.
	return 0, o.Kind != "activate"
}

// probeOfferTypes answers option i on a clone and reports the mana types it
// adds, or ok=false when the answer cannot be made or makes no mana. It never
// touches the game being played.
func (c *canonGame) probeOfferTypes(d *decision.Decision, i int) (uint32, bool) {
	if c.e == nil || c.e.L == nil {
		return 0, false
	}
	clone := c.e.Clone()
	if clone == nil || clone.L == nil {
		return 0, false
	}
	at := len(clone.L.Events)
	if err := clone.Submit(decision.Intent{Seq: d.Seq, Player: d.Player, Choices: []int{i}}); err != nil {
		return 0, false
	}
	var mask uint32
	for j := at; j < len(clone.L.Events); j++ {
		e := &clone.L.Events[j]
		if e.Kind != events.ManaAdd || int(e.Player) != int(d.Player) || e.Amount <= 0 {
			continue
		}
		mask |= 1 << payManaSlot(e.Counter)
	}
	return mask, mask != 0
}

// offerRef is an object's canonical ref (the deal's, the same on both sides).
func (c *canonGame) offerRef(obj state.ObjID) (uint16, bool) {
	r, ok := c.deal.ref(obj)
	if !ok || r == xcanon.RefNone {
		return 0, false
	}
	return r, true
}

// followOfferDiff compares the set of sources this window offers with the
// leader's, read off the record's offer trailer (XPAY5; design section 2 option
// (c), section 6). A difference is a statistic and one <trace>.offer.tsv line,
// never an X: which sources a window offers is the engines' policy surface, and
// the lane reports it for a week before it can become a class.
func (c *canonGame) followOfferDiff(d *decision.Decision, rec *xcanon.PayRec) {
	if rec.Offer == "" {
		// A record from before the field existed (or one whose payment showed no
		// source list): there is nothing to compare.
		return
	}
	usable := uint32(1)<<offerTypes - 1
	if rec.Cost != "" {
		if cost, ok := offerCost(rec.Cost); ok {
			usable = offerUsable(cost)
		}
	}
	own := c.offerOfOptions(d, usable)
	theirs := parseOfferText(rec.Offer)
	if sameOffer(own, theirs) {
		return
	}
	c.st.PayOfferDiff++
	onlyLeader, onlyFollower := offerDiff(own, theirs)
	if c.sink != nil {
		c.sink.offerDiffs = append(c.sink.offerDiffs,
			fmt.Sprintf("%d\t%d\t%d\t%s\t%s", c.game, c.k, uint8(d.Player), onlyLeader, onlyFollower))
	}
}

// offerCost reads an M record's cost field ("gg/WUBRGC") as a PaymentCost, so a
// window that carries no readout of its own can still be filtered by the types
// the leader's locked cost can spend (CR 106.6).
func offerCost(text string) (decision.PaymentCost, bool) {
	generic, counts, ok := strings.Cut(text, "/")
	if !ok || len(generic) != 2 || len(counts) != offerTypes {
		return decision.PaymentCost{}, false
	}
	g, err := strconv.ParseUint(generic, 16, 32)
	if err != nil {
		return decision.PaymentCost{}, false
	}
	cost := decision.PaymentCost{Generic: uint32(g)}
	for i := 0; i < offerTypes; i++ {
		n, err := strconv.ParseUint(counts[i:i+1], 16, 32)
		if err != nil {
			return decision.PaymentCost{}, false
		}
		cost.Mana[i] = uint32(n)
	}
	return cost, true
}

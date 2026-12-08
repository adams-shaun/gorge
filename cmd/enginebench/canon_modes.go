// The canonical MODE ordinal of a modal ask: a mode's printed position.
package main

import (
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// modeOrdinal is the contract's MODE x for a KModes option: the mode's
// ordinal in the ability's printed mode list (CR 700.2). gorge numbers a
// filtered ask densely (a "choose one that hasn't been chosen" restriction,
// CR 700.2, and a mode with no legal target, CR 700.2a, drop out of
// Decision.ResumeModes), so option Index is a position in the eligible list,
// not the printed one. A cast's own mode ask (ResumeKind "cast_modes", an
// escalate spell's, CR 702.120a) is filtered the same way. The ask's ResumeModes and ResumeSA map it back; an ask
// without them (or a name not found) keeps Index, which is then the printed
// ordinal already.
func modeOrdinal(d *decision.Decision, o *decision.Option) int {
	if (d.ResumeKind != "modes" && d.ResumeKind != "cast_modes") || d.ResumeSA == nil || o.Index < 0 || o.Index >= len(d.ResumeModes) {
		return o.Index
	}
	name := d.ResumeModes[o.Index]
	for i, m := range effects.CharmOf(d.ResumeSA).Modes {
		if m == name {
			return i
		}
	}
	return o.Index
}

// wardElection reports whether a KModes ask is an "unless" election the
// contract poses as UNLESS (CR 118.12): a ward trigger's "counter it unless
// that player pays" (CR 702.21a; gorge's unless_pay ask with no source and
// options that name no object), or an ordinary "unless" ask of a resolving
// ability ("loses 5 life unless they discard a card"; the ask names its
// source). gaussian marks both UNLESS. A switched ask ("you may pay; if you
// do", Forge's UnlessSwitched$) is no unless cost: it stays the MODE 0 / 1
// pair, as gaussian's spell pay ask does.
func wardElection(d *decision.Decision) bool {
	if d.ResumeKind != "unless_pay" || len(d.Options) == 0 {
		return false
	}
	if d.Source != 0 && (d.ResumeSA == nil || effects.ActivationOf(d.ResumeSA).Has(effects.ActUnlessSwitched)) {
		return false
	}
	for i := range d.Options {
		o := &d.Options[i]
		if (d.Source == 0 && o.Obj != 0) || (o.Mode != decision.ModeUnlessPay && o.Mode != decision.ModeUnlessDecline) {
			return false
		}
	}
	return true
}

// unlessModes poses a ward election as UNLESS: PAY for the pay option and
// DECLINE for the other, purpose 0.
func (c *canonGame) unlessModes(d *decision.Decision) {
	if c.wardUnpayable(d) {
		// CR 702.21a: a payer who cannot pay has no election. gaussian poses
		// none (its cost-only readiness check), so neither does the follower:
		// decline unposed, the way gorge's own ward declines an unpayable life
		// cost (effWard).
		for i := range d.Options {
			if d.Options[i].Mode == decision.ModeUnlessDecline {
				c.choose(d, i)
				return
			}
		}
	}
	var cands []cand
	for i := range d.Options {
		act := xcanon.ActDecline
		if d.Options[i].Mode == decision.ModeUnlessPay {
			act = xcanon.ActPay
		}
		cands = append(cands, cand{code: xcanon.Pack(act, 0, 0, 0, 0), idx: i})
	}
	if ch, ok := c.pose(d, xcanon.KindUnless, 0, cands); ok {
		c.choose(d, ch.idx)
	}
}

// wardUnpayable reports whether the ward's payer cannot pay its cost now
// (CR 702.21a, 118.3): gorge's effWard skips the ask only for an unpayable
// life cost, while gaussian skips it for any cost the payer cannot meet.
func (c *canonGame) wardUnpayable(d *decision.Decision) bool {
	if c.e == nil || d.ResumeSA == nil {
		return false
	}
	raw := effects.ActivationOf(d.ResumeSA).UnlessCost
	return raw != "" && !c.e.UnlessCostPayable(d.Player, raw)
}

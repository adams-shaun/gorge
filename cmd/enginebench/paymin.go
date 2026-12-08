// Forced canonical-minimum payment (xpar-1204c).
//
// Gaussian pays a cast through its own mana window one `Action::Mana` at a
// time and chooses the set the canonical payment rule names (Grain Rule 2:
// fewest battlefield creature sources, then fewest sources, then the ascending
// list of their canonical refs). Gorge's PaymentAction offers the plan its own
// Rank chose and refuses any plan it did not offer, so a driver that answers a
// cast through `Payment` can only ever take gorge's plan: every payment then
// differs from gaussian's and the `payment` class (projection
// `battlefield.tapped`) is the first difference in most games, hiding whatever
// lies behind it.
//
// The announce-then-pay path (CR 601.2g) does not have that restriction:
// `Intent.Announce` begins the cast with no payment witness and the engine then
// poses a mana window whose options are one per (source, ability, colour). This
// file drives that window to the same canonical-minimum set gaussian picks, so
// both engines tap the same sources and the first difference moves past
// payment. It is a measurement-only driver, not an engine change and not the
// follow-the-leader payment contract: no plan is copied from the other engine,
// both sides compute the same rule from their own board.
package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// payStep is one activation of the canonical-minimum plan, named by identity
// (not by option index) so it survives the window being re-posed.
type payStep struct {
	obj     state.ObjID
	ref     uint16
	ability int
	sym     string
	// pick is 1 + the option of the colour ask a floated activation poses
	// next (canon_floatpick.go); 0 when it poses none.
	pick int
}

// payCand is one offered mana option with the mana it makes, probed on a clone.
type payCand struct {
	idx      int
	ref      uint16
	obj      state.ObjID
	ability  int
	sym      string
	creature bool
	prod     [6]int64
	// sac: the activation sacrifices its own source (a {T}, sacrifice-this
	// ability, CR 605.1a, 701.21a). Grain rule 2 makes such a source a
	// candidate only when no set without one pays.
	sac bool
	// pick: as payStep.pick.
	pick int
}

// announcedWindow reports whether d is the CR 601.2g window (it offers per
// source/ability mana options) rather than the legacy auto-fill window.
func announcedWindow(d *decision.Decision) bool {
	if d.ManaPayment == nil {
		return false
	}
	for i := range d.Options {
		if d.Options[i].Kind == "mana" {
			return true
		}
	}
	return false
}

// probeProduction makes a clone, activates the option on it and returns the
// mana the activation added, read from its ManaAdd events. Cloning is the only
// way for a driver to read an ability's production without re-implementing the
// corpus. Production is not the pool delta: the window spends the pool the
// moment it covers the owed cost, so a source that completes the payment by
// itself leaves the pool where it was.
func (c *canonGame) probeProduction(d *decision.Decision, optIndex int) ([6]int64, bool) {
	out, _, ok := c.probeProductionSac(d, optIndex)
	return out, ok
}

// probeProductionSac is probeProduction that also reports whether the
// activation took its own source off the battlefield (a sacrifice-this mana
// ability, CR 605.1a, 701.21a), read off the same clone.
func (c *canonGame) probeProductionSac(d *decision.Decision, optIndex int) ([6]int64, bool, bool) {
	var out [6]int64
	ce := c.e.Clone()
	cd := ce.Pending()
	if cd == nil || cd.Seq != d.Seq || optIndex >= len(cd.Options) {
		return out, false, false
	}
	src := cd.Options[optIndex].Obj
	n0 := len(ce.L.Events)
	if err := ce.Submit(decision.Intent{Seq: cd.Seq, Player: cd.Player, Choices: []int{optIndex}}); err != nil {
		return out, false, false
	}
	for _, ev := range ce.L.Events[n0:] {
		if ev.Kind == events.ManaAdd && ev.Player == d.Player && ev.Amount > 0 {
			out[probeManaSlot(ev.Counter)] += int64(ev.Amount)
		}
	}
	o := ce.G.Obj(src)
	sac := src != 0 && (o == nil || o.Zone != state.ZBattlefield)
	return out, sac, true
}

// probeManaSlot is engine/events' unexported manaAddSlot: the pool slot a
// ManaAdd counter lands in. The driver mirrors it because the event names a
// counter, not a slot.
func probeManaSlot(counter string) int {
	idx := state.MC
	if len(counter) == 2 && counter[0] == 'S' {
		idx = state.ManaIndex(counter[1])
	} else if _, slot, ok := state.TypedManaCounter(counter); ok {
		idx = slot
	} else if slot, ok := state.SnowTypedCounter(counter); ok {
		idx = slot
	} else if counter != "" {
		idx = state.ManaIndex(counter[0])
	}
	return idx
}

// payCands collects the window's mana options and probes each one's production.
func (c *canonGame) payCands(d *decision.Decision) []payCand {
	out := make([]payCand, 0, len(d.Options))
	type abKey struct {
		obj state.ObjID
		ab  int
	}
	// One probe per (source, ability): a colour-choice ability offers one option
	// per colour that differ only in the pip, so a single-pip production is
	// reused per colour instead of cloning once per option.
	probed := map[abKey][6]int64{}
	single := map[abKey]bool{}
	sacs := map[abKey]bool{}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "mana" {
			continue
		}
		k := abKey{obj: o.Obj, ab: o.Ability}
		prod, ok := probed[k]
		if !ok {
			var good, sac bool
			if prod, sac, good = c.probeProductionSac(d, i); !good {
				continue
			}
			probed[k] = prod
			sacs[k] = sac
			tot := int64(0)
			for _, v := range prod {
				tot += v
			}
			single[k] = tot == 1
		} else if single[k] && o.ManaSymbol != "" && len(o.ManaSymbol) == 1 &&
			strings.Contains("WUBRGC", o.ManaSymbol) {
			var p [6]int64
			p[strings.IndexByte("WUBRGC", o.ManaSymbol[0])] = 1
			prod = p
		} else if !single[k] {
			// A multi-pip colour choice (two mana of one chosen colour)
			// differs by more than the single pip, so each colour option needs
			// its own clone: reusing the first option's production would make
			// every colour produce the first one.
			if prod, ok = c.probeProduction(d, i); !ok {
				continue
			}
		}
		out = append(out, payCand{
			idx: i, ref: c.ref(o.Obj), obj: o.Obj, ability: o.Ability, sym: o.ManaSymbol,
			creature: c.isBattlefieldCreature(o.Obj), prod: prod, sac: sacs[k],
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].creature != out[j].creature {
			return !out[i].creature
		}
		if out[i].ref != out[j].ref {
			return out[i].ref < out[j].ref
		}
		return out[i].ability < out[j].ability
	})
	return out
}

// payMinPlan runs the canonical payment rule over the window's options: fewest
// creature sources, then fewest sources, then the ascending list of refs. It
// returns the chosen activations in ascending ref order. A source whose
// ability sacrifices it is a candidate only in a second pass, run when no set
// without one pays (grain rule 2, CR 605.1a, 601.2g).
func (c *canonGame) payMinPlan(cands []payCand, cost decision.PaymentCost, floatPool [6]int64) ([]payStep, bool) {
	keep := make([]payCand, 0, len(cands))
	for _, cd := range cands {
		if !cd.sac {
			keep = append(keep, cd)
		}
	}
	if len(keep) < len(cands) {
		if steps, ok := c.payMinSearch(keep, cost, floatPool); ok {
			return steps, true
		}
	}
	return c.payMinSearch(cands, cost, floatPool)
}

// payMinSearch is payMinPlan's search over one candidate list.
func (c *canonGame) payMinSearch(cands []payCand, cost decision.PaymentCost, floatPool [6]int64) ([]payStep, bool) {
	n := len(cands)
	var best []payStep
	var bestRank planRank
	found := false
	// Remaining-production prune and a node budget: a random seat can leave
	// twenty untapped sources, and an exhaustive search over them is not worth
	// the wall clock (the harness's own planner caps its search the same way).
	remCol := make([][6]int64, n+1)
	remTot := make([]int64, n+1)
	for i := n - 1; i >= 0; i-- {
		for col := 0; col < 6; col++ {
			remCol[i][col] = remCol[i+1][col] + cands[i].prod[col]
		}
		var t int64
		for col := 0; col < 6; col++ {
			t += cands[i].prod[col]
		}
		remTot[i] = remTot[i+1] + t
	}
	costTot := int64(cost.Generic)
	for col := 0; col < 6; col++ {
		costTot += int64(cost.Mana[col])
	}
	nodes := 20000
	picked := make([]int, 0, n)
	used := map[state.ObjID]bool{}
	var dfs func(i int, pool [6]int64, creatures int)
	dfs = func(i int, pool [6]int64, creatures int) {
		if canPayCost(cost, pool) {
			steps := make([]payStep, 0, len(picked))
			refs := make([]uint16, 0, len(picked))
			for _, pi := range picked {
				steps = append(steps, payStep{obj: cands[pi].obj, ref: cands[pi].ref,
					ability: cands[pi].ability, sym: cands[pi].sym, pick: cands[pi].pick})
				refs = append(refs, cands[pi].ref)
			}
			sort.Slice(steps, func(a, b int) bool { return steps[a].ref < steps[b].ref })
			sort.Slice(refs, func(a, b int) bool { return refs[a] < refs[b] })
			r := planRank{creatures: creatures, sources: len(picked), refs: refs}
			if !found || lessPlanRank(r, bestRank) {
				best, bestRank, found = steps, r, true
			}
			return
		}
		if i >= n || nodes <= 0 {
			return
		}
		var ptot int64
		for col := 0; col < 6; col++ {
			if pool[col]+remCol[i][col] < int64(cost.Mana[col]) {
				return
			}
			ptot += pool[col]
		}
		if ptot+remTot[i] < costTot {
			return
		}
		nodes--
		// prune: a set that already has more creature sources, or as many
		// sources as the best, can only tie or lose under the canonical rank.
		if found && (creatures > bestRank.creatures ||
			(creatures == bestRank.creatures && len(picked) >= bestRank.sources)) {
			return
		}
		s := &cands[i]
		if !used[s.obj] {
			used[s.obj] = true
			picked = append(picked, i)
			np := pool
			next := creatures
			if s.creature {
				next++
			}
			for col := 0; col < 6; col++ {
				np[col] += s.prod[col]
			}
			dfs(i+1, np, next)
			picked = picked[:len(picked)-1]
			used[s.obj] = false
		}
		dfs(i+1, pool, creatures)
	}
	dfs(0, floatPool, 0)
	return best, found
}

// anyTypeCost is cost with every coloured pip made generic when the payer may
// spend mana as though it were mana of any type on the spell card (CR 609.4b):
// a battlefield permanent the payer controls with the "ManaConvert ...
// AnyType->AnyType" static over spells that covers the card. Gaussian's
// canonical payment then ranks the sources by ref alone, so the follower's
// plan must too; plain cost otherwise.
func (c *canonGame) anyTypeCost(p state.PlayerID, card state.ObjID, cost decision.PaymentCost) decision.PaymentCost {
	// The static reaches a spell only; an ability of a creature pays its
	// pips as printed (CR 609.4b).
	if c.ctxAct == xcanon.ActActivate {
		return cost
	}
	o := c.e.G.Obj(card)
	if o == nil || o.Face() == nil {
		return cost
	}
	creature := o.Face().IsCreature()
	for _, id := range c.e.G.Zone(state.ZBattlefield, p) {
		po := c.e.G.Obj(id)
		if po == nil || po.Face() == nil {
			continue
		}
		for _, st := range po.Face().Statics {
			if st.Mode != "ManaConvert" || st.Params["ManaConversion"] != "AnyType->AnyType" ||
				st.Params["ValidSA"] != "Spell" {
				continue
			}
			switch st.Params["ValidCard"] {
			case "Creature.YouCtrl":
				if !creature {
					continue
				}
			case "Card.YouCtrl", "Card":
			default:
				continue
			}
			out := cost
			for i := range out.Mana {
				out.Generic += uint32(out.Mana[i])
				out.Mana[i] = 0
			}
			return out
		}
	}
	return cost
}

// notePayMinFallback counts one window the canonical-minimum plan did not
// answer, on the game and in the run's detail (PayMinFallbacks).
func (c *canonGame) notePayMinFallback() {
	c.payMinFallbacks++
	if c.st != nil {
		c.st.PayMinFallbacks++
	}
}

// payMinDebug reports whether the pay-min window trace is on.
func payMinDebug() bool { return os.Getenv("GORGE_PAYMIN_DEBUG") != "" }

// payMinWindow answers one CR 601.2g window with the next step of the plan,
// computing the plan at the window's first pose.
func (c *canonGame) payMinWindow(d *decision.Decision) bool {
	if d.ManaPayment.Card != c.payCard || c.payPlan == nil {
		c.payCard = d.ManaPayment.Card
		var floatPool [6]int64
		for i := 0; i < 6; i++ {
			if v := c.e.G.Players[d.Player].Pool[i]; v > 0 {
				floatPool[i] = int64(v)
			}
		}
		cands := c.payCands(d)
		steps, ok := c.payMinPlan(cands, c.anyTypeCost(d.Player, d.ManaPayment.Card, d.ManaPayment.Cost), floatPool)
		if !ok || len(steps) == 0 {
			c.notePayMinFallback()
			if payMinDebug() {
				c.payMinDumpNoPlan(d, cands, floatPool, ok)
			}
			c.payPlan = nil
			return c.autoFill(d)
		}
		c.payPlan = steps
		if payMinDebug() {
			fmt.Fprintf(os.Stderr, "paymin g=%d k=%d seat=%d card=0x%04x cost=%d/%v pool=%v n=%d\n",
				c.game, c.k, d.Player, c.ref(d.ManaPayment.Card), d.ManaPayment.Cost.Generic,
				d.ManaPayment.Cost.Mana, floatPool, len(cands))
			for _, cd := range cands {
				fmt.Fprintf(os.Stderr, "  cand ref=0x%04x ab=%d sym=%q cre=%v prod=%v\n",
					cd.ref, cd.ability, cd.sym, cd.creature, cd.prod)
			}
			for _, st := range steps {
				fmt.Fprintf(os.Stderr, "  step ref=0x%04x ab=%d sym=%q\n", st.ref, st.ability, st.sym)
			}
		}
	}
	// Answer the next planned step the window still offers. The window narrows
	// as the owed total shrinks (CR 106.6: mana this payment cannot spend is
	// not offered), so a later step can leave the list before its turn; take
	// the first remaining step that is still offered rather than abandoning
	// the plan over a re-posed window.
	for j := range c.payPlan {
		want := c.payPlan[j]
		for i := range d.Options {
			o := &d.Options[i]
			if o.Kind == "mana" && o.Obj == want.obj && o.Ability == want.ability && o.ManaSymbol == want.sym {
				c.payPlan = append(c.payPlan[:j:j], c.payPlan[j+1:]...)
				if len(c.payPlan) == 0 {
					// The plan is spent: the next window, even for the same
					// source (an ability activated again, a second payment
					// for one card), is a new payment and is planned afresh.
					// Keeping the empty plan made that window fall back to
					// gorge's own planner.
					c.payPlan = nil
				}
				return c.choose(d, i)
			}
		}
	}
	c.notePayMinFallback()
	c.payPlan = nil
	if payMinDebug() {
		fmt.Fprintf(os.Stderr, "paymin fallback g=%d k=%d card=0x%04x owed=%d/%v opts=%d\n",
			c.game, c.k, c.ref(d.ManaPayment.Card), d.ManaPayment.Owed.Generic,
			d.ManaPayment.Owed.Mana, len(d.Options))
	}
	return c.autoFill(d)
}

// payMinDumpNoPlan prints one no-plan fallback: the window's cost, owed amount
// and pool, the floating pool the planner used, every mana option with its
// probed production, and the planner's verdict.
func (c *canonGame) payMinDumpNoPlan(d *decision.Decision, cands []payCand, floatPool [6]int64, found bool) {
	mp := d.ManaPayment
	var tot [6]int64
	for _, cd := range cands {
		for i := 0; i < 6; i++ {
			tot[i] += cd.prod[i]
		}
	}
	nMana := 0
	for i := range d.Options {
		if d.Options[i].Kind == "mana" {
			nMana++
		}
	}
	fmt.Fprintf(os.Stderr, "PMX noplan g=%d k=%d seat=%d card=0x%04x cost=%d/%v owed=%d/%v wpool=%v float=%v found=%v manaopts=%d cands=%d prodsum=%v opts=%d\n",
		c.game, c.k, d.Player, c.ref(mp.Card), mp.Cost.Generic, mp.Cost.Mana, mp.Owed.Generic, mp.Owed.Mana,
		mp.Pool, floatPool, found, nMana, len(cands), tot, len(d.Options))
	for _, cd := range cands {
		fmt.Fprintf(os.Stderr, "PMX  cand i=%d ref=0x%04x ab=%d sym=%q cre=%v prod=%v\n", cd.idx, cd.ref, cd.ability, cd.sym, cd.creature, cd.prod)
	}
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "mana" {
			fmt.Fprintf(os.Stderr, "PMX  other i=%d kind=%s\n", i, o.Kind)
		}
	}
}

// autoFill answers the window the way the driver did before -pay-min.
func (c *canonGame) autoFill(d *decision.Decision) bool {
	for i := range d.Options {
		if d.Options[i].Kind == decision.OptAutoFill {
			c.choose(d, i)
			return true
		}
	}
	if c.payMin {
		// no auto-fill option: take the first mana option and re-plan
		for i := range d.Options {
			if d.Options[i].Kind == "mana" {
				c.choose(d, i)
				return true
			}
		}
	}
	c.stop(xcanon.ClassUnencodable, "payment window without an auto-fill option")
	return true
}

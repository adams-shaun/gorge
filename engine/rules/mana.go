package rules

import (
	"fmt"
	"slices"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/rules/pay"
	"github.com/adams-shaun/gorge/engine/state"
)

// commanderTaxFor composes base with the CR 903.8 commander tax: an
// additional generic {2} for each previous time id has been cast from the
// command zone this game. The amount is commanderTaxAmount, the one read both
// sides of the two-sided gate take over the same board: the legality offer
// (composedOfferCostInto) and the payment (beginCast captures it as
// taxGeneric), so an offered command-zone cast and the cost it charges cannot
// disagree -- the no-progress spin stalledCastLimit bounds is exactly what
// that disagreement used to cause.
//
// The tax is an additional cost, so CR 601.2f counts it in the total cost the
// increases and reductions compose over: every composition site joins it to
// the RAW generic before the modifiers (pay.CostMods.ApplyTaxedTo), never
// after them. Colored requirements are untouched.
//
// The Commander-format gate is explicit, not incidental: outside the format
// -- even when a card sits in the (usually empty) command zone -- base passes
// through unchanged. A card that is not its owner's commander, or a commander
// no longer in the command zone, is likewise untaxed.
func (e *Engine) commanderTaxFor(p state.PlayerID, id state.ObjID, base Cost) Cost {
	base.Generic += e.commanderTaxAmount(p, id)
	return base
}

// commanderTaxAmount is the CR 903.8 commander-tax generic amount for a
// command-zone commander cast by p: 2 per prior command-zone cast of id, 0
// for every other card, zone or format. It is the single O(1) tax read; both
// commanderTaxFor (the offer side) and beginCast's taxGeneric capture use it.
func (e *Engine) commanderTaxAmount(p state.PlayerID, id state.ObjID) int32 {
	if e.format != FormatCommander {
		return 0
	}
	o := e.G.Obj(id)
	if o == nil || o.Zone != state.ZCommand {
		return 0
	}
	for k, cid := range e.G.Players[p].Commanders {
		if cid != id {
			continue
		}
		if n := e.G.Players[p].CmdCasts[k]; n > 0 {
			return 2 * n
		}
		return 0
	}
	return 0
}

// castOfferBase is the composed RAW base every ordinary cast offer is gated on:
// the printed mana cost with CR 702.51 Convoke's creatures and CR 702.126
// Improvise's artifacts credited as generic, in that order (improviseCost
// excludes convokeTaps so one permanent is never committed twice). It is ONE
// helper so the plain cast offer (engine/rules/legal.go's hand walk) and the
// MayFlashCost alternate offer (engine/rules/mayflash.go) cannot drift: the mayflash
// offer charges the same base PLUS its extra cost, and both must price the
// printed cost identically. Returns a value (not the committed taps) because
// the offer gate only needs the credit; the actual commitment is re-derived
// per cast by convokeAsk.
func (e *Engine) castOfferBase(p state.PlayerID, id state.ObjID) Cost {
	// Without either keyword both credits are the identity (convokeCost and
	// improviseCost return the cost they were handed), so the raw base is
	// the answer and the two Cost round trips are skipped.
	if !e.hasCastConvoke(id) && !e.hasCastImprovise(id) {
		return pay.RawBaseCost(asPayer(e), p, id)
	}
	base, taps := e.convokeCost(p, id, pay.RawBaseCost(asPayer(e), p, id))
	base, _ = e.improviseCost(p, id, base, taps)
	return base
}

// convokeTaxOfferCredit is the CR 702.51 Convoke / CR 702.126 Improvise
// offer credit measured over the CR 903.8 taxed total, for the command-zone
// plain cast offer. castOfferBase credits the taps against the printed cost
// only and offerCostFor then adds the commander tax on top, so the credit
// never reaches the tax; but convoke and improvise pay the spell's TOTAL
// cost (CR 702.51a, 702.126a) and the tax is part of that total (CR 903.8),
// so a commander's spare untapped creatures and artifacts pay the {2}
// exactly as they pay the printed generic. The gate answers what the
// payment charges: manaToPay composes mods.ApplyTaxed(resolvedMana,
// taxGeneric) and convokeAsk prices the announcement over that taxed total.
//
// The credit is castOfferBase's own greedy pass (convokeCost then
// improviseCost, so one permanent is never committed twice and the two
// readings cannot drift) over the base with the tax folded into the
// generic, returned as the committed credit in extra offer reductions: a
// plain generic reduction for generic paid and an IgnoreGeneric per-pip
// reduction for each colour face a convoke creature paid, which the
// composition applies after the tax joins the generic -- the same shape and
// placement the assist credit takes. Returns nil with neither keyword or
// when the pass commits nothing; with a zero tax (a commander's first cast)
// it is exactly castOfferBase's credit, so the first cast reads the same
// credit a hand cast gets.
func (e *Engine) convokeTaxOfferCredit(p state.PlayerID, id state.ObjID, base Cost, tax int32) []costMod {
	if !e.hasCastConvoke(id) && !e.hasCastImprovise(id) {
		return nil
	}
	taxed := base
	taxed.Generic = addClampedGeneric(taxed.Generic, int64(tax))
	credited, taps := e.convokeCost(p, id, taxed)
	credited, arts := e.improviseCost(p, id, credited, taps)
	if len(taps) == 0 && len(arts) == 0 {
		return nil
	}
	var out []costMod
	if g := taxed.Generic - credited.Generic; g > 0 {
		out = append(out, costMod{Generic: g})
	}
	var pip costMod
	for i := range credited.Colored {
		if d := taxed.Colored[i] - credited.Colored[i]; d > 0 {
			pip.HasColor = true
			pip.IgnoreGeneric = true
			pip.Colored[i] = d
		}
	}
	if pip.HasColor {
		out = append(out, pip)
	}
	return out
}

// offerCostFor is the CR 601.2f-composed cost an offer is gated on: the
// selected base cost (a spell's printed mana cost, or an alternative/
// flashback/surge/kicker cost) plus (for a spell) the CR 903.8 commander tax,
// with RaiseCost then ReduceCost applied to that total's Generic: the tax is
// an additional cost, part of the total the reductions apply to
// (pay.CostMods.ApplyTaxedTo). {X} is not yet chosen at offer time, so it
// contributes zero generic here and is not reduced; the offer stays
// conservative (a spell offering itself is withheld only when even X=0 is
// unpayable) while the actual charge (manaToPay) applies the modifiers after
// X is folded -- the two never disagree on a card with no {X} in its cost.
func (e *Engine) offerCostFor(p state.PlayerID, id state.ObjID, base Cost, scope costScope) Cost {
	return e.offerCostForUsing(e.collectCostStatics(), p, id, base, scope)
}

func (e *Engine) offerCostForUsing(statics costStaticViews, p state.PlayerID, id state.ObjID, base Cost, scope costScope) Cost {
	return e.composedOfferCost(p, id, base, e.costModifiersWithTargetsUsing(statics, p, id, scope, nil, false), scope)
}

// composedOfferCost is offerCostFor with the modifier collection factored
// out, so offerCastable can evaluate the composition once and reuse it for
// both the per-face enumeration and the composed castable check.
func (e *Engine) composedOfferCost(p state.PlayerID, id state.ObjID, base Cost, mods costMods, scope costScope) Cost {
	var c Cost
	e.composedOfferCostInto(&c, p, id, &base, &mods, scope)
	return c
}

// composedOfferCostInto is composedOfferCost writing the composition into
// *dst, reading *base and *mods in place (neither is written).
func (e *Engine) composedOfferCostInto(dst *Cost, p state.PlayerID, id state.ObjID, base *Cost, mods *costMods, scope costScope) {
	*dst = *base
	tax := int32(0)
	if scope.Kind != "Ability" && scope.Kind != "Foretell" && scope.Kind != "Static" {
		tax = e.commanderTaxAmount(p, id)
	}
	mods.ApplyTaxedTo(dst, tax)
}

// creatureManaOfferCredit is the conservative generic credit Heirloom Epic's
// `TapCreaturesForMana` ability grants: one per candidate creature not already
// relied on as a mana source by the ordinary pool/window feasibility probe,
// capped at the cost's generic. The offer gate prices the ability with it and
// the plan composes the identical cost, so the witness and the gate agree on
// what the activation owes before its creature contributions are elected.
func (e *Engine) creatureManaOfferCredit(p state.PlayerID, id state.ObjID, base Cost) int32 {
	if base.Generic <= 0 {
		return 0
	}
	var credit int32
	for _, oid := range pay.CreatureManaCandidates(asPayer(e), p, id, base.Tap) {
		if !e.untappedManaSource(p, oid) {
			credit++
		}
	}
	if credit > base.Generic {
		credit = base.Generic
	}
	return credit
}

// offerCastable is THE offer-side gate every cast/activation option is gated
// on. base is the RAW (pre-modifier) cost beginCast stores in pendingCast
// for this exact option and scope the costScope its modifiers are collected
// with, so the gate composes the very charge the payment will make: the
// scope's CR 601.2f modifiers over base plus (for a spell) the CR 903.8
// commander tax, which is part of the total they compose over.
//
// The mana feasibility question is posed over the still-unresolved flexible
// pip faces (costMods.feasibleAny): with a SetCost/MinMana floor in the
// composition, CR 202.4b's generic-face mana value of an unresolved twobrid
// pip can overprice the cheaper face the announcement resolves it to, and a
// composed-payable offer would then have no legal announcement. castable on
// the composed cost runs on top, supplying the non-mana parts (Sac/Discard/
// SubCounter/Tap) the enumeration does not model; composed and per-face
// feasibility are conjunctive, and the stricter composed answer can only
// withhold a legal offer (the safe direction), never offer an illegal one.
func (e *Engine) offerCastable(p state.PlayerID, id state.ObjID, base Cost, scope costScope, ability bool) bool {
	return e.offerCastableUsing(e.collectCostStatics(), p, id, &base, scope, ability, nil)
}

// offerCastablePotential is offerCastable for a cast or activation offered
// outside the priority walk (a madness ask mid-resolution): CR 601.2g lets the
// caster activate mana abilities while paying, so the gate prices the mana
// against the pool plus every untapped source, not against the floating pool
// alone. The bound is restriction-aware (potentialManaFor with this payment's
// descriptor): a source whose RestrictValid$ cannot spend on THIS cast
// contributes nothing, exactly as it cannot at the payment (CR 106.6). The
// payment window the cast opens is what actually taps the sources.
func (e *Engine) offerCastablePotential(p state.PlayerID, id state.ObjID, base Cost, scope costScope, ability bool) bool {
	desc := paymentFor(id, ability, base)
	hyp := e.potentialManaFor(p, &desc)
	return e.offerCastableUsing(e.collectCostStatics(), p, id, &base, scope, ability, &hyp)
}

// offerCastableUsing is offerCastable's core with the statics collected
// once (the walk shares one collection) and the mana pool optionally
// overridden: hyp nil is the ordinary real-pool gate, hyp non-nil prices the
// mana feasibility against the potential-action walk's hypothetical bound
// (the pool the seat would hold after floating every untapped source) while
// every non-mana read stays real. The two modes share one body, so the walk
// cannot drift from the offer it mirrors.
//
// base is read in place and never written: a step that reshapes the cost
// (fixLifeXCost, the XMin$ floor) works on a local copy.
func (e *Engine) offerCastableUsing(statics costStaticViews, p state.PlayerID, id state.ObjID, base *Cost, scope costScope, ability bool, hyp *state.Mana) bool {
	return e.offerCastableUsingExtra(statics, p, id, base, scope, ability, hyp, nil)
}

// offerCastableUsingExtra is offerCastableUsing priced with extra reductions
// appended to the composed modifiers: the cast-time optional reductions
// (defilerAsk) the caster may still elect, which the statics cannot know.
func (e *Engine) offerCastableUsingExtra(statics costStaticViews, p state.PlayerID, id state.ObjID, base *Cost, scope costScope, ability bool, hyp *state.Mana, extra []costMod) bool {
	// The SVar-fixed PayLife<X> conversion (fixLifeXCost) shapes the cost the
	// gate prices into the exact cost the payment will store (beginCast and
	// beginActivation convert through the same helper), so an offered cost and
	// the charge can never disagree about the life part. A face whose SVar:X
	// body is present but unresolvable is WITHHELD here -- the fail-closed
	// direction the rest of the cost grammar takes -- rather than offered with
	// an arbitrary announcement.
	// fixLifeXCost is the identity on a cost with no PayLife<X> or announced
	// ExileFromGrave<X> part.
	var local Cost
	if pay.CostHasSVarX(*base) {
		var ok bool
		if local, ok = pay.FixLifeXCost(asPayer(e), p, id, *base); !ok {
			return false
		}
		base = &local
	}
	// The activated ability's own XMin$ parameter: the
	// same announcement floor xAsk folds from the ability being activated,
	// read here off scope.ab -- the exact printed or granted SA the offer walk
	// scoped. The fold RAISES the cost's own XMin<N> bound by maximum and
	// stops there: feasibleAny's bound pricing (WithX at the smallest legal
	// announcement) composes the cheapest legal price from it, so the offer
	// gate and xAsk share one floor answer and an unannounced cost still
	// reports no charge. A cost that announces no X binds nothing: no {X} pip
	// and no announced-X part means no announcement exists to floor.
	if scope.Ab != nil && costAnnouncesX(*base) {
		if n := xMinAbilityParam(scope.Ab); n > base.XMin {
			if base != &local {
				local = *base
				base = &local
			}
			base.XMin = n
		}
	}
	// mayApply/provenance capture what the potential-target retry below
	// needs to know of this pass (offerRetryFutile).
	mayApply := false
	mods := e.costModifiersCompose(statics, p, id, scope, nil, false, 0, &mayApply)
	provenance := e.CostProvenanceSeen
	if len(extra) > 0 {
		mods.Reduces = append(slices.Clone(mods.Reduces), extra...)
	}
	// A Waterbend<N>/<X> part carried by the cost itself (an ability's own
	// Cost$ like Giant Koi's, or a spell's optional-cost part) credits the
	// same taps a RaiseCost Waterbend does (mods.waterbend), so the offer is
	// priced with the help the payment will offer.
	if base.Waterbend > 0 {
		mods.Waterbend = addClampedGeneric(mods.Waterbend, int64(base.Waterbend))
	}
	if base.WaterbendX {
		mods.WaterbendX = true
		mods.WaterbendPartX++
	}
	// withWaterbendOfferCredit returns mods unchanged unless some waterbend
	// credit is wanted (its want is 0 when both counts are).
	if mods.Waterbend != 0 || mods.WaterbendPartX != 0 {
		mods = e.withWaterbendOfferCredit(p, id, base.Tap, base.XMin, mods)
	}
	// Heirloom Epic's ability replaces generic mana with elected creature taps.
	// Offer only a conservative bound: never count a creature also relied on as
	// a mana ability by the ordinary pool/window feasibility probe. The real
	// cost is unchanged; the selected contributions are charged at payment.
	if pay.TapCreaturesForMana(scope.Ab) {
		if credit := e.creatureManaOfferCredit(p, id, *base); credit > 0 {
			mods.Reduces = append(append([]costMod(nil), mods.Reduces...), costMod{Generic: credit})
		}
	}
	tax := int32(0)
	if scope.Kind != "Ability" && scope.Kind != "Foretell" && scope.Kind != "Static" {
		tax = e.commanderTaxAmount(p, id)
	}
	delve := int32(0)
	// Delve reduces a SPELL's cost only (CR 702.66a): an ability, a foretell or
	// a special action the permanent with Delve carries pays its full cost
	// (Gurmag Angler equipped with a Rock).
	if scope.Kind == "Spell" && e.hasCastDelve(id, false) {
		delve = int32(len(e.G.Zone(state.ZGraveyard, p)))
	}
	// The zero-spend shape's offer gate (stat:ManaRestriction, Hogaak's "You
	// can't spend mana to cast this spell"): the offer is the integrated
	// credit question -- can the cast's whole cost be paid by its Convoke
	// taps and Delve potential alone (manaSpendOfferCovers, over the RAW cost
	// composed with the same modifiers and tax the ordinary gate prices
	// with)? castOfferBase's generic-only Convoke credit cannot see a pip's
	// colour face, so the ban does not reuse it. An offer the pay step then
	// refuses is a rewind, so the same credits the announcement gates enforce
	// (validateCastContributions' coverage, announceFeasible's fold,
	// delveAsk's forced shortfall) are exactly what the offer promises here,
	// and no answer inside the payment can spend a unit of mana the offer
	// never promised. A cost carrying a component the credit cannot price
	// (an unfixed {X}, a Phyrexian or hybrid-Phyrexian pip whose life face is
	// a legal non-mana payment, snow mana) is withheld outright: the
	// fail-closed direction, never an offer whose every legal answer is
	// refused. The target-dependent reduction retry below is skipped: a
	// reduction can only free generic for the Delve potential, and the
	// potential-target census is the one place the composed modifiers may
	// differ from this pass -- a targeted zero-spend carrier under-credits
	// and stays withheld rather than promising a repricing it has not proved.
	desc := offerPayment(id, ability, scope)
	if !ability {
		desc.NoMana = manaSpendCastBan(e.G, id)
	}
	if desc.NoMana {
		raw := pay.RawBaseCost(asPayer(e), p, id)
		var composed Cost
		e.composedOfferCostInto(&composed, p, id, &raw, &mods, scope)
		if !manaSpendOfferCovers(e, p, id, composed, delve) {
			return false
		}
		return pay.NonManaCastableP(asPayer(e), p, id, &composed, ability, tapCostSAKind(scope.Ab))
	}
	// CR 702.132a: another seat may fund the generic part, so the offer prices
	// the potential assist beside the caster's own mana. This is why the
	// offer must not withhold a cast the caster can only colour-fund: that is
	// exactly the case Assist exists for. The reduction is added to `extra` as
	// well as to the composed mods so the target-dependent retry below carries
	// the same credit.
	if !ability {
		if credit := e.assistOfferCredit(p, id, base.Generic+tax); credit > 0 {
			assist := costMod{Generic: credit}
			extra = append(slices.Clone(extra), assist)
			mods.Reduces = append(slices.Clone(mods.Reduces), assist)
		}
	}
	if !e.manaFeasiblePricedP(p, desc, base, &mods, tax, delve, hyp) {
		// A target-dependent reducer cannot be in the ordinary pre-target
		// snapshot, but it may make one legal target choice payable. Retry with
		// exactly those potential reductions; target-dependent raises/floors
		// remain absent until the actual target is known (see the helper's
		// contract).
		//
		// The two passes differ ONLY through ValidTarget$: it is the one
		// place costStaticApplies reads the targets, and the potential pass
		// skips just the ValidTarget$ raises/floors. With no cost static
		// carrying the key, both passes compose the same modifier set, so the
		// retry would re-ask the exact question that just failed: the target
		// census (a pure read) is skipped, not changed.
		var potential costMods
		potentialOK := false
		if futile := pay.OfferRetryFutile(scope, &mods, mayApply, provenance); statics.validTarget && (!futile || walkSkipVerify) {
			potential, potentialOK = e.potentialCostModsUsing(statics, p, id, scope, e.costPotentialTargets(p, id, scope), 0, func(m costMods) bool {
				if len(extra) > 0 {
					m.Reduces = append(slices.Clone(m.Reduces), extra...)
				}
				if !e.manaFeasiblePriced(p, desc, *base, m, tax, delve, hyp) {
					return false
				}
				var c Cost
				e.composedOfferCostInto(&c, p, id, base, &m, scope)
				return pay.NonManaCastableP(asPayer(e), p, id, &c, ability, tapCostSAKind(scope.Ab))
			})
			if futile && potentialOK {
				panic(fmt.Sprintf("rules: futile potential-target retry for obj %d accepted %+v", id, potential))
			}
		}
		if potentialOK {
			mods = potential
			if len(extra) > 0 {
				mods.Reduces = append(slices.Clone(mods.Reduces), extra...)
			}
		} else if accepted, ok := e.offerSacXModsGated(p, id, ability, base, statics, scope, tax, delve, hyp); ok {
			// The cost announces a Sac<X/Spec> count whose resulting X-dependent
			// reduction (Dargo's "{2} less for each permanent sacrificed this
			// way", read through Count$xPaid) can make the cast payable at a
			// nonzero X the X=0 snapshot misprices. Accept when, and only when,
			// SOME legal announcement is payable -- the same announced-X
			// recomputation manaToPay makes after the announcement, applied at
			// the gate so the offer and the charge agree.
			mods = accepted
		} else if accepted, ok := e.offerNamedModsGated(p, id, ability, base, &mods, statics, scope, tax, delve, hyp); ok {
			// A RaiseCost part counted by a named announcement (Explosive
			// Singularity's "tap any number of untapped creatures ... costs
			// {1} less for each creature tapped this way") can make the cast
			// payable at a nonzero announcement the 0 snapshot misprices --
			// the offerSacXMods sweep, for the named count.
			mods = accepted
		} else {
			return false
		}
	}
	// feasibleAny has established the mana half for a specific announced face
	// when a floor or Color$ reduction is face-sensitive. Do not re-check
	// that result against the unresolved Cost: Color$ W can make the W half
	// of {W/U} free, while applying it before that half is chosen sees no W
	// pip at all. The remaining cost parts are face-independent, so this
	// shared tail preserves every Sac/Discard/counter/tap legality check.
	var composed Cost
	e.composedOfferCostInto(&composed, p, id, base, &mods, scope)
	return pay.NonManaCastableP(asPayer(e), p, id, &composed, ability, tapCostSAKind(scope.Ab))
}

// offerSacXMods is the offer gate's announced-sacrifice-count affordability
// sweep. A cost carrying a Sac<X/Spec> part announces its count as X (CR
// 601.2b), and a ReduceCost static that reads the paid X (Dargo, the
// Shipwrecker's SVar:X:Count$xPaid over SVar:Y:SVar$X/Times.2) is evaluated
// with X=0 in the ordinary pre-announcement snapshot -- so a cast the player
// can only afford AFTER reducing the cost is never offered. This walks every
// legal announcement (1..the matching permanents the payer can sacrifice,
// the same bound xAsk computes) and reprices exactly the way manaToPay's
// post-announcement recomputation does: the announced cost (base folded at X)
// plus the commander tax, under the X-bound modifiers. It returns the
// modifier snapshot of the first feasible announcement, so the caller's
// composed cost and payment agree; ok=false means no legal announcement is
// payable and the cast must stay withheld (the fail-closed direction, never
// a bypass of mana feasibility for every Sac<X> spell). X=0 is deliberately
// not swept here -- the caller already priced it, and an all-zero reduction
// would merely repeat that answer.
func (e *Engine) offerSacXMods(p state.PlayerID, id state.ObjID, ability bool, base Cost, statics costStaticViews, scope costScope, tax, delve int32, hyp *state.Mana) (costMods, bool) {
	if !pay.CostAnnouncesSacX(base) {
		return costMods{}, false
	}
	// Every announced Sac part pays the SAME X. The smallest candidate
	// pool bounds the search, but overlapping pools may require more
	// distinct objects than either pool alone can supply.
	maxX := int32(0)
	boundSet := false
	for _, part := range base.Sac {
		if !part.Announced {
			continue
		}
		n := int32(len(pay.SacrificeCostCandidates(asPayer(e), p, id, part, ability)))
		if !boundSet || n < maxX {
			maxX = n
			boundSet = true
		}
	}
	if maxX <= 0 {
		return costMods{}, false
	}
	// The potential-target variant is the same "does SOME legal announcement
	// exist" relaxation the ordinary retry above makes; target-dependent
	// raises and floors stay absent (they can only raise the price).
	targets := e.costPotentialTargets(p, id, scope)
	for x := int32(1); x <= maxX; x++ {
		if !pay.SacrificeCostAssignable(asPayer(e), p, id, base.Sac, ability, x) {
			continue
		}
		announced := base.WithX(x)
		mods := e.costModifiersWithTargetsXUsing(statics, p, id, scope, nil, false, x)
		if e.manaFeasiblePriced(p, offerPayment(id, ability, scope), announced, mods, tax, delve, hyp) {
			return mods, true
		}
		if len(targets) == 0 {
			continue
		}
		if candidateMods, ok := e.potentialCostModsUsing(statics, p, id, scope, targets, x, func(m costMods) bool {
			return e.manaFeasiblePriced(p, offerPayment(id, ability, scope), announced, m, tax, delve, hyp)
		}); ok {
			return candidateMods, true
		}
	}
	return costMods{}, false
}

// costPotentialTargets returns the legal target candidates that can make a
// target-conditional reduction available at offer time. The final selection
// is still repriced before payment; this is only the "does SOME legal
// announcement exist" half of CR 601.2. Modal spells have no selected mode
// yet and therefore conservatively contribute no potential discount.
func (e *Engine) costPotentialTargets(p state.PlayerID, id state.ObjID, scope costScope) []state.Target {
	sa := pay.CostTargetingSA(e.G, id, scope)
	if sa == nil || !effects.TargetsOf(sa).Targeted() || sa.ParamStr(cards.PKChoices) != "" {
		return nil
	}
	var excludeSelf state.ObjID
	if scope.Kind != "Ability" {
		excludeSelf = id
	}
	candidates := e.legalTargetCandidates(p, id, excludeSelf, sa)
	out := make([]state.Target, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.kind == "player" {
			out = append(out, state.Target{Player: candidate.player, IsPlayer: true})
		} else {
			out = append(out, state.Target{Obj: candidate.obj})
		}
	}
	return out
}

// costAmountTargets trims a potential-target census to a COMPLETE LEGAL TARGET
// ASSIGNMENT before a target-relative Amount$ reads it. The offer gate's
// potential pass hands the whole costPotentialTargets census to the modifier
// composition so every ValidTarget$/ValidSpell$ rule can match against SOME
// candidate, but an Amount$ that counts the cast's targets (Battlefield
// Thaumaturge's TargetedObjectsDistinct, "for each creature it targets") must
// see only as many targets as the declaration actually announces -- pricing
// every legal candidate at once would reduce the cost by the census size and
// offer a cast the table can never complete. The size is resolvedTargetBounds'
// own maximum (the most targets a reduction reading the count can see, and so
// the reduction-favourable witness the existential offer gate wants), capped
// at the census. A resolved maximum of 0 (the "instead" idiom) yields the
// empty assignment, never a target the declaration may not announce. Only the
// potential pass calls this: a non-potential composition already carries the
// announced targets, which are a legal assignment by construction. The chosen
// targets are always repriced at CR 601.2c/h.
func (e *Engine) costAmountTargets(p state.PlayerID, id state.ObjID, scope costScope, targets []state.Target) []state.Target {
	if len(targets) == 0 {
		return targets
	}
	sa := pay.CostTargetingSA(e.G, id, scope)
	if sa == nil {
		return targets
	}
	_, max := e.resolvedTargetBounds(p, id, sa, 0)
	// A resolved maximum of 0 (the "instead" idiom) must yield the empty
	// assignment even when the census holds a single candidate: the bound is
	// resolved BEFORE the size fast path so one candidate can never stand in
	// for a target the declaration is not allowed to announce.
	if max == 0 {
		return nil
	}
	if max < 0 || max >= len(targets) {
		return targets
	}
	return targets[:max]
}

// SpellEffectiveCost returns id's non-X own spell cost after offer-time cost
// modifiers, in Forge notation. It is scoped to the hand -- the only zone the
// cast-offer walk (engine/rules/legal.go) prices -- so a battlefield permanent or a
// graveyard flashback card never carries an "effective cast cost" it cannot
// use. It deliberately declines alternative/dynamic shapes rather than
// presenting an incomplete amount.
func (e *Engine) SpellEffectiveCost(p state.PlayerID, id state.ObjID) string {
	o := e.G.Obj(id)
	if o == nil || o.Face() == nil || o.Zone != state.ZHand {
		return ""
	}
	f := o.Face()
	// CR 118.6 / 202.1b: a face with no printed mana cost has no plain cast to
	// price. This is NOT f.SpellAbility() == nil: a vanilla creature or an
	// activated-ability permanent has no SP$ line and is still cast for its
	// printed cost. The parser leaves the field empty when a script has no
	// ManaCost line.
	if f.ManaCost == "" || isNoManaCost(f.ManaCost) {
		return ""
	}
	base := e.parseCost(f.ManaCost)
	if base.X != 0 || base.XMin != 0 || base.WaterbendX {
		return ""
	}
	// The own-cost projection does not price alternate cast faces or extra
	// costs. The ordinary face spell shape is the only supported case here.
	if sa := f.SpellAbility(); sa != nil && (sa.ParamStr(cards.PKAlternativeCost) != "" || sa.ParamStr(cards.PKCost) != "") {
		return ""
	}
	mods := e.costModifiersWithTargetsUsing(e.collectCostStatics(), p, id, spellScope(""), nil, false)
	if mods.HasExtra || mods.SetFloor != 0 || mods.RaiseX != 0 {
		return ""
	}
	cost := e.offerCostFor(p, id, base, spellScope(""))
	if cost.X != 0 {
		return ""
	}
	// Compare NORMALIZED costs on both sides: f.ManaCost is the raw printed
	// string, whose colour order / pip spelling formatCost may re-render
	// identically-in-meaning but differently in text ({2 G B} -> "2 B G").
	// A raw-vs-normalized compare would then report a spurious "effective"
	// cost for a card no static touches. Normalizing the base first makes an
	// unchanged card read unchanged however its printed string is spelled,
	// while a real RaiseCost/ReduceCost still differs after normalization.
	if formatCost(cost) == formatCost(base) {
		return ""
	}
	return formatCost(cost)
}

// AbilityCosts returns id's non-mana activated-ability costs after the same
// offer-time RaiseCost/ReduceCost composition legalActions applies. The order
// is the face's authored ability order. This is a projection helper: it emits
// no event and mutates no game state.
func (e *Engine) AbilityCosts(p state.PlayerID, id state.ObjID) []string {
	o := e.G.Obj(id)
	if o == nil || o.Face() == nil {
		return nil
	}
	var out []string
	for _, ab := range o.Face().Abilities {
		if ab.Kind != "AB" || cards.IsManaAbilitySA(ab) {
			continue
		}
		out = append(out, e.abilityOfferCost(p, id, ab))
	}
	return out
}

// abilityOfferCost is one activated ability's offer-time cost in Forge
// notation: the printed Cost$ with its own ReduceCost$ and the applicable
// RaiseCost/ReduceCost statics composed. AbilityCosts projects it onto the
// card, and legalActionsPriced stamps it on the ability's "ability" option,
// so the two can never disagree about what an activation will charge.
func (e *Engine) abilityOfferCost(p state.PlayerID, id state.ObjID, ab *cards.SA) string {
	return formatCost(abilityOfferCostOf(e, p, id, ab))
}

// offerCostHost is the narrow slice of the engine abilityOfferCostOf reads; a
// free function over it keeps the composed cost out of the engine's method
// surface (codeshape's EngineSurface).
type offerCostHost interface {
	abilityCompiledCost(sa *cards.SA) *compiledCost
	ownReduceCost(p state.PlayerID, id state.ObjID, ab *cards.SA, targets, allTargets []state.Target, merged int) int32
	ownAbilityRaiseCost(p state.PlayerID, id state.ObjID, ab *cards.SA, merged int) (raise Cost, has, ok bool)
	powerUpReducedCost(id state.ObjID, ab *cards.SA, cost Cost) Cost
	offerCostFor(p state.PlayerID, id state.ObjID, base Cost, scope costScope) Cost
}

// abilityOfferCostOf is abilityOfferCost's composed cost before it is
// rendered.
func abilityOfferCostOf(e offerCostHost, p state.PlayerID, id state.ObjID, ab *cards.SA) Cost {
	cost := e.abilityCompiledCost(ab).Cost
	// The ability's own RaiseCost$ (Loreseeker's Stone): the same
	// composition the offer gate and beginActivation's charge apply, so
	// the decision's displayed cost is the cost the payment will charge.
	// An unpriceable raise renders without its surcharge here: the gate
	// withheld any ability whose raise it could not price, so no option
	// carries this composition.
	if raise, has, ok := e.ownAbilityRaiseCost(p, id, ab, 0); ok && has {
		cost = cost.Plus(raise)
	}
	// The ability's own ReduceCost$ (Otawara's Channel): the same
	// composition the offer gate and beginActivation's charge apply, so
	// the decision's displayed cost is the cost the payment will charge.
	if n := e.ownReduceCost(p, id, ab, nil, nil, 0); n > 0 && cost.Generic >= n {
		cost.Generic -= n
	} else if n > 0 {
		cost.Generic = 0
	}
	cost = e.powerUpReducedCost(id, ab, cost)
	return e.offerCostFor(p, id, cost, abilityScope(ab))
}

// manaActivationCostMarker is the wire marker added to a priority
// window's "activate" option (decision.Option.Cost): the formatCost rendering
// of the FIRST available mana ability (face order, deterministic) whose cost
// is more than a bare tap, "" when every available ability is a bare tap —
// so a plain land's option carries no field and every existing option list
// serialises byte-identically. The engine already gates the offer through
// manaAbilityPayable, which parses and prices the whole cost, so the marker
// costs no new rules knowledge at the offer site; it exists purely so a
// client that (rightly) does not count a bare tap as a play can still tell
// the Lion's Eye Diamond window it must show the player.
//
// The cost is the configured text's compiled parse (compiledCostOf, the same
// ParseCost result frozen), so the per-offer read neither re-parses nor
// copies it; only a marked ability's cost is formatted.
func (e *Engine) manaActivationCostMarker(abilities []*cards.SA) string {
	for _, ma := range abilities {
		// A configured ability's facts carry the same compiled cost
		// (mana_safacts.go), read through its pointer.
		var cc *compiledCost
		if mf := e.manaFactsOf(ma); mf != nil {
			cc = mf.cost
		} else {
			cc = e.abilityCompiledCost(ma)
		}
		if cc.BeyondTap {
			return cc.Formatted()
		}
	}
	return ""
}

// PayLifeInsteadOfB (pay.Engine) reports whether p's side of the battlefield
// carries a Continuous static granting PayLifeInsteadOf:B to p (K'rrik's
// static granting that keyword to its controller). Every mana payment and
// every cast/activation offer gate consults it, so a plain {B} pip is
// payable with 2 life anywhere K'rrik is in play under its controller.
func (pe *payEval) PayLifeInsteadOfB(p state.PlayerID) bool {
	e := (*Engine)(pe)
	for _, sv := range e.activeStatics("Continuous") {
		// A member equal to the keyword needs the keyword as a substring, so
		// the allocation-free substring test rejects every other static
		// before the list is split.
		if raw := sv.ParamStr(cards.PKAddKeyword); !strings.Contains(raw, "PayLifeInsteadOf:B") ||
			!slices.Contains(cards.SplitKeywordList(raw), "PayLifeInsteadOf:B") {
			continue
		}
		if effects.MatchesPlayerSpec(e.G, sv.ParamStr(cards.PKAffected), p, sv.Controller) {
			return true
		}
	}
	return false
}

// MayPlayRider (pay.Engine) reports the may-play payment riders an active
// may-play grant of p's extends to the card id being cast: AnyColor for
// MayPlayIgnoreColor$ True, AnyType for MayPlayIgnoreType$ (Rakdos, the
// Muscle's "mana of any type can be spent to cast those spells"). A rider
// counts when its grant is p's, its AffectedZone names the card's CURRENT
// zone (so a card being cast the ordinary way from hand never inherits an
// exile grant), and the Affected$ spec matches the card. The IsRemembered
// predicate inside a grant's spec is matched against the CONTINUOUS
// EFFECT's Remembered set (the cards the delivering Effect captured),
// through the SpecContext the ordinary filter grammar already carries -- the
// same direct-list reading restrictionApplies uses for Effect-delivered
// CantTarget/CantRegenerate.
func (pe *payEval) MayPlayRider(p state.PlayerID, id state.ObjID) pipRider {
	e := (*Engine)(pe)
	var r pipRider
	o := e.G.Obj(id)
	if o == nil {
		return r
	}
	ces := e.active()
	for i := range ces {
		ce := &ces[i]
		if !ce.MayPlay || !mayPlayEffectBenefits(ce, o, p) {
			continue
		}
		color, typ := ce.MayPlayIgnoreColor && !r.AnyColor, ce.MayPlayIgnoreType && !r.AnyType
		if !color && !typ {
			continue
		}
		if ce.MayPlayPlayerTurn && e.G.Active != p {
			continue
		}
		zones, all, ok := effects.ParseZones(ce.AffectedZone)
		if !ok && !all {
			continue
		}
		if !all && !slices.Contains(zones, o.Zone) {
			continue
		}
		if e.matchesSpec(ce.Affects, id, e.effectGrantSpecContext(ce)) {
			r.AnyColor = r.AnyColor || color
			r.AnyType = r.AnyType || typ
			if r.AnyColor && r.AnyType {
				return r
			}
		}
	}
	return mayPlayStaticRider(e.activeStatics, e.mayPlayGrantedBy, o, p, r)
}

// offerSacXModsGated is offerSacXMods behind its own first test
// (costAnnouncesSacX), read through the pointer so the common no-Sac<X> cost
// is refused without copying the cost and the statics into the call.
func (e *Engine) offerSacXModsGated(p state.PlayerID, id state.ObjID, ability bool, base *Cost, statics costStaticViews, scope costScope, tax, delve int32, hyp *state.Mana) (costMods, bool) {
	announced := false
	for i := range base.Sac {
		if base.Sac[i].Announced {
			announced = true
			break
		}
	}
	if !announced {
		return costMods{}, false
	}
	return e.offerSacXMods(p, id, ability, *base, statics, scope, tax, delve, hyp)
}

// offerNamedModsGated is offerNamedMods behind its own first test
// (costHasNamedCount over the composition's extra cost), read through the
// pointers for the same reason.
func (e *Engine) offerNamedModsGated(p state.PlayerID, id state.ObjID, ability bool, base *Cost, mods *costMods, statics costStaticViews, scope costScope, tax, delve int32, hyp *state.Mana) (costMods, bool) {
	named := false
	for i := range mods.Extra.Exile {
		if isNamedCountPart(mods.Extra.Exile[i]) {
			named = true
			break
		}
	}
	for i := 0; !named && i < len(mods.Extra.TapPermanent); i++ {
		named = isNamedCountPart(mods.Extra.TapPermanent[i])
	}
	if !named {
		return costMods{}, false
	}
	return e.offerNamedMods(p, id, ability, *base, *mods, statics, scope, tax, delve, hyp)
}

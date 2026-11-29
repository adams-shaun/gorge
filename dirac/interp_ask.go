package dirac

import (
	"math/bits"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// Resolution decisions of the generated-table ops: posed through the core's
// ctlResolve (resolveOptions / applyResolve hooks), one pick per item,
// AkDone-closed where the answer may stop early.

const (
	pfIfPaid   = 0x8000 // OpIfPaid / OpUnlessSwitched (else OpUnlessPaid)
	pfWard     = 0x4000 // a ward payment (counter the warded entry unless paid)
	pfNoPay    = 0x2000 // the cost can't be paid: the ask offers decline only
	pfModes    = 0x1000 // a cost inside the effect (not a trigger's own cost): ChGenPayMode
	pfEachNext = 0x0800 // an any-player ask: a later seat is still to be asked after a decline
)

// payPickBlight is pickZ while a Blight cost (CR 701.68) chooses its
// creature: a PaySac whose B carries PayBSubBlight.
const payPickBlight = 250

// --- unless / if-you-do costs ---

func (s *State) canPayGen(k *prep, p uint8, kind int, amt int, pips int16, f kop.FilterID) bool {
	return s.canPayGenMode(k, p, kind, amt, pips, f, false)
}

// canPayGenCapped is canPayGen with the planner-deferred mana sources counted
// (availWindowForCapped). A mode's unless-cost gate reads it: the payment
// window can tap a source whose mana rider the census leaves out, so the
// offer must see it too.
func (s *State) canPayGenCapped(k *prep, p uint8, kind int, amt int, pips int16, f kop.FilterID) bool {
	return s.canPayGenMode(k, p, kind, amt, pips, f, true)
}

// unlessAvail is an unless, ward or trigger cost's census for p: the window's
// units (capped: availWindowForCapped's), plus the floating restricted mana
// the payment admits. The capped census leaves out the gaps walk's relaxed
// filter units (availNoFilt): that walk counts a filter as a free unit beside
// its own {T}'s and charges its fee off the total, an over-bound, while
// canPayGenMode's filter walk (faceReachFilters) activates each filter with
// its fee paid from mana made earlier (CR 605.3b). Counted in both, Treasure
// and Sunscorched Divide ({1},{T}: Add {R}{W}) paid Lim-Dûl's Hex's {3}, and
// Island and Fetid Heath ({T}: Add {C}; {W/B},{T}: two of W/B) its {B}
// (CR 118.3: neither is payable; gorge GenericChoiceAvailable drops them).
func (s *State) unlessAvail(k *prep, p uint8, capped bool) avail {
	var av avail
	av.xd, av.xdOn = payDesc{class: pdOther}, true // an unless, ward or trigger cost is no spell's, an ability's or a cast's
	if capped {
		x := s.g.availX
		s.g.availX |= availNoFilt
		s.availWindowForCapped(k, p, &av)
		s.g.availX = x
	} else {
		s.availWindowFor(k, p, &av)
	}
	if rm := s.restrFloatAdmits(k, p, &av.xd); rm != 0 {
		// the floating restricted mana this payment admits is pool too
		// (CR 106.6: gorge's unless, ward and trigger-cost gates price
		// AvailableFor's PurposeOther view, which restores every batch a
		// non-spell payment may spend — Karn's nonartifact-spell {C}
		// pays an unless tax)
		var rn [kop.NumManaKinds]uint8
		s.rbUnits(p, rm, &rn)
		for ci, n := range rn {
			if n != 0 {
				av.addUnits(1<<uint(ci), n)
			}
		}
	}
	av.xdOn = false
	return av
}

func (s *State) canPayGenMode(k *prep, p uint8, kind int, amt int, pips int16, f kop.FilterID, capped bool) bool {
	switch kind {
	case kop.PayMana:
		if l := kop.PayManaLife(f); l != 0 && s.payLife(k, p) < l {
			return false // a trigger's own mana-and-life cost: F carries the life
		}
		c := s.numTimesCost(k, amt, pips)
		s.payManaHyb(k, f, &c) // a trigger's own hybrid cost (cost_trighybrid.go)
		s.announcedHyb(&c)
		av := s.unlessAvail(k, p, capped)
		if ok := av.affords(&c, pipMaskOf(&c), 0); ok {
			return true
		}
		// A filter ({1},{T}: Add one mana of any colour) funds the cost from
		// mana made earlier in the payment (CR 605.3b): gorge's unless window
		// lists it, so the ask must offer pay where only a filter reaches it.
		if k.gen != nil && k.gen.anyFilt && s.faceReachFilters(k, p, &av, &c, 0, NoSlot) {
			return true
		}
		// A restricted source whose spend restriction admits a non-spell
		// payment (the Powerstone's CantCastNonArtifactSpells) funds an
		// unless, ward or trigger cost too: gorge's unless window lists the
		// source (pay.UnlessRestrictionAdmitsOther, CR 106.6 -- the
		// restriction bars casting a nonartifact spell, never the tax) and
		// its payment window taps the source (payWindow), so the gate must
		// count it or the ask offers decline only where gorge offers pay.
		return k.restrSrc && s.restrSrcAffords(k, p, payDesc{class: pdOther, src: NoSlot}, &c, &av, NoSlot, 0)
	case kop.PayDiscard, kop.PayDiscardRandom:
		return int(s.pl[p].handN) >= amt
	case kop.PayDiscardHand:
		return true // gorge unlessflow: the whole hand; empty pays with nothing
	case payKindBehold:
		return s.unlessBeholdCands(k, p, f, nil) >= amt // cost_unlessbehold.go
	case kop.PaySac:
		if pips == kop.PayBSubBlight {
			return s.countPermMatch(k, p, f, s.resSrcSlot(k), false) >= 1 // a Blight: one creature, source included
		}
		return s.countSac(k, p, f, s.resSrcSlot(k)) >= amt && s.sacRidersPayable(k, p, pips) // "another": not the source; an UnlessCost$ with life and draw riders (cost_unlesssacriders.go)
	case kop.PayLife:
		return s.payLife(k, p) >= amt
	case kop.PayEnergy:
		return int(s.g.energy[SeatIx(p)]) >= amt
	case kop.PayReturn:
		return s.countReturn(k, p, f) >= amt
	case kop.PayForage:
		return s.foragePayableRes(k, p, f)
	case kop.PaySacSelf:
		sl := s.resSrcSlot(k)
		return sl != NoSlot && s.perms[sl].ctrl == p && !s.sacBlocked(k, sl)
	case payKindSacHost:
		return s.sacHostSlot(p) != NoSlot // the granting host, still the payer's (cost_sachost.go)
	case kop.PayDraw:
		// gorge UnlessCostResolved's xAmountToken (effects/unless.go): an
		// UnlessCost$ Draw<X/Spec> folds only for a POSITIVE X -- "a zero is
		// not a payment anyone could choose" -- so a zero count keeps the raw
		// token and the strict parser hard-declines (decline only). A
		// trigger's own Draw cost is priced by the window instead
		// (payAnswerGate): gorge triggeredCostDrawCounts (cumulative.go) pays
		// a resolved count, zero included (Bebop, Skull & Crossbones'
		// Draw<Count$CardCounters.ALL/You>, "you may draw 0 cards; if you do,
		// lose 0 life"). An unresolvable X never reaches here: kgen refuses a
		// DrawBy SVar it cannot lower (lower_costtokenforms.go resTokenInstr).
		return amt > 0
	case payKindMill:
		return s.unlessMillPayable(p, amt) // CR 701.17b: the library holds the count (gorge pay.MillCostPayable)
	case payKindReveal:
		return s.unlessRevealCands(k, p, f, nil) >= amt // gorge unlessComponentsPayable's "revealcost" candidates
	case payKindDamage:
		return amt > 0 // gorge: DamageYou<X> folds only for a positive X (cost_restokens.go)
	case kop.PaySubCounter:
		sl := s.resSrcSlot(k)
		return sl != NoSlot && permCtrN(s, &s.perms[sl], int(pips)) >= amt // pips carries the counter kind (CtrAll sums every kind)
	case kop.PayTapX:
		return s.countUntapped(k, p, f, s.resSrcSlot(k)) >= amt
	case payKindWaterbend:
		return s.unlessWaterbendPayable(k, p, amt) // cost_unlesswaterbend.go
	case payKindAddCounter:
		return s.addCounterTarget(k, pips) != NoSlot // cost_unlessaddcounter.go
	case kop.PayExileGrave:
		return s.countGraveExile(k, p, f) >= amt
	case payKindExileHand:
		return int(s.pl[SeatIx(p)].handN) >= amt // cost_exilefromhand.go
	case payKindMoveGrave:
		return s.countMoveGrave(k, p, f) >= amt // cost_exiledmovegrave.go
	case kop.PayManaX:
		// X = 0 pays only the cost's fixed pips: a PayManaX whose F carries
		// them (Elenda and Azor's {X}{W}{U}{B}) is unpayable at zero when the
		// pips are. No fixed pips (every other PayManaX carrier) is free.
		if f == 0 {
			return true
		}
		c := manaOf(0, int16(f))
		var av avail
		av.xd, av.xdOn = payDesc{class: pdOther}, true
		s.availWindowFor(k, p, &av)
		av.xdOn = false
		if av.affords(&c, pipMaskOf(&c), 0) {
			return true
		}
		return k.restrSrc && s.restrSrcAffords(k, p, payDesc{class: pdOther, src: NoSlot}, &c, &av, NoSlot, 0)
	case payKindEvidence:
		return s.graveTotalMV(k, p) >= amt // gorge evidenceStage: the graveyard reaches N
	case payKindTrigNewEvidence:
		return s.trigNewEvidencePayable(k, p, amt) // cost_collectevidencex.go
	case payKindTrigNew:
		return s.trigNewInGrave() != NoObj // the triggered card is still in a graveyard (trig_mayexile.go)
	}
	return false
}

func manaOf(generic int, pips int16) kop.ManaCost {
	c := kop.ManaCost{Generic: uint8(generic)}
	for i := 0; i < 5; i++ {
		c.Pips[i] = uint8(pips>>(3*i)) & 7
	}
	return c
}

// execPay starts OpUnlessPaid / OpIfPaid / OpUnlessSwitched; false = suspended.
func (s *State) execPay(k *prep, in *kop.Instr) bool {
	p, walk := s.execPayStart(k, in) // cost_anyplayerpays.go
	kind := int(in.C & 0xF)
	if kind == kop.PayManaX && in.B.N == kop.PayBSubEvidence {
		kind = payKindEvidence // a trigger's own CollectEvidence cost rides PayManaX (cost_collectevidence.go)
	}
	if kind == kop.PaySacSelf && in.B.N == kop.PayBSubSacHost {
		kind = payKindSacHost // a granted trigger's own Sac<1/OriginalHost> cost rides PaySacSelf (cost_sachost.go)
	}
	if kind == kop.PayExileGrave && in.B.N == kop.PayBSubTrigNew {
		kind = payKindTrigNew // a trigger's own ExileAnyGrave<1/Card.TriggeredNewCard> cost rides PayExileGrave (trig_mayexile.go)
	}
	kind = resTokenPayKind(kind, in.B.N)     // DamageYou<X> rides PayDraw (cost_restokens.go)
	kind = millPayKind(kind, in.B.N)         // an UnlessCost$ Mill<N> rides PayDraw (cost_unlessmill.go)
	kind = unlessRevealPayKind(kind, in.B.N) // an UnlessCost$ Reveal<N/Spec> rides PayDiscard (cost_unlessreveal.go)
	kind = unlessPayKind(kind, in)           // an UnlessCost$ Waterbend<N> or AddCounter rides PayTapX (cost_unlesswaterbend.go)
	if kind == kop.PayExileGrave && in.B.N == kop.PayBSubExileHand {
		kind = payKindExileHand // a trigger's own ExileFromHand<N/Card> cost rides PayExileGrave (cost_exilefromhand.go)
	}
	if kind == kop.PayExileGrave && in.B.N == kop.PayBSubMoveGrave {
		kind = payKindMoveGrave // a trigger's own ExiledMoveToGrave<N/Spec> cost rides PayExileGrave (cost_exiledmovegrave.go)
	}
	if kind == kop.PayExileGrave && in.B.N == kop.PayBSubTrigNewEvidence {
		kind = payKindTrigNewEvidence // a dies trigger's own triggered-card exile beside evidence (cost_collectevidencex.go)
	}
	skip := uint16(in.C >> 4)
	amt := max(s.value(k, in.A), 0) // CR 107.1b: a negative cost amount is 0 (gorge UnlessCostResolved; Mausoleum Wanderer shrunk by Torpor Dust)
	// Behemoth of Vault 0's stat (cost_targetmv.go)
	noteUnlessEnergyTargetMV(k, in, kind, amt)
	pips := in.B.N
	if kind == kop.PaySacSelf && pips == kop.PayBSubSacSelfMust && in.Op == kop.OpIfPaid && p != 255 {
		s.payMandatorySacSelf(k, p, uint8(skip)) // cost_mandatorysac.go
		return true
	}
	amt, pips = s.cumulativeAmount(k, kind, amt, pips) // a cumulative upkeep's cost times its age counters (trig_cumulativepay.go)
	if k.gen != nil && k.gen.anyNumTimes && kind == kop.PayMana {
		amt, pips = s.numTimesScale(k, amt, pips) // cast_announcetimes.go
	}
	if in.Op == kop.OpIfPaid || in.Op == kop.OpUnlessSwitched {
		skip |= pfIfPaid
	}
	if kind == kop.PayTapX && pips == kop.PayBSubTapXVar && p != 255 {
		return s.execTapXVar(k, p, skip, in.F) // tapXType<X/Spec> (cost_tapxvar.go)
	}
	if kind == kop.PayTapX && in.Op == kop.OpIfPaid && s.canPayGen(k, p, kind, amt, pips, in.F) {
		// gorge's literal tap election IS the payment (cumulative.go:1386):
		// there is no pay/decline ask when it can be paid. An unpayable one
		// keeps the decline-only ask below.
		s.g.pickF = skip
		s.g.pickZ = uint8(kind)
		s.g.pickLeft = uint8(amt)
		s.g.pickP = p
		s.res.ask, s.res.askP = raGenPayPick, p
		return false
	}
	if p == 255 {
		if walk {
			return s.execPayEach(k, in, kind, skip, amt) // cost_anyplayerpays.go
		}
		if skip&pfIfPaid != 0 {
			s.res.pc += uint8(skip)
		}
		return true
	}
	if e := &s.res.e; e.kind != seTrigger || s.res.pc != 0 && !s.afterNumTimes(k) && !s.afterCumulative(k) || in.Op != kop.OpIfPaid && !s.afterCumulative(k) {
		skip |= pfModes // only a trigger's own cost is gorge's trigger_cost pay/decline; an unless is its modes (Painful Quandary)
	}
	if kind == kop.PayMana {
		if ch := s.exileChain(k); ch != nil {
			return s.execPayChain(k, p, ch, skip, amt, pips) // cost_exilepool.go
		}
	}
	if kind == kop.PayManaX {
		switch in.B.N {
		case kop.PayBSubEvidenceX:
			return s.execTrigEvidenceX(k, p, skip, amt) // cost_collectevidencex.go
		case kop.PayBSubLifeX:
			return s.execTrigLifeX(k, p, skip, amt) // cost_paylifetrig.go
		}
		if s.execTrigX(k, p, skip, amt) {
			// No X value is payable, x = 0 included: no announcement ask. Fall
			// through to the ordinary election, whose canPayGen reads the fixed
			// pips and poses decline only (gorge's unpayable-cost arm).
		} else {
			return false
		}
	}
	if s.startPayAnnounce(k, in, p, kind, skip, amt) {
		return false
	}
	skip = s.payAnswerGate(k, in, p, kind, skip, amt, pips)
	s.poseGenPay(in, p, kind, skip, amt) // cost_anyplayerpays.go
	return false
}

// startPayAnnounce suspends on the announcement a trigger's own cost makes
// before its pay election: a Sac<X>'s count (cost_sacxtrig.go) or a hybrid
// cost's pip faces (cost_trighybrid.go). false = in announces nothing.
//
//go:noinline
func (s *State) startPayAnnounce(k *prep, in *kop.Instr, p uint8, kind int, skip uint16, amt int) bool {
	switch {
	case kind == kop.PaySac && in.B.N == kop.PayBSubSacXTrig:
		s.execTrigSacX(k, p, skip, in.F)
	case kind == kop.PayMana && skip&pfModes == 0 && s.res.e.kind == seTrigger && kop.PayManaHybN(in.F) != 0:
		s.startPayPips(p, skip, amt)
	default:
		return false
	}
	return true
}

// payAnswerGate adds pfNoPay to skip when the cost cannot be paid (the ask is
// still posed, decline only: gorge poses it), declaring the rule-gap stall a
// failed window probe's fork latched once that drop is final.
func (s *State) payAnswerGate(k *prep, in *kop.Instr, p uint8, kind int, skip uint16, amt int, pips int16) uint16 {
	stackSelfGone := kind == kop.PayExileGrave && in.B.N == kop.PayBSubStackSelf && s.objs[s.res.e.obj].zone != kop.ZoneStack
	// gorge's unresolvable DefinedCost_ChosenCard (Tariff): with no chosen
	// card the DefinedCost token passes through raw and the strict cost
	// parser rejects it, so the ask is still posed and the payer declines
	// (effects/unless.go unlessDefinedCost). The kernel's UnlessPaid A
	// ExMVOf(RefChosen) reads 0 over an empty chosen set, which would price
	// a free pay.
	unpricedChosen := in.Op == kop.OpUnlessPaid && kind == kop.PayMana && s.g.nchosen == 0 &&
		in.A.K == kop.VExpr && int(in.A.N) < len(k.t.Exprs) &&
		k.t.Exprs[in.A.N].Kind == kop.ExMVOf && k.t.Exprs[in.A.N].Ref == kop.RefChosen
	noPay := stackSelfGone || unpricedChosen
	var stall uint8
	if !noPay {
		ok := s.canPayGenFor(k, p, kind, skip, amt, pips, in.F)
		if !ok && kind == kop.PayDraw && skip&pfModes == 0 {
			// A trigger's own Draw cost is the window's pay/decline ask
			// (pfModes unset), not an unless's: gorge's window prices the
			// count itself (cumulative.go triggeredCostDrawCounts) and offers
			// pay for a RESOLVED count, zero included -- "you may draw 0
			// cards; if you do, lose 0 life" (Bebop, Skull & Crossbones'
			// Draw<Count$CardCounters.ALL/You>). An unresolvable X is a kgen
			// refusal (lower_costtokenforms.go resTokenInstr), so an amt here
			// is always resolved; an UnlessCost$ Draw<X> stays raw at zero
			// (gorge effects.UnlessCostResolved xAmountToken) and hard-declines.
			ok = true
		}
		if !ok {
			ok, stall = s.windowPays(k, p, kind, skip, amt, pips)
		}
		if !ok {
			ok = s.trigCostPotentialPays(k, p, kind, skip, amt, pips, in.F)
		}
		noPay = !ok
	}
	if !noPay {
		if stall != 0 {
			// a found plan's spill is a capacity stall, declared rather than
			// dropped
			s.capFull(stall)
		}
		return skip
	}
	if !stackSelfGone && stall != 0 {
		// the drop is final (decline only) and a failed window probe's fork
		// latched a rule gap the kernel stalls by name: declare it, not a
		// silent unpayable cost (tapXScript's shape)
		s.capFull(stall)
	}
	return skip | pfNoPay
}

// trigCostPotentialPays mirrors gorge's trigger-cost offer gate. gorge asks
// whether the payer's potential mana can reach the cost (rules respay.go
// resPayNeedsMana, potential.go potentialManaFor), an over-bound: a dual counts
// once in each colour and AnyDifferent one in each of WUBRG. So a trigger's own mana
// cost can be offered when the sources cannot fund it: the payer elects pay, fails
// the charge (CR 118.3) and declines. Only that ask gets the over-bound: an unless
// cost, a ward, a cost inside an effect or a trigger body's own cost keeps the
// exact gate (skip&pfModes).
//
//go:noinline
func (s *State) trigCostPotentialPays(k *prep, p uint8, kind int, skip uint16, amt int, pips int16, life kop.FilterID) bool {
	if kind != kop.PayMana || skip&pfModes != 0 || s.res.e.kind != seTrigger {
		return false
	}
	if l := kop.PayManaLife(life); l != 0 && s.payLife(k, SeatIx(p)) < l {
		return false
	}
	c := s.numTimesCost(k, amt, pips)
	s.payManaHyb(k, life, &c) // cost_trighybrid.go
	s.announcedHyb(&c)
	return s.trigCostPotentialPaysCost(k, p, &c)
}

// trigCostPotentialPaysX is trigCostPotentialPays over a trigger's own
// announced {X} with an XColor$ (Leyline Tyrant): the cost is x pips of one
// colour, which the pips argument of the generic form cannot carry. The
// caller has already built the coloured cost (trigXCostAt).
//
//go:noinline
func (s *State) trigCostPotentialPaysX(k *prep, p uint8, skip uint16, c *kop.ManaCost) bool {
	if skip&pfModes != 0 || s.res.e.kind != seTrigger {
		return false
	}
	return s.trigCostPotentialPaysCost(k, p, c)
}

// trigCostPotentialPaysCost is the over-bound both forms share: the payer's
// potential mana (gorge's potentialManaFor) priced against c.
func (s *State) trigCostPotentialPaysCost(k *prep, p uint8, c *kop.ManaCost) bool {
	if s.caPotentialOpen(k, p) {
		return true // Sage of the Maze: gorge's potential walk prices a Combo Any production unbounded in every colour (mana_comboany.go)
	}
	other := payDesc{class: pdOther, subBound: true}
	sacAny := s.tapXSacAnyLive(k, p) // Ashnod's Altar: gorge's potential walk counts its fixed production once
	// the sources flag is gorge's whole gate (rules respay.go resPayNeedsMana:
	// untappedManaSourceFor && windowSourceYields), not only a precondition of
	// the dynamic fold: a source whose ability is admitted while it makes
	// nothing now (a zero-amount dynamic source, an each-colour gap with no
	// count) is no source, and the potential fold's unbounded claim must not
	// ride it (mana_dyntrigcost.go anyLiveSource).
	if !s.anyDifferentOpen(k, p) && !sacAny && !s.anyLiveSource(k, p, &other) {
		return false
	}
	if s.potentialDynOpen(k, p, c, &other) {
		return true // a dynamic-amount source's potentialUnbounded fold (mana_dyntrigcost.go)
	}
	var av avail
	s.availPotentialFor(k, p, &av, &other, false)
	s.availSacAny(k, p, &av, &other)
	return av.affords(c, pipMaskOf(c), 0)
}

// anyManaSource reports whether p has an untapped source to fund payment d with:
// a tap source, the untapped sacrifice-only arm, a gap source with its cost payable,
// a deferred source, or a restricted mana ability d may spend (gorge
// untappedManaSourceFor: a source whose every ability's RestrictValid$ refuses d
// adds nothing to it, CR 106.6).
//
//go:noinline
func (s *State) anyManaSource(k *prep, p uint8, d *payDesc) bool {
	if k.gen == nil {
		return false
	}
	// a deferred source (Pyromancer's Goggles, mana_deferred.go) has no census
	// ability, yet its plain {R} is untapped mana gorge's untappedManaSourceFor
	// counts (CR 106.6: the when-spent rider restricts nothing)
	if s.scriptDeferred(k, p).any() {
		return true
	}
	for m := s.ctrlM[SeatIx(p)]; m.any(); m = m.rest() {
		sl := m.first()
		pc := s.manaPCGen(k, sl)
		if s.canTapForManaPC(k, sl, pc) || s.sacOnlyLive(k) && s.canSacOnlyForMana(k, sl, pc) {
			return true
		}
		if s.storeSourceCounts(k, p, sl) {
			return true // a storage battery holding counters (mana_storesource.go)
		}
		if s.riderPotential(k, p, sl) {
			return true // a bounded rider source: gorge's untappedManaSourceFor counts its activation (CR 605.3b)
		}
		if s.identityPotentialSource(k, p, sl, d) {
			return true // a ColorIdentity rider/non-{T} source: gorge's payment-bound fold prices it (CR 903.4)
		}
		// a tap-another-permanent or counter-cost source: gorge's walk counts it too
		// (a commander-identity source whose controller has no commander yields
		// nothing, CR 903.4f: its view is the no-ability one, gorge
		// manaAbilityYieldsNothing)
		if c := s.cardAt(sl); k.cards[c].manaAb >= 0 && !(pc.manaAb < 0 && k.t.Cards[c].Abilities[k.cards[c].manaAb].ManaIdentity) {
			// a Lion's Eye Diamond's ability is instant-speed only: gorge's untappedManaSourceFor
			// skips it (pay.InstantSpeedOnly, CR 605.4), so it is no source for a trigger's cost
			if j := int(k.cards[c].manaAb); !kop.DiscardHandManaAb(&k.t.Cards[c].Abilities[j]) && s.potentialAdmits(k, p, sl, j, &k.t.Cards[c].Abilities[j], nil) {
				return true
			}
		}
		// a later tap-another ability beside a plain {T} first one (Relic of Legends'
		// "tap an untapped legendary creature": Add one mana of any color) is a source
		// while its own {T} is spent: gorge's untappedManaSourceFor lists the ability
		// whenever its permanent to tap is there (CR 605.3a)
		if c := s.cardAt(sl); k.tapXSecond(c) && s.potentialAdmits(k, p, sl, int(k.tapXAb[c]), &k.t.Cards[c].Abilities[k.tapXAb[c]], nil) {
			return true
		}
		// an each-colour source (Bloom Tender) is a census gap with no manaAb,
		// yet gorge's walk counts it, and reads its production as open
		if c := s.cardAt(sl); k.gen.eachCol(c) >= 0 && s.potentialAdmits(k, p, sl, int(k.gen.eachCol(c)), &k.t.Cards[c].Abilities[k.gen.eachCol(c)], nil) {
			return true
		}
		// a counter-cost gap source whose mana ability is no card-level manaAb
		// (a storage battery, Sand Silos: its cost announces X, so gorge's walk
		// prices the activation payable at any counter count) is a source for a
		// trigger's own cost. A storage battery yields only while it holds a
		// counter: gorge's windowSourceYields reads its announced X production as
		// yielding only then (manaAbilityYieldsNothing), so with none it is no
		// source.
		if c := s.cardAt(sl); k.ctrAbOf(c) != nil {
			ab := k.ctrAbOf(c)
			if kop.StoreManaAb(ab) {
				if s.perms[sl].ctrN(s, int(ab.Cost.Ctr)) > 0 && s.potentialAdmits(k, p, sl, int(k.ctrAb[c]), ab, nil) {
					return true
				}
			} else if k.cards[c].manaAb < 0 && s.potentialAdmits(k, p, sl, int(k.ctrAb[c]), ab, nil) {
				return true
			}
		}
		// gorge untappedManaSourceFor: an available mana ability counts when its
		// RestrictValid$ admits this payment, so a source whose only ability is
		// restricted to something else (Queen's Diamond's commander-only mana)
		// is no source for a trigger's cost, while Hydraulic Helper's still is.
		cd := &k.t.Cards[s.cardAt(sl)]
		for j := range cd.Abilities {
			if ab := &cd.Abilities[j]; j < 16 && ab.Kind == kop.AbMana && ab.AFlags&kop.AfLatent == 0 && ab.ManaRestrict != 0 && s.restrSrcAdmits(k, p, sl, ab, d) && s.potentialAdmits(k, p, sl, j, ab, nil) {
				return true
			}
		}
	}
	return false
}

// openManaRefused reports whether sl's mana production is a granted ability
// or a printed first ability whose RestrictValid$ refuses the trigger's own
// payment (pay.PurposeOther). It reads the same view manaPCGen returned for
// the source: the granted ability when it is the source's only usable one,
// else the card's first mana ability.
//
//go:noinline
func (s *State) openManaRefused(k *prep, p uint8, sl Slot, d *payDesc) bool {
	if k.gen != nil && len(k.gen.grantPC) > 0 {
		if gi := s.grantIdx(k, sl); gi >= 0 && !s.ownManaUsable(k, sl) {
			if k.gen.grantRestr[gi] == 0 {
				return false
			}
			// a later grant the payment may spend keeps the source (CR 106.6:
			// gorge's window lists it, untappedManaSourceFor)
			var gis [maxGrants]int16
			return s.grantsAdmitted(k, sl, &gis, s.grantIdxs(k, sl, &gis), d) == 0
		}
	}
	if k.gen != nil && k.gen.landSet && s.landSetLost(k, sl) {
		// CR 305.7: a land a type setter made basic lost its printed mana
		// ability, its restriction with it (Blood Moon on Ancient Ziggurat
		// leaves the Mountain's unrestricted {R}); the view is the intrinsic one
		return false
	}
	cd := &k.t.Cards[s.cardAt(sl)]
	j := firstManaAb(cd)
	return j >= 0 && cd.Abilities[j].ManaRestrict != 0 &&
		!s.restrSrcAdmits(k, p, sl, &cd.Abilities[j], d)
}

func (s *State) payerOf(k *prep, r kop.Ref) uint8 {
	if r == kop.RefEach {
		if o := s.res.eachObj; o != NoObj {
			return s.eachCtrl(o) // an OpRepeatEach card loop: the bound card's controller (act_repeatremembered.go)
		}
		return s.g.eachPl
	}
	return s.playerRef(k, r)
}

// --- the resolution decision options ---

func (s *State) resolveOptionsGen(k *prep, d *Decision) bool {
	r := &s.res
	d.Player = r.askP
	d.Kind = DkChoose
	switch r.ask {
	case raGenBranch:
		d.Sub = ChGenBranch
		for i := 0; i < int(r.left); i++ {
			if s.branchPayable(k, uint8(i), r.askP) {
				d.add(MakeAction(AkChoose, 0, 0, uint8(i)))
			}
		}
	case raChooseNumber:
		d.Sub = ChGenNumber
		lo, hi, ok := s.chooseNumberMidBounds(k, &s.prog(k)[r.pc])
		if !ok {
			s.capFull(StallChooseNumber) // a declared capacity limit, never a truncated ask
			break
		}
		for n := lo; n <= hi; n++ {
			d.add(MakeAction(AkChoose, 0, 0, uint8(n)))
		}
	case raChooseType:
		d.Sub = ChGenType
		if c := s.prog(k)[r.pc].C; c != 0 {
			chooseCardTypeOptions(d, kop.TypeMask(c))
			break
		}
		if isBasicLandChoose(&s.prog(k)[r.pc]) {
			chooseBasicLandOptions(d) // act_choosebasicland.go
			break
		}
		if s.midTypeOptions(k, &s.prog(k)[r.pc], d) { // ValidTypes$ (act_choosetype.go)
			break
		}
		for v := range k.t.TypeVocab {
			d.add(MakeAction(AkChoose, 0, TCode(v>>8), uint8(v)))
		}

	case raGenPayPip:
		s.payPipOptions(k, d) // cost_trighybrid.go
	case raGenPay:
		d.Sub = ChGenPay
		if s.g.pickF&pfWard != 0 {
			d.Sub = ChWardPay
		} else if s.g.pickF&pfModes != 0 {
			d.Sub = ChGenPayMode
		}
		d.add(MakeAction(AkChoose, 0, 0, 0))
		if s.g.pickF&pfNoPay == 0 {
			d.add(MakeAction(AkChoose, 0, 0, 1))
		}
	case raGenPayPick, raGenSac:
		d.Sub = ChGenPayPick
		if r.ask == raGenSac {
			d.Sub = ChSacrifice
		}
		p := s.g.pickP
		if s.g.pickZ == payPickBlight {
			f := s.genPickFilter(k)
			src := s.resSrcSlot(k)
			for m := s.ctrlM[p]; m.any(); m = m.rest() {
				sl := m.first()
				if s.matchPermGen(k, f, sl, p, src, layerFull) {
					d.add(MakeAction(AkChoose, TCode(s.perms[sl].obj), 0, 0))
				}
			}
			break
		}
		if s.g.pickZ == kop.PaySubCounter {
			d.Sub = ChCostSubCtr
			sl := s.resSrcSlot(k)
			if sl != NoSlot {
				pp := &s.perms[sl]
				var held ctrHeld
				for _, c := range held[:pp.heldKinds(s, &held)] {
					if kop.IsCounterKind(int(c)) {
						d.add(MakeAction(AkChoose, TCode(pp.obj), 0, ctrMode(c)))
					}
				}
			}
			break
		}
		if s.g.pickZ == payKindWaterbend {
			s.unlessWaterbendOptions(k, d) // cost_unlesswaterbend.go
			break
		}
		if s.g.pickZ == kop.PayExileGrave {
			s.graveExileOptions(k, d, p)
			break
		}
		if s.g.pickZ == payKindExileHand {
			s.handExileOptions(d, p) // cost_exilefromhand.go
			break
		}
		if s.g.pickZ == payKindMoveGrave {
			s.moveGraveOptions(k, d, p) // cost_exiledmovegrave.go
			break
		}
		if z := s.g.pickZ; z == payKindBehold || z == payKindReveal {
			s.unlessRevealOptions(k, d, p) // cost_unlessreveal.go: a Behold rides the same dispatch (cost_unlessbehold.go)
			break
		}
		if s.g.pickZ == kop.PayDiscard {
			d.Sub = ChCostDiscard
			if s.echoActionPick(k) {
				d.Sub = ChEchoActionPick
			}
			pl := &s.pl[p]
			for i := 0; i < int(pl.handN); i++ {
				d.add(MakeAction(AkChoose, TCode(pl.hand[i]), 0, 0))
			}
			break
		}
		f := s.genPickFilter(k)
		src := NoSlot
		if r.ask == raGenPayPick {
			src = s.resSrcSlot(k)
			if s.g.pickZ == kop.PayReturn {
				d.Sub = ChGenPayReturn
			} else if s.g.pickZ == kop.PayTapX {
				d.Sub = ChGenPayTap
			}
		}
		sac := r.ask == raGenSac || s.g.pickZ == kop.PaySac
		if s.echoActionPick(k) {
			d.Sub = ChEchoActionPick
		}
		for m := s.ctrlM[p].andNot(s.g.sacM); m.any(); m = m.rest() {
			sl := m.first()
			if s.matchPermGen(k, f, sl, p, src, layerFull) && !(sac && s.sacBlocked(k, sl)) {
				d.add(MakeAction(AkChoose, TCode(s.perms[sl].obj), 0, 0))
			}
		}
		s.tapXVarDone(k, d) // closes a tapXType<X/Spec> pick (cost_tapxvar.go)
	case raGenDigArrange:
		d.Sub = ChArrange
		for i := 0; i < int(s.g.nlook); i++ {
			if s.g.lookSel&(1<<i) == 0 {
				d.add(MakeAction(AkChoose, TCode(s.resArm().look[i]), 0, 0))
			}
		}
	case raGenResTarget:
		in := &s.prog(k)[r.pc]
		t := tspecE(k, &r.e, int(in.C))
		var buf [MaxOptions]TCode
		n := s.targetCands(k, t, r.e.ctrl, s.resSrcSlot(k), r.e.obj, &buf)
		// gorge's mid-resolution target ask: a KChoose over the cards
		// ("card"), closed by done for an up-to slot
		d.Sub = ChGenResTarget
		for i := 0; i < n; i++ {
			d.add(MakeAction(AkChoose, buf[i], 0, 0))
		}
		if t.UpTo {
			d.add(MakeAction(AkDone, 0, 0, 0))
		}
	case raGenDivide:
		d.Sub = ChGenDivide
		var codes [maxXTgt + 1]TCode
		in := &s.prog(k)[r.pc]
		m := s.divTargets(k, &r.e, uint8(tgtSlotOf(in.Obj)), &codes)
		for i := 0; i < m; i++ {
			d.add(MakeAction(AkChoose, codes[i], 0, 0))
		}
	case raGenForage:
		s.forageResOptions(k, d)
	case raGenLookAck:
		d.Sub = ChGenLookAck
		d.add(MakeAction(AkChoose, 0, 0, 0))
	case raGenTopBottom:
		d.Sub = ChGenTopBottom
		d.add(MakeAction(AkChoose, 0, 0, 0))
		d.add(MakeAction(AkChoose, 0, 0, 1))
	case raGenSearch:
		// gorge's kinds: a library search, a hand move, else a hidden pick
		switch s.searchZone(k) {
		case kop.ZoneLibrary, kop.ZoneSideboard:
			d.Sub = ChGenSearch // a sideboard search is effSearchLibrary too (zone_sideboardsearch.go)
		case kop.ZoneHand:
			d.Sub = ChGenHandMove
			if s.g.pickF&kop.SrReveal != 0 {
				d.Sub = ChGenReveal
			} else if s.imprintMoxPick(k) {
				d.Sub = ChGenImprint // mana_imprint.go
			}
		default:
			d.Sub = ChGenHiddenPick
			if s.handGraveOp(k) {
				d.Sub = ChGenSearch // gorge effSearchLibrary over Hand,Graveyard (zone_handgravepick.go)
			}
		}
		if s.altOriginOp(k) {
			d.Sub = ChGenSearch // an OriginAlternative$ search is effSearchLibrary whichever zones were elected
		}
		s.searchCands(k, d)
		eachMin := s.g.pickF&kop.SrEachMin != 0 && s.g.nlook > 0
		if s.g.pickF&kop.SrMandatory == 0 && s.exactlyMayStop(&s.prog(k)[r.pc]) || eachMin || d.N == 0 {
			d.add(MakeAction(AkDone, 0, 0, 0))
		}
	case raGenDig:
		d.Sub = ChGenDig
		f := s.prog(k)[r.pc].F
		for i := 0; i < int(s.g.nlook); i++ {
			o := s.resArm().look[i]
			if s.g.lookSel&(1<<i) == 0 && s.digPickable(k, f, o, r.e.ctrl) {
				d.add(MakeAction(AkChoose, TCode(o), 0, 0))
			}
		}
		if d.N == 0 || s.digMayStop(k) {
			d.add(MakeAction(AkDone, 0, 0, 0))
		}
	case raGenDigAllOpt:
		// the ChangeNum$ All election: yes first, then no (gorge effDig's
		// allOrNothing options, "yes"/"no").
		d.Sub = ChGenDigOpt
		d.add(MakeAction(AkChoose, 0, 0, 1))
		d.add(MakeAction(AkChoose, 0, 0, 0))
	case raGenPileSplit:
		d.Sub = ChGenPileSplit
		for i := 0; i < int(s.g.nrem); i++ {
			if s.g.lookSel&(1<<i) == 0 {
				d.add(MakeAction(AkChoose, TCode(s.g.rem[i]), 0, 0))
			}
		}
		d.add(MakeAction(AkDone, 0, 0, 0))
	case raGenPileChoose:
		d.Sub = ChGenPileChoose
		d.add(MakeAction(AkChoose, 0, 0, 0))
		d.add(MakeAction(AkChoose, 0, 0, 1))
	case raGenChooseEach:
		d.Sub = ChGenChooseEach
		// in object order, as gorge's cardChoices walks g.Objs (pair 2433)
		t := chooseEachTypes[s.g.pickZ]
		var buf [MaxPerm]Obj
		n := 0
		nonLand := s.prog(k)[r.pc].C&kop.ChooseEachNonLand != 0
		for m := s.ctrlM[s.g.pickP]; m.any(); m = m.rest() {
			sl := m.first()
			if s.chooseEachHas(k, sl, t, nonLand) {
				o := s.perms[sl].obj
				j := n
				for ; j > 0 && buf[j-1] > o; j-- {
					buf[j] = buf[j-1]
				}
				buf[j] = o
				n++
			}
		}
		for _, o := range buf[:n] {
			d.add(MakeAction(AkChoose, TCode(o), 0, s.g.pickZ))
		}
	case raGenCastFree:
		d.Sub = ChGenCastFree
		for i := 0; i < int(s.g.nfree); i++ {
			if s.freeRepeated(i) {
				continue // an AllowRepeats$ card is offered once, at its first place left (cast_freerepeat.go)
			}
			d.add(MakeAction(AkChoose, TCode(s.g.free[i]), 0, 0))
		}
		s.castFreeDoneOption(k, d)
	case raGenChooseCard:
		s.chooseCardOptions(k, r.pc, r.askP, d)
	case raGenTokChoice, raGenRetChoice:
		if s.g.pre.kind == akEntryOrder {
			d.Sub = ChGenReplOrder // a returning clone's order ask (copy_returnorder.go)
			s.cloneEntryOrderOptions(k, d)
			break
		}
		s.askOptions(k, d, s.g.pre.kind)
	case raGenEnterAsk:
		s.askOptions(k, d, s.g.ask[0].kind)
	case raGenEntryOrder:
		s.entryOrderOptions(k, d)
	case raGenReplOrder, raGenCtrOrder:
		s.orderOptions(d) // a parked GainLife op's ask is repl_lifeask.go's
	case raGenUncOrder:
		s.uncOrderOptions(d) // repl_uncounterable.go
	case raGenTokCopy:
		s.tokCopyOptions(d) // repl_tokcopy.go
	case raGenCopyTarget, raGenCopyTargets:
		s.copyTargetOptions(k, d, int(r.left))
	case raGenEnchant:
		d.Sub = ChGenEnchant
		var buf [MaxOptions]TCode
		n := s.enchantCands(k, s.enchantingCard(k), r.askP, &buf)
		for i := 0; i < n; i++ {
			d.add(MakeAction(AkChoose, buf[i], 0, 0))
		}
	case raGenCmdZone:
		s.cmdZoneOptions(d) // zone_cmdzone.go
	case raRecruitDiscard:
		s.recruitOptions(k, d) // act_recruit.go
	default:
		if !s.askOptionsChain(k, d) {
			panic("kernel: bad resolution ask")
		}
	}
	return true
}

// enchantingCard is the card of the Aura the pending enchant ask is for:
// the returning card (OpReturnEx) or the pending token copy.
func (s *State) enchantingCard(k *prep) CardID { return s.objs[s.enchantingObj(k)].card }

// enchantingObj is the Aura an enchant ask is about: during a parked
// many-object return walk the current object (the walk's rem[retAt-1],
// returnRemembered's returnAura answer arm), else the instruction's object.
func (s *State) enchantingObj(k *prep) Obj {
	if in := &s.prog(k)[s.res.pc]; in.Op == kop.OpReturnEx || in.Op == kop.OpReturn {
		return s.returningObj(in)
	} else if in.Op == kop.OpChooseMove || in.Op == kop.OpSearchEx {
		return s.resArm().look[0] // the move's parked Aura (handAuraEnter)
	}
	return s.res.lastTok
}

// enchantReturnObj is the Aura a pending enchant ask of a return (OpReturn,
// OpReturnEx) is about; NoObj for any other enchant ask. A parked
// many-object return walk names the walk's current object, which the
// instruction's ref no longer resolves to.
func (s *State) enchantReturnObj(k *prep) Obj {
	if !s.res.active {
		return NoObj
	}
	if in := &s.prog(k)[s.res.pc]; in.Op == kop.OpReturnEx || in.Op == kop.OpReturn {
		return s.returningObj(in)
	}
	return NoObj
}

// echoActionPick: the pending pick pays an echo action cost (Deepcavern Imp's
// discard, Skizzik Surger's land sacrifice). gorge's echoActionAsk poses one
// choose-exactly-N kind (ChEchoActionPick) for cards and lands alike, not the
// generic cost-discard pick.
func (s *State) echoActionPick(k *prep) bool {
	return (s.g.pickZ == kop.PayDiscard || s.g.pickZ == kop.PaySac) && s.afterCumulative(k)
}

// autoPayPick pays the pending pick at once when its candidates are
// exactly the number owed (in battlefield order); false leaves it asked.
func (s *State) autoPayPick(k *prep) bool {
	if s.echoActionPick(k) {
		// gorge's echoActionAsk poses the object choice even when exactly the
		// owed N candidates exist (echoActionAsk never elides it); the generic
		// trigger-cost pick elides that decision.
		return false
	}
	var d Decision
	s.resolveOptionsGen(k, &d)
	if s.g.pickZ == payPickBlight {
		if d.N != 1 {
			return false
		}
		s.blightSlot(s.objs[Obj(d.Options[0].Source())].slot, s.value(k, s.prog(k)[s.res.pc].A), ctrPutCost)
		s.g.pickLeft = 0
		return true
	}
	if int(d.N) != int(s.g.pickLeft) {
		return false
	}
	if s.g.pickZ == payKindBehold {
		s.g.pickLeft = 0 // exactly the candidates owed: beholding moves nothing
		return true
	}
	if s.g.pickZ == payKindReveal {
		s.g.pickLeft = 0 // exactly the candidates owed: gorge records them unasked (pay/unlessflow.go AdvanceUnless); nothing moves
		return true
	}
	s.payRidersLife(k) // life before the sacrifices (cost_unlesssacriders.go)
	objs := d.Options[:d.N]
	for i := 1; i < len(objs); i++ { // battlefield (entry) order
		for j := i; j > 0; j-- {
			a, b := s.objs[objs[j-1].Source()], s.objs[objs[j].Source()]
			if a.zone != kop.ZoneBattlefield || b.zone != kop.ZoneBattlefield || s.perms[a.slot].ts <= s.perms[b.slot].ts {
				break
			}
			objs[j-1], objs[j] = objs[j], objs[j-1]
		}
	}
	if k.gen.anyBatch && s.g.pickZ != kop.PayDiscard && s.g.pickZ != kop.PayReturn && s.g.pickZ != kop.PayExileGrave && s.g.pickZ != payKindExileHand && s.g.pickZ != payKindMoveGrave {
		defer s.batchClose(s.sacBatchOpen()) // gorge emitSacrifices (unlessflow): one sacrifice batch
	}
	if len(objs) > 0 && s.g.pickZ != kop.PayExileGrave && s.g.pickZ != payKindExileHand && s.g.pickZ != payKindMoveGrave && s.g.pickZ != kop.PayDiscard && s.g.pickZ != kop.PayReturn {
		s.snapTrigSacrificed(k, s.objs[Obj(objs[0].Source())].slot) // trig_sacrificedlki.go
	}
	moved := uint8(0)
	for _, a := range objs {
		o := Obj(a.Source())
		if s.g.pickZ == kop.PayExileGrave || s.g.pickZ == payKindExileHand {
			s.exileFromGrave(o)
		} else if s.g.pickZ == payKindMoveGrave {
			s.moveGraveCost(k, o) // cost_exiledmovegrave.go
		} else if s.g.pickZ == kop.PayDiscard {
			s.discardUnlessPay(k, o)
		} else if s.g.pickZ == kop.PayReturn {
			s.leave(k, s.objs[o].slot, kop.ZoneHand, false)
			if s.res.ask == raGenCmdZone {
				// The return parked its commander (CR 903.9b): stop the walk
				// with the picks already moved counted, and let the answer
				// resume it with the resolving entry still on the stack
				// (cost_return.go).
				s.res.flags |= rfPayPark
				s.g.pickLeft -= moved
				return true
			}
			moved++
		} else {
			s.fireSac(k, s.objs[o].slot)
			s.leaveParked(k, s.objs[o].slot)
		}
	}
	s.g.pickLeft = 0
	return true
}

// genPickFilter is the permanent filter of the pick in progress.
func (s *State) genPickFilter(k *prep) kop.FilterID {
	return s.prog(k)[s.res.pc].F
}

var chooseEachTypes = [...]kop.TypeMask{kop.TArtifact, kop.TBattle, kop.TCreature, kop.TEnchantment, kop.TLand, kop.TPlaneswalker}

// continueRes resumes the program after an answered ask, skipping n
// instructions past the current one.
func (s *State) continueRes(k *prep, n uint8) {
	s.res.ask = raNone
	if len(s.cold.parked) != 0 && s.parkedWaiting() {
		s.res.pc += n // the answer to the parked move continues the program
		s.ctl = ctlExileOrder
		return
	}
	if n == 0 && s.g.nask != 0 && s.midResAsk(k) {
		return // the answer continues the program (raGenEnterAsk)
	}
	if n == 0 && s.g.retAt != 0 && s.returnRemembered(k, &s.prog(k)[s.res.pc]) {
		return
	}
	if n == 0 && k.gen != nil && s.parkReturnAsk() {
		return // the answer made a departure frame park a return: ask it before the program goes on (zone_untilleavesbatch.go)
	}
	if int(s.res.pc) < len(s.prog(k)) {
		s.clearCopyDefender(&s.prog(k)[s.res.pc])
	}
	s.res.pc += n + 1
	s.loopBack(k)
	s.runProg(k)
}

// answerReturnAuraChoice applies the answer to a resolution return's parked
// Aura record ask (returnChoicePark), false when the ask is not one: val
// still holds the enchant answer's host + 1; the assignment replaces it with
// the choice the enters program reads on the re-run (runReplProgAs, state 2),
// and the Aura enters attached to that host (CR 614.12,
// engine/rules/replacement_etb.go).
func (s *State) answerReturnAuraChoice(k *prep, r *resCtx, a Action) bool {
	if s.g.pre.state != preReturnAura {
		return false
	}
	o := s.g.pre.obj
	host := Slot(s.g.pre.val - 1)
	r.ask = raNone
	s.g.pre.val = objWord(a.Mode())
	if s.g.pre.kind == akType {
		s.g.pre.val = objWord(s.typeVocabCode(k, int(a.Target())<<8|int(a.Mode())))
	}
	s.g.pre.state = 2
	s.returnAura(k, o, host)
	s.g.pre = preAsk{}
	if s.eachReturnResume(k) {
		return true // the multi-target return's remaining targets (zone_eachreturnask.go)
	}
	s.continueRes(k, 0)
	return true
}

func (s *State) applyResolveGen(k *prep, a Action) {
	r := &s.res
	switch r.ask {
	case raGenBranch:
		s.g.branch = a.Mode()
		s.continueRes(k, 0)
	case raGenPayPip:
		s.applyPayPip(k, a) // cost_trighybrid.go
	case raGenPay:
		if a.Mode() == 0 {
			s.payDone(k, false)
			return
		}
		switch s.g.pickZ {
		case kop.PayMana:
			if ch := s.exileChain(k); ch != nil {
				s.startChainExile(k, ch) // a mana-and-exile cost (cost_exilepool.go)
				return
			}
			c := s.resPayCost(k) // cost_trighybrid.go
			if s.g.pickF&(pfWard|pfModes) != 0 {
				paused, short := s.payWindowAsk(k, s.g.pickP, &c, winPay) // gorge's ward / unless mana window
				if paused {
					return // a tap-another source's pick (mana_windowtapx.go)
				}
				if short {
					s.payDone(k, false) // the colours taken left it unpaid
					return
				}
			} else if paid := s.payReplanned(k, s.g.pickP, &c); s.manaAskWaiting() {
				return // a sacrificed source's order ask or a planned tap's reflected pick (payManaResume)
			} else if !paid {
				// a trigger cost gorge offered on its potential bound but the
				// sources cannot fund: the manual window's taps and floated
				// mana stay, the charge fails and the flow declines
				if s.res.ask == raGenWinTap {
					return // a tap-another source's pick (mana_windowtapx.go)
				}
				s.payDone(k, false)
				return
			}
		case kop.PayEvidence:
			s.startWardEvidence(k) // kw_wardcost.go
			return
		case payKindWaterbend:
			s.startUnlessWaterbend(k) // cost_unlesswaterbend.go
			return
		case payKindEvidence:
			s.startCostEvidence(k) // a trigger's own cost (cost_collectevidence.go)
			return
		case payKindTrigNewEvidence:
			s.startTrigNewEvidence(k) // cost_collectevidencex.go
			return
		case payKindTrigNew:
			s.exileTrigNew() // the triggered card, unasked (trig_mayexile.go)
		case kop.PayLife:
			s.payPickLife(k) // cost_picklife.go: settles paid or declines (CR 119.4)
			return
		case kop.PayEnergy:
			s.payEnergyN(s.g.pickP, s.g.pickLeft)
		case kop.PayForage:
			s.forageRes(k)
			return
		case kop.PaySacSelf:
			s.paySacSelf(k)
		case payKindSacHost:
			s.paySacHost(k)
		case kop.PayDraw, payKindMill:
			s.payDrawOrMill(k) // cost_unlessmill.go: a draw, or the unless-mill that rides PayDraw
		case payKindDamage, payKindPoison:
			s.payResToken(k) // cost_restokens.go
		case payKindAddCounter:
			s.payAddCounter(k, &s.prog(k)[r.pc]) // cost_unlessaddcounter.go
			return
		case kop.PaySubCounter:
			// B: drain the resolving source's own counters (gorge
			// unless_cost.go:47 / trigger_cost_subcounter.go:91).
			sl := s.resSrcSlot(k)
			kind := int(s.prog(k)[r.pc].B.N)
			if sl == NoSlot {
				s.payDone(k, false)
				return
			}
			if kind == int(kop.CtrAll) {
				s.paySubCounterAny(k, sl)
				return
			}
			if s.perms[sl].ctrN(s, kind) < int(s.g.pickLeft) {
				s.payDone(k, false)
				return
			}
			pp := &s.perms[sl]
			s.touchSl(sl)
			pp.seeCtr(s)
			if debugEntersTappedMutate != 3 { // TestSourceCounterCostsMutation: the drain
				s.subCtrFire(k, sl, kind, int(s.g.pickLeft)) // trig_counterremoved.go
			}
		case kop.PayTapX:
			// C: the tap election (one pick per answer); an
			// UnlessCost$ one is recorded unasked with exactly N candidates
			r.ask = raGenPayPick
			if s.g.pickF&pfModes == 0 || !s.unlessTapAuto(k) { // cost_unlesstapward.go
				return
			}
		case kop.PayDiscardRandom:
			s.payDiscardRandom(k, s.g.pickP, int(s.g.pickLeft))
		case kop.PayDiscardHand:
			s.payDiscardHand(k, s.g.pickP)
		case kop.PayDiscard:
			if s.g.pickF&pfWard != 0 {
				s.startWardDiscard(k) // kw_wardcost.go
				return
			}
			fallthrough
		default:
			if s.g.pickLeft > 0 {
				r.ask = raGenPayPick
				if s.autoPayPick(k) {
					// exactly the needed cards: gorge picks them (cumulative.go advanceTriggeredMandatory, pay/unlessflow.go AdvanceUnless);
					// a card one of them held in exile until it left is asked now, as after the last answered pick (CR 610.3d)
					if s.res.flags&rfPayPark != 0 {
						return // a PayReturn move parked at its commander_zone ask (cost_return.go)
					}
					if s.payReturnPark() {
						return
					}
					break
				}
				return
			}
		}
		s.payDone(k, true)
	case raGenPayPick:
		if s.g.pickZ == kop.PaySubCounter {
			s.applyPaySubCounterPick(k, a)
			return
		}
		o := Obj(a.Source())
		if s.tapXVarPick(k) {
			s.applyTapXVarPick(k, a) // tapXType<X/Spec> (cost_tapxvar.go)
			return
		}
		if s.unlessRevealPick() {
			if s.unlessRevealAnswer(k) { // cost_unlessreveal.go: beholding and revealing move and mark nothing
				break
			}
			return
		}
		if s.g.pickZ == payKindWaterbend {
			s.applyUnlessWaterbendPick(k, o) // cost_unlesswaterbend.go
			return
		}
		if s.g.pickZ == payPickBlight {
			if ob := &s.objs[o]; ob.zone == kop.ZoneBattlefield {
				s.blightSlot(ob.slot, s.value(k, s.prog(k)[r.pc].A), ctrPutCost)
			}
			s.g.pickLeft = 0
			s.payDone(k, true)
			break
		}
		if s.g.pickZ == kop.PayExileGrave || s.g.pickZ == payKindExileHand {
			s.exileFromGrave(o) // a cost exile from either zone (cost_exilefromhand.go)
		} else if s.g.pickZ == payKindMoveGrave {
			s.moveGraveCost(k, o) // cost_exiledmovegrave.go
		} else if s.g.pickZ == kop.PayDiscard {
			s.discardUnlessPay(k, o)
		} else if s.g.pickZ == kop.PayReturn {
			s.leave(k, s.objs[o].slot, kop.ZoneHand, false) // gorge unlessflow: ReturnCost to the owner's hand
			if s.res.ask == raGenCmdZone {
				// the move parked at its commander_zone ask: keep the resolving
				// entry on the stack and finish the payment after the answer
				// (cost_return.go)
				s.res.flags |= rfPayPark
				return
			}
		} else if s.g.pickZ == kop.PayTapX {
			if s.objs[o].zone == kop.ZoneBattlefield && debugEntersTappedMutate != 4 { // TestSourceCounterCostsMutation: the tap
				s.tapCostPerm(k, s.objs[o].slot, o)
			}
		} else {
			// gorge collects every pick before it sacrifices any (CR 601.2h:
			// the payment is made in full after the choices): the picks stay
			// on the battlefield, so an Aura's pick does not return the
			// creature it stole before the next menu (unlessflow, PaySacrificeCost)
			s.addSac(s.objs[o].slot)
		}
		s.g.pickLeft--
		if s.g.pickLeft > 0 {
			return
		}
		s.payCommitSacs(k) // trig_sacbatch.go
		if s.payReturnPark() {
			return
		}
		s.payDone(k, true)
	case raGenSac:
		// every player's picks are sacrificed together once all have chosen
		// (CR 101.4, flushSac)
		s.addSac(s.objs[Obj(a.Source())].slot)
		s.g.pickLeft--
		if s.g.pickLeft > 0 && s.countSacLeft(k, s.g.pickP, s.genPickFilter(k)) > 0 {
			return
		}
		p := s.repPop()
		if !s.startSac(k, &s.prog(k)[r.pc], p) {
			return
		}
		s.continueRes(k, 0)
	case raGenTopBottom:
		in := &s.prog(k)[r.pc]
		if in.Op == kop.OpChooseMove {
			s.handPosAnswer(a.Mode() == 0) // a put-back's top-or-bottom (zone_destalt.go)
		} else {
			s.topBottomMove(k, in, a.Mode() == 0) // zone_librarysecond.go
		}
		if s.res.ask == raGenCmdZone {
			s.g.pre.link = a.Mode() == 0 // the position answered, for cmdZoneAnswer
			return                       // a CR 903.9b commander move parked
		}
		s.continueRes(k, 0)
	case raGenCopyTarget, raGenCopyTargets:
		s.applyCopyTarget(k, a)
	case raGenResTarget:
		in := &s.prog(k)[r.pc]
		i := int(in.C)
		c := NoTarget
		if a.Kind() == AkChoose {
			c = a.Source()
		}
		r.e.tgt[i] = c
		if r.e.nt <= uint8(i) {
			r.e.nt = uint8(i) + 1
		}
		if c != NoTarget && isObjTarget(c) {
			r.e.tver[i] = s.objs[c].ver
		}
		r.bad &^= 1 << i
		s.continueRes(k, 0)
	case raGenDivide:
		s.answerDivide(k, a.Source())
	case raGenForage:
		s.answerForageRes(k, a)
	case raGenLookAck:
		s.continueRes(k, 0)
	case raGenSearch:
		if s.searchEnds(k, a) {
			return
		}
		s.resArm().look[s.g.nlook] = Obj(a.Source())
		s.g.nlook++
		s.g.pickLeft--
		var d Decision
		s.searchCands(k, &d)
		// A pick whose pool an answer emptied still poses its Done while Max
		// is unreached (the option builder's Done): gorge keeps the
		// multi-pick decision open until the chooser stops.
		in := &s.prog(k)[s.res.pc]
		if s.g.pickLeft == 0 || d.N == 0 && (s.g.pickF&kop.SrMandatory != 0 || !s.exactlyMayStop(in)) {
			s.finishSearch(k)
		}
	case raGenDig:
		if a.Kind() == AkChoose {
			s.digPick(Obj(a.Source()))
			s.g.pickLeft--
			if s.g.pickLeft > 0 && (s.digHasPick(k) || s.digBoundOpen(k)) {
				return
			}
		}
		r.ask = raNone
		if s.finishDig(k) {
			return // the rest are arranged on the bottom, or a taken card's as-enters ask
		}
		s.continueRes(k, 0)
	case raGenDigAllOpt:
		r.ask = raNone
		if a.Mode() == 1 {
			in := &s.prog(k)[r.pc]
			for i := 0; i < int(s.g.nlook); i++ {
				o := s.resArm().look[i]
				if s.matchCardGen(k, in.F, s.objs[o].card, s.objs[o].owner(), r.e.ctrl, o) {
					s.g.lookSel |= 1 << i
				}
			}
			if s.finishDig(k) {
				return
			}
		}
		// no (or nothing to place): the looked-at window stays in place,
		// with no rest placement, reveal or capture.
		s.continueRes(k, 0)
	case raGenDigArrange:
		o := Obj(a.Source())
		pl := &s.pl[s.g.pickP]
		if s.digArrangeTop(k) {
			s.digArrangeTopPick(o) // zone_digtoporder.go
		} else {
			s.detach(o)
			s.objs[o].zone = kop.ZoneLibrary
			s.objs[o].ver++
			pl.libBottom(o)
		}
		for i := 0; i < int(s.g.nlook); i++ {
			if s.resArm().look[i] == o {
				s.g.lookSel |= 1 << i
			}
		}
		if s.g.lookSel != 1<<s.g.nlook-1 {
			return
		}
		s.continueRes(k, 0)
	case raGenPileSplit:
		if a.Kind() == AkChoose {
			for i := 0; i < int(s.g.nrem); i++ {
				if s.g.rem[i] == Obj(a.Source()) && s.g.lookSel&(1<<i) == 0 {
					s.resArm().pileOrd[bits.OnesCount32(s.g.lookSel)] = uint8(i)
					s.g.lookSel |= 1 << i
				}
			}
			if bits.OnesCount32(s.g.lookSel) < int(s.g.nrem) {
				return
			}
		}
		_, chooser := s.pilesSeats(&s.prog(k)[r.pc], r.e.ctrl) // act_twopiles.go
		r.ask, r.askP = raGenPileChoose, chooser
	case raGenPileChoose:
		// mode 0: the face-down pile (the picks), 1: the face-up pile. The
		// chosen pile goes to its zone first: the picks in pick order
		// (gorge's pile is the chosen list as answered: FDN pair 641,
		// Elementalist Adept picked before Arcane Epiphany enters the hand
		// first), the face-up pile in the revealed order; then the other
		// pile to the graveyard in the revealed order (pair 111), or an
		// unchosen pile A in pick order (pilesToGraveyard).
		np := bits.OnesCount32(s.g.lookSel)
		pickA := a.Mode() == 0
		s.res.chPl = 0 // the chosen opponent routed the pick; it does not outlive it
		if pickA {
			for j := 0; j < np; j++ {
				s.pileMove(s.g.rem[s.resArm().pileOrd[j]], kop.Zone(s.g.pickZ))
			}
		}
		for i := 0; i < int(s.g.nrem); i++ {
			if inA := s.g.lookSel&(1<<i) != 0; !pickA && !inA {
				s.pileMove(s.g.rem[i], kop.Zone(s.g.pickZ))
			}
		}
		s.pilesToGraveyard(k, &s.prog(k)[r.pc], np, pickA) // act_twopiles.go
		s.continueRes(k, 0)
	case raGenChooseEach:
		o := Obj(a.Source())
		if !s.inSet(&s.g.chosen, s.g.nchosen, o) {
			if s.g.nchosen < maxRem {
				s.g.chosen[s.g.nchosen] = o
				s.g.nchosen++
			} else {
				s.capFull(StallRemember)
			}
		}
		s.g.pickZ++
		if s.nextChooseEach(k, &s.prog(k)[s.res.pc]) {
			return
		}
		s.continueRes(k, 0)
	case raGenCastFree:
		if a.Kind() == AkDone {
			s.g.nfree = 0
			s.castFreeClosed(k)
			return
		}
		o := Obj(a.Source())
		for i := 0; i < int(s.g.nfree); i++ {
			if s.g.free[i] == o {
				copy(s.g.free[i:], s.g.free[i+1:s.g.nfree])
				s.g.nfree--
				break
			}
		}
		if k.gen.anyHideaway && k.cards[s.objs[o].card].land && !DebugHideNoLand {
			s.hideLandNow(k, o) // a hidden land is played now, not queued (kw_hideaway.go)
			return
		}
		if s.g.nfq == 0 {
			s.g.holdPrio = s.prio
		}
		if s.g.nfq < uint8(len(s.g.freeQ)) {
			s.g.freeQ[s.g.nfq] = o
			s.g.nfq++
		} else {
			s.capFull(StallFree)
		}
		// the CastFree instruction still at res.pc carries the
		// Amount$ 1 and ForgetPlayed$ bits. ForgetPlayed$ is not applied at
		// the pick: the cast is only begun later, by the freeQ drain, and a
		// refused or reversed cast never happens (CR 733.1-2) and stays
		// remembered. The freeP marker forgets it once the cast commits
		// (cast.go finishBuild).
		in := &s.prog(k)[s.res.pc]
		if DebugRepeatNoOptional && in.C&128 != 0 {
			s.freeRepeatForce() // mutation only: every copy queued at the first pick
		}
		if in.C&8 != 0 && s.g.nfq != 0 && !DebugM11IgnoreOne {
			// Amount$ 1: stop offering once one card is queued
			s.g.nfree = 0
			s.castFreeClosed(k)
			return
		}
		if in.C&512 != 0 && int(s.g.nfreeAll-s.g.nfree) >= s.value(k, in.A) {
			// a literal Amount$ N: gorge's one ask has Max N, so the N-th
			// pick ends the offer
			s.g.nfree = 0
		}
		if s.g.nfree == 0 {
			s.castFreeClosed(k)
		}
	case raGenEntryOrder:
		s.applyEntryResolve(k, a) // repl_entryorder.go
	case raGenCtrOrder:
		s.applyCtrOrder(k, a) // repl_ctrorder.go
	case raGenUncOrder:
		s.applyUncOrder(k, a) // repl_uncounterable.go
	case raGenTokCopy:
		s.tokCopyAnswer(k, a) // repl_tokcopy.go
	case raGenReplOrder:
		if s.orderAnswered(k, a) {
			return // a contested token creation (repl_tokorder.go) or a parked GainLife op's ask (repl_lifeask.go)
		}
		if s.replOrderPick(a) {
			return // ask again
		}
		if s.g.plusBatchAsked {
			s.replPlusAskedResume(k)
			return
		}
		s.prevNextNC() // repl_prevnext.go
		s.spNC()       // a static prevention's picks: the damage left is what the event deals (repl_staticprevent.go)
		s.g.ro.replHdr = replHdr{}
		s.dealNC(k)
		if s.g.dmgSeqOn {
			s.res.ask = raNone
			s.runProg(k) // the same damage op deals its next event
			return
		}
		s.continueRes(k, 0)
	case raGenChooseCard:
		s.applyChooseCard(k, a)
	case raGenEnterAsk:
		if s.g.ask[0].kind == akNameLook {
			s.g.ask[0].kind = akNameAny // the look is acknowledged: the name is asked next (repl_choosename.go)
			return
		}
		wasDrawPick := s.g.nask > 0 && s.g.ask[0].kind == akDrawPick
		saved := s.res
		s.res.active = false // the enters program runs with its own source as the context
		s.answerQueuedAsk(k, a)
		s.res = saved
		if wasDrawPick && s.drawPickResume(k) {
			return // the pick's body finished; the suspended Draw draws its remaining cards (repl_drawpick.go)
		}
		if s.drawPickWaiting() && s.g.nask != 0 && s.midResAsk(k) {
			return // an older queued ask was answered behind the parked pick: the draw instruction stays put
		}
		if s.answerQueuedHold(k) {
			return // zone_untilleavesqask.go: the next held return parked its own ask
		}
		if s.g.nask != 0 && s.midResAsk(k) {
			return // gorge defers the next election behind this one; a parked tail waits for them all
		}
		if s.eachReturnResume(k) {
			return // zone_eachreturnask.go: the next target's own election
		}
		if s.unparkTail(k) {
			return // a dig's raGenDigArrange
		}
		if s.res.e.ab == abDelayed {
			s.finishResolve(k, false) // the delayed action ran in resolveDelayed; only the pop is owed (resolve.go)
			return
		}
		s.continueRes(k, 0)
	case raGenRetChoice:
		o := s.g.pre.obj
		if s.g.pre.kind == akEntryOrder {
			s.answerReturnOrder(k, a)
			return
		}
		if s.g.pre.kind == akClone {
			s.answerCloneReturn(k, a)
			return
		}
		if s.g.pre.kind == akEnchant && s.g.pre.state == preDigEnchPlayer {
			s.answerDigEnchPlayer(k, r, a) // static_attachtimestamp.go
			return
		}
		if s.g.pre.kind == akEnchant && s.g.pre.state == preDigEnchant {
			s.res.ask = raNone
			s.g.pre.val = objWord(uint8(s.objs[a.Source()].slot))
			s.g.pre.state = preDigEnchantDone
			if s.rerunMove(k, &s.prog(k)[r.pc]) {
				return // suspended again at another Aura's choice
			}
			s.g.pre = preAsk{}
			s.continueRes(k, 0)
			return
		}
		if s.g.pre.kind == akEnchant {
			paying := s.g.pre.state == preReturnPay
			s.g.pre = preAsk{}
			if s.objs[o].zone == kop.ZoneExile {
				host := s.objs[a.Source()].slot
				from := s.detach(o)
				s.enterOnto(host)
				sl := s.enterLinkRet(k, o, s.objs[o].owner(), from)
				s.attachedTo(k, sl, host)
			}
			if s.resumeEntryBatch(k) {
				return // the batch's next return asks its host
			}
			if paying {
				s.res.ask = raNone
				s.payDone(k, true) // the payment's sacrifice finishes after the host answer
				return
			}
			s.continueRes(k, 0)
			return
		}
		if s.answerReturnAuraChoice(k, r, a) {
			return
		}
		s.g.pre.val = objWord(a.Mode())
		if s.g.pre.kind == akType {
			s.g.pre.val = objWord(s.typeVocabCode(k, int(a.Target())<<8|int(a.Mode())))
		}
		if s.g.pre.state == preHideLand {
			s.hideLandAnswer(k) // kw_hideaway.go
			return
		}
		if s.g.pre.state == preEarthbendRet {
			s.earthbendReturnAnswer(k) // act_earthbend.go
			return
		}
		if s.g.pre.state == preReturnOp {
			s.rerunReturn(k)
			return
		}
		paying := s.g.pre.state == preReturnPay
		s.g.pre.state = 2
		if s.objs[o].zone == kop.ZoneExile {
			from := s.detach(o)
			s.enterLinkRet(k, o, s.objs[o].owner(), from) // the enters program reads the choice
		}
		s.g.pre = preAsk{}
		if s.resumeEntryBatch(k) {
			return // the batch's next return asks its host
		}
		if paying {
			s.res.ask = raNone
			s.payDone(k, true) // the payment's sacrifice finished: the cost resumes
			return
		}
		s.continueRes(k, 0)
	case raGenTokChoice:
		in := &s.prog(k)[r.pc]
		s.g.pre.val = objWord(a.Mode())
		if s.g.pre.kind == akClone {
			s.g.pre.val = cloneAnswer(a) // a copy token's clone election (ctr_entryperkind.go)
		}
		if s.g.pre.kind == akType {
			s.g.pre.val = objWord(s.typeVocabCode(k, int(a.Target())<<8|int(a.Mode())))
		}
		s.g.pre.state = 2
		t := r.lastTok
		s.objs[t].of &^= ofPending
		was := r.e.ctrl
		r.e.ctrl = s.copyCtrl(in)
		parked := s.tokChoiceResume(k, in, t, was)
		r.e.ctrl = was
		if parked {
			return
		}
		s.continueRes(k, 0)
	case raGenEnchant:
		in := &s.prog(k)[r.pc]
		switch in.Op {
		case kop.OpReturnEx, kop.OpReturn:
			r.ask = raNone
			s.resumeEnchantReturn(k, r, in, a)
			return
		case kop.OpChooseMove:
			r.ask = raNone
			s.moveFoundAns(k, s.objs[a.Source()].slot) // zone_handmoveaura.go: enter, attach, remember
			if s.moveAsked() || s.res.left == tailSearchEnter {
				return // a later card parked too; its answer resumes here
			}
			s.continueRes(k, 0)
			return
		case kop.OpSearchEx:
			r.ask = raNone
			s.moveFoundAns(k, s.objs[a.Source()].slot)
			// The move may itself have parked a later card's as-enters ask by
			// setting res.left = tailSearchEnter (moveFoundAns's parkTail): the
			// arm's own parkTail must not overwrite it with tailSearch, or the
			// cards after that card never move.
			if s.moveAsked() || s.res.left == tailSearchEnter {
				return // a later card parked too; its answer resumes here
			}
			if !s.parkTail(k, tailSearch) {
				s.finishSearchTail(k)
				s.continueRes(k, 0)
			}
			return
		}
		t := r.lastTok
		s.objs[t].of &^= ofPending
		was := r.e.ctrl
		r.e.ctrl = s.copyCtrl(in)
		var parked bool
		if s.g.sweep.on { // copy_allpark.go: a copy-all sweep's parked copy
			parked = s.sweepAnswer(k, in, t, s.objs[a.Source()].slot)
		} else {
			s.copyResumedEnter(k, in, t, s.objs[a.Source()].slot)
			r.ask = raNone
			parked = s.copyTokens(k, in, s.objs[t].card, int(s.g.pickLeft))
			if !parked {
				parked = s.eachResume(k, in) // copy_eachtarget.go: the targets after it
			}
			if !parked {
				parked = s.nonRemResume(k, in, was, r.e.ctrl) // copy_nonremctrl.go: the owners after it
			}
		}
		r.e.ctrl = was
		if parked {
			return
		}
		s.continueRes(k, 0)
	case raGenCmdZone:
		s.cmdZoneAnswer(k, a) // zone_cmdzone.go
	case raRecruitDiscard:
		s.recruitPick(k, a) // act_recruit.go
		s.continueRes(k, 0)
	default:
		if !s.applyAskChain(k, a) {
			panic("kernel: bad resolution answer")
		}
	}
}

// payDone finishes an unless / if-you-do / ward payment.
func (s *State) payDone(k *prep, paid bool) {
	s.noteExileTrigNewOutcome(paid) // the trigger-own ExileAnyGrave tally (trig_mayexile.go)
	s.payHyb = 0                    // the announced hybrid faces (cost_trighybrid.go)
	f := s.g.pickF
	if f&pfWard != 0 {
		s.res.ask = raNone
		if !paid {
			if idx := s.wardedIndex(&s.res.e); idx >= 0 {
				s.wardCounterAt(k, idx)
			}
		}
		s.finishResolve(k, false)
		return
	}
	if f&pfEachNext != 0 && !paid {
		s.payEachNext(k) // cost_anyplayerpays.go: the next player is asked
		return
	}
	if paid && s.g.pickZ == kop.PayExileGrave {
		if s.prog(k)[s.res.pc].B.N == kop.PayBSubStackSelf {
			s.exileStackSelf(k) // ExileFromStack<1/Card.Self> (cost_exilestack.go)
		}
		s.chainCharge(k) // the mana half of a mana-and-exile cost (cost_exilepool.go)
	}
	if paid && s.g.pickZ == kop.PaySac {
		s.payRidersDraw(k) // an UnlessCost$ Sac beside a draw (cost_unlesssacriders.go)
	}
	skip := uint8(0)
	if (f&pfIfPaid != 0) != paid {
		skip = uint8(f & 0x7ff)
	}
	if paid && s.g.pickZ == kop.PayMana && s.res.e.kind == seTrigger {
		if in := &s.prog(k)[s.res.pc]; in.C&0xF == kop.PayManaX {
			// A trigger's own announced {X}: the X election folds to a
			// PayMana election, but F packs the cost's fixed pips, not
			// PayManaF's life-and-hybrid rider (Elenda and Azor's
			// "{X}{W}{U}{B}"; trigXCostAt). Nothing is paid beside the mana.
			s.trigXBind(k)
		} else {
			if life := kop.PayManaLife(in.F); life != 0 {
				s.loseLife(k, s.g.pickP, life) // the mana-and-life cost's life (Zoraline)
			}
			s.trigXBind(k) // a PayManaX cost: the announced X is Count$xPaid
		}
	}
	if paid && s.g.pickZ == kop.PayTapX && s.res.e.kind == seTrigger {
		s.tapXVarBind(k) // tapXType<X/Spec>: the count tapped is Count$xPaid
	}
	if paid && s.g.pickZ == payKindEvidence && s.res.e.kind == seTrigger {
		s.evidenceXBind(k) // CollectEvidence<X>: the announced X is Count$xPaid
	}
	if paid && s.g.pickZ == kop.PayLife && s.res.e.kind == seTrigger {
		s.lifeXBind(k) // PayLife<X>: the announced X is Count$xPaid (cost_paylifetrig.go)
	}
	s.continueRes(k, skip)
}

// payWardN answers a ward's {N}: paid (pay) through the ward mana window,
// whose shortfall counters the warded entry, else countered; the ward then
// finishes resolving. The plain {N} ward and the discard-or-{N} ward's mana
// pick (kw_wardcost.go) share it.
//
//go:noinline
func (s *State) payWardN(k *prep, n uint8, pay bool) {
	r := &s.res
	idx := s.wardedIndex(&r.e)
	// A live tap-another-permanent source is a window source the census above
	// leaves out (availFor counts no tap cost), so opening the window is what
	// gorge does: it taps the plain sources and asks which permanent to tap. A
	// Firemind Vessel is one too: its two distinct colours pay the ward
	// (mana_distinctcolours.go).
	c := kop.ManaCost{Generic: n}
	ok := false
	var stall uint8
	if pay {
		ok = k.gen == nil || s.affordsFor(k, r.e.trigPl, &c) || s.nonSpellRestrAffords(k, r.e.trigPl, &c) || s.windowTapXLive(k, r.e.trigPl).any() || s.anyDifferentOpen(k, r.e.trigPl)
		if !ok {
			// the failed window probes report their forks' latched stalls; the
			// drop below declares the first one only where every route failed
			// (a probe must not pre-empt the siblings that can price the ward)
			var wstall, fstall uint8
			ok, wstall = s.windowAffords(k, r.e.trigPl, &c)
			if !ok {
				ok, fstall = s.windowFiltAffords(k, r.e.trigPl, &c)
			}
			if !ok {
				stall = wstall
				if stall == 0 {
					stall = fstall
				}
			}
		}
	}
	if ok {
		paused, short := s.payWindowAsk(k, r.e.trigPl, &c, winWard)
		if paused {
			return // a tap-another source's pick (mana_windowtapx.go)
		}
		if short && idx >= 0 {
			s.wardCounterAt(k, idx) // the colours taken left the ward unpaid
		}
	} else if idx >= 0 {
		if pay {
			s.tapAllForMana(k, r.e.trigPl) // gorge taps what it has, then can't pay
		}
		s.wardCounterAt(k, idx)
		if stall != 0 {
			// every route failed and a failed window probe's fork latched a
			// rule gap the kernel stalls by name: declare it, not a modelled
			// "not paid" the kernel's rules cannot back (tapXScript's shape)
			s.capFull(stall)
		}
	}
	s.finishResolve(k, false)
}

// resolveWardLife resolves a ward—pay N life trigger (trigAmt = -N).
func (s *State) resolveWardLife(k *prep) {
	e := &s.res.e
	idx := s.wardedIndex(e)
	if idx < 0 {
		s.finishResolve(k, false)
		return
	}
	n := int(-e.trigAmt)
	if s.payLife(k, e.trigPl) < n {
		s.wardCounterAt(k, idx)
		s.finishResolve(k, false)
		return
	}
	// gorge's effWard counters an unpayable life ward without asking (CR 119.4).
	s.g.pickF = pfWard
	s.g.pickZ = kop.PayLife
	s.g.pickLeft = uint8(n)
	s.g.pickP = e.trigPl
	s.res.ask, s.res.askP = raGenPay, e.trigPl
	s.ctl = ctlResolve
}

// --- each-player sacrifice ---

// startSac poses player p's sacrifice of OpSacrifice in; false = suspended.
// countSacLeft counts p's sacrifice candidates not picked yet.
func (s *State) countSacLeft(k *prep, p uint8, f kop.FilterID) int {
	src := s.resSrcSlot(k)
	n := 0
	for m := s.ctrlM[p].andNot(s.g.sacM); m.any(); m = m.rest() {
		if s.sacMatchGen(k, f, m.first(), p, src) {
			n++
		}
	}
	return n
}

func (s *State) startSac(k *prep, in *kop.Instr, p uint8) bool {
	if k.gen != nil && k.gen.ctrlSBA {
		// gorge settles control after every event (emit.go): an Aura an
		// earlier instruction sacrificed no longer steals the creature this
		// one counts (Vile Mutilator's enchantment, then creature; CR 613.1b)
		s.ctrlSBA(k)
	}
	src := s.resSrcSlot(k)
	for p != 255 {
		n := s.value(k, in.A)
		if n <= 0 {
			// gorge effSacrifice: an Amount$ of 0 or less sacrifices nothing and asks nothing
			p = s.repPop()
			continue
		}
		cnt := s.countSac(k, p, in.F, src)
		if cnt > n {
			s.g.pickP, s.g.pickLeft, s.g.pickZ = p, uint8(n), kop.PaySac
			s.res.ask, s.res.askP = raGenSac, p
			return false
		}
		// no choice: every match, in battlefield order (gorge's eligible
		// list walks the zone)
		var ord [MaxPerm]Slot
		no := s.battlefieldOrder(p, s.ctrlM[p], ord[:], 0)
		for _, sl := range ord[:no] {
			if s.sacMatchGen(k, in.F, sl, p, src) {
				s.addSac(sl)
			}
		}
		p = s.repPop()
	}
	s.flushSac(k)
	return true
}

// flushSac sacrifices the permanents collected for one effect together, once
// every player has chosen (CR 101.4; CR 701.21: Blasphemous Edict's Spinner of
// Souls and High-Society Hunter see every other creature die): player by player
// in the order asked (the active player first for "each player"), each player's
// picks in answer order, a forced batch in battlefield order. What a sacrificed
// source exiled returns after them (CR 610.3d).
func (s *State) flushSac(k *prep) {
	if s.g.nsac == 0 {
		s.g.sacM = slotMask{}
		s.holdClose(k, s.holdOpen(k))
		return
	}
	ord, n := s.g.sacOrd, int(s.g.nsac)
	s.g.nsac = 0
	batch := k.gen != nil && k.gen.anyBatch
	var bOld uint8
	if batch {
		bOld = s.batchOpen() // one sacrifice batch (trig_oneormore.go)
	}
	hr := s.holdOpen(k)
	// The moves before the first parked one (repl_sacbatch.go) go now, as
	// gorge's earlier emits did; the parked ones are sacrificed and move after
	// the answer, in the same batch.
	w, parked := s.sacParkFrom(k, ord[:n])
	var zs [MaxPerm]kop.Zone
	if w > 1 && s.subs[kop.TrigSacrificed].any() {
		s.sacEachDeparture(k, ord[:w], &zs) // one walk per departure (trig_sacqueueorder.go)
	} else {
		for _, sl := range ord[:w] {
			s.fireSac(k, sl)
		}
		for i, sl := range ord[:w] {
			zs[i] = s.dieZone(k, sl)
		}
		for i, sl := range ord[:w] {
			s.fireLeave(k, sl, zs[i])
		}
	}
	for i, sl := range ord[:w] {
		s.removePerm(k, sl, zs[i], false)
	}
	// the pool merely holding an until-leaves card is no hold: only a return
	// that waits on this flush (a moved one's cards held, or a link on a
	// parked one still on the battlefield) cannot be placed after a parked
	// move (sacReturnHold), so it is asked after the moves above
	if parked && hr.on && s.sacReturnHold(ord[w:n]) {
		// gorge holds an until-leaves return to the end of the whole flush;
		// the parked moves run after this frame closes, so it cannot be told
		// apart from a return between the moves.
		s.capFull(StallReplLeave)
	}
	carried := parked && s.sacParkTail(ord[w:n], batch, bOld)
	s.g.sacM = slotMask{}
	s.holdClose(k, hr)
	if batch && !carried {
		s.batchClose(bOld)
	}
}

// addSac adds slot sl to the effect sacrifice being collected.
func (s *State) addSac(sl Slot) {
	if s.g.sacM.has(sl) {
		return
	}
	if int(s.g.nsac) >= maxSacOrd {
		s.capFull(StallSac)
		return
	}
	s.g.sacM.set(sl)
	s.g.sacOrd[s.g.nsac] = sl
	s.g.nsac++
}

// --- searches ---

func (s *State) startSearch(k *prep, in *kop.Instr) bool {
	if in.Op == kop.OpChooseMove && (in.B.N == 1 || battleLinkPick(k.t, in)) && s.handExileHostGone() {
		s.rememberSearcherDrop() // an armed RememberSearcher$ behind a search that cannot run
		return true              // UntilHostLeavesPlay with the host gone: nothing (act_mayask.go, zone_hiddenpick.go pickLink)
	}
	p := s.playerRef(k, handMoveOwnerRef(in.Obj))
	if p == 255 {
		if in.Op == kop.OpChooseMove && in.Obj != kop.RefController {
			s.rememberSearcherDrop()
			return true // the target player whose hand it is is gone: nothing moves
		}
		if r := handMoveOwnerRef(in.Obj); r == kop.RefTargetController || r == kop.RefTgtCtrl1 || r == kop.RefTgtCtrl2 {
			// DefinedPlayer$ TargetedController over an "up to one" slot left
			// empty (White Orchid Phantom's destroy chose no land): gorge's
			// definedPlayers names no one, so no one searches
			s.rememberSearcherDrop()
			return true
		}
		p = s.res.e.ctrl
	}
	s.res.left = 0 // the parked-tail marker (zone_parkedtail.go)
	s.g.pickP = p
	s.g.pickLeft = uint8(s.value(k, in.A))
	s.g.pickZ = uint8(in.C & 7)
	mask := uint16(kop.SrAttacking | kop.SrDifferentNames | kop.SrNoShuffle | kop.SrRandom | kop.SrGameGrave)
	if in.Op == kop.OpSearchEx {
		mask |= kop.SrEachMin // bit 8 is SrImprint on a ChooseMove, never a library search
	}
	s.g.pickF = uint16(in.C>>3) | uint16(in.B.N)&mask
	s.g.nlook = 0
	if altOp(in) {
		s.altBegin(in) // OriginAlternative$ (zone_originalternative.go)
	}
	if sideOp(in) {
		s.sideClamp(k, in) // zone_sideboardsearch.go: the pool is the library and the sideboard
	} else if s.g.pickF&kop.SrDifferentNames != 0 {
		s.clampDistinctNames(k, in)
	}
	if eachOp(k, in) {
		s.clampEach(k, in) // zone_each.go
	}
	if s.searchOppAsk(k, in) {
		return false // which opponent answers (zone_searchopponent.go)
	}
	return s.openSearch(k, in)
}

// openSearch poses a started search's Optional$ confirmation, else its first
// pick; true: the search finished without an ask.
func (s *State) openSearch(k *prep, in *kop.Instr) bool {
	if ask, ok := s.searchConfirmAsk(k, in, s.g.pickP); ok {
		s.res.ask, s.res.askP = raGenConfirm, ask // gorge's Optional$ confirmation first
		return false
	}
	s.rememberSearcherCommit() // the search runs: RememberSearcher$ remembers the searcher
	return s.searchPick(k) && !s.moveAsked()
}

// moveAsked reports a found card's move waiting on an answer: a hand move's Aura for
// its host (handAuraEnter), a card entering for its as-enters choice (rerunMove), an
// Attacking$ entry's CR 508.4 defender (zone_changezoneparams.go), or a required
// take-all hand move's CR 401.4 arrangement (raGenLibPlace, handTakeAll via
// act_libplace.go: gorge's handLibraryTail asks it mid-resolution, the spell still
// on the stack, so the resolution parks here like at any other move ask).
func (s *State) moveAsked() bool {
	return s.res.ask == raGenTopBottom || s.res.ask == raGenEnchant || s.res.ask == raGenRetChoice || s.res.ask == raGenEntryOrder ||
		s.res.ask == raGenEnterDefender || s.res.ask == raGenCmdZone || s.res.ask == raGenPayETB || s.res.ask == raGenLibPlace ||
		s.res.ask == raFoundSearchOrder
}

// searchPick poses a search's (or a choose-move's) first pick, or finishes
// it at once when nothing is to be picked.
func (s *State) searchPick(k *prep) bool {
	if s.altPending(k) {
		return false // the zone election is asked first (zone_originalternative.go)
	}
	if s.searchZone(k) == kop.ZoneHand && s.g.pickF&kop.SrMandatory != 0 && s.handTakeAll(k) {
		return true // a required hand move with no choice (gorge handMoveOwnersWalk)
	}
	p := s.g.pickP
	if s.g.pickF&kop.SrRandom != 0 {
		s.randomGravePick(k) // AtRandom$ True, nobody is asked
		return true
	}
	var d Decision
	s.searchCands(k, &d)
	if d.N == 0 && s.prog(k)[s.res.pc].B.N&kop.SrImprint != 0 && s.searchZone(k) == kop.ZoneLibrary {
		// gorge effSearchLibrary's fail-to-find drops the resolution's remembered
		// objects (zone_search.go, c.Remembered = nil): Sanar's later colour
		// picks then see an empty set.
		s.g.nrem = 0
	}
	if d.N == 0 || s.g.pickLeft == 0 {
		s.finishSearchNow(k)
		return true
	}
	if !eachOp(k, &s.prog(k)[s.res.pc]) && int(s.g.pickLeft) > int(d.N) {
		// gorge caps a pick's Max to the candidates it has: a pick of every
		// candidate completes rather than posing a Done
		s.g.pickLeft = uint8(d.N)
	}
	s.res.ask, s.res.askP = raGenSearch, s.searchPickChooser(k, s.chooserOf(k, p)) // zone_searchcontrol.go
	return false
}

// searchZone is the zone the search op in progress looks in.
func (s *State) searchZone(k *prep) kop.Zone {
	in := &s.prog(k)[s.res.pc]
	if in.Op == kop.OpChooseMove {
		if s.g.pickF&kop.SrGraveExile != 0 {
			return kop.ZoneNone // graveexile: the walk in graveExileCands owns the zones
		}
		if in.B.N&kop.SrHandGrave != 0 {
			return kop.ZoneNone // handGraveCands owns the zones
		}
		z := k.t.Filters[in.F].Zone
		if z == kop.ZoneNone {
			// kgen names every other zone; a battlefield filter is zoneless
			// (a hidden battlefield pick: trig_delayedtiming.go battlefieldCands)
			z = kop.ZoneBattlefield
		}
		return z
	}
	if in.B.N&kop.SrAltOrigin != 0 {
		return s.altSearchZone(in) // OriginAlternative$: the elected zones (zone_originalternative.go)
	}
	if in.B.N&(kop.SrSideboard|kop.SrNoLibrary) == kop.SrSideboard|kop.SrNoLibrary {
		return kop.ZoneSideboard // Origin$ Sideboard alone: the library is not searched (zone_sideboardsearch.go)
	}
	return kop.ZoneLibrary
}

func (s *State) searchCands(k *prep, d *Decision) {
	in := &s.prog(k)[s.res.pc]
	if in.Op == kop.OpChooseMove && s.g.pickF&kop.SrGraveExile != 0 {
		s.graveExileCands(k, in, d)
		return
	}
	if in.Op == kop.OpChooseMove && in.B.N&kop.SrHandGrave != 0 {
		s.handGraveCands(k, in, d)
		return
	}
	if altOp(in) {
		s.altOriginCands(k, in, d)
		return
	}
	if sideOp(in) {
		s.sideCands(k, in, d) // zone_sideboardsearch.go
		return
	}
	p := s.g.pickP
	pl := &s.pl[p]
	var list []Obj
	switch s.searchZone(k) {
	case kop.ZoneBattlefield:
		s.battlefieldCands(k, in, d)
		return
	case kop.ZoneLibrary:
		list = pl.lib[pl.libLo:pl.libHi]
	case kop.ZoneGraveyard:
		if in.Op == kop.OpChooseMove && s.g.pickF&(kop.SrUnderYourControl|kop.SrGameGrave) != 0 && s.g.pickF&kop.SrOwnZone == 0 {
			s.gameGraveCands(k, in, d) // trig_sacqueueorder.go: an ownerless GainControl$ pick, or a game-wide graveyard pick (gorge effHiddenPick gameWide)
			return
		}
		list = pl.grave[:pl.graveN]
	case kop.ZoneHand:
		list = pl.hand[:pl.handN]
	case kop.ZoneExile:
		s.exwPickCands(k, in, d) // zone_exiledwithpick.go: every seat's exile
		return
	case kop.ZoneCommand:
		s.commandCands(k, in, d) // zone_cmdpick.go: Command Beacon's pick
		return
	default:
		return
	}
	if eachOp(k, in) {
		s.eachCands(k, in, d, list) // zone_each.go
		return
	}
	if s.g.pickF&kop.SrDifferentNames != 0 {
		s.differentNameCands(k, in, d, list)
		return
	}
	if shareLandTypeOp(in) && s.g.nlook > 0 {
		s.shareLandTypeCands(k, in, d, list) // zone_sharelandtype.go
		return
	}
	selfOnly := in.Op == kop.OpChooseMove && s.searchZone(k) == kop.ZoneGraveyard && in.F != 0 && k.t.Filters[in.F].Flags&kop.FSelf != 0 // Card.StrictlySelf: the resolving source's own card (Genju of the Fields)
	for _, o := range list {
		if s.picksHas(o) || selfOnly && o != s.res.e.obj || s.pickOtherBarred(k, in.F, o) {
			continue
		}
		if !s.tokenLeftBattlefield(o) && s.matchCardGen(k, in.F, s.objs[o].card, p, s.res.e.ctrl, o) && s.pickFits(k, in.F, o, false) { // a token off the battlefield is no card (CR 111.8)
			d.add(MakeAction(AkChoose, TCode(o), 0, 0))
		}
	}
}

func (s *State) picksHas(o Obj) bool {
	for i := 0; i < int(s.g.nlook); i++ {
		if s.resArm().look[i] == o {
			return true
		}
	}
	return false
}

func (s *State) finishSearch(k *prep) {
	s.res.ask = raNone
	if s.destAltPark(k) {
		return // the hand-or-graveyard ask, the found cards still in the library (zone_destalt.go)
	}
	s.finishSearchPicked(k)
}

// finishSearchPicked is finishSearch once the destination is settled.
func (s *State) finishSearchPicked(k *prep) {
	if s.entryParkSearch(k) {
		return // a land's CR 616.1 entry-order ask, the card still in the hand (repl_entryorder.go)
	}
	s.finishSearchNow(k)
	if s.moveAsked() {
		return
	}
	if s.entryLatePark() {
		return // the order ask that follows the land's entry (repl_entryorder.go)
	}
	s.continueRes(k, 0)
}

// finishSearchNow moves the found cards and always shuffles a library
// search's library after the moves: a ThenTop card goes to the bottom
// first, then the shuffle, then the card on top (gorge's searchShuffleTail,
// e83159f1a; SrShuffleOptional is no longer read).
func (s *State) finishSearchNow(k *prep) {
	p := s.g.pickP
	fl := s.g.pickF
	defer s.handPosPark(k, s.g.nlook) // a put-back's top-or-bottom ask, after the moves (zone_destalt.go)
	if fl&kop.SrForgetOther != 0 {
		// ForgetOtherRemembered$ (graveexile): gorge forgets the other cards
		// before the moves, and also when the pool is empty. The picks are
		// already chosen, so clearing cannot change the candidates.
		s.g.nrem = 0
	}
	lib := s.searchZone(k) == kop.ZoneLibrary && fl&kop.SrGraveExile == 0
	if lib && fl&kop.SrThenTop != 0 {
		// gorge moves the found card first (to the library's bottom), then
		// shuffles, then puts it on top (placeLibraryObjects)
		pl := &s.pl[p]
		for i := 0; i < int(s.g.nlook); {
			o := s.resArm().look[i]
			if s.foundSearchExile(k, o, i) {
				// Opposition Agent: the first move is exiled instead, before
				// the shuffle, and the card leaves the look
				// (zone_searchcontrol.go)
				if s.res.ask == raFoundSearchOrder {
					return // the order ask; its answer re-runs this arm
				}
				s.g.nlook = uint8(i + copy(s.resArm().look[i:], s.resArm().look[i+1:s.g.nlook]))
				continue
			}
			i++
			s.detach(o)
			s.objs[o].zone = kop.ZoneLibrary
			pl.libBottom(o)
		}
	} else {
		s.moveFound(k)
		if s.moveAsked() || s.res.left == tailSearchEnter {
			return
		}
		if s.parkTail(k, tailSearch) {
			return // a found card's as-enters ask: the shuffle runs once it is answered
		}
	}
	s.finishSearchTail(k)
}

// finishSearchTail is a library search's shuffle and a ThenTop card's move
// to the top, after the found cards' moves (and, when one entered with an
// as-enters choice, after the choice is answered: gorge suspends the search
// at the ask).
func (s *State) finishSearchTail(k *prep) {
	if k.gen != nil && k.gen.anyKwAct && s.searchZone(k) == kop.ZoneLibrary && s.g.pickF&kop.SrGraveExile == 0 {
		if q := s.chooserOf(k, s.g.pickP); q == s.g.pickP {
			s.fireKwAct(k, kop.TrigSearchedLibrary, q, 0) // trig_modes.go
		}
	}
	p := s.g.pickP
	fl := s.g.pickF
	if s.searchZone(k) == kop.ZoneLibrary && fl&kop.SrGraveExile == 0 && fl&kop.SrNoShuffle == 0 {
		s.shuffleLib(p)
	}
	if fl&kop.SrThenTop != 0 {
		s.moveFound(k)
	}
}

// moveFound moves the searched-for cards to the search's destination.
func (s *State) moveFound(k *prep) { s.moveFoundAns(k, NoSlot) }

// moveFoundAns is moveFound; host is the answered enchant ask of the
// one-card hand move onto the battlefield parked at it (handAuraEnter);
// the re-run's first look card is that parked card, and only it consumes
// host.
func (s *State) moveFoundAns(k *prep, host Slot) {
	p := s.g.pickP
	z := kop.Zone(s.g.pickZ)
	fl := s.g.pickF
	// The current instruction is only needed for a library destination; a
	// direct moveFound (no resolving program) has none.
	var in *kop.Instr
	if z == kop.ZoneLibrary || z == kop.ZoneBattlefield {
		// the library destination reads the instruction for its order; a
		// battlefield destination for OpSearchEx's SrSearchAttach bearer
		// (zone_originalternative.go's czAttachBearerHost)
		if prog := s.prog(k); int(s.res.pc) < len(prog) {
			in = &prog[s.res.pc]
		}
	}
	attach := z == kop.ZoneBattlefield && in != nil && in.Op == kop.OpSearchEx &&
		in.B.N&kop.SrSearchAttach != 0 && !DebugCzAttachOff
	handBottom := in != nil && in.Op == kop.OpChooseMove && in.B.N&kop.SrHandBottom != 0 && s.searchZone(k) == kop.ZoneHand
	if z == kop.ZoneLibrary && s.g.nlook > 1 && !handBottom && (s.searchZone(k) == kop.ZoneHand || fl&(kop.SrNoShuffle|kop.SrThenTop) != 0) {
		// act_mayask.go: the first answered ends on top (an unshuffled
		// search too, and a shuffled one's ThenTop cards: gorge
		// placeLibraryObjects pins them in the answer order, Goblin Recruiter)
		s.reverseLook()
	}
	// CR 603.6a: the cards a search puts onto the battlefield enter together, so
	// each one's enters check sees the whole batch (gorge's zone batch): Roiling
	// Canopy's "five other Forests" holds for both of two Forests entering as
	// the sixth. The checks fire when the walk ends or suspends.
	var eb entBatch
	defer s.fireEntries(k, &eb)
	if k.gen != nil && k.gen.anyBatch && s.g.nlook > 1 && s.searchZone(k) == kop.ZoneGraveyard {
		// gorge effHiddenPick moves the picked graveyard cards as one zone
		// batch: "whenever one or more cards leave your graveyard" fires once
		// for them (False Memories' exile of seven; trig_leftgraveyard.go)
		defer s.batchClose(s.batchOpen())
	}
	for i := 0; i < int(s.g.nlook); i++ {
		o := s.resArm().look[i]
		if z == kop.ZoneNone {
			if fl&kop.SrRemember != 0 {
				s.remember(o) // a reveal pick's RememberRevealed$
			}
			continue
		}
		if fl&kop.SrThenTop == 0 && s.foundSearchExile(k, o, i) { // a ThenTop card's exile is finishSearchNow's, at its first move
			if s.res.ask == raFoundSearchOrder {
				return // the order ask among several lines, the look cut to this card on
			}
			continue // Opposition Agent's exile instead (zone_searchcontrol.go)
		}
		if s.objs[o].zone == kop.ZoneBattlefield {
			if z == kop.ZoneBattlefield {
				continue // already there: nothing to move (placeFromK has no battlefield destination)
			}
			if s.pickLeaves(k, o, z) { // a hidden pick from the battlefield (trig_delayedtiming.go)
				// a CR 903.9b commander move: the cards from this one on wait on
				// the battlefield for the answer (zone_cmdzone.go)
				n := copy(s.resArm().look[:], s.resArm().look[i:s.g.nlook])
				s.g.nlook = uint8(n)
				return
			}
			continue
		}
		ep := p
		if z == kop.ZoneBattlefield {
			ep = s.pickEntryPlayer(o, p, s.pickOrigin(k)) // zone_hiddenpick.go
			if attach {
				// AttachedTo$ on a search (kop.SrSearchAttach): the named
				// bearer replaces the plain CR 303.4f enchant ask -- the Aura
				// enters attached to it when it may legally enchant it, else
				// it stays in its zone and the search's later cards move on
				// (gorge markChangeZoneAttach and the entry gate); anything
				// else enters, then attaches when the bearer is a creature
				// (czAttachBearerHost).
				var stay bool
				var bb Obj
				if bsl := s.objRef(k, kop.Ref(in.W)); bsl != NoSlot {
					bb = s.perms[bsl].obj // objRef's CR 400.7 ver guard: a bearer that left and returned since the ability went on the stack is a new object (gorge SourceReturned), so Self names nobody
				}
				host, stay = s.czAttachBearerHost(k, bb, o, ep)
				if stay {
					continue
				}
				s.enterOnto(host)
			}
		}
		switch s.payETBFoundGate(k, o, ep, i, z, host) {
		case payETBPark:
			return
		case payETBGrave:
			continue // the decline branch: the card went to its owner's graveyard instead
		}
		if z == kop.ZoneBattlefield && s.handAuraArmed(k) {
			ans := host // the answered enchant ask is for the parked card, the look's first
			if i != 0 {
				ans = NoSlot // every card after it asks for itself again
			}
			var parked, stay bool
			if host, parked, stay = s.handAuraEnter(k, o, ep, ans); parked {
				// the card waits in its zone for the enchant ask; its answer moves the
				// cards from this one on, not the earlier ones that entered
				n := copy(s.resArm().look[:], s.resArm().look[i:s.g.nlook])
				s.g.nlook = uint8(n)
				return
			} else if stay {
				if fl&kop.SrRemember != 0 {
					s.remember(o) // gorge settleHandMove remembers a card whose entry was swallowed too
				}
				continue
			}
		}
		if z == kop.ZoneBattlefield {
			if host == NoSlot && s.cloneReturnPark(k, o, ep) {
				// the card waits in its zone for the answer (rerunMove), which
				// moves the cards from this one on
				n := copy(s.resArm().look[:], s.resArm().look[i:s.g.nlook])
				s.g.nlook = uint8(n)
				return
			}
			if host == NoSlot && s.entryParkFound(k, o, ep) {
				// the CR 616.1 entry-order ask, the card still in its zone; the
				// answer moves the cards from this one on (repl_entryorder.go)
				n := copy(s.resArm().look[:], s.resArm().look[i:s.g.nlook])
				s.g.nlook = uint8(n)
				return
			}
		}
		zz, bb := z, false
		if s.cmdZoneReplace(k, o, &zz, &bb) {
			// a CR 903.9b commander move: the cards from this one on wait in
			// their zone for the answer (zone_cmdzone.go)
			n := copy(s.resArm().look[:], s.resArm().look[i:s.g.nlook])
			s.g.nlook = uint8(n)
			return
		}
		from := s.detach(o)
		if zz == kop.ZoneBattlefield && k.gen != nil && k.gen.anyMayLimit {
			s.countMayPlayLand(k, o, from)
		}
		switch zz {
		case kop.ZoneBattlefield:
			hg := from != kop.ZoneLibrary
			if hg {
				s.handGraveArm(k) // WithCountersType$ on a hand/graveyard pick
			}
			s.enterOnto(host)
			armed := s.pickOverrideArm(k, in, z) // dirac/zone_pickoverride.go
			sl := s.enterFound(k, &eb, o, ep, fl&kop.SrTapped != 0, from, host)
			s.pickOverrideSettle(k, sl, armed)
			if s.g.pre.obj == o {
				s.g.pre = preAsk{}
			}
			if hg {
				s.g.enterCtr.n = 0
			}
			s.attachedTo(k, sl, host) // CR 303.4f: an Aura enters attached
			if fl&kop.SrAttacking != 0 {
				s.enterAttacking(k, sl, ep)
			}
			if fl&kop.SrRemember != 0 {
				s.remember(o) // RememberChanged$ (gorge settleHandMove's eventRemember)
			}
		case kop.ZoneLibrary:
			// a hand move with LibraryPosition$ -1 goes to the bottom
			// (gorge handLibraryTail -> libraryOrderPlacement bottom=true);
			// every other library destination stays on top
			bottom := from == kop.ZoneHand && in != nil && in.B.N&kop.SrHandBottom != 0
			s.placeFromK(k, o, kop.ZoneLibrary, bottom, from, false, false)
			if fl&kop.SrRemember != 0 {
				s.remember(o) // Shuffle$ False's library-to-library search, or a hand move's RememberChanged$
			}
		default:
			s.placeFromK(k, o, zz, bb, from, false, false)
			if fl&kop.SrRemember != 0 {
				s.remember(o) // a hand move's RememberChanged$
			}
			if z == kop.ZoneExile && from == kop.ZoneHand && s.prog(k)[s.res.pc].B.N == 1 {
				s.handExileLink(o) // until the source leaves (act_mayask.go)
			}
		}
		s.forgetFound(k, o)      // ForgetChanged$ (SrForgetChanged): the moved card leaves the remembered set
		s.imprintFound(k, o, zz) // Imprint$ (SrImprint): the moved card joins the chosen (library) or imprinted (hand) set
		if z == kop.ZoneBattlefield && s.parkEnterDefender(tailSearchEnter) {
			// the entry posed the CR 508.4 defender ask: the cards after it
			// stay where they are until it is answered, as they do behind an
			// as-enters ask
			s.g.nlook = uint8(copy(s.resArm().look[:], s.resArm().look[i+1:s.g.nlook]))
			return
		}
		if z == kop.ZoneBattlefield && s.entryLateTail(k, tailSearchEnter) {
			s.g.nlook = uint8(copy(s.resArm().look[:], s.resArm().look[i+1:s.g.nlook]))
			return // the re-ask that follows the entry (repl_entryorder.go)
		}
		if z == kop.ZoneBattlefield && i+1 < int(s.g.nlook) && s.parkTail(k, tailSearchEnter) {
			// the entered card queued an as-enters ask (a shock land's pay-life
			// election): gorge suspends the search there, so the cards after it
			// stay where they were until it is answered
			s.g.nlook = uint8(copy(s.resArm().look[:], s.resArm().look[i+1:s.g.nlook]))
			return
		}
		host = NoSlot // an Aura's host is for its own entry; the next card finds its own
	}
	s.g.nlook = 0
}

// payETBFoundGate is the pay-before-entering gate of one battlefield-bound found
// card (payETBEntry): on payETBPark the cards from look[i] on wait for the
// posed election's answer (repl_paybeforeetb.go), so the look is cut to them.
func (s *State) payETBFoundGate(k *prep, o Obj, ep uint8, i int, z kop.Zone, host Slot) int {
	if z != kop.ZoneBattlefield || host != NoSlot {
		return payETBNone
	}
	r := s.payETBEntry(k, o, ep)
	if r == payETBPark {
		n := copy(s.resArm().look[:], s.resArm().look[i:s.g.nlook])
		s.g.nlook = uint8(n)
	}
	return r
}

// enterFound puts one found card onto the battlefield: held in the batch
// when several enter together, else at once.
func (s *State) enterFound(k *prep, eb *entBatch, o Obj, ep uint8, tapped bool, from kop.Zone, host Slot) Slot {
	if s.g.nlook > 1 && host == NoSlot && s.g.entHost == 0 && !(s.g.pre.ordMid && s.g.pre.obj == o) {
		sl := s.enterHeld(k, eb, o, ep, tapped, from)
		if from == kop.ZoneGraveyard {
			s.fireLeavesGraveyardSelf(k, sl, o) // trig_leftgraveyard.go, as enter does
		}
		return sl
	}
	return s.enter(k, o, ep, tapped, from)
}

// --- dig ---

func (s *State) startDig(k *prep, in *kop.Instr) bool {
	q := s.eachPlayers(k, in.Obj)
	if in.Obj == kop.RefEachPlayer {
		// a Dig's Defined$ Player is the seat-order sweep, AliveFrom(0), not
		// AliveFrom(controller): the remember order it builds is the order
		// the chained Play's candidates carry (CastFreeIndex; Etali pair 99)
		q = s.aliveFrom(0)
	}
	if q.n == 0 {
		q = seatOne(s.res.e.ctrl)
	}
	single := q.n == 1
	s.res.left = 0 // the parked-tail marker (zone_parkedtail.go)
	take := int(in.B.N)
	if in.B.K != kop.VConst {
		take = s.value(k, in.B)
		if take < 0 {
			take = 0 // gorge effDig: a negative ChangeNum takes nothing, not the -1 "all" sentinel
		}
	}
	for i := uint8(0); i < q.n; i++ {
		p := q.s[i]
		pl := &s.pl[p]
		n := s.value(k, in.A)
		if n < 0 {
			n = 0 // gorge effDig: a negative DigNum looks at nothing (Jessica Jones with a negative power)
		}
		if n > pl.libLen() {
			n = pl.libLen()
		}
		if n > len(s.resArm().look) {
			s.capFull(StallLook) // loud: gorge digs them all (selfcast)
			n = len(s.resArm().look)
		}
		s.g.nlook = uint8(n)
		s.g.lookSel = 0
		s.g.pickP = p
		for i := 0; i < n; i++ {
			s.resArm().look[i] = pl.lib[int(pl.libLo)+i]
			s.resArm().lookOrig[i] = uint8(i)
		}
		if take == -1 && single && (in.C>>3)&kop.DigOptional != 0 && s.g.nlook > 0 && s.digHasPick(k) {
			// ChangeNum$ All beside Optional$ True (gorge effDig's
			// allOrNothing election): one yes/no, never a subset. Yes takes
			// every matching card; no leaves the looked-at window in place
			// and moves nothing (no rest placement, reveal or capture).
			s.res.ask, s.res.askP = raGenDigAllOpt, s.digChooser(k)
			return false
		}
		if take == -1 {
			// ChangeNum$ All: every matching card, not every looked-at
			// one (gorge effDig; Bloodline Shaman's chosen-type Dig)
			for i := 0; i < n; i++ {
				o := s.resArm().look[i]
				if s.matchCardGen(k, in.F, s.objs[o].card, s.objs[o].owner(), s.res.e.ctrl, o) {
					s.g.lookSel |= 1 << i
				}
			}
			if s.finishDigAt(k, single, false) && s.res.ask != raNone {
				// a taken card's as-enters ask or a commander's CR 903.9b
				// park stops the each-player loop here; the answer re-runs
				// this player's window (not the next player's)
				return false
			}
			continue
		}
		if take == -2 {
			take = n
		}
		s.g.pickLeft = uint8(take)
		if !single {
			panic("kernel: an each-player dig with a choice")
		}
		if n == 0 || take == 0 || !s.digHasPick(k) || s.digForced(k) {
			return !s.finishDig(k)
		}
		s.digBoundMax(k) // zone_each.go
		// the controller picks, whoever's library it is (gorge
		// digChooser: the resolving controller, CR 701.29a; Coral
		// Fighters looks at the defending player's library), or the
		// Choser$ the dig's W names (zone_digtoporder.go digChooser)
		s.res.ask, s.res.askP = raGenDig, s.digChooser(k)
		return false
	}
	return true
}

// heldPark keeps the outermost frame hr open across a park before a take:
// the entrants so far wait, enters checks held, for the cards entering after
// the answer, and the pass run again from it (finishDigAt sees batchHeld
// still set) fires them all at the dig's end (CR 603.6a). true: the frame is
// left open.
func (s *State) heldPark(hr holdRec) bool {
	if !hr.on || hr.h != 0 {
		return false
	}
	s.g.retTS = hr.ts
	return true
}

func (s *State) digHasPick(k *prep) bool {
	f := s.prog(k)[s.res.pc].F
	for i := 0; i < int(s.g.nlook); i++ {
		o := s.resArm().look[i]
		if s.g.lookSel&(1<<i) == 0 && s.matchCardGen(k, f, s.objs[o].card, s.objs[o].owner(), s.res.e.ctrl, o) && s.pickFits(k, f, o, true) {
			return true
		}
	}
	return false
}

// finishDig moves the picked looked-at cards to the dig's zone and the rest
// to its rest zone.
func (s *State) finishDig(k *prep) bool { return s.finishDigAt(k, true, false) }

// finishDigAt is finishDig; park: a taken card's queued as-enters ask
// suspends the dig, its tail (the rest's ordering and placement, or the
// arrange pose) running when the ask is answered (parkTail). It reports
// whether an ask is posed (raGenDigArrange, or the parked tail's
// raGenEnterAsk).
//
// resume: the run again from a parked tail that kept the entrants' enters
// checks held (tailDigEnterH), so they fire with the cards entering after the
// answer, once the whole dig is done, as gorge's one zone batch does.
func (s *State) finishDigAt(k *prep, park, resume bool) bool {
	in := &s.prog(k)[s.res.pc]
	p := s.g.pickP
	pl := &s.pl[p]
	n := int(s.g.nlook)
	// A commander's CR 903.9b park carries the look index it stopped at: the
	// answer re-runs the take loop from that card, so cards it already took
	// (and a library destination has already placed) are not taken twice
	// (CR 400.7 would make them new objects). moveFoundAns truncates instead;
	// a dig's rest ordering still needs the whole window.
	start := 0
	if pre := &s.g.pre; pre.kind == akCmdZone && (pre.state == preCmdZoneMove || pre.state == preCmdZoneCmd) {
		start = int(pre.val)
	}
	z := kop.Zone(in.C & 7)
	fl := in.C >> 3
	rz := kop.Zone(fl & 7)
	if k.gen != nil && k.gen.anyBatch {
		defer s.batchClose(s.batchOpen()) // gorge effDig: one zone batch (trig_oneormore.go)
	}
	var hr holdRec
	deferred := false // a parked tail keeps the entrants' checks held for the answer
	if z == kop.ZoneBattlefield {
		// gorge effDig's zone batch: the taken cards enter together (CR 603.6a)
		if resume || s.g.batchLatch&batchHeld != 0 {
			// resume, or a pass run again from the answer to a park before
			// a take (heldPark), which left the frame open
			hr = holdRec{on: true, ts: s.g.retTS}
		} else {
			hr = s.holdEntries()
		}
		defer func() {
			if !deferred {
				s.holdClose(k, hr)
			}
		}()
	}
	arranges := digArranges(n, s.g.lookSel, rz, fl)
	cmdPick := -1
	if (z == kop.ZoneHand || z == kop.ZoneLibrary) && s.cfg&cfgCommander != 0 {
		for i := 0; i < n; i++ {
			o := s.resArm().look[i]
			if s.g.lookSel&(1<<i) != 0 && s.cmdZoneCommander(o) {
				cmdPick = i
				break
			}
		}
	}
	if arranges || z == kop.ZoneBattlefield || cmdPick >= 0 {
		// the taken cards move one at a time with the rest still on top; one
		// entering the battlefield is asked its as-enters choice in the library
		// (gorge's parked entry), and this runs again from the answer
		for i := start; i < n; i++ {
			o := s.resArm().look[i]
			if s.g.lookSel&(1<<i) == 0 || s.objs[o].zone != kop.ZoneLibrary {
				continue
			}
			if z == kop.ZoneBattlefield && park && s.cloneReturnPark(k, o, s.objs[o].owner()) {
				deferred = s.heldPark(hr)
				return true
			}
			if z == kop.ZoneBattlefield && park && s.entryParkDig(k, o, p) {
				deferred = s.heldPark(hr)
				return true // the CR 616.1 entry-order ask, the card still in the library (repl_entryorder.go)
			}
			if z == kop.ZoneBattlefield && park && s.digAuraPark(k, o, p) {
				deferred = s.heldPark(hr)
				return true // CR 303.4f: the Aura waits in the library for its controller's choice of what it enchants
			}
			if z == kop.ZoneBattlefield && park && s.digAuraPlayerPark(k, o, p) {
				deferred = s.heldPark(hr)
				return true // CR 303.4f: an Enchant:Player Aura waits for its controller's choice of seat
			}
			if z == kop.ZoneBattlefield && s.digAuraStays(k, o, p) {
				s.g.lookSel &^= 1 << i // CR 303.4g: an Aura with nothing to enchant stays in the library with the rest
				continue
			}
			if z == kop.ZoneBattlefield && s.digAuraPlayerStays(k, o, p) {
				s.g.lookSel &^= 1 << i // CR 303.4g: an Enchant:Player Aura with no seat stays with the rest
				continue
			}
			zz, bb := z, false
			if s.cmdZoneReplace(k, o, &zz, &bb) {
				deferred = s.heldPark(hr)
				// resume the take loop at this card after the answer
				s.g.pre.val = objWord(uint8(i))
				return true // a CR 903.9b commander move parked before it happens
			}
			s.detach(o)
			s.digTake(k, o, zz, fl)
			if s.g.pre.obj == o {
				s.g.pre = preAsk{}
			}
			if z == kop.ZoneBattlefield && park && s.entryLateTail(k, tailDigEnter) {
				return true // the re-ask that follows the entry (repl_entryorder.go)
			}
			if z == kop.ZoneBattlefield && park && i+1 < n && s.g.lookSel>>(i+1) != 0 && s.parkTail(k, tailDigEnter) {
				if hr.h == 0 {
					s.res.left, s.g.retTS, deferred = tailDigEnterH, hr.ts, true
				}
				return true
			}
		}
	}
	if arranges {
		// "the rest on the bottom in any order": the rest stay on top while their
		// owner orders them, one pick per card, each going to the bottom in pick
		// order (gorge's dig_arrange, a full permutation)
		if park && s.parkTail(k, tailDigArrange) {
			return true
		}
		s.res.ask, s.res.askP = raGenDigArrange, s.digArrangeAsker(k)
		return true
	}
	if z == kop.ZoneBattlefield {
		// a taken card's queued as-enters ask suspends the dig with the rest
		// still in the library, as gorge's parked effect has them
		if park && s.parkTail(k, tailDig) {
			if hr.h == 0 {
				s.res.left, s.g.retTS, deferred = tailDigH, hr.ts, true
			}
			return true
		}
		s.digRestAside(n)
		s.finishDigTail(k)
		return false
	} else if cmdPick >= 0 {
		// a picked commander was moved one card at a time above; the rest go
		// where the dig's rest zone says; the picks may already sit on top, so
		// the rest come out by identity, not by advancing the window
		s.digRestOut(n)
		s.finishDigTail(k)
		return false
	} else {
		for i := 0; i < n; i++ {
			s.touch(s.resArm().look[i])
			s.objs[s.resArm().look[i]].zone = kop.ZoneNone
		}
		pl.libLo += uint8(n)
		for i := 0; i < n; i++ {
			if s.g.lookSel&(1<<i) != 0 {
				s.digTake(k, s.resArm().look[i], z, fl)
			}
		}
	}
	if park && s.parkTail(k, tailDig) {
		return true
	}
	s.finishDigTail(k)
	return false
}

// digAuraHost is the one permanent a taken Aura o enters enchanting when it
// has exactly one legal host (CR 303.4f); NoSlot for any other card, and for
// two or more hosts, whose controller's choice the dig does not pose yet.
func (s *State) digAuraHost(k *prep, o Obj, p uint8) Slot {
	if s.g.pre.obj == o && s.g.pre.kind == akEnchant && s.g.pre.state == preDigEnchantDone {
		return Slot(s.g.pre.val) // the answered choice among two or more hosts
	}
	c := s.objs[o].card
	if k.gen == nil || k.cards[c].types&kop.TAura == 0 || k.t.Cards[c].Enchant.Kind != kop.TgtObject {
		return NoSlot
	}
	var buf [MaxOptions]TCode
	if s.enchantCands(k, c, p, &buf) != 1 {
		return NoSlot
	}
	return s.objs[buf[0]].slot
}

// digAuraPark poses the enchant election of a taken Aura with two or more
// legal hosts (gorge's auraEntryGate asks before the move folds): the card waits
// in the library with the rest, and the answer runs the dig again from it.
//
//go:noinline
func (s *State) digAuraPark(k *prep, o Obj, p uint8) bool {
	c := s.objs[o].card
	if k.gen == nil || !s.res.active || s.g.pre.state != 0 || s.res.ask != raNone ||
		k.cards[c].types&kop.TAura == 0 || k.t.Cards[c].Enchant.Kind != kop.TgtObject {
		return false
	}
	var buf [MaxOptions]TCode
	if s.enchantCands(k, c, p, &buf) < 2 {
		return false
	}
	s.g.pre = preAsk{obj: o, kind: akEnchant, state: preDigEnchant}
	s.res.ask, s.res.askP = raGenRetChoice, p
	return true
}

// digAuraStays reports whether taken card o is an Aura with no legal host
// (CR 303.4g), which cannot enter.
func (s *State) digAuraStays(k *prep, o Obj, p uint8) bool {
	c := s.objs[o].card
	if k.gen == nil || k.cards[c].types&kop.TAura == 0 || k.t.Cards[c].Enchant.Kind != kop.TgtObject {
		return false
	}
	var buf [MaxOptions]TCode
	return s.enchantCands(k, c, p, &buf) == 0
}

// playerEnchCands lists the seats a taken Enchant:Player Aura may enter
// enchanting (gorge auraEnchantCandidates' player arm, the printed
// Enchant:Player / Enchant:Opponent word): living seats in seat order
// passing the Enchant filter's controller half — CtrlOpp excludes the
// entering controller, matching the word (the corpus word pairs
// Player|ValidTgts Player and Opponent|ValidTgts Opponent, so the folded
// ValidTgts filter carries the keyword's scope). Not targeting, so no
// hexproof or shroud is consulted (CR 303.4f); protection is (CR 702.16c),
// but the kernel has no player-keyword protection arm to consult. out
// receives seats.
func (s *State) playerEnchCands(k *prep, c CardID, p uint8, out *[MaxOptions]uint8) int {
	var ctrl kop.CtrlSel
	if f := k.t.Cards[c].Enchant.Filter; f != 0 {
		ctrl = k.t.Filters[f].Ctrl
	}
	n := 0
	for seat := uint8(0); seat < s.nSeats(); seat++ {
		if s.out(seat) {
			continue
		}
		switch ctrl {
		case kop.CtrlYou:
			if seat != p {
				continue
			}
		case kop.CtrlOpp:
			if seat == p {
				continue
			}
		}
		out[n] = seat
		n++
	}
	return n
}

// digAuraPlayerStays reports whether taken card o is an Enchant:Player Aura
// with no seat to enchant (CR 303.4g), which cannot enter.
func (s *State) digAuraPlayerStays(k *prep, o Obj, p uint8) bool {
	c := s.objs[o].card
	if k.gen == nil || k.cards[c].types&kop.TAura == 0 || k.t.Cards[c].Enchant.Kind != kop.TgtPlayer {
		return false
	}
	var buf [MaxOptions]uint8
	return s.playerEnchCands(k, c, p, &buf) == 0
}

// digAuraPlayerPark poses the seat election of a taken Enchant:Player Aura
// with two or more candidates, the twin of digAuraPark (the card waits in
// the library with the rest; the answer runs the dig again from it).
//
//go:noinline
func (s *State) digAuraPlayerPark(k *prep, o Obj, p uint8) bool {
	c := s.objs[o].card
	if k.gen == nil || !s.res.active || s.g.pre.state != 0 || s.res.ask != raNone ||
		k.cards[c].types&kop.TAura == 0 || k.t.Cards[c].Enchant.Kind != kop.TgtPlayer {
		return false
	}
	var buf [MaxOptions]uint8
	if s.playerEnchCands(k, c, p, &buf) < 2 {
		return false
	}
	s.g.pre = preAsk{obj: o, kind: akEnchant, state: preDigEnchPlayer}
	s.res.ask, s.res.askP = raGenRetChoice, p
	return true
}

// digAuraPlayerHost is the one seat a taken Enchant:Player Aura enters
// enchanting when it has exactly one candidate, or the answered seat among
// two or more (digAuraPlayerPark); ok false for any other card, and for two
// or more unanswered candidates (whose choice the dig does not pose yet).
func (s *State) digAuraPlayerHost(k *prep, o Obj, p uint8) (uint8, bool) {
	if s.g.pre.obj == o && s.g.pre.kind == akEnchant && s.g.pre.state == preDigEnchPlayerDone {
		return uint8(s.g.pre.val), true // the answered choice among two or more seats
	}
	c := s.objs[o].card
	if k.gen == nil || k.cards[c].types&kop.TAura == 0 || k.t.Cards[c].Enchant.Kind != kop.TgtPlayer {
		return 0, false
	}
	var buf [MaxOptions]uint8
	if s.playerEnchCands(k, c, p, &buf) != 1 {
		return 0, false
	}
	return buf[0], true
}

// digRestAside takes the n looked-at cards a battlefield dig did not take
// out of the library window, ahead of finishDigTail placing them.
func (s *State) digRestAside(n int) {
	pl := &s.pl[s.g.pickP]
	for i := 0; i < n; i++ {
		if s.g.lookSel&(1<<i) == 0 {
			s.touch(s.resArm().look[i])
			s.objs[s.resArm().look[i]].zone = kop.ZoneNone
			pl.libLo++
		}
	}
}

// digRestOut takes the looked-at cards a dig did not take out of the library
// by identity, for a dig whose taken cards were already placed (possibly back
// on top of the library).
func (s *State) digRestOut(n int) {
	pl := &s.pl[s.g.pickP]
	for i := 0; i < n; i++ {
		o := s.resArm().look[i]
		if s.g.lookSel&(1<<i) == 0 && s.objs[o].zone == kop.ZoneLibrary {
			s.touch(o)
			pl.libRemove(o)
			s.objs[o].zone = kop.ZoneNone
		}
	}
}

// --- choose each type (Liliana) ---

func (s *State) startChooseEach(k *prep, in *kop.Instr) bool {
	s.g.nchosen = 0
	s.g.pickLeft = 0
	s.g.pickZ = 0
	return !s.nextChooseEach(k, in)
}

// chooseEachHas reports whether the permanent in slot sl is a candidate of
// type t: a permanent of that type, a nonland one when the pool is
// Choices$ Permanent.nonLand (kop.ChooseEachNonLand: Cataclysmic Gearhulk
// leaves an artifact land out of its artifact group).
func (s *State) chooseEachHas(k *prep, sl Slot, t kop.TypeMask, nonLand bool) bool {
	ty := s.typesGen(k, sl)
	return ty&t != 0 && !(nonLand && ty&kop.TLand != 0)
}

// nextChooseEach poses the next (player, type) pair with candidates; false
// when done. The walk is chooser-major, type-minor (gorge effChooseCard's
// flat chooser*groups+group cursor): every player in in.Obj, in
// AliveFrom(controller) order, picks for each type of the op's mask (A; 0 is
// all six, the ChooseEach$ spelling of Liliana, Dreadhorde General) in the
// ChooseEach$ order, which chooseEachTypes spells.
func (s *State) nextChooseEach(k *prep, in *kop.Instr) bool {
	mask := kop.TypeMask(in.A.N)
	nonLand := in.C&kop.ChooseEachNonLand != 0
	q := s.eachPlayers(k, in.Obj)
	for ; s.g.pickLeft < q.n; s.g.pickLeft, s.g.pickZ = s.g.pickLeft+1, 0 {
		p := q.s[s.g.pickLeft]
		if p == 255 || s.out(p) {
			continue
		}
		s.g.pickP = p
		for ; int(s.g.pickZ) < len(chooseEachTypes); s.g.pickZ++ {
			t := chooseEachTypes[s.g.pickZ]
			if mask != 0 && mask&t == 0 {
				continue
			}
			for m := s.ctrlM[p]; m.any(); m = m.rest() {
				if s.chooseEachHas(k, m.first(), t, nonLand) {
					s.res.ask, s.res.askP = raGenChooseEach, p
					return true
				}
			}
		}
	}
	return false
}

// cardCands lists (into d, or just counts) the objects matching f in its
// zone (battlefield for ZoneNone).
func (s *State) cardCands(k *prep, f kop.FilterID, p uint8, d *Decision) int {
	return s.cardCandsBase(k, f, p, p, d)
}

// chooseCardBase is the ctrl base a ChooseCard ask's pool is matched
// against: the asking player, except the chosen-player chooser (Obj
// RefEachOpponent), whose pool gorge matches against the resolving
// controller (gorge cardChoices' activator perspective, cardChoicesIn — the
// same read interp_gen's OpChooseCard case applies).
func (s *State) chooseCardBase(obj kop.Ref, askP uint8) uint8 {
	if obj == kop.RefEachOpponent {
		return s.res.e.ctrl
	}
	return askP
}

// chooseCardOptions builds a ChooseCard ask's options: the counted and
// each-player forms match the pool from the activator (gorge cardChoicesIn),
// a counted pick never offers an earlier answer twice, and an up-to pick ends
// with Done.
func (s *State) chooseCardOptions(k *prep, pc, askP uint8, d *Decision) {
	in := &s.prog(k)[pc]
	if in.Op == kop.OpRepeatEach && in.C&kop.RepeatEachOrder != 0 {
		s.eachOrderOptions(k, d) // act_eachorder.go
		return
	}
	d.Sub = ChGenChooseCard
	c := in.C
	if c == chooseAttachPick || c == chooseAttachPickOpt {
		s.attachPickOptions(k, d, pc, askP) // tgt_attachpick.go
		return
	}
	if c == chooseAttachDest {
		s.attachDestScan(k, pc, askP, d) // tgt_attachdest.go
		return
	}
	if c == choosePutCounterPick {
		d.Sub = ChGenBolster // gorge's counter_pick
	}
	if c == chooseFaceDownPick {
		d.Sub = ChGenFaceDownPick // gorge's face_down_choice pick (CR 701.58a)
	}
	if c == chooseCopyPick || c == choosePopulatePick {
		d.Sub = ChGenCopyPick // gorge's copypermanent_choice pick (copy_picked.go)
	}
	base := s.chooseCardBase(in.Obj, askP)
	if c == kop.ChooseCardEach || c == kop.ChooseCardActivatorBase ||
		c == kop.ChooseCardAmount || c == kop.ChooseCardAmountOpt {
		base = s.res.e.ctrl
	}
	// ChooseCardEachAmount keeps the asker as the base: its filter's YouCtrl
	// is the chooser's own objects (ControlledByPlayer$ Chooser)
	s.cardCandsBaseEx(k, in.F, askP, base, d, c == kop.ChooseCardAmount || c == kop.ChooseCardAmountOpt || c == kop.ChooseCardEachAmount)
	if c == 1 || c == chooseLibUpTo || c == kop.ChooseCardAmountOpt {
		d.add(MakeAction(AkDone, 0, 0, 0)) // up to one (gorge choiceBounds Min 0)
	}
}

// cardCandsBase is cardCands with the ctrl base the filter's You reads are
// matched against (chooseCardBase's rule).
func (s *State) cardCandsBase(k *prep, f kop.FilterID, p, ctrl uint8, d *Decision) int {
	return s.cardCandsBaseEx(k, f, p, ctrl, d, false)
}

// cardCandsBaseEx is cardCandsBase with excl dropping this pick's earlier
// answers (a counted ChooseCard never offers a card twice).
func (s *State) cardCandsBaseEx(k *prep, f kop.FilterID, p, ctrl uint8, d *Decision, excl bool) int {
	n := 0
	z := k.t.Filters[f].Zone
	add := func(o Obj) {
		if excl && s.inSet(&s.g.chosen, s.g.nchosen, o) {
			return
		}
		n++
		if d != nil {
			d.add(MakeAction(AkChoose, TCode(o), 0, 0))
		}
	}
	if z == kop.ZoneNone || z == kop.ZoneBattlefield {
		// A creature that crewed or saddled the resolving source this turn
		// (F2CrewedSrc: Fortune, Loyal Steed's "up to one creature that
		// saddled it") is relative to the source, which no other pick reads.
		src := NoSlot
		if chainFlags2(k.t, f)&kop.F2CrewedSrc != 0 || chainHasOther(k.t, f) {
			// FOther ("another creature you control", Wicked Guardian)
			// excludes the resolving source, as gorge's Other does
			src = s.objRef(k, kop.RefSelf) // filter_combatwords.go
		}
		for m := s.occ; m.any(); m = m.rest() {
			sl := m.first()
			if s.matchPermGen(k, f, sl, ctrl, src, layerFull) {
				add(s.perms[sl].obj)
			}
		}
		return n
	}
	if z == kop.ZoneLibrary {
		return s.libWindowCands(k, f, p, d) // zone_optionalmoves.go
	}
	for pp := uint8(0); pp < s.nSeats(); pp++ {
		if s.out(pp) {
			continue
		}
		pl := &s.pl[pp]
		var list []Obj
		switch z {
		case kop.ZoneExile:
			list = pl.exile[:pl.exileN]
		case kop.ZoneGraveyard:
			list = pl.grave[:pl.graveN]
		case kop.ZoneHand:
			list = pl.hand[:pl.handN]
		}
		for _, o := range list {
			if !s.pickOtherBarred(k, f, o) && s.matchCardGen(k, f, s.objs[o].card, pp, ctrl, o) {
				add(o)
			}
		}
	}
	return n
}

// paySubCounterAny settles a resolution PaySubCounter whose kind is
// CtrAll (RemoveAnyCounter<N/Any/CARDNAME>): one kind unasked, several
// kinds asked one unit at a time (gorge trigger_cost_subcounter.go
// subCounterKindAsk).
func (s *State) paySubCounterAny(k *prep, sl Slot) {
	if sl == NoSlot {
		s.payDone(k, false)
		return
	}
	pp := &s.perms[sl]
	if permCtrN(s, pp, int(kop.CtrAll)) < int(s.g.pickLeft) {
		s.payDone(k, false)
		return
	}
	first, n := 0, 0
	var held ctrHeld
	for _, c := range held[:pp.heldKinds(s, &held)] {
		if kop.IsCounterKind(int(c)) {
			if n == 0 {
				first = int(c)
			}
			n++
		}
	}
	if n == 0 {
		s.payDone(k, false)
		return
	}
	if n == 1 {
		s.touchSl(sl)
		pp.seeCtr(s)
		s.subCtrFire(k, sl, first, int(s.g.pickLeft)) // trig_counterremoved.go
		s.g.pickLeft = 0
		s.payDone(k, true)
		return
	}
	s.g.pickZ = kop.PaySubCounter
	s.res.ask = raGenPayPick
}

// applyPaySubCounterPick removes one unit of the chosen kind and asks again
// while several kinds remain.
func (s *State) applyPaySubCounterPick(k *prep, a Action) {
	sl := s.resSrcSlot(k)
	kind := int(a.Mode())
	if sl == NoSlot || s.perms[sl].ctrN(s, kind) == 0 {
		s.payDone(k, false)
		return
	}
	pp := &s.perms[sl]
	s.touchSl(sl)
	pp.seeCtr(s)
	s.subCtrFire(k, sl, kind, 1) // trig_counterremoved.go
	s.g.pickLeft--
	if s.g.pickLeft == 0 {
		s.payDone(k, true)
		return
	}
	s.paySubCounterAny(k, sl)
}

// resSrcSlot is the resolving entry's source permanent's slot (NoSlot when
// it is not on the battlefield or is no longer the object the entry came
// from).
func (s *State) resSrcSlot(k *prep) Slot {
	return s.objRef(k, kop.RefSelf)
}

// resSrcSlotStanding is resSrcSlot without the object-version pin: the slot
// of the source object as it stands on the battlefield. Only the Sacrifice
// op's candidate filter reads it (interp.go OpSacrifice and its raSacrifice
// pick), where gorge's Self predicate is `o.ID == src` with the zone check
// only (engine/effects/filter.go:178) and never the source incarnation. So a
// printed trigger's "sacrifice CARDNAME" (Hellspark Elemental's end step)
// still finds the card that left and returned to the battlefield while the
// trigger waited (CR 112.7a: the ability's source is the object, a leaves
// case is the zone check's). Every other reader (offers, cost affordability,
// targets, counters, bounce) keeps resSrcSlot's pin, where gorge stamps the
// incarnation (engine/events/apply_trigger.go, counters_put.go,
// zone_change.go).
func (s *State) resSrcSlotStanding() Slot {
	o := s.objRefObj(kop.RefSelf)
	if o == NoObj {
		return NoSlot
	}
	ob := &s.objs[o]
	if ob.zone != kop.ZoneBattlefield {
		return NoSlot
	}
	return ob.slot
}

// digTake moves a taken (looked-at, now zoneless) card to the dig's zone.
func (s *State) digTake(k *prep, o Obj, z kop.Zone, fl int16) {
	p := s.g.pickP
	pl := &s.pl[p]
	if fl&kop.DigRemember != 0 {
		s.remember(o)
	}
	if s.digImprintMarked(k) {
		s.imprint(o) // Dig Imprint$ (zone_digimprint.go)
	}
	switch {
	case z == kop.ZoneBattlefield:
		host := s.digAuraHost(k, o, p)
		seat, ok := s.digAuraPlayerHost(k, o, p) // an Enchant:Player Aura's seat (digAuraPlayerPark's answered one)
		s.enterOnto(host)
		sl := s.enterMoved(k, o, p, fl&kop.DigTapped != 0, kop.ZoneLibrary)
		if ok {
			s.attachPlayer(k, sl, seat) // CR 303.4f: an Enchant:Player Aura put onto the battlefield enters attached to its seat
		} else {
			s.attachedTo(k, sl, host) // CR 303.4f: an Aura put onto the battlefield enters attached
		}
	case z == kop.ZoneLibrary:
		if p := &s.g.pre; p.kind == akCmdZone && p.obj == o && p.state == preCmdZoneOK {
			*p = preAsk{} // the answered CR 903.9b move lands here, not through placeFromK
		}
		s.objs[o].zone = kop.ZoneLibrary
		s.objs[o].ver++
		if fl&kop.DigTakeToTop != 0 {
			pl.libTop(o)
		} else {
			pl.libBottom(o)
		}
	default:
		s.placeFromK(k, o, z, false, kop.ZoneLibrary, false, false)
		if fl&kop.DigFaceDown != 0 && z == kop.ZoneExile {
			exiler := s.res.e.ctrl
			if fl&kop.DigExilerOther != 0 {
				exiler = s.targetedExiler(exiler) // DefinedExiler$ Targeted: the targeted player exiled it
			}
			s.faceDownExile(o, s.res.e.obj, exiler) // zone_exilefacedown.go
		}
	}
}

// branchPayable: branch b of the ChooseBranch being resolved does not start
// with an unless / if-you-do cost p can't pay (gorge offers only the
// choices whose UnlessCost is payable: genericChoiceAvailable).
func (s *State) branchPayable(k *prep, b uint8, p uint8) bool {
	prog := s.prog(k)
	if prog[s.res.pc].C == 1 {
		return true // VillainousChoice's every-choice KModes (kgen lower_villainous.go)
	}
	for i := int(s.res.pc) + 1; i < len(prog); i++ {
		in := &prog[i]
		if in.Op != kop.OpBranch || uint8(in.C) != b {
			continue
		}
		if i+1 >= len(prog) {
			return true
		}
		n := &prog[i+1]
		if n.Op != kop.OpUnlessPaid && n.Op != kop.OpIfPaid && n.Op != kop.OpUnlessSwitched {
			return true
		}
		return s.unlessInstrPayable(k, n, p)
	}
	return true
}

// pileMove moves a still-revealed library card o of a two-pile split to
// zone z.
func (s *State) pileMove(o Obj, z kop.Zone) {
	if s.objs[o].zone != kop.ZoneLibrary {
		return
	}
	from := s.detach(o)
	s.placeFrom(o, z, false, from, false, false)
}

// targetedExiler is DefinedExiler$ Targeted: the resolving entry's first
// player target (gorge's Targeted reads the targets' players in order). At
// two seats it is the controller's opponent, the one player it can target.
func (s *State) targetedExiler(ctrl uint8) uint8 {
	if s.duel() {
		return s.nextSeat(ctrl)
	}
	for i := range s.res.e.tgt {
		if t := s.tgtCode(i); isPlayerTarget(t) {
			return CodeSeat(t)
		}
	}
	return s.nextSeat(ctrl)
}

// searchEnds finishes a search on Done, and stalls an any-number search
// (Trench Gorger) past the look window: gorge keeps taking picks.
func (s *State) searchEnds(k *prep, a Action) bool {
	if a.Kind() == AkDone {
		s.finishSearch(k)
		return true
	}
	if int(s.g.nlook) != len(s.resArm().look) {
		return false
	}
	s.capFull(StallLook)
	return true
}

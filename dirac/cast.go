package dirac

import (
	"github.com/adams-shaun/gorge/dirac/kop"
	"math/bits"
)

// Putting a spell or ability on the stack (CR 601.2 / 602.2, gorge
// cast_begin.go continueCast then cast_commit.go payCast), one program per
// entry kind (buildProgram): the entry goes on the stack first (pushCast /
// pushActivation), then a spell's modes and either-or cost, the tap-X
// election, X, the hybrid pips, the targets and their division, the mana
// abilities (the planner's sources tapped into the pool, mana.go), the cost
// objects (sacrifice, counter removal, discard), and payment. A triggered
// ability is pushed first and then asks its targets (gorge trigger_queue.go
// pushTrigger).

// Face-down casts: AkCast mode bit 7 (warp uses 5 and 6). The family is
// read from the card; the stack entry stores kop's family values in mode
// bits 0..1 with seFaceDown, and ab = 255 (no printed spell ability).
const castFaceDown uint8 = 1 << 7

func (s *State) beginCast(k *prep, o Obj, mode uint8, tgt uint8) {
	ob := &s.objs[o]
	p := s.prio
	c := ob.card
	if int(o) < len(s.cold.mkObj) {
		s.cold.mkObj[o] = 0 // a card cast again starts with no payments (CR 702.43; kw_multikicker.go)
	}
	s.clearPaidN(o)
	s.clearKickAlt(o)
	if sel := kickAltSelOf(tgt); sel != 0 {
		s.setKickAlt(o, sel) // the two-alternative Kicker's selection: the byte the kicked N filters, Count$TimesKicked and the build's pricing read (kw_kickalt.go)
	}
	var fl uint8
	if mode&1 != 0 { // seat-ok: a cast-mode bit
		fl |= sfKicked
	}
	esc := escapeCast(k, c, mode, tgt) || s.g.escapeCast // a printed escape cast, or the target byte's granted escape (kw_escape.go)
	s.g.escapeCast = false
	mayhem := mayhemCast(k, c, mode) && !esc // a graveyard cast that is no flashback (kw_mayhem.go)
	if k.gen != nil && k.gen.anyAftermath {
		fl |= s.aftermathCastFlags(k, o, c, mode) // exiled leaving the stack (face_aftermath.go)
	}
	retrace := mode&2 != 0 && !mayhem && tgt == retraceTgt && (k.t.Cards[c].Retrace || s.retraceLive(k, o)) // kw_retrace.go, kw_offkwgrant.go
	if mode&2 != 0 && !mayhem && !esc && !retrace {
		fl |= sfFlashback
		if two, _, g := s.fbInstances(k, p, o); two && g {
			fl |= sfFbGranted // the granted instance (fbInstances)
		}
		if k.gen != nil && s.g.altCast && (k.cards[c].kw&kop.KwFlashback != 0 || k.t.Cards[c].BeamMeUp) {
			fl |= sfFbGranted // a beam me up cast's mana cost, or a flashback grant's
		}
	}
	e := stackEntry{kind: seSpell, obj: o, srcVer: ob.ver, card: c, ab: spellAb(k, c), ctrl: p, flags: fl, trigObj: NoObj}
	if k.gen != nil && k.gen.anyCastBF && k.t.Cards[c].CastBF != 0 {
		// Count$LastStateBattlefieldWithFallback:
		// freeze the count the moment the spell reaches the stack, before
		// targets, divisions and costs (CR 601.2a; gorge castBattlefieldEvent):
		// a permanent a cost then sacrifices still counts (value_castbattlefield.go)
		e.trigMV = objWord(s.castBFLiveCount(k, p, NoSlot, k.t.Cards[c].CastBF))
	}
	if mayhem {
		e.trigPl = trigPlMayhem
	}
	if esc {
		e.trigPl = trigPlEscape // the printed or granted escape cost (CR 702.138a; kw_escape.go)
	}
	if retrace {
		e.trigPl = trigPlRetrace // the retrace cast's pick cost (kw_retrace.go)
		if !k.t.Cards[c].Retrace {
			RetraceGrantStats.Casts.Add(1) // a StatRetraceGrant retrace (kw_offkwgrant.go)
		}
	}
	e.trigPl = s.miracleCastPl(k, o, mode, tgt, e.trigPl) // priced at the miracle cost from here on (kw_miracle.go)
	if mode&castFaceDown != 0 {
		e.ab = 255
		fam := k.t.Cards[c].MorphFamily
		if fam == 0 {
			fam = kop.MorphMorph
		}
		e.mode = seFaceDown | fam
	}
	if k.gen != nil {
		// warp provenance (CR 702.185a; kw_warp.go): a hand warp is
		// exiled at the next end step, a recast is not warped again
		if mode == castAirbend {
			mode, e.trigPl = castWarpRecast, trigPlAirbend // act_airbend.go
		}
		if mode&castWarp != 0 {
			e.mode |= modeWarped
			if s.g.warpGrant {
				e.trigPl = trigPlWarpG // the grant's warp instance (kw_warpgrant.go)
			}
		}
		s.g.warpGrant = false
		if mode&castWarpRecast != 0 {
			e.mode |= modeWarpRecast
		}
		if s.g.impCast && ob.zone == kop.ZoneExile {
			e.trigPl = trigPlForetold // the foretold cast from exile (kw_foretell.go)
			s.g.impCast = false
		}
		if s.g.impCast {
			if k.t.Cards[c].CleaveAb != 0 {
				e.ab = k.t.Cards[c].CleaveAb - 1 // the cleaved cast: its own text (kw_cleave.go)
			} else if k.t.Cards[c].HasSurge {
				e.mode |= modeImpended // the surged cast (kw_surge.go: the bit reads as surged on a HasSurge card)
			} else if k.t.Cards[c].HasOverload {
				e.mode |= modeImpended // the overloaded cast (kw_overload.go: the bit reads as overloaded on a HasOverload card)
			} else if k.t.Cards[c].HasEvoke {
				e.spc |= spcEvoked // the evoked cast (kw_evoke.go)
			} else if k.t.Cards[c].HasDash || k.t.Cards[c].HasBlitz {
				e.mode |= modeImpended // the dashed or blitzed cast (kw_dash.go, kw_blitz.go: the bit reads as such on a HasDash or HasBlitz card)
			} else {
				e.mode |= modeImpended // kw_impending.go
			}
			s.g.impCast = false
		}
		if k.anyRoom {
			if mode&castFace != 0 && roomDef(k, c) {
				e.mode |= modeRoomAlt // its reversal turns the card back (face_rooms.go)
			}
			roomCastStat(k, c, mode)
		}
	}
	*s.bld() = build{e: e}
	s.takeAltCast(k, c, mode) // cast_altfree.go
	s.bld().e.tgt = noTargets
	s.bld().stage = stageFirst[seSpell]
	s.ctl = ctlBuild
	if k.gen != nil && k.gen.anyConvoke && mode&3 == 0 && s.tapPays(k, p, c, o, ob.zone == kop.ZoneHand) {
		if _, planned := s.plannedCastCostOf(k, p, o, mode, false, false); planned {
			if s.improviseLiftedFrom(k, p, c, o, ob.zone == kop.ZoneHand, plainCastZone(ob.zone)) {
				s.bld().impPlan = true // (bflTargetPaid once shared its bit with the retired bflDefeatCast)
			} else {
				s.bld().bfl |= bflTargetPaid
			}
		}
	}
	// a cast only a typed permission allows (Muldrotha's per-type statics,
	// gorge's MayPlayPerm) has no planned payment: gorge always lowers it
	// (rules payment_plan.go: "a typed MayPlayText$ permission carries a
	// MayPlayPerm and stays withheld"). Read before the permission is spent.
	typed := s.cfg&(cfgGorgeLowering|cfgGorgeAutopay) != 0 && mode&castMayPlay != 0 && mode&castFree == 0 && !s.FeatMayPlayUntyped(p, o)
	if s.bld().xPlan = s.autopayXPlan(k, p, o, c, mode, ob.zone); s.bld().xPlan { // read before the card leaves its zone
		s.bld().xPlanMana = xZeroMana(s.buildCost(k))
	}
	if k.gen != nil {
		s.bld().fbGrants = s.fbGrants(k, o)
		s.castFlagsGenTgt(k, o, mode, tgt)
		if k.gen.anyMayRaise && s.mayRaiseLifeOwed(k) {
			typed = true // a life raise is no cost the planner prices ("cost:life"): lowered like a typed permission (cost_mayplayraise.go)
		}
	}
	n0 := s.npend
	if e.trigPl == trigPlMiracle {
		// a miracle cast begun as its trigger resolves has no payment
		// witness: gorge pays it through the mana window, and a cost the
		// window cannot finish reverses the cast (kw_miracle.go)
	} else if (fl&sfKicked != 0 || k.gen != nil && (k.gen.anySurge && s.bld().e.surged(k) || k.gen.anyCleave && s.bld().e.cleaved(k) || k.gen.anyBlitz() && s.bld().e.blitzed(k))) && k.t.Cards[c].Cost.X == 0 && k.t.Cards[c].OptWaterbend == 0 && !kickerXCast(&k.t.Cards[c], fl) {
		// (an optional waterbend cast taps nothing here: its window pays after
		// the picks, manaStep's waterbendCastWindow, as gorge's convokeAsk
		// precedes its manual window)
		// (a surged cast is the same potential play: kw_surge.go)
		// gorge has no planned kicked cast: the oracle lowers it by tapping
		// the witness's sources at priority, then casts from the floating
		// pool; the mana is spent at payment as usual. The witness is
		// gorge's composed-cost plan (potential_plan.go planComposedCost),
		// which plans with PlannedCast{}: its hand demand (rank key 6)
		// counts the card being cast too, so nothing is excluded.
		cost := s.buildCost(k)
		if k.t.Cards[c].HasMultikicker {
			// the count is asked after the cast action: the witness plans the
			// offer's own base + one payment (gorge's composed potential play)
			cost = s.multikickWitnessCost(k, cost)
		}
		if s.rbAny(p) {
			// restricted mana the spell may spend (Secluded Courtyard's
			// {R} for a Goblin, tapped by the play's script prefix) is in
			// the witness's pool: tap only for the rest
			cost = s.restrShort(k, p, c, s.restrOriginOfObj(o), cost)
		}
		if k.t.Cards[c].HasMultikicker {
			// gorge's composed witness prices the delve credit (granted or
			// printed) that kickedAffords / multikickMax offer on: the same
			// helper, or the witness taps and floats that much extra
			cost = s.gateDelveCredit(k, p, c, o, ob.zone == kop.ZoneHand, cost)
		}
		s.tapFor(k, p, &cost, 0, NoObj)
	} else if fl&sfKicked != 0 && (k.t.Cards[c].Cost.X != 0 || kickerXCast(&k.t.Cards[c], fl)) && !k.t.Cards[c].HasMultikicker && k.t.Cards[c].OptWaterbend == 0 {
		// a kicked or buyback {X} cast is a potential play too (gorge's
		// "kicked"/"buyback" mode): its witness is the composed cost at the
		// largest X the sources pay (rules potentialModeCastPlan's binary
		// search), tapped at priority before X is announced; the payment then
		// spends the pool and pays an X past it through the window
		// (loweredWindowOK). A pool that already pays it at X = 0 is the
		// offered cast: nothing is tapped, and it still has no plan.
		s.bld().bfl |= bflLowered
		if !s.FeatPoolPays(p, o, 1) {
			s.lowerWitness(k, p)
		}
	} else if mode&castWarp != 0 || k.gen != nil && (k.gen.anyImpending && s.bld().e.impended() || k.gen.anyEvoke && s.bld().e.evoked() || k.gen.anyDash && s.bld().e.dashed(k) || k.gen.anyOverload && s.bld().e.overloaded(k)) {
		// a hand warp is one of gorge's potential plays (the "warped" cast
		// option carries Potential: true), so its plan is the composed cost
		// and the oracle always lowers it, like the kicked cast; so is an
		// impended cast ("impended", kw_impending.go)
		s.bld().bfl |= bflLowered
		if !s.poolRPays(k, p, c, o) {
			s.lowerWitness(k, p)
		}
	} else if mode == 0 && ob.zone == kop.ZoneHand && k.gen != nil && k.gen.anySacX && s.sacXPoolOffer(k, p, o) {
		// an announced Sac<X> the floating pool pays at some count: gorge offers
		// it from the pool (offerSacXMods) and plans nothing, so nothing is
		// lowered (cost_sacx.go)
	} else if !(k.gen != nil && s.contribDeclined(k, p, c, o, ob.zone == kop.ZoneHand, mode&(castMayPlay|castFace|castFaceDown|castWarpRecast|3) == 0)) && mode&(castFace|castFaceDown|castWarpRecast) == 0 && ((s.cfg&cfgGorgeLowering != 0 || s.autopayLowersX(k, c)) && mode&3 == 0 && mode != castFree && plainLowerOrigin(ob.zone) ||
		s.cfg&(cfgGorgeLowering|cfgGorgeAutopay) != 0 && (mode&castMayPlay != 0 && mode&castFree == 0 || mode&3 == 2)) &&
		(typed || fl&sfFbGranted != 0 || !s.plannedUnderRider(p, o, mode&3)) {
		// the oracle lowers a cast from the hand gorge's cast planner never
		// prices (Config.GorgeLowering), at the price with no target chosen,
		// or at the cheapest legal target when no source funds that
		// (witnessAtCheapest; a free cast -- Etali's -- is no potential play);
		// a cast through a permission (Muldrotha's) under either surface
		// (gorgeOffersMay); a flashback cast the cast planner declines (Luminous
		// Rebuke's target-conditional reduction, or the granted instance beside a
		// printed one: read from fl, since castFlagsGen above has ended
		// the grant FeatPlannedCast reads; pair 87192) under either
		// surface too
		s.bld().bfl |= bflLowered
		// a pool that pays the printed cost leaves no witness to tap, and the
		// cast still has no plan: an either-or part chosen after it goes
		// through the window (bsPay)
		pm := mode & 3
		if s.g.bargainCast {
			pm |= 4 // the bargained price (FeatPoolPays mode bit 2)
		}
		if s.bld().altAdd != buildBeamGrant && !s.FeatPoolPays(p, o, pm) {
			s.lowerWitness(k, p)
		}
	} else if mode&castMayPlay != 0 && mode&castFree != 0 && s.cfg&(cfgGorgeLowering|cfgGorgeAutopay) != 0 && s.freeAltAddLowers(k, p, c, o) {
		// a free may-play cast still owing an either-or part only its mana
		// pays (Silvergill Mentor from Maralen's exile) is priced by gorge's
		// witness at that part (potentialAltAddPlan), so the oracle lowers it
		s.bld().bfl |= bflLowered
		s.lowerWitness(k, p)
	} else if s.autopayPoolX(k, c, mode, ob.zone) {
		// the autopay surface's plain {X} cast is one the floating pool alone
		// pays at X = 0 (gorge's planner prices no {X} spell, FeatPlannedCast):
		// the seat chooses X and gorge pays the rest through the manual window,
		// the first useful source in battlefield order, not a witness plan
		s.bld().bfl |= bflLowered
	}
	if s.npend > n0 {
		s.resolveLowerCounterTriggers(k, n0, k.cards[c].instant || s.castFlash(k, p, c))
	}
}

// plainLowerOrigin: a plain cast from zone z is one gorge's potential planner
// prices when its cast planner declines the cost (rules PotentialPaymentPlans:
// an ordinary cast from the hand or the command zone, the CR 903.8 taxed cast),
// so the oracle lowers it by floating the witness at priority (CR 601.2g)
// before the cast's announcements (a hybrid commander's pip ask, CR 601.2b).
func plainLowerOrigin(z kop.Zone) bool { return z == kop.ZoneHand || z == kop.ZoneCommand }

// autopayXPlan: on the autopay surface a plain {X} cast from the hand or the
// command zone is gorge's payment action at its smallest X (rules
// planCastPaymentChecked, CR 107.1b). It taps nothing before X is announced,
// then pays the planner's plan for the announced X (rearmAutoPay, CR
// 601.2f-h): no witness is lowered, and manaStep pays it through the planner
// (tapForSpellPlain), not the manual window.
func (s *State) autopayXPlan(k *prep, p uint8, o Obj, c CardID, mode uint8, z kop.Zone) bool {
	return s.cfg&cfgGorgeAutopay != 0 && s.cfg&cfgGorgeLowering == 0 && mode == 0 && k.t.Cards[c].Cost.X != 0 &&
		plainLowerOrigin(z) && s.autopayPlansX(p, o, 0)
}

// xZeroMana is the mana cost c asks at X = 0, its colours and generic
// together (the xPlan cast's check that its cost has not changed since gorge
// planned it).
func xZeroMana(c kop.ManaCost) uint8 {
	z := c.AtX(0)
	n := int(z.Generic)
	for _, v := range z.Pips {
		n += int(v)
	}
	for _, h := range z.Hyb {
		if h != 0 {
			n++
		}
	}
	return uint8(min(n, 255))
}

// autopayLowersX: the autopay surface lowers a plain {X} cast that is not
// gorge's payment action (autopayXPlan).
func (s *State) autopayLowersX(k *prep, c CardID) bool {
	return s.cfg&cfgGorgeAutopay != 0 && k.t.Cards[c].Cost.X != 0 && !s.bld().xPlan
}

// autopayPoolX: the autopay surface's plain hand {X} cast the floating pool
// alone pays at X = 0 and gorge's planner does not plan (autopayXPlan).
func (s *State) autopayPoolX(k *prep, c CardID, mode uint8, z kop.Zone) bool {
	return s.cfg&cfgGorgeAutopay != 0 && s.cfg&cfgGorgeLowering == 0 && mode == 0 && z == kop.ZoneHand && k.t.Cards[c].Cost.X != 0 && !s.bld().xPlan
}

// plannedUnderRider is FeatPlannedCast for the cast being built, whose flags hold the
// rider of a permission it has already spent.
func (s *State) plannedUnderRider(p uint8, o Obj, mode uint8) bool {
	s.g.mayPlayAny = s.bld().e.flags&sfAnyMana != 0
	planned := s.FeatPlannedCast(p, o, mode)
	s.g.mayPlayAny = false
	return planned
}

// tapRiderPlan: gorge's cast planner funds a may-play cast's pips as generic
// under its mana rider (rules payment_plan.go planCastPaymentChecked,
// pay.PlanManaUnderRider), so the sources it taps are that plan's, and payment
// spends the pool under the rider (payRider). When that mana is not affordable
// it taps nothing; the caller's tapForRider then plans the rider's cost.
func (s *State) tapRiderPlan(k *prep, e stackEntry) {
	fl, bf, fg := s.bld().e.flags, s.bld().bfl, s.bld().fixedGen
	s.bld().e.flags &^= sfAnyMana
	s.bld().bfl &^= bflAnyColor | bflCostFixed
	// gorge plans the cost paymentMana leaves, the announced convoke picks
	// (applyConvoke) already off it
	raw := s.convokeApplyPicks(k, s.buildCost(k))
	s.bld().e.flags, s.bld().bfl, s.bld().fixedGen = fl, bf, fg
	var av avail
	s.availFor(k, e.ctrl, &av)
	if fl&sfAnyMana != 0 && e.kind == seSpell && k.t != nil &&
		k.t.Cards[e.card].Cost.Hyb[0] == kop.HybTwobrid && raw.Hyb[0] == 0 && raw.Tb == 0 {
		// A twobrid cast's announced pips are colour pips; gorge's planner
		// resolves them before the rider fold (planTwobridCost), so the plan
		// is the printed sources' colour-face plan when they can fund it. The
		// rider fold is the fallback for a board they cannot (a granted or
		// any-colour source pays the colour face, CR 107.4e, 609.4b).
		r := raw.AtX(int(e.x))
		if av.affords(&r, pipMaskOf(&r), 0) {
			s.tapFor(k, e.ctrl, &r, int(e.x), e.obj)
			return
		}
	}
	pc := planUnderRider(raw, fl&sfAnyMana != 0, bf&bflAnyColor != 0)
	pcx := pc.AtX(int(e.x))
	if pc.Hyb[0] == 0 && av.affords(&pcx, pipMaskOf(&pcx), 0) {
		// an any-colour rider (not any type) keeps the fold only while its
		// units can pay the relaxed pips coloured; else gorge's pins
		// (cast_riderpinned.go) fund them
		if fl&sfAnyMana == 0 && bf&bflAnyColor != 0 {
			if n := riderPinCount(raw); n != 0 && s.tapRiderPinned(k, e, pc, n, &av) {
				return
			}
		}
		s.tapFor(k, e.ctrl, &pc, int(e.x), e.obj)
	}
}

// pushBuild puts the entry being built on the stack: a spell's card leaves
// its zone for the stack.
func (s *State) pushBuild(k *prep) {
	e := &s.bld().e
	if e.kind == seSpell {
		ob := &s.objs[e.obj]
		z := ob.zone
		s.colorWordsCast(k, ob.card) // a colour-word static rewrites the cast card's text before its targets (static_colorwords.go)
		copyCast := k.gen != nil && k.gen.anyCopyCast && s.copyCastFrom(e.obj)
		if copyCast {
			z = kop.ZoneLibrary // a Play CopyCard$ copy is cast from gorge's holding zone (cast_copycast.go)
		}
		s.bld().origin = z
		if k.gen != nil && k.gen.anyCastProv || copyCast {
			e.prov = uint8(z) // trig_gravedrawn.go, trig_castprovenance.go
		}
		if k.gen != nil && k.gen.castRingOn {
			s.noteCast(e.obj, e.ctrl, z) // CR 601.2a: the push is the cast's ledger entry
			if s.bld().castN != 0 {
				if cd := &k.t.Cards[ob.card]; cd.FaceMode == kop.FaceAdventure && cd.Face == 1 {
					s.castPushes(e.ctrl)[s.bld().castN-1].prov |= castAdventurePush
				} else if cd.FaceMode == kop.FaceOmen && cd.Face == 1 {
					s.castPushes(e.ctrl)[s.bld().castN-1].prov |= castOmenPush
				}
			}
		} else if k.gen != nil && k.gen.anyParadigm {
			s.noteParadigmCast(k, e.obj, e.ctrl, z) // kw_paradigm.go
		}
		if k.gen != nil && k.gen.anyPrepare && ob.of&ofCopy != 0 {
			s.unprepareCast(e.obj) // CR 722.3c (face_prepare.go)
		}
		s.bld().pushNP = uint8(s.npend)
		if ob.zone == kop.ZoneLibrary {
			s.bld().libPos = s.pl[ob.owner()].libIndex(e.obj)
		}
		s.detach(e.obj)
		s.touch(e.obj)
		if s.g.on {
			s.stashClr(k, e.obj) // it leaves exile: gorge's stash counter goes with the move
			if k.gen != nil && k.gen.exileOnLeave != nil {
				s.clearExileCounter(e.obj) // it leaves exile: the counter does not follow (CR 400.7, repl_exilectr.go)
			}
		}
		ob.zone = kop.ZoneStack
		ob.ver++
		if s.g.enteredOn && z == kop.ZoneGraveyard {
			s.noteCastFromGrave(e.obj) // cast_leftgraveyard.go
		}
		if e.faceDown() {
			ob.slot = slotFaceDownSpell // CR 708.4 (faceDownAt reads it without a stack walk)
		}
		e.srcVer = ob.ver
	}
	if e.kind == seAbility {
		// CR 733.1: the pending mark for the reversal's drop (unpushActivation),
		// as a spell's push records its own (unpushSpell)
		s.bld().pushNP = uint8(s.npend)
		// gorge's activation census (the view's ActivatedThisTurn) counts
		// the activation as it is pushed (CR 602.2a: AbilityPush comes
		// first), for a source on the battlefield, so a source the cost
		// then sacrifices keeps the count
		if k.gen != nil && k.gen.actRingOn {
			s.noteAct(e.obj, e.ctrl) // CR 602.2a: the push is the activation ledger entry
		}
		if ob := &s.objs[e.obj]; ob.zone == kop.ZoneBattlefield {
			if ob.activations() < objActsMask {
				s.touch(e.obj)
				ob.acts++
				if k.gen != nil && k.gen.anyPermMark {
					s.markActivated(k, ob.slot) // PredPermMark mark 4 (Cut Short)
				}
				if e.trigObj != NoObj && s.grantActOn() {
					s.noteGrantAct(e.obj) // act_grantledger.go
				}
			} else {
				s.capFull(StallActs)
			}
		}
	}
	if e.kind != seSpell && k.gen != nil && (k.gen.anyStackTgt || k.gen.anyWard || k.gen.anyWardGrant || s.evLive(kop.TrigBecomesTarget)) {
		s.stackSid(e) // a stack-ability target's identity (tgt_stackability.go); a ward trigger's warded ability (wardedIndex); a BecomesTarget TriggeredSourceSA's targeting ability (trig_becomestarget.go)
	}
	if e.kind != seSpell && k.anyColorWords {
		e.prov = s.cwFreeze(k) // the ability's text as it is put on the stack (static_colorwords.go)
	}
	s.push(*e)
	s.bld().bfl |= bflPushed
}

// proposalPendHi is the end of the pending triggers a reversed spell's own
// proposal queued (its push, its targets, its dilemma): every one before its
// mana step began, the rest being its mana abilities'.
func (s *State) proposalPendHi() uint8 {
	if m := s.bld().manaNP; m != 0 && m-1 < s.npend {
		return m - 1
	}
	return s.npend
}

// unpushSpell reverses a spell pushed first (CR 601.2a) whose cast is
// undone (CR 733.1): its stack entry is popped and the card returns from the
// stack to the end of the zone it was cast from, as gorge's reversal moves it
// (a hand, a graveyard for a flashback cast, exile).
func (s *State) unpushSpell(k *prep) {
	e := &s.bld().e
	s.sp--
	s.bld().bfl &^= bflPushed
	o := e.obj
	ob := &s.objs[o]
	pl := &s.pl[ob.owner()]
	s.touch(o)
	if k.gen != nil && k.gen.castRingOn {
		s.noteReversed(o, e.ctrl)
	}
	if k.gen != nil && k.gen.anyCopyCast && ob.of&(ofCopy|ofToken) == ofCopy && s.bld().origin == kop.ZoneLibrary {
		// CR 733.1 reverses the copy cast; the copy was never a card, so it
		// ceases (CR 704.5d). gorge's reversal parks it in the library
		// holding zone and the next state-based sweep ceases it: the copy
		// has no library membership, and the mana the window tapped stays
		// tapped and in the pool (loweredWindowOK; CR 733.1 lets the player
		// leave legal mana abilities reversed).
		if s.npend > s.bld().pushNP {
			s.dropPendingLimits(k, s.bld().pushNP)
		}
		ob.zone = kop.ZoneNone
		return
	}
	if hi := s.proposalPendHi(); hi > s.bld().pushNP {
		// CR 733.1: the move off the zone it was cast from never happened, so
		// its triggers (a card leaving a graveyard) are dropped, and the
		// once-per-turn records they consumed come back (gorge abortCast's
		// proposalLimits: an undone action triggered nothing, so a
		// once-each-turn trigger it queued has not used its turn). A mana
		// ability the payment activated is not undone (CR 733.1 lets it
		// stand), so what it queued stays: a creature Springleaf Drum
		// tapped still "becomes tapped" (gorge drops only
		// pendingCast.proposalTriggers).
		s.dropPendingRange(k, s.bld().pushNP, hi)
	}
	ob.zone = s.bld().origin
	// CR 733.1: the cast never happened, so the card is the object it was
	// (gorge's reversal moves the same object back): pushBuild's version
	// bump is undone and another stack entry that targets the card still
	// has a legal target (CR 608.2b; a second Harness the Storm trigger).
	ob.ver--
	ob.slot = NoSlot // off slotFaceDownSpell
	switch s.bld().origin {
	case kop.ZoneHand:
		pl.hand[pl.handN] = o
		ob.of |= ofInHand
		pl.handN++
	case kop.ZoneGraveyard:
		pl.grave[pl.graveN] = o
		pl.graveN++
		if s.g.enteredOn {
			s.unnoteCastFromGrave(o) // CR 733.1: gorge truncates its zone-add list to the push (cast_leftgraveyard.go)
		}
		if k.gen != nil && e.flags&sfFlashback != 0 && (k.cards[e.card].kw&kop.KwFlashback == 0 && !k.t.Cards[e.card].Harmonize || e.flags&sfFbGranted != 0) {
			s.setFBGrants(k, o, s.bld().fbGrants) // gorge keeps the granted flashback, once per grant
		}
	case kop.ZoneExile:
		pl.exile[pl.exileN] = o
		pl.exileN++
	case kop.ZoneLibrary:
		pl.libInsert(o, s.bld().libPos) // CR 733.2: back where it was, not on top
	case kop.ZoneSideboard:
		// outside the game: no list, the object's zone is its place
	case kop.ZoneCommand:
		// the command zone is a place: no list to return the card to
	default:
		panic("kernel: unpushSpell from an unexpected zone")
	}
}

// syncBuild copies the entry being built onto its stack slot. A target
// answer is recorded as it is chosen, for a spell and an activated ability
// alike (CR 601.2c, before the 601.2h costs), so the slot shows it from the
// answer on.
func (s *State) syncBuild() {
	if s.bld().bfl&bflPushed != 0 {
		st := &s.stack[s.sp-1]
		*st = s.bld().e
	}
}

// buildProgram is the CR 601.2 / 602.2 sequence of build stages for each
// entry kind (seSpell, seAbility, seTrigger), in gorge's order
// (cast_begin.go continueCast, then cast_commit.go payCast; a trigger:
// trigger_queue.go pushTrigger). Following a gorge reorder is an edit of
// these rows. A triggered ability is pushed by takePending before its
// program starts.
var buildProgram = [3][]uint8{
	seSpell:   {bsPush, bsModes, bsMutatePlace, bsAltAdd, bsGift, bsCasualty, bsTapCost, bsReplicate, bsMulti, bsDefiler, bsSquad, bsConspire, bsConvoke, bsX, bsDelve, bsPips, bsTargets, bsDivide, bsEvidence, bsMana, bsCosts, bsPay},
	seAbility: {bsPush, bsModes, bsTapCost, bsX, bsPips, bsTargets, bsDivide, bsEvidence, bsMana, bsCosts, bsPay},
	seTrigger: {bsModes, bsPips, bsTargets, bsDivide, bsPay},
}

// stageNext[kind][stage] is the stage after stage in kind's program;
// stageFirst[kind] its first stage. Both are built once from buildProgram.
var stageNext, stageFirst = func() (nx [3][nBuildStages]uint8, first [3]uint8) {
	for kind, prog := range buildProgram {
		for i := range nx[kind] {
			nx[kind][i] = bsPay
		}
		first[kind] = prog[0]
		for i := 0; i+1 < len(prog); i++ {
			nx[kind][prog[i]] = prog[i+1]
		}
	}
	return
}()

// toStage enters build stage st, running its entry step: the targets start
// at slot 0, the division computes its points (startCastDivide).
func (s *State) toStage(k *prep, st uint8) {
	s.bld().stage = st
	switch st {
	case bsTargets:
		s.bld().ti = 0
	case bsDivide:
		s.startCastDivide(k)
	}
}

// nextStage enters the stage after the current one in the entry's program.
func (s *State) nextStage(k *prep) {
	if s.bld().stage == bsTargets {
		// gorge meets the targeting before the cast it is part of (gorge
		// cast.go proposalTriggers): the ward and BecomesTarget triggers the
		// CR 601.2c target choice queues are enqueued at the target answer,
		// before any payment -- a cost's sacrifice that dies during the
		// payment queues its own triggers behind them, and that order is
		// what the CR 603.3b ordering ask indexes. A reversed cast drops
		// them (CR 733.1: unpushSpell / unpushActivation).
		s.checkWard(k, &s.bld().e)
	}
	s.toStage(k, stageNext[s.bld().e.kind][s.bld().stage&^0x80])
}

func (s *State) beginActivate(k *prep, o Obj, ab uint8) {
	ob := &s.objs[o]
	*s.bld() = build{e: stackEntry{kind: seAbility, obj: o, srcVer: ob.ver, card: s.cardAt(ob.slot), ab: ab, ctrl: s.prio, trigObj: NoObj}}
	s.bld().e.tgt = noTargets
	s.bld().stage = stageFirst[seAbility]
	s.ctl = ctlBuild
	s.lowerHybridOnly(k, ab)
	s.lowerDynSacGap(k) // gorge's prefix script floats a dynamic {T}, sacrifice source before the play (mana_dynsacgap.go)
}

// buildAbility returns the ability being built (nil for a permanent spell).
func (s *State) buildAbility(k *prep) *kop.Ability {
	if s.bld().e.ab == 255 || s.bld().e.ab >= abCascade {
		return nil
	}
	return &k.t.Cards[s.bld().e.card].Abilities[s.bld().e.ab]
}

// buildingPowerUp reports whether the build in progress activates a
// Power-up ability, whose asks (X, hybrid pip faces) read the CR 702.193b
// reduced charge (gorge composes powerUpReduceCost into the activation's cost
// before any ask).
func (s *State) buildingPowerUp(k *prep) bool {
	e := &s.bld().e
	return e.kind == seAbility && k.gen != nil && k.gen.anyPowerUp && k.t.Cards[e.card].Abilities[e.ab].Cost.Flags&kop.CostPowerUp != 0
}

func (s *State) buildCost(k *prep) kop.ManaCost {
	return s.buildCostResolve(k, false)
}

// buildCostCharge is buildCost for the CR 702.193b charge: a Power-up
// ability's printed mana cost is reduced before its hybrid symbols are
// resolved, because the reduction never touches a hybrid symbol (gorge
// powerUpReduceCost reads only Generic and Colored). gorge's payment planner
// prices the UNREDUCED cost (planAbilityPayment does not call
// powerUpReduceCost) while the activation charges the reduced one, so the
// witness and the charge read different costs; this is the charge half.
func (s *State) buildCostCharge(k *prep) kop.ManaCost {
	return s.buildCostResolve(k, true)
}

func (s *State) buildCostResolve(k *prep, charge bool) kop.ManaCost {
	return s.delveApplyPicks(k, s.buildCostResolve0(k, charge)) // (the fixedGen cache holds the pre-credit generic)
}

func (s *State) buildCostResolve0(k *prep, charge bool) kop.ManaCost {
	s.bld().bfl |= bflCostComp // gorge withCostCompositionEvent: a pushed spell's own push is hidden while its cost is composed
	c, tbDone := s.buildCostPre(k, true, charge)
	if s.bld().bfl&bflCostFixed != 0 {
		c.Generic = s.bld().fixedGen
	} else {
		s.bld().fixedGen = c.Generic
	}
	s.bld().bfl &^= bflCostComp
	if c.Hyb[0] == 0 && !tbDone {
		return c
	}
	if c.Hyb[0] == kop.HybTwobrid || tbDone {
		if !tbDone {
			c = resolveTbBuild(c, s.bld().pipN, s.bld().pipC[0])
		}
		if s.bld().e.flags&sfAnyMana != 0 && s.bld().e.kind == seSpell {
			c = anyTypePips(c)
		}
		return c
	}
	for i := 0; i < int(s.bld().pipN) && c.Hyb[0] != 0; i++ {
		c = c.Resolve(s.bld().pipCol(uint8(i)))
	}
	if s.bld().e.flags&sfAnyMana != 0 && s.bld().e.kind == seSpell {
		c = anyTypePips(c)
	}
	return c
}

func (s *State) buildCost0(k *prep) kop.ManaCost {
	c, _ := s.buildCostPre(k, false, false)
	return c
}

// buildCostPre is buildCost0; with pre it folds the twobrid faces already
// announced into a spell's printed cost BEFORE the cost statics apply, as
// gorge composes the announced faces and then the modifiers (CR 601.2f:
// a reduction takes its generic off the {2} a generic face added, where the
// unresolved {2/W} would have dropped it). done reports that the faces are
// folded, so the caller resolves nothing more.
func (s *State) buildCostPre(k *prep, pre, charge bool) (kop.ManaCost, bool) {
	c, done := s.buildCostPreRaw(k, pre, charge)
	if s.bld().e.flags&sfAnyMana != 0 && s.bld().e.kind == seSpell {
		c = anyTypePips(c) // a hand cast under Vizier's conversion too (mana_convertcreature.go); idempotent
	}
	return c, done
}

func (s *State) buildCostPreRaw(k *prep, pre, charge bool) (kop.ManaCost, bool) {
	if s.bld().e.faceDown() {
		// CR 702.37b/702.168b: Morph and Disguise cast face down for {3};
		// Megamorph's face-down cost is its Morph cost ({3} in this pool).
		c := kop.ManaCost{Generic: 3}
		if s.statM.any() || k.gen != nil {
			c = s.adjustCost(k, s.bld().e.ctrl, s.bld().e.card, s.bld().e.obj, c)
		}
		return c, false
	}
	if k.gen != nil {
		if c, done, ok := s.buildCostGenPre(k, pre); ok {
			if k.gen.anyWaterbend && spellWaterbends(k, s.bld().e.card) {
				c = s.waterbendApplyPicks(c) // a spell's own waterbend (act_waterbend.go)
			}
			return c, done
		}
	}
	e := &s.bld().e
	switch e.kind {
	case seSpell:
		cd := &k.t.Cards[e.card]
		c := cd.Cost
		if fc, ok := flipCastCost(k.t, e.card); ok {
			c = fc // a converted or disturbed back face's keyword cost (CR 702.162a, 702.146a; face_flipcast.go)
		}
		if fb, ok := s.flashbackBase(k, e); ok {
			c = fb
		}
		if e.mode&modeWarped != 0 && e.trigPl == trigPlWarpG {
			c = s.warpGrantCost(k, e) // a battlefield grant's warp cost (kw_warpgrant.go)
		} else if e.mode&modeWarped != 0 && cd.HasWarp {
			c = cd.WarpCost // the hand's warp cost (CR 702.185a)
		}
		if cd.Impending > 0 && e.impended() {
			c = cd.ImpendingCost // the impending cost (CR 702.176a; kw_impending.go)
		}
		if cd.HasEvoke && e.evoked() {
			c = cd.EvokeCost // the evoke cost (CR 702.74a; kw_evoke.go)
		}
		if cd.HasDash && e.impended() {
			c = cd.DashCost // the dash cost (CR 702.109a; kw_dash.go)
		}
		if cd.HasBlitz && e.impended() {
			c = cd.BlitzCost // the blitz cost (CR 702.152a; kw_blitz.go)
		}
		if cd.HasSurge && e.surged(k) {
			c = surgeCostOf(cd) // the surge cost (CR 702.117a; kw_surge.go)
		}
		if cd.HasOverload && e.overloaded(k) {
			c = cd.OverloadCost // the overload cost (CR 702.96a; kw_overload.go)
		}
		if cd.CleaveAb != 0 && e.cleaved(k) {
			c = cd.CleaveCost // the cleave cost (CR 702.148a; kw_cleave.go)
		}
		if e.mode&modeBestowed != 0 && e.bestowedEntry() {
			c = cd.BestowCost // the bestow cost (CR 702.103a; kw_bestow.go)
		}
		if e.mode&modeMutated != 0 && e.mutatedEntry() {
			c = cd.MutateCost // the mutate cost, in place of the mana cost (CR 702.140a; kw_mutate.go)
		}
		if cd.Mayhem && e.trigPl == trigPlMayhem {
			c = cd.AltCost // the mayhem cost (CR 702.187a; kw_mayhem.go)
		}
		if cd.Escape && e.trigPl == trigPlEscape {
			c = cd.AltCost // the escape cost (CR 702.138a; kw_escape.go)
		}
		if e.trigPl == trigPlMadness {
			if mc, ok := s.madnessCostOf(k, e.obj); ok {
				c = mc // the madness cast from exile (CR 702.35b; kw_madness.go), printed or granted
			}
		}
		if e.trigPl == trigPlMiracle {
			if mc, ok := s.miracleCostOf(k, e.obj); ok {
				c = mc // the miracle cast from hand (CR 702.94a; kw_miracle.go), printed or granted
			}
		}
		if k.gen != nil && k.gen.anySneak && e.trigPl == trigPlSneak && cd.HasSneak {
			c = cd.SneakCost // the sneak cost (CR 702.190a; kw_sneak.go)
		}
		if k.gen != nil && k.gen.anyWebSling && e.trigPl == trigPlWebSling {
			c = s.webSlingCost(k, e.ctrl, e.card, e.obj) // the web-slinging cost, printed or granted (CR 702.188a; kw_websling.go)
		}
		if e.flags&sfKicked != 0 {
			c = s.addKickerPayments(cd, e, c)
		}
		if k.gen != nil && k.gen.anyMayFlash && mayFlashEntry(e) && cd.HasMayFlash && !DebugMayFlashFree {
			c = addCost(c, cd.MayFlashCost) // the mana cost plus the extra (CR 702.8; kw_mayflash.go)
		}
		if k.gen != nil && k.gen.uses.has(useOffering) && offeringEntry(k, e) {
			c = s.offeringReduced(k, c) // less the sacrificed permanent's mana cost (CR 702.48c; kw_offering.go)
		}
		if cd.HasAltAdd && s.bld().altAdd == 1 {
			c = addCost(c, cd.AltAddCost.Mana)
		}
		if cd.HasAltAdd && s.bld().altAdd == buildAltAdd2 {
			c = addCost(c, cd.AltAddCost2.Mana) // the either-or's third part (Dusk Mangler's PayLife<4>)
		}
		if cd.HasModeCost {
			c = spreeCost(cd, e.mode, c) // kw_spree.go
		}
		if s.cfg&cfgCommander != 0 {
			// CR 903.8: the command-zone tax, an additional cost. A
			// command-zone cast is the plain cast or a dashed one
			// (offerCommanderSlot, offerDashCommand); both reach this path.
			addCommanderTax(&c, s.commanderTax(e.ctrl, e.obj))
		}
		// a reduction applies to the total cost, a flashback or kicked one
		// or a taxed one too (CR 601.2f)
		done := false
		if pre {
			c, done = s.foldTb(k, c)
		}
		if s.statM.any() || k.gen != nil {
			c = s.adjustCost(k, e.ctrl, e.card, e.obj, c)
		}
		if k.gen != nil && k.gen.anyWaterbend && spellWaterbends(k, e.card) {
			c = s.waterbendApplyPicks(c) // a spell's own waterbend (act_waterbend.go)
		}
		return c, done
	case seAbility:
		a := &k.t.Cards[e.card].Abilities[e.ab]
		c := s.embalmCostOr(k, e, a.Cost.Mana) // a granted embalm's own cost (kw_embalmgrant.go)
		c = s.offKwCostOr(k, e, c)             // a CardManaCost off-kw grant charges the affected card's own mana cost (kw_unearthgrant.go)
		if k.gen != nil && k.gen.anyOwnReduce {
			if a.OwnReduce != (kop.ValueRef{}) {
				c = s.ownReduced(k, a, e.obj, e.ctrl)
			}
		}
		if charge && k.gen != nil && k.gen.anyPowerUp && a.Cost.Flags&kop.CostPowerUp != 0 {
			c = s.powerUpReduced(k, e.obj, c) // CR 702.193b, before the cost statics
		}
		if k.gen != nil && k.gen.anyAbRaise {
			c = s.abRaisedCharge(k, a, e.obj, e.ctrl, c) // the static raises compose before the reductions (cost_abraise.go)
		}
		if k.gen != nil && k.gen.anyAbReduce {
			c = s.abReducedCharge(k, a, e.obj, e.ctrl, c)
		}
		if k.gen != nil && k.gen.anyWaterbend {
			c = s.waterbendApplyPicks(c)
		}
		return c, false
	}
	return kop.ManaCost{}, false
}

func (s *State) srcSlot() Slot {
	e := &s.bld().e
	if e.kind == seSpell {
		return NoSlot
	}
	ob := &s.objs[e.obj]
	if ob.zone == kop.ZoneBattlefield && (ob.ver == e.srcVer || e.kind == seTrigger) {
		// A trigger being put on the stack binds its source as it is now
		// (gorge stamps PushSourceIncarnation at the push), so a source that
		// left and returned since it triggered is still "this", not "another",
		// while its targets are chosen (Sterling Supplier blinked twice by
		// Another Round: two triggers, neither may target it).
		return ob.slot
	}
	return NoSlot
}

// freePlayCast reports whether the cast being committed belongs to the freeQ
// register: a free cast (sfFree) or a paid play's cast (freePaid, a Play
// without WithoutManaCost$ True). The register's rider bits (freeGY,
// freeForget) read only then.
func (s *State) freePlayCast() bool {
	return s.bld().e.flags&sfFree != 0 || s.g.freeP&freePaid != 0
}

// targetStageAborts is the cast's target-stage menu chain: the paid play
// cast's pre-menu gates (playTargetGateAborts) beside the announced-cost
// casts' menu probes. A hit means the menu withholds every candidate: a
// required target reverses the cast, an up-to target asks nothing and
// payCast reverses it in the window.
func (s *State) targetStageAborts(k *prep, t *kop.TargetSpec, e *stackEntry) bool {
	return s.playTargetGateAborts(k, t, e) || s.convokeTargetAbort(k) || s.delveTargetAbort(k) || s.altAddTargetAbort(k) ||
		s.addCostTargetAbort(k) || s.paidXTargetAbort(k) || s.copyCastTargetWindowShort(k) || s.copyCastXTargetAbort(k, t)
}

// buildStep advances the entry being built; it returns true with d filled
// when a decision is needed.
func (s *State) buildStep(k *prep, d *Decision) bool {
	e := &s.bld().e
	if s.winUnlessPayer() != 0 {
		s.castWinUnlessOptions(k, d) // the colour window waits on the unless ask (mana_askcolour.go)
		return true
	}
	if s.bld().bfl&bflWinTap != 0 {
		return s.castWinTapOptions(k, d) // the cast window waits on a tap-another pick (mana_window.go)
	}
	for {
		switch s.bld().stage {
		case bsMiracle:
			s.miracleRevealOptions(d)
			return true
		case bsPush:
			if s.bld().bfl&bflPushed == 0 {
				if k.gen != nil && k.gen.anyStation && s.stationPick(k, d) {
					return true // Station's tap pick precedes the push (ctr_kinds.go)
				}
				s.pushNoProg(e.kind)
				s.pushBuild(k)
			}
			if e.faceDown() {
				s.toStage(k, bsDelve) // CR 601.2: no modes, alt cost, gift, tap, X, pips, targets or divide; a granted delve still applies, then bsMana
			} else {
				s.nextStage(k)
			}
			continue
		case bsAltAdd:
			if e.kind == seSpell && k.t.Cards[e.card].HasAltAdd {
				if !s.altAddAnyPayable(k, e.card) {
					// gorge altAddAsk: no payable part aborts the cast with
					// no ask and nothing tapped (CR 733.1)
					s.reverseCast(k)
					return false
				}
				s.altAddOptions(k, d)
				return true
			}
			s.nextStage(k)
			continue
		case bsGift:
			if k.gift && e.kind == seSpell && k.t.Cards[e.card].Gift {
				s.giftOptions(d)
				return true
			}
			s.nextStage(k)
			continue
		case bsCasualty:
			if s.bld().cas == casElected && e.kind == seSpell && s.casualtyOptions(k, d) {
				return true
			}
			s.nextStage(k)
			continue
		case bsTapCost:
			if k.gen != nil && k.gen.anyTapPower && s.tapPowerOptions(k, d) {
				return true
			}
			if s.tapXAnnStep(k, d) {
				return true // an activation's announced tapXType<X/Spec> (cost_tapxann.go)
			}
			if s.costPickOptions(k, d, kop.CostTapX) {
				return s.ctl == ctlBuild // false: a short tap cost reversed the build (sacShort)
			}
			if k.gen != nil && k.gen.anyWaterbend && s.waterbendOptions(k, d) {
				return true
			}
			s.nextStage(k)
			continue
		case bsReplicate, bsMulti, bsSquad:
			if s.repeatCountOptions(k, d) {
				return true
			}
			s.nextStage(k)
			continue
		case bsDefiler:
			if e.kind == seSpell && defilerOn(k) && s.defilerOptions(k, d) {
				return true // cost_defiler.go
			}
			s.nextStage(k)
			continue
		case bsConspire:
			if s.bld().cas >= casConspire && s.bld().cas <= casConspHalf && e.kind == seSpell && s.conspireOptions(k, d) {
				return true
			}
			s.nextStage(k)
			continue
		case bsConvoke:
			if s.convokeOptions(k, d) {
				return true
			}
			s.nextStage(k)
			continue
		case bsDelve:
			if s.delveTbDeferred(k) {
				// a twobrid cost's resolved generic -- the ask's shortfall --
				// is not known until CR 601.2b announces the pips; the ask
				// re-runs at bsPips' tail once they are done (gorge
				// delveAsk's defer, cast_subcounter.go)
				s.nextStage(k)
				continue
			}
			if s.delveOptions(k, d) {
				return true
			}
			s.endDelveStage(k)
			continue
		case bsX, bsX | 0x80: // posing the X ask again (a re-step) poses the same ask
			if e.kind == seTrigger {
				s.nextStage(k)
				continue
			}
			cost := s.buildCost(k)
			if s.buildingPowerUp(k) {
				cost = s.buildCostCharge(k) // a power-up's X is announced against the reduced cost (CR 702.193b, gorge xAsk)
			}
			if cost.X == 0 {
				if e.kind == seAbility && k.gen != nil && k.gen.anyLoyaltyX && s.loyaltyXOptions(k, d) {
					return true // a planeswalker's [-X] (cost_loyaltyx.go)
				}
				if k.gen != nil && k.gen.anyAnnounceX && s.announceXBuilding(k) {
					// the Shoal cycle's announced X-bound hand-exile alternative
					// cost asks X over the hand cards' mana values, not over the
					// mana window: the alt cost pays no mana X (gorge xAsk's
					// announce arm returns straight from the candidate set,
					// cast_subcounter.go; cost_announcex.go)
					if !s.announceXOptions(k, d) {
						return s.ctl == ctlBuild // the cast is reversed: the announcement is no longer payable (CR 733.1)
					}
					s.bld().stage = bsX | 0x80 // awaiting X
					return true
				}
				if !s.announcedXBuilding(k) {
					s.nextStage(k)
					continue
				}
				// an announced PayLife<X>, Sac<X/Spec>, ExileFromGrave<X/Spec>
				// or Discard<X/Spec> with no {X} mana asks X below
				// (cost_paylifex.go, cost_sacx.go, cost_exilex.go,
				// cost_discardfiltered.go)
			}
			// X is announced (CR 601.2b) before the payment window opens, so it is
			// bounded by what that window can pay (CR 601.2g; gorge xAsk).
			var av avail
			s.availXWindow(k, e.ctrl, &av)
			if s.bld().pickN != 0 {
				s.excludePickedSources(k, &av) // a waterbend/convoke pick cannot also tap for mana
			}
			if e.kind == seAbility {
				s.excludeTapSource(k, &av)
				if m := s.restrActNow(k, e.ctrl); m != 0 {
					s.restrAvailAdd(e.ctrl, m, &av)
				}
			} else if s.rbAny(SeatIx(e.ctrl)) {
				// restricted mana a spell may spend (Secluded Courtyard's
				// chosen type, tapped by the play's script prefix) is in
				// gorge's AvailableFor pool, which its xAsk reads; the
				// cast was offered on it (legal.go restrAffords)
				s.restrAvail(k, e.ctrl, e.card, s.restrOriginOfEntry(e), &av)
			}
			mx := av.maxX(&cost, pipMaskOf(&cost))
			gorgeSurface := s.cfg&cfgGorgeSurface != 0
			if k.restrSrc || k.gen != nil && k.gen.anyMultiR {
				mx = max(mx, s.restrSrcMaxX(k, e.ctrl, &cost, &av)) // the restricted sources the payment may spend (a wide any-colour one included)
			}
			anyColor := s.bld().bfl&bflAnyColor != 0
			if anyColor {
				mx = av.maxXAnyColor(&cost)
			}
			if k.gen != nil && k.gen.anyFilt {
				mx = max(mx, s.filtMaxX(k, e.ctrl, &cost, &av, anyColor)) // CR 605.3b: a filter's fee paid in the window
			}
			if cost.XRed > 0 && gorgeSurface {
				// gorge's xAsk loop stops at pool + graveyard + convoke credit
				// + 1 + what the window's sources make, raised by the cast's
				// composed reductions (CR 601.2f: a reduction is mana the
				// announced X can spend). Its excess over the printed generic
				// is XRed, and the pool's pip demand never falls below the
				// reduction's non-excess part, so XRed is exactly the raise
				// the ask's ceiling needs: the same largest X is offered.
				mx = min(mx, av.total+s.filtBoundExtra(k, e.ctrl)+int(s.pl[SeatIx(e.ctrl)].graveN)+s.convokeXCredit(k)+1+int(cost.XRed))
			}
			mx = s.xPartClamps(k, &cost, mx) // announcing parts cap the ask (cast_xclamp.go)
			d.Kind, d.Sub, d.Player = DkChoose, ChX, e.ctrl
			hi := s.xReducedCeiling(k, e, &cost, &av, mx)
			hi = s.xPartClampsHi(k, &cost, hi)
			if np := s.convokeXCredit(k); np > 0 {
				hi = convokeXHi(mx, hi, np, &av) // each announced pick pays one generic (a harmonize pick its power) of the X total
			}
			if e.kind == seAbility && k.gen != nil && k.gen.anyLoyaltyX {
				mx, hi = s.counterXClamp(k, mx, hi) // a shared {X} / SubCounter<X/KIND> is bounded by the source's counters
			}
			if k.gen != nil && k.gen.anySacX && cost.X != 0 {
				hi = s.sacXClamp(k, &cost, hi) // (announced only, hi is the clamped mx already)
			} else if k.gen != nil && k.gen.anySacX {
				mx, hi = s.sacXDiscountBounds(k, &cost, &av, mx, hi) // announced only, priced at each count (cost_sacx.go)
			}
			if !s.addXOptions(k, d, e, mx, hi, &av) {
				return s.ctl == ctlBuild // false: no X above the floor is payable, the cast reversed (cost_sacx.go)
			}
			s.bld().stage = bsX | 0x80 // awaiting X
			return true
		case bsCosts:
			if e.faceDown() {
				s.nextStage(k) // CR 702.37b: no additional costs on a face-down cast
				continue
			}
			if e.kind == seSpell {
				// any spell build can owe a fixed PayLife<N> the offer's cost
				// census did not price (Wishing Well's Play). A cast with no
				// target asks nothing before this stage, so the life part would
				// otherwise be paid into negative life instead of reversing
				// (CR 119.4, 601.2h, 733.1); this applies to any spell, not
				// only a free cast. A PayLife<X> is bounded by the X ask.
				// buildPickCost is the chosen either-or part: an alt-add cast
				// paying its mana part owes no life (Redirect Lightning).
				if pc := s.buildPickCost(k); pc != nil && pc.Flags&kop.CostPayLife != 0 && s.payLife(k, SeatIx(e.ctrl)) < lifeCostOwed(pc) {
					s.reverseCast(k)
					return false
				}
			}
			// gorge's order: sacrifice, the counter removals, discard
			// (the forage either-or first: gorge forageAsk; an exile
			// part is the only counted one of its cost: act_forage.go)
			if s.buildCostAsks(k, d, e) {
				return s.ctl == ctlBuild // false: a short sacrifice reversed the build (sacShort)
			}
			if k.gen != nil && (k.gen.anySneak && sneakEntry(e) || k.gen.anyWebSling && webSlingEntry(e)) && s.sneakReturnOptions(k, d) {
				// the sneak or web-slinging cast's return, after the other
				// cost-object picks (gorge's sac, subcounter, discard,
				// exile, then return; kw_sneak.go)
				return s.ctl == ctlBuild // false: no return candidate reversed the build
			}
			s.nextStage(k)
			continue
		case bsModes:
			a := s.buildAbility(k)
			if a == nil || a.NModes == 0 {
				s.nextStage(k)
				continue
			}
			pick, entwineNone, dyn := s.modesPick(k, a)
			if entwineNone {
				// an entwined cast with no mode that has a target is no legal
				// announcement (gorge castModeAsk: CR 733.1 reversal)
				s.reverseCast(k)
				return false
			}
			if dyn && pick == 0 {
				// CharmNum$ over a dynamic count of zero: choose up to zero:
				// a trigger with no mode is removed (CR 603.3c), a spell
				// announces none
				if e.kind == seTrigger {
					s.sp--
					s.ctl = ctlPlaceTriggers
					return false
				}
				s.bld().modesN = 255
				s.nextStage(k)
				continue
			}
			if s.bld().modesN >= max8(pick, 1) || e.kind == seAbility && s.modalActAtResolution(a, pick) {
				if k.gen != nil && k.gen.anyDilemma {
					s.buildModesChosen(k, a) // trig_dilemma.go
				}
				s.nextStage(k)
				continue
			}
			if pick > 1 || a.ModesFew != 0 || a.Repeats() { // "choose up to one" takes the multi-pick step
				switch s.charmModesStep(k, a, d) {
				case cmPosed:
					return true
				case cmGone:
					return false
				case cmAbort:
					return false
				}
				if k.gen != nil && k.gen.anyDilemma {
					s.buildModesChosen(k, a) // trig_dilemma.go
				}
				s.nextStage(k)
				continue
			}
			d.Kind, d.Player = DkModes, e.ctrl
			for m := 0; m < int(a.NModes); m++ {
				if e.mode&(1<<m) != 0 {
					continue
				}
				if !s.modeFeasible(k, a, m) {
					continue
				}
				d.add(MakeAction(AkMode, 0, 0, uint8(m)))
			}
			if d.N == 0 {
				if e.kind == seTrigger {
					if a.AFlags&kop.AfCharmTrigger == 0 || !s.charmModesHaveTargets(k, a) {
						// CR 603.3c: with no mode to choose, it is removed. A
						// marked GenericChoice trigger goes the same way when
						// even its eligible list (targets, no UnlessCost$ gate)
						// is empty: gorge's askTriggerModes removes it there.
						s.sp--
						s.ctl = ctlPlaceTriggers
						return false
					}
					// a triggered api:GenericChoice whose every mode's
					// UnlessCost$ the controller cannot pay: gorge's placement
					// ask lets the trigger go on the stack unasked
					// (trigger_queue.go askTriggerModes) and effCharm resolves
					// FallbackAbility$ or nothing instead of posing a mode ask,
					// so the trigger stays with no mode chosen (the Charm
					// guards skip every body; modal_unless.go)
					s.bld().modesN = 255
					continue
				}
				if e.kind == seSpell && s.noModeAbort(k, a) {
					return false
				}
				s.bld().modesN = 255
				continue
			}
			return true
		case bsPips:
			if e.kind != seTrigger && s.pipOptions(k, d) {
				return true
			}
			if s.altAddPipsFirst(k) && s.bld().stage == bsPips && (s.bld().altAdd <= 1 || s.bld().altAdd == buildAltAdd2) && !s.altAddPayable(k, s.bld().altAdd) {
				// the pips are answered and the part chosen cannot be paid:
				// gorge's payment window reverses the cast (CR 733.1)
				s.altAddWindowTap(k)
				s.reverseCast(k)
				return false
			}
			// a twobrid spell deferred its delve ask past the pip
			// announcements (delveTbDeferred): every pip is announced now and
			// the folded cost's generic is the ask's real shortfall
			if e.kind == seSpell && k.gen != nil && k.gen.anyDelve && s.bld().pipN > 0 && s.buildIsTb(k) {
				s.toStage(k, bsDelve)
				continue
			}
			s.nextStage(k)
			continue
		case bsTargets:
			ti := int(s.bld().ti)
			if ti >= kop.MaxTargets {
				s.nextStage(k)
				continue
			}
			if e.kind == seSpell && k.gen != nil && k.gen.anyOverload && e.overloaded(k) {
				// overload has no targets to announce: "target" reads "each"
				// (CR 702.96b; kw_overload.go)
				s.bld().ti = kop.MaxTargets
				s.nextStage(k)
				continue
			}
			if ti == 0 && k.gen != nil && k.gen.anyCharmNum && s.charmCombined(k) {
				return s.charmTargetsStep(k, d)
			}
			t := tspecE(k, e, ti)
			if e.ab == abProwess {
				t = nil
			}
			if t == nil || t.Kind == kop.TgtNone {
				s.nextStage(k)
				continue
			}
			if a := s.buildAbility(k); a != nil {
				if tm := a.TgtModes[ti]; tm != 0 && tm&a.ModeSet(e.mode) == 0 {
					s.bld().ti++
					continue
				}
				if k.gen != nil && k.gen.anyCharmNum && s.charmRootAsked(k, a, ti) {
					s.bld().ti++ // announced by the combined ask
					continue
				}
			}
			if t.TFlags&kop.TgfAtResolution != 0 {
				s.bld().ti++ // chosen mid-resolution (OpChooseTargets), as gorge asks it
				continue
			}
			if !s.tgtAsksNothing(k, t, e) && s.targetStageAborts(k, t, e) {
				// Gorge's target menu (affordableTargetCandidates) probes the
				// CR 601.2g window and withholds every candidate of a convoke
				// cast the announced picks plus the pool cannot complete: a
				// required target aborts the cast (cast_begin.go's "no legal
				// target"), an up-to target asks nothing and payCast reverses.
				if !t.UpTo {
					s.reverseCast(k)
					return false
				}
				s.bld().ti = kop.MaxTargets
				s.nextStage(k)
				continue
			}
			if e.kind == seSpell && k.t.Cards[e.card].HasModeCost && !s.spreeAffordable(k) && !s.charmSeqSlot(k, ti) {
				// the same census for a Spree cast whose chosen modes cost
				// more than it can pay (kw_spree.go); a sequential charm ask
				// has none (askCharmSeqSlot reads the legal candidates)
				if !t.UpTo {
					s.reverseCast(k)
					return false
				}
				s.bld().ti = kop.MaxTargets
				s.nextStage(k)
				continue
			}
			if k.gen != nil && k.gen.anyCopyCast && s.copyCastTargetAbort(k, t) {
				// a mode-gated required target of a paid copy cast the pool
				// cannot cover (cast_copycast.go)
				s.reverseCast(k)
				return false
			}
			if k.gen != nil && k.gen.anyWaterbend && s.waterbendTargetAbort(k) {
				// the same census after a waterbend ability's picks
				// (act_waterbend.go)
				if !t.UpTo {
					s.reverseCast(k)
					return false
				}
				s.bld().ti = kop.MaxTargets
				s.nextStage(k)
				continue
			}
			if k.gen != nil && s.tapXTargetAbort(k) {
				// the same census after an ability's tap-another picks took
				// the mana sources its cost needs (cast_tapxtarget.go)
				if !t.UpTo {
					s.reverseCast(k)
					return false
				}
				s.bld().ti = kop.MaxTargets
				s.nextStage(k)
				continue
			}
			if k.gen != nil && k.gen.anyCharmNum {
				if a := s.buildAbility(k); a != nil && !s.charmSeqPrime(k, a, ti) {
					return false // a sequential charm ask (modal_charmseq.go)
				}
			}
			if k.gen != nil && multiSlot(t) {
				switch s.multiTargetStep(k, d, t, uint8(ti)) {
				case mtPosed:
					return true
				case mtAbort:
					return false
				}
				continue
			}
			var buf [MaxOptions]TCode
			n := s.targetCands(k, t, e.ctrl, s.srcSlot(), e.obj, &buf)
			if k.gen != nil {
				n = s.affordableTargets(k, &buf, n)
				if k.gen.anyUniqLater {
					n = s.uniqueChainViable(k, uint8(ti), &buf, n) // tgt_uniquechain.go
				}
				if n == 0 && t.UpTo {
					// gorge asks no zero-minimum target with no legal
					// candidate (cast_begin.go continueCast: "a zero-minimum
					// one with no legal candidate asks nothing"), a
					// trigger's or a spell's (Fiery Annihilation's "up to
					// one target Equipment attached to that creature")
					s.bld().ti++
					continue
				}
			}
			n, narrowed := s.mustTargetSingle(k, e, &buf, s.buildTgtMVDiscardCands(k, ti, &buf, n)) // cost_targetmv.go
			if k.anySelfFlash {
				n = s.flashTgtNarrow(k, e, &buf, n) // cast_selfflashtgt.go
			}
			if n == 0 && !t.UpTo {
				// no legal target: a trigger is removed (CR 603.3d)
				if e.kind == seTrigger {
					s.sp-- // the pushed trigger leaves the stack
					s.ctl = ctlPlaceTriggers
					return false
				}
				if e.kind == seSpell {
					// the offer judged the targets with the card still in
					// its zone; on the stack (CR 601.2a) a target whose
					// legality read that zone can be gone (Consuming
					// Aberration's power counts the caster's graveyard, a
					// flashback cast leaves it): the proposal is reversed
					// (CR 601.2c, 733.1), as gorge's target ask aborts
					// it ("cast aborted: no legal target")
					s.reverseCast(k)
					return false
				}
				if xBoundTarget(k.t, t) {
					s.reverseCast(k) // the offer did not know its X
					return false
				}
				if s.targetPricedStale(k) {
					s.reverseCast(k) // no candidate's own equip price, or target-bound discard, is payable (statics_gen.go, cost_targetmv.go)
					return false
				}
				// an activation was checked feasible and moves nothing
				// before its targets
				panic("kernel: spell/ability without a legal target")
			}
			d.Kind, d.Player = DkTarget, e.ctrl
			if e.kind == seTrigger && t.TFlags&kop.TgfTrigChooser != 0 {
				// gorge TargetingPlayer$ (targetChooserCore / engine/rules/
				// target_modes.go): only the decision's Player moves to the
				// chooser — the queue-time trigger player here — while
				// target legality stays judged from the controller; a referent
				// that left the game fails closed to the controller
				if !s.out(e.trigPl) {
					d.Player = e.trigPl
				}
			}
			addTargetOptions(d, buf[:n], n, t.UpTo && !narrowed)
			return true
		case bsMutatePlace:
			if s.bld().e.mutatedEntry() {
				s.mutatePlaceOptions(k, d) // the CR 702.140b top/under ask (kw_mutate.go)
				return true
			}
			s.nextStage(k)
			continue
		case bsDivide:
			if s.bld().divLeft == 0 {
				s.nextStage(k)
				continue
			}
			s.castDivideOptions(k, d)
			return true
		case bsEvidence:
			if n := s.buildEvidenceN(k); n != 0 {
				if s.graveTotalMV(k, s.bld().e.ctrl) < int(n) {
					// a named amount the graveyard cannot reach: gorge aborts
					// the cast (CR 733.1; cast_targets.go evidenceAsk)
					s.reverseCast(k)
					return false
				}
				s.evidenceStageOpts(k, d, int(n))
				return true
			}
			s.nextStage(k)
			continue
		case bsMana:
			if s.manaStage(k) {
				return false
			}
			if s.winPaused() {
				return s.castWinTapOptions(k, d)
			}
			if s.manaAskWaiting() { // a mana sacrifice's move or a planned tap's reflected pick; the answer floats its mana and this step goes on
				return false
			}
			s.nextStage(k)
			continue
		case bsPay:
			s.finishBuild(k)
			if s.winPaused() && s.buildLive() {
				return s.castWinTapOptions(k, d)
			}
			return false
		default:
			panic("kernel: bad build stage")
		}
	}
}

// pipOptions poses the next hybrid pip's colour (gorge rules manaAsk ->
// pay.ManaAsk, CR 601.2b): one DkChoose/ChGenPip per pip, mode = a colour
// whose face leaves the whole cost (X included, the later pips any
// colour) payable from the pool and untapped sources -- the first face
// when none does, as gorge offers. It reports whether it asked.
func (s *State) pipOptions(k *prep, d *Decision) bool {
	e := &s.bld().e
	// the faces are announced before the targets (CR 601.2b, 601.2c): gorge's
	// pending cast prices them with the modifiers composed for no target, so a
	// ValidTarget$ reduction (Strong Back's {3} off an Aura aimed at its
	// creature) waits for the answer rather than taking the cheapest target
	was := s.g.noTgtRed
	s.g.noTgtRed = was || e.nt == 0 && !s.targetsAnswered()
	cost := s.buildCost(k)
	s.g.noTgtRed = was
	if s.buildingPowerUp(k) {
		cost = s.buildCostCharge(k) // the faces are priced against the CR 702.193b charge, as gorge's pip ask reads the reduced cost
	}
	if cost.Hyb[0] == 0 {
		return false
	}
	var av avail
	// the window's sources are what the payment can spend (CR 106.6): a
	// restricted grant (Mm'menon's blue for a spell cast from anywhere other
	// than the hand) is no unit of a pip ask the building hand warp cannot
	// spend it on, as gorge's announceFeasible probes the same sources the
	// window can activate (the X ask's availXWindow keeps the same rule).
	// A dynamic {T}, sacrifice source (Lotus Blossom) is one of those too:
	// manaWindowAsk lists every untapped mana-ability source (CR 601.2g), so
	// announcing its colour face leaves the cost payable through it even
	// though the cast's payment planner prices no cast with it
	// (planCastDynSacSkip) -- the face's feasibility is the window's read,
	// not the planner's (tail-74 pair 25, Nature's Chant's {G/W}).
	av.dynSac = true
	av.xd, av.xdOn = s.payDescNow(NoObj), true
	s.availCastWindowFor(k, e.ctrl, &av)
	if e.kind == seAbility {
		s.excludeTapSource(k, &av)
		if s.rbAny(e.ctrl) {
			// The restricted mana the activation's payment may spend is a
			// unit of its pip ask too (CR 106.6): gorge's announceFeasible
			// reads AvailableFor, whose restricted batches the pay spends
			// first (Gwenna's creature-only {R} beside a Souleater's pip).
			d := s.payDescNow(NoObj)
			if m := s.restrFloatAdmits(k, e.ctrl, &d); m != 0 {
				s.restrAvailAdd(e.ctrl, m, &av)
			}
		}
	} else if s.rbAny(SeatIx(e.ctrl)) {
		s.restrAvail(k, e.ctrl, e.card, s.restrOriginOfEntry(e), &av) // the restricted mana the spell may spend, as the X ask reads it
	}
	if e.kind == seSpell {
		s.addDeferredUnits(k, e.ctrl, &av) // mana_deferred.go
	}
	s.addPipTapsDefer(k, e, &av)
	d.Kind, d.Sub, d.Player = DkChoose, ChGenPip, e.ctrl
	if cost.Hyb[0] == kop.HybTwobrid {
		s.pipOptionsTb(k, d, cost, &av)
		return true
	}
	first, second := hybColours(cost, 0)
	for _, c := range [2]int{first, second} {
		r := cost.Resolve(c)
		if e.flags&sfAnyMana != 0 && e.kind == seSpell {
			r = hybridGeneric(anyTypePips(r)) // the pips still to announce are payable by any mana too
		}
		rx := r.AtX(int(e.x))
		// the may-play any-colour rider (CR 609.4b) lets a coloured unit pay a
		// face of another colour: gorge's announceFeasible prices the face under it
		if s.faceReachable(k, e.ctrl, &av, &rx, 0) || s.reflAmtFaceReachable(k, e.ctrl, &av, &rx, 0) || s.bld().bfl&bflAnyColor != 0 && av.affordsAnyColor(&rx, 0) || hybGateMutation(s.bld().pipN) {
			d.add(MakeAction(AkChoose, 0, 0, uint8(c)))
		}
	}
	if d.N == 0 {
		d.add(MakeAction(AkChoose, 0, 0, uint8(first)))
	}
	return true
}

// addTargetOptions adds a single-object target ask's candidates and, unless a
// MustTarget static narrowed the ask, the empty answer of an "up to one".
func addTargetOptions(d *Decision, cands []TCode, n int, upTo bool) {
	for i := 0; i < n; i++ {
		d.add(MakeAction(AkTarget, 0, cands[i], 0))
	}
	if upTo {
		d.add(MakeAction(AkTarget, 0, NoTarget, 0))
	}
}

func max8(a, b uint8) uint8 {
	if a > b {
		return a
	}
	return b
}

// modeTargetFeasible: the mode's target slot t has a candidate. The modes are
// announced before X (CR 601.2b), so a slot bounded by X (Confront the Past's
// "mana value X or less") is judged with X pending, as an offer's census does
// (xBoundPending): no X makes a target of what the rest of the filter rules
// out, and any other object may fit some X (gorge castModeAsk's xPending).
func (s *State) modeTargetFeasible(k *prep, t *kop.TargetSpec) bool {
	e := &s.bld().e
	if s.g.probe.kind == 0 && xBoundTarget(k.t, t) {
		if e.kind == seSpell {
			s.g.probe = probe{kind: probeSpell, src: NoSlot, card: e.card, ctrl: e.ctrl}
		} else {
			s.g.probe = probe{kind: probeAbility, src: s.srcSlot(), ctrl: e.ctrl}
		}
		ok := s.hasTarget(k, t, e.ctrl, s.srcSlot(), e.obj)
		s.g.probe = probe{}
		return ok
	}
	return s.hasTarget(k, t, e.ctrl, s.srcSlot(), e.obj)
}

// modesPick is the number of modes the build's ability a picks at bsModes:
// its own ModesPick, a teamworked cast's "choose both" (kw_teamwork.go), an
// entwined cast's every feasible mode (kw_entwine.go; entwineNone: no mode
// has a target), or CharmNum$ over a dynamic count (dyn;
// modal_charmcmp.go). buildStep's mode stage and pickKeepsOpen
// (searchapi.go) both read it.
func (s *State) modesPick(k *prep, a *kop.Ability) (pick uint8, entwineNone, dyn bool) {
	pick = a.ModesPick
	if k.teamwork {
		if tw := s.twModes(k); tw != 0 {
			pick = tw
		}
	}
	if k.entwine {
		if n, ok := s.entwineModes(k); ok {
			if n == 0 {
				return 0, true, false
			}
			pick = n
		}
	}
	if k.gen != nil && k.gen.anyCharmV {
		if c, isDyn := s.charmCap(k); isDyn {
			return c, false, true
		}
	}
	return pick, false, false
}

// modeFeasible: mode m's mandatory targets have candidates (and, for a marked
// GenericChoice charm, its UnlessCost$ is payable).
func (s *State) modeFeasible(k *prep, a *kop.Ability, m int) bool {
	return s.modeFeasibleGate(k, a, m, true)
}

// modeFeasibleTargets is modeFeasible without the AfCharmTrigger UnlessCost$
// gate: the eligible list gorge's placement ask removes a trigger on
// (trigger_queue.go askTriggerModes removes on an empty eligible list, and
// keeps the trigger on the stack unasked when only the UnlessCost$ gate
// empties the non-empty list).
func (s *State) modeFeasibleTargets(k *prep, a *kop.Ability, m int) bool {
	return s.modeFeasibleGate(k, a, m, false)
}

// charmModesHaveTargets reports whether some not-yet-chosen mode of the
// ability being built passes the target (and ChoiceRestriction) half of
// modeFeasible: the eligible list gorge's placement ask removes a marked
// trigger on (trigger_queue.go askTriggerModes).
func (s *State) charmModesHaveTargets(k *prep, a *kop.Ability) bool {
	for m := 0; m < int(a.NModes); m++ {
		if s.bld().e.mode&(1<<m) != 0 {
			continue
		}
		if s.modeFeasibleTargets(k, a, m) {
			return true
		}
	}
	return false
}

func (s *State) modeFeasibleGate(k *prep, a *kop.Ability, m int, unless bool) bool {
	if k.gen != nil && k.gen.anyCharmPick && s.charmPickBarred(a, s.bld().e.obj, m) {
		return false // ChoiceRestriction$: chosen before (modal_charmpick.go)
	}
	if unless && a.AFlags&kop.AfCharmTrigger != 0 && !s.modeUnlessPayable(k, a, m, s.bld().e.ctrl) {
		return false // a GenericChoice mode whose UnlessCost$ the controller cannot pay (modal_unless.go)
	}
	for i := 0; i < int(a.NTargets); i++ {
		t := &a.Targets[i]
		if t.UpTo || (a.TgtModes[i] != 0 && a.TgtModes[i]&(1<<m) == 0) {
			continue
		}
		if !s.modeTargetFeasible(k, t) {
			return false
		}
	}
	if s.bld().e.kind == seSpell && k.t.Cards[s.bld().e.card].HasModeCost {
		return s.spreeModeAffordable(k, m) // kw_spree.go
	}
	return true
}

func (s *State) excludeTapSource(k *prep, av *avail) {
	sl := s.srcSlot()
	if sl == NoSlot {
		return
	}
	a := &k.t.Cards[s.bld().e.card].Abilities[s.bld().e.ab]
	if a.Cost.Flags&kop.CostTap == 0 || !s.canTapForMana(k, sl) {
		return
	}
	pc := &k.cards[s.cardAt(sl)]
	if k.gen != nil {
		pc = s.manaPCGen(k, sl)
	}
	s.removeSrc(k, av, sl, pc)
}

func (s *State) applyBuild(k *prep, a Action) {
	if s.winUnlessPayer() != 0 {
		s.applyCastWinUnless(k, a) // the colour window's unless ask (mana_askcolour.go)
		return
	}
	if s.bld().bfl&bflWinTap != 0 {
		s.applyCastWinTap(k, a)
		return
	}
	if k.gen != nil && s.g.mt.active && s.bld().stage == bsTargets {
		if s.g.mt.slot == mtCharm {
			s.applyCharmTarget(k, a)
			s.syncBuild()
			return
		}
		s.applyMultiTarget(k, a)
		s.syncBuild()
		return
	}
	e := &s.bld().e
	switch a.Kind() {
	case AkChoose:
		if s.bld().stage == bsMiracle {
			s.answerMiracleReveal(k, a)
			return
		}
		if s.bld().stage == bsGift {
			s.answerGift(k, a)
			break
		}
		if s.bld().stage == bsCasualty {
			s.answerCasualty(k, a)
			break
		}
		if s.bld().stage == bsConspire {
			s.answerConspire(k, a)
			return
		}
		if s.bld().stage == bsMutatePlace {
			s.answerMutatePlace(k, a) // the placement answer rides the entry's mode (kw_mutate.go)
			return
		}
		if s.bld().stage == bsDefiler {
			s.answerDefiler(a)
			return
		}
		if s.bld().stage == bsEvidence {
			s.answerCostEvidence(k, a)
			break
		}
		if s.bld().stage == bsAltAdd {
			part := uint8(a.Target()) // code-ok: the either-or part (0 to 2)
			s.bld().altAdd = altAddBuildOf(part)
			s.nextStage(k)
			if !s.altAddPayable(k, part) && !s.altAddOpenTargets(k) && !s.altAddPipsFirst(k) {
				if !s.requiredTarget(k) && k.t.Cards[e.card].BeholdN == 0 &&
					s.altAddPickPayable(k, part) && s.windowUnpricedOpen(k, e) {
					// The choice's census prices no unit of a source the CR
					// 601.2g window can still fund the part from (a deferred
					// Condition-split source, a graveyard mana one, gorge
					// castWindowCensusComplete): gorge keeps the cast alive to
					// the mana stage, whose fallback window (a chosen mana part
					// that changed the plan's cost, manaStep's HasAltAdd arm)
					// pays what the part owes and reverses the cast only when
					// it cannot finish it (CR 733.1). The part's non-mana costs
					// are payable (a window pays no discard), so only its mana
					// waits.
					return
				}
				if k.t.Cards[e.card].BeholdN != 0 && !s.requiredTarget(k) {
					// The seat chose an unpayable part of a behold-or-mana
					// cost: gorge pays through its fallback CR 601.2g
					// window first, which can pose a tap-another pick, and
					// reverses the cast when the window cannot finish it
					// (CR 733.1). manaStep runs that window, so this
					// choice only defers to it.
					s.bld().altAbort = true
					return
				}
				// gorge offers an unpayable part too (Config.GorgeAltAdd);
				// choosing it undoes the cast and returns to priority;
				// gorge reverses the cast (CR 733.1), the card moving back
				// from the stack to the end of its owner's hand
				s.altAddWindowTap(k)
				s.reverseCast(k)
			}
			return
		}
		if s.bld().stage == bsDivide {
			s.answerCastDivide(k, a.Source())
			s.syncBuild()
			return
		}
		if s.bld().stage == bsCosts && s.bld().pickK == pickSubCtr {
			s.recordSubCtr(Obj(a.Source()), a.Mode())
			return
		}
		if s.bld().stage == bsCosts && s.bld().pickK&pkExile != 0 {
			s.answerCostObj(a)
			return
		}
		if s.bld().stage == bsDelve {
			s.answerDelvePick(a)
			return
		}
		if s.bld().stage == bsConvoke {
			s.bld().pickK = convokePickMask | pickKind(a.Mode()&7)
			s.bld().pickLeft = 1
			s.recordPick(Obj(a.Source()))
			s.bld().pickK = 0
			s.convokeDebugTapAtPick(Obj(a.Source()))
			return
		}
		if s.bld().stage == bsCosts || s.bld().stage == bsTapCost || s.bld().stage == bsPush { // bsPush: Station's pick
			s.recordPick(Obj(a.Source()))
			return
		}
		if s.bld().stage == bsPips {
			if s.buildIsTb(k) {
				s.answerPipTb(a.Mode())
				return
			}
			s.bld().setPipCol(s.bld().pipN, a.Mode())
			s.bld().pipN++
			return
		}
		if s.repeatAnswerStage() {
			s.answerMultikick(k, a)
			return
		}
		e.x = objWord(a.Mode()) // X
		s.nextStage(k)
	case AkDone:
		if s.bld().stage == bsModes {
			s.bld().modesN = 255 // a multi-pick charm closed with its minimum met
			if k.gen != nil && k.gen.anyDilemma {
				s.buildModesChosen(k, s.buildAbility(k)) // trig_dilemma.go
			}
			s.nextStage(k)
			s.syncBuild()
			return
		}
		if s.bld().stage == bsConvoke {
			s.bld().pickK = 0
			s.nextStage(k)
			return
		}
		if s.bld().stage == bsDelve {
			s.endDelveStage(k)
			return
		}
		if s.bld().stage == bsEvidence {
			s.answerCostEvidence(k, a)
			s.syncBuild()
			return
		}
		if s.bld().stage == bsCasualty {
			s.teamworkFinish() // the Teamwork election closed (kw_teamwork.go)
			return
		}
		if s.bld().stage != bsTapCost {
			panic("kernel: bad build action")
		}
		if s.bld().pickK == pkWaterbend {
			s.waterbendDone() // a Waterbend pick closed (act_waterbend.go)
			return
		}
		s.tapPowerDone() // a CostTapPower pick closed (kw_crewsaddle.go)
	case AkMode:
		if ab := s.buildAbility(k); ab != nil && ab.Repeats() {
			e.mode = ab.ModeAdd(e.mode, int(a.Mode())) // a count per mode (kop/repeat.go)
		} else {
			e.mode |= 1 << a.Mode()
		}
		s.bld().modesN++
		if k.gen != nil && k.gen.anyCharmPick {
			if e.kind != seAbility { // an activation can still be reversed: recorded at payment
				s.charmPickRecord(k, a.Mode()) // modal_charmpick.go
			}
		}
	case AkTarget:
		ti := s.bld().ti
		e.tgt[ti] = a.Target()
		if a.Target() != NoTarget {
			if isObjTarget(a.Target()) {
				e.tver[ti] = s.objs[a.Target()].ver
			} else if isStackTarget(a.Target()) {
				s.stackTgtPicked(e, ti, a.Target()) // its stack identity (tgt_stackability.go)
			}
			if ti+1 > e.nt {
				e.nt = ti + 1
			}
			if k.gen != nil && k.gen.crimeOn {
				// the plain target step takes one pick per ask: the ask
				// completes here (act_commitcrime.go crimePick)
				s.crimePick(k, a.Target(), true)
			}
		}
		s.bld().ti++
	default:
		panic("kernel: bad build action")
	}
	s.syncBuild()
}

// payCastParts pays a spell's costs other than its mana: the planned sources when a
// discard comes first, the cost picks, life.
func (s *State) payCastParts(k *prep, ep *stackEntry, anyColor bool) {
	e := *ep
	if s.discardPicked() && s.bld().bfl&bflLowered == 0 && !s.retraceConvoked(k, &e) {
		// gorge's planner picks the sources at priority, before the
		// discard is chosen: the cards discarded for the cost still
		// count toward the hand demand (HandReserve, rank key 6). A
		// lowered cast has no plan: its window pays (finishBuild)
		cost := s.buildCost(k)
		if e.flags&sfAnyMana != 0 || anyColor {
			s.tapRiderPlan(k, e)
		}
		if s.rbAny(e.ctrl) {
			// restricted mana this spell may spend pays first (payRestrSpend):
			// the sources tap for what it leaves (manaStep tapped them already
			// when the plan ran there; this keeps the retap a no-op)
			cost = s.restrShort(k, e.ctrl, e.card, s.restrOriginOfEntry(ep), cost)
		}
		s.tapForRider(k, e.ctrl, &cost, int(e.x), e.obj, anyColor)
	}
	s.snowPreSpend(k, &e)
	s.spentPreSpend(k, &e) // a producer-tagged Count$CastTotalManaSpent (mana_spenttag.go)
	s.payPicks(k)
	s.payBlightPicks(k)
	if e.flags&sfKicked != 0 && k.gen != nil && k.gen.anyOptCost {
		s.payOptEvidence(k) // a paid OptionalCost's evidence part (cost_optionalevidence.go)
	}
	if e.kind == seSpell && k.gen != nil && k.gen.anyEvTargets {
		s.payTargetsEvidence(k) // a spell's mandatory evidence part (cost_collectevidencex.go)
	}
	if pc := s.buildPickCost(k); pc != nil && pc.Flags&kop.CostPayLife != 0 {
		s.payLifeCost(k, e.ctrl, pc, uint8(e.x))
	}
	if pc := s.buildPickCost(k); pc != nil && pc.Flags&kop.CostPayEnergy != 0 {
		s.payEnergy(e.ctrl, pc) // a Squad/Replicate payment's energy part, scaled to the count (kw_squadreplicate.go)
	}
	if k.gen != nil && k.gen.anyRaiseLife {
		s.payRaiseLife(k) // a RaiseCost PayLife<N> the chosen target owes (cost_raiselife.go)
	}
	if n := s.bld().payEvidence; n > 0 {
		s.payMayEvidence(k) // a may-play cast's alternative cost: the picked evidence (kop.StMayPayEvidence)
	}
	if s.bld().payLifeMV {
		s.payMayPlayLife(k) // a may-play cast's alternative cost: life equal to its mana value (cast_mayplaypaylife.go)
	}
	if n := s.bld().payEnergy; n > 0 {
		s.payEnergyN(e.ctrl, n) // a may-play cast's alternative cost: the static's energy (kop.StMayPayEnergy)
	}
	if k.phyMana {
		s.payPhyrexianLife(k) // the two-life faces (mana_phyrexian.go)
	}
}

// finishBuild pays the entry (bsPay): the cost picks, life, then the mana from the pool.
func (s *State) finishBuild(k *prep) {
	e := s.bld().e
	anyColor := s.bld().bfl&bflAnyColor != 0
	if e.kind == seAbility && e.mode != 0 && k.gen != nil && k.gen.anyCharmPick {
		s.charmPickRecord(k, uint8(bits.TrailingZeros8(uint8(e.mode))))
	}
	switch e.kind {
	case seSpell:
		if s.bld().pipShort {
			s.reverseCast(k) // the pip window ran dry: nothing of the cost is paid (loweredPipWindow)
			return
		}
		if k.t.Cards[e.card].HasModeCost && !s.spreeAffordable(k) {
			s.spreeCastWindowAbort(k) // kw_spree.go
			return
		}
		// a window that went on after its tap-another pick (bflPayDone) found the cost's
		// other payments made
		payDone := s.bld().bfl&bflPayDone != 0
		_, wbSpell := s.waterbendPartFor(k, &e)
		if wbSpell && s.waterbendTargetAbort(k) {
			if s.waterbendPickCount() > 0 {
				// the picks stranded a cost a complete census prices
				// (waterbendTargetAbort's probe): gorge reverses the cast
				// before any mana ability (reverseStrandedPayment, CR 733.1)
				s.reverseCast(k)
				return
			}
			s.spreeCastWindowAbort(k) // no pick committed: the window taps as it walks, then aborts (CR 733.1)
			return
		}
		if !payDone {
			s.payCastParts(k, &e, anyColor)
		}
		cost := s.buildCost(k)
		if (e.flags&sfAnyMana != 0 || anyColor) && s.bld().bfl&bflLowered == 0 && !payDone {
			s.tapRiderPlan(k, e) // (a lowered cast has no plan: its window below)
		}
		obsPool, obsOK := s.obsWinPool(e.ctrl)
		if e.flags&sfFree != 0 && cost != (kop.ManaCost{}) || s.madnessPlainPay(k, &e) || e.trigPl == trigPlMiracle {
			if !s.payFreeCast(k, &e, &cost, anyColor) {
				return
			}
		} else if k.gen != nil && k.gen.anyConvoke && s.tapPaysEntry(k, &e) {
			if !s.payConvoke(k, &e, &cost, e.flags&sfAnyMana != 0, anyColor) || s.winPaused() {
				return
			}
			if k.gen.anyCastProv {
				s.bld().e.prov |= uint8(min(s.convokedAmount(), 31)) << 3 // Convoked$Amount (trig_gravedrawn.go)
			}
			s.stampConvoked(k) // kw_convokelist.go: the cast's convoked creatures, beside the count above
		} else if s.bld().bfl&bflLowered != 0 && !s.loweredPoolPays(k, &e, xFolded(cost, int(e.x)), anyColor) {
			// a lowered cast pays what its witness left unpaid (Eaten
			// Alive's {3}{B} part, chosen after it; an announced X past the
			// witness) through gorge's mana window: no payment plan exists
			// (pair 4512); the window offers only the sources still useful
			// (pairs 10163 20476)
			xc := xFolded(cost, int(e.x))
			if !s.loweredWindowOK(k, e.ctrl, &xc, e.flags&sfAnyMana != 0, s.bld().bfl&bflAnyColor != 0, cost.X != 0) || s.winPaused() {
				return // stranded: the cast was reversed; or the window waits on a tap-another pick
			}
		} else if (k.t.Cards[e.card].HasModeCost || wbSpell) && cost.X == 0 {
			// gorge's planner declines a Spree face ("shape:modal_cost"):
			// it pays through the mana window (kw_spree.go)
			if !s.payCastWindow(k, e.ctrl, &cost, e.flags&sfAnyMana != 0, s.bld().bfl&bflAnyColor != 0) {
				return
			}
		} else if k.gen != nil && s.delvePaysEntry(k, &e) {
			// gorge's planner declines a delve cast ("shape:contribution",
			// payment_plan.go), so its CR 601.2g window ran at manaStep
			// (mana_window.go branch 3) and what is left pays from the pool;
			// a pool that cannot finishes the cast reversed (CR 733.1). The
			// abort reverses the push, not the window's mana abilities: the
			// tapped sources and the floated mana stay (cast_commit.go
			// abortCast; reverseCast touches neither).
			xc := xFolded(cost, int(e.x))
			if !s.windowSpellSettled(k, e.ctrl, &xc, anyColor) {
				s.reverseCast(k)
				return
			}
			// payFromPool folds the announced X itself (XGeneric), like
			// payRider's pool arm: the folded copy above is only the
			// window's settled check
			if m := s.restrPoolAdmits(k, e.ctrl); m != 0 {
				// the restricted mana the spell admits, which the settled
				// check counted, pays first (CR 106.6)
				s.payRestrSpend(k, e.ctrl, m, &cost, int(e.x), e.obj, anyColor)
			} else {
				s.payFromPoolRider(k, e.ctrl, &cost, int(e.x), anyColor)
			}
		} else if s.rbAny(e.ctrl) {
			s.payRestrRider(k, e.ctrl, &cost, int(e.x), e.obj, anyColor) // an Angel spell spends Giada's {W}
		} else if k.gen != nil && s.delvePaysEntry(k, &e) && !s.loweredPoolPays(k, &e, xFolded(cost, int(e.x)), anyColor) {
			// a granted-delve cast's payment ran through the manual CR 601.2g
			// window in manaStep; when even that leaves the cost unpaid the
			// cast is reversed (gorge abortCast, CR 733.1). Declining the
			// delve picks is legal (CR 702.66a "If you do"), and the window's
			// sources may run out afterwards. (A lowered or restricted payment
			// has its own arm above and keeps it.)
			s.reverseCast(k)
			return
		} else {
			s.payRider(k, e.ctrl, &cost, int(e.x), e.obj, anyColor)
		}
		if s.winPaused() {
			return // a free or Spree cast's window waits on a tap-another pick (mana_window.go)
		}
		if defilerOn(k) {
			s.payDefilerLife(k) // the answered Defilers' life, one loss, once the mana is paid: gorge pays it with the cast, and a cast its mana cannot finish is rewound unpaid (cost_defiler.go)
		}
		s.obsWinSettle(k, e.ctrl, obsPool, obsOK)
		if k.gen != nil && k.gen.anyManaHaste {
			s.hasteSettle(e.ctrl) // mana_hastefloat.go
		}
		s.payDelvePicks() // gorge payCast exiles the delved cards after the mana
		s.paySacsGen(k)
		s.bld().e.flags &^= sfFbGranted
		if wbSpell && s.bld().bfl&bflPushed != 0 {
			s.payWaterbend(k) // the announced taps, after the mana (act_waterbend.go)
		}
		s.syncBuild()
		if e.mode&modeBestowed != 0 && e.bestowedEntry() {
			s.bestowPaid(&e) // gorge's pay-time FlagBestowed (kw_bestow.go)
		}
		// a free cast, or a paid play (no WithoutManaCost$ True), with
		// ReplaceGraveyard$ Exile carries bit 4
		// as sfFreeGY once the build bit is gone (a non-copy spell entry;
		// resolveTop tests it only on a copy)
		if s.freePlayCast() && s.g.freeP&freeGY != 0 && s.bld().bfl&bflPushed != 0 {
			s.stack[s.sp-1].flags |= sfFreeGY
		}
		if k.retrace && s.bld().bfl&bflPushed != 0 && jumpStartEntry(k, &e) && !DebugJumpStartNoExile {
			// a paid jump-start cast is exiled whenever it leaves the stack
			// (CR 702.84a; gorge FlagJumpstart): the flashback family's mark,
			// stamped only now (kw_jumpstart.go)
			s.stack[s.sp-1].flags |= sfFlashback
		}
		// ForgetPlayed$ True: this free cast, or this paid play's cast, now
		// sits on the stack (CR 601.2a), the point where gorge's PlayDone pass
		// sees it and drops it from the remembered set. A cast refused before
		// the push, or reversed while its cost was being paid (CR 733.1),
		// never reaches this commit and keeps its card remembered.
		if s.freePlayCast() && s.g.freeP&freeForget != 0 && s.bld().bfl&bflPushed != 0 {
			s.forgetRemGen(e.obj)
		}
		s.rememberPlayedCommit(e.obj) // RememberPlayed$ True (cast_playremember.go)
		s.imprintPlayedCommit(e.obj)  // ImprintPlayed$ True (cast_playimprint.go)
		if k.gen != nil && k.gen.anyHist {
			s.histCast(k, &e, &cost)
		}
		if k.gen != nil && k.gen.anyFirstCast {
			s.noteFirstCast() // cast_firstcast.go
		}
		if k.gen != nil && k.gen.anyManaHaste {
			s.manaHasteRider(k) // mana_spentrider.go
		}
		s.notePaidConspire(k, &e) // cost_paidcount.go: before the spell's own cast trigger reads Count$Conspired
		s.onCast(k, &e)
		s.conspireTrigger(k, &e)
		s.casualtyTrigger(k, &e)
		s.passes = 0
		s.ctl = ctlPriority
	case seAbility:
		// gorge composes the mana cost before any cost is paid (CR 601.2f
		// before 601.2h): a sacrificed source (a Clue's {2}, sacrifice) must
		// still read its reduction, and an own ReduceCost$ counting the
		// source's counters still reads them after the source is sacrificed
		// (Exploding Barrel, Quest for the Necropolis)
		var pre kop.ManaCost
		early := k.gen != nil && (k.gen.anyAbReduce || k.gen.anyOwnReduce)
		if early {
			pre = s.buildCostCharge(k)
		}
		// CR 119.4, 733.1: the mana window's mana abilities may have paid life
		// (Starting Town's {T}, Pay 1 life) after the offer priced this
		// activation's fixed PayLife<N> payable. gorge charges the life at
		// payment and reverses the activation when it no longer is
		// (cast_commit.go), leaving the taps and floating mana; the spell
		// build rechecks the same at bsCosts. The PayLife<X> form (owed 0) is
		// bounded by the X ask.
		if s.buildLifeShort(k, e.ctrl) { // a LifeIdent part too (cost_lifeident.go)
			s.reverseCast(k)
			return
		}
		s.payAbilityCosts(k, &e)
		if k.phyMana {
			s.payPhyrexianLife(k) // an activation's two-life faces
		}
		cost := pre
		if !early {
			cost = s.buildCostCharge(k)
		}
		cost = s.waterbendXCharge(k, &e, cost) // a Waterbend<X> pick pays one generic of the folded X (act_waterbend.go)
		if m := s.restrActNow(k, e.ctrl); m != 0 {
			s.payRestrSpend(k, e.ctrl, m, &cost, int(e.x), NoObj, false) // an ability its restriction admits spends it first
		} else {
			s.payRider(k, e.ctrl, &cost, int(e.x), NoObj, anyColor && s.convAnyAll(k, e.ctrl)) // the any-colour conversion's pool route (convActRoute)
		}
		if k.gen != nil && k.gen.anyWaterbend && s.bld().bfl&bflPushed != 0 { // a failed waterbend payment reversed the activation
			s.payWaterbend(k)
		}
		s.paySacsGen(k)
		s.syncBuild()
		if k.gen != nil && k.gen.anyAbilityCast && s.bld().bfl&bflPushed != 0 {
			s.fireAbilityCast(k, &e) // trig_abilitycast.go
		}
		s.passes = 0
		s.ctl = ctlPriority
	case seTrigger:
		s.syncBuild()
		s.ctl = ctlPlaceTriggers
	}
	if s.parkedWaiting() {
		s.ctl = ctlExileOrder // a cost's parked move (repl_exilemark.go)
	}
}

// payFreeCast pays what a cost-waived cast still owes (CR 601.2f, 118.9d).
// A free may-play cast is one of gorge's potential plays when its planner
// prices the raise, so the witness taps the sources by object ID
// (pay.CompareSteps) rather than the manual window's battlefield order: a
// land played this turn can carry the lower object ID (tail-64 pair 75). A
// free cast mid-resolution (Etali) has no priority plan and keeps the
// window (pair 9954), as does a raise the plain planner cannot price (a
// tap-another mana ability pays it), which the window's walk reaches. The
// plan's payment spends the restricted mana this cast admits before the
// ordinary units of its colour (payRestrRider, CR 106.6), as every other
// cast does (the s.rbAny arm below): Karn, Legacy Reforged's artifact-only
// {C} pays the raise, and the census source stays untapped.
func (s *State) payFreeCast(k *prep, e *stackEntry, cost *kop.ManaCost, anyColor bool) bool {
	if e.flags&sfFree != 0 && e.flags&sfMayPlay != 0 && s.bld().bfl&bflLowered == 0 &&
		e.flags&sfAnyMana == 0 && !anyColor && cost.X == 0 && e.x == 0 &&
		s.castRestPriced(k, e.ctrl, e.obj, cost) {
		s.payRestrRider(k, e.ctrl, cost, int(e.x), e.obj, false)
		return true
	}
	return s.payCastWindow(k, e.ctrl, cost, e.flags&sfAnyMana != 0, s.bld().bfl&bflAnyColor != 0)
}

func (s *State) push(e stackEntry) {
	if int(s.sp) >= MaxStack {
		panic("kernel: stack full")
	}
	s.stack[s.sp] = e
	s.sp++
}

// abProwess marks a kernel-native prowess trigger (no CardDef ability).
const abProwess uint8 = 254

// onCast fires cast triggers and prowess in one walk over the listeners
// in gorge's battlefield order (player 0's list, then player 1's): per
// permanent its SpellCast triggers (own, then granted), then one
// kernel-native prowess per granting static (gorge checks the printed
// face's triggers, then one granted keyword trigger per granting static).
func (s *State) onCast(k *prep, e *stackEntry) {
	if s.cfg&cfgCommander != 0 && s.bld().origin == kop.ZoneCommand {
		// CR 903.8 counts a cast as it is committed to the stack; a
		// reversed cast never reaches here
		if j := s.cmdSlot(e.ctrl, e.obj); j >= 0 && *s.cmdCastAt(e.ctrl, j) < 255 {
			*s.cmdCastAt(e.ctrl, j)++
		}
	}
	pc := &k.cards[e.card]
	if k.gen != nil && pc.types&(kop.TInstant|kop.TSorcery) != 0 && s.g.isCast[e.ctrl] < 255 {
		s.g.isCast[e.ctrl]++
	}
	var pm slotMask
	// a face-down spell is a creature spell (CR 708.4); a bestowed one is an Aura spell (CR 702.103b)
	if (!pc.creature || e.bestowedEntry()) && pc.types&kop.TLand == 0 && !e.faceDown() {
		for m := s.ctrlM[e.ctrl].and(s.occ); m.any(); m = m.rest() {
			sl := m.first()
			// a printed prowess is the card's own SpellCast trigger; the
			// kernel-native trigger covers granted prowess only
			if k.gen != nil && k.gen.anyProwessGrant {
				if s.prowessGrantCount(k, sl) > 0 {
					pm = pm.with(sl)
				}
			} else if s.kw(k, sl)&kop.KwProwess != 0 && k.cards[s.cardAt(sl)].kw&kop.KwProwess == 0 {
				pm = pm.with(sl)
			}
		}
	}
	lm := s.subs[kop.TrigSpellCast].and(s.occ)
	if k.gen != nil && k.gen.grantTrigEv&(1<<kop.TrigSpellCast) != 0 {
		lm = s.grantTrigHosts(k, lm)
	}
	if k.gen != nil && k.gen.gainsTrigEv&(1<<kop.TrigSpellCast) != 0 {
		lm = s.gainsTrigHosts(k, lm) // trig_gainedtrig.go
	}
	if e.ctrl != 0 && !e.faceDown() {
		// the spell's own cast trigger: gorge walks the stack on seat 0's
		// pass, after seat 0's battlefield and before every later seat's
		// (trig_selfcast.go), so a caster beyond seat 0 queues it before
		// its own battlefield listeners
		s.castFromStack(k, e)
	}
	if lm.or(pm).any() {
		var ord [MaxPerm]Slot
		n := s.listenerOrder(lm.or(pm), &ord)
		for _, sl := range ord[:n] {
			if lm.has(sl) {
				if k.gen != nil {
					// a self cast trigger (TfSelf) reads the spell cast, never
					// the permanent carrying it: skipped here, fired from the
					// stack by fireSelfCast
					// a deferred source's TriggersWhenSpent$ rider queues after the walk (fireDeferredRider)
					s.slotTriggers(k, sl, func(a *kop.Ability) bool {
						return a.Trig.Event == kop.TrigSpellCast && a.Trig.Flags&kop.TfSelf == 0 && !s.deferRider(k, sl, a)
					}, func(l trigListener, a *kop.Ability) {
						s.castTrigGen(k, l, a, e)
					})
				} else {
					s.castTrigVanilla(k, sl, e)
				}
			}
			if pm.has(sl) {
				p := &s.perms[sl]
				n := 1
				if k.gen != nil && k.gen.anyProwessGrant {
					n = max(s.prowessGrantCount(k, sl), 1)
				}
				for i := 0; i < n; i++ {
					np := s.npend
					s.enqueue(p.obj, s.objs[p.obj].ver, s.cardAt(sl), abProwess, p.ctrl, NoObj, e.ctrl, 0)
					s.panharmKeyword(k, sl, kop.TrigSpellCast, NoObj, np)
				}
			}
		}
	}
	if e.ctrl == 0 && !e.faceDown() {
		s.castFromStack(k, e)
	}
	if k.gen != nil {
		s.castTrigGraves(k, e)
		s.eachCommandTrigger(k, kop.TrigSpellCast, func(l trigListener, a *kop.Ability) {
			s.castTrigGen(k, l, a, e)
		})
		s.fireEmblems(k, kop.TrigSpellCast, e.ctrl, e.obj, func(a *kop.Ability) bool {
			return s.matchCardGen(k, a.Trig.Filter, e.card, e.ctrl, e.ctrl, e.obj)
		})
	}
	if k.gen != nil && k.gen.anyDelaySpell && s.g.ndp != 0 {
		// gorge checkEventDelayedTriggers: after the face triggers, before
		// the cascade triggers (trig_delayedspell.go)
		s.fireDelayedSpell(k, e)
	}
	if k.gen != nil && k.gen.uses.has(useUntilCastOv) {
		s.dropUntilCastOv(k, e) // an Effect's SpellCast end (Soul Sculptor): gorge's fireStaticDelayed, same walk (static_ovendevent.go)
	}
	if k.gen != nil && k.gen.anyDeferred {
		s.fireDeferredRider(k, e) // gorge fireManaSpentTriggers: after the cast triggers, before cascade
	}
	if k.gen != nil && k.gen.anyCascade && !DebugIgnoreCascade {
		s.queueCascade(k, e)
	}
	// the Effect grants' cast-driven lifetime (ForgetOnCast$) ends at this
	// completed-cast moment, after the cascade triggers: gorge cast_commit.go
	// calls queueCascadeTriggers and only then effectCastSweep, so the cast
	// the grant is for still sees it (Dark Apostle's granted cascade fires
	// this very cast). A stack-grant emblem carries its own Forget filter
	// (kop.Emblem.Forget); a CastWithFlash emblem keeps its Static.Filter2.
	if k.anyEmbFlash || k.anyEmbForget {
		s.embFlashForget(k, e)
	}
}

// castTrigGraves queues the SpellCast triggers that work from a graveyard
// (TriggerZones$ Graveyard, Shambling Cie'th; CR 113.6k), after the battlefield's.
func (s *State) castTrigGraves(k *prep, e *stackEntry) {
	for _, c := range k.gen.graveTrig {
		cd := &k.t.Cards[c]
		for pp := uint8(0); pp < s.nSeats(); pp++ {
			if s.out(pp) {
				continue
			}
			pl := &s.pl[pp]
			for i := 0; i < int(pl.graveN); i++ {
				o := pl.grave[i]
				if s.objs[o].card != c {
					continue
				}
				for j := range cd.Abilities {
					a := &cd.Abilities[j]
					if a.Kind == kop.AbTriggered && a.Trig.Zone == kop.ZoneGraveyard && a.Trig.Event == kop.TrigSpellCast && !s.gravePrintedHidden(k, o) {
						s.castTrigGen(k, trigListener{obj: o, sl: NoSlot, ctrl: pp, card: c, ab: uint8(j)}, a, e)
					}
				}
			}
		}
	}
}

// castTrigVanilla queues the SpellCast triggers of the listener at ls (a
// hand-written table) that spell e matches.
func (s *State) castTrigVanilla(k *prep, ls Slot, e *stackEntry) {
	lp := &s.perms[ls]
	cd := &k.t.Cards[s.cardAt(ls)]
	for i := range cd.Abilities {
		a := &cd.Abilities[i]
		if a.Kind != kop.AbTriggered || a.Trig.Event != kop.TrigSpellCast || a.Trig.Flags&kop.TfSelf != 0 {
			continue // a self cast trigger fires from the stack (fireSelfCast)
		}
		if !whoseOK(a.Trig.Whose, lp.ctrl, e.ctrl) || !s.matchCardAt(k, a.Trig.Filter, e.card, e.ctrl, lp.ctrl, e.obj) {
			continue
		}
		s.enqueue(lp.obj, s.objs[lp.obj].ver, s.cardAt(ls), uint8(i), lp.ctrl, e.obj, e.ctrl, 0)
	}
}

// targetedOne is one target code t of entry e chosen: its BecomesTarget
// triggers, then the ward of a permanent its controller does not control.
func (s *State) targetedOne(k *prep, e *stackEntry, t TCode) {
	if isPlayerTarget(t) {
		// A player target's BecomesTarget watchers (gorge's TargetsChosen
		// player half: ValidTarget$ You/Player/Opponent beside a permanent
		// list). The object walk below never reaches it, so it has its own.
		if k.gen != nil && s.evLive(kop.TrigBecomesTarget) {
			s.becameTargetPlayer(k, t, e) // trig_becomestarget.go
		}
		return
	}
	if !isObjTarget(t) {
		return // a stack ability (tgt_stackability.go)
	}
	ob := &s.objs[t]
	if ob.zone != kop.ZoneBattlefield {
		if ob.zone == kop.ZoneStack && k.gen != nil && k.gen.btSpell && s.evLive(kop.TrigBecomesTarget) {
			s.btSpellTarget(k, Obj(t), e) // trig_becomestarget.go
		}
		return
	}
	sl := ob.slot
	p := &s.perms[sl]
	nb := s.npend // the BecomesTarget walk's first pending trigger (wardBeforeGranted)
	if s.evLive(kop.TrigBecomesTarget) {
		s.becameTarget(k, sl, e)
		// after the walk: this targeting is not an earlier one (gorge's
		// same-stack-object skip), but the next one must read it, even when no
		// FirstTime line was live to queue here (mechBtTurn; trig_counterfirst.go)
		s.mSlSet(k, mechBtTurn, sl)
	}
	fd := s.faceDown(k, sl)
	disguise := fd && s.faceDownWard(k, sl) // never a manifested permanent (CR 701.40a)
	// The ward must survive the layer-6 walk: a face-down Disguise
	// permanent's ward is a base keyword, so "loses all abilities"
	// removes it (CR 702.168b, 613.1f).
	if p.ctrl == e.ctrl || s.kw(k, sl)&kop.KwWard == 0 {
		return
	}
	if k.gen != nil && k.gen.anyWardGrant {
		s.wardGranted(k, sl, ob, e, disguise, nb) // the printed ward and each granted one (kw_ward.go)
		return
	}
	np := s.npend
	if !disguise && s.pileAt(k, sl) != nil {
		s.printedWards(k, sl, ob.ver, e) // each card of the pile (kw_ward.go)
	} else {
		amt := wardAmt(&k.t.Cards[s.cardAt(sl)])
		if disguise {
			amt = 2 // CR 702.168b: a face-down Disguise permanent has ward {2}
		}
		s.enqueueWard(e, p.obj, ob.ver, s.cardAt(sl), p.ctrl, e.ctrl, amt)
		s.panharmKeyword(k, sl, kop.TrigBecomesTarget, e.obj, np)
	}
	s.wardBeforeGranted(k, p.obj, nb, np)
}

// enqueueWard queues the ward trigger e's targeting of a permanent answers,
// carrying e's stack identity so the trigger answers that ability and not the
// topmost one of the same source at placement: a sibling ability of the same
// source can be pending in one batch (a doubler's copy), so the stack is not
// authoritative then (CR 603.3b, 701.6a). A spell has no identity stamp: its
// trigObj names it directly (wardedIndex).
func (s *State) enqueueWard(e *stackEntry, o Obj, ver uint8, c CardID, ctrl, tpl uint8, amt int16) {
	np := s.npend
	s.enqueue(o, ver, c, abWard, ctrl, e.obj, tpl, amt)
	if s.npend > np && e.kind != seSpell {
		s.pend[np].wardSid = e.sid
	}
}

// checkWard: a spell or ability an opponent controls that targets a
// permanent with ward triggers the ward (kernel-native trigger, abWard).
func (s *State) checkWard(k *prep, e *stackEntry) {
	var cs crimeSt
	crimeOn := k.gen != nil && k.gen.crimeOn
	if crimeOn {
		cs.n0 = int(s.npend)
	}
	for i := 0; i < int(e.nt); i++ {
		s.targetedOne(k, e, e.tgt[i])
		if crimeOn {
			s.crimeStep(k, e, &cs, e.tgt[i], int8(i), -1)
		}
		if k.gen != nil && e.xi != 0 {
			// a multi-object slot's other objects (Run Away Together)
			x := s.xtOf(e)
			for j := 0; j < int(x.n); j++ {
				if x.slot[j] == uint8(i) {
					s.targetedOne(k, e, x.code[j])
					if crimeOn {
						s.crimeStep(k, e, &cs, x.code[j], -1, int8(j))
					}
				}
			}
		}
	}
	if crimeOn {
		s.crimeEnd(k, e, &cs)
	}
}

const abWard uint8 = 253

// abCascade marks a kernel-native cascade trigger (CR 702.85a; no CardDef
// ability): its source is the cascade spell, trigAmt its mana value. Every
// ab at or above it is kernel-native (no Abilities entry to index). It was
// 249 until abMiracle (kw_miracle.go) took that value to stay above it, and
// 248 until abSiegeDefeat (face_battle.go) did.
const abCascade uint8 = 247

// abStorm marks a kernel-native storm trigger (CR 702.40a; no CardDef
// ability): its source is the spell, trigObj the same spell, trigAmt the
// number of spells cast before it this turn (kw_storm.go).
const abStorm uint8 = 250

// abDelayed marks a delayed triggered ability (OpDelayedTrigger).
const abDelayed uint8 = 252

// --- putting pending triggers on the stack (APNAP; gorge trigger_queue.go) ---

// placeTriggers puts pending triggers on the stack: the active player's
// first (they resolve last). With two or more pending for one player a
// TriggerOrder decision picks which goes on the stack next.
func (s *State) placeTriggers(k *prep, d *Decision) bool {
	if s.orderPlace > 0 {
		// an answered ordering round: push its triggers in pick order (each
		// then asks its targets), as gorge pushes the ordered group
		idx := s.ordList[0]
		copy(s.ordList[:], s.ordList[1:s.orderPlace])
		s.orderPlace--
		for i := 0; i < int(s.orderPlace); i++ {
			if s.ordList[i] > idx {
				s.ordList[i]--
			}
		}
		s.takePending(k, int(idx))
		return false
	}
	if s.npend == 0 {
		// placing triggers keeps the priority holder and the pass count
		// (gorge grantPriority emits Priority{holder, Passes})
		s.ctl = ctlPriority
		return false
	}
	if k.gen != nil && k.gen.anyStaticTrig && s.placeStaticTriggers(k, d) {
		// a Static$ True trigger resolved off the stack, before the
		// CR 603.3b ordering ask (gorge resolveStaticTriggers); the loop
		// re-enters to scan the queue again (trig_mayplaystatic.go)
		return false
	}
	p := s.active
	n := s.pendCount(p)
	if n == 0 {
		// CR 603.3b: APNAP order, each player in turn order from the
		// active player (gorge sortPendingTriggers over AliveFrom(Active))
		for {
			p = s.nextAlive(p)
			if n = s.pendCount(p); n != 0 || s.duel() {
				break
			}
		}
	}
	if s.orderLeft == 0 && n >= 2 {
		// gorge KTriggerOrder is one Min=Max=n multi-select over the
		// group: every one of its n picks is posed, the last one too, and
		// the group is pushed only once the order is complete
		s.orderLeft = uint8(n)
		s.orderN = 0
	}
	if s.orderLeft > 0 {
		d.Kind, d.Player = DkTriggerOrder, p
		for i := 0; i < int(s.npend); i++ {
			if pt := &s.pend[i]; pt.ctrl == p && !s.ordered(uint8(i)) {
				d.add(MakeAction(AkOrder, TCode(pt.obj), TCode(i), s.orderOccurrence(i, p)))
			}
		}
		return true
	}
	for i := 0; i < int(s.npend); i++ {
		if s.pend[i].ctrl == p {
			s.takePending(k, i)
			return false
		}
	}
	panic("kernel: pending trigger not found")
}

// orderOccurrence is pending trigger i's occurrence among the ordering
// group ordered by player p: same source, same controller. gorge numbers a
// repeated option within the one decision (its group, picked ones included),
// so a trigger of the same source that another player controls (a creature
// that left and re-entered under a new controller) does not count.
func (s *State) orderOccurrence(i int, p uint8) uint8 {
	n := uint8(0)
	for j := 0; j < i; j++ {
		if pt := &s.pend[j]; pt.obj == s.pend[i].obj && pt.ctrl == p {
			n++
		}
	}
	return n
}

func (s *State) ordered(i uint8) bool {
	for j := 0; j < int(s.orderN); j++ {
		if s.ordList[j] == i {
			return true
		}
	}
	return false
}

func (s *State) applyTriggerOrder(k *prep, a Action) {
	s.ordList[s.orderN] = uint8(a.Target()) // code-ok: a pending-trigger index (AkOrder)
	s.orderN++
	s.orderLeft--
	if s.orderLeft == 0 {
		s.orderPlace = s.orderN
		s.orderN = 0
	}
}

// takePending removes pending trigger i and starts building it.
func (s *State) takePending(k *prep, i int) {
	pt := s.pend[i]
	copy(s.pend[i:s.npend-1], s.pend[i+1:s.npend])
	s.npend--
	// the trigger's push is progress: gorge's TriggerPush event clears the
	// no-progress abort counts (emit's suppression rule), so a cast reversed
	// before it may be redone after it (CR 733.2; noProgress)
	s.touchN++
	// A stale warp / unearth / destroy / exile promise, or an incarnation-tracked
	// one (Decayed), still triggers and is put on the stack (CR 603.7); it
	// resolves doing nothing to the new object (CR 400.7: resolveDelayed and
	// resolveTrig check the version), as gorge's resolveTop does.
	*s.bld() = build{e: stackEntry{kind: seTrigger, obj: pt.obj, srcVer: pt.srcVer, card: pt.card, ab: pt.ab, ctrl: pt.ctrl,
		trigObj: pt.trigObj, trigPl: pt.trigPl, trigSA: pt.trigSA, trigSASid: pt.wardSid, trigAmt: pt.trigAmt, li: pt.li, remVer: pt.remVer, remSet: pt.skw&skwRem != 0, x: pt.x, trigMV: pt.trigMV, grp: pt.grp, skw: pt.skw &^ (skwRem | skwMany | skwAtkPl | skwAtkCtrl), defSeat: pt.defSeat}}
	if pt.skw&skwMany != 0 {
		s.dpManyVers(&s.bld().e)
	}
	if pt.skw&skwAtkPl != 0 {
		// the bound attack was on a player (combat.go fireAttacksGen): the
		// entry keeps it in mode, outside settleSrcKw's reach, so a trigger
		// whose attacker leaves before it resolves still damages the
		// defending player (CR 603.3c, 608.2h); seAtkCtrl beside it, the
		// attack was on the trigger's own controller, keeps the stall
		s.bld().e.mode |= seAtkPlayer
		if pt.skw&skwAtkCtrl != 0 {
			s.bld().e.mode |= seAtkCtrl
		}
	}
	s.bld().e.tgt = noTargets
	if pt.saWord() != 0 {
		// a BecomesTarget player half's targeted seat rides defSeat while
		// pending (pendingTrig); it is a trigger referent, not an attack
		// trigger's defender
		s.bld().e.btPl = pt.defSeat
	}
	if pt.ab == abWard && pt.wardSid != 0 {
		// the ability this ward trigger answers, by the identity captured when
		// checkWard queued it: a sibling ward may counter it first, and a newer
		// ability of the same source is not the one it targets (CR 603.3b, 701.6a)
		s.bld().e.tver[0] = pt.wardSid
	}
	s.bld().stage = stageFirst[seTrigger]
	if pt.ab == abMiracle {
		s.bld().stage = bsMiracle // asked before it is put on the stack (kw_miracle.go)
		s.ctl = ctlBuild
		return
	}
	if k.gift {
		s.giftPushed(k, &pt)
	}
	s.pushBuild(k)
	if pt.ab >= abCascade {
		return
	}
	s.ctl = ctlBuild
}

// pickCosts are the cost flags paid by choosing objects.
const pickCosts = kop.CostDiscard | kop.CostSac | kop.CostTapX

// buildCostAsks poses bsCosts' next cost-object pick of the entry e being
// built (costObjOptions' forage / exile pick, then sacrifice, the counter
// removals, discard): false when none is owed. An escape cast (trigPlEscape,
// kw_escape.go) follows gorge's costObjectAsks order (cast_begin.go): its
// behold and the spell's own sacrifice / discard asks first, then exAsk's
// escape fodder (costObjOptions) last.
func (s *State) buildCostAsks(k *prep, d *Decision, e *stackEntry) bool {
	return k.costObj && e.trigPl != trigPlEscape && s.costObjOptions(k, d) ||
		e.trigPl == trigPlEscape && s.beholdOptions(k, d) ||
		s.costPickOptions(k, d, kop.CostSac) || s.subCtrOptions(k, d) ||
		k.subAmong && s.subAmongOptions(k, d) || s.costPickOptions(k, d, kop.CostDiscard) ||
		e.trigPl == trigPlEscape && k.costObj && s.costObjOptions(k, d)
}

// costPickOptions poses the next pick for the pick costs in allowed of the
// entry being built (a spell's additional costs live on its spell
// ability). gorge's order: the tap-creatures cost before X (continueCast's
// tapPermanentCostAsk), then at payment, after the mana abilities
// (costObjectAsks, CR 601.2h), sacrifice, then discard; each is one multi-select
// there and one pick per object here. A tap cost with exactly N candidates
// is paid without asking (gorge cast_asks.go:488); sacrifice and discard
// are asked even then. The picks are paid with the rest of the cost.
func (s *State) costPickOptions(k *prep, d *Decision, allowed kop.CostFlags) bool {
	e := &s.bld().e
	if e.kind == seTrigger || s.bld().pickK == pkWaterbend {
		return false
	}
	pc := s.buildPickCost(k)
	if pc == nil {
		return false
	}
	src := s.srcSlot()
	for {
		if s.bld().pickK == 0 {
			rest := pickKind(pc.Flags&allowed) &^ s.bld().donePicks
			if rest == 0 {
				return false
			}
			s.bld().pickK = rest & -rest
			s.bld().pickLeft = pickCount(pc, s.bld().pickK)
			if s.bld().pickK == pkDiscard && pc.DiscardX {
				s.bld().pickLeft = uint8(e.x) // Discard<X/Spec>: the announced X (0 asks nothing)
			}
			if s.bld().pickK == pkDiscard {
				s.bld().pickLeft += pc.Discard2N // the second discard part's picks follow (cost_discardfiltered.go)
			}
			if s.bld().pickK == pkSac && pc.SacHalf {
				s.bld().pickLeft = uint8(min(s.sacOwed(k, e.ctrl, pc, src), 255)) // cost_sachalf.go
			} else if s.bld().pickK == pkSac && pc.N == 0 {
				s.bld().pickLeft = uint8(e.x) // Sac<X/Spec>: the announced X (cost_sacx.go; 0 asks nothing)
			}
			if s.bld().pickK == pkSac && k.gen != nil && k.gen.uses.has(useCostProg) {
				if mp := multiSacProg(k, s.buildAbility(k)); mp != nil {
					s.bld().pickLeft = multiSacUnits(mp) // every Sac atom's units (cost_progsac.go)
				}
			}
		}
		if s.bld().pickLeft == 0 {
			s.bld().donePicks |= s.bld().pickK &^ pickSubCtr // a posed counter pick stepped again owes no done bit
			s.bld().pickK = 0
			continue
		}
		d.N = 0
		need := int(s.bld().pickLeft)
		if mp := s.pickMultiSac(k); mp != nil {
			need = s.multiSacCands(k, mp, e.ctrl, src, d) // the current Sac atom's units (cost_progsac.go)
		} else {
			s.costCands(k, pc, src, d)
		}
		if s.bld().pickK == pkSac && int(d.N) < need || s.bld().pickK == pkDiscard && d.N == 0 ||
			s.bld().pickK == pkTapX && e.kind == seSpell && int(d.N) < int(s.bld().pickLeft) {
			// no card left to discard, or too few permanents to tap: a free cast begun without
			// the offer's cost census (Wishing Well's Play, a discover's Guardian of the Great
			// Door) reverses here, as gorge's discardAsk and tapPermanentCostAsk abort (CR 733.1)
			s.sacShort(k, d)
			return true
		}
		if s.bld().pickK == pkDiscard && pc.DiscardRandom {
			s.randomDiscardPick(d)
			d.N = 0
			continue
		}
		if s.bld().pickK == pkTapX && int(d.N) == int(s.bld().pickLeft) {
			for i := 0; i < int(d.N); i++ {
				s.recordPick(Obj(d.Options[i].Source()))
			}
			d.N = 0
			continue
		}
		break
	}
	d.Kind, d.Player = DkChoose, e.ctrl
	switch s.bld().pickK {
	case pkDiscard:
		d.Sub = ChCostDiscard
	case pkSac:
		d.Sub = ChCostSacrifice
		if pc.ExileBf {
			d.Sub = ChCostExile // Exile<N/Spec> from the battlefield: gorge's exile ask (cost_exilebf.go)
		}
	default:
		d.Sub = ChCostTap
	}
	return true
}

// costCands lists the candidates for the current pick kind.
func (s *State) costCands(k *prep, c *kop.Cost, src Slot, d *Decision) {
	e := &s.bld().e
	switch s.bld().pickK {
	case pkDiscard:
		pl := &s.pl[e.ctrl]
		// a filtered discard (CostDiscardFiltered) offers only the hand
		// cards matching Cost.Filter (cost_discardfiltered.go); past the
		// first part's picks a second part offers its own (Discard2F).
		// Dream Halls' dynamic cost offers the cards sharing a colour with
		// the spell being cast (Cost.DiscardSharesCastColor).
		_, f, fmatch := discardPart(c)
		share := c.DiscardSharesCastColor
		if s.discardPartTwo(c) {
			fmatch, f, share = c.Discard2F != 0, c.Discard2F, false
		}
		for i := 0; i < int(pl.handN); i++ {
			o := pl.hand[i]
			if s.picked(o) || o == e.obj {
				continue
			}
			if share && !s.handSharesColor(k, o, e.obj) || !share && fmatch && !s.matchCardGen(k, f, s.objs[o].card, e.ctrl, e.ctrl, o) {
				continue
			}
			d.add(MakeAction(AkChoose, TCode(o), 0, 0))
		}
	case pkSac, pkTapX:
		for m := s.ctrlM[e.ctrl]; m.any(); m = m.rest() {
			sl := m.first()
			o := s.perms[sl].obj
			if s.picked(o) || !s.matchPerm(k, c.Filter, sl, e.ctrl, src) || s.bld().pickK == pkSac && !c.ExileBf && s.sacBlocked(k, sl) {
				continue
			}
			if s.bld().pickK == pkTapX && (s.perms[sl].flags&pfTapped != 0 || (sl == src && c.Flags&kop.CostTap != 0)) {
				continue
			}
			d.add(MakeAction(AkChoose, TCode(o), 0, 0))
		}
	}
}

func (s *State) recordPick(o Obj) {
	s.bld().picks[s.bld().pickN] = o
	s.bld().pickKs[s.bld().pickN] = s.bld().pickK
	s.bld().pickN++
	s.bld().pickLeft--
}

func (s *State) picked(o Obj) bool {
	if !s.buildLive() {
		// arm B's picks are another arm's stale bytes outside a build: an
		// offer-time census (costObjPayable's returnCands) must not read a
		// finished build's picks
		return false
	}
	for i := 0; i < int(s.bld().pickN); i++ {
		if s.bld().picks[i] == o && s.bld().pickKs[i]&convokePickMask != convokePickMask {
			return true
		}
	}
	return false
}

// payPicks pays the chosen pick costs in gorge's payCast order: discards,
// then taps, then sacrifices (cast_commit.go).
// discardPicked reports whether the entry being built discards cards for
// its cost.
func (s *State) discardPicked() bool {
	for i := 0; i < int(s.bld().pickN); i++ {
		if s.bld().pickKs[i] == pkDiscard {
			return true
		}
	}
	return false
}

func (s *State) payPicks(k *prep) {
	if s.bld().pickN == 0 {
		return
	}
	// the counters removed for a cost leave together at payment (gorge
	// settleSubCounterParts), the creatures keeping them through the asks
	for i := 0; i < int(s.bld().pickN); i++ {
		if f := s.bld().pickKs[i]; f&pickSubCtr != 0 {
			if ob := &s.objs[s.bld().picks[i]]; ob.zone == kop.ZoneBattlefield {
				pp := &s.perms[ob.slot]
				s.touchSl(ob.slot)
				pp.seeCtr(s)
				if c := int(uint8(f)); pp.ctrN(s, c) > 0 {
					s.subCtrFire(k, ob.slot, c, 1) // trig_counterremoved.go
				}
			}
		}
	}
	for _, f := range [3]pickKind{pkDiscard, pkTapX, pkSac} {
		if f == pkTapX && k.costObj && !s.escBfEntry(k) {
			s.payExilePicks() // after the discards (gorge payCast)
		}
		s.payPickKind(k, f)
	}
	if k.gen == nil && s.escBfEntry(k) {
		s.payExilePicks() // the escape cast's graveyard exiles follow its permanent's (paySacsGen otherwise)
	}
}

// payPickKind pays the picks of kind f the build collected (payPicks' per-kind
// pass; the cost-program walker pays one atom's kind at a time).
func (s *State) payPickKind(k *prep, f pickKind) {
	// the cost's tap parts are one tapping action (gorge paidcost.go's
	// BatchTap bracket; trig_tapall.go)
	tb := f == pkTapX && s.tapBatchOpen(k)
	for i := 0; i < int(s.bld().pickN); i++ {
		if s.bld().pickKs[i] != f {
			continue
		}
		o := s.bld().picks[i]
		ob := &s.objs[o]
		switch f {
		case pkDiscard:
			if ob.zone == kop.ZoneHand {
				if s.bld().e.kind == seSpell && k.gen != nil && k.gen.anyDiscRef {
					s.bld().e.trigObj = o // RefDiscarded (value_discardedref.go)
				}
				if !s.parkCost(k, o, parkDiscard, 0) {
					s.discardObj(k, o)
				}
			}
		case pkTapX:
			if ob.zone == kop.ZoneBattlefield {
				was := s.perms[ob.slot].flags & pfTapped
				s.perms[ob.slot].flags |= pfTapped
				s.touch(o)
				if was == 0 {
					if k.gen != nil && s.evLive(kop.TrigTaps) {
						if g := k.gen; g.anyTWTap && s.bld().e.kind == seSpell && s.bld().e.flags&sfKicked != 0 && k.t.Cards[s.bld().e.card].Teamwork != 0 {
							s.fireTapsTW(k, ob.slot) // a teamwork election pick (trig_params.go)
						} else {
							s.fireTaps(k, ob.slot)
						}
					}
					s.markTapped(k, ob.slot) // only a tap that happens marks
				}
				if k.gen != nil && k.gen.crewBy != nil {
					s.noteCrewPick(k, ob.slot) // CrewedThisTurn marks (filter_combatwords.go)
				}
			}
		case pkSac:
			// gorge taps the planned sources before any cost is paid
			// (CR 601.2g-h), so every sacrifice pick waits for the
			// mana (paySacsGen): a sacrificed Elf still counts for
			// Elvish Archdruid's mana (pair 9100)
			if ob.zone == kop.ZoneBattlefield && k.gen == nil {
				if s.pickExiles(k) {
					s.leave(k, ob.slot, kop.ZoneExile, false) // Exile<N/Spec>: no sacrifice (cost_exilebf.go)
					continue
				}
				s.fireSac(k, ob.slot)
				s.leave(k, ob.slot, kop.ZoneGraveyard, false)
			}
		}
	}
	s.tapBatchClose(tb)
}

// occurrence is pending trigger i's index among the pending triggers with
// the same source object (queue order): the disambiguator for two
// simultaneous triggers from one source.
func (s *State) occurrence(i int) uint8 {
	n := uint8(0)
	for j := 0; j < i; j++ {
		if s.pend[j].obj == s.pend[i].obj {
			n++
		}
	}
	return n
}

// NumPending is the number of triggered abilities waiting to be put on the
// stack.
func (s *State) NumPending() int { return int(s.npend) }

// PendingTrigger describes pending trigger i (the index an AkOrder's
// target names): its source object, the source's card, the ability index
// in that CardDef (abProwess / abWard for the kernel-native triggers), its
// controller, and its occurrence index among pending triggers from the same
// source.
func (s *State) PendingTrigger(i int) (src Obj, card CardID, ability uint8, ctrl uint8, occurrence uint8) {
	pt := &s.pend[i]
	return pt.obj, pt.card, pt.ab, pt.ctrl, s.occurrence(i)
}

// PendingOrdered is the pending triggers an answered ordering round has yet to push,
// in pick order, by PendingTrigger index.
func (s *State) PendingOrdered() []uint8 { return s.ordList[:s.orderPlace] }

// spellAddCost is card c's additional cost: its spell ability's cost
// (instants, sorceries, Auras) or CardDef.SpellCost (other permanents).
func spellAddCost(k *prep, c CardID) *kop.Cost {
	if ab := k.cards[c].spellAb; ab >= 0 {
		return &k.t.Cards[c].Abilities[ab].Cost
	}
	return &k.t.Cards[c].SpellCost
}

// buildPickCost is the cost whose pick parts the entry being built pays:
// an ability's cost, or a spell's additional cost (the either-or choice
// applied).
func (s *State) buildPickCost(k *prep) *kop.Cost {
	e := &s.bld().e
	switch e.kind {
	case seSpell:
		cd := &k.t.Cards[e.card]
		if cd.HasAltAdd && s.bld().altAdd == 1 {
			return &cd.AltAddCost
		}
		if cd.HasAltAdd && s.bld().altAdd == buildAltAdd2 {
			return &cd.AltAddCost2
		}
		if s.bld().altAdd == buildAltCost {
			if a := s.altAbOf(k); altPickCost(&a.Cost) {
				return &a.Cost // the sacrifice / return / hand-exile alternative cost (Fireblast, Gush, Force of Will; cast_altfree.go)
			}
		}
		if cd.HasEvoke && cd.EvokePick.Flags != 0 && e.evoked() {
			return &cd.EvokePick // the hand-exile evoke cost (kw_evoke.go)
		}
		if e.mode&modeWarped != 0 && e.trigPl != trigPlWarpG && cd.HasWarp && cd.WarpPay.Flags != 0 {
			return &cd.WarpPay // the warp cost's life part (CR 702.185a; kgen lower_warppay.go)
		}
		if s.bld().altAdd == buildBeamGrant {
			g, _ := s.beamGrantor(k, e.ctrl)
			return &k.t.Cards[s.cardAt(g)].FbCost // the return a granted beam me up cast pays (kw_beammeup.go)
		}
		if e.flags&sfFlashback != 0 && cd.FbCost.Flags != 0 && e.flags&sfFbGranted == 0 {
			return &cd.FbCost // a non-mana flashback cost (CR 702.34a; kgen lower_fbcost.go)
		}
		if cd.Escape && e.trigPl == trigPlEscape && cd.EscCost.Flags != 0 && !DebugEscapeSkipExiles {
			if cd.EscBfCost.Flags != 0 && s.bld().donePicks&pkSac == 0 {
				return &cd.EscBfCost // the battlefield exile part, asked before the grave exile (gorge exAsk's token order)
			}
			return &cd.EscCost // the escape cost's exile parts (CR 702.138a; kw_escape.go)
		}
		if k.gen != nil && k.gen.anyKickCost {
			if kc := s.kickerCostPick(k, e); kc != nil {
				return kc // a kicked cast's Sac/Return kicker part (kw_kicker.go)
			}
		}
		if k.gen != nil && k.gen.anyOptCost {
			if oc := optCostPick(k, e); oc != nil {
				return oc // a paid OptionalCost's Blight<N> part (cost_optional.go)
			}
		}
		if k.gen != nil && k.gen.anyMayRaise {
			if rc := s.mayRaisePick(k, e); rc != nil {
				return rc // a may-play cast's non-mana RaiseCost$ (cost_mayplayraise.go)
			}
		}
		if e.trigPl == trigPlEscape {
			// the escape cast's own Sac/Discard additional parts come before
			// its fodder (gorge costObjectAsks: sacrifice, subcounter,
			// discard, then exAsk), so the fodder is owed only once they are
			// posed and paid; while one is owed buildPickCost keeps returning
			// the spell's own cost (CR 702.42a; kw_escape.go)
			own := spellAddCost(k, e.card)
			if pickKind(own.Flags)&pickKind(pickCosts)&^s.bld().donePicks == 0 {
				if ga := s.escapeStatic(k, e.ctrl, s.objs[e.obj].owner(), e.card); ga != nil {
					if ec := escapeFodder(ga); int(ec.N) > s.exilePicks() {
						return ec
					}
				}
			}
			return own
		}
		if retraceEntry(e) {
			// the retrace cast's additional discard-a-land cost (CR 702.81a;
			// kw_retrace.go). A printed Retrace card carries no spell additional
			// cost (kgen refuses it) and retraceGrantBarred withholds a granted
			// retrace on a card that has one, so the spell's own parts are empty.
			if rc := s.retraceCost(k, e); rc != nil {
				return rc
			}
		}
		return spellAddCost(k, e.card)
	case seAbility:
		if a := s.buildAbility(k); a != nil {
			// a StatRaiseAbility pick part is the entry's pick cost while it is
			// owed: gorge's CR 601.2h sac ask covers the raise's part beside
			// the ability's own (cost_abraise.go); the own cost's picks (a
			// discard, the counter removals) follow it. A raised ability with
			// a pick cost of its own is unmodelled on the one pick Cost a
			// build poses (cardset.AbRaiseRefusal).
			if k.gen != nil && k.gen.anyAbRaise &&
				(s.bld().pickK == pkSac || s.bld().pickK == 0 && s.bld().donePicks&pkSac == 0) {
				if pc := s.abRaisePick(k, e); pc != nil {
					return pc
				}
			}
			return &a.Cost
		}
	}
	return nil
}

// pickCostPayable reports whether p can pay cost c's non-mana pick parts
// (and its life) for card or source src (exclude: a hand card not counted).
func (s *State) pickCostPayable(k *prep, p uint8, c *kop.Cost, exclude Obj) bool {
	f := c.Flags
	if f&kop.CostDiscard != 0 && !s.discardPayable(k, p, c, exclude) {
		return false
	}
	if f&kop.CostSac != 0 && s.countCostSac(k, p, c, NoSlot) < s.sacOwed(k, p, c, NoSlot) {
		return false
	}
	if f&kop.CostTapX != 0 && s.countUntapped(k, p, c.Filter, NoSlot) < int(c.N) {
		return false
	}
	if c.CloseEnc && s.chooseEncCands(k, p, nil) < 1 {
		return false // the choose pick owes one candidate (cost_closeenc.go)
	}
	if f&kop.CostPayLife != 0 && s.payLife(k, p) < lifeCostOwed(c) {
		return false
	}
	if f&(costObjFlags|kop.CostPayEnergy) != 0 && !s.costObjPayable(k, p, c, NoObj, exclude) {
		return false
	}
	return true
}

// buildAltAdd2 in build.altAdd: the either-or additional cost's third part
// (CardDef.AltAddCost2, Dusk Mangler's PayLife<4>). Not 2: buildCost's
// alternative-cost branch reads altAdd == buildAltCost (legal_gen.go) with no
// HasAltAdd gate, so a probe priced at altAdd 2 would read gen.altFree (nil
// for an either-or card, prepAltFree) and panic; 4 keeps the three spaces
// apart.
const buildAltAdd2 = 4

// altAddBuildOf is the build.altAdd value the either-or part index builds as:
// 0 and 1 build as themselves, the third part as buildAltAdd2.
func altAddBuildOf(part uint8) uint8 {
	if part == 2 {
		return buildAltAdd2
	}
	return part
}

// altAddPartsN is how many parts card c's either-or additional cost offers:
// two, or three with a lowered third part (altAddCost2, kernel
// altAddOptions).
func altAddPartsN(k *prep, c CardID) uint8 {
	if k.t.Cards[c].AltAddCost2 != (kop.Cost{}) {
		return 3
	}
	return 2
}

// altAddAnyPayable: some part of card c's either-or additional cost is
// payable (gorge altAddAsk: no payable part aborts the cast, CR 733.1).
func (s *State) altAddAnyPayable(k *prep, c CardID) bool {
	for part := uint8(0); part < altAddPartsN(k, c); part++ {
		if s.altAddPayable(k, part) {
			return true
		}
	}
	return false
}

// altAddPayable: part 0 (the spell's own additional cost) or part 1 or 2
// (CardDef.AltAddCost / CardDef.AltAddCost2, whose mana is added to the
// spell's) is payable, the mana from the pool or from what the window can
// still activate (gorge altAddPartPayable, CR 601.2g).
func (s *State) altAddPayable(k *prep, part uint8) bool {
	if !s.altAddPickPayable(k, part) {
		return false
	}
	if part == 0 {
		return true
	}
	e := &s.bld().e
	var av avail
	s.availForBuilt(k, e, &av)
	if k.tapMana {
		s.availTapX(k, e.ctrl, &av) // the window activates a tap-another source (mana_window.go)
	}
	saved := s.bld().altAdd
	s.bld().altAdd = altAddBuildOf(part)
	c := s.buildCost(k)
	s.bld().altAdd = saved
	// the restricted sources the payment may spend (CR 106.6): gorge's window prices them
	// and the filters the window activates, each paying its fee from the other mana (CR 601.2g-h)
	return av.affords(&c, pipMaskOf(&c), 0) || k.restrSrc && s.restrSrcAffords(k, e.ctrl, s.payDescNow(NoObj), &c, &av, NoSlot, 0) ||
		k.gen != nil && k.gen.anyFilt && s.faceReachable(k, e.ctrl, &av, &c, 0)
}

// altAddPickPayable: the part's costs that are no mana (a discard, a sacrifice,
// life, a behold) are payable. No mana ability can pay them, so gorge's target
// menu withholds every candidate when they are not (cast_pricing.go
// affordableTargetCandidates, pay.NonManaCastable), whatever the window holds.
func (s *State) altAddPickPayable(k *prep, part uint8) bool {
	e := &s.bld().e
	if part == 0 {
		return s.pickCostPayable(k, e.ctrl, spellAddCost(k, e.card), e.obj) && s.beholdPayable(k, e.ctrl, e.card, e.obj)
	}
	if part == 2 || part == buildAltAdd2 { // the ask's part index (altAddPayable, the answer) or its build value
		return s.pickCostPayable(k, e.ctrl, &k.t.Cards[e.card].AltAddCost2, e.obj)
	}
	return s.pickCostPayable(k, e.ctrl, &k.t.Cards[e.card].AltAddCost, e.obj)
}

// altAddOptions poses gorge's either-or additional cost ask (cast_asks.go
// altAddAsk, KChoose "altaddcost"): the payable parts first, then the
// unpayable ones, each AkChoose{target: part index (0 the spell's own
// additional cost, 1 CardDef.AltAddCost, 2 CardDef.AltAddCost2), mode:
// option position}.
func (s *State) altAddOptions(k *prep, d *Decision) {
	d.Kind, d.Sub, d.Player = DkChoose, ChAltAdd, s.bld().e.ctrl
	parts := altAddPartsN(k, s.bld().e.card)
	var ok [3]bool
	for part := uint8(0); part < parts; part++ {
		ok[part] = s.altAddPayable(k, part)
	}
	pos := uint8(0)
	passes := 2
	if s.cfg&cfgGorgeAltAdd == 0 && (ok[0] || ok[1] || parts == 3 && ok[2]) {
		passes = 1 // the payable parts only (Config.GorgeAltAdd)
	}
	for pass := 0; pass < passes; pass++ {
		for part := uint8(0); part < parts; part++ {
			if ok[part] == (pass == 0) {
				d.add(MakeAction(AkChoose, 0, TCode(part), pos)) // code-ok: the either-or part
				pos++
			}
		}
	}
}

func (s *State) pendCount(p uint8) int {
	n := 0
	for i := 0; i < int(s.npend); i++ {
		if s.pend[i].ctrl == p {
			n++
		}
	}
	return n
}

// noProgress reports whether nothing happened since the last undone cast
// (the same turn and step, no object written).
func (s *State) noProgress() bool {
	return s.heldTurn == uint16(s.turn) && s.heldStep == s.step && s.heldTouch == s.touchN
}

// pushNoProg arms bflNoProg on the build when the spell or activation being
// pushed is itself no progress: the CR 733.2 hold-out counts the reversal of
// every card, not only beside waterbend or an X-bound ability (gorge
// abortCast arms suppressedCast for any card's second no-progress abort).
func (s *State) pushNoProg(kind uint8) {
	if (kind == seSpell || kind == seAbility) && s.noProgress() {
		s.bld().bfl |= bflNoProg
	}
}

// castHeldOut: gorge holds out a card's cast after its second undo in a
// row with no progress between (cast_commit.go abortCast, CR 733.2: a
// merely reversed action may be redone once), until something happens.
func (s *State) castHeldOut(o Obj) bool {
	return (s.heldN >= 2 && s.heldObj == o || s.objs[o].of&ofHeld != 0) && s.noProgress()
}

// pickKind is a cost pick's kind as build stores it (pickK, pickKs,
// donePicks): the pickable cost flags at their kop bit (all below 1<<14,
// asserted below), so a 2-byte kind keeps State's size although
// kop.CostFlags is 32 bits wide. The cost-pick path converts at its
// boundary (costPickOptions); the bits 14 and 15 are the kernel's own.
type pickKind uint16

const (
	pkSac     = pickKind(kop.CostSac)
	pkDiscard = pickKind(kop.CostDiscard)
	pkTapX    = pickKind(kop.CostTapX)
	pkExile   = pickKind(kop.CostExileGrave)
	// pkForage: donePicks' bit for a posed forage either-or (kop.CostForage
	// is above 16 bits).
	pkForage pickKind = 0x4000
	// pkBlight marks a Blight cost pick (kop.CostBlight is above 16 bits).
	// It carries pkExile's bit so the answer routes to answerCostObj.
	pkBlight pickKind = pickKind(kop.CostAddCtr) | pkExile
	// pkPutLib marks the PutCardToLibFromGrave<1/-1/CARDNAME> self cost
	// pick (kop.Cost.PutLibSelf; a Cost byte, not a flag). It carries
	// pkExile's bit so the answer routes to answerCostObj. It shares bit 13
	// with pkWaterbend: the two cost shapes cannot coexist (PutLibSelf is a
	// graveyard ability's, waterbend is refused outside a battlefield one).
	pkPutLib pickKind = 0x2000 | pkExile
	// pickSubCtr marks a pick (pickKs) that removes one counter, of the
	// kind in its low byte, from the picked creature.
	pickSubCtr pickKind = 0x8000
)

// the pickable flags fit below pkForage
var _ = [1]struct{}{}[(pickCosts|kop.CostExileGrave)>>14]

// subCtrOptions poses the next counter to remove for Quilled Greatwurm's
// "removing six counters from among creatures you control", one counter
// at a time as gorge asks it (rules cast_subcounter.go wildcardCounterAsk):
// every (creature, counter kind) unit with a counter not yet chosen, in
// battlefield order and counter kind order; a lone unit is taken unasked.
func (s *State) subCtrOptions(k *prep, d *Decision) bool {
	if s.bld().subCtr == 0 || s.bld().e.kind != seSpell {
		return false
	}
	e := &s.bld().e
	for {
		n := 0
		for i := 0; i < int(s.bld().pickN); i++ {
			if s.bld().pickKs[i]&pickSubCtr != 0 {
				n++
			}
		}
		if n >= int(s.bld().subCtr) {
			s.bld().subCtr, s.bld().pickK = 0, 0
			return false
		}
		d.N = 0
		for m := s.ctrlM[e.ctrl]; m.any(); m = m.rest() {
			sl := m.first()
			if s.typesGen(k, sl)&kop.TCreature == 0 {
				continue
			}
			o := s.perms[sl].obj
			p := &s.perms[sl]
			var held ctrHeld
			for _, c := range held[:p.heldKinds(s, &held)] {
				if !kop.IsCounterKind(int(c)) {
					continue // CtrLevel is no counter (kw_class.go)
				}
				if p.ctrN(s, int(c)) > s.subCtrPicked(o, ctrMode(c)) {
					d.add(MakeAction(AkChoose, TCode(o), 0, ctrMode(c)))
				}
			}
		}
		if d.N == 0 {
			// gorge aborts a cast whose counters ran out; the offer
			// (creatureCounters) never lets it start short
			s.bld().subCtr, s.bld().pickK = 0, 0
			return false
		}
		if d.N == 1 {
			s.recordSubCtr(Obj(d.Options[0].Source()), d.Options[0].Mode())
			continue
		}
		s.bld().pickK = pickSubCtr
		d.Kind, d.Sub, d.Player = DkChoose, ChCostSubCtr, e.ctrl
		return true
	}
}

// subCtrPicked is the number of counters of kind c already chosen from o.
func (s *State) subCtrPicked(o Obj, c uint8) int {
	n := 0
	for i := 0; i < int(s.bld().pickN); i++ {
		if s.bld().picks[i] == o && s.bld().pickKs[i] == pickSubCtr|pickKind(c) {
			n++
		}
	}
	return n
}

func (s *State) recordSubCtr(o Obj, c uint8) {
	s.bld().picks[s.bld().pickN] = o
	s.bld().pickKs[s.bld().pickN] = pickSubCtr | pickKind(c)
	s.bld().pickN++
}

// poolRPays: p's floating pool, with the restricted mana the cast being built
// may spend, pays its composed cost, so the oracle's lowering of the cast taps
// nothing: a hybrid pip is then paid by whichever face the pool covers
// (a floating {U} and {B} beside an untapped Island pay an evoked Deceit's
// {U/B}{U/B}, CR 601.2h; Flamebraider's {W}{W} floating beside an untapped Mountain pays an evoked
// Catharsis, where a witness over the pool would take the {W}{R} face first
// and tap the Mountain).
func (s *State) poolRPays(k *prep, p uint8, c CardID, o Obj) bool {
	var av avail
	s.availPool(p, &av)
	if s.rbAny(SeatIx(p)) {
		s.restrAvail(k, p, c, s.restrOriginOfObj(o), &av)
	}
	if av.total == 0 {
		return false
	}
	cost := s.buildCost(k)
	// an {X} (a warp cost's) is priced at X = 0, as gorge's witness plans it
	// before the announcement (CR 601.2b)
	return av.affords(&cost, pipMaskOf(&cost), 0)
}

// announcedXBuilding reports whether the cost being built has an announced X
// with no {X} mana that asks X at this stage: PayLife<X>, Sac<X/Spec>,
// ExileFromGrave<X/Spec>, PayEnergy<X> or Discard<X/Spec> (cost_paylifex.go,
// cost_sacx.go, cost_exilex.go, cost_energyx.go, cost_discardfiltered.go).
func (s *State) announcedXBuilding(k *prep) bool {
	g := k.gen
	if g == nil {
		return false
	}
	return (g.anyLifeX && s.lifeXBuilding(k)) ||
		(g.anySacX && s.sacXBuilding(k)) ||
		(g.anyExileX && s.exileXBuilding(k)) ||
		(g.anyBlightX && s.blightXBuilding(k)) ||
		(g.uses.has(useEnergyX) && s.energyXBuilding(k)) ||
		(g.uses.has(useDiscardX) && s.discardXBuilding(k))
}

// tapXAnnStep asks an activation's announced tapXType<X/Spec> pick when the
// table holds one (cost_tapxann.go).
func (s *State) tapXAnnStep(k *prep, d *Decision) bool {
	return k.gen != nil && k.gen.uses.has(useTapXAnn) && s.tapXAnnOptions(k, d)
}

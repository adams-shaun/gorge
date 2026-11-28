package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// Stall classes, and refusing a pair before its game. Cold code.
//
// A stall is one of two things. Capacity: a fixed array or budget ran out, gorge
// has no such limit, and the game was correct up to there. Those are declared
// limits, always counted and never a failure. Unmodelled: gorge does something at
// this point the kernel does not. Those are rule gaps, and a lockstep run fails on
// them. The class belongs to the reason, so a site that stops for a rule gap must
// not borrow a capacity reason's name: the five reasons below exist because sites
// did.

// Reasons for what used to stop under a capacity reason's name.
const (
	StallOutsideType   = 66 // a read of an outside type another source chose: equal or not is unknown (act_choosetype.go; was StallBoard)
	StallExileOnMoved  = 67 // an ExileOnMoved$ permission over two or more remembered cards: gorge ends the whole effect when one leaves (value_validagg.go; was StallMayPlay)
	StallMultiRetarget = 69 // a change-targets ask with a target no declaration holds or more than 8 answers (act_stackrewrite.go)
	StallL6Walk        = 71 // a global lose-all override beside a subtype lord the layer-4 walk reads: the loss check would re-enter the walk (gen l6Stall; static_layer6.go; was StallTables)
	StallLowering      = 72 // a state kgen's lowering is meant to rule out: a read no prep walk provided for, a broken table, an unreachable shape (was StallCtrAdded, StallAddPhase, StallTables, StallBoard)
)

func init() {
	stallNames[StallOutsideType] = "outsidetype"
	stallNames[StallExileOnMoved] = "exileonmoved"
	stallNames[StallMultiRetarget] = "multiretarget"
	stallNames[StallL6Walk] = "l6walk"
	stallNames[StallLowering] = "lowering"
	for _, r := range stallCapacityReasons {
		stallClasses[r] = StallCapacity
	}
	for _, r := range stallUnmodelledReasons {
		stallClasses[r] = StallUnmodelled
	}
	kop.PairGuard = pairRefusal
	kop.PairGuardN = pairRefusalN
}

// StallClass is what kind of stop a stall reason is.
type StallClass uint8

const (
	// stallUnclassed is a reason nobody classed. TestEveryStallHasAClass fails on
	// one, and StallClassOf's callers treat it as unmodelled: a new reason cannot
	// pass as a declared limit by being forgotten.
	stallUnclassed StallClass = iota
	StallCapacity
	StallUnmodelled
)

var stallClasses [NumStall]StallClass

// StallClassOf is reason r's class. StallNone and a reason nobody classed are
// neither capacity nor unmodelled.
func StallClassOf(r uint8) StallClass {
	if int(r) >= len(stallClasses) {
		return stallUnclassed
	}
	return stallClasses[r]
}

// StallIsUnmodelled reports whether reason r is not a declared limit: an
// unmodelled reason, or one nobody classed. False for StallNone.
func StallIsUnmodelled(r uint8) bool {
	return r != StallNone && StallClassOf(r) != StallCapacity
}

var stallCapacityReasons = [...]uint8{
	StallBoard, StallPending, StallStack, StallTables, StallLoop, StallDelayed, StallRemember, StallMayPlay,
	StallDProg, StallEmblem, StallDmgMap, StallXTgt, StallUsed, StallKwRepX, StallLinks, StallFree, StallAsk,
	StallCounters, StallLKI, StallTapPick, StallRegen, StallLook, StallGrants, StallActs, StallLinger, StallSac,
	StallEntered, StallConvoke, StallDelve, StallCastRing, StallPT, StallActRing, StallCharmOpts, StallRefLatch, StallZone,
	StallOptions, StallSrcMark, StallDmgLatch, StallReplCands, StallReplPlusBatch, StallPrevCol, StallColGrant, StallRestrX,
	StallObsSrc, StallDynMana, StallTapExtra, StallExiledWith, StallBreach, StallNetLock, StallPanharmGrant, StallExileGrant, StallCharmPick,
	StallCombatHit, StallFinality, StallPersistMana, StallOptMoves, StallMustBlock, StallRestrSrc, StallFirebend,
	StallImprint, StallExHaste, StallEffEtbCtr, StallAtkGrp, StallParadigm, StallFiltX, StallPlanAlts,
	StallRingPromise,  // more than MaxDelayed live level-3 Ring promises (act_ring.go): a declared limit
	StallCtrAdded,     // a fifth record of genState.ctrAdd; its two non-capacity sites moved to StallLowering
	StallTwoSeat,      // a two-seat-only table in a larger game (stallclass.go): a declared limit
	StallAddPhase,     // a fifth genState.xph entry or a 256th grant; its one non-capacity site moved to StallLowering
	StallUntapLock,    // a fifth source-bound untap lock at once (genState.ul; act_untaplock.go)
	StallTurnRepl,     // the exile-instead table is full of Malicious Eclipse scope records (repl_turnrepl.go)
	StallEmbRem,       // a fifth object in an emblem's remembered set (static_emblemrem.go)
	StallDmgAmt,       // a fifth reader-card object damaged in one turn (genState.dmgAmt; value_dmgamount.go)
	StallDmgMark,      // a second mark of one controller on one player while the first is live (genState.dmk; repl_dmgmark.go)
	StallChooseNumber, // a mid-resolution ChooseNumber's present Max$ resolves above the chosen byte's 254 (repl_choosenumber.go)
	// a blocker of two attackers that two CanBlockAmount$ 1 sources reach:
	// gorge's capacity is three, the second-block record holds two (combat_extrablock.go)
	StallExtraBlockCap,
	StallDmgBatch,   // a ninth DamageDealtOnce line of one DamageAll sweep's batch latched (armRes.dmgB; trig_dmgbatch.go)
	StallRedirCap,   // a fifth Ext DmgRedirect record in one turn (genState.redir; repl_dmgredirect.go)
	StallRedirOrder, // a damage event a redirect record and another replacement both match, or a redirect of a source the kernel does not model: gorge asks the CR 616.1 order (repl_dmgredirect.go)
	// a scaled cumulative upkeep cost past the packed ask (trig_cumulativepay.go)
	StallCumulativeCost,
	StallObjSets,     // a 97th live object-set record (zone_objsets.go)
	StallPrevRider,   // a scoped prevention's rider (gain the prevented life) beside what the kernel does not model (repl_prevx.go)
	StallExTurn,      // more than maxExTurnQ extra-turn grants pending one turn's cleanup (act_extraturn.go)
	StallMeld,        // a seventeenth melded permanent at once (maxMeldLinks; face_meld.go)
	StallMerge,       // a fifth component under one merged permanent, or no free merge record (mergeCap, maxMerged; kw_mutate.go)
	StallConvokedSet, // a seventeenth convoked set held at once, or a seventeenth convoked creature on one cast (kw_convokelist.go)
	StallPayLife,     // an as-enters pay-any-amount-of-life range past the action's mode byte (repl_paylife.go)
	StallToxicGrant,  // an until-end-of-turn toxic grant past perm.spare's three bits (seven), or made while the permanent has lost its abilities (kw_toxicgrant.go)
	StallBandCap,     // a sixteenth simultaneous attacking band: perm.atkPl's high nibble holds maxBands ids (combat_band.go); a capacity, not the old unmodelled formation
}

var stallUnmodelledReasons = [...]uint8{
	StallInfect, StallReplPlus, StallLifeRepl, StallDrawRepl, StallProlif, StallCtrOrder,
	StallShield, StallReplCtr, StallReplLeave, StallCopyFace, StallRoleMulti, StallDefenderPW,
	StallTokAtkAsk, StallEnterDefender, StallEndureN, StallLinkCtr, StallAegis, StallSacOther,
	StallCopyCast, StallNetMana, StallTokenPT, StallStaticAsk, StallHandSize, StallMayRaise, StallUncounterOrder,
	StallEntryOrder, StallCopyAllAsk, StallCloneLayer, StallTokRewrite,
	StallGravePower, // no longer raised: FeatCDAPT evaluates every lowered CDA amount
	StallLandGrant,  // gorge offers both productions of a land with a granted basic type; pcard holds one (static_landtype.go:148,161)
	StallOutsideType, StallExileOnMoved, StallMultiRetarget, StallL6Walk, StallLowering, StallPayLifeShared, StallNoPrevent,
	StallDmgMarkOrder, // a damage event the per-player mark and another replacement both match: gorge asks the CR 616.1 order, which the mark has no candidate for (repl_dmgmark.go)
	StallFbGrantStamp, // a stamped flashback grant beside an own-cost flashback static: gorge offers both granted instances (kw_fbgrant.go)
	StallRestrDefer,   // a non-spell payment only a Taps-deferred restricted source funds: gorge pays it by its prefix search (mana_tapsdefer.go)
	StallComboAnyMix,  // a Combo Any source (Axebane Guardian) beside a census-gap kind the kernel does not chain with it (a restricted or costed grant, a tap-another source, a gated filter; mana_comboany.go)
	StallDiamondMix,   // a Lion's Eye Diamond beside another census-gap kind: gorge's one prefix search activates both (mana_diamondmix.go)
	StallStackKwGrant, // a granted convoke/improvise on a Harmonize or alternative-cost cast: gorge's announcement for those routes is unverified (kw_convoke.go)
	// a requirement- or lure-maximising block declaration with a two-attacker blocker ready: gorge offers its second block too (combat_extrablock.go)
	StallExtraBlockReq,
	// a card with the pay-before-entering replacement entered other than by its cast spell resolving: gorge asks its controller with the move pending, which the kernel's entry does not model (repl_paybeforeetb.go)
	StallPayETB,
	// an attack tax beside a part its walk does not model: an attack requirement, a Taps watcher, a mana source of another shape (combat_attacktax.go)
	StallAtkTax,
	StallBlkTax,            // a block tax beside a part its source walk does not model (combat_blocktax.go)
	StallMyriadPW,          // no longer raised: a Myriad ask's walker arm is modelled (kw_myriad.go)
	StallChoosePlayerOrder, // an as-enters opponent choice beside another object's enters replacement: gorge asks the CR 616.1 order (repl_chooseplayer.go)
	StallTextChange,        // a ChangeText whose from word the target's face reads: gorge rewrites the face, the kernel holds no text (act_changetext.go)
	StallPrevNext,          // a depleting prevent-the-next-N shield and another damage replacement match one event, or a shield amount of 255 or more (repl_prevnext.go)
	StallOffZonePT,         // an off-battlefield P/T read of a card a live AffectedZone$ All P/T grant boosts (static_offzonept.go)
	StallRadMill,           // a rad drain's mill whose graveyard move competes between replacements: gorge asks the order mid-drain (act_radiation.go)
	StallZeroAltShared,     // a {0} may-play alternative beside a free, pay-life or otherwise priced permission, or a second one: two of gorge's casts would share one mode (cast_mayzeroalt.go)
	StallEmbAltShared,      // a second Effect-delivered alternative-cost emblem beside the first, the card's own alternative cost, or a free may-play admission: two of gorge's casts would share one canon code (cast_embaltcost.go)
	StallBand,              // no longer raised: a band declaration's accepted candidate now forms the band (CR 702.22d-k, combat_band.go); the value stays for old recordings
	StallDredge,            // a draw-replacement body (repl_draw.go) or another unresumable draw path meets a dredge candidate: gorge asks, the kernel cannot suspend there (kw_dredge.go)
	StallPrevScopeCopy,     // a filtered scoped prevention resolving from a copy of its card: the record cannot find its filters again from the copier's object (repl_prevscopefilter.go)
	StallGainsOf,           // a gained (GainsAbilitiesOf$) limited, once-each-turn, loyalty, exhaust, host-cost or off-battlefield ability, or one past index 63 (static_gainsof.go)
	StallExileRider,        // a dies-to-exile rider (Kalitas's Zombie token) that competes with another replacement, whose source left before the move, or whose prog asks: gorge orders or resolves it in full (repl_exilerider.go)
	StallRetraceGrant,      // a granted retrace offer the retrace walk does not price: gorge offers the cast, the kernel withholds it (kw_retrace.go)
	StallGraveLossGrant,    // a graveyard card that lost all abilities beside a grant the kernel cannot order against the removal (static_graveabilityloss.go)
}

// initStall is the reason a game of nseat players on this table stalls at its
// start, StallNone when it does not: a pair of cards the kernel cannot play
// together, or a two-seat-only card in a larger game, read off the table. Init
// uses it as a guard for a hand-built table; pairRefusalN refuses a built
// matchup with it, so the two cannot disagree.
func (g *genPrep) initStall(nseat uint8) uint8 { return g.initStallSkip(nseat, false) }

// PlayPastInitStall is kfuzz -play-interaction-refused: Init starts a game whose
// table initStall refuses instead of stalling it at decision 0, so a diagnostic
// replay of a refused pair on its inert table (cardset MatchupInert) plays to the
// divergence or mid-game stall the refusal hides. Off everywhere else: an
// evidence run, a test and pairRefusalN keep the guard.
var PlayPastInitStall bool

// initStallSkip is initStall with the Combo Any mix (caMix) left out when skipCA
// (a forage-only table no deck plays: prep.initStallDecks).
func (g *genPrep) initStallSkip(nseat uint8, skipCA bool) uint8 {
	switch {
	case nseat > 2 && g.twoSeatOnly:
		return StallTwoSeat // prepTwoSeat, below
	case g.infectStall:
		return StallInfect // kw_infect.go prepInfect
	case g.l6Stall:
		return StallL6Walk // static_layer6.go prepL6
	case g.anyRepl&rbPrevMill != 0 && g.anyRepl&(rbDblDmg|rbPlusDmg|rbPrevCol) != 0:
		return StallReplPlus // repl_preventmill.go: gorge asks the order of a prevent-and-mill and an amount change
	case g.anyRepl&rbSelfDmg != 0 && g.anyRepl&rbSelfDmgCompete != 0 && !selfPhLifted(g):
		return StallReplPlus // repl_selfdamage.go: gorge asks the order of a self-damage replacement and another damage replacement
	case dmgInsteadStall(g):
		return StallReplPlus // repl_dminstead.go: gorge asks the order of a replace-the-damage line and another damage replacement
	case staticPrevStall(g):
		return StallReplPlus // repl_staticpreventpair.go: gorge asks the order of a static prevention and another damage replacement
	case g.dhMix:
		return StallDiamondMix // mana_diamondmix.go prepDiamondMix
	case g.caMix && !skipCA:
		return StallComboAnyMix // mana_comboany.go prepComboAnyMix
	case g.fbStampOwnCost:
		return StallFbGrantStamp // kw_fbgrant.go prepFbStamp
	case g.atkTaxStall:
		return StallAtkTax // combat_attacktax.go prepAtkTax
	case g.blkTaxStall:
		return StallBlkTax // combat_blocktax.go prepBlkTax
	case g.chPlOrder:
		return StallChoosePlayerOrder // repl_chooseplayer.go prepChoosePlayer
	case g.tokListAdd:
		return StallTokRewrite // repl_toklistadd.go prepTokListAdd
	}
	return StallNone
}

// initStall is genPrep.initStall plus the stall flags that live on prep (the
// fixed-State inventory is pinned, so a new flag cannot join genPrep).
func (p *prep) initStall(nseat uint8) uint8 { return p.initStallSkip(nseat, false) }

func (p *prep) initStallSkip(nseat uint8, skipCA bool) uint8 {
	if why := p.gen.initStallSkip(nseat, skipCA); why != StallNone {
		return why
	}
	if p.gainsOfPair {
		return StallGainsOf // static_gainsofpair.go gainsOfPairOn
	}
	if p.landGrantPair && !DebugLandGrantNoPairGuard {
		return StallLandGrant // static_landgrantpair.go landGrantPairOn
	}
	return StallNone
}

// pairRefusal is kop.PairGuard: why a game on t would stall at its start, and which
// cards carry the two halves. It prepares a throwaway copy of t's header, the same
// prepare Init runs on the table, so it refuses exactly what Init would stall. It
// keeps nothing: a caller may still edit the table before playing it. tablesMu
// serialises it with registerTable's prepare. A table prepare panics on is not
// refused: Init raises that.
func pairRefusal(t *kop.Table) *kop.PairRefusal { return pairRefusalN(t, 2) }

// pairRefusalN is kop.PairGuardN: pairRefusal for a game of nseat players.
func pairRefusalN(t *kop.Table, nseat int) (r *kop.PairRefusal) {
	defer func() {
		if recover() != nil {
			r = nil
		}
	}()
	tablesMu.Lock()
	defer tablesMu.Unlock()
	tt := new(kop.Table) // prepare fills in an empty Filters
	*tt = *t
	pp := prepare(tt)
	g := pp.gen
	if g == nil {
		return nil
	}
	why := pp.initStall(uint8(nseat))
	if why == StallNone {
		return nil
	}
	var a, b func(c *kop.CardDef, i int) bool
	var text string
	switch why {
	case StallTwoSeat:
		text = "a lowering that reads the one opponent of a two-player game, in a game of more seats"
		a = func(c *kop.CardDef, _ int) bool { return cardTwoSeat(c) }
		b = func(*kop.CardDef, int) bool { return false }
	case StallInfect:
		text = "infect, toxic, wither or poison beside a damage replacement order ask, a counter-added trigger or proliferate: gorge orders the conversion differently"
		a = func(c *kop.CardDef, i int) bool {
			return c.Infect || c.Toxic != 0 || c.Wither || abilityOn(func(x *kop.Ability) bool {
				return x.Kind == kop.AbStatic && x.Static.Kind == kop.StatContinuous && x.Static.Kw&kop.KwWither != 0 ||
					progHas(x, func(in *kop.Instr) bool {
						return in.Op == kop.OpPoison ||
							in.Op == kop.OpGrantKeyword && (kop.KwMask(uint16(in.C))|kop.KwMask(uint16(in.B.N))<<16)&kop.KwWither != 0
					})
			})(c, i)
		}
		b = func(c *kop.CardDef, i int) bool {
			return g.replBits[i]&(rbDblDmg|rbPrevNC|rbPlusDmg|rbPrevCol|rbPlProt) != 0 || abilityOn(func(x *kop.Ability) bool {
				return x.Kind == kop.AbTriggered && x.Trig.Event == kop.TrigCounterAddedOnce ||
					progHas(x, func(in *kop.Instr) bool {
						return in.Op == kop.OpProliferate || in.Ext() == kop.ExtPreventColor || in.Ext() == kop.ExtPreventDamageScope || in.Ext() == kop.ExtPreventNext
					})
			})(c, i)
		}
	case StallReplPlus:
		if dmgInsteadStall(g) && !dmgInsteadEarlier(g) {
			text, a, b = dmgInsteadPair(g)
			break
		}
		if staticPrevStall(g) {
			text, a, b = staticPrevPair(g)
			break
		}
		if g.anyRepl&rbPrevMill == 0 || g.anyRepl&(rbDblDmg|rbPlusDmg|rbPrevCol) == 0 {
			text, a, b = selfDamagePair(g)
			break
		}
		text = "a prevent-and-mill damage replacement beside a damage doubler, plus-N or colour prevention: gorge asks the CR 616.1 order and the mill changes with it"
		a = func(_ *kop.CardDef, i int) bool { return g.replBits[i]&rbPrevMill != 0 }
		b = func(c *kop.CardDef, i int) bool {
			return g.replBits[i]&(rbDblDmg|rbPlusDmg) != 0 || abilityOn(func(x *kop.Ability) bool {
				return progHas(x, func(in *kop.Instr) bool { return in.Ext() == kop.ExtPreventColor || in.Ext() == kop.ExtPreventNext })
			})(c, i)
		}
	case StallL6Walk:
		text = "a global lose-all override beside a subtype lord the layer-4 walk reads: the loss check would re-enter the walk"
		a = abilityOn(func(x *kop.Ability) bool {
			return x.Kind == kop.AbStatic && x.Static.Kind == kop.StatOverride && x.Static.Override > 0 &&
				t.Overrides[x.Static.Override-1].LoseAbilities && !filterAttachedOnly(t, x.Static.Filter)
		})
		b = abilityOn(func(x *kop.Ability) bool {
			return x.Kind == kop.AbStatic && x.Static.Kind == kop.StatContinuous && (x.Static.AddSub.Any() || x.Static.AddChosen) && filterReadsSub(t, x.Static.Filter)
		})
	case StallFbGrantStamp:
		text = "a stamped flashback grant beside a flashback static with its own cost: gorge offers both granted instances, the kernel prices one (CR 702.34a)"
		a = abilityOn(fbOwnCostStatic)
		b = abilityOn(func(x *kop.Ability) bool {
			return progHas(x, func(in *kop.Instr) bool {
				return in.Op == kop.OpGrantKeyword && (kop.KwMask(uint16(in.C))|kop.KwMask(uint16(in.B.N))<<16)&kop.KwFlashbackOwnCost != 0
			})
		})
	case StallAtkTax:
		text, a, b = atkTaxStallPair(t, g) // combat_attacktax.go
	case StallBlkTax:
		text, a, b = blkTaxStallPair(t, g) // combat_blocktax.go
	case StallChoosePlayerOrder:
		text, a, b = choosePlayerStallPair() // repl_chooseplayer.go
	case StallComboAnyMix:
		text = "an unrestricted Combo Any mana source (Axebane Guardian) beside a restricted or costed granted mana ability, a tap-another source, a Lion's Eye Diamond or a gated, dynamic-amount or restricted-source filter table: gorge's one prefix search activates both and the kernel chains the Combo Any source with the plain filters, the plain granted abilities, the reflected sources and the each-colour, restricted, any-colour restricted, deferred and counter-cost sources only"
		a = func(cd *kop.CardDef, i int) bool { return g.isComboAnyCard(CardID(i), cd) }
		b = func(_ *kop.CardDef, i int) bool { return caMixGap(tt, g, pp, i) }
	case StallTokRewrite:
		text, a, b = tokListAdderPair() // repl_toklistadd.go
	case StallGainsOf:
		text, a, b = gainsOfStallPair(t) // static_gainsofpair.go
	case StallLandGrant:
		text, a, b = landGrantPairText(t, pp, g) // static_landgrantpair.go
	case StallDiamondMix:
		text = "a Lion's Eye Diamond beside another mana census-gap kind (a filter, a restricted or any-colour restricted source, a counter-cost or tap-another source, a deferred source, a granted mana ability, an each-colour source): gorge's one prefix search activates both and the kernel models the Diamond alone"
		a = abilityOn(kop.DiscardHandManaAb)
		b = func(_ *kop.CardDef, i int) bool { return dhMixGap(tt, g, pp, i) }
	}
	r = &kop.PairRefusal{Reason: StallName(why), Why: text}
	for _, side := range []func(*kop.CardDef, int) bool{a, b} {
		for i := range t.Cards {
			if side(&t.Cards[i], i) {
				r.Cards = append(r.Cards, kop.CardID(i))
			}
		}
	}
	return r
}

// abilityOn is true of a card with an ability pred holds of.
func abilityOn(pred func(*kop.Ability) bool) func(*kop.CardDef, int) bool {
	return func(c *kop.CardDef, _ int) bool {
		for j := range c.Abilities {
			if pred(&c.Abilities[j]) {
				return true
			}
		}
		return false
	}
}

func progHas(a *kop.Ability, pred func(*kop.Instr) bool) bool {
	for j := range a.Prog {
		if pred(&a.Prog[j]) {
			return true
		}
	}
	return false
}

// StallTwoSeat: a game of three or more seats on a table whose lowering reads
// a two-player identity (CardDef.TwoSeat, or a kernel operand that names "the
// opponent" in the singular). It is a declared limit: the two-seat game plays
// the table, a larger game refuses it at its start (initStall).
const StallTwoSeat = 154

func init() { stallNames[StallTwoSeat] = "twoseat" }

// prepTwoSeat sets genPrep.twoSeatOnly when any card of t is two-seat only
// (kop.CardTwoSeat). Speed, the skip-untap marks, a battle's protector and a
// granted static goad's goader are no part of it: each holds every seat
// (kw_speed.go seatWord, act_skipuntap.go coldSkipUntap, face_battle.go
// akProtector, act_goad.go grantGoader).
func prepTwoSeat(t *kop.Table, g *genPrep) {
	for i := range t.Cards {
		if cardTwoSeat(&t.Cards[i]) {
			g.twoSeatOnly = true
			return
		}
	}
}

// cardTwoSeat reports whether c plays only in a two-seat game (kop.CardTwoSeat).
func cardTwoSeat(c *kop.CardDef) bool { return kop.CardTwoSeat(c) }

// skipUntapCard reports whether a program of c carries OpSkipUntap.
func skipUntapCard(c *kop.CardDef) bool {
	for i := range c.Abilities {
		for j := range c.Abilities[i].Prog {
			if c.Abilities[i].Prog[j].Op == kop.OpSkipUntap {
				return true
			}
		}
	}
	return false
}

// The classes of TwoSeatCauses: each names one reading the four-seat build
// keeps for two seats only, so a game of three or more seats on a table
// holding such a card stops at its start (StallTwoSeat). The Commander pod
// census (dirac/oracle TestCommanderPodTwoSeatCensus) ranks them by the pods
// they block.
const (
	TwoSeatKgen     = "kgen"      // kop.CardTwoSeat: the lowering reads a two-player identity (kgen lowerCtx.twoSeat, or a kop.TwoSeatInstr operand)
	TwoSeatCtrAdded = "ctr-added" // a counters-added-this-turn condition on the card itself: ctrAdd.e[].fl packs two seats (ctr_addedthisturn.go)
)

// TwoSeatCauses is, per CardID of t, the TwoSeat* classes that make the card
// two-seat only, in the order above; nil for a card a pod can hold. It reads
// what prepTwoSeat, prepGoad and prepCtrAdded read, and TwoSeatOnly holds
// exactly when some card has a cause (TestTwoSeatCausesArePrep).
func TwoSeatCauses(t *kop.Table) [][]string {
	out := make([][]string, len(t.Cards))
	anyCtr := false
	for i := range t.Exprs {
		anyCtr = anyCtr || t.Exprs[i].Kind == kop.ExCtrAdded
	}
	for c := range t.Cards {
		cd := &t.Cards[c]
		if cardTwoSeat(cd) {
			out[c] = append(out[c], TwoSeatKgen)
		}
		ctr := false
		for i := range cd.Abilities {
			a := &cd.Abilities[i]
			ctr = ctr || anyCtr && (condReadsCtrSelf(t, a.Trig.Cond) || condReadsCtrSelf(t, a.Static.Cond2) || condReadsCtrSelf(t, a.Repl.Cond))
		}
		if ctr {
			out[c] = append(out[c], TwoSeatCtrAdded)
		}
	}
	return out
}

// TwoSeatOnly reports whether a game of three or more seats on t stops at its
// start with StallTwoSeat: the kernel's own table preparation, read whole.
func TwoSeatOnly(t *kop.Table) bool { return prepare(t).gen.twoSeatOnly }

package rules

import (
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/rules/trigmatch"
	"github.com/adams-shaun/gorge/engine/state"
)

// triggerReferents captures roles from the causing event, NOT from the trigger's
// later target answer or from Remembered (which scripts may overwrite). Nothing
// is added to the event schema: replay discovers the same bindings from the same
// events. A role not provided by a supported trigger mode remains absent.
func (e *Engine) triggerReferents(t cards.Trigger, source state.ObjID, ev events.Event, lki *state.Object) effects.TriggerContext {
	var c effects.TriggerContext
	player := func(p state.PlayerID) state.Target { return state.Target{Player: p, IsPlayer: true} }
	if cc, ok := triggerCardControllerCapture(e.G, ev, lki); ok {
		c.TriggerCardController = cc
	}
	switch t.ModeKind() {
	case cards.TriggerRolledDie, cards.TriggerRolledDieOnce:
		// The canonical roll Note (engine/effects/dice.go): the per-die DieRollNote
		// for Mode$ RolledDie and the per-resolution DieRollBatchNote for
		// Mode$ RolledDieOnce. Both name the roller (ev.Player) and the
		// reported result (ev.Amount). TriggerResult is what the
		// TriggerCount$Result head answers at resolution (Mr. House's
		// BranchConditionSVar$ reads it long after the RollDice resolution that
		// produced it has finished), TriggerResultMax is the
		// TriggerCountMax$Result head (Farideh), and TriggerPlayer is the
		// roller, so a body reading "that player" resolves the seat that
		// rolled. Each decoder rejects the other mode's Note, so the two
		// collectors can never cross-fire.
		if roller, _, _, result, ok := effects.DieRollResult(ev); ok {
			c.TriggerPlayer = player(roller)
			c.TriggerResult = result
			c.TriggerResultMax = result
		}
		if roller, _, maxResult, result, ok := effects.DieRollBatchResult(ev); ok {
			c.TriggerPlayer = player(roller)
			c.TriggerResult = result
			c.TriggerResultMax = maxResult
		}
	case cards.TriggerFacesDilemma:
		c.TriggerPlayer = player(ev.Player)
	case cards.TriggerCountered, cards.TriggerAbilityResolves:
		counterResolveReferents(&c, t.ModeKind(), ev)
	case cards.TriggerBecomesTarget, cards.TriggerBecomesTargetOnce:
		// ev.Obj is the targeting spell/ability. TriggerTarget is the TARGETED
		// object the trigger matched (CR 603.3d), which for a ValidTarget$
		// watcher (Pawpatch Recruit) is not the trigger's source.
		// BecomesTargetOnce carries the same roles (its batch latch is the
		// queue-time gate, not this capture), so the plural-mode body resolves
		// TriggeredSourceSA/TriggeredSourceSAController as the per-target mode does.
		c.TriggerTarget = e.becomesTargetReferent(t, source, ev)
		c.TriggerSource = e.protectionSource(ev.Obj)
		c.TriggerStack = ev.Obj
		c.TriggerSourceController = targetingController(e.G, ev.Obj, e.controllerOf)
	case cards.TriggerDamageDone, cards.TriggerDamageDealtOnce, cards.TriggerDamageDoneOnce, cards.TriggerDamageAll, cards.TriggerExcessDamageAll, cards.TriggerExcessDamage, cards.TriggerFight, cards.TriggerFightOnce:
		// The damage source the causing event names: the published override
		// when a DamageSource$ emitter set one (Kediss' DamageAll with
		// DamageSource$ TriggeredSource resolves its own execute through
		// exactly this role), else the resolution/combat source. The
		// defending-player read below is combat-shaped by construction: an
		// override is never published during combat's assignment loop.
		c.TriggerSource = e.inFlightDamageSource()
		c.TriggerAmount = ev.Amount
		c.TriggerTarget = state.Target{Obj: ev.Obj}
		if ev.Obj == 0 {
			c.TriggerTarget = player(ev.Player)
		} else if o := e.G.Obj(ev.Obj); o != nil && o.Zone == state.ZBattlefield {
			// CR 608.2h: a creature dealt lethal damage leaves the battlefield
			// before the trigger resolves, and the Move clears IsAttacking.
			// Capture the status the damaged object had here, so a
			// ConditionDefined$ TriggeredTargetLKICopy gate can still answer
			// "if he's attacking".
			c.TriggerTargetLKIValid = true
			c.TriggerTargetAttacking = o.IsAttacking
		}
		if o := e.G.Obj(e.inFlightDamageSource()); o != nil && o.IsAttacking {
			c.DefendingPlayer = player(o.Attacking)
			// The attacking player is the attacker's controller (Contested
			// Game Ball's NewController$ TriggeredAttackingPlayer), bound
			// beside the defending player from the same combat source. Read
			// through controllerOf so the recurring-Effect overlay, the ONE
			// home for a source-controller read, is honoured here as at every
			// sibling capture site (trigger_blocks.go, trigger_granted.go).
			c.AttackingPlayer = player(e.controllerOf(o.ID))
		}
	case cards.TriggerCounterAdded, cards.TriggerCounterAddedOnce, cards.TriggerCounterAddedAll, cards.TriggerCounterTypeAddedAll,
		cards.TriggerCounterRemoved:
		// The batch size the body reads as TriggerCount$Amount (Simic
		// Ascendancy's "put that many growth counters" on CounterAddedOnce,
		// the plain CounterRemoved "that much" bodies, and the same read on a
		// plain CounterAdded line): one CounterChange event carries the whole
		// placement batch in Amount, and ev.Obj is the permanent the counters
		// landed on. Every mode here is dispatched by the same matcher
		// (trigmatch.counterAddedMatches / counterRemovedMatches), so all bind
		// the same batch role -- the crossing gate is the matcher's job, the
		// amount the body reads is this one, and a plain CounterAdded trigger
		// that reads "that many" had nothing to read before this case named
		// it. A plain (per-counter) line queues one instance per counter, and
		// the queue site rewrites each extra instance's amount to 1.
		c.TriggerCard = ev.Obj
		if ev.Amount < 0 {
			c.TriggerAmount = -ev.Amount
		} else {
			c.TriggerAmount = ev.Amount
		}
	case cards.TriggerCounterPlayerAddedAll:
		// The batch "whenever you put one or more counters on ..." mode's
		// roles (Generous Patron, Rikku, Kros, All Will Be One): the
		// recipient permanent is ev.Obj -- triggerRemembered already seeds
		// Remembered with it, so Defined$ TriggeredObjectLKICopy (Rikku's
		// RememberObjects$ on the DB body) resolves against it -- and the
		// batch size rides TriggerAmount for the count head TriggerCount$Amount
		// (All Will Be One's "deals that much damage" NumDmg$ X). A player
		// recipient (PlayerCounterChange, The Great Goblin's "or player")
		// carries no object: the recipient player is the TriggerTarget role
		// and the object roles stay absent rather than pointing at the
		// trigger's source.
		c.TriggerCard = ev.Obj
		if ev.Obj == 0 {
			c.TriggerTarget = player(ev.Player)
		}
		c.TriggerAmount = ev.Amount
		// The batch's per-kind map (Forge's AbilityKey.CounterMap): a single
		// CounterChange/PlayerCounterChange event carries one kind, and the
		// action-batch latch in trigger_match.go merges every event of one put
		// action for this recipient into the full map at batch close. Outside
		// a batch this one-entry map is the whole placement.
		if ev.Counter != "" && ev.Amount > 0 {
			c.TriggerCounterMap = []effects.CounterMapEntry{{Kind: ev.Counter, Count: ev.Amount}}
		}
		// Forge's runParams.Source for this mode is the PLAYER who put the
		// counters, so TriggeredSource in a Placer$/Defined$ player spec
		// resolves to that seat (Captain Marvel's Placer$ TriggeredSource).
		if adder, ok := e.inFlightCounterAdder(); ok {
			c.TriggerPlayer = player(adder)
		}
	case cards.TriggerScry:
		// The completed-scry marker carries the count of cards the player
		// actually chose to put on the bottom in Amount, which is the
		// magnitude the trigger body reads: The Temporal Anchor's
		// `X = TriggerCount$ScryBottom` resolves to this value and its
		// `DB$ Dig | DigNum$ X | FromBottom$ True` exiles that many from the
		// bottom. It is captured at fire time and carried to resolution, the
		// same contract TriggerAmount has for every other mode.
		c.TriggerAmount = ev.Amount
		// The marker also carries the number of cards LOOKED at
		// (CR 701.22a), which `TriggerCount$ScryNum` reads: Celeborn the
		// Wise's pump, Elrond's and Elvish Mariner's "up to X" targets,
		// Elminster's cost reduction.
		c.TriggerScryNum = effects.ScryRecordLooked(ev)
	case cards.TriggerCounterRemovedOnce:
		// The removal batch, mirrored: one CounterChange with a negative
		// Amount carries the whole removal, and the magnitude the causing
		// event carried is POSITIVE, so TriggerCount$Amount reads -ev.Amount
		// (Chandra, Fire Artisan's "deals that much damage"; B.O.B. Bevy of
		// Beebles; Regenerations Restored). ev.Obj is the permanent the
		// counters left. Mode$ CounterRemoved binds the same roles in the
		// Added/Removed arm above; this arm stays separate because the removal
		// matcher's negative-Amount contract is its own.
		c.TriggerCard = ev.Obj
		if ev.Amount < 0 {
			c.TriggerAmount = -ev.Amount
		} else {
			c.TriggerAmount = ev.Amount
		}
	case cards.TriggerDamagePreventedOnce:
		// The prevention Note carries the prevented damage in Amount and the
		// damaged side in Obj/Player (engine/rules/replacement.go's stored-prevention
		// arms). TriggerCount$DamageAmount reads TriggerAmount when the
		// trigger's DB$ PutCounter resolves (Selfless Squire's TrigPut).
		c.TriggerAmount = ev.Amount
		c.TriggerTarget = state.Target{Obj: ev.Obj}
		if ev.Obj == 0 {
			c.TriggerTarget = player(ev.Player)
		}
	case cards.TriggerAttacks:
		attackReferents(e.controllerOf, &c, ev, player)
		// CR 508.3a: an Attacks line is the singular "whenever [a creature]
		// attacks" form, so the queue point expands it into one instance per
		// matching attacker and binds TriggerCard/TriggerSource to that ONE
		// attacker (attacksTriggerInstances). The role stays absent here so
		// the per-instance binding is the only one; a hand-built context that
		// does not expand keeps the historical absent-role fallback to
		// Remembered.
	case cards.TriggerAttackersDeclaredOneTarget, cards.TriggerAttackersDeclared:
		attackReferents(e.controllerOf, &c, ev, player)
		// The current engine batches attackers per defender. Preserve the
		// defending player, but do not invent a singular TriggeredCard when
		// several matching attackers caused this one queued trigger.
		matches := 0
		for _, id := range ev.IDs {
			// The AttackersDeclared family reads ValidAttackers$ -- the same
			// per-attacker filter under its own name.
			spec := t.ParamStr(cards.PKValidCard)
			if spec == "" && t.Mode == "AttackersDeclared" {
				spec = t.ParamStr(cards.PKValidAttackers)
			}
			if (spec == "" && id == source) || (spec != "" && e.matchesSpec(spec, id, e.specCtx(source, e.controllerOf(source)))) {
				matches++
				c.TriggerCard = id
			}
		}
		if matches != 1 {
			c.TriggerCard = 0
		}
		c.TriggerSource = c.TriggerCard
	case cards.TriggerTaps:
		c.TriggerActivator = player(trigmatch.TapActor(boardOf(e), ev))
	case cards.TriggerChangesZone, cards.TriggerLandPlayed:
		c.TriggerCard = ev.Obj
		e.captureEvolveSnapshot(t, ev, &c)
	case cards.TriggerSacrificed:
		// The sacrificed creature (what ValidCard$ matched, through its LKI at
		// CR 603.10a): TriggeredCard/TriggeredCardLKICopy resolve against it.
		// The move has already applied at this fire-time capture -- ev.Obj is
		// the card in its destination zone -- so a ConditionDefined$
		// TriggeredCardLKICopy gate must judge the pre-move snapshot Ctx.LKI
		// carries (the queue capture's objLKI), not this object (CR 608.2h):
		// Prowling Geistcatcher's "if that creature was a token" is answered
		// from the creature as it was sacrificed.
		c.TriggerCard = ev.Obj
	case cards.TriggerChangesZoneAll, cards.TriggerPhaseOutAll:
		// An unbatched event is a batch of one; closeZoneBatch overrides the
		// amount with the batch's moved count (TriggerCount$Amount).
		c.TriggerAmount = 1
	case cards.TriggerMilled, cards.TriggerMilledAll, cards.TriggerMilledOnce:
		// The milled card is ev.Obj (what ValidCard$ matched) and the player
		// whose library was milled is ev.Player (what ValidPlayer$ matched),
		// so TriggerPlayer names whose mill this was. One milled card is one
		// event, so TriggerAmount is 1 per event; the MilledAll batch close
		// overrides it with the batch's matching-card count (the
		// TriggerCount$Amount head The Wise Mothman's X and Screeching
		// Scorchbeast's "that many tokens" read).
		c.TriggerCard = ev.Obj
		c.TriggerPlayer = player(ev.Player)
		c.TriggerAmount = 1
		if ev.Amount > 0 {
			c.TriggerAmount = ev.Amount
		}
	case cards.TriggerDiscardedAll:
		// The discard batch's roles mirror MilledAll's: the discarded card is
		// ev.Obj (what ValidCard$ matched) and the discarding player is what
		// ValidPlayer$ matched, so TriggerPlayer names whose
		// discard this was. One discarded card is one event, so TriggerAmount
		// is 1 per event; the DiscardedAll batch close overrides it with the
		// batch's matching-card count (the TriggerCount$Amount head Magmakin
		// Artillerist's X and Marauding Mako's "that many counters" read) and
		// its Remembered/Captured with the discarded set (Pure Intentions'
		// Defined$ TriggeredCards).
		c.TriggerCard = ev.Obj
		c.TriggerPlayer = player(events.Discarder(e.G, ev))
		c.TriggerAmount = 1
	case cards.TriggerDrawn:
		c.TriggerCard = ev.Obj
		c.TriggerPlayer = player(ev.Player)
	case cards.TriggerLifeLost, cards.TriggerLifeLostAll:
		if p, amount, ok := lifeLoss(ev); ok {
			c.TriggerPlayer = player(p)
			c.TriggerAmount = amount
		}
	case cards.TriggerPayLife, cards.TriggerShuffled, cards.TriggerPayCumulativeUpkeep:
		payAndShuffleReferents(&c, t.ModeKind(), ev, player)
	case cards.TriggerDestroyed:
		destroyedReferents(&c, boardOf(e), ev, player)
	case cards.TriggerLifeGained:
		// The gaining player and the gained magnitude: TriggerCount$LifeAmount
		// (Prize Pig's CounterNum$ Y) reads both off this context.
		if ev.Kind == events.LifeChange && ev.Amount > 0 && int(ev.Player) >= 0 && int(ev.Player) < len(e.G.Players) {
			c.TriggerPlayer = player(ev.Player)
			c.TriggerAmount = ev.Amount
		}
	case cards.TriggerSpellCast, cards.TriggerAbilityCast, cards.TriggerSpellAbilityCast:
		c.TriggerCard = ev.Obj
		c.TriggerSource = e.protectionSource(ev.Obj)
		// TriggeredActivator is the player who cast or activated it, the
		// same ev.Player ValidActivatingPlayer$ is matched against
		// (Tangleroot: "that player adds {G}").
		c.TriggerActivator = player(ev.Player)
		// TriggeredPlayer is that same player: for a spell-cast trigger the
		// triggering player is the caster, which is what Forge's scripts
		// mean by "that player" (Adrenaline Jockey's "if it's not their turn,
		// this creature deals 4 damage to them"; Roiling Vortex, Curse of
		// Shaken Faith, Mana Vortex read the same referent). Without this
		// binding Defined$ TriggeredPlayer resolved to the empty
		// Remembered fallback and the damage/sacrifice did nothing.
		c.TriggerPlayer = player(ev.Player)
		// CR 702.40a: storm copies the spell once per spell cast BEFORE it,
		// a count fixed when the trigger fires (the cast is the latest
		// PutOnStack in the log), not at resolution -- spells cast in
		// response must not add copies. Only the storm keyword's trigger
		// pays for the log walk.
		if t.ParamStr(cards.PKKeyword) == "Storm" {
			c.TriggerStormCount = int32(e.CastThisTurn())
		}
		// CR 702.191a / 603.4: Increment's spend is rechecked at resolution
		// against the source's power and toughness then, so the cast's spend
		// is captured here (triggerResolvingCheckHolds reads it).
		if trigmatch.IsIncrementTrigger(t) {
			c.TriggerIncrementSpent = trigmatch.ManaSpentForCast(boardOf(e), ev.Player, ev.Obj)
		}
		// The activation arm: an AbilityPush event's Obj is the
		// SOURCE PERMANENT -- the ability's stack wrapper is minted inside
		// events.Apply and never travels on the event, so Remembered names the
		// battlefield permanent. Capture the minted wrapper here, at fire
		// time, when it is deterministically the topmost non-trigger ability
		// wrapper whose source is the triggering permanent (checkTriggers
		// runs synchronously inside emit immediately after the AbilityPush
		// applied, and a log-only replay folds the same AbilityPush, mints the
		// same id and re-runs this capture at the same point -- no event
		// schema change, the TriggerPaidX/TriggerConverge mechanism). Absent
		// for PutOnStack: a spell cast's ev.Obj IS the spell object.
		if ev.IsActivationMint() {
			c.TriggerAbility = e.abilityCastStackObject(ev.Obj)
		}
	case cards.TriggerAttached:
		attachedReferents(&c, ev)
	case cards.TriggerLosesGame:
		losesGameReferents(&c, e.G, ev)
	case cards.TriggerPhase:
		c.TriggerPlayer = player(e.G.Active)
	case cards.TriggerBecomeMonarch:
		// The monarch designation transition's role: the NEW monarch is the
		// event's Player, so Defined$ TriggeredPlayer resolves the seat that
		// just took the crown (Knights of the Black Rose's "that player loses
		// 2 life", Custodi Lich's "target player"). The clause is read only
		// when a BecomeMonarch matcher accepted the event, so ev.Player is
		// always that seat here.
		c.TriggerPlayer = player(ev.Player)
	case cards.TriggerDiscover:
		// Discover's completed-action marker carries the resolved discover
		// value in Amount. Curator of Sun's Creation binds it as X through
		// TriggerCount$Amount for its same-value follow-up discover.
		c.TriggerAmount = ev.Amount
	case cards.TriggerExplores:
		// The explore record's roles: TriggerCard is the
		// EXPLORER (what ValidCard$ matched), the same ChangesZone read.
		// The revealed card rode the record's IDs, but every corpus body
		// reads the trigger's own source or asks its own targets, so no
		// separate referent field is minted for it.
		c.TriggerCard = ev.Obj
	case cards.TriggerExploited:
		// The exploit record's roles: the EXPLOITING creature
		// is ev.Obj and rides TriggerSource (Colonel Autumn's team watch has
		// its own body, but a body reading TriggeredSource/TriggeredCard gets
		// a defined referent); the EXPLOITED creature is ev.IDs[0] and rides
		// TriggerCard, so TriggeredCard/TriggeredCardLKICopy resolve against
		// what the exploiter sacrificed (a "that creature" body).
		c.TriggerSource = ev.Obj
		if len(ev.IDs) > 0 {
			c.TriggerCard = ev.IDs[0]
		}
		c.TriggerPlayer = player(ev.Player)
	case cards.TriggerEnlisted:
		// The Enlist event names the ATTACKING creature that enlisted (ev.Obj,
		// the trigger's source for ValidCard$ Card.Self) and the creature it
		// tapped in ev.IDs[0]. TriggerCard is the attacker (so
		// TriggeredCard/TriggeredCardLKICopy resolve against it, the Exerted
		// shape) and TriggerEnlisted is the enlisted creature, what
		// ValidEnlisted$ matched and what Defined$ TriggeredEnlisted reads
		// (Goblin Morale Sergeant's conjured duplicate).
		c.TriggerCard = ev.Obj
		c.TriggerSource = ev.Obj
		c.TriggerPlayer = player(ev.Player)
		if len(ev.IDs) > 0 {
			c.TriggerEnlisted = ev.IDs[0]
		}
	case cards.TriggerBecomeMonstrous:
		// The monstrous mark's roles: TriggerCard is the creature that just
		// became monstrous (ev.Obj, the trigger's own source for ValidCard$
		// Card.Self, so TriggeredCard/TriggeredCardLKICopy resolve against
		// it) and TriggerAmount is the monstrosity COUNT the mark event
		// carried -- what Hydra Broodmaster's
		// `SVar:MonstrosityX:TriggerCount$Amount` and Vitality Hunter's
		// `MaxTgts = TriggerCount$Amount` read back.
		c.TriggerCard = ev.Obj
		c.TriggerSource = ev.Obj
		c.TriggerAmount = ev.Amount
		if int(ev.Player) >= 0 && int(ev.Player) < len(e.G.Players) {
			c.TriggerPlayer = player(ev.Player)
		}
	case cards.TriggerConnives:
		// The connive record's roles: TriggerCard is the
		// CONNIVER (what ValidCard$ matched), the same ChangesZone read. The
		// discarded cards rode the record's IDs, but every corpus body reads
		// the conniving creature or asks its own targets, so no separate
		// referent field is minted for them.
		c.TriggerCard = ev.Obj
	case cards.TriggerExerted:
		// The Exert event names the exerted permanent (ev.Obj) and its
		// controller at exert time (ev.Player). TriggerCard is the exerted
		// permanent, so TriggeredCard/TriggeredCardLKICopy resolve against it
		// (Rohirrim Chargers' AttachedTo$ TriggeredCardLKICopy rider and the
		// general "that creature" spelling). triggerRemembered already seeds
		// Remembered with ev.Obj for any non-zero ev.Obj, so this adds the
		// dedicated role without changing the Remembered list.
		c.TriggerCard = ev.Obj
		c.TriggerPlayer = player(ev.Player)
	case cards.TriggerTapsForMana:
		// The ManaAdd event names the activating player, producing permanent,
		// produced type and amount without overloading Remembered. This mode's
		// matcher remains a separate primitive; retaining all four roles here
		// makes ReflectProperty$ Produced exact once that trigger is queued.
		//
		// TriggeredActivator is the player who tapped the permanent for mana --
		// the role Mana Flare's "that player adds ..." reads. The Tap payload
		// carries no Player (emitTap emits the object only), so the actor comes
		// from emitTap's synchronous provenance through trigmatch.TapActor, exactly as
		// the Taps case above binds it; a Tap emitted outside emitTap falls
		// back to the permanent's controller.
		c.TriggerPlayer = player(ev.Player)
		c.TriggerActivator = player(trigmatch.TapActor(boardOf(e), ev))
		c.TriggerCard = ev.Obj
		c.TriggerSource = ev.Obj
		c.TriggerMana = ev.Counter
		c.TriggerAmount = ev.Amount
	case cards.TriggerVote:
		// The canonical vote-finished carrier (engine/effects/vote.go): the raw
		// ballots ride the Note as player refs (each Pair is
		// [PlayerRef(voter), pick+1]) and are RE-SPLIT here against the
		// trigger SOURCE'S controller -- "a choice you voted for" means the
		// carrier permanent's controller's own ballot, never the vote
		// caster's (the two differ whenever an opponent casts the vote, the
		// ordinary multiplayer case). The resulting sets are bound so the
		// resolution-time spellings -- Defined$
		// TriggeredOpponentVotedSame/TriggeredOpponentVotedDiff and the count
		// ref TriggeredPlayersOpponentVotedDiff$Amount -- read them long after
		// the event, from this per-stack capture. List$ gates the BINDING (the
		// referent scope, never the firing -- see trigmatch.voteMatches): a spelling
		// whose List$ does not name it binds empty.
		if _, ballots, ballotExisted, ok := effects.VoteFinishedResult(ev); ok {
			if e.secretVoteBallots != nil {
				ballots = e.secretVoteBallots
			}
			same, diff := effects.VoteSplit(e.controllerOf(source), ballots, ballotExisted)
			if listAdmits(t.ParamStr(cards.PKList), "OppVotedSame") {
				c.TriggeredOpponentsVotedSame = same
			}
			if listAdmits(t.ParamStr(cards.PKList), "OppVotedDiff") {
				c.TriggeredOpponentsVotedDiff = diff
			}
		}
	}
	// CR 107.3m binds X when the trigger fires, not when it resolves. In
	// particular, an ETB trigger may remain on the stack after its permanent
	// dies, at which point Move has correctly cleared the object's live X.
	// Keep the event's card value with the rest of the trigger provenance.
	// CR 107.4f's converge colour count rides the same capture: a SpellCast
	// trigger's card carries the pay-time CastInfo stamp (engine/rules/cast.go's
	// payCast) at fire time, and a spell countered before the trigger resolves
	// has had the stack->graveyard move clear it -- the snapshot is what lets
	// evalRefProperty's Converge property answer with the colours actually
	// spent, regardless of the spell's fate.
	if card := e.G.Obj(c.TriggerCard); card != nil {
		c.TriggerPaidX = card.X
		c.TriggerConverge = card.ConvergeColours
		c.TriggerOffspringPaid, c.TriggerSquadPaid = card.OffspringPaid, card.SquadPaid
		// CR 601.2h / 106.12: the mana actually spent to cast the triggering
		// spell, snapshotted beside the converge colours for the same reason --
		// a spell that leaves the stack before the trigger resolves (countered,
		// or resolved onto the battlefield) has the live fields zeroed, so the
		// TriggeredCard$CastTotalManaSpent ref-head reads this fire-time capture.
		c.TriggerManaSpent = card.ManaSpent
		c.TriggerManaSnowSpent = card.ManaSnowSpent
		for i := range state.TypedManaTags {
			c.TriggerManaTyped[i] = card.TypedManaSpentByTag(i)
		}
	}
	// CR 107.3m: the X paid to turn a permanent face up is carried by the
	// TurnFaceUp event, because the permanent itself was not cast with that X
	// and its live Object.X remains the cast-time value (normally zero).
	if ev.Kind == events.TurnFaceUp {
		c.TriggerPaidX = ev.Amount
	}
	// CR 702.29d / 107.3i: a Mode$ Cycled trigger's Count$xPaid is the X paid
	// for the cycling ABILITY, not the discarded card's own X. The card is
	// discarded as the activation's cost, and the ability's CastInfo stamp is
	// emitted only AFTER the cost events, so at this fire-time capture the
	// announced value is still on the in-flight activation (the same e.cast.x
	// targetSpecContext reads at the placement ask). Forge's TriggerCycled
	// resolves it from AbilityKey.Cause, the cycling SpellAbility; keeping the
	// read on Mode$ Cycled leaves a Mode$ Discarded trigger on the same event
	// at zero.
	if t.ModeKind() == cards.TriggerCycled {
		if _, ok := trigmatch.CyclingDiscard(ev, boardOf(e).Facts()); ok && e.cast != nil && e.cast.card == ev.Obj {
			c.TriggerPaidX = e.cast.x
		}
	}
	// CR 400.7: the pending trigger belongs to the object that existed when
	// it fired, so its body's `Defined$ Remembered` read (sourceRemembered)
	// must answer with THIS object's list even after the source re-enters the
	// battlefield while the trigger waits -- a battlefield re-entry is a new
	// object and the entry fold clears its list, but that clear is the NEW
	// object's forgetting, not the old object's. Snapshot the queue-time list
	// with its Incarnation stamp; only a list the source actually carries is
	// captured, so an ordinary trigger (and every resolution without a
	// re-entry) reads the live field exactly as before. A source that has
	// never crossed the battlefield boundary (Incarnation 0, a spell on the
	// stack) keeps the live read: its first entry deliberately carries its
	// cast-time memory forward, and no pending referent of a stack object can
	// be stranded by a battlefield re-entry that has not happened yet.
	//
	// The stamp is the post-departure one when the firing event is the
	// source's own battlefield departure (CR 603.10a's self-leaves shape): the
	// leaving move is not a forgetting -- the entry fold clears a list only on
	// a battlefield ENTRY -- so the departed object the resolution actually
	// reads (c.Source is it: the trigger's own SubAbility cleanup writes its
	// list, and a second queued instance of the same trigger reads it) keeps
	// its live field authoritative. Stamping the pre-departure Incarnation
	// instead would arm the pending-referent snapshot for the mere departure
	// and every later write to that object's list -- including the cleanup's
	// own clear -- would be invisible to it (Unidentified Hovership's doubled
	// leave trigger manifested dread twice from one exile). A battlefield
	// RE-entry after the stamp still moves the live Incarnation past it and
	// serves the snapshot exactly as before.
	stamp := uint32(0)
	if src := e.G.Obj(source); src != nil && src.Incarnation != 0 {
		stamp = src.Incarnation
		if ev.Obj == source && leftBattlefield(ev) {
			stamp++
		}
		if len(src.Remembered) > 0 {
			c.SourceRemembered = append([]state.Target(nil), src.Remembered...)
		}
		c.SourceIncarnation = stamp
	}
	c.SelfLeaves = t.Mode == "ChangesZone" && t.ParamStr(cards.PKOrigin) == "Battlefield" &&
		t.ParamStr(cards.PKValidCard) == "Card.Self"
	return c
}

// listAdmits reports whether a trigger's List$ scope admits one referent
// token: an absent (or empty) List$ names every set, a present one must name
// the token among its comma entries. Shared by the Vote capture only today.
func listAdmits(list, token string) bool {
	list = strings.TrimSpace(list)
	if list == "" {
		return true
	}
	for part := range strings.SplitSeq(list, ",") {
		if strings.TrimSpace(part) == token {
			return true
		}
	}
	return false
}

// abilityCastStackObject is the fire-time twin of effects.changeXAbilityObject's
// scan (effects cannot import rules, so the scan is mirrored, not shared): the
// topmost non-trigger ability wrapper on the stack whose Source is the
// activating card. Called synchronously inside the activation push emit,
// when that wrapper is exactly the stack top; 0 when no such wrapper exists
// (a stale registration) -- the role simply stays absent.
func (e *Engine) abilityCastStackObject(perm state.ObjID) state.ObjID {
	for i := len(e.G.Stack) - 1; i >= 0; i-- {
		o := e.G.Obj(e.G.Stack[i])
		if o == nil || o.Card != nil || o.Ability == nil || o.Source != perm {
			continue
		}
		if _, isTrig := state.TriggerOf(e.G, o); isTrig {
			continue
		}
		return o.ID
	}
	return 0
}

// battlefieldObjReader is the slice of the game triggerCardControllerCapture needs.
type battlefieldObjReader interface {
	Obj(state.ObjID) *state.Object
}

// triggerCardControllerCapture binds TriggerCardController, the controller that
// every "that card's controller" read -- effects.TriggeredCardController --
// sees for this trigger. Recorded here at fire time so it travels with the
// ability onto the stack (triggerContexts). Two shapes, both CR 603.10a:
//
//   - the triggering card left the battlefield to fire (lki is its LKI): it
//     keeps, for this trigger, the controller it had there;
//   - the trigger is on an entering permanent (a MoveZone into the battlefield
//     from elsewhere; battlefield-to-battlefield moves, e.g. phasing shapes,
//     are excluded by From) that is sacrificed or otherwise gone before it
//     resolves (CR 603.10a / 608.2h): it still reads the controller the
//     permanent had when it entered, not its owner's after it left.
//
// The second arm guards on the object still being on the battlefield: a gone
// object keeps the old absent-role fallback. Nothing is added to the event
// schema: replay discovers the same binding from the same event.
func triggerCardControllerCapture(g battlefieldObjReader, ev events.Event, lki *state.Object) (state.Target, bool) {
	if lki != nil && lki.ID == ev.Obj && leftBattlefield(ev) {
		return state.Target{Player: lki.Controller, IsPlayer: true}, true
	}
	if ev.Kind != events.MoveZone || ev.To != state.ZBattlefield || ev.From == state.ZBattlefield {
		return state.Target{}, false
	}
	o := g.Obj(ev.Obj)
	if o == nil || o.Zone != state.ZBattlefield {
		return state.Target{}, false
	}
	return state.Target{Player: o.Controller, IsPlayer: true}, true
}

// specResolveEnv is targetSpecContext's Resolve closure state.
type specResolveEnv struct {
	e                      *Engine
	source                 state.ObjID
	you                    state.PlayerID
	tcx                    effects.TriggerContext
	remembered             []state.Target
	svars                  map[string]string
	lki                    *state.Object
	lkiPower, lkiToughness int32
	lkiPTValid             bool
	x                      int32
	ctx                    *effects.Ctx
	// srcLKI is the source's last-known characteristics when the source has
	// left the battlefield since the ability was created (CR 608.2h,
	// source_char_lki.go); srcLKIValid gates it.
	srcLKI      sourceCharSnapshot
	srcLKIValid bool
	// resolveFn is resolve bound to this env, made once when the env is
	// allocated: a method value taken per call would heap-allocate its
	// closure every time.
	resolveFn func(string) (int32, bool)
}

// acquireSpecEnv hands targetSpecContext its env from the engine's stack of
// reusable envs (e.specEnvs[e.specEnvDepth]), allocating only when the stack
// is deeper than it has ever been. Every caller releases it (releaseSpecEnv,
// deferred) when its SpecContext goes out of use, and the SpecContext --
// with its Resolve -- is only ever passed down into the matching walk, never
// stored, so the env is free again by then. Nested target walks (a Resolve
// that evaluates a count, which walks targets again) take deeper slots:
// defers pop in LIFO order, including when a panic unwinds. The lazily built
// count Ctx is dropped on reuse, so a retained one is never rewritten.
func (e *Engine) acquireSpecEnv() *specResolveEnv {
	if e.specEnvDepth == len(e.specEnvs) {
		env := &specResolveEnv{}
		env.resolveFn = env.resolve
		e.specEnvs = append(e.specEnvs, env)
	}
	env := e.specEnvs[e.specEnvDepth]
	e.specEnvDepth++
	return env
}

// releaseSpecEnv returns the innermost env acquireSpecEnv handed out.
func (e *Engine) releaseSpecEnv() { e.specEnvDepth-- }

func (r *specResolveEnv) countCtx() *effects.Ctx {
	if r.ctx == nil {
		r.ctx = effects.NewCtxPtr(r.source, r.you, effects.CtxInit{TriggerContext: r.tcx,
			Remembered: r.remembered, SVars: r.svars, LKI: r.lki, Snap: effects.LKISnapshots{Power: r.lkiPower, Toughness: r.lkiToughness, PTValid: r.lkiPTValid},
			X: r.x})
		r.ctx.Host = r.e
	}
	return r.ctx
}

// sourceLKICount answers a source-characteristic body (Count$CardPower,
// Count$CardToughness, Count$CardCounters.<KIND>) from the departed source's
// last-known snapshot; ok is false when no snapshot applies or the body is
// another head.
func (r *specResolveEnv) sourceLKICount(body string) (int32, bool) {
	if !r.srcLKIValid {
		return 0, false
	}
	return r.srcLKI.count(body)
}

func (r *specResolveEnv) resolve(name string) (int32, bool) {
	body, hasBody := r.svars[name]
	if strings.EqualFold(name, "X") {
		// Forge's two-shape SVar:X contract: Count$xPaid means the
		// causing cast's announced X; every other body is a fixed count
		// evaluated against the trigger's captured referents. Without an
		// authored SVar:X, retain the paid/stack X binding.
		if hasBody && strings.EqualFold(strings.TrimSpace(body), "Count$xPaid") {
			return r.x, true
		}
		if hasBody {
			if n, ok := r.sourceLKICount(body); ok {
				return n, true
			}
			return effects.EvalCountOK(r.e, r.countCtx(), body)
		}
		return r.x, true
	}
	if !hasBody || strings.TrimSpace(body) == "" {
		return 0, false
	}
	if n, ok := r.sourceLKICount(body); ok {
		return n, true
	}
	return effects.EvalCountOK(r.e, r.countCtx(), body)
}

// targetSpecContext accepts the actual stack id, so simultaneous triggers of
// the same permanent cannot inherit one another's bindings. A prospective cast
// or an ordinary static has no entry and therefore no trigger context.
//
// Resolve reads numeric bounds from the SVar table pushTrigger recorded for
// this stack object's line (the grantor's or delayed owner's table), falling
// back to the source face's SVar table when the trigger is printed. In
// particular, SVar:X follows the same two-shape contract as resolving
// effects: Count$xPaid reads the announced/captured X, while another body is
// evaluated as a fixed count with the trigger's captured Remembered, LKI and
// TriggerContext. Missing non-X names and unresolvable bodies fail closed;
// no authored SVar:X retains the ordinary paid/stack X binding.
func (e *Engine) targetSpecContext(source, stack state.ObjID, you state.PlayerID) effects.SpecContext {
	tcx := e.triggerContexts[stack]
	var remembered []state.Target
	if o := e.G.Obj(stack); o != nil {
		remembered = append(remembered, o.Remembered...)
	}
	var lki *state.Object
	var lkiPower, lkiToughness int32
	var lkiPTValid bool
	if snapshot, ok := e.triggerLKI[stack]; ok && snapshot.object != nil {
		lki = snapshot.object
		lkiPower, lkiToughness, lkiPTValid = snapshot.power, snapshot.toughness, snapshot.ptValid
	}
	var svars map[string]string
	// A granted (AddTrigger$) or Effect-delivered delayed trigger's body is
	// the GRANTOR's SVar-named line, so the table pushTrigger recorded with
	// that line (Engine.triggerLineSVars) wins here exactly as
	// abilityResolutionSVars wins it at resolution: the recipient's face does
	// not define the body's SVars, and reading them there resolves every
	// numeric bound to the authored-body fallback (X stays the paid/stack 0).
	// Guardian Scalelord's Backup-granted Attacks trigger reads SVar:X at the
	// CR 603.3d placement offer through this table; on the recipient's face
	// the read finds no X and the trigger is dropped for having no legal
	// target (Old One Eye's token attacking with mana value 6 Old One Eye in
	// the graveyard).
	owned, lineOwned := e.triggerLineSVars[stack]
	if lineOwned {
		svars = owned
	} else if o := e.G.Obj(source); o != nil && o.Face() != nil {
		svars = o.Face().SVars
	}
	// A cross-object granted ACTIVATED ability's target bound reads the
	// grantor's table exactly as abilityResolutionSVars does at resolution
	// (CR 113.7a): Firja's Retribution's Angels judge `Creature.powerLTX`
	// against the Saga's SVar:X, at the offer, the target ask and the recheck.
	if !lineOwned {
		if g, body := targetGrantor(e.G, e.cast, e.offerGrant, source, stack); g != 0 {
			if body == nil {
				body = e.pcAbility(e.cast)
			}
			svars = grantedBodySVars(svars, e.G.Obj(g), body)
		}
	}
	var stackObj *state.Object
	if o := e.G.Obj(stack); o != nil {
		stackObj = o
	}
	x := int32(0)
	if stackObj != nil {
		x = stackObj.X
		if stackObj.Ability != nil && x == 0 {
			x = e.triggerPaidX(stack, stackObj)
		}
	}
	// At the placement ask an activation may not yet have a stack object.
	// Its announced X must take precedence over the stack/trigger value.
	if e.cast != nil && (e.cast.card == source || e.cast.stackObj == source) {
		x = e.cast.x
	}
	// Resolve's captured referents live in ONE heap record (specResolveEnv)
	// rather than as separately heap-moved closure variables. The count Ctx
	// is only needed when Resolve evaluates an SVar body, which most target
	// offers never do; it is built on first use (once, and then reused
	// exactly as the eager one was). Every field it reads is final by now, so
	// a late build is identical to an eager one.
	//
	// The record itself is one of the engine's reusable envs (acquireSpecEnv):
	// the caller must defer e.releaseSpecEnv() once it is done with the
	// returned SpecContext.
	srcLKI, srcLKIValid := e.sourceCharLKIFor(stack, source, lki, lkiPower, lkiToughness, lkiPTValid)
	env := e.acquireSpecEnv()
	*env = specResolveEnv{e: e, source: source, you: you, tcx: tcx, remembered: remembered,
		svars: svars, lki: lki, lkiPower: lkiPower, lkiToughness: lkiToughness, lkiPTValid: lkiPTValid, x: x,
		srcLKI: srcLKI, srcLKIValid: srcLKIValid, resolveFn: env.resolveFn}
	sc := effects.NewSpecContext(you, source)
	sc.TriggerContext, sc.Remembered, sc.Resolve = tcx, remembered, env.resolveFn
	if srcLKIValid {
		sc.SourceLKIValid, sc.SourceChosenType, sc.SourceChosenColor = true, srcLKI.chosenType, srcLKI.chosenColor
		sc.SourceChosen = srcLKI.chosen
	}
	// The stack object's Remembered and fire-time LKI are bound above, beside
	// TriggerContext, so placement-time numeric SVars read the same captured
	// referents the resolving Ctx receives later.
	// withNames binds the layer-3 rename table and the layer-4 derived-type
	// table (layer4types.go) so the target OFFER sees a granted/removed type,
	// exactly as the layer walk's own Affected$ match does; without it a
	// Goblin-killer would not offer a creature a static made a Goblin (the
	// AGENTS.md row this closes).
	return e.withNames(sc)
}

// targetingController is the controller of the targeting spell or ability as it
// targeted (CR 608.2h), so a source that has left by resolution (a stolen Mogg
// Fanatic sacrificed to target the Regent) still names that controller rather
// than its owner. Absent when ev.Obj is no longer an object.
func targetingController(g *state.Game, obj state.ObjID, controllerOf func(state.ObjID) state.PlayerID) state.Target {
	if g.Obj(obj) == nil {
		return state.Target{}
	}
	return state.Target{Player: controllerOf(obj), IsPlayer: true}
}

// becomesTargetReferent is the "that creature/player" a BecomesTarget(Once)
// trigger refers to: the first target of the causing TargetsChosen event that
// satisfies the line's ValidTarget$ (the same test the matcher ran), a player
// target when only the player half matched, and the trigger's own source for
// a line with no ValidTarget$ (the Card.Self / ward shapes) or when nothing
// matches. Pawpatch Recruit's "other than that creature" reads this role.
func (e *Engine) becomesTargetReferent(t cards.Trigger, source state.ObjID, ev events.Event) state.Target {
	v, ok := t.Param(cards.PKValidTarget)
	if !ok {
		return state.Target{Obj: source}
	}
	you := e.controllerOf(source)
	for _, id := range ev.IDs {
		if e.matchesSpecFrom(v, id, you, source) {
			return state.Target{Obj: id}
		}
	}
	if (ev.Amount == 1 || ev.Amount == 3) &&
		effects.MatchesPlayerSpecCtx(e.G, v, ev.Player, you, e.playerSpecCtx(source)) {
		return state.Target{Player: ev.Player, IsPlayer: true}
	}
	return state.Target{Obj: source}
}

// counterResolveReferents binds the roles of Mode$ Countered and Mode$
// AbilityResolves. The countered object is the triggered card. The resolving
// ability's source (the Saga) is both the triggered card and the TriggerAbility
// referent Narci's TriggeredSpellAbility$CardManaCost reads ("that Saga's mana
// value").
func counterResolveReferents(c *effects.TriggerContext, k cards.TriggerMode, ev events.Event) {
	c.TriggerCard = ev.Obj
	if k == cards.TriggerAbilityResolves {
		c.TriggerAbility = ev.Obj
	}
}

// attackReferents binds the attacking-side roles shared by the attack-declared
// modes: the defending player the attackers declared against (ev.Player, what
// both modes' DefendingPlayer/AttackedTarget referents read) and, when the
// event names attackers, the attacking player whose seat resolves from those
// attackers' controller (the same capture the NewController$
// TriggeredAttackingPlayer spelling reads).
func attackReferents(controllerOf func(state.ObjID) state.PlayerID, c *effects.TriggerContext, ev events.Event,
	player func(state.PlayerID) state.Target) {
	c.DefendingPlayer = player(ev.Player)
	c.AttackedTarget = player(ev.Player)
	if len(ev.IDs) > 0 {
		c.AttackingPlayer = player(controllerOf(ev.IDs[0]))
	}
}

// payAndShuffleReferents binds the roles of the edh-trigB player-valued
// modes. PayLife (Font of Agonies) fires on the unlogged positive pay-life
// proposal: the payer is ev.Player and the amount is the life PAID -- the
// magnitude the proposal's positive Amount carries, what TriggerCount$
// LifeAmount (Font's CounterNum$ X) reads back. Shuffled (Widespread Panic)
// fires on the effect-caused shuffle: the player whose library was shuffled
// is ev.Player -- what ValidPlayer$ matched and what Widespread Panic's and
// Psychogenic Probe's DefinedPlayer$ TriggeredPlayer bodies resolve.
// PayCumulativeUpkeep (edh-trigF) binds the payer, the permanent whose upkeep
// was paid (ev.Obj) and the age paid -- the same AGE count the body's
// Count$CardCounters.AGE reads back at the source.
func payAndShuffleReferents(c *effects.TriggerContext, k cards.TriggerMode, ev events.Event,
	player func(state.PlayerID) state.Target) {
	c.TriggerPlayer = player(ev.Player)
	switch k {
	case cards.TriggerPayLife:
		c.TriggerAmount = ev.Amount
	case cards.TriggerPayCumulativeUpkeep:
		c.TriggerCard = ev.Obj
		c.TriggerAmount = ev.Amount
		c.TriggerPayingMana = events.ManaColorSpentFromText(ev.Text)
	}
}

// destroyedReferents binds the roles of a Mode$ Destroyed trigger (edh-trigC).
// TriggeredCard is the destroyed permanent (Cobra Trap's RememberObjects$
// TriggeredCard). TriggeredCauser is the player controlling the spell or
// ability whose resolution destroyed it (Karmic Justice's
// TargetsWithDefinedController$ TriggeredCauser); it rides TriggerPlayer, the
// one player slot a Destroyed trigger otherwise leaves empty, and stays absent
// when no resolution is running (a Jaws-style line that names no causer).
func destroyedReferents(c *effects.TriggerContext, b trigmatch.Board, ev events.Event,
	player func(state.PlayerID) state.Target) {
	c.TriggerCard = ev.Obj
	if causer, ok := trigmatch.DestroyCauser(b); ok {
		c.TriggerPlayer = player(causer)
	}
}

// attachedReferents is the Mode$ Attached capture (it moved here from
// triggerReferents unchanged, to keep that function under its ceiling):
// ev.Obj is the attaching Aura/Equipment, ev.IDs[0] the bearer it
// became attached to (trigmatch.attachedMatches guarantees a bearer-bearing
// Attach event reached this mode). The TriggerTarget role serves the
// TriggeredTarget/TriggeredTargetController spellings (Bramble
// Elemental's token owner); TriggerBearer -- a field ONLY this case
// sets -- is what TriggeredTargetLKICopy (Enormous Energy Blade's
// "tap that creature") resolves, so the bearer never masquerades as
// another mode's TriggerTarget provenance (a BecomesTarget trigger's
// TriggerTarget is the TARGETED permanent, becomesTargetReferent;
// reading it as a bearer would make Horobi destroy himself on every
// targeting).
func attachedReferents(c *effects.TriggerContext, ev events.Event) {
	c.TriggerCard = ev.Obj
	if len(ev.IDs) > 0 {
		c.TriggerTarget = state.Target{Obj: ev.IDs[0]}
		c.TriggerBearer = ev.IDs[0]
	}
}

// losesGameReferents is the Mode$ LosesGame capture: the loser is the event's
// Player, and their battlefield is read NOW, at the PlayerLost emit, before the
// CR 800.4a sweep moves it (TriggerLostBoard).
func losesGameReferents(c *effects.TriggerContext, g *state.Game, ev events.Event) {
	c.TriggerPlayer = state.Target{Player: ev.Player, IsPlayer: true}
	c.TriggerLostBoard = append([]state.ObjID(nil), g.Zone(state.ZBattlefield, ev.Player)...)
}

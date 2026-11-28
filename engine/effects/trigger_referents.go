package effects

import (
	"strings"

	"github.com/adams-shaun/gorge/engine/state"
)

// CounterMapEntry is one kind/count pair of a CounterPlayerAddedAll batch's
// counter map (TriggerContext.TriggerCounterMap).
type CounterMapEntry struct {
	Kind  string
	Count int32
}

// TriggerContext is event provenance, not the resolving ability's Targets or
// Source. Rules captures it when a trigger fires and retains it through stack
// placement and suspension. A Target's IsPlayer bit distinguishes seat zero
// from an absent referent. All fields are zero outside a trigger.
//
// TriggerCard and TriggerPlayer are separate: a zone change's card, a phase's
// active player, a damage recipient and a damage source are not interchangeable.
// Unsupported/ambiguous event roles stay absent rather than guessing.
type TriggerContext struct {
	// SourceLKIValid binds SourceChosenType/SourceChosenColor and
	// SourceManaColorSpent: the source's "as this enters" choices and its
	// cast-time mana spend as they were when it last stood on the
	// battlefield (CR 113.7a/608.2h). rules sets it for an ability whose
	// source has since left -- Dawn-Blessed Pennant's target offer, and A
	// Killer Among Us's resolution ("If target attacking creature token is
	// the chosen type", the enchantment sacrificed as the cost) -- because
	// the live object has had its choices cleared by then. It is source
	// provenance rather than event provenance, carried here so the resolving
	// Ctx's SpecContext inherits it through the embedded struct. Read
	// through sourceChosen only.
	SourceLKIValid bool
	// SourceLeftBeforePush marks a triggered ability whose source left the
	// battlefield after the trigger event and before the ability reached the
	// stack, and so may be back on the battlefield by the push as a later
	// incarnation (a creature that died with the permanent it watches and
	// was returned before triggers were put on the stack). The push stamp
	// then names the new object, which the ability does not refer to (CR
	// 400.7); "this creature" effects read this to find nothing.
	SourceLeftBeforePush bool
	SourceChosenType     string
	SourceChosenColor    string
	// SourceChosen is the departed source's card/player choice (its
	// Object.Chosen as it last stood on the battlefield): Dauntless
	// Bodyguard's sacrifice-cost Pump still names the creature it chose
	// (CR 607.2a/608.2h). Meaningful only with SourceLKIValid; never written.
	SourceChosen []state.Target
	// SourceManaColorSpent is the last-known cast-time spend of a source
	// that has left the battlefield, read by Count$Adamant (an evoked
	// Incarnation sacrificed before its enter trigger's intervening-if is
	// rechecked). Meaningful only with SourceLKIValid and a departed source.
	SourceManaColorSpent state.Mana
	// SourceTapped is the departed source's battlefield status as it last
	// stood, read by an intervening-if whose PresentDefined$ Self spec asks
	// Card.tapped / Card.untapped (House Cartographer's Survival: the
	// Cartographer died of Bear Trap's damage while its own Survival trigger
	// waited on the stack, and CR 603.4's resolution recheck must read the
	// tapped status the trigger fired against, CR 608.2h). Meaningful only
	// with SourceLKIValid and a departed source.
	SourceTapped bool
	// SourcePower, SourceToughness and SourceCounters are the departed
	// source's layer-derived power and toughness and its counters as it last
	// stood on the battlefield, read by Count$CardPower / CardToughness /
	// CardCounters (Threefold Thunderhulk's "Gnomes equal to its power" with
	// the creature sacrificed in response, CR 608.2h). Meaningful only with
	// SourceLKIValid and a departed source; SourceCounters is never written.
	SourcePower, SourceToughness int32
	SourceCounters               []state.Counter
	TriggerTarget                state.Target
	// TriggerTargetLKIValid marks TriggerTargetAttacking as the attacking
	// status TriggerTarget had on the battlefield when the trigger fired
	// (CR 608.2h). A condition gate reading the target after a zone change
	// (The Incredible Hulk's "if he's attacking" rider on a lethal combat
	// damage trigger) must see that status, not the cleared live field.
	// DamageDone-family captures set it; every other mode leaves it false.
	TriggerTargetLKIValid bool
	// TriggerTargetAttacking is the captured status, meaningful only with
	// TriggerTargetLKIValid.
	TriggerTargetAttacking bool
	TriggerSource          state.ObjID
	// TriggerSourceController is the controller of the spell or ability that
	// caused a BecomesTarget trigger, captured when the trigger fired (CR
	// 608.2h, 113.7a): Thunderbreak Regent's "that player" is the opponent
	// who controlled it when it targeted, even after a stolen source has
	// been sacrificed and its zone move reset Controller to its owner. Zero
	// IsPlayer (absent) for every other mode, which read the live object.
	TriggerSourceController state.Target
	// TriggerStack is the actual spell/ability object that caused a targeting
	// event. Unlike TriggerSource it is not unwrapped to its source permanent,
	// because Ward must counter that stack object itself.
	TriggerStack    state.ObjID
	DefendingPlayer state.Target
	// DefendingBattle is the planeswalker or battle object a
	// K:Ninjutsu permanent (CR 702.49b) enters attacking, when the returned
	// creature was attacking a non-player defender. It rides beside
	// DefendingPlayer, which remains the defending player (the object's
	// controller) -- the Attacking$ True entry rider emits both, and the
	// TokenAttacks event's IDs[1] slot carries the object. Zero when the
	// defender was a player, which is every non-ninjutsu binding.
	DefendingBattle state.ObjID
	// DefenderFixed is the effect itself names the defender (K:Ninjutsu's
	// CR 702.49c), so CR 508.4's controller choice is not offered.
	DefenderFixed bool
	// DefenderObj is the planeswalker or battle the triggering attacker is
	// attacking, bound per instance on a Mode$ Attacks trigger (CR 508.3a)
	// from the attacker's AttackingBattle. It is Forge's TriggeredDefender
	// when that defender is not a player (Raid Bombardment's "Valid
	// Planeswalker.TriggeredDefender"); DefendingPlayer stays the defending
	// seat. Zero for a player defender and every other trigger mode.
	DefenderObj   state.ObjID
	TriggerPlayer state.Target
	TriggerCard   state.ObjID
	// DelayedSelf is the AFFECTED object a delayed registration's body names
	// as Defined$ Self when the delayed trigger's SOURCE is a different
	// permanent (CR 603.7d: the AtEOT$ rider's source is the card that
	// created the promise, while the body still sacrifices or exiles the
	// token it minted). Set from state.DelayedTrigger.Source at fire time;
	// the stack object's Source is the creator, and stack.go resolves the
	// body's Ctx.Source against this object. Zero when source and referent
	// are one object (dash/warp/encore and every printed trigger).
	DelayedSelf state.ObjID
	// DelayedObject is the causing event's object for a delayed trigger:
	// the fire-time object TriggeredObject names.
	DelayedObject state.ObjID
	// DelayedRemembered is the set a delayed-trigger REGISTRATION captured
	// (RememberObjects$ at registration time), which DelayTriggerRemembered
	// names. It is carried beside Ctx.Remembered because an event-matched
	// registration's Remembered is the firing EVENT's object -- the same
	// capture a printed trigger of that mode makes -- so the two referents
	// cannot share one slot.
	DelayedRemembered []state.Target
	// DelayedCaptureOnly marks a delayed body whose registration remembered
	// only its creating trigger's event capture (state.DelayedTrigger.
	// CaptureOnly): Defined$ Remembered and the host-remembered player
	// derivations read what the body itself remembered, with no fallback to
	// the capture. Triggered*/Spawner>/DelayTriggerRemembered are unaffected.
	DelayedCaptureOnly bool
	// DelayedRememberedStamps is the registration's Incarnation and ZoneGen stamp of
	// each DelayedRemembered object (state.DelayedTrigger.RememberedStamps):
	// ChangeZone's Defined$ DelayTriggerRemembered[LKI] mover skips an object
	// that has become a new object since (CR 400.7).
	DelayedRememberedStamps []state.TargetStamp
	// DelayedImprinted is the registration's ImprintCards$ capture
	// (state.DelayedTrigger.Imprinted): the imprint set an api:Effect held at
	// registration, which the delayed body's IsImprinted filter reads instead
	// of the source object's live association -- the chain's own `DB$ Cleanup
	// | ClearImprinted$ True` cleared that before the trigger ever fired
	// (Flickerform's end-step return, CR 603.7a/610.3). nil is a registration
	// that took no snapshot, which keeps the live association the only
	// reader, exactly as before.
	DelayedImprinted []state.ObjID
	// DelayedManaSpent is the registration's carried cast-time spend of each
	// remembered spell that had left the stack by the time the body fires
	// (state.DelayedTrigger.RememberedManaSpent): targetManaSpentLKI answers
	// Count$CastTotalManaSpent for such a spell from it (CR 608.2h).
	DelayedManaSpent []state.ManaSpentLKI
	// TriggerRememberedStamps is the fire-time Incarnation stamp of each
	// object in the trigger's own remembered capture (Ctx.Remembered, what
	// the TriggeredCard referent family resolves): captured by rules when the
	// trigger was QUEUED, when the remembered objects stood as the triggering
	// event left them. A trigger that resolves later refers to the object
	// that existed then (CR 400.7), so a delayed trigger it registers stamps
	// an object listed in TriggerRememberedMoved from here rather than from the
	// resolving state -- a dies trigger whose card was returned and died again
	// while the trigger sat on the stack stamps the first graveyard incarnation
	// and its end-step return moves nothing. Not serialized into events.Event -- the
	// per-stack capture is rebuilt by the same replay re-derivation as
	// TriggerPaidX/TriggerConverge; the stamp a registration keeps rides the
	// DelayedRegister event's Text (the established suffix channel).
	TriggerRememberedStamps []state.TargetStamp
	// TriggerRememberedMoved lists the objects of TriggerRememberedStamps
	// whose ZoneGen moved between the trigger firing and the start of its
	// resolution (rules.rememberedMovedSinceFire): each is a new object the
	// trigger's referents cannot find (CR 400.7), so ChangeZone's
	// Defined$ Triggered* mover skips it. Not serialized into events.Event,
	// like its neighbour: replay re-derives the queue-time capture.
	TriggerRememberedMoved []state.ObjID
	// TriggerSourceMoved reports that the ability's source was off the
	// battlefield when it went on the stack and has changed zones since,
	// computed with TriggerRememberedMoved at the start of resolution
	// (rules.sourceMovedSinceFire): the source is a new object the ability
	// cannot find (CR 400.7), so an Attach of the source itself does nothing.
	// Not serialized into events.Event; replay re-derives it.
	TriggerSourceMoved bool
	// SourceRemembered is the fire-time snapshot of the source's persistent
	// event-backed Remembered list, with SourceIncarnation its Incarnation
	// stamp at the same instant. A pending trigger belongs to the object that
	// existed when it fired (CR 400.7), and a body that resolves
	// `Defined$ Remembered` (the Skyclave Apparition "return the exiled card"
	// class) reads the source's persistent list through sourceRemembered --
	// which must answer with the OLD object's list when the source re-entered
	// the battlefield while this trigger sat on the stack: the entry fold
	// clears a re-entering object's list (CR 400.7: a battlefield re-entry is
	// a new object), but that clear is the NEW object's forgetting, never a
	// licence to strand the old object's pending referents in exile. rules
	// captures the snapshot in triggerReferents only when the source carries
	// a list (nil otherwise, so the read falls through to the live field and
	// every resolution without a re-entry is byte-identical); consumed only
	// when the live Incarnation has moved past the fire-time one, so an
	// unchanged object -- and any mid-resolution write to it -- still reads
	// live. Not serialized into events.Event, exactly like
	// TriggerRememberedStamps: replay re-derives the queue-time capture.
	SourceRemembered  []state.Target
	SourceIncarnation uint32
	// SourceReturned is true while an ability resolves whose source left the
	// battlefield and returned since it went on the stack (SourceIsNewObject). That
	// source is a new object (CR 400.7), so a filter's Self does not name it and its
	// Other and StrictlyOther can. The remembered and exiled-with readers keep
	// following it: what the old object did stays linked to the ability. Resolve
	// sets it at each body of the chain.
	SourceReturned bool
	// SelfLeaves marks a Mode$ ChangesZone | Origin$ Battlefield |
	// ValidCard$ Card.Self trigger ("When CARDNAME leaves the battlefield").
	// Its capture is the leaving source itself, so Defined$ Remembered must
	// not fall back to it: the linked ability (CR 607.2a: Mesmeric Fiend's
	// "return the exiled card") refers only to what the source's own enters
	// ability remembered, and an empty list is the empty set. rules sets it
	// in triggerReferents; resolvedRemembered reads it.
	SelfLeaves bool
	// Chapter marks a Saga's chapter ability (rules' checkChapterTriggers).
	// It has no capture and its resolution starts with an empty remembered
	// set, but its linked chapters (CR 607.2a, 714.2b) remember on the Saga
	// itself: The Measure of a Man's chapter III returns the card chapter I
	// exiled. So a Defined$ Remembered read the resolution has written
	// nothing for answers with the Saga's persistent list, as Forge's host
	// card list does. rules sets it; resolvedRemembered and hostRemembered
	// read it.
	Chapter bool
	// ChapterLast marks the Saga's final chapter ability (rules' checkChapterTriggers);
	// trig:AbilityResolves' LastChapter reads it when the ability resolves.
	ChapterLast bool
	// RememberWriterAbove marks a chain walk past a link that remembers objects
	// (RememberChanged$ and its family). The capture is then no fallback for
	// Defined$ Remembered: the body named its memory, and a link that wrote
	// nothing leaves it empty (Forge reads the host's list, which never holds
	// the capture). The Mighty Thor's "exile up to one target, then return
	// that card" with no target returns nothing. Resolve sets it for its walk.
	RememberWriterAbove bool
	// Reflexive marks a CR 603.12 reflexive triggered ability ("When you do,
	// ...") minted by effImmediateTrigger through Host.QueueReflexiveTrigger.
	// Its stack object's Remembered is the instance's OWN remembered set --
	// real memory, not a fire-time event capture -- so the resolution binds
	// Ctx.Captured from SpawnerCaptured (the spawning ability's capture, what
	// the Spawner> chain reads) instead of from the object's Remembered.
	Reflexive       bool
	SpawnerCaptured []state.Target
	// OptionalSpec is the OptionalDecider$ spec an api:Effect Triggers$
	// body registered its delayed trigger with (state.DelayedTrigger.
	// OptionalSpec). The registration carries it because a Mode$ Phase
	// body is never re-parsed at fire time; it rides this context to the
	// minted stack object so resolveTop's CR 603.5 optional gate can pose
	// the election the trigger line names, which findTriggerForAbility
	// cannot recover for a delayed Effect body (its Ability is an
	// Execute$ SVar sub-ability, not a face Triggers entry). Empty for
	// every printed trigger and every registration with no election.
	OptionalSpec     string
	AttackingPlayer  state.Target
	AttackedTarget   state.Target
	TriggerActivator state.Target
	// TriggerCardController is the controller the triggering card had as it
	// LEFT the battlefield or entered it (CR 603.10a), recorded when the trigger fires and
	// carried with the ability onto the stack. It is absent for every other
	// event: a cast card's controller is its current one.
	TriggerCardController state.Target
	// TriggerMana is the fixed-order WUBRGC set of mana types produced by
	// the mana ability that caused a TapsForMana trigger. ManaReflected's
	// ReflectProperty$ Produced form consumes it; unlike TriggerAmount, it
	// preserves mixed-type production.
	TriggerMana string
	// TriggerAmount is the magnitude the causing event carried -- the Damage
	// event's dealt-damage amount for a DamageDone/DamageDealtOnce trigger,
	// etc. It is what the TriggerCount$ heads (DamageAmount, LifeAmount,
	// Amount) answer: the value has to come from the event that fired the
	// trigger, so it is captured here exactly like the other provenance roles
	// and survives to resolution through the per-stack-instance
	// triggerContexts map. Zero when the causing event carried no amount.
	TriggerAmount int32
	// TriggerCounterMap is the per-kind counter map a CounterPlayerAddedAll
	// batch carried (Forge's AbilityKey.CounterMap): one entry per kind the
	// action put on the trigger's recipient, in first-seen (event) order, each
	// count the batch's total for that kind. A single CounterChange event has
	// one kind, so the map is a one-entry slice outside an open action batch;
	// rules' action-batch latch merges the events of one put action into the
	// whole map. PutCounter's TriggeredCounterMap$ reader copies it. Not
	// serialized into events.Event -- replay re-derives the same batch from
	// the same events and bracket.
	TriggerCounterMap []CounterMapEntry
	// TriggerRememberedAmount is the per-trigger remembered Integer a rider
	// bound on the spawning ability (Forge's SpellAbility.addRemembered):
	// ImmediateTrigger's RememberSVarAmount$ evaluates the named SVar in the
	// spawning resolution's context and records the result here, and the
	// reflexive ability it mints carries the value to its own resolution
	// through the same per-stack-instance triggerContexts map as
	// TriggerAmount. It is what Count$TriggerRememberAmount answers (TDM New
	// Way Forward's "deals that much damage ... and you draw that many
	// cards"). Deliberately NOT TriggerAmount: that is the magnitude the
	// causing EVENT carried, a different provenance channel. Zero when no
	// rider bound one; the head reads zero legitimately (Forge's default
	// remembered amount is zero).
	TriggerRememberedAmount int32
	// TriggerResult is the die result a Mode$ RolledDie trigger fired on (the
	// canonical die-roll Note's modified result, effects.DieRollResult). It is
	// what the TriggerCount$Result head answers -- Mr. House's
	// "BranchConditionSVar$ TriggerCount$Result" reads the roll the trigger
	// matched, long after the RollDice resolution that produced it has
	// finished, so like TriggerAmount it is captured at fire time and carried
	// to resolution through the per-stack-instance triggerContexts map. Zero
	// outside a RolledDie trigger; a real roll is always >= 1, so zero is
	// unambiguous absence.
	TriggerResult int32
	// TriggerResultMax is the highest die result in the roll batch a Mode$
	// RolledDieOnce trigger fired on (the canonical batch roll Note's Pairs
	// max, effects.DieRollBatchResult). It is what the TriggerCountMax$Result
	// head answers -- Farideh, Devil's Chosen's "if any of those results was
	// 10 or higher" (a ConditionCheckSVar$ on that head),
	// which must survive the roll resolution like TriggerResult. Zero outside
	// a RolledDie/RolledDieOnce trigger; a real result is always >= 1.
	TriggerResultMax int32
	// TriggerStormCount is the number of spells cast this turn, the
	// triggering one included, when a storm trigger fired (CR 702.40a:
	// "copy it for each other spell that was cast before it this turn").
	// It is what the TriggerCount$CurrentStormCount head answers (Forge's
	// name for the same fire-time count); captured at fire time so spells
	// cast in response to the trigger do not add copies. Zero outside a
	// storm trigger.
	TriggerStormCount int32
	// TriggerScryNum is the number of cards a Mode$ Scry trigger's completed
	// scry looked at (CR 701.22a; effects.ScryRecordLooked), captured at fire
	// time. It is what the TriggerCount$ScryNum head answers. Zero outside a
	// Scry trigger.
	TriggerScryNum int32
	// TriggerIncrementSpent is the mana spent to cast the triggering spell,
	// captured when an Increment trigger fires (CR 702.191a). Increment's
	// condition is an intervening "if" (CR 603.4) rechecked as the ability
	// resolves, and the spend is event-relative: no state at resolution can
	// re-derive it, so it travels with the ability like TriggerStormCount.
	// Zero outside an Increment trigger.
	TriggerIncrementSpent int32
	// TriggerEvolvePower, TriggerEvolveToughness and TriggerEvolveIncarnation
	// are the entering creature's derived power and toughness and its
	// battlefield Incarnation as an Evolve trigger fired (CR 702.100a).
	// Evolve's condition is an intervening "if" (CR 603.4) rechecked as the
	// ability resolves: a creature still on the battlefield (same
	// Incarnation) is read live, one that left is read from this snapshot
	// (CR 608.2h). TriggerEvolveValid marks the snapshot as taken; it is
	// false outside an Evolve trigger.
	TriggerEvolvePower, TriggerEvolveToughness int32
	TriggerEvolveIncarnation                   uint32
	TriggerEvolveValid                         bool
	// TriggerPaidX snapshots the paid X of TriggerCard when this trigger
	// matched. CR 107.3m binds that value at trigger time: it must survive if
	// the card later leaves the stack or battlefield before the ability
	// resolves. For a Mode$ Cycled trigger it is the X paid for the cycling
	// ability that caused the discard (CR 702.29d / 107.3i), because the
	// discarded card itself carried no {X}. Zero is both a valid paid value
	// and the value for a triggering card with no paid X.
	TriggerPaidX int32
	// TriggerBearer is the permanent an Aura/Equipment BECAME attached to
	// (rules/triggerReferents' Attached case, over the one shared Attach
	// event: ev.Obj is the attachment, ev.IDs[0] the bearer). It is the
	// exact referent Defined$ TriggeredTargetLKICopy resolves for an
	// Attached execute (Enormous Energy Blade's "tap that creature"). Only
	// the Attached capture sets it, so it can never masquerade as another
	// mode's provenence: a BecomesTarget trigger's "that permanent" is the
	// TARGETED object, which the BecomesTarget arm records as TriggerTarget
	// beside the TriggerStack marker, and the LKI-copy resolver reads that
	// role through the marker rather than through this field. Zero outside
	// an Attached trigger.
	TriggerBearer state.ObjID
	// TriggerLostBoard is the battlefield the departing player controlled
	// when a Mode$ LosesGame trigger fired, in battlefield-zone order (CR
	// 800.4a, 608.2h): the loss's own state-based sweep removes those
	// permanents before the trigger resolves, so Defined$
	// TriggeredLastStateBattlefieldLKICopy (Miss Highwater) reads the ids
	// captured here, never the live battlefield. Captured by rules/
	// triggerReferents from the PlayerLost event, immutable once built, and
	// not serialized into events.Event: replay re-derives it at the same
	// point. Empty outside a LosesGame capture.
	TriggerLostBoard []state.ObjID
	// TriggerAbility is the minted ability STACK OBJECT an AbilityCast /
	// SpellAbilityCast trigger fired on. An AbilityPush event's Obj
	// is the source PERMANENT -- events.Apply mints the ability's stack wrapper
	// off the event -- so Remembered alone names the battlefield permanent and
	// every Defined$ TriggeredSpellAbility consumer would resolve a non-stack
	// object (effCopySpellAbility's stack zone guard then no-ops silently).
	// Rules captures the wrapper id at fire time, when it is deterministically
	// the topmost non-trigger ability wrapper whose Source is the triggering
	// permanent (the same mechanism TriggerPaidX/TriggerConverge use: no event
	// schema change, a log-only replay folds the same AbilityPush, mints the
	// same id and re-runs the capture at the same point). Zero for a spell-cast
	// trigger (the ev.Obj spell object is TriggerCard) and for every other
	// mode. Unlike TriggerStack it is not a targeting event's object; it is
	// the activation provenance the copy / ChangeX / counter family reads.
	TriggerAbility state.ObjID
	// TriggerConverge snapshots the CR 107.4f converge colour count of
	// TriggerCard's cast when this trigger matched (rules/trigger_referents'
	// capture beside TriggerPaidX, read by evalRefProperty's Converge
	// property). The same trigger-time binding rule applies: the colours were
	// spent when the spell was cast, so a spell countered between trigger push
	// and resolution must not read 0 -- its stack->graveyard move clears the
	// live Object.ConvergeColours, while this snapshot survives to resolution.
	// Zero is both a valid count and the value for a triggering card whose
	// cast carried none.
	TriggerConverge int32
	// TriggerOffspringPaid and TriggerSquadPaid are the triggering card's offspring
	// and squad payments, snapshotted with X: the move of a source that left before
	// its enters trigger resolved clears the live fields, and the token still copies
	// what it was (CR 608.2h, from memory).
	TriggerOffspringPaid bool
	TriggerSquadPaid     int32
	// TriggerManaSpent snapshots the CR 601.2h / 106.12 TOTAL mana actually
	// spent to cast TriggerCard when this trigger matched (engine/rules/
	// trigger_referents' capture beside TriggerPaidX/TriggerConverge, read by
	// evalRefProperty's CastTotalManaSpent property). TriggerManaSnowSpent and
	// TriggerManaTyped carry the per-producer breakdown the filtered
	// `TriggeredCard$CastTotalManaSpent <Type>` spelling selects (the
	// ManaSnowSpent / Treasure / Cave / Desert captures the plain head reads,
	// in state.TypedManaTags order). The same trigger-time binding rule as
	// TriggerConverge applies: the mana was spent when the spell was cast, so
	// a spell that has left the stack (countered, or resolved onto the
	// battlefield) before the trigger resolves must not read the zeroed live
	// fields -- these snapshots survive to resolution. Zero is both a valid
	// spend and the value for a triggering card whose cast carried none.
	TriggerManaSpent     int32
	TriggerManaSnowSpent int32
	TriggerManaTyped     [4]int32
	// TriggerPayingMana is the per-colour mana a PayCumulativeUpkeep trigger's
	// payment spent (rules' noteCumulativeUpkeepPaid), read by
	// Count$TriggeredPayingMana.<Colour>[.<Colour>] (Balduvian Fallen's "for
	// each {B} or {R} spent this way"). Zero for any other trigger.
	TriggerPayingMana state.Mana
	// TriggerBlocker is the BLOCKING creature of the DeclareBlockers pair a
	// Mode$ Blocks trigger fired for (engine/rules/trigger_match.go's
	// checkBlocksTriggers). A Blocks trigger's Remembered carries the pair's
	// ATTACKER (Godsend's Blocks half reads DefinedCards$ TriggeredAttackers),
	// so the blocker role is the only exact referent for the
	// TriggeredBlockerLKICopy/TriggeredBlockerController spellings -- without
	// it they resolve the remembered attacker. The role-absent fallback (the
	// AttackerBlockedByCreature queue entries, whose Remembered IS the
	// blocker, and hand-built contexts) keeps the old Remembered read, exactly
	// like TriggerBearer's discipline. Zero outside a Blocks capture; not
	// serialized into events.Event -- the per-stack-instance capture is
	// rebuilt by the same replay re-derivation as TriggerPaidX/TriggerConverge.
	TriggerBlocker state.ObjID
	// TriggerEnlisted is the nonattacking creature an attacking creature
	// tapped for CR 702.154's enlist action (engine/rules/enlist.go): the Enlist
	// event's Obj is the ATTACKING creature, so the enlisted creature -- what
	// Mode$ Enlisted's ValidEnlisted$ filters and what Defined$
	// TriggeredEnlisted names (Goblin Morale Sergeant's conjured duplicate) --
	// rides IDs[0] and is captured here at fire time. Zero outside an Enlisted
	// capture; not serialized into events.Event -- the per-stack-instance
	// capture is rebuilt by the same replay re-derivation as
	// TriggerPaidX/TriggerConverge.
	TriggerEnlisted state.ObjID
	// TriggeredOpponentsVotedSame / TriggeredOpponentsVotedDiff are the two
	// List$ opponent sets the canonical vote-finished carrier (engine/effects/
	// vote.go) encodes: the players other than the TRIGGER SOURCE'S
	// CONTROLLER who voted for a choice that controller voted for / for a
	// different one, in voter order. The carrier Note carries the RAW ballots
	// (each voter's player id + pick); rules/trigger_referents' Vote case
	// re-splits them against the source's controller via the shared
	// effects.VoteSplit -- the vote CASTER is irrelevant to the referent, so
	// a vote cast by an opponent binds the sets exactly as one cast by the
	// carrier's controller does. The Defined$ spellings
	// TriggeredOpponentVotedSame/TriggeredOpponentVotedDiff and the count
	// ref TriggeredPlayersOpponentVotedDiff$Amount read them at resolution,
	// long after the event. Not serialized into events.Event -- the ballots
	// live ON the carrier Note (Pairs) and the per-stack capture is rebuilt
	// by the same replay re-derivation as TriggerPaidX/TriggerConverge. Both
	// empty outside a Vote capture.
	TriggeredOpponentsVotedSame []state.PlayerID
	TriggeredOpponentsVotedDiff []state.PlayerID
	// TriggerDamageSources / TriggerDamageTargets are the deduplicated
	// matching source and target sets of the whole damage batch a Mode$
	// DamageAll trigger fired for (trig:DamageAll): every (source, target)
	// pair the batch's Damage events carried that matched the trigger's
	// ValidSource$/ValidTarget$, in first-seen event order, captured on the
	// batch latch entry and patched onto the queued trigger at batch close.
	// They are the referents the plural corpus readers resolve -- Malcolm
	// Keen-Eyed Navigator's and Hordewing Skaab's
	// "TriggeredPlayersTargets$Amount" (the count of matching target
	// PLAYERS, the "for each opponent dealt damage" reading), Breeches'
	// "Defined$ TriggeredTargets" ("each of those opponents' libraries") and
	// Nelly Borca's "Defined$ TriggeredSourcesController" ("you and the
	// controller of those creatures"). The singleton TriggerSource /
	// TriggerTarget roles stay the FIRST matching pair's, exactly as before;
	// an absent set (hand-built context, a batch-less capture) falls back to
	// those singleton semantics. Not serialized into events.Event -- the
	// capture is rebuilt by the same replay re-derivation as TriggerAmount's
	// batch total.
	TriggerDamageSources []state.ObjID
	TriggerDamageTargets []state.Target
	// TriggerAttackers is the attackers that passed THIS trigger line's own
	// ValidAttackers$ filter when a Mode$ AttackersDeclared /
	// AttackersDeclaredOneTarget trigger fired (engine/rules/trigmatch's shared
	// AttackersDeclaredMatchedAttackers walk, called at the queue point in
	// checkFaceTriggers). It is what the count ref
	// TriggerObjectsAttackers$Amount reads -- The Earth King's "search your
	// library for up to that many basic land cards", where "that many" is the
	// count of attackers the line's powerGE4 filter admitted, not the whole
	// declared batch: Ctx.Remembered for a batch AttackersDeclared trigger is
	// every declared attacker plus the defending player (triggerRemembered's
	// batch shape), a superset this ref must never read. Deliberately the
	// MATCHED SUBSET only, in declaration order, with no trailing player
	// entry (evalRefProperty's Amount skips players anyway, but the capture
	// simply never includes one). Not serialized into events.Event -- the
	// per-stack capture is rebuilt by the same replay re-derivation as
	// TriggerPaidX/TriggerConverge, because pushTrigger re-executes. Empty
	// outside an AttackersDeclared capture (a hand-built context reads a
	// legitimate zero, never a Remembered fallback).
	TriggerAttackers []state.ObjID
	// TriggerAttackedPlayers is the distinct players being attacked by the
	// declaration that fired a Mode$ AttackersDeclared trigger, in declaration
	// order (a planeswalker's or battle's attack names its controller or
	// protector, CR 506.3d). It is what the count ref
	// TriggeredPlayersAttackedTarget$Amount reads (Commander Liara Portyr's
	// SVar:X). Rules binds it at the queue point from the declaration scratch,
	// falling back to the event's one defender; empty outside an
	// AttackersDeclared capture. Not serialized into events.Event; pushTrigger
	// re-derives it on replay like TriggerAttackers.
	TriggerAttackedPlayers []state.PlayerID
}

// TriggeredCardController is the one resolver for "that card's controller"
// in a trigger -- Defined$, OptionalDecider$, UnlessPayer$ and the targeting
// restriction all read it here. A card that left the battlefield is referred
// to as it last existed there (CR 603.10a): a stolen creature that dies is its
// taker's, although the move has already returned it to its owner. Otherwise
// it is the triggering card's current controller, the card being TriggerCard
// or, for a mode that records none, the first object the trigger remembered.
func TriggeredCardController(g *state.Game, tc TriggerContext, remembered []state.Target) (state.PlayerID, bool) {
	if tc.TriggerCardController.IsPlayer {
		return tc.TriggerCardController.Player, true
	}
	card := tc.TriggerCard
	if card == 0 {
		for _, t := range remembered {
			if !t.IsPlayer {
				card = t.Obj
				break
			}
		}
	}
	if o := g.Obj(card); o != nil {
		return o.Controller, true
	}
	return 0, false
}

// TriggeredSourceController is the one resolver for "the controller of the
// source the causing event recorded": Defined$
// TriggeredSourceController/TriggeredSourceSAController and OptionalDecider$
// TriggeredSourceController all read it here. The captured event role
// (TriggerSource) is preferred, because for a DamageDone trigger Remembered
// holds the DAMAGED object -- its controller is exactly wrong for the source
// form. Remembered[0]'s controller is the fallback for a trigger that
// captured no source role. ok is false when no live object resolves.
func TriggeredSourceController(g *state.Game, tc TriggerContext, remembered []state.Target) (state.PlayerID, bool) {
	if tc.TriggerSourceController.IsPlayer {
		return tc.TriggerSourceController.Player, true
	}
	ref := tc.TriggerSource
	if ref == 0 && len(remembered) > 0 {
		ref = remembered[0].Obj
	}
	if o := g.Obj(ref); o != nil {
		return o.Controller, true
	}
	return 0, false
}

// spawnerChain strips Forge's "Spawner>" chain prefix from one ref argument,
// reporting whether the prefix was present, with the inner ref trimmed.
// Shared by the control/ownership referent grammar (controlReferent and
// controlReferentPlayers), the count-head reader (refTargets) and the
// damage-source reader (damageSourceSpecTargets) so the three cannot drift
// about what the chain spelling is.
func spawnerChain(spec string) (string, bool) {
	inner, ok := strings.CutPrefix(spec, "Spawner>")
	if !ok {
		return "", false
	}
	return strings.TrimSpace(inner), true
}

// controlReferentNotedForLabel reports the label of a `Player.NotedFor<label>`
// control/ownership referent argument (Forge's PlayerProperty.NotedFor), or
// "" when ref is not that shape. The label is dynamic (NotedForStargate,
// NotedForWar, ...), so it cannot be a fixed StrCodes key; a prefix split is
// the same shape wordPredicate uses for the card-side `NotedFor<label>` word.
// It keeps the classifier and the resolver on one predicate, so the matcher
// and the UnknownPredicates census cannot drift.
func controlReferentNotedForLabel(ref string) string {
	label, ok := strings.CutPrefix(ref, "Player.NotedFor")
	if !ok {
		return ""
	}
	return label
}

// controlReferent is the single classifier for the two-token ownership and
// control grammar. The Triggered* arms read event provenance; the Targeted*
// arms read only the targets of the resolving object. A "Spawner>" chain is
// recognised when its INNER ref is (Forge's adjustTriggerContext re-anchor,
// resolved against the same riding TriggerContext); every other provenance
// chain and every unknown inner ref stays unknown, failing closed.
func controlReferent(p string) (op, ref string, ok bool) {
	op, ref, ok = strings.Cut(p, " ")
	if !ok || (op != "ControlledBy" && op != "OwnedBy") {
		return "", "", false
	}
	if inner, isChain := spawnerChain(ref); isChain {
		ref = inner
	}
	switch controlReferentCodes.Code(string(ref)) {
	case controlReferentTriggeredTarget:
		return op, ref, true
	case controlReferentOpponentNonActive:
		// Forge's CardProperty `OwnedBy` takes a whole PlayerProperty, so
		// the bare Opponent base beside the NonActive qualifier is the
		// shared player-spec grammar reached without the Player. prefix
		// (both words read by player_filter.go); resolved by
		// controlReferentPlayers exactly like a Player.<qualifier> ref. The
		// carrier is Tataru Taru's Scions' Secretary
		// (.cards/cardsfolder/t/tataru_taru.txt, `T:Mode$ Drawn | ValidCard$
		// Card.OwnedBy Opponent.!Active`, the !Active spelling folded by
		// engine/cards/parse.go's canonicalNonActive): Forge matches a Drawn
		// trigger's ValidCard$ against the drawn card and `OwnedBy` against
		// that card's owner, the drawing player (CR 108.4a), so the scope is
		// "an opponent of the controller who is not the active player".
		return op, ref, true
	}
	if enchantedControllerPropertyRef(ref) {
		return op, ref, true
	}
	// Player.NotedFor<label> is a global player property resolved by the
	// shared player-spec evaluator (controlReferentPlayers below), exactly like
	// Player.EnchantedBy. The label is dynamic, so it is a prefix arm rather
	// than a table key.
	if controlReferentNotedForLabel(ref) != "" {
		return op, ref, true
	}
	// Player.Active resolves directly to the active seat in
	// controlReferentPlayers (the only corpus carrier is Weftwalking's
	// Affected$ and its ThisTurnCast gate).
	// ActivePlayer is Forge's other spelling of the same seat (Ian Malcolm,
	// Chaotician's "!OwnedBy ActivePlayer").
	if ref == "Player.Active" || ref == "ActivePlayer" {
		return op, ref, true
	}
	// Every other Player.<qualifier> is Forge's player-property grammar
	// applied to the owner/controller (CardProperty.OwnedBy/ControlledBy
	// test player.isValid first). Delegate to the shared player-spec
	// evaluator's own known/unknown verdict rather than hand-listing the
	// spellings: Player.Opponent, Player.Other, Player.isMonarch,
	// Player.EnchantedController and Player.CardOwner are the corpus
	// carriers. An unrecognised qualifier (Player.NoSuchThing,
	// Player.targetedBy) still fails closed here and stays reported by
	// UnknownPredicates.
	if strings.HasPrefix(ref, "Player.") && controlReferentPlayerSpecKnown(ref) {
		return op, ref, true
	}
	return "", "", false
}

// controlReferentPlayerSpecKnown reports whether every clause of a
// Player.<qualifier> control/ownership referent is a spelling the shared
// player-spec evaluator (MatchesPlayerSpecCtx) reads. It walks the compiled
// form's own classification -- the qualifier table plus the evaluator-only
// spellings compilePlayerSingle records -- so the classifier cannot disagree
// with the matcher about a qualifier. An empty or unknown clause makes the
// whole ref unknown, which keeps an unrecognised qualifier failing closed and
// visible to UnknownPredicates.
func controlReferentPlayerSpecKnown(ref string) bool {
	ps := compiledPlayerSpecFor(ref)
	if len(ps.alts) == 0 {
		return false
	}
	for _, alts := range ps.alts {
		if len(alts) == 0 {
			return false
		}
		for i := range alts {
			if !controlReferentPlayerClauseKnown(&alts[i]) {
				return false
			}
		}
	}
	return true
}

func controlReferentPlayerClauseKnown(c *playerClause) bool {
	if c.blank {
		return false
	}
	if c.dealt {
		return true
	}
	if c.bare {
		return c.bareCode != 0
	}
	if len(c.single) == 0 {
		return false
	}
	for i := range c.single {
		if !controlReferentPlayerAltKnown(&c.single[i]) {
			return false
		}
	}
	return true
}

// controlReferentPlayerAltKnown mirrors matchesPlayerSingleSpec's dispatch:
// a qualifier is known when the compiled spec classified it in
// playerSpecQualifierCodes or when the evaluator's explicit string arms read
// it. The string-arm spellings are shared with player_filter.go, so a new
// arm there needs its one entry here (compiledPlayerSpec's own fields still
// own the classification).
func controlReferentPlayerAltKnown(a *playerAlt) bool {
	if a.negInner {
		return a.baseCode != 0 && a.innerKnown
	}
	if !a.qualified {
		return a.baseCode != 0
	}
	if a.baseCode == 0 {
		return false
	}
	if (a.base == "Player" || a.base == "Any") && (a.qualifier == "CardOwner" || a.qualifier == "Owner") {
		return true
	}
	if a.qualifier == "Chosen" || a.qualifier == "IsRemembered" {
		return true
	}
	playerBase := a.base == "Player" || a.base == "Any"
	if kind, is := strings.CutPrefix(a.qualifier, "withMost"); is {
		// Mirror playerHasMost exactly: life/hand counts from the table,
		// permanent count, and the Type<X> family (with an optional "Only"
		// suffix). The Type family is a prefix read, not a table key, so a
		// table-only check wrongly called No Witnesses' withMostTypeCreature
		// and Tectonic Hellion's withMostTypeLand unread.
		kind = strings.TrimSuffix(kind, "Only")
		return playerBase && (playerHasMostCodes.Code(kind) != 0 ||
			kind == "PermanentInPlay" || strings.HasPrefix(kind, "Type"))
	}
	if rem, is := strings.CutPrefix(a.qualifier, "controls"); is {
		// The evaluator reads the generic controls<ValidCards> property on
		// every known base (Player/Any/You/Opponent/Other), so the
		// classifier must not restrict it to Player/Any.
		return rem != ""
	}
	if rem, is := strings.CutPrefix(a.qualifier, "HasCardsIn"); is {
		// matchesPlayerSingleSpec's HasCardsIn<zone>_<objspec> arm reads the
		// object filter through the shared restrictions parsers; the same
		// every-base rule as controls applies.
		return rem != ""
	}
	if ref, is := strings.CutPrefix(a.qualifier, "wasDealtDamageThisGameBy "); is {
		// matchesPlayerSingleSpec resolves the ref through the shared
		// damage-record reader; an empty ref is not a spelling it reads.
		return ref != ""
	}
	if a.qualCode != 0 {
		return true
	}
	if label, is := strings.CutPrefix(a.qualifier, "NotedFor"); is && label != "" {
		return a.base == "Player" || a.base == "Any"
	}
	if _, _, _, ok := splitPlayerCountCompare(a.qualifier); ok {
		return true
	}
	if _, rhs, ok := splitPlayerCompareToken(a.qualifier); ok {
		// The SHAPE is what makes the qualifier read: matchesPlayerSpecSVars
		// resolves a symbolic right-hand side (lifeEQX) from the context's or
		// the source's SVars before the comparison. A numeric-only check here
		// wrongly called Celestial Convergence's lifeEQX unread.
		return rhs != ""
	}
	return false
}

// targetReferent is the shared classifier for TargetedPlayerCtrl and the
// matching arm. It must remain separate from controlReferent because this is
// a one-token predicate, not a ControlledBy/OwnedBy argument.
func targetReferent(p string) bool { return p == "TargetedPlayerCtrl" }

// controlReferentPlayers resolves the player or players a control/ownership
// referent names. A Targeted* referent is resolution-only: SpecContext has
// ResolutionTargets set only by effects.Ctx.SpecContext (or the resolution
// legality recheck), never while an offer is being built. Every absent target,
// gone object, or unsupported reference is unbound rather than guessed.
func controlReferentPlayers(g *state.Game, sc SpecContext, op, ref string) ([]state.PlayerID, bool) {
	if g == nil {
		return nil, false
	}
	// spawnercontrol: Forge's adjustTriggerContext re-anchor. "Spawner>"
	// re-anchors the rest of the chain on the firing trigger's own event
	// roles, and the TriggerContext rides the resolving ability's stack
	// context into the body (rules binds ctx.TriggerContext from the stack
	// object) and into the offer census (e.targetSpecContext binds it again
	// for the CR 608.2b recheck), so stripping the prefix and resolving the
	// inner ref against the SAME SpecContext is the whole arm: the control
	// referents read event ROLES, not Remembered, and the roles ride
	// untouched through effImmediateTrigger's capture-excluded instance
	// copy. No Ctx.Captured substitution here -- that stand-in belongs to
	// the count/damage readers, whose refs read Remembered. An inner ref
	// this grammar does not know stays unbound; fail closed.
	if inner, isChain := spawnerChain(ref); isChain {
		return controlReferentPlayers(g, sc, op, inner)
	}
	// NotedFor is a global player property (Forge's PlayerProperty.NotedFor):
	// the seat qualifies when its event-backed note set names the <label>.
	// Resolve it through the shared player-spec evaluator, so the note
	// grammar has one home and every consumer that reaches this arm (the
	// object filter, the Continuous statics' Affected$, the count and draw
	// readers) agrees by construction. It returns before the fixed-key switch
	// below because the label is dynamic and can never be a table key.
	if controlReferentNotedForLabel(ref) != "" {
		var players []state.PlayerID
		for p := range g.Players {
			if !g.Players[p].Lost && MatchesPlayerSpecCtx(g, ref, state.PlayerID(p), sc.You, PlayerSpecCtx{}) {
				players = append(players, state.PlayerID(p))
			}
		}
		if len(players) == 0 {
			return nil, false
		}
		return players, true
	}
	var targets []state.Target
	switch controlReferentPlayersCodes.Code(string(ref)) {
	case controlReferentPlayersTriggeredSourceSAController:
		// The controller of the CAUSING spell/ability's source: the role a
		// BecomesTarget/BecomesTargetOnce trigger captures in TriggerSource
		// (Leyline of Combustion's payout, Ashenmoor Liege's life loss, Black
		// Bolt's "destroy target nonland permanent that player controls"
		// offer). Unlike the Targeted* arms this is not resolution-only --
		// the role is bound at fire time and rides the trigger's stack
		// context into both the offer and the CR 608.2b recheck. It names a
		// SEAT (the referent says Controller), so it resolves directly to the
		// captured source's controller instead of the object tail below,
		// which would read the source's OWNER for the OwnedBy variant. No
		// role, or a source object that is gone, stays unbound -- an absent
		// binding must never admit the positive or the negated predicate.
		if sc.TriggerSource == 0 {
			return nil, false
		}
		o := g.Obj(sc.TriggerSource)
		if o == nil {
			return nil, false
		}
		return []state.PlayerID{o.Controller}, true
	case controlReferentPlayersTriggeredTarget:
		targets = []state.Target{sc.TriggerTarget}
	case controlReferentPlayersTriggeredDefendingPlayer:
		targets = []state.Target{sc.DefendingPlayer}
	case controlReferentPlayersTriggeredPlayer:
		targets = []state.Target{sc.TriggerPlayer}
	case controlReferentPlayersTriggeredActivator:
		// The player who cast the spell / activated the ability that fired
		// the trigger (Magebane Lizard's "ControlledBy TriggeredActivator").
		// An unbound role is unbound, never widened.
		targets = []state.Target{sc.TriggerActivator}
	case controlReferentPlayersTriggeredAttackingPlayer:
		targets = []state.Target{sc.AttackingPlayer}
	case controlReferentPlayersTriggeredCard:
		// "Controlled by the triggering card's controller": the card's
		// last-known controller when it left the battlefield (CR 603.10a).
		if op == "ControlledBy" && sc.TriggerCardController.IsPlayer {
			targets = []state.Target{sc.TriggerCardController}
			break
		}
		targets = []state.Target{{Obj: sc.TriggerCard}}
	case controlReferentPlayersCardController:
		// The triggering card's controller as it last existed on the
		// battlefield (CR 603.10a), else its current controller. Binds only
		// through the trigger's own card role; with no card context the
		// referent stays unbound and the predicate fails closed, never
		// widening to every player.
		if sc.TriggerCardController.IsPlayer {
			targets = []state.Target{sc.TriggerCardController}
			break
		}
		targets = []state.Target{{Obj: sc.TriggerCard}}
	case controlReferentPlayersTargeted:
		bound, ok := sc.TargetBinding()
		if !ok {
			return nil, false
		}
		targets = bound
		if sc.PlayerLinkTargets != nil && ref != "TargetedController" && ref != "TargetedOrController" {
			targets = sc.PlayerLinkTargets
		}
	case controlReferentPlayersParent:
		// Forge's getDefinedPlayers("ParentTarget") is the PLAYER targets of
		// the parent link, and "ParentTargetedController" the controllers of
		// the parent link's CARD targets (the tail below filters by name). It
		// reads the parent's chosen targets bound for a SubAbility$'s own
		// offer (Searing Blaze's creature link), else the resolving list; no
		// binding stays unbound.
		bound, ok := sc.TargetBinding()
		if !ok {
			return nil, false
		}
		targets = bound
	case controlReferentPlayersRemembered:
		// Resolution-only, like Targeted*: the players this resolution
		// remembers -- a RepeatEach loop's current subject. Forge's
		// getDefinedPlayers("Remembered") adds remembered PLAYERS only; a
		// remembered CARD contributes its controller only for the
		// RememberedController/RememberedOwner spellings (handled by their
		// own referents). Mapping a remembered card to its controller here
		// would widen `ControlledBy Remembered` to the previous iteration's
		// RememberChosen$ card's controller as well as the current subject
		// (Summon: Valefor, Chaos Defiler).
		//
		// The RememberedPlayers channel is the CONSULTATION-time half:
		// rules' block consultation (combat.BlockRestricted) binds a registered
		// restriction's captured players on a static that never resolves, so
		// without it a ValidBlocker$ Creature.RememberedPlayerCtrl clause
		// (The Motherlode, Excavator) would fail closed. Every
		// resolution-time caller leaves the field zero, so their read is
		// untouched, and the fail-closed shape (no binding at all =>
		// ok=false, even under '!') is unchanged.
		for _, p := range sc.RememberedPlayers {
			targets = append(targets, state.Target{IsPlayer: true, Player: p})
		}
		if !sc.Resolving {
			if len(targets) == 0 {
				return nil, false
			}
			break
		}
		for _, t := range sc.Remembered {
			if t.IsPlayer {
				targets = append(targets, t)
			}
		}
	case controlReferentPlayersPlayerIsRemembered:
		// The same remembered set the bare "Remembered" referent
		// reads, PLAYERS ONLY -- the full player-spec spelling names the
		// remembered player (a RepeatEach loop's subject), never a
		// remembered object's controller.
		if !sc.Resolving {
			return nil, false
		}
		for _, t := range sc.Remembered {
			if t.IsPlayer {
				targets = append(targets, t)
			}
		}
	case controlReferentPlayersRememberedController:
		// definedrem3: a remembered CARD contributes its controller (ControlledBy)
		// or owner (OwnedBy) -- the positive route Forge spells
		// `ControlledBy RememberedController`. Resolution-only, exactly like the
		// bare "Remembered" arm: the tail maps each remembered target by op,
		// keeping remembered PLAYERS as their own seats.
		if !sc.Resolving {
			return nil, false
		}
		targets = sc.Remembered
	case controlReferentPlayersNextOpponentToYourLeft:
		// Barroom Brawl's "target creature the opponent to your left
		// controls": the next living seat after You in turn order (Forge's
		// getNextPlayerAfter; this build has no teams, so the next seat is
		// also the next opponent). Unbound with no other living seat.
		alive := g.AliveFrom(sc.You)
		if len(alive) < 2 {
			return nil, false
		}
		targets = []state.Target{{Player: alive[1], IsPlayer: true}}
	case controlReferentPlayersChosenPlayer:
		// The resolution's own ChoosePlayer answer (Gluntch's
		// "ControlledBy ChosenPlayer"), the same current-resolution set the
		// Player.Chosen Defined selector reads.
		if !sc.Resolving {
			return nil, false
		}
		for _, t := range sc.Chosen {
			if t.IsPlayer {
				targets = append(targets, t)
			}
		}
	case controlReferentPlayersPlayerEnchantedBy:
		// EnchantedBy is source-relative (Forge PlayerProperty.EnchantedBy is
		// player.isEnchantedBy(the ability's source)), so bind the source the
		// same way the default arm below does; the Aura's own controller is
		// irrelevant, but a non-Aura source enchants nobody.
		pc := PlayerSpecCtx{Source: sc.Source, Layers: sc.Layers}
		for p := range g.Players {
			if !g.Players[p].Lost && MatchesPlayerSpecCtx(g, ref, state.PlayerID(p), sc.You, pc) {
				targets = append(targets, state.Target{IsPlayer: true, Player: state.PlayerID(p)})
			}
		}
	case controlReferentPlayersPlayerActive, controlReferentPlayersEnchantedControllerMonarch, controlReferentPlayersEnchantedControllerNotMonarch:
		// Player.Active and the EnchantedController player properties: a
		// seat read straight off the game and the reading source
		// (control_referent_global.go); an empty result is unbound.
		targets = globalControlReferent(g, sc, ref)
	case controlReferentPlayersOpponentNonActive:
		// Opponent.NonActive: the bare Opponent base plus the NonActive
		// qualifier, Forge's PlayerProperty grammar without the Player.
		// prefix (its CardProperty `OwnedBy` accepts a whole PlayerProperty),
		// resolved by the same evaluator arm as Player.<qualifier> below.
		// The spelling the scripts carry is Opponent.!Active (Tataru Taru's
		// ValidCard$, folded by engine/cards/parse.go's canonicalNonActive),
		// and the drawn card's owner is the drawing player (CR 108.4a).
		targets = playerSpecControlTargets(g, sc, ref)
	default:
		// Every other Player.<qualifier> is the shared player-spec grammar
		// applied to the owner/controller. Resolve it exactly like the
		// Player.EnchantedBy arm above, binding the source and resolution
		// memory the qualifier reads; an empty result is unbound (no match,
		// never a guess), and an unknown qualifier was already rejected by
		// controlReferent.
		if !strings.HasPrefix(ref, "Player.") || !controlReferentPlayerSpecKnown(ref) {
			return nil, false
		}
		targets = playerSpecControlTargets(g, sc, ref)
	}

	players := make([]state.PlayerID, 0, len(targets))
	for _, t := range targets {
		if t.IsPlayer {
			// TargetedController means the controller of an object target; a
			// player target is instead Targeted/TargetedPlayer (or the explicit
			// TargetedOrController union).
			if ref == "TargetedController" || ref == "ParentTargetedController" {
				continue
			}
			if int(t.Player) >= len(g.Players) {
				return nil, false
			}
			players = append(players, t.Player)
			continue
		}
		if t.Obj == 0 {
			return nil, false
		}
		obj := g.Obj(t.Obj)
		if obj == nil {
			return nil, false
		}
		// Targeted and TargetedPlayer name a player target, not an object's
		// controller. TargetedOrController explicitly admits both forms.
		if ref == "Targeted" || ref == "TargetedPlayer" || ref == "ThisTargetedPlayer" || ref == "ParentTarget" {
			continue
		}
		// TargetedController and TargetedOrController resolve the target's
		// controller to a PLAYER before ControlledBy/OwnedBy compares its
		// candidate. In particular, OwnedBy TargetedController means "owned
		// by that controller", not "owned by the targeted permanent's owner".
		if ref == "TargetedController" || ref == "TargetedOrController" || ref == "ParentTargetedController" {
			players = append(players, obj.Controller)
		} else if op == "OwnedBy" {
			players = append(players, obj.Owner)
		} else {
			players = append(players, obj.Controller)
		}
	}
	if len(players) == 0 {
		return nil, false
	}
	return players, true
}

// playerSpecControlTargets resolves a shared-grammar player-spec control
// referent (the Player.<qualifier> default arm and Opponent.NonActive):
// every seat MatchesPlayerSpecCtx admits is a candidate owner/controller,
// with the source and the resolution memory the qualifiers read bound; an
// empty result is unbound, never a guess.
func playerSpecControlTargets(g *state.Game, sc SpecContext, ref string) []state.Target {
	pc := PlayerSpecCtx{
		Source:          sc.Source,
		Remembered:      sc.Remembered,
		RememberedBound: len(sc.Remembered) > 0,
		Layers:          sc.Layers,
	}
	var targets []state.Target
	for p := range g.Players {
		if !g.Players[p].Lost && MatchesPlayerSpecCtx(g, ref, state.PlayerID(p), sc.You, pc) {
			targets = append(targets, state.Target{IsPlayer: true, Player: state.PlayerID(p)})
		}
	}
	return targets
}

// matchControlReferent returns unresolved as ok=false, including beneath '!':
// absence of a binding must never turn into a match by negation.
func matchControlReferent(g *state.Game, o *state.Object, sc SpecContext, op, ref string) (bool, bool) {
	players, ok := controlReferentPlayers(g, sc, op, ref)
	if !ok {
		return false, false
	}
	for _, p := range players {
		if (op == "OwnedBy" && o.Owner == p) || (op == "ControlledBy" && o.Controller == p) {
			return true, true
		}
	}
	return false, true
}

// matchTargetedPlayerCtrl and matchTargetedPlayerOwn are resolution-only
// one-token forms. They bind only direct PLAYER targets (not object
// controllers) and compare the corresponding candidate field.
func matchTargetedPlayerCtrl(g *state.Game, o *state.Object, sc SpecContext) (bool, bool) {
	return matchTargetedPlayerField(g, o, sc, "ControlledBy", func(o *state.Object) state.PlayerID { return o.Controller })
}

func matchTargetedPlayerOwn(g *state.Game, o *state.Object, sc SpecContext) (bool, bool) {
	return matchTargetedPlayerField(g, o, sc, "OwnedBy", func(o *state.Object) state.PlayerID { return o.Owner })
}

func matchTargetedPlayerField(g *state.Game, o *state.Object, sc SpecContext, op string, field func(*state.Object) state.PlayerID) (bool, bool) {
	players, ok := controlReferentPlayers(g, sc, op, "TargetedPlayer")
	if !ok {
		return false, false
	}
	for _, p := range players {
		if field(o) == p {
			return true, true
		}
	}
	return false, true
}

// MatchSpec evaluates a resolution-time filter with the chain's layer-3
// rename table bound: MatchesSpecFrom's grammar (You/Source only, no
// numeric-RHS resolver) PLUS Ctx.Layers.EffectiveNames, so a resolving effect's
// filter agrees with rules' layer walk. Prefer this over a bare
// MatchesSpecFrom inside an effect body -- the bare form carries no renames
// and reads the printed face.
func (c *Ctx) MatchSpec(g *state.Game, spec string, id state.ObjID, you state.PlayerID) bool {
	return MatchesSpecCtx(g, spec, id, c.TableSpecContext(you))
}

// resolveNumericRHS is the numeric-RHS resolver the gate in (*Ctx).SpecContext
// installs on the SpecContext it builds: priority order is a published roll
// name, then "X" per the
// two-shape SVar:X reading, then any other name through the SVar table. A
// name with no resolvable source returns ok=false -- the recognised-shape-
// never-matches contract -- and the resolvingRHS guard fails closed the
// re-entrant SVar-counts-a-spec-with-the-same-RHS case.
func (c *Ctx) resolveNumericRHS(name string) (int32, bool) {
	if v, ok := runtimePublished(c, name); ok {
		return v, true
	}
	if c.resolvingRHS {
		return 0, false
	}
	if name == "X" {
		if c.Host != nil {
			if body := strings.TrimSpace(c.SVars["X"]); body != "" && !strings.EqualFold(body, "Count$xPaid") {
				c.resolvingRHS = true
				n, ok := EvalCountOK(c.Host, c, body)
				c.resolvingRHS = false
				if !ok {
					return 0, false
				}
				return n, true
			}
		}
		// No SVar:X, a Count$xPaid body, or a roll-only context without a
		// Host: the variable IS the paid X (0 when unpaid).
		return c.X, true
	}
	if c.Host == nil {
		return 0, false
	}
	body := strings.TrimSpace(c.SVars[name])
	if body == "" {
		return 0, false
	}
	c.resolvingRHS = true
	n, ok := EvalCountOK(c.Host, c, body)
	c.resolvingRHS = false
	if !ok {
		return 0, false
	}
	return n, true
}

type controlReferentCode uint16

const (
	controlReferentTriggeredTarget controlReferentCode = iota + 1
	// controlReferentOpponentNonActive: the bare-base player-property
	// spelling Opponent.NonActive (Forge writes Opponent.!Active, folded
	// by the cards parse) -- the Opponent base plus the NonActive
	// qualifier, the grammar of MatchesPlayerSpec reached without the
	// Player. prefix (Tataru Taru's Card.OwnedBy Opponent.NonActive on a
	// drawn card, whose owner is the drawing player, CR 108.4a).
	controlReferentOpponentNonActive
)

var controlReferentCodes = state.NewStrCodes(
	state.StrEntry[controlReferentCode]{Key: "TriggeredTarget", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Player.TriggeredTarget", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredDefendingPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredCard", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredActivator", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredAttackingPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredCardController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Targeted", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TargetedPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "ThisTargetedPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TargetedController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TargetedOrController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "ParentTarget", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "ParentTargetedController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Remembered", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "RememberedPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Player.IsRemembered", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "ChosenPlayer", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Player.Chosen", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Player.EnchantedBy", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "RememberedController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "RememberedOwner", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "CardController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "TriggeredSourceSAController", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "NextOpponentToYourLeft", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "NextPlayerToYourLeft", Val: controlReferentTriggeredTarget},
	state.StrEntry[controlReferentCode]{Key: "Opponent.NonActive", Val: controlReferentOpponentNonActive},
)

type controlReferentPlayersCode uint16

const (
	controlReferentPlayersTriggeredSourceSAController controlReferentPlayersCode = iota + 1
	controlReferentPlayersTriggeredTarget
	controlReferentPlayersTriggeredDefendingPlayer
	controlReferentPlayersTriggeredPlayer
	controlReferentPlayersTriggeredCard
	controlReferentPlayersCardController
	controlReferentPlayersTargeted
	controlReferentPlayersRemembered
	controlReferentPlayersPlayerIsRemembered
	controlReferentPlayersRememberedController
	controlReferentPlayersNextOpponentToYourLeft
	controlReferentPlayersChosenPlayer
	controlReferentPlayersPlayerEnchantedBy
	controlReferentPlayersPlayerActive
	controlReferentPlayersTriggeredActivator
	controlReferentPlayersTriggeredAttackingPlayer
	controlReferentPlayersParent
	controlReferentPlayersEnchantedControllerMonarch
	controlReferentPlayersEnchantedControllerNotMonarch
	controlReferentPlayersOpponentNonActive
)

var controlReferentPlayersCodes = state.NewStrCodes(
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredSourceSAController", Val: controlReferentPlayersTriggeredSourceSAController},
	state.StrEntry[controlReferentPlayersCode]{Key: "EnchantedController.isMonarch", Val: controlReferentPlayersEnchantedControllerMonarch},
	state.StrEntry[controlReferentPlayersCode]{Key: "EnchantedController.!isMonarch", Val: controlReferentPlayersEnchantedControllerNotMonarch},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredTarget", Val: controlReferentPlayersTriggeredTarget},
	state.StrEntry[controlReferentPlayersCode]{Key: "Player.TriggeredTarget", Val: controlReferentPlayersTriggeredTarget},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredDefendingPlayer", Val: controlReferentPlayersTriggeredDefendingPlayer},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredPlayer", Val: controlReferentPlayersTriggeredPlayer},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredCard", Val: controlReferentPlayersTriggeredCard},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredActivator", Val: controlReferentPlayersTriggeredActivator},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredAttackingPlayer", Val: controlReferentPlayersTriggeredAttackingPlayer},
	state.StrEntry[controlReferentPlayersCode]{Key: "TriggeredCardController", Val: controlReferentPlayersCardController},
	state.StrEntry[controlReferentPlayersCode]{Key: "CardController", Val: controlReferentPlayersCardController},
	state.StrEntry[controlReferentPlayersCode]{Key: "Targeted", Val: controlReferentPlayersTargeted},
	state.StrEntry[controlReferentPlayersCode]{Key: "TargetedPlayer", Val: controlReferentPlayersTargeted},
	state.StrEntry[controlReferentPlayersCode]{Key: "ThisTargetedPlayer", Val: controlReferentPlayersTargeted},
	state.StrEntry[controlReferentPlayersCode]{Key: "TargetedController", Val: controlReferentPlayersTargeted},
	state.StrEntry[controlReferentPlayersCode]{Key: "TargetedOrController", Val: controlReferentPlayersTargeted},
	state.StrEntry[controlReferentPlayersCode]{Key: "ParentTarget", Val: controlReferentPlayersParent},
	state.StrEntry[controlReferentPlayersCode]{Key: "ParentTargetedController", Val: controlReferentPlayersParent},
	state.StrEntry[controlReferentPlayersCode]{Key: "Remembered", Val: controlReferentPlayersRemembered},
	state.StrEntry[controlReferentPlayersCode]{Key: "RememberedPlayer", Val: controlReferentPlayersRemembered},
	state.StrEntry[controlReferentPlayersCode]{Key: "Player.IsRemembered", Val: controlReferentPlayersPlayerIsRemembered},
	state.StrEntry[controlReferentPlayersCode]{Key: "RememberedController", Val: controlReferentPlayersRememberedController},
	state.StrEntry[controlReferentPlayersCode]{Key: "RememberedOwner", Val: controlReferentPlayersRememberedController},
	state.StrEntry[controlReferentPlayersCode]{Key: "NextOpponentToYourLeft", Val: controlReferentPlayersNextOpponentToYourLeft},
	state.StrEntry[controlReferentPlayersCode]{Key: "NextPlayerToYourLeft", Val: controlReferentPlayersNextOpponentToYourLeft},
	state.StrEntry[controlReferentPlayersCode]{Key: "ChosenPlayer", Val: controlReferentPlayersChosenPlayer},
	state.StrEntry[controlReferentPlayersCode]{Key: "Player.Chosen", Val: controlReferentPlayersChosenPlayer},
	state.StrEntry[controlReferentPlayersCode]{Key: "Player.EnchantedBy", Val: controlReferentPlayersPlayerEnchantedBy},
	state.StrEntry[controlReferentPlayersCode]{Key: "Player.Active", Val: controlReferentPlayersPlayerActive},
	state.StrEntry[controlReferentPlayersCode]{Key: "ActivePlayer", Val: controlReferentPlayersPlayerActive},
	state.StrEntry[controlReferentPlayersCode]{Key: "Opponent.NonActive", Val: controlReferentPlayersOpponentNonActive},
)

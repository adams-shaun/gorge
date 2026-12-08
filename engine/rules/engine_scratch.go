package rules

import (
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/rules/chars"
	"github.com/adams-shaun/gorge/engine/rules/pay"
	"github.com/adams-shaun/gorge/engine/state"
)

// engineScratch groups the Engine's per-walk and per-emit scratch state
// that a clone deliberately leaves zero. It is embedded by value in Engine
// (engine/rules/engine_struct.go), so every field keeps its documented contract
// comment and every existing e.<field> access keeps compiling unchanged
// through Go's field promotion. Clone's per-field copy classes
// (engine/rules/clone.go) are unchanged by the move.
type engineScratch struct {
	// charsWalk is the engine/rules/chars layer walk's per-call state (chars.Scratch):
	// Derived's scratch keyword and type buffers (KW/Types, rewritten in place
	// so repeated derived-characteristic reads do not allocate), their re-entry
	// guard (Depth: a nested Derived mid-build owns private buffers instead of
	// clobbering the outer build's), the in-progress layer-7 snapshots exposed
	// to effects-side Count$Valid scans (PTFrames), and the finished layer-5
	// colour stash for the object mid-build (ColorsSet/ColorsID/Colors: Colors
	// serves it to a layer-7 pump expression that counts the object's own
	// colours, instead of re-entering Derived and recursing forever). All pure
	// per-call scratch, rebuilt every call, carrying no cross-call state beyond
	// capacity; Clone() copies none of it (see clone.go), so a cloned engine
	// grows its own -- never aliasing the original's mutable scratch.
	charsWalk chars.Scratch `clone:"reset"`
	// charsScratch is the record Engine.Chars answers with outside a Derived
	// memo scope (host_read.go): one Derived build copied here so the query
	// can hand out a pointer. Pure per-call scratch; Clone copies none.
	charsScratch Derived `clone:"reset"`
	// combatStatics is combatBoard.Statics' per-mode conversion buffer
	// (engine/rules/combat_board.go): activeStatics(mode) re-viewed as combat.Static
	// values for the engine/rules/combat predicates. Pure per-call scratch, rewritten
	// in full on every call; Clone copies none.
	combatStatics []combatStaticsBuf `clone:"reset"`

	// derivedMemo / derivedMemoDepth / derivedMemoGen are Derived's per-object
	// memo for ONE legal-actions walk (engine/rules/derivedmemo.go): derivedMemoDepth
	// is the scope counter legalActionsPriced raises, derivedMemoGen is bumped
	// on every outermost scope entry so no entry outlives the walk that built
	// it, and derivedMemo (keyed by ObjID) owns each cached result's slices.
	// Pure per-walk scratch: Clone copies none of it (a clone starts with an
	// empty memo and generation 0, which no entry ever matches).
	derivedMemo      derivedMemoTable `clone:"reset,pool=memo,release=.release"`
	derivedMemoStack derivedMemoTable `clone:"reset,pool=memoStack,release=.release"`
	derivedMemoDepth int              `clone:"reset"`
	// planFace is the face an alternate-face potential plan casts as, read
	// by planComposedCost's descriptor (potential_plan.go); nil otherwise.
	planFace *cards.Face `clone:"reset"`
	// planSpecial is the CR 116.2 special action a potential plan pays for
	// (plot, foretell, suspend, ...), read by planComposedCostFor's
	// descriptor so a spell-cast restriction cannot refuse its mana; none
	// otherwise.
	planSpecial pay.Special `clone:"reset"`
	// planPrototype marks a potential plan for a prototyped cast (CR 718.3a),
	// read by planComposedCostFor's descriptor so a RestrictValid$ spell read
	// uses the K:Prototype inset colour and mana value.
	planPrototype bool `clone:"reset"`
	// planBestowed marks a potential plan for a bestowed cast (CR 702.103b),
	// read by planComposedCostFor's descriptor so a RestrictValid$ spell read
	// sees an Aura spell: creature-spell-only mana (Abundant Countryside's
	// any colour) is no unit of the plan, as the payment reads it.
	planBestowed bool `clone:"reset"`
	// prototypeRead is the scoped AsFace(pay.PrototypeRead) read's flag: a
	// RestrictValid$ spell read then sees the cast's K:Prototype inset
	// characteristics (CR 718.3a/718.3b). Pure per-call read state.
	prototypeRead bool `clone:"reset"`
	// planKeepSources makes a potential cast's plan refuse a step that
	// sacrifices or returns its source (potentialWitnessKeeping).
	planKeepSources bool `clone:"reset"`
	// pricingFused marks the fused-cast offer's pricing (pricingFusedRead):
	// a split card in hand read as the spell it would be is then both halves
	// (CR 702.102b), where every other cast is the one half (CR 709.3a).
	pricingFused bool `clone:"reset"`
	// planXCap bounds a potential cast's composed X search from above
	// (potential_plan.go's smaller-X witness); planXCapOn says it applies,
	// and is cleared on entry so a nested plan composes uncapped.
	// planLastX is the X the last potentialModeCastPlan witness paid, read
	// by the smaller-X witness search after its producing call.
	planXCap   int32 `clone:"reset"`
	planXCapOn bool  `clone:"reset"`
	// planXSharedWalk says the capped {X} plan's cast was listed by the
	// builder's shared candidate walk, so its offer gate
	// (potentialWitnessOffers, one more walk) is skipped; cleared on entry.
	planXSharedWalk bool  `clone:"reset"`
	planLastX       int32 `clone:"reset"`
	// planIgnoreCredit makes a potential cast's plan price the printed cost
	// where a convoke-like credit would decline it (targetPaidNeedsPlannedPayment).
	planIgnoreCredit bool `clone:"reset"`
	// planConsumptionOnly marks the one planner query whose answer is read
	// only for whether a payable plan consumes something
	// (targetPaidNeedsPlannedPayment): a plan that consumes nothing is
	// declined by the reader itself, so its witness need not be confirmed by
	// the offer walk (planWitnessOffersNeeded) and the walk is skipped.
	planConsumptionOnly bool `clone:"reset"`
	// planCoverBoundOn marks the arm's one consumption-only query whose plan
	// cover bound (planCoverInsufficient) is cached in planCoverBound for
	// the player and pool in planCoverBoundP and planCoverPool, valid while
	// the event log head is planCoverLogLen: every state change is an
	// appended event, so an unchanged log length is the query's unchanging
	// board and pool. Clone copies none of it, and the flag lives only for
	// the query's own duration (targetPaidNeedsPlannedPayment).
	planCoverBoundOn bool           `clone:"reset"`
	planCoverLogLen  int            `clone:"reset"`
	planCoverBoundP  state.PlayerID `clone:"reset"`
	planCoverPool    state.Mana     `clone:"reset"`
	planCoverBound   state.Mana     `clone:"reset"`
	// planCoverConsumable is the same pass's answer to whether some census
	// alternative consumes its source (sacrifices or returns it): the plan's
	// search draws its steps only from the census's alternatives, so with no
	// consumable alternative the arm's verdict is false without the search
	// (planCoverBoundOf).
	planCoverConsumable bool   `clone:"reset"`
	derivedMemoGen      uint64 `clone:"reset"`
	// typesMemo is the derived-types memo (engine/rules/types_memo.go): each
	// object's layer-4 answer under the Derived memo's cross-walk key, served
	// to derivedTypesOf and every top-level Derived build. typesMemoLocal*
	// memoize, per active() build, whether every live layer-4 effect is local.
	// Pure derived scratch: Clone copies none of it.
	typesMemo         typesMemoTable `clone:"reset,pool=typesMemo,release=.release"`
	typesMemoLocalSeq uint64         `clone:"reset"`
	typesMemoLocal    bool           `clone:"reset"`
	typesMemoAny      bool           `clone:"reset"`
	typesMemoLocalOK  bool           `clone:"reset"`
	// targetHintsSeq is d.Seq+1 of the pending decision EnsureTargetHints last
	// filled (engine/rules/target_hints.go); a clone starts unbuilt.
	targetHintsSeq uint64 `clone:"reset"`
	// derivedMemoTail / derivedMemoAlias* carry the priority walk's memo
	// across the decision boundary into a BeginDerivedReads scope
	// (engine/rules/derivedmemo.go). Validated on every use; Clone copies none.
	derivedMemoTail      derivedMemoTail `clone:"reset"`
	derivedMemoAliasFrom int             `clone:"reset"`
	derivedMemoAliasTo   int             `clone:"reset"`
	// manaConvCache is a walk-scoped cache keyed like the Derived memo
	// (engine/rules/walkcache.go). Pure per-walk scratch: Clone copies none of it.
	boardStaticsCache  boardStaticsCache    `clone:"reset"`
	activeStaticsCache []activeStaticsEntry `clone:"reset"`
	// manaReachingCost memoises anyManaReachingCostStatic's answer for a
	// state change: valid while the log, the kernel's restore epoch, the
	// event-log head, the continuous version and the object-arena size all
	// match the ones it was built under (prio_memo's key), so it still helps
	// the mana window's per-ability price, which runs outside a derived walk.
	// Pure scratch: Clone copies none of it.
	manaReachingCost    bool        `clone:"reset"`
	manaReachingValid   bool        `clone:"reset"`
	manaReachingLog     *events.Log `clone:"reset"`
	manaReachingTape    uint32      `clone:"reset"`
	manaReachingLogLen  int         `clone:"reset"`
	manaReachingVersion int         `clone:"reset"`
	manaReachingObjs    int         `clone:"reset"`
	// activeStaticsScan records the lists the last fused activeStatics scan
	// walked (static_scan_reuse.go). Pure scratch: Clone copies none.
	activeStaticsScan staticScanRec `clone:"reset"`
	// actIndex is the incremental activation-count folds
	// (activation_count_index.go): pure folds of the log prefix, so a clone
	// (whose log forks this one) carries them into Spare storage it then
	// owns (clone.go), and a restore keeps S0's (tapeRebindOwner).
	actIndex activationIndex `clone:"deep"`
	// boardScanBuf is the printed board scan's gathered zone lists
	// (static_scan_reuse.go: gatherBoardScan). Pure scratch.
	boardScanBuf              []boardScanList `clone:"reset"`
	mayPlaysCache             []mayPlaysEntry `clone:"reset"`
	paymentPlanQueryKeptStamp potentialStamp  `clone:"reset"`
	// zoneEntry is the incremental zone-entry index paymentSourceZoneSeq
	// reads (payment_zone_entry.go), validated against the log on every
	// read. Pure scratch over the log: Clone copies none of it.
	zoneEntry zoneEntryIndex `clone:"reset"`
	// potentialWalk is one posed priority decision's PotentialMana and the
	// legal-offer walk priced against it, shared by the offer builder, the
	// PotentialActions projection and PotentialPaymentPlans
	// (potential_walk_cache.go). potentialAskSerial (bumped by every ask and
	// every Submit) keys it to the decision; potentialWalkDepth bypasses it
	// inside its own computation; potentialFullDemand records that a
	// full-walk reader asked on this engine. Pure scratch: the generated
	// clone copies none, but cloneWith then carries an entry that is exact
	// for the state being cloned, re-stamped (adoptPotentialWalk).
	potentialWalk       potentialWalkCache `clone:"reset"`
	potentialAskSerial  uint64             `clone:"reset"`
	potentialWalkDepth  int                `clone:"reset"`
	potentialFullDemand bool               `clone:"reset"`
	// crossWalkRetires counts retireCrossWalkMemo calls (derivedmemo.go), so
	// activeBuildSeq minus it counts active()'s real rebuilds. Clone copies
	// none (a clone's activeBuildSeq restarts too).
	crossWalkRetires uint64 `clone:"reset"`
	// priorityWalk is the posed priority decision's own offer walk, which
	// the potential readers use while PotentialMana adds nothing to the pool
	// (potential_walk_cache.go). Clone copies none.
	priorityWalk priorityWalkTail `clone:"reset"`
	// walkRec is the priority walk's pool-independent block record and
	// walkReuse the record armed for the next potential walk
	// (walk_block_reuse.go). Clone copies none.
	walkRec   walkBlockRec  `clone:"reset"`
	walkReuse *walkBlockRec `clone:"reset"`
	// manaCarry caches per own-battlefield object mana-ability membership
	// across a seat's priority walks (engine/rules/mana_member_carry.go). Clone
	// copies none: a clone starts cold.
	manaCarry manaMemberCarry `clone:"reset"`
	// potentialManaRec is the record armed for the next PotentialMana's
	// membership walk (walk_block_reuse.go potentialMembers). Clone copies
	// none.
	potentialManaRec *walkBlockRec `clone:"reset"`
	// potentialRestricted records that the last PotentialMana bound counted a
	// mana ability with a RestrictValid$, so a payment priced against it must
	// rebuild the bound for itself (potentialPoolFor). Clone copies none.
	potentialRestricted bool `clone:"reset"`
	// potentialWitness is set while potentialWitnessOffers walks a planner's
	// witness: the hypothetical pool is then exactly what the plan floats, and
	// potentialPoolFor must not rebuild it from the board's whole over-bound.
	// Clone copies none.
	potentialWitness bool `clone:"reset"`
	// walkBlocksServed counts the blocks a potential walk served from the
	// record (a test-visible diagnostic, like legalActionWalks).
	walkBlocksServed uint64 `clone:"reset"`
	// walkMembersServed counts PotentialMana membership lists served from
	// the record (the same kind of diagnostic).
	walkMembersServed uint64 `clone:"reset"`
	// graveCandBuf is the offer walk's graveyard-candidate scratch
	// (legal_walk_grave_skip.go), taken for the section. Not cloned.
	graveCandBuf []state.ObjID `clone:"reset"`

	// costComposeStamp and costCompose memoise costModifiersCompose0's answer
	// per state (cost_compose_memo.go): a pure-read pricing of the payment-
	// plan memo family's at-rest contexts is served from the table while the
	// stamp (the engine's log with its trailing ask markers stripped, the
	// continuous version, the arena length, the restore epoch and the build
	// count less the cross-walk retires) is unchanged, and the table is
	// cleared when it moves. Pure scratch: Clone copies none of it.
	costComposeStamp costComposeStamp `clone:"reset"`
	costCompose      costComposeMemo  `clone:"reset"`
	// costComposeServed counts the compositions served from the memo (the
	// walk-side counters' diagnostic role). Pure scratch.
	costComposeServed uint64 `clone:"reset"`
	// costComposeVerifying re-enters the real body under verify mode's
	// recompute without re-verifying its nested composes. Pure scratch.
	costComposeVerifying bool `clone:"reset"`
	// costComposeSuspend stands the memo down for a caller whose statics view
	// the stamp cannot see (offerNamedMods' per-n SVar binding). Pure scratch.
	costComposeSuspend int `clone:"reset"`
	// costComposePlan is the potential walk's per-call compose plan
	// (cost_compose_plan.go): potentialCostModsUsing records the
	// target-independent head's per-static verdicts during its first compose
	// that reaches the chain, and the later candidate assignments of the same
	// call run the target-dependent tail alone. Bound to one call's question,
	// set and restored within it; pure scratch, Clone copies none of it.
	costComposePlan *costComposePlan `clone:"reset"`

	// secretVoteBallots is emission-scoped scratch, visible only while the
	// public, ballot-free completion Note is scanned for Vote triggers.
	// It is never stored on Game or in the event log.
	secretVoteBallots []effects.VoteBallot `clone:"reset"`
	// triggerBefore is the immutable pre-departure board for an SBA death
	// batch. Scoped to its emission/resumption, never carried as live state.
	triggerBefore *triggerSnapshot `clone:"reset"`
	// lkiTypes is the layer-4 type list a permanent had the moment before it
	// left the battlefield, or a card before it left a graveyard, held for the
	// one emission whose triggers look back at it (CR 603.10a). The live type
	// table no longer carries a departed object's animation, so a
	// leaves-the-battlefield or leaves-the-graveyard match on the live board
	// reads this instead.
	lkiTypes lkiTypeList `clone:"reset"`
	// lookBackWalk is set while checkTriggers walks a departure's triggers on
	// the pre-departure board.
	lookBackWalk bool `clone:"reset"`
	// windowDepartures is every battlefield departure that left while the
	// trigger window was open, in departure order:
	// BatchDepartures adds its whole ex-ante member list (so a member's own
	// trigger already sees its fellows before their moves emit) and emit adds
	// each member again as it actually folds (noteWindowDeparture). Every way
	// a window ends retires the list: setTriggerBefore(nil), which
	// closeTriggerWindow and every direct restore of triggerBefore (the
	// legend-rule answer, a parked replacement answer) go through.
	windowDepartures []state.ObjID `clone:"reset"`
	// windowDeparted is the look-back OBSERVER's copy of the live window's
	// list (checkTriggersNow) and the only reader of it: a trigger whose
	// SOURCE is one of these is a CR 603.10a look-back trigger and judges its
	// CR 603.4 intervening-if on the pre-departure board; any other trigger
	// reads the condition when the event occurs, after the objects left, so
	// its present count skips them (Lifeline: the dying creature is not the
	// "another creature" of its own death's condition; Forge and XMage both
	// read the post-departure board). The live engine's value is always nil:
	// its board already moved the objects, so it never skips.
	windowDeparted []state.ObjID `clone:"reset"`
	// pushZoneWalk narrows the trigger walks of a spell's up-front PutOnStack
	// (pushZoneOnly, at the push) or its deferred re-walk (pushZoneDone, after
	// payment) to the zone-change modes or to the rest (cast_push_zone.go).
	pushZoneWalk uint8 `clone:"reset"`
	// snapPool recycles the object arenas of trigger-window snapshots no
	// record retained (trigger_snapshot_pool.go). Owned by exactly one
	// engine (snapshotPool.owner): a by-value Engine copy (entryPreview's
	// preview) carries the pointer but never uses it, and Clone leaves it
	// nil for the clone to build its own.
	snapPool *snapshotPool `clone:"reset"`
	// lookBack is checkTriggers' reusable look-back observer Engine: the
	// observer lives for one checkTriggers call and never emits, so one
	// struct serves every call, rebuilt from zero each time (a fresh
	// observer's exact state, minus the allocation). lookBackOwner is the
	// engine that allocated it, so a by-value Engine copy never reuses the
	// original's; lookBackBusy guards against a nested use.
	lookBack *Engine `clone:"reset"`
	// decArena backs posed priority decisions for an engine whose decisions
	// all die with it (SetDecisionArena, decision_arena.go); nil or off
	// everywhere else.
	decArena *decisionArena `clone:"reset"`
	// arenaHeapAsks counts the priority decisions e posed on the heap
	// because it had no arena yet (activeArena's lazy-creation deferral,
	// decision_arena.go); a clone starts it at zero.
	arenaHeapAsks uint16  `clone:"reset"`
	lookBackOwner *Engine `clone:"reset"`
	lookBackBusy  bool    `clone:"reset"`
	// preview is entryPreview's reusable preview Engine struct, owned and
	// guarded exactly like lookBack (previewOwner, previewBusy): a preview
	// lives for one entry's plan and is zeroed when released
	// (releaseEntryPreview).
	preview      *Engine `clone:"reset"`
	previewOwner *Engine `clone:"reset"`
	previewBusy  bool    `clone:"reset"`
	// A shallow read-only observer of a recurring Effect trigger overrides
	// controllerOf for its creating source. The Effect's controller is the
	// registration's owner, even when its source card belongs to another seat.
	// Only the observer sets this; live Engine and Game state are unchanged.
	effectMatchSource     state.ObjID    `clone:"reset"`
	effectMatchController state.PlayerID `clone:"reset"`
	effectMatchRemembered []state.Target `clone:"reset"`
	effectMatchOverride   bool           `clone:"reset"`
	// lifeLossBatch holds the events in one simultaneous life-loss operation.
	// It is scoped to one synchronous effect/combat pass, so it is always nil
	// at an intent boundary and does not need log encoding or Clone state.
	lifeLossBatch          []events.Event `clone:"reset"`
	lifeLossBatchDepth     int            `clone:"reset"`
	finishingLifeLossBatch bool           `clone:"reset"`

	// foreachBuf is forEachObject's (trigger_match.go) scratch snapshot
	// buffer. forEachObject copies each zone into it before walking it -- fn
	// may move objects between zones (a trigger match putting something on
	// the stack), so iterating the live, mutating zone slice would be a bug.
	// append(buf[:0], zone...) grows it in place, so it settles at the size
	// of the largest zone seen and then stops allocating -- a fresh zone
	// copy per zone per event used to be forEachObject's 11.51 GB allocation
	// footprint, the single largest allocator in this package.
	// Owned by this Engine alone: Clone leaves both fields zero, so a clone
	// and the original share no snapshot mid-walk (the clone just lets it
	// grow again). foreachDepth guards re-entry (see forEachObject): zero
	// outside a walk, one inside the depth-0 walk, higher inside a
	// re-entrant nested walk.
	foreachBuf   []state.ObjID `clone:"reset"`
	foreachDepth int           `clone:"reset"`

	// trigVerifyBuf is verifyTrigHotMergeRefs' scratch (trigger_hotmerge.go,
	// rules test binary only): the merge verify calls trigHotMergeRefs and
	// trigHotMergeScan, both of which append into the buffer they are handed.
	// Handing them nil allocated a fresh array on every verify call, which
	// broke TestPhaseDiagnosticScanDoesNotReparse's zero-alloc contract. Clone
	// leaves it nil, like foreachBuf.
	trigVerifyBuf  []state.ObjID `clone:"reset"`
	trigVerifyBuf2 []state.ObjID `clone:"reset"`

	// trigZeroNoopEp/Objs/Ver key checkFaceTriggers' zero-interest no-op
	// memo: the log length, arena size and registry version after the last
	// zero-interest walk that visited no object (0: none). Clone leaves it
	// zero.
	trigZeroNoopEp   int `clone:"reset"`
	trigZeroNoopObjs int `clone:"reset"`
	trigZeroNoopVer  int `clone:"reset"`
	// atkOffers is attackOffers' last list and atkOffersEp/Ver/Objs/Active
	// its key (log length -- 0: none --, registry version, arena size,
	// active player); reused across a layer-inert run. Clone leaves it zero.
	atkOffers       []attackOffer  `clone:"share,if=cloneCarriesAtkOffers"`
	atkOffersEp     int            `clone:"deep,if=cloneCarriesAtkOffers"`
	atkOffersVer    int            `clone:"deep,if=cloneCarriesAtkOffers,rekey=now"`
	atkOffersObjs   int            `clone:"deep,if=cloneCarriesAtkOffers"`
	atkOffersActive state.PlayerID `clone:"deep,if=cloneCarriesAtkOffers"`

	// trigZeroNoopKinds is the set of event kinds the memo holds: the walk
	// is narrowed per kind (trigger_kinds.go), so an empty walk for one
	// zero-interest kind says nothing about another.
	trigZeroNoopKinds trigKinds `clone:"reset"`

	// legalOptBuf is legalActionsPriced's scratch option list. The walk
	// appends into it (so the doubling growth that used to reallocate the
	// list several times per walk settles at the largest walk seen) and
	// returns an exactly-sized COPY: the returned slice is owned by the
	// caller -- it becomes a pending Decision's Options, which seats, views,
	// traces and search forks retain -- so the scratch never escapes. The
	// walk takes the buffer (leaving nil) for its duration, so a re-entrant
	// walk allocates its own rather than clobbering the outer one. Owned by
	// this Engine alone: Clone leaves it nil, like foreachBuf.
	legalOptBuf []decision.Option `clone:"reset,pool=legalOpts"`
	// targetCensusBuf is candidatesCountForLimit's scratch list (taken for
	// the call; Clone leaves it nil).
	targetCensusBuf []targetCandidate `clone:"reset"`
	// legalScratch is the offer walk's incremental log-derived indexes and
	// their watermarks (legal_walk_scratch.go). Clone carries it
	// (cloneLegalWalkScratch): copy-on-write, so nothing is shared mutably.
	legalScratch legalWalkScratch `clone:"share,copy=cloneLegalWalkScratch"`
	// legalActionWalks counts every legalActionsPriced call (test-visible
	// only; unexported, bumped unconditionally, no event and no effect on
	// determinism or chain heads -- a plain monotonic read-only diagnostic
	// counter). It lets a test count legal-action walks directly now that
	// paymentActionsForPriority opens ONE derived-memo scope around the whole
	// offer build, which pins derivedMemoGen's delta at 1 regardless of how
	// many walks run inside. Clone leaves it zero, like the scratch fields.
	legalActionWalks uint64 `clone:"reset"`
	// manaAbBuf is the offer walk's per-object mana-ability scratch list
	// (legal.go), and manaLabels its "Activate <name> for mana" label cache
	// (manaActivateLabel; a pure function of the name, only ever looked up,
	// never ranged). Both are Engine-owned scratch: Clone leaves them nil.
	manaAbBuf  []*cards.SA       `clone:"reset,pool=manaAb"`
	manaLabels map[string]string `clone:"reset"`
	// activeSum is active()'s per-build digest for the mana walk and
	// grantedAbilities (active_summary.go). Clone leaves it zero.
	activeSum activeSummary `clone:"reset"`
	// lossProof is the sticky no-"loses all abilities" proof
	// (abilityloss.go). Clone and the look-back observer copy it.
	lossProof abilityLossProof `clone:"deep"`
	// lossMemo is abilityLoss's per-active()-build answer cache
	// (abilityloss_memo.go). Clone leaves it zero.
	lossMemo abilityLossMemo `clone:"reset,pool=lossMemo,release=.recycled"`
	// manaGate is appendAvailableManaAbilitiesGate's per-walk answer cache
	// (mana_gate_memo.go). Pure scratch: Clone recycles its storage only.
	manaGate manaGateMemo `clone:"reset,pool=manaGate,release=.recycled"`
	// layer5Colors is the on-demand layer-5 derived-colour table
	// (layer5colors.go) and its key. Clone leaves it zero.
	layer5Colors   []effects.ObjectColors `clone:"reset"`
	colorsEpoch    int                    `clone:"reset"`
	colorsVersion  int                    `clone:"reset"`
	colorsObjs     int                    `clone:"reset"`
	colorsStatic   uint64                 `clone:"reset"`
	colorsValid    bool                   `clone:"reset"`
	colorsBuilding bool                   `clone:"reset"`
	// charsSum is active()'s per-build digest for Characteristics' printed
	// fast path (derived_printed.go). Clone leaves it zero.
	charsSum charsSummary `clone:"reset"`
	// intentBuf is a recycled intent array from Config.Spare, installed as
	// the log's Intents on the first Submit (see there). Not cloned.
	intentBuf []decision.Intent `clone:"reset"`
	// sbaIDBuf is the battlefield-snapshot scratch attachmentSBAs and
	// checkSagas range (taken for the walk, restored after). Not cloned.
	sbaIDBuf []state.ObjID `clone:"reset"`
	// hypSpares recycles the hypothetical clones' storage (hypclone.go).
	// Owner-guarded like decArena; Clone leaves it nil.
	hypSpares *hypSparePool `clone:"reset"`
}

// lkiTypeList is a departing permanent's derived type list (see
// Engine.lkiTypes).
type lkiTypeList struct {
	id    state.ObjID
	types []string
	set   bool
}

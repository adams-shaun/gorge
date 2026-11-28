package effects

import (
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/state"
)

// MatchesPlayerSpec is the player-side filter: You, Opponent, Player.
// All supported player-state qualifiers share MatchesPlayerSpecCtx; source-
// dependent properties fail closed when this unbound entry point is used.
func MatchesPlayerSpec(g *state.Game, spec string, p, you state.PlayerID) bool {
	return MatchesPlayerSpecCtx(g, spec, p, you, PlayerSpecCtx{})
}

// MatchesPlayerSpecFrom resolves the source object's event-backed choice and
// attachment state (Player.Chosen, Player.IsRemembered and
// Player.EnchantedController). Keeping the source explicit lets ordinary
// player filters retain their existing API while trigger matching can supply
// its owning permanent.
func MatchesPlayerSpecFrom(g *state.Game, spec string, p, you state.PlayerID, source state.ObjID) bool {
	return MatchesPlayerSpecCtx(g, spec, p, you, PlayerSpecCtx{Source: source})
}

// PlayerSpecCtx carries the event-role bindings a player filter can need
// beyond the source object. Source is the object whose attachment and choice
// state a Player.EnchantedController / Player.IsRemembered clause resolves
// against. DefendingPlayer is the defending-player role of the triggering
// event, which Player.TriggeredDefendingPlayer names; it is absent (IsPlayer
// false) outside a trigger that carries one, so that clause fails closed.
// Layers is the SAME derived-characteristic table set SpecContext carries (see their doc comments there, including the
// escape-analysis rationale for plain immutable slices): the
// Player.controls<ValidCards> family evaluates its object spec through a
// nested SpecContext, so without them a creature a
// layer-4 static made a Goblin is not counted by a lord question even though
// every ordinary filter site now sees it. All fields are plain data so the
// rule-engine call sites (a trigger match, a static actor match and a layer
// restriction) can populate them without a resolver callback.
type PlayerSpecCtx struct {
	Source            state.ObjID
	DefendingPlayer   state.Target
	DelayedRemembered []state.Target
	// DelayedRememberedStamps is the registration's Incarnation and ZoneGen
	// stamp of each DelayedRemembered object (state.DelayedTrigger.
	// RememberedStamps): the nested controlsCard.IsTriggerRemembered object
	// filter skips a remembered object that left and came back -- a new
	// object (CR 400.7) -- exactly as the resolving body's own SpecContext
	// does (the shared delayedRememberedStampMoved read).
	DelayedRememberedStamps []state.TargetStamp
	OpponentOf              []state.Target
	// Replaced is the draw-er of the Draw replacement being resolved (the
	// Ctx.Repl.Player a Player.OpponentOf ReplacedPlayer clause reads: Shared
	// Fate's ChoosePlayer pool). Unbound (IsPlayer false) outside one.
	Replaced state.Target
	// Remembered, when RememberedBound, is the set a Player.IsRemembered
	// clause (and a nested controlsCard.IsRemembered object filter) reads
	// instead of the source object's own list. A delayed Phase registration
	// an Effect made binds its capture here: the Effect's memory is what its
	// trigger's "remembered" names (CR 611.2a; Rowan Kenrith's taunt ends at
	// the remembered player's cleanup although Rowan's own list was cleared).
	Remembered      []state.Target
	RememberedBound bool
	// Layers is the board's derived-characteristic tables (LayerTables), the
	// same value SpecContext.Layers carries.
	Layers LayerTables
}

// rememberedSetFor is the set a source-anchored IsRemembered read consults:
// the bound capture when the caller supplied one, else the source object's
// own list (ok false when neither exists).
func rememberedSetFor(g *state.Game, pc *PlayerSpecCtx) ([]state.Target, bool) {
	if pc.RememberedBound {
		return pc.Remembered, true
	}
	o := g.Obj(pc.Source)
	if o == nil {
		return nil, false
	}
	return o.Remembered, true
}

// MatchesPlayerSpecCtx is the full player-side filter: the same grammar as
// MatchesPlayerSpecFrom, with the caller's event-role bindings supplied.
// Every rule resolves here, so a trigger match, a static actor match and a
// layer restriction agree by construction rather than by parallel copies.
func MatchesPlayerSpecCtx(g *state.Game, spec string, p, you state.PlayerID, pc PlayerSpecCtx) bool {
	ps := compiledPlayerSpecFor(spec)
	for _, alt := range ps.alts {
		if matchesPlayerCompoundCtx(g, alt, p, you, pc) {
			return true
		}
	}
	return false
}

// matchesPlayerCompoundFrom evaluates ONE comma alternative as a `+`-joined
// conjunction of player clauses, each optionally negated with a leading `!`.
// Forge's player specs spell their properties this way -- Tribal Hellkite's
// `Choices$ Player.Opponent+!IsRemembered` ("choose an opponent at random
// that CARDNAME didn't attack"), `Player.Opponent+lifeEQX`,
// `Player.Opponent+!EnchantedBy`. Before this the whole `+` string was cut on
// the first `.` and fell into the unknown-qualifier branch, so every such
// spec matched NOBODY -- a Choices$ pool that is silently empty (Territorial
// Hellkite could never choose an opponent, so its random pick always took the
// no-candidate arm) and a ValidTgts$ pool that admits no target. A clause
// with no `+` is a one-clause conjunction and behaves exactly as before, so
// the single-qualifier grammar is unchanged. A DOTLESS clause (no `.`) after
// `+` is a qualifier on the same candidate, not an independent spec: it is
// compiled as `Player.<clause>` (the same reading matchesPlayerSpecSVars
// gives a dotless clause), so each clause stays an independent candidate
// property and the conjunction conjoins them -- `Player.Opponent+Active` is
// "candidate is an opponent of `you` AND candidate is the active player"
// (Unstable Glyphbridge's back face). An unknown qualifier still fails that
// clause closed, exactly as a dotted `Player.<unknown>` does.
func matchesPlayerCompoundCtx(g *state.Game, alt []playerClause, p, you state.PlayerID, pc PlayerSpecCtx) bool {
	for i := range alt {
		c := &alt[i]
		if c.blank {
			return false
		}
		clause, neg := c.text, c.neg
		// A bare property clause (IsRemembered/Chosen/ChosenPlayer) with no
		// source bound cannot be evaluated at all: fail the WHOLE conjunction
		// closed, rather than letting the negation invert the absence into a
		// match. Without this a caller that passes source 0 (MatchesPlayerSpec)
		// would newly admit every un-remembered player for
		// `Player.Opponent+!IsRemembered` -- a widened pool where the old
		// grammar matched nobody.
		if pc.Source == 0 && c.bare && clause != "IsCorrupted" {
			return false
		}
		if matchesPlayerClauseCtx(g, c, p, you, pc) == neg {
			return false
		}
	}
	return true
}

// matchesPlayerClauseFrom evaluates ONE player clause (no `,` or `+`). It
// first resolves the BARE property spellings a compound uses
// (`IsRemembered`, `Chosen`, `ChosenPlayer`) against the source object's
// event-backed choice state, then falls back to the ordinary single-spec
// grammar (matchesPlayerSingleSpec) for a base.qualifier form. An absent
// source fails the bare property clauses closed, exactly as the qualified
// `Player.IsRemembered` spelling already does.
func matchesPlayerClauseCtx(g *state.Game, c *playerClause, p, you state.PlayerID, pc PlayerSpecCtx) bool {
	clause := c.text
	if c.dealt {
		ref := c.dealtRef
		// Forge's bare game-long damage-by-source clause (The Fallen's
		// `Player.Opponent+wasDealtDamageThisGameBy Self`): the same
		// reading as the base.qualifier form above, reached through the
		// compound grammar. Both spellings funnel into this one body via
		// the shared damageGameRecordHas reader.
		return playerDamageByRefThisGame(g, p, you, pc, ref)
	}
	if !c.bare {
		return matchesPlayerSingleSpec(g, c.single, p, you, pc)
	}
	switch c.bareCode {
	case matchesPlayerClauseCtxIsCorrupted:
		return playerIsCorrupted(g, p)
	case matchesPlayerClauseCtxRememberedOrChosen:
		var set []state.Target
		if clause == "IsRemembered" {
			rem, ok := rememberedSetFor(g, &pc)
			if !ok {
				return false
			}
			set = rem
		} else {
			o := g.Obj(pc.Source)
			if o == nil {
				return false
			}
			set = o.Chosen
		}
		for _, t := range set {
			if t.IsPlayer && t.Player == p {
				return true
			}
		}
		return false
	}
	return false
}

// isBarePlayerProperty reports whether a player clause is one of the bare
// property spellings a compound uses (`IsRemembered`, `Chosen`,
// `ChosenPlayer`), as opposed to a base.qualifier form.
func isBarePlayerProperty(clause string) bool {
	if _, is := strings.CutPrefix(clause, "wasDealtDamageThisGameBy "); is {
		// Forge's bare wasDealtDamageThisGameBy <ref>: a compound clause with
		// no base of its own (The Fallen). Its base-position companion form
		// is handled by matchesPlayerSingleSpec; both are the shared player
		// grammar, so the census gate's knownBase consults this same list.
		return true
	}
	return isBarePlayerPropertySet.Has(clause)
}

// playerBaseMatches reports whether a bare player-spec base matches seat p
// relative to the perspective seat you. It is the shared base predicate the
// ordinary qualifier switch below already spells inline (Player/Any always,
// You is the perspective seat, Opponent/Other is anyone else) and that the
// source-anchored Chosen/IsRemembered membership read now consults first, so
// a membership read can never widen past its base. An unknown base fails
// closed, exactly as the inline switch does.
func playerBaseMatches(base playerSpecBaseCode, p, you state.PlayerID) bool {
	switch base {
	case playerSpecBasePlayer:
		return true
	case playerSpecBaseYou:
		return p == you
	case playerSpecBaseOpponent:
		return p != you
	}
	return false
}

// matchesPlayerSingleSpec is the original single-alternative player-spec
// evaluator: one clause, no `,` or `+` (the callers above split those).
func matchesPlayerSingleSpec(g *state.Game, alts []playerAlt, p, you state.PlayerID, pc PlayerSpecCtx) bool {
	for ai := range alts {
		a := &alts[ai]
		base, qualifier, qualified := a.base, a.qualifier, a.qualified
		if inner := a.inner; a.negInner {
			// A negated qualifier after the dot (Crown of Doom's
			// `Player.!CardOwner`, `Player.!IsRemembered`,
			// `Player.!EnchantedBy`): the base must match and the positive
			// qualifier must NOT. Only qualifiers this evaluator reads are
			// negated -- an unread one would otherwise invert its fail-closed
			// false into admitting every seat -- and a source-anchored one
			// fails closed with no source bound.
			if !a.innerKnown {
				continue
			}
			innerCode := playerSpecQualifierCodes.Code(inner)
			if innerCode == playerSpecQualifierIsTriggerRemembered {
				// The delayed registration's capture IS this clause's
				// binding, so a missing capture fails the whole conjunction
				// closed rather than letting `!` invert the absence into a
				// match (the same fail-closed direction IsRemembered takes
				// with no source bound).
				if len(pc.DelayedRemembered) == 0 {
					continue
				}
			} else if !playerInnerSourceFree.Has(inner) && innerCode != playerSpecQualifierMaxSpeed && g.Obj(pc.Source) == nil {
				continue
			}
			if matchesPlayerSingleSpec(g, a.baseOnly, p, you, pc) && !matchesPlayerSingleSpec(g, a.positive, p, you, pc) {
				return true
			}
			continue
		}
		if (base == "Player" || base == "Any") && qualified && (qualifier == "CardOwner" || qualifier == "Owner") {
			// Player.CardOwner and Player.Owner (Forge PlayerProperty): the
			// OWNER of the filter's source object (Crown of Doom's "target
			// player other than CARDNAME's owner" negates it). No source
			// bound fails closed. Owner is Personal Incarnation's
			// "Activator$ Player.Owner" -- "Only CARDNAME's owner may
			// activate this ability".
			if o := g.Obj(pc.Source); o != nil && o.Owner == p {
				return true
			}
			continue
		}
		if qualified && (qualifier == "Chosen" || qualifier == "IsRemembered") {
			// The source-anchored chosen/remembered membership read, on EVERY
			// base the grammar evaluates (Player/Any plus the qualified
			// You/Opponent/Other spellings -- Will the Wise's `Defined$
			// Opponent.!IsRemembered`): playerSourceMembershipMatches below is
			// the ONE read, so the base check and the membership cannot drift.
			if playerSourceMembershipMatches(g, p, you, pc, a.baseCode, qualifier) {
				return true
			}
			continue
		}
		matchesBase := false
		switch a.baseCode {
		case playerSpecBasePlayer:
			if kind, is := strings.CutPrefix(qualifier, "withMost"); is {
				// Forge's Player.withMost<kind> property (PlayerProperty), now
				// evaluated in the shared player filter so a control grant's
				// NewController$ and a trigger's Attacked$/restriction spec
				// resolve the same seat. Unknown kinds fail closed (no seat
				// matches) exactly like every other unlisted qualifier.
				if playerHasMost(g, p, kind, &pc) {
					return true
				}
				continue
			}
			matchesBase = true
		case playerSpecBaseYou:
			matchesBase = p == you
		case playerSpecBaseOpponent:
			matchesBase = p != you
		}
		if !matchesBase {
			continue
		}
		if !qualified {
			return true
		}
		if rem, is := strings.CutPrefix(qualifier, "controls"); is {
			// Forge's PlayerProperty has ONE generic `controls<ValidCards>
			// [_<cmp><n>]` rule: the text after "controls" is a ValidCards
			// filter over the seat's battlefield plus an optional trailing
			// count comparison (default GE1). The dotted spellings
			// controlsCard.<spec>, controlsCreature.<spec> and
			// controlsPermanent.<spec> are cases of the same rule -- their
			// "." is part of the object filter, not a second separator. See
			// playerControlsMatches.
			if playerControlsMatches(g, p, you, pc, rem) {
				return true
			}
			continue
		}
		if ref, is := strings.CutPrefix(qualifier, "wasDealtDamageThisGameBy "); is {
			// Forge's Player.wasDealtDamageThisGameBy <ref> qualifier
			// (diseased_vermin's ValidTgts$ Opponent.wasDealtDamageThisGameBy
			// Self): the seat qualifies when <ref>'s objects have dealt it
			// damage this game. This reads the SAME
			// state.Player.DamageTakenByGame record, through the SAME shared
			// damageGameRecordHas helper, as the object-side word -- never a
			// parallel re-implementation.
			if playerDamageByRefThisGame(g, p, you, pc, ref) {
				return true
			}
			continue
		}
		if rem, is := strings.CutPrefix(qualifier, "HasCardsIn"); is {
			// Forge's Player.HasCardsIn<zone>_<objspec>[_<cmp><n>] property
			// (PlayerProperty's HasCardsInHand family generalized to a full
			// object filter): playerHasCardsInZoneMatches below is the ONE
			// evaluator -- the zone word and count token ride the shared
			// restrictions.go parsers, the object filter the same nested
			// binding playerControlsMatches uses, so ExiledWithSource resolves
			// the shared exiledBySource link reader. A seat whose named zone
			// holds no matching card never qualifies.
			if playerHasCardsInZoneMatches(g, p, you, pc, rem) {
				return true
			}
			continue
		}
		switch a.qualCode {
		case playerSpecQualifierOpponentOfRemembered:
			// This supported referent is bound by a resolving ChoosePlayer's
			// Ctx.Remembered. Other OpponentOf spellings remain fail-closed;
			// their event roles need distinct, explicit bindings.
			if base == "Player" || base == "Any" {
				for _, ref := range pc.OpponentOf {
					if ref.IsPlayer && int(ref.Player) < len(g.Players) &&
						int(p) < len(g.Players) && p != ref.Player {
						return true
					}
				}
			}
		case playerSpecQualifierOpponentOfReplaced:
			if (base == "Player" || base == "Any") && pc.Replaced.IsPlayer && p != pc.Replaced.Player {
				return true
			}
		case playerSpecQualifierIsCorrupted, playerSpecQualifierWasDealtDamageThisTurn,
			playerSpecQualifierAttackedBySourceThisTurn:
			if playerStateQualifier(g, p, a.qualCode, pc.Source) {
				return true
			}
		case playerSpecQualifierYou:
			if p == you {
				return true
			}
		case playerSpecQualifierOpponent:
			if p != you {
				return true
			}
		case playerSpecQualifierActive:
			if p == g.Active {
				return true
			}
		case playerSpecQualifierNonActive:
			// NonActive is the complement of Active, evaluated after the
			// Player/You/Opponent/Other base has matched.
			if p != g.Active {
				return true
			}
		case playerSpecQualifierOpponentToActive:
			// Forge PlayerProperty OpponentToActive: the seat is an opponent
			// of the player whose turn it is (the Oath cycle's "and is their
			// opponent", the first player being the active one at upkeep).
			// Independent of `you`; the Player/Any base is what admits it.
			if (base == "Player" || base == "Any") && p != g.Active {
				return true
			}
		case playerSpecQualifierMoreCreaturesThanActive, playerSpecQualifierMoreLandsThanActive,
			playerSpecQualifierMoreCardsInHandThanActive, playerSpecQualifierMoreLifeThanActive,
			playerSpecQualifierFewerCreaturesInYardThanActive:
			if (base == "Player" || base == "Any") && playerThanActive(g, p, a.qualCode, &pc) {
				return true
			}
		case playerSpecQualifierMaxSpeed:
			// CR 702.179e's max speed read as a player property (Forge's
			// Player.MaxSpeed / Player.!MaxSpeed): Outpace Oblivion's
			// Defined$ Player.!MaxSpeed "deals 2 damage to each player who
			// doesn't have max speed" is the corpus carrier. A pure
			// player-state read (state.Player.Speed, the same event-folded
			// latch the count head HasPropertyMaxSpeed reads), so it needs
			// no source object and evaluates on every base the grammar
			// reaches. An out-of-range seat fails closed.
			if int(p) < len(g.Players) && g.Players[p].Speed >= maxSpeed {
				return true
			}
		case playerSpecQualifierIsMonarch:
			// CR 716.2's monarch designation, on the Player/Any base only:
			// the state-local qualifier a control static's GainControl$
			// value (Fealty to the Realm's "The monarch controls enchanted
			// creature") and any other player spec resolve through. A
			// qualified You/Opponent/Other base (You.isMonarch) still fails
			// closed, like every qualifier not listed here.
			if (base == "Player" || base == "Any") && g.IsMonarch(p) {
				return true
			}
		case playerSpecQualifierEnchantedBy:
			// Forge PlayerProperty.EnchantedBy is source-relative:
			// player.isEnchantedBy(source), i.e. THIS Aura is attached to
			// the player (AbilityUtils.getDefinedPlayers evaluates the
			// restriction against the ability's source). The old
			// any-enchantment scan fired a Curse for a different Aura's
			// enchanted player (Archnemesis vs a second Curse). A BOUND
			// source that departed or is unattached fails closed. A
			// source-less read (pc.Source 0: a caller with no Aura to name)
			// keeps the any-enchantment scan, the only reading it has.
			if pc.Source == 0 {
				for i := range g.Objs {
					o := &g.Objs[i]
					if o.Zone == state.ZBattlefield && o.HasAttachedPlayer && o.AttachedPlayer == p &&
						o.Face() != nil && o.Face().IsEnchantment() {
						return true
					}
				}
				return false
			}
			o := g.Obj(pc.Source)
			if o == nil || o.Zone != state.ZBattlefield || !o.HasAttachedPlayer || o.AttachedPlayer != p ||
				o.Face() == nil || !o.Face().IsEnchantment() {
				return false
			}
			return true
		case playerSpecQualifierEnchantedController:
			// Player.EnchantedController (Forge PlayerProperty): the seat is
			// the controller of the permanent this Aura/Equipment source is
			// attached to. The link is the source object's own battlefield
			// state, so a static actor match (Caster$/Activator$/ValidPlayer$),
			// a phase trigger's ValidPlayer$ and a layer restriction all
			// resolve it through this one clause.
			if ctrl, ok := playerEnchantedController(g, pc.Source); ok && ctrl == p {
				return true
			}
		case playerSpecQualifierAttackedYouTheirCurrentTurn:
			// Forge PlayerProperty attackedYouTheirCurrentTurn (Sandswirl
			// Wanderglyph's "each opponent who attacked you ... this turn"):
			// the seat is taking its turn and declared a creature attacking
			// `you` itself this turn (CR 508.1b), the DeclareAttackers watcher
			// TurnChange clears.
			if p == g.Active && attackedThisTurn(g, p, you, false) {
				return true
			}
		case playerSpecQualifierAttackedYouCtrlPlaneswalkerTheirCurrentTurn:
			// attackedYouCtrlTheirCurrentTurn_Planeswalker: the same turn
			// gate, the attack declared at a planeswalker `you` controls.
			if p == g.Active && attackedThisTurn(g, p, you, true) {
				return true
			}
		case playerSpecQualifierDescended:
			// CR 700.11: a permanent CARD entered this player's graveyard
			// this turn from any zone. ZoneEntry captures owner and card type at
			// the move, and TurnChange clears the ledger on replay as in play.
			if descendedThisTurn(g, p) > 0 {
				return true
			}
		case playerSpecQualifierIsTriggerRemembered:
			// Player.IsTriggerRemembered (Forge PlayerProperty): the seat is
			// among the PLAYERS the delayed-trigger registration captured.
			// CR 603.7's "that player's next end step" names the captured
			// player (The Eternal Wanderer's exiled card's owner, Faramir's
			// chosen player), and the rules-side phase gate binds the
			// registration's capture as DelayedRemembered. Object entries
			// never satisfy a player read; an empty capture fails closed.
			for _, t := range pc.DelayedRemembered {
				if t.IsPlayer && t.Player == p {
					return true
				}
			}
		case playerSpecQualifierAttackedYouTheirLastTurn:
			// Forge PlayerProperty attackedYouTheirLastTurn (O-Kagachi,
			// Vengeful Kami's "if that player attacked you during their
			// last turn"): during the seat's most recent completed turn it
			// declared an attack whose defending seat was `you` (a
			// planeswalker or battle of yours included), the record
			// events.Apply copies at that turn's end -- the same reading as
			// Engine.AttackedDuringLastTurn's log scan.
			if int(p) < len(g.Players) && you >= 0 && you < 64 && g.Players[p].AttackedSeatsLastTurn&(uint64(1)<<uint(you)) != 0 {
				return true
			}
		case playerSpecQualifierTriggeredDefendingPlayer:
			// Player.TriggeredDefendingPlayer (Forge PlayerProperty): the
			// seat that defended against the triggering combat. The role is
			// carried by the caller through PlayerSpecCtx; with no defending
			// player bound (no trigger, or an event with no defender) the
			// clause fails closed rather than widening to the trigger's own
			// controller.
			if pc.DefendingPlayer.IsPlayer && pc.DefendingPlayer.Player == p {
				return true
			}
		default:
			// Player.counters_<CMP><n>_<KIND> (Forge PlayerProperty.Counters
			// spellings, e.g. Player.counters_EQ0_Contract): the seat's
			// counter count of KIND, read off its event-backed
			// state.Player.Counters (written only by events.Apply's
			// PlayerCounterChange), compared with the same <CMP> operators
			// the object-side counters_ predicate uses. The base has already
			// matched, so this is a pure player-state read.
			if op, n, kind, ok := splitPlayerCountCompare(qualifier); ok {
				if int(p) < len(g.Players) && playerCompare(g.Players[p].Counter(kind), op, n) {
					return true
				}
				continue
			}
			// Player.NotedFor<label> (Forge's PlayerProperty.NotedFor): the
			// seat qualifies when its event-backed note set names <label>.
			// The label is written by a DB$ Pump body's NoteCardsFor$
			// parameter (effects.effPump -> events.PlayerNoted), so the read
			// reaches the shared player filter every consumer already uses --
			// RepeatEach's RepeatPlayers$, Defined$ on Draw/Discard/ChangeZone,
			// the Continuous statics' Affected$ and a Count$ head alike. The
			// Player/Any base is required (a qualified You.NotedForX fails
			// closed, like every other qualifier here), the label is matched
			// EXACTLY (case-sensitive, as Forge's string set is), and an
			// out-of-range seat fails closed.
			if base == "Player" || base == "Any" {
				if label, is := strings.CutPrefix(qualifier, "NotedFor"); is && label != "" {
					if int(p) < len(g.Players) && playerHasNote(g, p, label) {
						return true
					}
					continue
				}
			}
			if int(p) < len(g.Players) {
				op, n, ok := splitPlayerCompare(qualifier)
				if ok && playerCompare(g.Players[p].Life, op, n) {
					return true
				}
			}
		}
	}
	return false
}

// playerSourceMembershipMatches is the source-anchored Chosen/IsRemembered
// membership read, extracted from matchesPlayerSingleSpec so the one
// evaluator keeps its shape. The base is checked FIRST (an `Opponent` base
// must not admit the source's own controller, an `Opponent.!IsRemembered`
// spelling must not flip the absence into admitting every opponent), then the
// set membership: the bound capture when the caller supplied one, else the
// source object's own event-backed list (rememberedSetFor / Object.Chosen),
// so every base reads one home.
func playerSourceMembershipMatches(g *state.Game, p, you state.PlayerID, pc PlayerSpecCtx, base playerSpecBaseCode, qualifier string) bool {
	if !playerBaseMatches(base, p, you) {
		return false
	}
	var set []state.Target
	if qualifier == "IsRemembered" {
		rem, ok := rememberedSetFor(g, &pc)
		if !ok {
			return false
		}
		set = rem
	} else {
		o := g.Obj(pc.Source)
		if o == nil {
			return false
		}
		set = o.Chosen
	}
	for _, t := range set {
		if t.IsPlayer && t.Player == p {
			return true
		}
	}
	return false
}

// damageGameRecordHas reports whether a game-long damage-by-source record
// (state.Object.DamageTakenByGame or state.Player.DamageTakenByGame) names
// src as a source that has dealt this recipient damage this game. It is the
// ONE shared reader behind both spellings: the object filter's
// wasDealtDamageThisGameBy/wasDealtDamageByThisGame words and the player
// filter's wasDealtDamageThisGameBy qualifier, so the object and player
// readings of Forge's game-long record can never drift. src==0 never matches
// (no source was bound; callers also refuse the unbound case through
// contextPredicateBound). Walked by index, never a map range.
func damageGameRecordHas(ids []state.ObjID, src state.ObjID) bool {
	if src == 0 {
		return false
	}
	for _, id := range ids {
		if id == src {
			return true
		}
	}
	return false
}

// playerDamageByRefThisGame is the shared body behind BOTH player spellings
// of Forge's game-long damage-by-source qualifier -- the base.qualifier form
// (diseased_vermin's Opponent.wasDealtDamageThisGameBy Self, reached through
// matchesPlayerSingleSpec) and the bare compound clause (The Fallen's
// Player.Opponent+wasDealtDamageThisGameBy Self, reached through
// matchesPlayerClauseCtx). It resolves <ref> through the same shared
// referent switch the object word uses and tests the seat's
// state.Player.DamageTakenByGame record with the shared
// damageGameRecordHas reader, so the object and player readings of one
// state record cannot drift. An out-of-range seat or an unresolvable ref
// matches nobody (fail closed).
func playerDamageByRefThisGame(g *state.Game, p, you state.PlayerID, pc PlayerSpecCtx, ref string) bool {
	if int(p) >= len(g.Players) {
		return false
	}
	sc := NewSpecContext(you, pc.Source)
	sc.DefendingPlayer = pc.DefendingPlayer
	for _, t := range sharesTypeReferents(g, sc, strings.TrimSpace(ref)) {
		if t.IsPlayer {
			continue
		}
		if damageGameRecordHas(g.Players[p].DamageTakenByGame, t.Obj) {
			return true
		}
	}
	return false
}

// attackedThisTurn reports whether seat p declared an attack this turn at
// defending seat d itself (walker false) or at a planeswalker d controls
// (walker true): the state.Player attack watchers events.Apply folds from
// DeclareAttackers and clears at TurnChange, so a replay derives them.
func attackedThisTurn(g *state.Game, p, d state.PlayerID, walker bool) bool {
	if int(p) < 0 || int(p) >= len(g.Players) || int(d) < 0 || int(d) >= 64 {
		return false
	}
	bits := g.Players[p].AttackedPlayersThisTurn
	if walker {
		bits = g.Players[p].AttackedPlaneswalkersThisTurn
	}
	return bits&(uint64(1)<<uint(d)) != 0
}

// descendedThisTurn counts the permanent CARDS that entered player p's
// graveyard this turn from any zone (CR 700.11). This is the single read of
// the descend provenance: the Player.descended predicate and the
// Count$YouDescendedThisTurn head both call it, so they cannot disagree.
// A token or a nonpermanent card never counts ($PermanentCard is folded
// from !IsToken/!IsCopy/IsPermanent at the move).
func descendedThisTurn(g *state.Game, p state.PlayerID) int32 {
	var n int32
	for _, entry := range g.Entered {
		if entry.To == state.ZGraveyard && entry.Owner == p && entry.PermanentCard {
			n++
		}
	}
	return n
}

// playerIsCorrupted applies the Corrupted threshold (three or more poison
// counters) to a valid player seat.
// playerQualifierCode classifies a player-spec qualifier: the player table's
// own words, plus wasDealtDamageThisTurn, a word the object filter's
// wordPredicateWordCodes table owns (one home for the spelling) that a seat
// reads through playerStateQualifier.
func playerQualifierCode(q string) playerSpecQualifierCode {
	if wordPredicateWordCodes.Code(q) == wordPredicateWordWasDealtDamageThisTurn {
		return playerSpecQualifierWasDealtDamageThisTurn
	}
	return playerSpecQualifierCodes.Code(q)
}

// playerStateQualifier reads the base-independent player-state qualifiers.
// wasDealtDamageThisTurn is Forge's PlayerProperty on a seat (Needle Drop's
// ValidTgts$ Any.wasDealtDamageThisTurn): the seat was dealt positive damage
// since the last TurnChange, poison-replaced or not. It reads
// state.Player.WasDealtDamageThisTurn, the flag events.Apply's Damage fold
// records beside the object recipient's (the same fold the object half of the
// word reads), so it needs no source object; an out-of-range seat fails closed.
func playerStateQualifier(g *state.Game, p state.PlayerID, code playerSpecQualifierCode, src state.ObjID) bool {
	switch code {
	case playerSpecQualifierIsCorrupted:
		return playerIsCorrupted(g, p)
	case playerSpecQualifierWasDealtDamageThisTurn:
		return int(p) < len(g.Players) && g.Players[p].WasDealtDamageThisTurn
	case playerSpecQualifierAttackedBySourceThisTurn:
		// Forge PlayerProperty attackedBySourceThisTurn (Port Razer,
		// Bloodthirster, Angel of Destiny): the SOURCE object was declared
		// attacking this seat itself this turn, from the per-object ledger
		// DeclareAttackers folds. A missing source fails closed.
		o := g.Obj(src)
		return o != nil && p >= 0 && int(p) < 64 && o.AttackedPlayersThisTurn&(uint64(1)<<uint(p)) != 0
	}
	return false
}

func playerIsCorrupted(g *state.Game, p state.PlayerID) bool {
	return int(p) >= 0 && int(p) < len(g.Players) && g.Players[p].Counter("POISON") >= 3
}

// playerHasNote reports whether the seat's event-backed player-notation set
// names label. The note set is state.Player.Notes, written only by
// events.Apply's PlayerNoted case (a DB$ Pump body's NoteCardsFor$), so a
// live game and a log-only replay answer identically. An out-of-range seat
// fails closed. There is no map range here (the slice is walked in its
// append order), so the result is deterministic.
func playerHasNote(g *state.Game, p state.PlayerID, label string) bool {
	if int(p) >= len(g.Players) {
		return false
	}
	for _, n := range g.Players[p].Notes {
		if n == label {
			return true
		}
	}
	return false
}

// splitCountCompare strips a trailing unescaped "_"-separated count
// comparison token ("GE1", "LT3", ...) from an object-spec remainder. It
// returns the remainder with the token removed, the comparison operator, the
// threshold, and whether a count token was present at all. A trailing token
// that is not a count comparison (e.g. the named-arg convention's
// "namedAether_Burst") stays part of the object spec, and a remainder with no
// unescaped "_" at all is returned whole. Forge escapes the underscores that
// belong to the ValidCards filter ("counters\_GE1\_CONTESTED"), so those
// are unescaped and never treated as the count separator.
func splitCountCompare(rem string) (string, string, int32, bool) {
	i := lastUnescapedUnderscore(rem)
	if i < 0 {
		return unescapeSpecUnderscores(rem), "", 0, false
	}
	tok := rem[i+1:]
	if len(tok) < len("GE0") {
		return unescapeSpecUnderscores(rem), "", 0, false
	}
	op, digits := tok[:2], tok[2:]
	n, err := strconv.ParseInt(digits, 10, 32)
	if err != nil {
		return unescapeSpecUnderscores(rem), "", 0, false
	}
	switch CmpOpOf(op) {
	case CmpGE, CmpGT, CmpEQ, CmpLE, CmpLT:
		return unescapeSpecUnderscores(rem[:i]), op, int32(n), true
	}
	return unescapeSpecUnderscores(rem), "", 0, false
}

// lastUnescapedUnderscore is the index of rem's last "_" not preceded by a
// backslash, or -1. Forge uses "\_" to keep an underscore inside a
// ValidCards spec (a counters_<cmp>_<kind> predicate) from reading as the
// controls count separator.
func lastUnescapedUnderscore(rem string) int {
	for i := len(rem) - 1; i >= 0; i-- {
		if rem[i] == '_' && (i == 0 || rem[i-1] != '\\') {
			return i
		}
	}
	return -1
}

// unescapeSpecUnderscores removes the "\_" escapes Forge uses inside a
// controls<ValidCards> filter.
func unescapeSpecUnderscores(s string) string {
	return strings.ReplaceAll(s, "\\_", "_")
}

// playerControlsMatches evaluates Forge's generic
// `controls<ValidCards>[_<cmp><n>]` PlayerProperty: the seat qualifies when
// the required number of its battlefield objects match <ValidCards> as an
// object filter. The count comparison rides the last unescaped
// "_<cmp><n>"-style token and defaults to an existential _GE1; a spec with no
// count token matches when at least one object does. The dotted
// controlsCard.<spec>, controlsCreature.<spec> and controlsPermanent.<spec>
// spellings are the same rule with the dotted base inside the ValidCards
// filter. The object filter is evaluated with the same SpecContext binding
// MatchesPlayerSpecFrom carries (the perspective seat and the source
// permanent), so the named<Name>, MultiColor, IsRemembered and EnchantedBy
// object predicates all resolve unchanged. The controlsCard.IsTriggerRemembered
// caller additionally binds the delayed registration's capture. A spec that
// matches nothing -- including one carrying an unmodelled predicate, which
// fails closed inside the object matcher -- never matches for that seat.
func playerControlsMatches(g *state.Game, p state.PlayerID, you state.PlayerID, pc PlayerSpecCtx, rem string) bool {
	spec, op, want, counted := splitCountCompare(rem)
	if strings.TrimSpace(spec) == "" {
		return false
	}
	sc := NewSpecContext(you, pc.Source)
	sc.DelayedRemembered = pc.DelayedRemembered
	sc.DelayedRememberedStamps = pc.DelayedRememberedStamps
	if pc.RememberedBound {
		sc.Remembered = pc.Remembered
	}
	// The nested object filter must see the same layer-3/layer-4
	// derived characteristics every ordinary filter site does; a
	// controls<ValidCards> spec otherwise reads the printed face alone.
	sc.Layers = pc.Layers
	n := int32(0)
	for _, id := range g.Zone(state.ZBattlefield, p) {
		if MatchesObjectCtx(g, spec, g.Obj(id), sc) {
			n++
		}
	}
	if !counted {
		return n > 0
	}
	return playerCompare(n, op, want)
}

// playerHasCardsInZoneMatches evaluates Forge's
// Player.HasCardsIn<zone>_<objspec>[_<cmp><n>] qualifier in the shared player
// filter (see the arm in matchesPlayerSingleSpec): the seat qualifies when
// its named zone holds the compared number of cards matching <objspec> as a
// full object filter. The zone word and the trailing count comparison ride
// the shared parsers restrictions.go's UnlessDefender$ HasCardsIn property
// uses, and the object filter is evaluated with the same SpecContext binding
// playerControlsMatches carries, so the two families read the same words the
// same way and the ExiledWithSource predicate resolves the one shared
// exiledBySource link reader. An unreadable zone word, an empty object spec
// or a bad comparator fails that seat closed (never qualifies), like every
// unmodelled qualifier.
func playerHasCardsInZoneMatches(g *state.Game, p, you state.PlayerID, pc PlayerSpecCtx, rem string) bool {
	zoneWord, spec, ok := strings.Cut(rem, "_")
	if !ok || strings.TrimSpace(spec) == "" {
		return false
	}
	z, ok := unlessDefenderZone(zoneWord)
	if !ok {
		return false
	}
	if int(p) >= len(g.Players) {
		return false
	}
	spec, op, want, counted := splitCountCompare(spec)
	if strings.TrimSpace(spec) == "" {
		return false
	}
	sc := NewSpecContext(you, pc.Source)
	sc.DelayedRemembered = pc.DelayedRemembered
	sc.DelayedRememberedStamps = pc.DelayedRememberedStamps
	if pc.RememberedBound {
		sc.Remembered = pc.Remembered
	}
	sc.Layers = pc.Layers
	n := int32(0)
	for _, id := range g.Zone(z, p) {
		if MatchesObjectCtx(g, spec, g.Obj(id), sc) {
			n++
		}
	}
	if !counted {
		return n > 0
	}
	return playerCompare(n, op, want)
}

// playerHasMost is the shared evaluator for Forge's Player.withMost<kind>
// property (PlayerProperty.java). Kinds the corpus spells: Life (ties match
// -- every seat holding the maximum life), CardsInHand (Forge's
// strictly-greater scan keeps the FIRST holder in player order on a tie),
// PermanentInPlay (most permanents; ties match every holder) and
// Type<X>[Only] (most battlefield permanents of type X; "Only" requires a
// UNIQUE holder, and when the top count is shared nobody matches -- Forge
// returns false for every player). The Life arm skips a seat that has left
// the game: it neither sets the bar nor holds it (CR 800.4a). The
// CardsInHand, PermanentInPlay and Type<X> arms still scan every seat like
// Forge's game.getPlayers(), but a departed seat's zones are empty after CR
// 800.4a, so it never leads them; the control-grant caller walks only the
// living seats before consulting this.
func playerHasMost(g *state.Game, p state.PlayerID, kind string, pc *PlayerSpecCtx) bool {
	if int(p) >= len(g.Players) {
		return false
	}
	only := false
	if x, is := strings.CutSuffix(kind, "Only"); is {
		only = true
		kind = x
	}
	switch playerHasMostCodes.Code(string(kind)) {
	case playerHasMostLife:
		// A player who left the game sets no bar and holds none (CR 800.4a).
		best, seen := g.Players[p].Life, false
		for i := range g.Players {
			if !g.Players[i].Lost && (!seen || g.Players[i].Life > best) {
				best, seen = g.Players[i].Life, true
			}
		}
		return seen && !g.Players[p].Lost && g.Players[p].Life == best
	case playerHasMostCardsInHand:
		// Forge's getPlayerWithMostCardsInHand starts with no candidate and
		// only binds when a player has a positive hand; all-empty hands name
		// nobody. Ties retain the first player in seat order.
		best, holder := 0, -1
		for i := range g.Players {
			if n := len(g.Zone(state.ZHand, state.PlayerID(i))); n > best {
				best, holder = n, i
			}
		}
		return holder >= 0 && int(p) == holder
	}
	// A permanent's types are its characteristics after continuous effects
	// (CR 613.1d, 205.1): a Case a static made a Creature counts as one.
	sc := SpecContext{Layers: pc.Layers}
	count := func(pi state.PlayerID) int {
		n := 0
		for _, id := range g.Zone(state.ZBattlefield, pi) {
			o := g.Obj(id)
			if o == nil {
				continue
			}
			if t, is := strings.CutPrefix(kind, "Type"); is {
				if hasTypeCtxPtr(o, t, &sc) {
					n++
				}
				continue
			}
			if kind == "PermanentInPlay" {
				n++
			}
		}
		return n
	}
	best, holders := -1, 0
	for i := range g.Players {
		n := count(state.PlayerID(i))
		if n > best {
			best, holders = n, 1
		} else if n == best {
			holders++
		}
	}
	// Forge requires a unique leader for PermanentInPlay as well as the
	// explicit Type...Only spelling. A shared top count names nobody.
	if (only || kind == "PermanentInPlay") && holders != 1 {
		return false
	}
	return count(p) == best
}

// splitPlayerCompare accepts Forge's literal lifeGE1/lifeLT7 qualifiers.
func splitPlayerCompare(s string) (string, int32, bool) {
	op, rhs, ok := splitPlayerCompareToken(s)
	if !ok {
		return "", 0, false
	}
	n, err := strconv.ParseInt(rhs, 10, 32)
	if err != nil {
		return "", 0, false
	}
	return op, int32(n), true
}

func splitPlayerCompareToken(s string) (string, string, bool) {
	if !strings.HasPrefix(s, "life") || len(s) < len("lifeGE0") {
		return "", "", false
	}
	op := s[4:6]
	switch CmpOpOf(op) {
	case CmpGE, CmpGT, CmpEQ, CmpLE, CmpLT:
		return op, s[6:], true
	}
	return "", "", false
}

// MatchesPlayerSpecWithSVars resolves symbolic life-comparison thresholds in
// the asking ability's SVar table, then delegates all other grammar to the
// shared player matcher. Unknown count bodies fail closed for that alternative.
func MatchesPlayerSpecWithSVars(h Host, c *Ctx, spec string, p, you state.PlayerID) bool {
	if h == nil || c == nil {
		return false
	}
	return matchesPlayerSpecSVars(h.Game(), h, nil, c, spec, p, you)
}

// CountEval evaluates a Count$/SVar amount expression for source under
// controller, with svars as the script table: effects.EvalCountOK's contract
// for a caller that holds no effects.Host (engine/rules/trigmatch passes its Board's
// EvalCount). It takes the context's scalars rather than the *Ctx so a
// caller-built Ctx never escapes through the dynamic call.
type CountEval func(source state.ObjID, controller state.PlayerID, svars map[string]string, expr string) (int32, bool)

// MatchesPlayerSpecWithCounts is MatchesPlayerSpecWithSVars with eval in place
// of a Host's EvalCountOK for a symbolic threshold's SVar body.
func MatchesPlayerSpecWithCounts(g *state.Game, eval CountEval, c *Ctx, spec string, p, you state.PlayerID) bool {
	if g == nil || eval == nil || c == nil {
		return false
	}
	return matchesPlayerSpecSVars(g, nil, eval, c, spec, p, you)
}

// resolveControlsCountX rewrites a symbolic `controls<ValidCards>_<cmp>X`
// count token through the ability's SVar table, the same resolution
// splitPlayerCompareToken gives `life<cmp>X`. looksLikeX reports that the
// qualifier IS a controls count token ending in X (so the caller can fail
// the alternative closed when X does not resolve); ok reports the resolved
// verdict. A non-controls qualifier, a literal right-hand side or a non-count
// suffix is returned untouched with looksLikeX false.
func resolveControlsCountX(g *state.Game, h Host, eval CountEval, c *Ctx, qualifier string) (string, bool, bool) {
	rest, is := strings.CutPrefix(qualifier, "controls")
	if !is {
		return qualifier, false, true
	}
	i := lastUnescapedUnderscore(rest)
	if i < 0 {
		return qualifier, false, true
	}
	tok := rest[i+1:]
	if len(tok) < 3 || tok[2:] != "X" {
		return qualifier, false, true
	}
	switch CmpOpOf(tok[:2]) {
	case CmpGE, CmpGT, CmpEQ, CmpLE, CmpLT:
	default:
		return qualifier, false, true
	}
	body, found := c.SVars["X"]
	if !found {
		if o := g.Obj(c.Source); o != nil && o.Face() != nil {
			body, found = o.Face().SVars["X"]
		}
	}
	if !found {
		return qualifier, true, false
	}
	var n int32
	var ok bool
	if h != nil {
		n, ok = EvalCountOK(h, c, body)
	} else if eval != nil {
		n, ok = eval(c.Source, c.Controller, c.SVars, body)
	}
	if !ok {
		return qualifier, true, false
	}
	return "controls" + rest[:i+1] + tok[:2] + strconv.FormatInt(int64(n), 10), true, true
}

// matchesPlayerSpecSVars is the shared body: exactly one of h and eval is
// set. The Host branch keeps a static EvalCountOK call so its *Ctx leaks
// only its content, as before the split.
func matchesPlayerSpecSVars(g *state.Game, h Host, eval CountEval, c *Ctx, spec string, p, you state.PlayerID) bool {
	for alt := range strings.SplitSeq(spec, ",") {
		clauses := strings.Split(strings.TrimSpace(alt), "+")
		resolved := true
		for i, clause := range clauses {
			neg := strings.HasPrefix(clause, "!")
			plain := strings.TrimPrefix(clause, "!")
			base, qualifier := playerClauseBase(plain)
			if base != "Player" && base != "Opponent" && base != "Other" && base != "You" {
				continue
			}
			prefix := ""
			if neg {
				prefix = "!"
			}
			if op, rhs, ok := splitPlayerCompareToken(qualifier); ok {
				if _, err := strconv.ParseInt(rhs, 10, 32); err != nil {
					body, found := c.SVars[rhs]
					if !found {
						if o := g.Obj(c.Source); o != nil && o.Face() != nil {
							body, found = o.Face().SVars[rhs]
						}
					}
					if !found {
						resolved = false
						break
					}
					var threshold int32
					if h != nil {
						threshold, ok = EvalCountOK(h, c, body)
					} else {
						threshold, ok = eval(c.Source, c.Controller, c.SVars, body)
					}
					if !ok {
						resolved = false
						break
					}
					clauses[i] = prefix + base + ".life" + op + strconv.FormatInt(int64(threshold), 10)
				}
				continue
			}
			if q, looksLikeX, ok := resolveControlsCountX(g, h, eval, c, qualifier); looksLikeX {
				if !ok {
					resolved = false
					break
				}
				clauses[i] = prefix + base + "." + q
			}
		}
		if resolved && MatchesPlayerSpecCtx(g, strings.Join(clauses, "+"), p, you, PlayerSpecCtx{
			Source:     c.Source,
			OpponentOf: c.Remembered,
			Replaced:   c.Repl.Player,
			Layers:     c.Layers,
		}) {
			return true
		}
	}
	return false
}

// playerEnchantedController returns the controller of the permanent this
// Aura/Equipment source is attached to, and whether that link exists. A
// missing source, an unattached source, or a bearer that has left the game
// fails closed. A player-attached Aura has no permanent bearer, so it does
// not satisfy this distinct EnchantedController property.
func playerEnchantedController(g *state.Game, source state.ObjID) (state.PlayerID, bool) {
	o := g.Obj(source)
	if o == nil || o.AttachedTo == 0 {
		return 0, false
	}
	bearer := g.Obj(o.AttachedTo)
	if bearer == nil {
		return 0, false
	}
	return bearer.Controller, true
}

// splitPlayerCountCompare parses Forge's player-counter qualifier
// counters_<CMP><n>_<KIND> (e.g. counters_EQ0_Contract). It mirrors the
// object-side counters_ predicate's grammar so the player and object
// spellings cannot drift; an unknown <CMP>, a missing/empty KIND or a
// non-integer RHS fails closed (a resolver-bearing RHS is not carried on the
// player side, so a symbolic RHS is simply unrecognised).
func splitPlayerCountCompare(s string) (string, int32, string, bool) {
	rest, ok := strings.CutPrefix(s, "counters_")
	if !ok || len(rest) < 4 {
		return "", 0, "", false
	}
	op := rest[:2]
	numStr, kind, okSplit := strings.Cut(rest[2:], "_")
	if !okSplit || kind == "" {
		return "", 0, "", false
	}
	n, err := strconv.Atoi(numStr)
	if err != nil {
		return "", 0, "", false
	}
	switch CmpOpOf(op) {
	case CmpGE, CmpGT, CmpEQ, CmpLE, CmpLT:
		return op, int32(n), kind, true
	}
	return "", 0, "", false
}

func playerCompare(have int32, op string, want int32) bool {
	switch CmpOpOf(op) {
	case CmpGE:
		return have >= want
	case CmpGT:
		return have > want
	case CmpEQ:
		return have == want
	case CmpLE:
		return have <= want
	case CmpLT:
		return have < want
	}
	return false
}

var isBarePlayerPropertySet = state.NewNameSet(
	"IsRemembered",
	"Chosen",
	"ChosenPlayer",
	"IsCorrupted",
)

var matchesPlayerSingleSpecKeys = state.NewNameSet("CardOwner", "Owner", "IsRemembered", "EnchantedBy", "IsTriggerRemembered")

// playerInnerSourceFree is the set of negated (inner) player qualifiers that
// evaluate with NO source object bound. EnchantedBy is the one: a source-less
// read keeps the any-enchantment scan (see its arm in
// matchesPlayerSingleSpec). Every other negatable qualifier (CardOwner, Owner,
// IsRemembered) reads the source object, so the negInner branch fails it
// closed when no source is bound; IsTriggerRemembered reads the delayed
// registration's capture instead, gated on DelayedRemembered. A new
// source-free qualifier adds one entry here rather than another inline
// literal test.
var playerInnerSourceFree = state.NewNameSet("EnchantedBy")

type matchesPlayerClauseCtxCode uint16

const (
	matchesPlayerClauseCtxIsCorrupted matchesPlayerClauseCtxCode = iota + 1
	matchesPlayerClauseCtxRememberedOrChosen
)

var matchesPlayerClauseCtxCodes = state.NewStrCodes(
	state.StrEntry[matchesPlayerClauseCtxCode]{Key: "IsCorrupted", Val: matchesPlayerClauseCtxIsCorrupted},
	state.StrEntry[matchesPlayerClauseCtxCode]{Key: "IsRemembered", Val: matchesPlayerClauseCtxRememberedOrChosen},
	state.StrEntry[matchesPlayerClauseCtxCode]{Key: "Chosen", Val: matchesPlayerClauseCtxRememberedOrChosen},
	state.StrEntry[matchesPlayerClauseCtxCode]{Key: "ChosenPlayer", Val: matchesPlayerClauseCtxRememberedOrChosen},
)

type playerSpecBaseCode uint16

const (
	playerSpecBasePlayer playerSpecBaseCode = iota + 1
	playerSpecBaseYou
	playerSpecBaseOpponent
)

var playerSpecBaseCodes = state.NewStrCodes(
	state.StrEntry[playerSpecBaseCode]{Key: "Player", Val: playerSpecBasePlayer},
	state.StrEntry[playerSpecBaseCode]{Key: "Any", Val: playerSpecBasePlayer},
	state.StrEntry[playerSpecBaseCode]{Key: "You", Val: playerSpecBaseYou},
	state.StrEntry[playerSpecBaseCode]{Key: "Opponent", Val: playerSpecBaseOpponent},
	state.StrEntry[playerSpecBaseCode]{Key: "Other", Val: playerSpecBaseOpponent},
)

type playerSpecQualifierCode uint16

const (
	playerSpecQualifierOpponentOfRemembered playerSpecQualifierCode = iota + 1
	playerSpecQualifierIsCorrupted
	playerSpecQualifierYou
	playerSpecQualifierOpponent
	playerSpecQualifierActive
	playerSpecQualifierNonActive
	playerSpecQualifierIsMonarch
	playerSpecQualifierMaxSpeed
	playerSpecQualifierEnchantedBy
	playerSpecQualifierEnchantedController
	playerSpecQualifierDescended
	playerSpecQualifierTriggeredDefendingPlayer
	playerSpecQualifierAttackedYouTheirCurrentTurn
	playerSpecQualifierAttackedYouCtrlPlaneswalkerTheirCurrentTurn
	playerSpecQualifierOpponentOfReplaced
	playerSpecQualifierIsTriggerRemembered
	playerSpecQualifierAttackedYouTheirLastTurn
	playerSpecQualifierOpponentToActive
	playerSpecQualifierMoreCreaturesThanActive
	playerSpecQualifierMoreLandsThanActive
	playerSpecQualifierMoreCardsInHandThanActive
	playerSpecQualifierMoreLifeThanActive
	playerSpecQualifierFewerCreaturesInYardThanActive
	playerSpecQualifierWasDealtDamageThisTurn
	playerSpecQualifierAttackedBySourceThisTurn
)

var playerSpecQualifierCodes = state.NewStrCodes(
	state.StrEntry[playerSpecQualifierCode]{Key: "OpponentOf Remembered", Val: playerSpecQualifierOpponentOfRemembered},
	state.StrEntry[playerSpecQualifierCode]{Key: "OpponentOf ReplacedPlayer", Val: playerSpecQualifierOpponentOfReplaced},
	state.StrEntry[playerSpecQualifierCode]{Key: "IsCorrupted", Val: playerSpecQualifierIsCorrupted},
	state.StrEntry[playerSpecQualifierCode]{Key: "You", Val: playerSpecQualifierYou},
	// YourTeam is Forge's PlayerProperty YourTeam (sameTeam). gorge models no
	// teams, so a player's team is that player alone and the reading is You
	// (engine/rules/turn.go). A future team mode changes it here.
	state.StrEntry[playerSpecQualifierCode]{Key: "YourTeam", Val: playerSpecQualifierYou},
	state.StrEntry[playerSpecQualifierCode]{Key: "Opponent", Val: playerSpecQualifierOpponent},
	state.StrEntry[playerSpecQualifierCode]{Key: "Other", Val: playerSpecQualifierOpponent},
	state.StrEntry[playerSpecQualifierCode]{Key: "Active", Val: playerSpecQualifierActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "NonActive", Val: playerSpecQualifierNonActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "isMonarch", Val: playerSpecQualifierIsMonarch},
	state.StrEntry[playerSpecQualifierCode]{Key: "MaxSpeed", Val: playerSpecQualifierMaxSpeed},
	state.StrEntry[playerSpecQualifierCode]{Key: "EnchantedBy", Val: playerSpecQualifierEnchantedBy},
	state.StrEntry[playerSpecQualifierCode]{Key: "EnchantedController", Val: playerSpecQualifierEnchantedController},
	state.StrEntry[playerSpecQualifierCode]{Key: "descended", Val: playerSpecQualifierDescended},
	state.StrEntry[playerSpecQualifierCode]{Key: "TriggeredDefendingPlayer", Val: playerSpecQualifierTriggeredDefendingPlayer},
	state.StrEntry[playerSpecQualifierCode]{Key: "attackedYouTheirCurrentTurn", Val: playerSpecQualifierAttackedYouTheirCurrentTurn},
	state.StrEntry[playerSpecQualifierCode]{Key: "attackedYouCtrlTheirCurrentTurn_Planeswalker", Val: playerSpecQualifierAttackedYouCtrlPlaneswalkerTheirCurrentTurn},
	state.StrEntry[playerSpecQualifierCode]{Key: "IsTriggerRemembered", Val: playerSpecQualifierIsTriggerRemembered},
	state.StrEntry[playerSpecQualifierCode]{Key: "attackedBySourceThisTurn", Val: playerSpecQualifierAttackedBySourceThisTurn},
	state.StrEntry[playerSpecQualifierCode]{Key: "attackedYouTheirLastTurn", Val: playerSpecQualifierAttackedYouTheirLastTurn},
	state.StrEntry[playerSpecQualifierCode]{Key: "OpponentToActive", Val: playerSpecQualifierOpponentToActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "withMoreCreaturesThanActive", Val: playerSpecQualifierMoreCreaturesThanActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "withMoreLandsThanActive", Val: playerSpecQualifierMoreLandsThanActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "hasMoreCardsInHandThanActive", Val: playerSpecQualifierMoreCardsInHandThanActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "hasMoreLifeThanActive", Val: playerSpecQualifierMoreLifeThanActive},
	state.StrEntry[playerSpecQualifierCode]{Key: "hasFewerCreaturesInYardThanActive", Val: playerSpecQualifierFewerCreaturesInYardThanActive},
)

type playerHasMostCode uint16

const (
	playerHasMostLife playerHasMostCode = iota + 1
	playerHasMostCardsInHand
)

var playerHasMostCodes = state.NewStrCodes(
	state.StrEntry[playerHasMostCode]{Key: "Life", Val: playerHasMostLife},
	state.StrEntry[playerHasMostCode]{Key: "CardsInHand", Val: playerHasMostCardsInHand},
)

// SplitDefenderSpec splits an attacked-defender spec -- a trigger's Attacked$
// or AttackedTarget$ comma list -- into its player alternatives and its
// permanent alternatives (every alternative that is not player grammar: a
// Planeswalker./Battle spec, or the trigger's own permanent as
// Card.EffectSource/Card.Self), each re-joined with commas in their original
// order; either may be "". CR 508.3a/508.3e: a player alternative is about
// an attack on that player, a permanent alternative about an attack on that
// planeswalker or battle, so a DeclareAttackers event for a planeswalker or
// battle is matched only by the permanent half and a player event only by
// the player half.
func SplitDefenderSpec(spec string) (players, permanents string) {
	// Split exactly as the filter grammar does: a comma inside a
	// named<Name>/notnamed<Name> argument is part of the name, not an
	// alternative boundary.
	for alt := range filterAlternatives(spec) {
		alt = strings.TrimSpace(alt)
		if alt == "" {
			continue
		}
		if defenderAltIsPlayer(alt) {
			players = joinAlt(players, alt)
		} else {
			permanents = joinAlt(permanents, alt)
		}
	}
	return players, permanents
}

// defenderAltIsPlayer reports whether one attacked-defender alternative is a
// player spec rather than a permanent one. The player grammar's bases
// (Player/Any/You/Opponent/Other), its bare property spellings and its bare
// qualifiers are player alternatives; every other alternative is a card spec
// -- Planeswalker.*, Battle, and Card.EffectSource/Card.Self (the trigger's
// own permanent, which an attack on that permanent must still match).
func defenderAltIsPlayer(alt string) bool {
	first, _, _ := strings.Cut(alt, "+")
	clause := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(first), "!"))
	base, _, qualified := strings.Cut(clause, ".")
	if qualified {
		return playerSpecBaseCodes.Code(base) != 0
	}
	return playerSpecBaseCodes.Code(base) != 0 ||
		isBarePlayerProperty(base) ||
		playerSpecQualifierCodes.Code(base) != 0
}

func joinAlt(list, alt string) string {
	if list == "" {
		return alt
	}
	return list + "," + alt
}

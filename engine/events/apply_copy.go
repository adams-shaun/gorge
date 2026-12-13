// Event folds for copies and face state: StackCopy, Mutate, tokens, clones, face-up/down transitions.
//
// Split out of engine/events/apply.go: code moved verbatim, no behaviour
// change. Each fold function is the body of the matching case in
// Apply (g, e) switch; see apply.go for the dispatch.
package events

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// foldMutate folds Kind Mutate into state.
func foldMutate(g *state.Game, e *Event) {
	// CR 702.140d: a mutate-spell resolution merges the mutating card's
	// card into the target permanent. Obj is the surviving target, IDs[0]
	// the mutating card's object (the resolving spell), Text "top"/"under"
	// the placement choice and Amount the mutated count to add. The
	// survivor's Card/FaceIdx always describe the TOP card; every
	// under-card lands in MergedCards, top-of-pile first, its object
	// parked in ZCeased (no membership list, so no battlefield scan sees
	// it as a second permanent). Token status travels with the components
	// (CR 730.2d: a merged permanent is a token only if its topmost
	// component is one): a top merge gives the pile the mutating object's
	// status and the demoted component the pile's old one. A mutating spell
	// COPY is a token component wherever it lands (CR 608.3f, 707.10f). The
	// Move fold ceases a token component with the pile instead of moving it
	// to the pile's destination. Nothing here reads a map or the clock, so
	// a log-only replay rebuilds the identical pile.
	survivor := g.Obj(e.Obj)
	if len(e.IDs) == 0 || survivor == nil || survivor.Card == nil ||
		survivor.Zone != state.ZBattlefield || e.Text == "" {
		return
	}
	src := g.Obj(e.IDs[0])
	if src == nil || src.Card == nil {
		return
	}
	srcCard, srcFace := src.Card, src.FaceIdx
	if e.Text == "top" {
		// The survivor's current top card becomes an under-card. Its own
		// card needs a parked object to move to a graveyard when the pile
		// dies, and the survivor's ID must keep naming the pile, so mint
		// one for the demoted card. Snapshot before AddObject (it may
		// reallocate g.Objs).
		oldCard, oldFace, owner := survivor.Card, survivor.FaceIdx, survivor.Owner
		// Both token tests ride the snapshot too: the statuses are exchanged
		// with the cards.
		wasToken, srcIsToken := survivor.IsToken, src.IsToken || src.IsCopy
		srcBasis, srcBack, srcNonLegendary := src.CopyFace, src.CopyFaceBack, src.CopyNonLegendary
		parked := g.AddObject(oldCard, owner)
		parked.Zone = state.ZCeased
		parked.IsToken = wasToken
		parkedID := parked.ID
		survivor = g.Obj(e.Obj)
		if survivor == nil {
			return
		}
		survivor.SetCard(srcCard, srcFace)
		// CR 730.2d: the pile is a token exactly when its new top is. A pile
		// topped by a real card must shed both marks, or engine/rules/sba.go's
		// ceaseDeadTokens would cease the card in the graveyard.
		survivor.IsToken, survivor.IsCopy = srcIsToken, false
		mutateTopCopiable(survivor, srcBasis, srcBack, srcNonLegendary)
		// The cards changed objects: the survivor's ID now carries the
		// mutating card and parkedID the demoted one. A commander's
		// designation is an attribute of the card (CR 903.3), so a
		// Commanders entry follows its card: the mutating spell's ID to the
		// survivor's, the survivor's old ID to parkedID.
		for p := range g.Players {
			for k, c := range g.Players[p].Commanders {
				switch c {
				case e.Obj:
					g.Players[p].Commanders[k] = parkedID
				case src.ID:
					g.Players[p].Commanders[k] = e.Obj
				}
			}
		}
		under := state.MergedCard{Obj: parkedID, Card: oldCard, FaceIdx: oldFace}
		survivor.MergedCards = append([]state.MergedCard{under}, survivor.MergedCards...)
		// The mutating spell's object is now redundant (its card data was
		// copied onto the survivor), so park it in ZCeased without adding
		// it to the pile: moving it to a graveyard later would duplicate
		// the top card.
		Move(g, src.ID, src.Zone, state.ZCeased)
	} else {
		// The mutating card goes under the target: park its object and
		// stack it beneath the survivor's existing cards (top-of-pile
		// first, so the newest under-card goes last).
		Move(g, src.ID, src.Zone, state.ZCeased)
		if c := g.Obj(e.IDs[0]); c != nil && c.IsCopy {
			c.IsToken, c.IsCopy = true, false // CR 608.3f
		}
		survivor = g.Obj(e.Obj)
		if survivor == nil {
			return
		}
		survivor.MergedCards = append(survivor.MergedCards, state.MergedCard{Obj: e.IDs[0], Card: srcCard, FaceIdx: srcFace})
		markCloneLayersBeforeMerge(survivor)
	}
	survivor.TimesMutated += e.Amount
}

// markCloneLayersBeforeMerge marks every copy effect on a pile something just
// merged under as older than that merge (CR 730.2a's timestamp): they keep
// applying to it, but do not cover the abilities of the components
// (state.Object.CopiedSinceMerge).
func markCloneLayersBeforeMerge(o *state.Object) {
	o.CloneLayers = slices.Clone(o.CloneLayers)
	for i := range o.CloneLayers {
		o.CloneLayers[i].BeforeMerge = true
	}
}

// EpicSpellCopyText marks a StackCopy whose source is a resolved Epic
// spell's snapshot off the stack (CR 702.50a; kw:Epic's upkeep body,
// engine/cards/kw_epic.go -> engine/effects/copy.go's Defined$ Self arm).
// A card spell's resolvability lives on its face (Face().SpellAbility), so
// the resolved card is still a complete spell and the ordinary StackCopy
// field reads mint its stack copy.
const EpicSpellCopyText = "epic spell copy"

// foldStackCopy folds Kind StackCopy into state.
func foldStackCopy(g *state.Game, e *Event) {
	if !validPlayer(g, e.Player) {
		return
	}
	src := g.Obj(e.Obj)
	if e.Text == "copy card for play" {
		// Cipher's CopyCard$ True on Play: mint a copy of the encoded
		// card in the temporary library holding zone. The cast flow
		// then moves this copy onto the stack. The event, rather than
		// the rules caller, owns the mutation so replay derives its ID.
		if src == nil || src.Face() == nil {
			return
		}
		card, faceIdx := src.Card, src.FaceIdx
		o := g.AddObject(card, e.Player)
		o.SetFaceIdx(faceIdx)
		o.IsCopy = true
		return
	}
	// The snapshot arm copies a spell that is no longer on the stack: only an
	// object that is still a complete spell (its card, a face that resolves
	// as one) admits it, fail-closed -- a plain card or a ceased ability
	// never mints.
	snapshot := src != nil && src.Zone != state.ZStack && e.Text == EpicSpellCopyText
	if snapshot && (src.Card == nil || src.Face() == nil || src.Face().SpellAbility() == nil) {
		return
	}
	if src == nil || (src.Zone != state.ZStack && !snapshot) {
		return
	}
	// Snapshot everything read from src into locals before AddObject:
	// AddObject appends to g.Objs and may reallocate its backing array,
	// and src is a pointer into that array (g.Obj returns &g.Objs[id-1])
	// -- so a *src field read after AddObject would come from whatever
	// the old backing array still holds, not necessarily kept in sync
	// with the live object src names. Correct today only because
	// nothing between AddObject and the reads below mutates src; this
	// is the engine's one mutation path, so it does not get to rely on
	// that happening to remain true.
	card, faceIdx, ability, source := src.Card, src.FaceIdx, src.Ability, src.Source
	// The as-cast battlefield is immutable, so the copy shares the pointer: it
	// answers "as you cast this spell" with the ORIGINAL cast's facts.
	castBattlefield := src.CastBattlefield
	stackKind, stackKindKnown := src.StackKind, src.StackKindKnown
	// A copied ability has the original's source as it stood at the push
	// (CR 707.10): a source that left and came back since is a new object
	// to the copy too (CR 400.7), so the push stamp is inherited, not
	// re-taken from the source as it is now.
	pushStamped, pushOnBF := src.PushSourceStamped, src.PushSourceOnBattlefield
	pushInc, pushZoneGen, pushZone := src.PushSourceIncarnation, src.PushSourceZoneGen, src.PushSourceZone
	pushMonarchSeq := src.PushMonarchSeq
	emblemSource := src.EmblemSource // a copy has the original's source (CR 707.10b)
	// A copy resolves the same compiled SA, so it reads the same owning face.
	abilityFace, gainedFrom := src.AbilityFace, src.GainedFrom
	copyNonLegendary := src.CopyNonLegendary
	// A copy of a spell copies the card as it stands, and with it the runtime
	// SVars its cast wrote (Forge copies the host card's SVars): First
	// Contact's cast-time Count$YouCastThisGame store is read by the copy as
	// the original's. Deep-copied so the two stay independent. This is a
	// deliberate choice of Forge's reading over the CR-literal one (CR 707.10: a
	// copy is never cast, so it would never be "the first spell you've cast").
	runtimeSVars := maps.Clone(src.RuntimeSVars)
	copyLoyalty, copyLoyaltySet := src.CopyLoyalty, src.CopyLoyaltySet
	// The copy inherits the original's CastFlags -- a copy of a fused,
	// bestowed or kicked spell resolves as one -- EXCEPT the cast
	// provenance a later reader turns into an "if you cast it"
	// obligation. A copy is put on the stack, not cast (CR 707.10), so
	// state.CastProvenanceFlags is stripped here, at the mint: the copy
	// resolves, Move turns it into a token and clears IsCopy, and
	// engine/rules/altcast.go's battlefield-entry hook has no IsCopy left to
	// tell a never-cast token from the real cast.
	//
	// A gift promise is not provenance but a paid additional cost (CR 702.174a),
	// which a copy copies with every other decision made for the spell (CR
	// 707.10): the copy keeps the promise and its receiver, so its gift is given
	// as it resolves and its Count$PromisedGift targets are asked for.
	x, castFlags := src.X, src.CastFlags&^(state.CastProvenanceFlags&^state.FlagPromisedGift)
	giftTo := src.GiftPromisedTo
	// A copy of a spell is a copy of the card as it stands, perpetual
	// intensity included: "this spell's intensity" reads the same on both.
	intensity := src.Intensity
	// Teamwork's "cast using teamwork" (CR 702.194b) is whether the player who
	// cast the spell declared the intention as they cast it; a copy is never
	// cast (CR 707.10), so it neither inherits the paid boolean nor the flag.
	// This is dirac's copySpell reading too (dirac/kw_teamwork.go).
	castFlags &^= state.FlagTeamworkPaid
	// CR 708.4: a stack COPY of a face-down (morph-family) spell stays
	// face down. The original's stack marker was folded by the MoveZone
	// branch above from the face-down entry Counter, but a copy is minted
	// by AddObject and never passes through that fold -- so derive the
	// face-down status from the morph-family cast flags it inherits (the
	// same family engine/rules/resolution.go's entry hook re-carries). The flags
	// are read here, before AddObject may reallocate g.Objs. An ordinary
	// (face-up) spell carries none of these bits, so its copy stays
	// unmarked and the view's redaction (engine/view/view.go stackViews) is
	// unchanged for it. Cloaked mirrors the Disguise entry's marker so a
	// copied disguised spell keeps the same state bit the cloak machinery
	// reads.
	morphFlags := castFlags & (state.FlagMorphed | state.FlagMegamorphed | state.FlagDisguised)
	// Deep-copy, never alias: the copy's Targets/Remembered must be
	// able to change independently of the original's once both sit on
	// the stack.
	targets := append([]state.Target(nil), src.Targets...)
	// The copy targets the same incarnations its original did (CR 707.10:
	// a copy copies the original's targets; a target that has since become
	// a new object, CR 400.7, is illegal for the copy too).
	stamps := append([]state.TargetStamp(nil), src.TargetStamps...)
	// CR 707.10: the chain's announced targets are copied the same way.
	subTargets := append([]state.Target(nil), src.SubTargets...)
	remembered := append([]state.Target(nil), src.Remembered...)
	// CR 707.10: the announced division is a decision made for the spell,
	// so the copy carries it; positional with Targets (CR 115.7f).
	division := append([]int32(nil), src.Division...)
	// Mode announcements are copiable characteristics (CR 707.10): a
	// modal copy must resolve the same chosen modes, not ask for new ones.
	chosenModes := state.CloneChosenModes(src.ChosenModes)
	// A DefinedTarget$ copy names its own targets (the StackCopy doc): the
	// event's IDs replace the inherited list with object targets. The
	// ids are not re-validated here beyond existence -- the copy's own CR
	// 608.2b resolution recheck judges legality, exactly as it does for
	// every other stack object's targets.
	if len(e.IDs) > 0 {
		targets = targets[:0]
		stamps = stamps[:0]
		for _, id := range e.IDs {
			if t := g.Obj(id); t != nil {
				targets = append(targets, state.Target{Obj: id})
				stamps = append(stamps, state.TargetStamp{Obj: id, Incarnation: t.Incarnation, ZoneGen: t.ZoneGen})
			}
		}
		if len(targets) != len(division) {
			division = nil
		}
	}

	o := g.AddObject(card, e.Player)
	Move(g, o.ID, state.ZLibrary, state.ZStack)
	o.SetFaceIdx(faceIdx)
	o.Intensity = intensity
	o.Ability, o.Source = ability, source
	o.RuntimeSVars = runtimeSVars
	o.CastBattlefield = castBattlefield
	o.StackKind, o.StackKindKnown = stackKind, stackKindKnown
	if pushStamped {
		o.PushSourceStamped, o.PushSourceOnBattlefield = true, pushOnBF
		o.PushSourceIncarnation, o.PushSourceZoneGen = pushInc, pushZoneGen
		o.PushSourceZone = pushZone
	}
	o.PushMonarchSeq = pushMonarchSeq
	o.EmblemSource = emblemSource
	o.AbilityFace, o.GainedFrom = abilityFace, gainedFrom
	o.Targets = targets
	o.SubTargets = subTargets
	if len(stamps) > 0 {
		o.TargetStamps = stamps
	}
	o.Remembered = remembered
	o.Division = division
	o.ChosenModes = chosenModes
	o.X, o.CastFlags, o.IsCopy = x, castFlags, true
	if castFlags&state.FlagPromisedGift != 0 {
		o.GiftPromisedTo = giftTo
	}
	// A copy was never cast (CR 707.10), so it carries no rider grants:
	// the Spell.MayPlaySource/AddsCounters provenance is a statement about
	// the original's cast, and FlagAddsCounters is stripped from castFlags
	// by CastProvenanceFlags above.
	o.ManaAddsCounterGrants = nil
	o.ManaAddsKeywordGrants = nil
	if morphFlags != 0 {
		o.FaceDown = true
		o.Cloaked = morphFlags&state.FlagDisguised != 0
		o.Manifested = false
	}
	// CR 707.10c: Amount is the creating CopySpellAbility's
	// MayChooseTarget$ discriminator (1 = true). It rides the event so the
	// permission travels with the COPY instance -- an external copier
	// (Mirari, Cloven Casting, Storm, Replicate) whose SA is not part of
	// the copied spell's own text still grants the election on replay,
	// and engine/effects/copy.go never has to reach into rules to ask.
	o.CopyMayChooseTarget = e.Amount == 1
	// The creating CopySpellAbility's rider payload (Counter, the
	// StackCopyCounter grammar): NonLegendary$ True strips the Legendary
	// supertype and SetLoyalty$ overrides the entry's starting loyalty
	// (Ob Nixilis, the Adversary's Casualty:X script). Both changed
	// characteristics are copiable: a later copy of this copy inherits
	// them even without its own payload (CR 707.2), the event's own
	// payload winning when present. Snapshot before AddObject, which may
	// reallocate g.Objs.
	if cc := ParseStackCopyCounter(e.Counter); cc.NonLegendary || cc.HasLoyalty {
		if cc.NonLegendary {
			o.CopyNonLegendary = true
		}
		if cc.HasLoyalty {
			o.CopyLoyalty, o.CopyLoyaltySet = cc.Loyalty, true
		}
	} else {
		o.CopyNonLegendary = copyNonLegendary
		if copyLoyaltySet {
			o.CopyLoyalty, o.CopyLoyaltySet = copyLoyalty, true
		}
	}
}

// foldPair folds Kind Pair into state.
func foldPair(g *state.Game, e *Event) {
	// CR 702.95: a Soulbond pairing. Obj is the pairing permanent and
	// IDs[0] its chosen partner; both fields are set reciprocally when
	// both are battlefield permanents. No IDs ends Obj's pairing.
	if len(e.IDs) > 0 {
		applyPair(g, e.Obj, e.IDs[0])
	} else if o := g.Obj(e.Obj); o != nil {
		endPairing(g, o)
	}
}

// foldCopyToken folds Kind CopyToken into state.
func foldCopyToken(g *state.Game, e *Event) {
	// DB$ CopyPermanent's mint (Flamerush Rider, Molten
	// Echoes, the populate family). Mirrors MyriadCopy's discipline: the
	// copy is the SOURCE CARD + face snapshot taken BEFORE AddObject
	// (which may reallocate g.Objs), the token's printed characteristics
	// are the copied card's, and the entry-state riders ride the Amount
	// bitmask so a replay derives the identical object. Like MyriadCopy
	// this only MINTS (in the untracked ZLibrary state AddObject leaves
	// it in); the caller follows with a genuine MoveZone so the entry is
	// an ordinary ChangesZone-matchable event. The AtEOT$ ExileCombat bit
	// (CopyTokenExileCombat) flags IsMyriad for old-log replay only: live
	// play exiles the copy by the delayed trigger copyAtEOTSide registers
	// (CR 511.2), not by a sweep. Totality like every case: a missing source or an invalid
	// player mints nothing.
	if !validPlayer(g, e.Player) {
		return
	}
	// A DefinedName$ copy has no battlefield source object: Text names a
	// card in the game's NameUniverse, resolved through the same
	// state.Game.NamedCard the effect's reach check used. The named-card
	// branch and the object branch share every line below, so the two mint
	// identically.
	var card *cards.Card
	var faceIdx uint8
	var basis *cards.Face
	var src *state.Object
	srcAtEOTTrigBody := ""
	if e.Obj == 0 {
		if e.Text == "" {
			return
		}
		card = g.NamedCard(e.Text)
		if card == nil {
			return
		}
	} else {
		src = g.Obj(e.Obj)
		if src == nil || src.Card == nil {
			return
		}
		card, faceIdx, basis = copyTokenBasis(src)
		srcAtEOTTrigBody = src.AtEOTTrigBody
	}
	o := g.AddObject(card, e.Player)
	tallyTokenCreated(g, e.Player)
	o.IsToken = true
	o.IsCopy = true
	o.SetFaceIdx(faceIdx)
	if basis != nil {
		o.SetCopyFace(basis)
		o.CopyFaceBack = copyTokenBack(src)
	}
	// CR 718.3c/d: a token copy of a prototyped permanent is also
	// prototyped. A named-card copy has no source, so it is not.
	if src != nil {
		o.CastFlags = src.CastFlags & state.FlagPrototype
	}
	// AtEOTTrig$ is a copiable value (CR 707.2): the mint's own body when
	// the copying spell carries one (Counter), else the source object's --
	// a token copy of an AtEOTTrig$ token still sacrifices itself at the
	// end step. See state.Object.AtEOTTrigBody. A named-card copy has no
	// source object, so only the spell's own body applies.
	o.AtEOTTrigBody = e.Counter
	if o.AtEOTTrigBody == "" {
		o.AtEOTTrigBody = srcAtEOTTrigBody
	}
	if e.Amount&CopyTokenTapped != 0 {
		o.Tapped = true
	}
	if e.Amount&CopyTokenAttacking != 0 {
		o.IsAttacking = true
		if len(e.IDs) > 0 {
			o.Attacking = state.PlayerID(e.IDs[0])
		}
	}
	if e.Amount&CopyTokenExileCombat != 0 {
		o.IsMyriad = true
	}
}

// faceDownCopyCard is the card a token copy of a face-down permanent is
// minted on: one empty face (no name, no types, no text), never written. Its
// characteristics come from the token's CopyFace. One shared pointer, so a
// live game and its log-only replay hold the identical Card.
var faceDownCopyCard = &cards.Card{Faces: []*cards.Face{{SVars: map[string]string{}}}}

// copyTokenBasis is what a token copy of src is minted from (CR 707.2,
// 707.3): its card and face index, plus a private value copy of src's
// layer-1 copy basis when src is itself copying something (nil otherwise,
// so a token copy of an ordinary permanent reads its printed face exactly as
// before). A face-down src is copied as its face-down characteristic set
// (CR 708.2a) over faceDownCopyCard, so the face-up token never carries the
// hidden card (a projection reads a token's printed name off its Card). Read
// before AddObject, which may reallocate g.Objs.
func copyTokenBasis(src *state.Object) (*cards.Card, uint8, *cards.Face) {
	if src.CopiesFaceDown() {
		return faceDownCopyCard, 0, src.CopiableFace()
	}
	if src.CopyFace == nil {
		return src.Card, src.FaceIdx, nil
	}
	cf := *src.CopyFace
	return src.Card, src.FaceIdx, &cf
}

// copyTokenBack is the edited other face a token copy of src carries when src
// is a double-faced token with exceptions (CR 707.8a): a private value copy.
func copyTokenBack(src *state.Object) *cards.Face {
	if src == nil || src.CopyFaceBack == nil || src.CopiesFaceDown() {
		return nil
	}
	bf := *src.CopyFaceBack
	return &bf
}

// foldCardToken folds Kind CardToken into state.
func foldCardToken(g *state.Game, e *Event) {
	// A battlefield token that is a copy of the CARD object Obj names
	// (encore's "create a token copy" per opponent). Mirrors StackCopy's
	// snapshot discipline: every read from src is taken into a local
	// BEFORE AddObject, because AddObject may reallocate g.Objs and a
	// src pointer read after it would read the old backing array.
	// Totality like every case: a missing source (already ceased to
	// exist) or an invalid player mints nothing.
	if !validPlayer(g, e.Player) {
		return
	}
	src := g.Obj(e.Obj)
	if src == nil || src.Card == nil {
		return
	}
	card, faceIdx := src.Card, src.FaceIdx
	o := g.AddObject(card, e.Player)
	tallyTokenCreated(g, e.Player)
	o.IsToken = true
	// A token copy is a copy (CR 707.10a): the IsCopy mark the CopyToken
	// and MyriadCopy mints carry, so the copy-of-a-card filters and the
	// kernel's copy-token projection read it identically.
	o.IsCopy = true
	o.SetFaceIdx(faceIdx)
	Move(g, o.ID, state.ZLibrary, state.ZBattlefield)
	applyEntryCounterPairs(o, e.Pairs)
	// Encore encodes its required defender as seat+1; zero remains the
	// ordinary CardToken shape. The current turn is folded here so replay
	// reconstructs the same one-turn attack requirement.
	if e.Amount > 0 {
		defender := state.PlayerID(e.Amount - 1)
		if validPlayer(g, defender) {
			o.EncoreAttackTurn = g.Turn
			o.EncoreAttackDefender = defender
		}
	}
}

// foldTokenCreate folds Kind TokenCreate into state.
func foldTokenCreate(g *state.Game, e *Event) {
	if !validPlayer(g, e.Player) {
		return
	}
	def, ok := g.Tokens[e.Text]
	if !ok || def == nil {
		return
	}
	o := g.AddObject(def, e.Player)
	tallyTokenCreated(g, e.Player)
	o.IsToken = true
	Move(g, o.ID, state.ZLibrary, state.ZBattlefield)
	applyEntryCounterPairs(o, e.Pairs)
}

// foldCloneStatic folds Kind CloneStatic into state.
func foldCloneStatic(g *state.Game, e *Event) {
	if o := g.Obj(e.Obj); o != nil && o.CopyFace != nil {
		if statics, ok := cards.ParseStaticLines(e.Text); ok {
			face := *o.CopyFace
			face.Statics = append(append([]cards.Static(nil), face.Statics...), statics...)
			o.SetCopyFace(&face)
		}
	}
}

// mutateTopCopiable gives a top-merged pile its new top component's own
// copiable values (CR 730.2a): the merged permanent has only its topmost
// component's characteristics, and that is itself a copiable effect whose
// timestamp is the moment the objects merged (CR 613.2, 613.7). Every copy
// effect applied to the pile before the merge therefore loses the layer-1
// timestamp order: its locked CloneLayers are dropped (it keeps applying,
// CR 730.2c, but can no longer win) and the new top's copy basis, including
// its non-legendary rider, replaces the demoted top's. TokenBasis becomes the
// basis a later clear of those superseded layers restores, so ending one of
// those effects cannot bring its face back.
func mutateTopCopiable(o *state.Object, basis, back *cards.Face, nonLegendary bool) {
	o.CopyNonLegendary = nonLegendary
	o.CloneLayers = nil
	o.CopyGainThisAbility = false
	o.SetCopyFace(basis)
	o.CopyFaceBack = back
	o.TokenBasis, o.TokenBasisBack = basis, back
	o.TokenBasisSaved = basis != nil || back != nil
}

// foldClonePermanent folds Kind ClonePermanent into state.
func foldClonePermanent(g *state.Game, e *Event) {
	// CR 613.1a's layer-1 copy basis (DB$ Clone, api:Clone). Obj is the
	// object that becomes the copy and IDs[0] the object copied from; an
	// empty or zero id CLEARS the basis. The synthetic face is a value
	// copy of the source's COPIABLE face (state.Object.CopiableFace) taken
	// here, inside Apply, so a replay derives the identical characteristics
	// from the same event. The copy effect's exceptions follow as a
	// CopyExcept event (copy_except.go) that edits this basis. NewName$ rides
	// Text and the GainThisAbility$ rider rides Counter.
	o := g.Obj(e.Obj)
	if o == nil {
		return
	}
	if e.Counter != "chosen-name" && (len(e.IDs) == 0 || e.IDs[0] == 0) {
		if e.Text != "" && rebaseCloneLayers(o, e.Text) {
			return
		}
		o.CloneLayers = nil
		// a token copy goes back to the copy it was created as, its own
		// copiable values (CR 707.2), not to the printed card it was minted on
		o.SetCopyFace(o.TokenBasis)
		o.CopyFaceBack = o.TokenBasisBack
		o.CastFlags &^= state.FlagPrototype
		o.CopyGainThisAbility = false
		return
	}
	var face *cards.Face
	var src *state.Object
	if e.Counter == "chosen-name" {
		// The chosen name may be a back face's or an alternative name
		// (CR 201.4b-f): copy THAT face.
		if i, j, ok := g.NameUniverse.FaceByName(e.Text); ok {
			face = g.NameUniverse.Card(i).Faces[j]
		} else if card := g.NamedCard(e.Text); card != nil && len(card.Faces) > 0 {
			// A game may carry the compiled corpus as NamedCorpus instead of
			// the NameCard universe (the oracle harness does). The name a
			// chosen-name copy names is the same immutable card there.
			face = card.Faces[0]
		}
	} else if src = g.Obj(e.IDs[0]); src != nil {
		face = src.CopiableFace()
		// CR 707.2: a copy of an object's LAST KNOWN INFORMATION (Defined$
		// RememberedLKI, TriggeredTargetLKICopy) reads the copiable values it
		// had on the battlefield. Leaving the battlefield clears CopyFace
		// (CR 400.7) and keeps the old basis in LeftCopyFace, so the printed
		// face alone would drop a chosen P/T, type or keyword (Identity Thief
		// copying a Primal Clay that chose 3/3 must be 3/3, not */*). Only the
		// effect asks for it (e.From == ZBattlefield, set by effClone for an
		// LKI Defined$): a copy of a card in a graveyard or exile reads the
		// printed values (CR 400.7), never the last battlefield copy.
		if e.From == state.ZBattlefield && src.CopyFace == nil && src.Zone != state.ZBattlefield && src.LeftCopyFace != nil {
			face = src.LeftCopyFace
		}
	}
	if face == nil {
		return
	}
	sf := *face
	if e.Counter != "chosen-name" && e.Text != "" {
		sf.Name = e.Text
	}
	// GainThisAbility$ True: "...except it has this ability". New
	// events carry a one-based index of the resolving ability, or -- for
	// a DB$/SVar-under-trigger body whose root is a TRIGGER -- of the
	// resolving trigger (Counter "gain-this-trigger"); old events without
	// one retain their original whole-list replay semantics. The
	// original face's SVar table is still merged to retain references used
	// by the granted ability.
	// gainThisFace names the face Amount indexes: the current face, or (the
	// face changed while the ability waited, CR 707.9b with 113.7a) the
	// locked layer or printed face the resolving ability came from.
	if of, gainTrigger, gain := gainThisFace(o, e.Counter); gain {
		if of != nil {
			var gainedTrigger *cards.Trigger
			var gainedAbilities []*cards.SA
			if gainTrigger {
				// Amount is a one-based index into the become object's face
				// TRIGGERS: Forge appends exactly root.getTrigger().copy(...),
				// so the copy keeps the recurring trigger that makes a
				// recurring Copy carrier recur.
				if e.Amount > 0 && int(e.Amount) <= len(of.Triggers) {
					t := of.Triggers[e.Amount-1]
					sf.Triggers = append(append([]cards.Trigger(nil), sf.Triggers...), t)
					gainedTrigger = &t
				}
			} else if e.Amount > 0 && int(e.Amount) <= len(of.Abilities) {
				// Amount is a one-based index into the become object's face
				// abilities. Zero retains the legacy whole-list form for old
				// logs; new Clone effects identify the resolving ability.
				gained := of.Abilities[e.Amount-1]
				gainedAbilities = append(gainedAbilities, gained)
				sf.Abilities = append(append([]*cards.SA(nil), sf.Abilities...), gained)
			} else if e.Amount == 0 && len(of.Abilities) > 0 {
				gainedAbilities = append(gainedAbilities, of.Abilities...)
				sf.Abilities = append(append([]*cards.SA(nil), sf.Abilities...), of.Abilities...)
			}
			if len(of.SVars) > 0 {
				merged := make(map[string]string, len(sf.SVars)+len(of.SVars))
				for k, v := range sf.SVars {
					merged[k] = v
				}
				// The copy basis wins a name collision. of is the become
				// object's CURRENT face, which for a recurring Clone
				// carrier is itself a copy (CR 707.3) carrying the
				// previous copy's SVars; merging those over sf would let a
				// stale table shadow the newly copied face's same-named
				// SVar. Measured: Cryptoplasm copying Snooping Newsie and
				// then Xerex Strobe-Knight carried Snooping Newsie's
				// SVar:X (Count$ValidGraveyard ...DifferentCardManaCost)
				// over Xerex's Count$ThisTurnCast_Card.YouCtrl, so the
				// copied "{T}: create a Knight" ability's "activate only
				// if you've cast two or more spells this turn" gate read
				// the wrong body and offered an activation not unlocked
				// (tail-34 pair 5). The explicit AddSVars$ grant still
				// overrides: its CopyExcept fold runs after this one.
				for k, v := range of.SVars {
					if _, ok := merged[k]; !ok {
						merged[k] = v
					}
				}
				// The GAINED ability/trigger is the OTHER direction: its
				// body is the become object's own, so a name it reads must
				// resolve to the become face's value even when the copied
				// face defines the same name. Re-apply exactly those names
				// (never the whole table: the copied Xerex Strobe-Knight's
				// activation gate still owns its own X). Measured: Lazav,
				// the Multifarious and Likeness Looter's gained "{X}:
				// Clone" keeps SVar:X = Count$xPaid, so its cmcEQX target
				// filter must read the announced X, not the copied
				// Snooping Newsie's graveyard count.
				reapplyGainedSVars(merged, of.SVars, gainedTrigger, gainedAbilities)
				sf.SVars = merged
			}
		}
		o.CopyGainThisAbility = true
	} else {
		o.CopyGainThisAbility = false
	}
	// A Clone's conditional keyword rider (CloneParams.IfNew; Flesh
	// Duplicate's "vanishing 3 if that creature doesn't have vanishing",
	// CR 707.9b) rides Counter's "ifnew " payload, the lines semicolon-
	// joined. The condition was evaluated at resolution against the source's
	// printed face; the fold applies the granted lines' expansion onto the
	// copy basis face, so a replay rebuilds the identical face and every
	// downstream reader -- the entry counter fold, the trigger walk, the
	// keyword census -- sees a printed-shaped face. The compile whitelist
	// (effects/cloneETBShapeOK) admits only heads cards can expand, so the
	// false return is a defensive skip.
	if kw, ok := strings.CutPrefix(e.Counter, "ifnew "); ok {
		// sf is a SHALLOW value copy: for a plain battlefield creature its
		// Face backing fields -- SVars, Keywords, Triggers, Repls -- alias
		// the copied template's face, which for a printed card is the
		// SHARED corpus face (engine/state/object.go returns o.Card.Faces[i]).
		// ApplyKeywordExpansion appends to Keywords/Triggers/Repls and
		// setSVar writes the SVars map it binds from, so without a copy
		// the expansion would mutate the process-global corpus face --
		// cross-match contamination on a live server, and a latent
		// concurrent-map race on the shared cards.SharedCorpus. Deep-copy
		// the mutable fields before expanding (the gain-this-ability arm
		// above already does this for SVars).
		if len(sf.SVars) > 0 {
			svars := make(map[string]string, len(sf.SVars))
			for k, v := range sf.SVars {
				svars[k] = v
			}
			sf.SVars = svars
		}
		sf.Keywords = append([]string(nil), sf.Keywords...)
		sf.Triggers = append([]cards.Trigger(nil), sf.Triggers...)
		sf.Repls = append([]cards.Repl(nil), sf.Repls...)
		for line := range strings.SplitSeq(kw, ";") {
			if line != "" {
				sf.ApplyKeywordExpansion(line)
			}
		}
		// The expansion minted triggers (a granted vanishing's upkeep and
		// last-counter lines) the copied source's compiled row knows
		// nothing about: the value-copied binding would gate the minted
		// triggers off the source's empty interest set forever. Drop the
		// binding so the synthetic face takes the computed paths a token
		// face takes.
		sf.ForgetCompiled()
	}
	if o.IsToken && o.IsCopy && !o.TokenBasisSaved {
		// the token copy's own copiable values, which this copy effect
		// overrides only while it lasts (CR 707.2, 707.9b)
		o.TokenBasis, o.TokenBasisBack, o.TokenBasisSaved = o.CopyFace, o.CopyFaceBack, true
	}
	// CR 707.2b/c: lock this layer's copiable values; a later re-base onto it
	// restores them rather than re-reading the source.
	o.CloneSeq++
	locked := sf
	o.CloneLayers = append(append([]state.CloneLayer(nil), o.CloneLayers...),
		state.CloneLayer{Seq: o.CloneSeq, Face: &locked, GainThisAbility: o.CopyGainThisAbility,
			Prototype: src != nil && src.CastFlags&state.FlagPrototype != 0})
	o.SetCopyFace(&sf)
	// CR 718.3c/d: a permanent that becomes a copy of a prototyped permanent
	// is prototyped; a chosen-name copy has no prototyped source.
	o.CastFlags &^= state.FlagPrototype
	if src != nil {
		o.CastFlags |= src.CastFlags & state.FlagPrototype
	}
}

// reapplyGainedSVars writes own's value for every SVar name the GAINED
// trigger or ability itself reads. The copy-basis merge in foldClonePermanent
// deliberately lets the copied face (sf) win a name collision so a prior
// copy's stale table cannot shadow it; the gained body is the become object's
// own text, though, so the names IT reads must still come from the become
// face (Forge resolves a gained ability's SVars on its source). Only the
// names the body actually mentions are re-applied: re-applying the whole own
// table would shadow the copied face's identically named SVar for the copied
// abilities (the Cryptoplasm direction). trig is the gained trigger with its
// resolved body; abilities are the gained activated/spell ability chain.
func reapplyGainedSVars(merged, own map[string]string, trig *cards.Trigger, abilities []*cards.SA) {
	if len(own) == 0 {
		return
	}
	var lines []string
	if trig != nil {
		// A trigger's own T: line is stored as Params, so Execute$ (the
		// SVar naming the body) is recovered from the values; the body is
		// the trigger's resolved Effect chain.
		for _, v := range trig.Params {
			lines = append(lines, v)
		}
		for sa := trig.Effect; sa != nil; sa = sa.Sub {
			lines = append(lines, sa.Line)
		}
	}
	for _, ab := range abilities {
		for sa := ab; sa != nil; sa = sa.Sub {
			lines = append(lines, sa.Line)
		}
	}
	if len(lines) == 0 {
		return
	}
	for name, val := range own {
		for _, ln := range lines {
			if svarNameMentioned(ln, name) {
				merged[name] = val
				break
			}
		}
	}
}

// svarNameMentioned reports whether text names the SVar name on a word
// boundary, so a name that is a substring of another (X inside Xerex) does
// not match.
func svarNameMentioned(text, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i+len(name) <= len(text); i++ {
		if text[i:i+len(name)] != name {
			continue
		}
		if (i == 0 || !svarWordByte(text[i-1])) &&
			(i+len(name) == len(text) || !svarWordByte(text[i+len(name)])) {
			return true
		}
	}
	return false
}

func svarWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// foldFlipFace folds Kinds FlipFace, Specialize into state.
func foldFlipFace(g *state.Game, e *Event) {
	if o := g.Obj(e.Obj); o != nil && o.Card != nil &&
		e.Amount >= 0 && int(e.Amount) < len(o.Card.Faces) {
		turned := o.FaceIdx != uint8(e.Amount)
		o.SetFaceIdx(uint8(e.Amount))
		if turned && o.CopyFaceBack != nil {
			o.SwapCopyFaces() // a double-faced token copy shows its other edited face (CR 707.8a)
		}
		// CR 613.7g: a transforming double-faced permanent that changes face
		// on the battlefield transformed. A flip card (CR 710) and a face
		// chosen off the battlefield are not transforms.
		if turned && o.Card.IsTransformingDFC() {
			restampLayer(g, o)
		}
	}
}

// foldTurnFaceDown folds Kind TurnFaceDown into state.
func foldTurnFaceDown(g *state.Game, e *Event) {
	if o := g.Obj(e.Obj); o != nil && o.Zone == state.ZBattlefield && !o.FaceDown {
		setType, power, toughness, hasPT, _ := FaceDownEntryFields(e.Counter)
		o.FaceDown = true
		// A SetState TurnFaceDown (Ixidron, Cyber Conversion) is not a
		// manifest: the permanent was not put onto the battlefield face down
		// by the manifest procedure, so it has no mana-cost turn-up.
		o.Manifested = false
		o.FaceDownSetType = setType
		o.FaceDownPower, o.FaceDownToughness = power, toughness
		o.FaceDownHasPT = hasPT
		restampLayer(g, o) // CR 613.7f
	}
}

// foldTurnFaceUp folds Kind TurnFaceUp into state.
func foldTurnFaceUp(g *state.Game, e *Event) {
	// CR 708.6: turning a face-down permanent face up reveals the face it
	// already had -- no FaceIdx change -- and retires the CR 708.5
	// face-down characteristic set (the folded FaceDownSetType/Power/
	// Toughness payload). Gated on the battlefield, the same way
	// faceDownEffective reads it: a marker stranded on a card that left
	// the battlefield is not a turn-up.
	if o := g.Obj(e.Obj); o != nil && o.Zone == state.ZBattlefield && o.FaceDown {
		o.FaceDown = false
		o.Manifested = false
		// The cloak status (CR 708.5's ward {2}) is a face-down property:
		// once the card is face up it is no longer cloaked, so the bit must
		// not keep feeding the face-down readers.
		o.Cloaked = false
		o.FaceDownSetType = ""
		o.FaceDownPower = 0
		o.FaceDownToughness = 0
		o.FaceDownHasPT = false
		// The per-turn face-up provenance the turnedFaceUpThisTurn filter
		// word reads (Kaust, Eyes of the Glade): only a real turn-up marks
		// it, inside the same face-down-battlefield gate that retires the
		// face-down characteristic set.
		o.TurnedFaceUpThisTurn = true
		restampLayer(g, o) // CR 613.7f
	}
}

// foldExileTurnFaceUp folds Kind ExileTurnFaceUp into state: a face-down card
// in exile becomes face up in place. Only the marker clears (MayLook/ExiledWith
// provenance stays); any other zone, or a face-up card, is a no-op.
func foldExileTurnFaceUp(g *state.Game, e *Event) {
	if o := g.Obj(e.Obj); o != nil && o.Zone == state.ZExile && o.FaceDown {
		o.FaceDown = false
	}
}

// rebaseCloneLayers folds the clear a clone expiry emits while other layers
// stay live: live is the comma-joined Seq list of the layers that survive.
// Only those layers stay; the newest one's LOCKED face becomes the basis again
// (CR 707.2b/c), and the caller's CopyExcept/CloneStatic events restore its
// edits. False when no listed layer exists (the caller clears outright).
func rebaseCloneLayers(o *state.Object, live string) bool {
	var kept []state.CloneLayer
	seqs := ParseCloneLive(live)
	for _, l := range o.CloneLayers {
		if slices.Contains(seqs, l.Seq) {
			kept = append(kept, l)
		}
	}
	if len(kept) == 0 {
		return false
	}
	top := kept[len(kept)-1]
	o.CloneLayers = kept
	o.CopyGainThisAbility = top.GainThisAbility
	// CR 718.3c: the locked copy is prototyped iff its source was then
	o.CastFlags &^= state.FlagPrototype
	if top.Prototype {
		o.CastFlags |= state.FlagPrototype
	}
	o.SetCopyFace(top.Face)
	return true
}

// CloneLiveText is the clear's Text naming the layers that stay live: their
// Seqs, comma-joined (empty for none).
func CloneLiveText(seqs []int32) string {
	parts := make([]string, len(seqs))
	for i, n := range seqs {
		parts[i] = strconv.Itoa(int(n))
	}
	return strings.Join(parts, ",")
}

// ParseCloneLive reads CloneLiveText's encoding; malformed fields are skipped.
func ParseCloneLive(s string) []int32 {
	var out []int32
	for f := range strings.SplitSeq(s, ",") {
		if n, err := strconv.Atoi(f); err == nil {
			out = append(out, int32(n))
		}
	}
	return out
}

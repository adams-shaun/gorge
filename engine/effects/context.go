package effects

import (
	"strings"

	"github.com/adams-shaun/gorge/engine/effects/params"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// zoneValidPrefixes is the fixed-order prefix dispatch for Forge's
// zone-suffixed "Valid" filter family in Defined$ values (definedSpec's
// ValidGraveyard/ValidHand/... branch, the twin of count.go's countZone). A
// slice, never a map: the dispatch order is deterministic and the first
// matching prefix wins (the prefixes are mutually exclusive anyway --
// ValidGraveyard's is not a prefix of ValidHand's -- so the order only has
// to be stable, and never map-ordered).
var zoneValidPrefixes = []struct {
	prefix string
	zone   state.Zone
}{
	{"ValidGraveyard ", state.ZGraveyard},
	{"ValidHand ", state.ZHand},
	{"ValidLibrary ", state.ZLibrary},
	{"ValidExile ", state.ZExile},
	{"ValidBattlefield ", state.ZBattlefield},
}

// Defined resolves a Defined$ parameter to concrete targets. With no Defined$
// at all, Forge's own rule applies: an ability that declares ValidTgts$ (it
// has real targets to name) acts on the chosen ones; an ability with no
// ValidTgts$ acts on its own source.
//
// Every return here is a defensive copy, never a slice sharing a backing
// array with Ctx.Targets or Ctx.Remembered: Ctx is threaded by pointer through
// Resolve, so a caller that filters the returned slice in place (the ordinary
// out := s[:0]; for range append(out, ...) idiom) must not be able to corrupt
// state a later effect in the same Sub chain still relies on.
// GainedFacesOfDefined resolves Forge's GainsAbilitiesOfDefined$ dynamic set
// into the foreign faces consumed by the activated-ability grant path. It is
// shared by printed statics and Effect-delivered statics so both routes use
// Defined's object-reference semantics and preserve its deterministic order.
func GainedFacesOfDefined(h Host, c *Ctx, spec string) []state.GainedFace {
	if c == nil || strings.TrimSpace(spec) == "" {
		return nil
	}
	var out []state.GainedFace
	seen := make(map[state.ObjID]bool)
	for _, t := range DefinedSpec(h, c, strings.TrimSpace(spec)) {
		if t.IsPlayer || t.Obj == 0 || seen[t.Obj] {
			continue
		}
		o := h.Game().Obj(t.Obj)
		if o == nil || o.Face() == nil {
			continue
		}
		seen[t.Obj] = true
		out = append(out, state.GainedFace{Obj: t.Obj, Face: o.Face()})
	}
	return out
}

func Defined(h Host, c *Ctx, sa *cards.SA) []state.Target {
	return DefinedRef(h, c, DefinedRefOf(sa), sa)
}

// DefinedSpec resolves Defined$-grammar selector text that is not sa's own
// Defined$ (a synthetic selector, another parameter's value): Defined over an
// ability naming only that selector, so an unrecognised one falls back to the
// source.
func DefinedSpec(h Host, c *Ctx, spec string) []state.Target {
	return DefinedRef(h, c, RefOf(spec), nil)
}

// DefinedRef is Defined over a compiled reference r; sa (nil for none)
// supplies only the no-selector fallback -- an ability declaring ValidTgts$
// acts on its chosen targets, any other on its source.
func DefinedRef(h Host, c *Ctx, r Ref, sa *cards.SA) []state.Target {
	// A link that reuses its parent's referent (Defined$ Targeted,
	// ParentTarget) yet carries its own ValidTgts$ never reaches the generic
	// pre-ask; Forge's getDefinedCardsOrTargeted reads such a link's own
	// target choice, which lives only in the cast-time record (the
	// resolution's list is the parent's: Rules of Acquisition's "target
	// nonland permanent you control" beside the Pump's player).
	if sa != nil && c.SubPreAsk != nil && TargetsOf(sa).Has(TgtValidPresent) && TargetAskReusesPrior(sa) {
		if ts, ok := c.SubPreAsk[sa.Line]; ok {
			return copyTargets(ts)
		}
	}
	if ts, ok := knownDefinedTargets(h, c, r.Raw); ok {
		return ts
	}
	// A single player-base selector whose qualifier the shared grammar does
	// not read stays fail-closed (nobody). definedSpec now reports it unknown
	// so the Defined$ census and the support gate can see the gap, but an
	// ordinary effect must keep acting on nobody rather than falling back to
	// the source or the chosen (object) targets, which is the wrong set for a
	// player-valued selector.
	if !strings.Contains(r.Raw, " & ") && unreadDefinedPlayerSpec(r.Raw) {
		return nil
	}
	// Keep Defined's historical per-member fallback for a mixed known/unknown
	// expression. knownDefinedTargets is deliberately stricter for callers
	// that need a fail-closed fetch-list classification, not a new public
	// contract for ordinary effects.
	if r.Is(RefImprinted) || r.Is(RefImprintedLKI) {
		// Ordinary (non-fetch-list) Imprinted resolution: the source's
		// Imprinted association. knownDefinedTargets deliberately does NOT
		// recognise this selector (TestImprintedDefinedLibraryFetchFailsClosed
		// pins a hidden-library Imprinted fetch as a fail-closed no-op, since
		// Imprinted has no persisted library-position context), so this stays
		// scoped to Defined's own broader fallback contract.
		g := h.Game()
		if o := g.Obj(c.Source); o != nil {
			out := make([]state.Target, 0, len(o.Imprinted))
			for _, id := range o.Imprinted {
				if g.Obj(id) != nil {
					out = append(out, state.Target{Obj: id})
				}
			}
			return out
		}
		return nil
	}
	if r.Has(RefCompound) {
		// Each member resolves on its own over the same ability (its
		// ValidTgts$ fallback included), in script order.
		var out []state.Target
		for part := range strings.SplitSeq(r.Raw, " & ") {
			out = append(out, DefinedRef(h, c, RefOf(strings.TrimSpace(part)), sa)...)
		}
		return out
	}
	// Forge's "Defined$ Valid <filter>" form (88 raw corpus lines: Angelic
	// Skirmisher's "Defined$ Valid Creature.YouCtrl" combat grant, the
	// double-power pump family): every battlefield object the filter admits,
	// in the deterministic APNAP seat/zone walk. Evaluated with the resolving
	// controller as You; an unmodelled predicate fails closed to an empty set
	// like every filter. (ValidStack is knownDefinedTargets' own prefix above
	// and never reaches here.)
	if r.Has(RefValid) {
		return battlefieldValidTargets(h, c, strings.TrimSpace(strings.TrimPrefix(r.Raw, "Valid")))
	}
	// Forge's rule: an ability that names targets acts on them; one that
	// names none acts on its source. A sub-ability that wants its
	// parent's targets says so explicitly (Defined$ Targeted /
	// ParentTarget), which every script in the corpus does.
	if TargetsOf(sa).Has(TgtValidPresent) {
		// The generic pre-ask's answered set outranks the
		// resolution's own Ctx.Targets: this dispatch asked for and received
		// ITS OWN targets, and the resolution-level list is either the outer
		// SA's (the CLOBBER inherit) or empty. Non-nil (possibly empty) only
		// while the pre-asked body dispatches; the wrapper clears it after.
		if c.PickedTargets != nil {
			return copyTargets(c.PickedTargets)
		}
		return copyTargets(c.Targets)
	}
	return []state.Target{{Obj: c.Source}}
}

// battlefieldValidTargets is Forge's "Defined$ Valid <filter>" battlefield
// sweep: every battlefield object the filter admits, in the deterministic
// APNAP seat/zone walk, evaluated with the resolving controller as You; an
// unmodelled predicate fails closed to an empty set like every filter. It is
// the ONE implementation shared by Defined's bare-Valid branch and
// definedSpec's fail-closed recognition of the same selector (the
// zone-suffixed family is its per-zone twin), so the two can never disagree
// about what the battlefield form means.
func battlefieldValidTargets(h Host, c *Ctx, filt string) []state.Target {
	g := h.Game()
	sc := c.SpecContext(c.Controller)
	// A context built outside effects.Resolve carries no layer tables: bind
	// the host's always-published pair for this sweep, the same fallback
	// EvalCountOK makes (count.go), so the ordinary filter reads a type a
	// continuous effect granted (an animated land's Creature) rather than the
	// printed face. A Resolve context already carries them and is left as is.
	if sc.Layers.EffectiveNames == nil || sc.Layers.DerivedTypes == nil {
		board := layerTablesFor(h, nil, nil)
		if sc.Layers.EffectiveNames == nil {
			sc.Layers.EffectiveNames = board.EffectiveNames
		}
		if sc.Layers.DerivedTypes == nil {
			sc.Layers.DerivedTypes = board.DerivedTypes
		}
	}
	sc.DerivedPTs = append(sc.DerivedPTs, GreatestPowerDerivedPTs(g, filt, h)...)
	var out []state.Target
	for _, p := range g.AliveFrom(0) {
		for _, id := range g.Zone(state.ZBattlefield, p) {
			if MatchesSpecCtx(g, filt, id, sc) {
				out = append(out, state.Target{Obj: id})
			}
		}
	}
	return out
}

// knownDefinedTargets resolves a Defined$ form only when every selector in it
// is modelled. Unlike Defined, it never falls back to the source or chosen
// targets: callers such as a hidden-library ChangeZone need to distinguish an
// actual object fetch list from an unrecognised selector. Forge's " & " joins
// independent selectors, not their intersection, so known members are joined
// in script order. One unknown member makes the whole expression unknown --
// the fail-closed direction.
func knownDefinedTargets(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	g := h.Game()
	// Defined$ ValidStack <spec>: every stack object matching the spec. It is
	// a prefix, not a whole-value case, because the spec rides in the same
	// parameter after one space ("ValidStack Spell.OppCtrl,...").
	if stackSpec, ok := strings.CutPrefix(spec, "ValidStack"); ok {
		return validStackTargets(g, strings.TrimSpace(stackSpec), c), true
	}
	// Defined$ Remembered.<spec>: the subset of the resolution's Remembered
	// objects matching <spec>, evaluated as a Card filter (Regrowth-shaped
	// "each card exiled this way" follow-ups that narrow Remembered by type
	// or predicate rather than acting on the whole set).
	if filterSpec, ok := strings.CutPrefix(spec, "Remembered."); ok {
		var out []state.Target
		for _, t := range resolvedRemembered(h, c) {
			if !t.IsPlayer {
				if o := g.Obj(t.Obj); o != nil && MatchesObjectCtx(g, "Card."+filterSpec, o, c.SpecContext(c.Controller)) {
					out = append(out, t)
				}
			}
		}
		return out, true
	}
	// Defined$ ReplacedNewCard.<Type>: the permanent a replacement is making
	// enter, gated on its type (Semester's End's "it enters with an additional
	// +1/+1 counter if it's a creature ... loyalty counter if it's a
	// planeswalker"). This build has no separate new-card object for a Moved
	// replacement, so the replaced object is the entering one and the type
	// gate is the entire read. Spark Double's clone rider is classified before
	// it reaches this path (CloneETBTypedCounters), so this spelling is the
	// zone-change replacement's.
	if typ, cut := strings.CutPrefix(spec, "ReplacedNewCard."); cut {
		if cards.TypeMaskOfName(typ) == 0 {
			return nil, false
		}
		if o := g.Obj(c.Repl.Replaced); o != nil && o.Face() != nil {
			for _, t := range o.Face().Types {
				if strings.EqualFold(t, typ) {
					return []state.Target{{Obj: c.Repl.Replaced}}, true
				}
			}
		}
		return nil, true
	}
	if ts, ok := definedSpec(h, c, spec); ok {
		return ts, true
	}
	if alias, ok := definedAliases[spec]; ok {
		// Read only after definedSpec missed, so the common selectors pay
		// nothing for it. A player set is de-duplicated, Forge's
		// PlayerCollection: "TargetedAndYou" with yourself targeted names
		// you once.
		ts, ok := knownDefinedTargets(h, c, alias)
		return uniqueTargets(ts), ok
	}
	if !strings.Contains(spec, " & ") {
		if ts, ok := oppNonComplementTargets(h, c, spec); ok {
			return ts, true
		}
		return nonComplementTargets(h, c, spec)
	}
	var out []state.Target
	for part := range strings.SplitSeq(spec, " & ") {
		ts, ok := knownDefinedTargets(h, c, strings.TrimSpace(part))
		if !ok {
			return nil, false
		}
		out = append(out, ts...)
	}
	return out, true
}

// nonComplementTargets is Forge's general `Non<referent>` player selector
// (AbilityUtils.getDefinedPlayers: every player in turn order minus the
// players `<referent>` names): Zenith Chronicler's NonTriggeredCardController,
// The Death of Gwen Stacy's NonRememberedOwner. It runs only after the table
// and alias lookups missed, so the hand-written complements keep their arms.
// An unknown referent stays unknown (ok=false). Living seats come back in
// APNAP order from the resolving controller.
func nonComplementTargets(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	rest, ok := strings.CutPrefix(spec, "Non")
	if !ok || rest == "" {
		return nil, false
	}
	named, ok := knownDefinedTargets(h, c, rest)
	if !ok {
		return nil, false
	}
	excluded := make(map[state.PlayerID]bool)
	for _, p := range playerIDsFromTargets(h, c, rest, named) {
		excluded[p] = true
	}
	var out []state.Target
	for _, p := range h.Game().AliveFrom(c.Controller) {
		if !excluded[p] {
			out = append(out, state.Target{Player: p, IsPlayer: true})
		}
	}
	return out, true
}

// oppNonComplementTargets is Forge's `OppNon<referent>` player selector
// (AbilityUtils.getDefinedPlayers: the resolving controller's opponents minus
// the players `<referent>` names): Kynaios and Tiro of Meletis' "each opponent
// who didn't" (OppNonRememberedOwner), the schemes' "each of your other
// opponents" (OppNonParentTarget). The same shape as nonComplementTargets,
// over the opponents rather than every seat. An unknown referent stays
// unknown.
func oppNonComplementTargets(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	rest, ok := strings.CutPrefix(spec, "OppNon")
	if !ok || rest == "" {
		return nil, false
	}
	named, ok := knownDefinedTargets(h, c, rest)
	if !ok {
		return nil, false
	}
	excluded := make(map[state.PlayerID]bool)
	for _, p := range playerIDsFromTargets(h, c, rest, named) {
		excluded[p] = true
	}
	var out []state.Target
	for _, p := range h.Game().AliveFrom(c.Controller) {
		if p != c.Controller && !excluded[p] {
			out = append(out, state.Target{Player: p, IsPlayer: true})
		}
	}
	return out, true
}

// ChosenTargets resolves the "chosen" answer a resolution or source object
// holds: the in-flight choice while the resolution carries one, else the
// source object's event-backed chosen list (the Choose "chosen" fold the
// ChooseCard/ChooseSource/ChoosePlayer family emits). It is THE one read every
// chosen-referent consumer goes through -- definedSpec's ChosenCard/
// ChosenPlayer/ChosenCardController and rules' rememberedSpecContext (which
// seeds SpecContext.Chosen so a ChosenCard/ChosenCardStrict filter spec can
// gate a replacement's ValidSource$) -- so the resolution-time and
// replacement-time bindings cannot drift apart. An unbound choice yields nil.
func ChosenTargets(g *state.Game, c *Ctx) []state.Target {
	return resolutionChosenCards(g, c)
}

// ChosenTargetsFrom is ChosenTargets for a source object named directly
// (rules' replacement path has the registration's source id, not a Ctx).
func ChosenTargetsFrom(g *state.Game, source state.ObjID) []state.Target {
	if o := g.Obj(source); o != nil {
		return copyTargets(o.Chosen)
	}
	return nil
}

// attachedToDefinedSelector resolves the DOTTED `AttachedTo <referent>`
// selector in a Defined$/Object$/ChooseFromDefined$ position -- "the objects
// attached to whatever <referent> names" (Murderous Spoils' `Defined$
// AttachedTo Targeted.Equipment`, Fumble's `Defined$ AttachedTo
// Targeted.Aura,Equipment`, Rhuk, Hexgold Nabber's `Object$ AttachedTo
// TriggeredAttackerLKICopy.Equipment`, Cass, Hand of Vengeance's `Object$
// AttachedTo TriggeredCardLKICopy.Equipment`).
//
// The referent is the same canonical set the filter predicate
// (attachedToReferent) accepts, and its BINDING is resolved by the same
// function the predicate uses (attachedToReferentObjects) so the selector and
// the predicate cannot drift: an absent binding, a stale object id or a PLURAL
// binder is unbound and the whole selector is unknown (ok=false) -- never an
// any-of guess.
//
// The attachments are read from the LIVE `AttachedTo == bearer` link plus the
// were-attached fallback `AttachedTo == 0 && LastBearer == bearer` (the field
// events.Apply folds from the Unattached and Move-leaves-battlefield events).
// Both reads are needed because the corpus resolves this selector at two
// different times relative to the CR 704.5 sweep: a mid-chain sub-ability
// (Murderous Spoils' Destroy -> StealEquip, Fumble's ChangeZone -> GainControl)
// runs before any SBA checkpoint, so the live link still names the departed
// bearer, while a queued trigger (Cass, Rhuk's death half) resolves after the
// sweep, when the live link has been cleared. The read is deliberately NOT
// zone-restricted: Cass's swept Auras are graveyard cards by the time its death
// trigger resolves, and the live-link half only ever matches a battlefield
// permanent anyway. The qualifier list after the referent (`Aura,Equipment`) is
// comma-OR over the attachment's own type/class words, the reading the corpus
// spells (each qualifier is an object class or type word).
func attachedToDefinedSelector(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	arg, ok := strings.CutPrefix(spec, "AttachedTo ")
	if !ok {
		return nil, false
	}
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return nil, false
	}
	// A compound ` & ` spelling is a knownDefinedTargets conjunction, not a
	// single referent: refuse it here so the conjunction splitter (which
	// calls back into this resolver per part) owns it. Consuming it whole
	// would silently resolve the malformed qualifier to an empty set.
	if strings.Contains(arg, " & ") {
		return nil, false
	}
	ref, quals, hasQuals := strings.Cut(arg, ".")
	if _, known := attachedToReferent(ref); !known {
		return nil, false
	}
	g := h.Game()
	bearers, bound := attachedToReferentObjects(g, c.SpecContext(c.Controller), ref)
	if !bound || len(bearers) != 1 || bearers[0] == 0 {
		return nil, false
	}
	bearer := bearers[0]
	// The qualifier list is comma-OR; trim each word and keep the whole
	// selector unknown when a word is empty (a malformed "Aura,").
	var words []string
	if hasQuals {
		for w := range strings.SplitSeq(quals, ",") {
			w = strings.TrimSpace(w)
			if w == "" {
				return nil, false
			}
			words = append(words, w)
		}
	}
	var out []state.Target
	var bearerNow uint32
	if b := g.Obj(bearer); b != nil {
		bearerNow = b.Incarnation
	}
	for i := range g.Objs {
		o := &g.Objs[i]
		attached := o.AttachedTo == bearer
		var wasAttached bool
		if !attached {
			// A detached object whose last bearer is the referent: the
			// were-attached half. Only when it is not presently attached
			// to anything (attached handles the live half) so a
			// re-attached object, whose LastBearer the Attach fold cleared,
			// cannot double-count.
			// A record stamped under an earlier incarnation of the bearer
			// is stale (CR 400.7): the bearer left in an earlier resolution
			// or re-entered since, and the new object had nothing attached.
			wasAttached = o.AttachedTo == 0 && o.LastBearer == bearer &&
				o.LastBearerInc == bearerNow
		}
		if !attached && !wasAttached {
			continue
		}
		if len(words) > 0 {
			matched := false
			wordsCtx := c.SpecContext(c.Controller)
			wordsCtx.DerivedPTs = append(wordsCtx.DerivedPTs, GreatestPowerDerivedPTs(g, spec, h)...)
			for _, w := range words {
				if MatchesObjectCtx(g, w, o, wordsCtx) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, state.Target{Obj: o.ID})
	}
	return out, true
}

// definedSpec resolves one RECOGNISED Defined$ value. The bool distinguishes
// "this spec names an object reference this build models" from "unknown
// spec": Defined's public contract keeps the chosen-targets fallback for
// anything unmodelled, but a caller that must not guess (damage.go's
// DamageSource$ resolution, damage.go's ValidPlayers$ resolution) reads the
// bool and fails closed to its own conservative default instead of silently
// redirecting at the chosen targets.
// exiledWithSet is the card set the `ExiledWith` referent family reads:
// every card in ANY player's exile zone whose exiled-by-source association
// names the resolving source. The scan is over every seat because a source
// controlled by one player commonly exiles a permanent owned by another
// (Oblivion Ring exiling an opponent's creature), so the exiled card does
// not sit in the controller's own exile zone. The BARE `ExiledWith` case and
// the DOTTED `ExiledWith <qualifier>` selector in definedSpec both consume
// it, so the two spellings of one referent cannot drift.
func exiledWithSet(g *state.Game, c *Ctx) []state.Target {
	var out []state.Target
	for p := state.PlayerID(0); p < state.PlayerID(len(g.Players)); p++ {
		for _, id := range g.Zone(state.ZExile, p) {
			if exiledBySourceAt(g, g.Obj(id), c.Source, c.TriggerContext.SourceIncarnation) {
				out = append(out, state.Target{Obj: id})
			}
		}
	}
	return out
}

// exiledBySource is the shared reader for the "this card was exiled by that
// source" association: the reverse scalar Object.ExiledWith (a MoveZone IDs
// payload) OR the source's forward Object.ExiledCards list (Forge's
// hostCard.exiledCards, written by exiledWithAssociation). `Defined$
// ExiledWith` (via exiledWithSet) and the `Card.ExiledWithSource` filter
// family both consume it so those two spellings cannot disagree, as does the
// ManaReflected "Defined.ExiledWith" scan (mana_reflected.go), the
// `ExiledWith$` count head (count_ref.go, via exiledWithSet) and
// type_choices.go's SharedTypeLabels.
func exiledBySource(g *state.Game, o *state.Object, src state.ObjID) bool {
	return exiledBySourceAt(g, o, src, 0)
}

// exiledBySourceAt is exiledBySource for a resolving pending trigger: fireInc
// is the source's Incarnation when the trigger fired (TriggerContext.
// SourceIncarnation, 0 when none). A trigger belongs to the object that
// existed when it fired (CR 400.7), so when the source has since re-entered
// the battlefield it still finds the cards that OLD incarnation exiled.
func exiledBySourceAt(g *state.Game, o *state.Object, src state.ObjID, fireInc uint32) bool {
	if o == nil || src == 0 {
		return false
	}
	s := g.Obj(src)
	if s == nil {
		return false
	}
	// CR 400.7: the link is to the incarnation that exiled the card.
	// ExiledWithInc is the source's Incarnation + 1 at the exile; 0 is a link
	// no event stamped (a hand-built fixture), which names no incarnation.
	if o.ExiledWith == src && (o.ExiledWithInc == 0 || o.ExiledWithInc == s.Incarnation+1 ||
		(o.ExiledWithInc == s.Incarnation && s.Zone != state.ZBattlefield)) {
		return true
	}
	if o.ExiledWith == src && fireInc != 0 && fireInc != s.Incarnation &&
		(o.ExiledWithInc == fireInc+1 || o.ExiledWithInc == fireInc) {
		return true
	}
	for _, id := range s.ExiledCards {
		if id == o.ID {
			return true
		}
	}
	return false
}

// paidCostTargets is the ONE home for the cast-cost PAID lists the
// `Exiled`/`Revealed` referent spellings read: the cards this cast's or
// activation's own cost removed, in stable cost order. Shared by the count
// ref resolver (engine/effects/count.go's refTargets) and the Defined$ selector
// (definedSpec below), so a count body and a Defined$ body can never disagree
// about which cards the paid list holds. ref is "Exiled" (Forge's
// CostExile row key, HashLKIListKey), "Revealed" (CostReveal.doPayment), or
// "Discarded" (CostDiscard); an absent binding is an empty list -- a
// legitimate zero, never a fallback.
func paidCostTargets(c *Ctx, ref string) []state.Target {
	ids := c.Paid.Exiled
	switch ref {
	case "Revealed", "RevealedCards":
		ids = c.Paid.Revealed
	case "Discarded", "DiscardedCards":
		ids = c.Paid.Discarded
	case "Tapped", "TappedCards":
		ids = c.Paid.Tapped
	case "Returned", "ReturnedCards":
		ids = c.Paid.Returned
	case "Sacrificed", "SacrificedCards":
		ids = make([]state.ObjID, 0, len(c.Sacrificed))
		for _, sac := range c.Sacrificed {
			ids = append(ids, sac.Obj)
		}
	}
	out := make([]state.Target, 0, len(ids))
	for _, id := range ids {
		out = append(out, state.Target{Obj: id})
	}
	return out
}

// lkiBearer is the departed attachment o's last-known bearer: o.LastBearer
// while that id still names the object o was attached to, else 0. A bearer
// back on the battlefield with an entry Timestamp newer than o's attach stamp
// (LayerStamp survives o's departure) re-entered since: a new object
// (CR 400.7) whose LKI no longer exists (CR 608.2h).
func lkiBearer(g *state.Game, o *state.Object) state.ObjID {
	if o.LastBearer == 0 {
		return 0
	}
	b := g.Obj(o.LastBearer)
	if b == nil || (b.Zone == state.ZBattlefield && b.Timestamp > o.LayerStamp) {
		return 0
	}
	return o.LastBearer
}

// attachedByDefinedSelector resolves the prefix `AttachedBy <referent>`
// selector (Krasis Incubation's `Defined$ AttachedBy Returned`, Parallax
// Dementia's `AttachedBy TriggeredCardLKICopy`): for each object the referent
// names, the permanent it is (or was) attached to -- Forge's getAttachedTo()
// on the referent's (LKI) card. A live attachment reads AttachedTo; a departed
// one (an Aura returned or sacrificed as a cost, or put into the graveyard)
// reads LastBearer, which events.Apply folds when the attachment ends. An
// object with neither contributes nobody. An unknown referent leaves the whole
// selector unknown (ok=false), and a compound ` & ` spelling is refused so the
// conjunction splitter owns it.
func attachedByDefinedSelector(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	arg, ok := strings.CutPrefix(spec, "AttachedBy ")
	if !ok {
		return nil, false
	}
	arg = strings.TrimSpace(arg)
	if arg == "" || strings.Contains(arg, " & ") {
		return nil, false
	}
	refs, known := knownDefinedTargets(h, c, arg)
	if !known {
		return nil, false
	}
	g := h.Game()
	out := []state.Target{}
	for _, t := range refs {
		if t.IsPlayer || t.Obj == 0 {
			continue
		}
		o := g.Obj(t.Obj)
		if o == nil {
			continue
		}
		bearer := o.AttachedTo
		if bearer == 0 {
			bearer = lkiBearer(g, o)
		}
		if bearer != 0 {
			out = append(out, state.Target{Obj: bearer})
		}
	}
	return out, true
}

// triggeredCardGroup is the object group the Triggered card spellings name.
// A trigger's Remembered seeds it with the event's object, except in the body
// of a trigger an Effect owns (an Effect's Triggers$ line, fired from the
// command zone): there Remembered is the Effect's own remembered list, which
// Defined$ Remembered reads (Out of Time phases the creatures its Effect
// remembered), and the card that triggered it is the event's object, the
// fire-time TriggerCard role (CR 603.2; Forge's TriggeredCard is the run
// parameter, never the Effect's list). The Naked Time and First Day of Class
// put their counter on the creature that entered, not on nothing.
func triggeredCardGroup(c *Ctx) []state.Target {
	if c.EffectFrame.Carrier && c.TriggerCard != 0 && c.TriggerCard == c.DelayedObject {
		return []state.Target{{Obj: c.TriggerCard}}
	}
	return objectsOf(c.Remembered)
}

// triggeredAttackerLKI is the singular attacker referent before the CR 400.7
// drop: the fire-time TriggerCard role, else the Remembered fallback. The
// DamageSource$ read takes it as-is, because an attacker that left still
// deals the damage through its last known information (CR 608.2h).
func triggeredAttackerLKI(c *Ctx) []state.Target {
	if c.TriggerCard != 0 {
		return []state.Target{{Obj: c.TriggerCard}}
	}
	return objectsOf(c.Remembered)
}

// selfDefinedTarget resolves the Self spelling of Defined$ (and Parent,
// EffectSource and CorrectedSelf, which the code table maps to the same case).
// A source that stood on the battlefield when its ability was put on the
// stack and has since left and returned is a new object the ability has no
// relation to (CR 400.7, 603.7c), so the literal Self does not name it.
// CorrectedSelf keeps the raw id because Forge's identity correction
// re-fetches the card across its own self-exile (Shorecrasher Elemental's
// DBReturn) and the id is stable there. An ability pushed from another zone
// (Winter Soldier's return-and-attach activation in the graveyard) did not
// lose a battlefield incarnation: its source entering the battlefield is the
// corrected identity the body names, so SourceReturned does not gate it.
func selfDefinedTarget(h Host, c *Ctx, spec string) []state.Target {
	if c.SourceReturned && !strings.EqualFold(strings.TrimSpace(spec), "CorrectedSelf") {
		if ro := h.Game().Obj(c.ResolvingObj); ro == nil || ro.PushSourceOnBattlefield {
			return nil
		}
	}
	return []state.Target{{Obj: c.Source}}
}

// triggeredAttackingPlayerDefined resolves the DOTTED
// `TriggeredAttackingPlayer <qualifiers>` selector (the Commander curses'
// second leg, "each opponent attacking that player does the same").
//
// The BASE referent is the firing attack's DECLARING player, not a candidate
// pool: Forge resolves TriggeredAttackingPlayer to that one seat and then
// filters it through the qualifier list relative to the ability's CONTROLLER
// (AbilityUtils.getDefinedPlayers -> Player.isValid(restriction,
// sourceController, ...); Player.Opponent is isOpponentOf(sourceController)).
// So the result is either that one seat or nobody. Reading it as an
// AliveFrom(ap) sweep with `you` re-anchored on `ap` inverted the Opponent
// clause and always returned the empty set; the attacker that must receive
// the second token/draw/life/untap is an opponent of the curse's controller
// in the ordinary case.
//
// A dotted clause whose head is not a base word
// (controlsCreature.<objspec>) is a candidate property, not a base: it rides
// the Player.<state-qualifier> grammar as Player.<clause>. The declaring
// player is bound only by a firing Attacks/AttackersDeclared trigger (rules
// triggerReferents); a chain leg resolving outside one names nobody.
func triggeredAttackingPlayerDefined(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	base, rest, _ := strings.Cut(spec, ".")
	if base != "TriggeredAttackingPlayer" || rest == "" || strings.Contains(spec, " & ") {
		return nil, false
	}
	if !c.AttackingPlayer.IsPlayer || int(c.AttackingPlayer.Player) >= len(h.Game().Players) {
		return nil, true
	}
	ap := c.AttackingPlayer.Player
	var clauses []string
	for clause := range strings.SplitSeq(rest, "+") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		if head, _, dotted := strings.Cut(clause, "."); dotted && playerSpecBaseCodes.Code(head) == 0 {
			clause = "Player." + clause
		}
		clauses = append(clauses, clause)
	}
	if MatchesPlayerSpecWithSVars(h, c, strings.Join(clauses, "+"), ap, c.Controller) {
		return []state.Target{{Player: ap, IsPlayer: true}}, true
	}
	return nil, true
}

// unreadDefinedPlayerSpec reports whether spec is a single player-base
// selector (Player/Opponent/Other/You) whose qualifier the shared player
// grammar does not read. definedSpec uses the same classifier to stay
// unknown; DefinedRef uses this to keep the historical fail-closed empty set
// instead of falling back to the source for such a spelling.
func unreadDefinedPlayerSpec(spec string) bool {
	base, _, _ := strings.Cut(spec, ".")
	if base != "Player" && base != "Opponent" && base != "Other" && base != "You" {
		return false
	}
	return !controlReferentPlayerSpecKnown(spec)
}

// leadingDotPlayers resolves the qualifiers of a leading-dot player selector.
func leadingDotPlayers(h Host, c *Ctx, quals string) ([]state.Target, bool) {
	g := h.Game()
	clauses := strings.Split(quals, ",")
	for i, q := range clauses {
		clauses[i] = "Player." + strings.TrimSpace(q)
		if !controlReferentPlayerSpecKnown(clauses[i]) {
			return nil, false
		}
	}
	var out []state.Target
	for _, p := range g.AliveFrom(c.Controller) {
		for _, cl := range clauses {
			if MatchesPlayerSpecWithSVars(h, c, cl, p, c.Controller) {
				out = append(out, state.Target{Player: p, IsPlayer: true})
				break
			}
		}
	}
	return out, true
}

func definedSpec(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	g := h.Game()
	// Forge's LEADING-DOT player selector (`.Chosen,You`: Benevolent/
	// Intellectual/Infernal/Sylvan Offering): an EMPTY base is every player,
	// filtered by the comma-separated `Player.<qualifier>` clauses, any one of
	// which admits. Players come in turn order from the controller. An
	// unread qualifier leaves the whole spec unknown rather than guessing.
	if quals, ok := strings.CutPrefix(spec, "."); ok && quals != "" {
		return leadingDotPlayers(h, c, quals)
	}
	// The DOTTED `AttachedTo <referent>[.<quals>]` selector (a Defined-/
	// Object-/ChooseFromDefined-position read of "the objects attached to
	// whatever <referent> names"). It is a prefix, not a whole-value case:
	// the referent and its qualifier list ride after one space. The BARE
	// `AttachedTo` case below stays the resolving source's own bearer.
	if ts, ok := attachedToDefinedSelector(h, c, spec); ok {
		return ts, true
	}
	if ts, ok := attachedByDefinedSelector(h, c, spec); ok {
		return ts, true
	}
	// The DOTTED `Targeted <qualifier>` selector (Back for Seconds'
	// `ChooseFromDefined$ Targeted.cmcLE4`): the subset of the resolution's
	// TARGETED OBJECTS the qualifier admits, in target order -- every target
	// slot down the chain (refTargetUnion, the bare Targeted's own read), not
	// just the resolving link's (Friendly Rivalry's EachDamage link targets
	// only the recipient; its damagers are the earlier slots). The qualifier
	// rides the ONE shared dotted-qualifier grammar
	// (definedCardQualifierMatches, the same matcher DefinedCards$' dotted
	// forms use) so a selector and a choice pool can never disagree about
	// what "cmcLE4" means. Player targets and unbound ids are not card
	// anchors and drop out; an empty set is known-empty (fail closed to
	// nobody, never to the whole target list).
	if qual, ok := strings.CutPrefix(spec, "Targeted."); ok {
		qual = strings.TrimSpace(qual)
		var out []state.Target
		for _, t := range refTargetUnion(c) {
			if t.IsPlayer || t.Obj == 0 {
				continue
			}
			if o := g.Obj(t.Obj); o != nil && definedCardQualifierMatches(h, g, c, qual, o) {
				out = append(out, t)
			}
		}
		return out, true
	}
	// The DOTTED `ExiledWith <qualifier>` selector (Throne of the Grim
	// Captain's `ChooseFromDefined$ ExiledWith.Creature`): the subset of the
	// ExiledWith set a qualifier admits. The BARE case below consumes the
	// same set (exiledWithSet), so a dotted qualifier and a bare read can
	// never disagree about which cards the association holds.
	if qual, ok := strings.CutPrefix(spec, "ExiledWith."); ok {
		qual = strings.TrimSpace(qual)
		var out []state.Target
		for _, t := range exiledWithSet(g, c) {
			if o := g.Obj(t.Obj); o != nil && definedCardQualifierMatches(h, g, c, qual, o) {
				out = append(out, t)
			}
		}
		return out, true
	}
	// The DOTTED `ReplacedCards <qualifier>` selector (Averna, the Chaos
	// Bloom's `ChooseFromDefined$ ReplacedCards.Land`): the subset of the
	// plural replaced-instruction batch a qualifier admits, through the same
	// dotted-qualifier grammar Targeted./ExiledWith. use. A cascade
	// replacement binds the batch (Ctx.ReplacedCards); an ABSENT binding is a
	// known-empty pool -- fail closed to nobody, never the whole origin zone.
	if qual, ok := strings.CutPrefix(spec, "ReplacedCards."); ok {
		qual = strings.TrimSpace(qual)
		var out []state.Target
		for _, id := range c.Repl.Cards {
			if o := g.Obj(id); o != nil && definedCardQualifierMatches(h, g, c, qual, o) {
				out = append(out, state.Target{Obj: id})
			}
		}
		return out, true
	}
	// The DOTTED `<Triggered-card referent> <qualifier>` selector (Aunt May's
	// `Defined$ TriggeredCardLKICopy.Spider` -- "if it's a Spider, put a
	// +1/+1 counter on it"): the subset of the referent's objects the
	// qualifier admits, through the same dotted-qualifier grammar
	// Targeted./ExiledWith. use. Before this the whole value missed the code
	// table and the caller's source default put the counter on Aunt May
	// herself. Any base the table maps to the Triggered-card family takes the
	// qualifier, so the next spelling of that family is covered too; a
	// non-matching object is known-empty (fail closed to nobody, never Self).
	if ts, ok := triggeredCardQualified(h, c, spec); ok {
		return ts, true
	}
	// The `Spawner>` chain (Forge's adjustTriggerContext): an immediate
	// trigger's body re-anchors the rest of the selector on the SPAWNING
	// trigger, so `Defined$ Spawner>TriggeredTarget` (Biting-Palm Ninja's
	// reveal and exile) names the spawner's event player, not the instance's.
	// The immediate instance keeps the spawner's roles and its Remembered is
	// capture-excluded, so the spawner's capture rides in Captured; the inner
	// ref reads it as Remembered, as the count and damage-source readers do.
	// An unknown inner ref stays unknown.
	if inner, ok := spawnerChain(spec); ok {
		sc := *c
		sc.Remembered = copyTargets(c.Captured)
		return definedSpec(h, &sc, inner)
	}
	switch definedSpecCodes.Code(string(spec)) {
	case definedSpecEmpty:
		return nil, false
	case definedSpecOriginalHost:
		// The card that originally generated the ability: for a granted
		// activated ability (Fishing Pole's bait counter, Blazing Torch's
		// damage source) that is the GRANTOR, not the recipient the ability
		// was activated from; for an ability of the source itself it is
		// the source, like Self.
		if c.Grantor != 0 {
			return []state.Target{{Obj: c.Grantor}}, true
		}
		return []state.Target{{Obj: c.Source}}, true
	case definedSpecSelf:
		// EffectSource/OriginalHost name the ability's own source object --
		// the permanent that pushed the resolving ability, or the card that
		// originally generated it before any copies. newDamageRider unwraps
		// an ability stack object to that source afterwards, so handing
		// back the raw c.Source here is the same object every other
		// source-defaulting path yields. CorrectedSelf is Forge's
		// identity-corrected source (Shorecrasher Elemental's `DBReturn`
		// re-fetches the card just exiled by its own cost): the object id is
		// stable across that self-exile -- no zone change mints a new id --
		// so the raw c.Source is already the corrected identity.
		return selfDefinedTarget(h, c, spec), true
	case definedSpecYou:
		return []state.Target{{Player: c.Controller, IsPlayer: true}}, true
	case definedSpecTopThirdOfLibrary:
		// Forge's library-search population (Assemble the Team's
		// `ChooseFromDefined$ TopThirdOfLibrary`): the top THIRD of the
		// resolving controller's library, ROUNDED UP, in zone order. It names
		// the pool a ChooseFromDefined$ search offers over, not one card (the
		// TopOfLibrary pair below), and stays a controller read -- an absent
		// or empty library is a known-empty pool, never a fallback.
		lib := g.Zone(state.ZLibrary, c.Controller)
		n := (len(lib) + 2) / 3
		out := make([]state.Target, 0, n)
		for _, id := range lib[:n] {
			out = append(out, state.Target{Obj: id})
		}
		return out, true
	case definedSpecEnchantedPlayer:
		// Forge's EnchantedPlayer on a Defined-position reader (Curse of
		// Misfortunes' `AttachedToPlayer$ EnchantedPlayer`): the seat the
		// resolving SOURCE -- an Aura/Curse -- enchants. The link is the
		// source object's own AttachedPlayer/HasAttachedPlayer pair, written
		// only by events.Attach's player branch. A source that is not attached
		// to a player resolves to NOBODY with ok=true (the fail-closed
		// convention of the absent-binding cases above): the caller acts on
		// nobody rather than guessing a seat, and it never falls through to a
		// wrong target. A departed seat is not filtered here -- whether the
		// seat is still a legal attach destination is the caller's own read.
		if o := g.Obj(c.Source); o != nil && o.HasAttachedPlayer && int(o.AttachedPlayer) < len(g.Players) {
			return []state.Target{{Player: o.AttachedPlayer, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecActivePlayer:
		// Forge's ActivePlayer: the player whose turn it is.
		return []state.Target{{Player: g.Active, IsPlayer: true}}, true
	case definedSpecAttackingPlayer:
		// Forge's AttackingPlayer: the combat's attacking player, the active
		// player, and only while a combat is under way (beginning of combat
		// through end of combat). Outside combat it names NOBODY with ok=true,
		// never the source.
		if g.Step >= state.StepBeginCombat && g.Step <= state.StepEndCombat {
			return []state.Target{{Player: g.Active, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecEnchantedController:
		// The controller of the permanent the source is attached to; an
		// unattached source (or a departed bearer) names nobody.
		if p, ok := playerEnchantedController(g, c.Source); ok {
			return []state.Target{{Player: p, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecEnchantedOwner:
		// The owner of the permanent the source is attached to; same
		// fail-closed convention as EnchantedController.
		if o := g.Obj(c.Source); o != nil && o.AttachedTo != 0 {
			if bearer := g.Obj(o.AttachedTo); bearer != nil {
				return []state.Target{{Player: bearer.Owner, IsPlayer: true}}, true
			}
		}
		return nil, true
	case definedSpecTopOrBottomOfLibrary:
		// Library order is top-first. These selectors name one known card, not
		// a player whose whole library should be searched; hidden-origin
		// ChangeZone therefore consumes the returned identity as its fetch list.
		lib := g.Zone(state.ZLibrary, c.Controller)
		if len(lib) == 0 {
			return nil, true
		}
		i := 0
		if spec == "BottomOfLibrary" {
			i = len(lib) - 1
		}
		return []state.Target{{Obj: lib[i]}}, true
	case definedSpecTriggeredOpponentVoted:
		// The canonical vote-finished carrier's two List$ referent sets
		// (trig:Vote): the players other than the TRIGGER SOURCE'S CONTROLLER
		// who voted for a choice that controller voted for / for a different
		// one. rules/trigger_referents' Vote case re-splits the carrier's raw
		// ballots against e.controllerOf(source) -- the vote caster's own
		// controller is never the anchor -- and the per-stack capture is
		// rebuilt by replay from the same event bytes. Absent (a non-vote
		// context) they fail closed to the empty set, ok=true -- the same
		// convention FlippedHeads/FlippedTails takes, so a reader acts on
		// nobody rather than guessing at a fallback target.
		ps := c.TriggeredOpponentsVotedSame
		if spec == "TriggeredOpponentVotedDiff" {
			ps = c.TriggeredOpponentsVotedDiff
		}
		out := make([]state.Target, 0, len(ps))
		for _, p := range ps {
			out = append(out, state.Target{Player: p, IsPlayer: true})
		}
		return out, true
	case definedSpecFlipResult:
		// Forge's RememberResult$ flip-result memory: DB$ FlipCoin |
		// RememberResult$ True, then a chained sub reading Defined$
		// FlippedHeads/FlippedTails (Goblin Assassin's tails sacrifice and
		// Mana Clash's ValidPlayers$ FlippedTails damage are the live
		// carriers). When RememberResult$ is True, effFlipCoin appends every
		// flip to Ctx.FlipMemory.Results, so the reader returns the real
		// flippers of that side rather than the empty set. A resolution with no
		// remembered result resolves to the empty set,
		// ok=true (fail closed to nobody, the pre-existing convention).
		wantHeads := spec == "FlippedHeads"
		var out []state.Target
		seen := make(map[state.PlayerID]bool)
		var results []FlipResult
		if c.FlipMemory != nil {
			results = c.FlipMemory.Results
		}
		for _, fr := range results {
			if fr.Heads != wantHeads || seen[fr.Player] {
				continue
			}
			seen[fr.Player] = true
			out = append(out, state.Target{Player: fr.Player, IsPlayer: true})
		}
		return out, true
	case definedSpecRemembered:
		return resolvedRemembered(h, c), true
	case definedSpecRememberedPlayer:
		// Forge's RememberedPlayer names the resolution's remembered PLAYER
		// entries only; a remembered CARD contributes no player (the plain
		// Remembered family's getDefinedPlayers rule, the same one
		// plainRememberedSelector and token.go's TokenAttacking reader encode).
		// The Toymaker's Trap's LoseLife on the remembered player charges the
		// opponent who guessed wrong -- before this case the
		// selector was unknown and Defined's plain-Remembered drop left it
		// charging NOBODY. An empty remembered-player pool is the known-empty
		// set (ok=true), never a fallback to the source.
		return playersOf(hostRemembered(h, c)), true
	case definedSpecExiled:
		// Forge's cast-cost PAID lists: the cards this cast's/activation's own
		// cost exiled or revealed (see paidCostTargets -- the one shared home
		// with count.go's refTargets case). A `Defined$ Exiled`/`Revealed`
		// reader acts on exactly the paid cards; an absent paid list is the
		// known-empty pool (ok=true, nobody), never a fallback to the source or
		// the chosen targets. This is NOT Object.ExiledWith: an ExileFromGrave
		// cost emits a plain MoveZone with no ExiledWith marker.
		return paidCostTargets(c, spec), true
	case definedSpecCounterPutCards:
		// Forge's "CounterPut" paid list: the creatures this ability's own
		// Blight<N> cost put -1/-1 counters on (Grub, Notorious Auntie's
		// "a copy of the blighted creature"). An unpaid list is the
		// known-empty pool, never a fallback to the source.
		return objTargets(c.Paid.CounterPut), true
	case definedSpecImprintedLKI:
		// Forge's LKI spelling of the imprint pile, distinct from the bare
		// "Imprinted" case below: the SOURCE's persistent imprint association,
		// deliberately NOT the RepeatEach subject binding "Imprinted" takes --
		// a delayed trigger registering after a RepeatEach loop must see every
		// token/card imprinted across the whole loop (Kharasha Foothills,
		// Shredder, Shadow Master's RememberObjects$ ImprintedLKI DelTrig),
		// not the last iteration's subject. All five corpus DelTrig carriers
		// read it exactly this way.
		return imprintPileTargets(g, c), true
	case definedSpecImprinted:
		// Two populations share the spelling. Inside a RepeatEach iteration
		// (this build's own binding) Forge's UseImprinted$ names the loop's
		// CURRENT SUBJECT: Heroism pumps it, Stench of Evil deals its damage
		// to its controller. Outside a loop iteration Imprinted names the
		// source's exile-gated persistent pile (CR 607.2a), while
		// ImprintedController reads the first live associated card's current
		// controller (including battlefield imprints such as Enchanter's Bane).
		// No corpus RepeatEach body resolves against a source that
		// also carries a persistent imprint, so the two never collide.
		if c.RepeatSubject.IsPlayer {
			return []state.Target{{Player: c.RepeatSubject.Player, IsPlayer: true}}, true
		}
		// Prefer the last-known controller the ChangeZone captured: events.Apply's
		// Move resets a battlefield departure's controller to its owner (CR
		// 400.7), so the live object answers the WRONG seat for a stolen
		// creature (Forge stores a Card LKI copy at the same point).
		if spec == "ImprintedController" {
			if p, ok := lkiControllerFor(c, c.RepeatSubject.Obj); ok {
				return []state.Target{{Player: p, IsPlayer: true}}, true
			}
		}
		if o := g.Obj(c.RepeatSubject.Obj); o != nil {
			if spec == "ImprintedController" {
				return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
			}
			return []state.Target{{Obj: c.RepeatSubject.Obj}}, true
		}
		if spec == "ImprintedController" {
			// Forge takes the first live card in the source's persistent
			// getImprintedCards list, without the object's CR 607.2a exile gate.
			// Keep the repeat subject/LKI path above authoritative when bound.
			for _, t := range rawImprintTargets(g, c) {
				if o := g.Obj(t.Obj); o != nil {
					return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
				}
			}
			return nil, true
		}
		// The CR 607.2a exile gate holds for EVERY ordinary Defined$ caller --
		// including an empty read: an imprint association naming a battlefield
		// object is not in the pile (CR 607.2a links only while the card stays
		// in exile), and no fallback may reintroduce it here. The consumers
		// that need Forge's ungated getImprintedCards read keep their own
		// scoped raw read: damage.go's damageSourceSpecTargets (which falls
		// back to rawImprintTargets on exactly this empty set) and count.go's
		// refTargets Imprinted case. Do not widen this one -- the regression
		// TestDefinedImprintedKeepsTheExileGate pins it.
		return imprintPileTargets(g, c), true
	case definedSpecRememberedCard:
		// Forge's RememberedCard names the resolution's remembered CARD entries
		// in remember order: the ChooseCard answers RememberChosen$ captured
		// (Dreams of Steel and Oil's "Exile the chosen cards" -- a mixed-Hand
		// Origin$ whose two picks must BOTH move), the manifest family's
		// RememberManifested$ capture (Valgavoth's Onslaught's counters) and
		// the imprint seeds. The reading matches this package's own
		// RememberObjects$/RememberSacrificed$ consumers (the misc.go remember
		// walk, cardflow.go's Atsushi seed): every non-player Ctx.Remembered
		// entry. Being known here also keeps the fetch-list classifier honest
		// -- a mixed-Hand Origin$ carrying it stays on the already-answered
		// object path instead of the source default.
		var remembered []state.Target
		for _, t := range c.Remembered {
			if !t.IsPlayer {
				remembered = append(remembered, t)
			}
		}
		return remembered, true
	case definedSpecChosen:
		// ChooseCard/ChoosePlayer bind the current resolution's most recent
		// choice here. This is deliberately distinct from Remembered: Forge
		// only copies the answer there when RememberChosen$ is set. A later,
		// independently resolving ability reads the same event-backed choice
		// from its source permanent.
		return ChosenTargets(g, c), true
	case definedSpecPlayerIsRemembered:
		// Forge's Player.IsRemembered names the source permanent's persistent
		// player-Remembered list -- the same set the filter spelling of the
		// same name reads (MatchesPlayerSpecFrom). The resolution-time
		// remember stays the fallback for a context with no source or an
		// empty persistent list (Only Blood Ends Your Nightmares' RepeatEach
		// remembers its current opponent only in the resolution; a mid-chain
		// ChoosePlayer's RememberChosen$ answer is in both). Sower of
		// Discord is why the persistent list wins: its DamageDoneOnce half
		// reflects damage onto the card's remembered player, and the event
		// role a Damage trigger captures (Ctx.Remembered = the damaged
		// player) is not a remember at all.
		if o := g.Obj(c.Source); o != nil {
			if ps := playersOf(o.Remembered); len(ps) > 0 {
				return ps, true
			}
		}
		return playersOf(c.Remembered), true
	case definedSpecPlayerChosen:
		// Forge's Player.Chosen names the most recent ChoosePlayer answer:
		// the in-flight choice while this resolution holds one (the mid-chain
		// family -- Booby Trap, Infernal Denizen, Cruel Entertainment -- and
		// the current-resolution convention ChosenPlayer above keeps), else
		// the source permanent's event-backed choice. Sower of Discord is why
		// the persistent fallback matters: its DamageDoneOnce half reflects
		// damage onto the card's chosen player from a trigger resolution
		// that itself chose nothing.
		if c.ChosenValid {
			return playersOf(c.Chosen), true
		}
		if ps := playersOf(c.Chosen); len(ps) > 0 {
			return ps, true
		}
		if o := g.Obj(c.Source); o != nil {
			return playersOf(o.Chosen), true
		}
		return nil, true
	case definedSpecRememberedController:
		return rememberedControllersLKI(h, c), true
	case definedSpecNonRememberedController:
		// Forge builds these as set complements: Non = every player in turn
		// order minus RememberedController, OppNon = the activating player's
		// opponents minus RememberedController (AbilityUtils.getDefinedPlayers).
		// With nothing remembered the suffix removes nobody, so every player
		// (every opponent) qualifies; every remembered controller is removed,
		// not just the first live one.
		excluded := make(map[state.PlayerID]bool)
		for _, t := range rememberedControllersLKI(h, c) {
			excluded[t.Player] = true
		}
		var out []state.Target
		for _, p := range g.AliveFrom(c.Controller) {
			if excluded[p] || (spec == "OppNonRememberedController" && p == c.Controller) {
				continue
			}
			out = append(out, state.Target{Player: p, IsPlayer: true})
		}
		return out, true
	case definedSpecRememberedOwner:
		return ownersOf(g, hostRemembered(h, c)), true
	case definedSpecTargetedController:
		// Forge's TargetedController: the controllers of the target objects. A
		// target player contributes nothing, or Blightning's second discard
		// leg would make "that player" discard twice. A target that has left
		// the battlefield answers with the controller captured when the
		// resolution began (CR 608.2h; Forge's getChangeZoneLKIInfo): the live
		// object's controller was reset to its owner by the departure.
		return controllersOf(g, targetsControllerLKI(g, c, objectTargets(chainTargets(c)))), true
	case definedSpecTargetedPlayer:
		return targetedPlayers(c), true
	case definedSpecTargetedOwner:
		// The OWNER (CR 108.3) of the resolving ability's targets, not their
		// controller: Chaos Warp's DBDig sub-ability ("The owner of target
		// permanent ... reveals the top card of THEIR library") and Palace
		// Jailer's EffectOwner$ arm. An object target maps to its owner, a
		// player target to itself, no targets (or a departed object) yields
		// the EMPTY set with ok=true -- the fail-closed direction, never the
		// source controller. The same ownersOf helper RememberedOwner calls.
		return ownersOf(g, c.Targets), true
	case definedSpecChosenController:
		return controllersOf(g, c.Chosen), true
	case definedSpecChosenCardController:
		// Forge's ChosenCardController (Deflecting Palm's retaliation, New Way
		// Forward's redirect): the controller of the chosen CARD. The chosen
		// binding is the same one ChosenCard reads -- the in-flight choice
		// while this resolution holds one, else the source object's
		// event-backed chosen list -- reduced to its controllers. An unbound
		// choice yields nothing, so the body acts on nobody rather than
		// inventing a seat.
		return controllersOf(g, ChosenTargets(g, c)), true
	case definedSpecCardController:
		// Forge's CardController (AbilityUtils.getDefinedPlayers): the
		// ANCHORING card's controller -- the resolving context's source. The
		// corpus spellings: aura barbs' RelativeTarget$ pairing (each
		// enchantment damages its own controller -- emitFromEachSource's
		// per-source ctx anchors Source on the damage source), Xantcha,
		// Sleeper Agent's "Xantcha's controller loses 2 life", Traumatic
		// Prank's animated creature's "deals 1 damage to you". A detached
		// source (the object gone) yields nothing, never a guessed seat.
		if o := g.Obj(c.Source); o != nil {
			return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecCardOwner:
		// Forge's CardOwner (Gandalf, Wandering Wizard's "Gandalf's owner
		// shuffles him"): the source object's owner (CR 108.3). A gone source
		// yields nothing.
		if o := g.Obj(c.Source); o != nil {
			return []state.Target{{Player: o.Owner, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecOriginalHostController:
		// The controller of the OriginalHost object (the grantor for a
		// granted ability, else the source): Hold for Ransom's granted "{7}:
		// Hold for Ransom's controller sacrifices it" names the Aura's
		// controller, not the enchanted creature's.
		host := c.Source
		if c.Grantor != 0 {
			host = c.Grantor
		}
		if o := g.Obj(host); o != nil {
			return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecTargeted:
		// Forge's Targeted is the union of every target choice down the
		// root's SubAbility$ chain (SpellAbility.getAllTargetChoices). It
		// differs from the resolving SA's own Ctx.Targets only when the chain's
		// link targets were announced up front and the resolution bound their
		// union (Ctx.AllTargets: rules' chainTargetUnion) -- Uldaros Theorix's
		// and Urgent Necropsy's untargeted "exile/destroy them" tail link.
		return copyTargets(refTargetUnion(c)), true
	case definedSpecTargetedCard:
		// Forge's Targeted/TargetedCard card list: the target CARDS of every
		// target choice in the chain. Player targets are not cards, so they
		// drop; with no card target it is the known-empty set, never the
		// source (Will of the Sultai's "It gains trample", Jon Irenicus's
		// counters on the donated creature).
		var out []state.Target
		for _, t := range objectsOf(refTargetUnion(c)) {
			if t.Obj != 0 {
				out = append(out, t)
			}
		}
		return out, true
	case definedSpecRememberedFirst:
		// Forge's getFirstRemembered, when it is a card: the first object
		// entry of the resolved Remembered list (Parallel Thoughts' top card
		// of the exiled pile). An empty pile is the known-empty set.
		if objs := objectsOf(resolvedRemembered(h, c)); len(objs) > 0 {
			return objs[:1:1], true
		}
		return nil, true
	case definedSpecParentTarget:
		// The NEAREST targeting parent link's targets (parent_targets.go).
		return copyTargets(parentLinkTargets(c)), true
	case definedSpecParentTargetedController:
		// Forge's getDefinedPlayers "ParentTargetedController": the
		// controllers of the ParentTarget cards (Intruder's Inquisition's
		// "its controller discards" names the creature DBDamage targeted).
		return controllersOf(g, parentLinkTargets(c)), true
	case definedSpecThisTargetedCard:
		// A sub link's own ValidTgts$ answer is PickedTargets (even when
		// empty: "up to one" answered with none); Ctx.Targets is the chain
		// root's list. CR 115.1, 608.2b.
		if c.PickedTargets != nil {
			return copyTargets(c.PickedTargets), true
		}
		return copyTargets(c.Targets), true
	case definedSpecTriggeredAttackers:
		// Forge's plural attack-batch referent (Love on the Battlefield's
		// "those creatures gain first strike"): the attackers the
		// AttackersDeclared trigger fired for. The queue entry's Remembered
		// carries the declared batch (triggerRemembered's DeclareAttackers
		// case), so this resolves the whole per-defender attacker group.
		return objectsOf(c.Remembered), true
	case definedSpecTriggeredTargetLKICopy:
		// "That permanent/player": the role the CAUSING mode captured, so the
		// mode decides and no card name is involved (CR 603.2, 608.2c).
		//
		//  - Attached: the BEARER the Attached referent walk captured
		//    (triggerReferents' Attached case) -- Enormous Energy Blade's "tap
		//    that creature". Only that walk sets TriggerBearer.
		//  - BecomesTarget(Once): the TARGETED object (Cloud Cover's "return
		//    that permanent", Cowardice, Horobi), which is the TriggerTarget
		//    role becomesTargetReferent captured. BecomesTarget is the ONE
		//    mode that records the targeting action on TriggerStack
		//    (triggerReferents' BecomesTarget case: "ev.Obj is the targeting
		//    spell/ability"), so that role -- not the mode-agnostic
		//    TriggerTarget read, which DamageDone also fills -- is what marks
		//    this arm: every other mode keeps the Remembered fallback below
		//    byte for byte. Before this arm the spelling answered Remembered
		//    here, i.e. the targeting SPELL or ability, so the bounce, destroy
		//    and gain-control bodies acted on or found nothing at all.
		//    The plain TriggeredTarget spelling (definedSpecTriggeredTarget)
		//    already prefers this same role, so the two agree.
		//  - Every other mode: Remembered, exactly as it always resolved.
		if c.TriggerBearer != 0 {
			return []state.Target{{Obj: c.TriggerBearer}}, true
		}
		if c.TriggerStack != 0 && (c.TriggerTarget.Obj != 0 || c.TriggerTarget.IsPlayer) {
			return []state.Target{c.TriggerTarget}, true
		}
		// An object that changed zones since the trigger fired is a new object
		// the ability does not refer to (CR 400.7): Sporogenic Infection's "destroy
		// it" finds nothing once the creature it enchanted died and came back.
		return dropTriggerRememberedMoved(c, objectsOf(c.Remembered)), true
	case definedSpecTriggeredObject:
		if c.DelayedObject != 0 {
			return []state.Target{{Obj: c.DelayedObject}}, true
		}
		return objectsOf(c.Remembered), true
	case definedSpecTriggeredCard:
		// The engine does not model LKI copies, new-object identity or the
		// ability-vs-card distinction separately: every one of these forms
		// names the same Remembered object entry a trigger captured.
		// TriggeredObject/TriggeredObjectLKICopy are the event-object
		// spellings the CounterPlayerAddedAll batch triggers read (Rikku's
		// RememberObjects$ TriggeredObjectLKICopy on its DB$ Effect body) --
		// the triggering event's object, exactly what triggerRemembered seeds
		// Remembered with for every non-zero ev.Obj. It is also the object a
		// Mode$ Unattached trigger became unattached FROM (the former bearer
		// engine/rules/trigger_match.go's triggerRemembered carries on the event's
		// IDs): the Grafted Exoskeleton cycle reads it as its SacrificeAll
		// referent, so it must resolve like the rest of the family rather
		// than fall through to the source-default fallback.
		// TriggeredSourceSA is the targeting spell/ability a BecomesTarget
		// trigger captured (Reality Smasher's counter, Kira's and the
		// glasskite family's counters -- 18 corpus files); its Controller
		// variant resolves in unlessPayerTargets, its object here.
		// The TriggeredBlocker spellings moved OUT of this case (trig:Blocks):
		// a Blocks trigger's Remembered carries the pair's ATTACKER, so the
		// blocker role is the only exact referent -- see the case below.
		return triggeredCardGroup(c), true
	case definedSpecRememberedLKI:
		// The LKI spelling of the Remembered$ group names the SAME object set
		// the RememberedLKI ref group (engine/effects/count.go rememberedLKIGroup)
		// resolves -- Forge's remembered list, which never contains the event
		// object the trigger fired on. It was previously grouped with the
		// Triggered* family above and read objectsOf(c.Remembered) raw, so a
		// firing trigger's fire-time capture (the trigger's own source, for
		// the ChangesZone self-trigger every `ConditionDefined$ RememberedLKI`
		// gate reads) satisfied the gate even when nothing was remembered --
		// Nurturing Pixie's ETB returned no permanent, yet its self-capture
		// (itself, a permanent) made ConditionPresent$ Card.Permanent true and
		// granted the +1/+1 counter. Route it through the one capture-excluding
		// RememberedLKI resolver so this defined set and the count path cannot
		// disagree: the seeded capture occurrence is dropped (an explicit
		// later remember of the same object is kept) while genuine source
		// memory -- RememberLKI$ True on the source itself, Cosima's self-return
		// and Riders of the Mark's RememberChanged$ -- is retained. Only the
		// object entries are named, matching the family above and the LKI
		// spelling's object-only read.
		return objectsOf(rememberedLKIGroup(h, c)), true
	case definedSpecTriggeredBlocker:
		// The pair's BLOCKER (trig:Blocks): prefer the fire-time TriggerBlocker
		// role when the Blocks capture set it (Remembered names the attacker
		// there); the role-absent fallback -- the AttackerBlockedByCreature
		// queue entries, whose Remembered IS the blocker, and hand-built
		// contexts -- keeps the old Remembered read, so the Flanking shapes
		// resolve exactly as before this field existed.
		if c.TriggerBlocker != 0 {
			return []state.Target{{Obj: c.TriggerBlocker}}, true
		}
		return objectsOf(c.Remembered), true
	case definedSpecTriggeredAttacker:
		// The singular attacker spellings (trig:Attacks and the
		// AttackersDeclared family): prefer the fire-time TriggerCard role.
		// For Attacks the queue point binds it to that instance's own
		// attacker (CR 508.3a/603.2c), so the read names exactly one. For the
		// AttackersDeclared family triggerReferents still zeroes it when
		// several declared attackers matched, because one queued batch
		// trigger cannot name a singular attacker: the role-absent fallback
		// keeps the old Remembered read for that multi-match case and for
		// hand-built contexts (the plural TriggeredAttackers spelling is the
		// batch read). An attacker that changed zones since the trigger fired
		// is a new object the ability does not refer to (CR 400.7): Grasping
		// Shadows' "it gains deathtouch and lifelink" finds nothing once the
		// attacker died and returned transformed.
		return dropTriggerRememberedMoved(c, triggeredAttackerLKI(c)), true
	case definedSpecDelayTriggerRememberedLKI:
		// The registration's own capture (objects only, the LKI spelling's
		// read), with the pre-field fallback to Remembered for a context
		// built without one.
		if len(c.DelayedRemembered) > 0 {
			return objectsOf(c.DelayedRemembered), true
		}
		return objectsOf(c.Remembered), true
	case definedSpecDelayTriggerRemembered:
		// The delayed trigger's remembered set AS-IS, players included: a DelayedTrigger registration that remembered a
		// PLAYER (Arcane Denial's RememberObjects$ RememberedController —
		// "Its controller may draw up to two cards" names the countered
		// spell's CONTROLLER, a player, never an object) must resolve to
		// that player for the Draw the Execute$ runs; the objectsOf read
		// above dropped the entry and the whole draw silently
		// no-oped. Object-remembered registrations are unchanged (the set is
		// passed through verbatim); the LKI forms above keep the objects-only
		// read their LKI semantics name.
		if len(c.DelayedRemembered) > 0 {
			return copyTargets(c.DelayedRemembered), true
		}
		return copyTargets(c.Remembered), true
	case definedSpecTriggeredSpellAbility:
		// The activation arm: an ability-cast trigger's Remembered
		// names the SOURCE PERMANENT (an AbilityPush's Obj -- the minted
		// ability wrapper never travels on the event), so the fire-time
		// TriggerAbility role is the only exact referent: the wrapper is on
		// the stack and a copy/counter/rewrite of it is stack-legal. The
		// role-absent fallback (the spell-cast arm, where Remembered IS the
		// cast spell, and hand-built contexts) keeps the Remembered entry.
		if c.TriggerAbility != 0 {
			return []state.Target{{Obj: c.TriggerAbility}}, true
		}
		return objectsOf(c.Remembered), true
	case definedSpecTriggeredSpellAbilityTargets:
		// Forge's SpellAbilityTargets triggering object: the union of every
		// target choice of the cast spell, root then each chain link. The
		// spell is resolved as the TriggeredSpellAbility arm does; a spell
		// that is gone or targets nothing is a KNOWN empty set, never the
		// source (Storm, Windrider must not pump itself).
		var out []state.Target
		spells := []state.Target{}
		if c.TriggerAbility != 0 {
			spells = append(spells, state.Target{Obj: c.TriggerAbility})
		} else {
			spells = objectsOf(c.Remembered)
		}
		for _, sp := range spells {
			if o := h.Game().Obj(sp.Obj); o != nil {
				out = append(out, o.Targets...)
				out = append(out, o.SubTargets...)
			}
		}
		return dedupeTargets(out), true
	case definedSpecTriggeredTarget:
		// The object or player that received the triggering event. Spiteful
		// Shadows uses this as a DamageSource$: the enchanted creature, not the
		// Aura whose trigger is resolving, deals the reflected damage. Preserve
		// the target's kind here; callers that require an object (the damage
		// rider) already reject player entries rather than guessing. When the
		// causing event's mode did not capture a TriggerTarget (a hand-built
		// context), fall back to the chosen targets -- Defined's pre-branch
		// convention for a trigger selector whose provenance was not recorded.
		if c.TriggerTarget.Obj != 0 || c.TriggerTarget.IsPlayer {
			return []state.Target{c.TriggerTarget}, true
		}
		return copyTargets(c.Targets), true
	case definedSpecTriggeredSource:
		// The damage source the causing event recorded
		// (TriggerContext.TriggerSource): a DamageDone execute's "that source
		// deals ..." reading, and its PLURAL batch spelling (Zurgo and
		// Ojutai's `ChooseFromDefined$ TriggeredSources` -- the Dragon that
		// dealt the combat damage the trigger fired for, the same role
		// choose_control's definedCardPool resolves the spelling through).
		// Prefer the event role when the firing trigger captured one -- for a
		// DamageDone trigger Remembered holds the
		// DAMAGED object, so the old objectsOf fallback names the recipient,
		// not the dealer. TriggeredSourceLKICopy is the LKI spelling of the
		// same role (47 corpus Defined$ lines over 42 files: Quilled
		// Greatwurm's "put that many +1/+1 counters on it", the DamageDone
		// "destroy that creature" family). It used to be unrecognised, so
		// Defined fell back to the ability's SOURCE and the counters or the
		// destroy landed on the trigger's host instead of the dealer; this reads
		// the live object, as the TriggeredCardLKICopy spelling does. The
		// fallback keeps a non-trigger context behaving exactly as before.
		if c.TriggerSource != 0 {
			return []state.Target{{Obj: c.TriggerSource}}, true
		}
		return objectsOf(c.Remembered), true
	case definedSpecTriggeredSourceSAController:
		// The controller of the source/target the causing event recorded:
		// Flameblade Angel's and Harsh Justice's "deals 1 damage to that
		// source's controller", Greatbow Doyen's "to that creature's
		// controller". TriggeredSourceSAController is the same role for a
		// BecomesTarget/BecomesTargetOnce trigger's CAUSING spell or ability
		// (Leyline of Combustion's 2 damage and Ashenmoor Liege's 4 life are
		// paid to the targeting spell's controller, never the Leyline's or
		// the Liege's); the trigger captures that source in TriggerSource,
		// so it resolves through the identical read. The source spellings
		// share TriggeredSourceController -- the same resolver the
		// OptionalDecider$ consumer reads (engine/rules/trigger_queue.go
		// deciderFromSpec) -- so both reads of one spelling agree wherever
		// the role is absent.
		if spec == "TriggeredTargetController" {
			if c.TriggerTarget.IsPlayer {
				return []state.Target{{Player: c.TriggerTarget.Player, IsPlayer: true}}, true
			}
			ref := c.TriggerTarget.Obj
			if ref == 0 && len(c.Remembered) > 0 {
				ref = c.Remembered[0].Obj
			}
			if o := g.Obj(ref); o != nil {
				return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
			}
			return nil, true
		}
		if p, ok := TriggeredSourceController(g, c.TriggerContext, c.Remembered); ok {
			return []state.Target{{Player: p, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecTriggeredTargets:
		// The batch's matching TARGET set (trig:DamageAll): Breeches, Brazen
		// Plunderer's "exile the top card of each of those opponents'
		// libraries" reads Defined$ TriggeredTargets -- every target the
		// batch's matching Damage events named, players and objects both, in
		// first-seen order. An absent set falls back to the singleton
		// TriggeredTarget semantics (the same role-absent convention).
		if len(c.TriggerDamageTargets) > 0 {
			return copyTargets(c.TriggerDamageTargets), true
		}
		return definedSpec(h, c, "TriggeredTarget")
	case definedSpecTriggeredSourcesController:
		// The controllers of the batch's matching SOURCE set (trig:DamageAll):
		// Nelly Borca's "you and the controller of those creatures each draw a
		// card" reads Defined$ TriggeredSourcesController & You. Controllers
		// are read live at resolution (the singular spelling's read) and
		// deduplicated in first-seen source order; a controller whose source
		// object is gone contributes nothing. An absent set falls back to the
		// singular TriggeredSourceController semantics.
		if len(c.TriggerDamageSources) > 0 {
			var out []state.Target
			seen := map[state.PlayerID]bool{}
			for _, id := range c.TriggerDamageSources {
				if o := g.Obj(id); o != nil && !seen[o.Controller] {
					seen[o.Controller] = true
					out = append(out, state.Target{Player: o.Controller, IsPlayer: true})
				}
			}
			return out, true
		}
		return definedSpec(h, c, "TriggeredSourceController")
	case definedSpecConvoked:
		// CR 702.66's "each creature that convoked it": the
		// creatures the caster tapped to help pay for the resolving spell's
		// cast, carried by the pay-time CastInfo's FlagConvoked IDs into
		// Object.Convoked (Lethal Scheme's connive sub while the spell is on
		// the stack; Venerated Loxodon's and Zephyr Singer's ETB triggers
		// after it resolves into a permanent). Absent (a cast with no
		// convoke, a copy, a creature that left play) resolves to the EMPTY
		// set, ok=true -- the same convention FlippedHeads/FlippedTails
		// takes, so a reader acts on nobody rather than guessing at a
		// fallback target.
		if o := g.Obj(c.Source); o != nil {
			out := make([]state.Target, 0, len(o.Convoked))
			for _, id := range o.Convoked {
				if g.Obj(id) != nil {
					out = append(out, state.Target{Obj: id})
				}
			}
			return out, true
		}
		return nil, true
	case definedSpecPromised:
		// CR 702.168: the opponent the resolving source's cast promised a
		// gift (Wear Down's `DB$ Draw | Defined$ Promised`, Valley Rally's
		// `TokenOwner$ Promised`, Perch Protection's `DB$ AddTurn | Defined$
		// Promised`). The read is Object.GiftPromisedTo, the event-backed
		// promise the cast-flow GiftPromise election folded -- the SAME one
		// home the PromisedGift predicate and the Count$PromisedGift head
		// read. No promise (a declined election, a card never cast) or a
		// source without one resolves to NOBODY with ok=true, the
		// FlippedHeads/fail-closed convention: a reader acts on nobody rather
		// than guessing at a fallback target. The promised player still being
		// alive is not required -- `they draw a card` on a departed opponent
		// is the spell's own resolution, not a targeting requirement.
		if o := g.Obj(c.Source); o != nil && o.CastFlags&state.FlagPromisedGift != 0 {
			if int(o.GiftPromisedTo) < len(g.Players) {
				return []state.Target{{Player: o.GiftPromisedTo, IsPlayer: true}}, true
			}
		}
		return nil, true
	case definedSpecPromisedSnapshot:
		// CR 702.168c: the promised receiver a PERMANENT's gift trigger
		// carries. The receiver is snapshotted at queue time (rules'
		// altCostEnter reads the entering object's GiftPromisedTo), rides the
		// KeywordTriggerPush payload as Remembered, and the body's
		// Defined$/TokenOwner$ Promised referents are rewritten to this
		// spelling at the mint (events.Apply's KeywordTriggerPush gift arm):
		// the gift resolves independently of its source (CR 112.7a), and
		// events.Move clears the source's live promise the moment the
		// permanent leaves the battlefield -- the very interaction the
		// respondable trigger's response window makes real. Resolves to the
		// snapshot's player; a payload without one (a malformed push, a mint
		// that carried no IDs) fail-closes to NOBODY with ok=true, the
		// FlippedHeads convention. It deliberately never falls back to the
		// live "Promised" read above -- that is the CR 702.168b
		// spell-resolution path's own referent, and mixing them would make a
		// resolved gift depend on whichever read happened to succeed.
		for _, t := range c.Captured {
			if t.IsPlayer {
				if int(t.Player) < len(g.Players) {
					return []state.Target{{Player: t.Player, IsPlayer: true}}, true
				}
				return nil, true
			}
		}
		return nil, true
	case definedSpecReplacedCard:
		// The card a zone-change replacement is acting on. Outside such a
		// replacement (or after the object ceased to exist), resolve nothing.
		if c.Repl.Replaced != 0 && g.Obj(c.Repl.Replaced) != nil {
			return []state.Target{{Obj: c.Repl.Replaced}}, true
		}
		return nil, true
	case definedSpecReplacedCards:
		// The whole plural replaced-instruction batch (the bare spelling of
		// the dotted `ReplacedCards <qualifier>` arm above). An absent or
		// empty batch is a known-empty result, never a source fallback.
		var out []state.Target
		for _, id := range c.Repl.Cards {
			if id != 0 && g.Obj(id) != nil {
				out = append(out, state.Target{Obj: id})
			}
		}
		return out, true
	case definedSpecReplacedTarget:
		// Damage replacements may affect either an object or a player. Preserve
		// that distinction rather than deriving a player through object zero.
		if c.Repl.Target.IsPlayer {
			if int(c.Repl.Target.Player) < len(g.Players) {
				return []state.Target{c.Repl.Target}, true
			}
			return nil, true
		}
		if c.Repl.Target.Obj != 0 && g.Obj(c.Repl.Target.Obj) != nil {
			return []state.Target{c.Repl.Target}, true
		}
		return nil, true
	case definedSpecReplacedSource:
		if c.Repl.Source != 0 && g.Obj(c.Repl.Source) != nil {
			return []state.Target{{Obj: c.Repl.Source}}, true
		}
		return nil, true
	case definedSpecReplacedSourceController:
		if o := g.Obj(c.Repl.Source); o != nil && int(o.Controller) < len(g.Players) {
			return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecReplacedCardController:
		// The replaced card's current controller (Land Equilibrium, The
		// Doctor's Tomb). Nobody outside a replacement or once it is gone.
		if o := g.Obj(c.Repl.Replaced); o != nil && int(o.Controller) < len(g.Players) {
			return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecReplacedCardLKIController:
		// The controller captured when the replacement matched, before the
		// body's move reset it to the owner (CR 400.7; Ugin's Nexus). Falls
		// back to the live controller when nothing was captured.
		if c.Repl.HasReplacedController && int(c.Repl.ReplacedController) < len(g.Players) {
			return []state.Target{{Player: c.Repl.ReplacedController, IsPlayer: true}}, true
		}
		if o := g.Obj(c.Repl.Replaced); o != nil && int(o.Controller) < len(g.Players) {
			return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecReplacedTargetController:
		if c.Repl.Target.IsPlayer {
			return []state.Target{c.Repl.Target}, true
		}
		if o := g.Obj(c.Repl.Target.Obj); o != nil && int(o.Controller) < len(g.Players) {
			return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecTriggeredDefendingPlayer:
		if out := oneTriggerPlayer(c.DefendingPlayer); out != nil {
			return out, true
		}
		return playersOf(c.Remembered), true
	case definedSpecTriggeredPlayer:
		if out := oneTriggerPlayer(c.TriggerPlayer); out != nil {
			return out, true
		}
		return playersOf(c.Remembered), true
	case definedSpecTriggeredAttackingPlayer:
		if out := oneTriggerPlayer(c.AttackingPlayer); out != nil {
			return out, true
		}
		return nil, true
	case definedSpecTriggeredAttackedTarget:
		if out := oneTriggerPlayer(c.AttackedTarget); out != nil {
			return out, true
		}
		return nil, true
	case definedSpecTriggeredActivator:
		if out := oneTriggerPlayer(c.TriggerActivator); out != nil {
			return out, true
		}
		return nil, true
	case definedSpecTriggeredCardController:
		if p, ok := TriggeredCardController(g, c.TriggerContext, c.Remembered); ok {
			return []state.Target{{Player: p, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecTriggeredCardOwner:
		// These selectors use the triggering card's immutable owner (CR
		// 108.3), never a remembered-object fallback. A stolen creature that
		// dies is still its owner's (Oft-Nabbed Goat's "its owner draws").
		// If TriggerCard is absent or no longer resolves, both forms fail
		// closed to the empty set rather than guessing from the source.
		triggered := g.Obj(c.TriggerCard)
		if triggered == nil {
			return nil, true
		}
		if spec == "TriggeredCardOwner" {
			return []state.Target{{Player: triggered.Owner, IsPlayer: true}}, true
		}
		var out []state.Target
		for _, p := range g.AliveFrom(0) {
			if p != triggered.Owner {
				out = append(out, state.Target{Player: p, IsPlayer: true})
			}
		}
		return out, true
	case definedSpecTriggeredCardOpponent:
		// Each opponent of the triggering card's controller (Standstill's "each
		// of that player's opponents"), through the one shared
		// TriggeredCardController resolver. No resolvable triggering card
		// names nobody, never the source's controller.
		p, ok := TriggeredCardController(g, c.TriggerContext, c.Remembered)
		if !ok {
			return nil, true
		}
		var out []state.Target
		for _, q := range g.AliveFrom(c.Controller) {
			if q != p {
				out = append(out, state.Target{Player: q, IsPlayer: true})
			}
		}
		return out, true
	case definedSpecTriggeredAttackerOwner:
		// The owner (CR 108.3) of the singular triggering attacker, so a
		// stolen attacker's owner is named, not the thief (Nihiloor). Read
		// the undropped LKI group: the attacker may have left the
		// battlefield before this trigger resolves, and CR 608.2h still
		// names its owner (the CR 400.7 drop belongs to the affected-object
		// reads, never to the owner).
		for _, t := range triggeredAttackerLKI(c) {
			if o := g.Obj(t.Obj); o != nil && int(o.Owner) < len(g.Players) {
				return []state.Target{{Player: o.Owner, IsPlayer: true}}, true
			}
		}
		return nil, true
	case definedSpecTriggeredCombatantController:
		// The controller of the triggering event's attacker or blocker. The
		// Blocks mode captures both roles per pair (engine/rules/trigger_match.go's
		// checkBlocksTriggers); TriggeredBlockerController prefers the
		// captured TriggerBlocker and TriggeredAttackerController the captured
		// AttackingPlayer role. The role-absent fallback is the remembered
		// object's controller through the one shared TriggeredCardController
		// resolver -- the AttackerBlockedByCreature queue entries (Remembered
		// = the blocker) and hand-built contexts resolve exactly as before
		// the Blocks capture existed.
		if spec == "TriggeredBlockerController" && c.TriggerBlocker != 0 {
			if o := g.Obj(c.TriggerBlocker); o != nil {
				return []state.Target{{Player: o.Controller, IsPlayer: true}}, true
			}
			return nil, true
		}
		if spec == "TriggeredAttackerController" && c.AttackingPlayer.IsPlayer {
			return []state.Target{{Player: c.AttackingPlayer.Player, IsPlayer: true}}, true
		}
		if p, ok := TriggeredCardController(g, c.TriggerContext, c.Remembered); ok {
			return []state.Target{{Player: p, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecExiledWith:
		return exiledWithSet(g, c), true
	case definedSpecEquipped:
		// The corpus spells this three ways depending on whether the source
		// is Equipment, an Aura, or a generic script; all three name the
		// same field.
		if o := g.Obj(c.Source); o != nil {
			if o.AttachedTo != 0 && g.Obj(o.AttachedTo) != nil {
				return []state.Target{{Obj: o.AttachedTo}}, true
			}
			// The source left the battlefield as a cost ("{5}, Sacrifice
			// this Aura: Exile enchanted creature"): the move fold cleared
			// AttachedTo but kept the pre-clear bearer as LastBearer, which
			// is the last-known-information read CR 608.2h asks for. The
			// fallback is only for a source that is OFF the battlefield: a
			// source still on the battlefield that is merely unattached (a
			// bearer that died, an Equipment returned unattached) has no
			// "enchanted/equipped creature" and must resolve to nothing,
			// never to a stale LastBearer (CR 400.7: the returned permanent
			// is a new object).
			//
			// The bearer must also be the same object the Aura left: a
			// bearer that was flickered after the Aura attached re-entered
			// with an entry Timestamp newer than the Aura's attach stamp
			// (LayerStamp survives the Aura's departure), so the id now names
			// a new object (CR 400.7) and the Aura's LKI bearer no longer
			// exists (CR 608.2h).
			if o.Zone != state.ZBattlefield && lkiBearer(g, o) != 0 {
				return []state.Target{{Obj: o.LastBearer}}, true
			}
		}
		return nil, true
	case definedSpecOpponent:
		var out []state.Target
		for _, p := range g.AliveFrom(c.Controller) {
			if p != c.Controller {
				out = append(out, state.Target{Player: p, IsPlayer: true})
			}
		}
		return out, true
	case definedSpecReplacedPlayer:
		// The draw-er of the replaced Draw event (Breathstealer's Crypt draws
		// and reveals for "that player"). Set only on a Draw replacement's
		// own context; nil outside one.
		if c.Repl.Player.IsPlayer {
			return []state.Target{{Player: c.Repl.Player.Player, IsPlayer: true}}, true
		}
		return nil, true
	case definedSpecNonReplacedPlayer:
		// Every OTHER player (Zur's Weirding: "any other player may pay 2
		// life"), in AliveFrom order, excluding the draw-er.
		if !c.Repl.Player.IsPlayer {
			return nil, true
		}
		var out []state.Target
		for _, p := range g.AliveFrom(0) {
			if p != c.Repl.Player.Player {
				out = append(out, state.Target{Player: p, IsPlayer: true})
			}
		}
		return out, true
	case definedSpecPlayer:
		// Every player, in APNAP order from the active player (CR 101.4): an
		// each-player choice (discard, sacrifice) is asked active player first,
		// whoever controls the ability.
		var out []state.Target
		for _, p := range g.AliveFrom(g.Active) {
			out = append(out, state.Target{Player: p, IsPlayer: true})
		}
		return out, true
	}
	// TriggeredDefender(.qualifier): the defending player the firing Attacks/
	// AttackersDeclared trigger's event names (c.DefendingPlayer -- Myr
	// Battlesphere's "deals X damage to the player or planeswalker it's
	// attacking", whose script spells the referent TriggeredDefender while
	// the engine's own binding is TriggeredDefendingPlayer). A qualifier is
	// evaluated the same way the Player fallback below evaluates one; an
	// unmet qualifier fails closed to the empty set, never a guessed
	// fallback. Outside a combat trigger the role is absent and the set is
	// empty. A qualified (player-valued) spelling names nobody when the
	// attacker is attacking a planeswalker or battle (c.DefenderObj): the
	// defender is that object, which Raid Bombardment's companion arm "Valid
	// Planeswalker.TriggeredDefender" names instead.
	if base, qual, _ := strings.Cut(spec, "."); base == "TriggeredDefender" && !strings.Contains(spec, " & ") {
		if !c.DefendingPlayer.IsPlayer || (qual != "" && c.DefenderObj != 0) {
			return nil, true
		}
		if qual != "" && !MatchesPlayerSpecFrom(g, qual, c.DefendingPlayer.Player, c.Controller, c.Source) {
			return nil, true
		}
		return []state.Target{c.DefendingPlayer}, true
	}
	if ts, ok := triggeredAttackingPlayerDefined(h, c, spec); ok {
		return ts, true
	}
	// Player.<state-qualifier>: a compound spelling this build's fixed cases
	// do not name (Player.lifeEQ13, Player.controlsCreature.powerGE4_GE1,
	// Player.withMostTypeCreature, ...) resolves through the trigger-side
	// player-filter grammar (MatchesPlayerSpecFrom) over every living seat,
	// the same bridge DamageAll's ValidPlayers$ resolution already uses
	// (engine/effects/damage.go's validPlayers). Qualifiers the grammar cannot
	// evaluate fail closed INSIDE the filter -- every seat matches nothing --
	// so this returns the empty set with ok=true: the effect acts on nobody
	// rather than falling back to the spell's chosen (object) targets, which
	// is the wrong set for a player-valued effect.
	//
	// The same bridge covers the QUALIFIED Opponent./Other./You. spellings
	// whose base the grammar already evaluates (Opponent.IsCorrupted -- Feed
	// the Infection's Corrupted arm, Ixhel's TrigExile): the candidate walk
	// is the same AliveFrom sweep, with the controller skipped for base
	// Opponent so the Opponent.IsX candidate pool is opponents only (the
	// grammar's own Opponent base read also excludes `you`, so the two agree
	// when a compound carries a second qualifier). Without this, definedSpec
	// fell through to `nil, false` and the source fallback made the CASTER
	// the acting player -- the opposite seat lost the life.
	if base, _, _ := strings.Cut(spec, "."); base == "Player" || base == "Opponent" || base == "Other" || base == "You" {
		// Fail closed on a qualifier the player grammar does not read. The
		// sweep below matches nobody for such a spelling, but claiming it
		// (ok=true) told knownDefinedTargets -- and therefore the Defined$
		// census and the support gate -- that the selector was modelled.
		// Ask the shared classifier instead, so definedSpec and
		// MatchesPlayerSpecWithSVars cannot disagree about a qualifier.
		if !controlReferentPlayerSpecKnown(spec) {
			return nil, false
		}
		var out []state.Target
		for _, p := range g.AliveFrom(c.Controller) {
			if base == "Opponent" && p == c.Controller {
				continue
			}
			if MatchesPlayerSpecWithSVars(h, c, spec, p, c.Controller) {
				out = append(out, state.Target{Player: p, IsPlayer: true})
			}
		}
		return out, true
	}
	if out, ok := definedZoneValidTargets(h, g, c, spec); ok {
		return out, true
	}
	// Forge's bare "Defined$ Valid <filter>" form (88 raw corpus lines:
	// Redoubled Stormsinger's "Defined$ Valid Creature.token+YouCtrl+
	// ThisTurnEntered", Angelic Skirmisher's "Defined$ Valid
	// Creature.YouCtrl" combat grant). It is the battlefield twin of the
	// zone-suffixed family above and MUST be recognised here: a fail-closed
	// caller (knownDefinedTargets) treats an unrecognised selector as an
	// unresolvable fetch list, so omitting it makes every such copy/search
	// mint nothing. The sweep is the shared battlefieldValidTargets helper
	// Defined's own bare-Valid branch calls, so the two cannot drift.
	//
	// The `!strings.Contains(spec, " & ")` guard is load-bearing: a compound
	// "Valid Creature & Player" must NOT be captured whole here. Forge's " & "
	// joins independent selectors (a union, not an intersection), and
	// knownDefinedTargets splits on " & " only AFTER definedSpec returns
	// ok=false -- so matching the compound here hands the whole string to
	// battlefieldValidTargets as the mangled filter "Creature & Player",
	// which matches nothing, replacing a correct union with an empty set.
	// With the guard, the compound falls through to that split and each part
	// ("Valid Creature", "Player") is resolved on its own.
	if !strings.Contains(spec, " & ") && (spec == "Valid" || strings.HasPrefix(spec, "Valid ")) {
		return battlefieldValidTargets(h, c, strings.TrimSpace(strings.TrimPrefix(spec, "Valid"))), true
	}
	// Any Defined$ form this build does not model falls back to the chosen
	// targets rather than silently acting on nothing (the caller decides via
	// the bool whether that fallback is acceptable).
	return nil, false
}

// definedZoneValidTargets resolves a zone-qualified Valid selector. Forge's
// graveyard and library forms range over every living player's zone (Forge's
// game.getCardsIn of the zone); ownership and control predicates decide which
// cards qualify from the resolving controller's perspective (Supper for
// Spiders' OppOwn, Etrata, Deadly Fugitive's TopLibrary+OwnedBy
// TriggeredTarget cloaking the DAMAGED player's top card). Other
// zone-qualified forms retain their controller-owned zone scope.
func definedZoneValidTargets(h Host, g *state.Game, c *Ctx, spec string) ([]state.Target, bool) {
	for _, zf := range zoneValidPrefixes {
		filt, ok := strings.CutPrefix(spec, zf.prefix)
		if !ok {
			continue
		}
		filt = strings.TrimSpace(filt)
		sc := c.SpecContext(c.Controller)
		sc.DerivedPTs = append(sc.DerivedPTs, GreatestPowerDerivedPTs(g, filt, h)...)
		var out []state.Target
		players := []state.PlayerID{c.Controller}
		if zf.zone == state.ZGraveyard || zf.zone == state.ZLibrary {
			players = g.AliveFrom(c.Controller)
		}
		for _, player := range players {
			for _, id := range g.Zone(zf.zone, player) {
				if MatchesSpecCtx(g, filt, id, sc) {
					out = append(out, state.Target{Obj: id})
				}
			}
		}
		return out, true
	}
	return nil, false
}

// rememberedWithSource returns the remembered group a Forge SVAR/condition
// named plain "Remembered" reads. It is the SAME group the RememberedLKI ref
// group reads -- one resolution rule, rememberedLKIGroup (engine/effects/count.go),
// shared by both spellings so the plain and LKI readers of "Remembered" can
// never disagree. That group is the SOURCE object's persistent event-backed
// Remembered list first (Forge's executing ability shares the HOST CARD's
// remembered list, so a later trigger of the same card -- Skyclave
// Apparition's leave trigger, whose X is the card the earlier ETB trigger
// remembered -- reads what an earlier resolution of the same source
// recorded), then every ctx entry that is not already present, deduplicated
// by object id. The ctx walk's list is the CAPTURE-EXCLUDED remembered set
// (rememberedExcludingCapture, the one-home helper): Forge's host remembered
// list never contains the event object the trigger fired on, and rules seeds
// a firing trigger's ctx with Remembered == Captured == that event capture, so
// a raw ctx read would count the referent as card-level remembered and
// inflate every plain-Remembered group and count (the event-object case a
// source-skip would NOT mask: a Damage/ChangesZone trigger's capture is
// ev.Obj, not the source).
//
// The exclusion is BY OCCURRENCE, not by source identity. An earlier build
// dropped every ctx entry whose object IS the resolving source as a stand-in
// for keeping the fire-time capture out; but that also deleted a REAL memory
// of the source -- an ability that changes its own state and then remembers
// itself (RememberChanged$ True on a Defined$ Self SetState; Lukamina, Moon
// Druid's per-face Unspecialize body) is genuinely remembered, and Forge's
// host list holds it. rememberedExcludingCapture already removes exactly the
// seeded capture occurrence, so the blanket source drop is wrong. Players in
// ctx pass through after the objects. Deterministic (slices in order, no map
// range reaches a caller's output) and allocation-only: it writes no state
// and emits no event.
//
// imprintPileTargets resolves the SOURCE's persistent imprint association
// (state.Object.Imprinted + ImprintTokens): the exiled cards -- Imprint links
// an exiled card only while the linked card remains in exile (CR 607.2a); its
// persistent ID cannot follow it later -- plus the minted tokens an
// ImprintTokens$ True effect recorded. The tokens are battlefield permanents,
// so they resolve while they exist -- the exiled-card zone filter must not
// apply to them. One home shared by the "Imprinted" (non-RepeatSubject arm)
// and "ImprintedLKI" definedSpec cases, so the two spellings read one pile.
func imprintPileTargets(g *state.Game, c *Ctx) []state.Target {
	o := g.Obj(c.Source)
	if o == nil {
		return nil
	}
	out := make([]state.Target, 0, len(o.Imprinted)+len(o.ImprintTokens))
	for _, id := range o.Imprinted {
		if imprintAssociationContains(g, o, id) {
			out = append(out, state.Target{Obj: id})
		}
	}
	for _, id := range o.ImprintTokens {
		if imprintAssociationContains(g, o, id) {
			out = append(out, state.Target{Obj: id})
		}
	}
	// SeekFound (ImprintFound$ True) names cards the seek moved to a HAND:
	// Forge's continuation reads imprintedCards without a zone filter, so these
	// resolve wherever they currently sit. Kept in its own list so the CR
	// 607.2a exile-only rule above still holds for the ordinary Imprinted
	// association.
	for _, id := range o.SeekFound {
		if imprintAssociationContains(g, o, id) {
			out = append(out, state.Target{Obj: id})
		}
	}
	return out
}

// imprintAssociationContains is the shared liveness rule for Defined$ Imprinted.
// Ordinary imprint links expire when the linked card leaves exile; token and
// SeekFound associations have their own distinct zone semantics and only
// require the linked object to exist. It reads the LIVE object's zone -- the
// IsImprinted object predicate uses imprintAssociationContainsCandidate instead,
// so a zone-change trigger's LKI candidate is judged as it was before the move.
func imprintAssociationContains(g *state.Game, source *state.Object, id state.ObjID) bool {
	if source == nil {
		return false
	}
	linked := g.Obj(id)
	if linked == nil {
		return false
	}
	// The live object's own zone is the CR 607.2a liveness test for the
	// ordinary exile association; token and SeekFound carry no zone rule.
	return imprintAssociationContainsInZone(source, id, linked.Zone)
}

// imprintAssociationContainsCandidate is imprintAssociationContains for the IsImprinted object
// predicate: the zone the ordinary exile association reads is the CANDIDATE
// object's own zone, not the live object's. That distinction is what makes a
// zone-change trigger work -- the matcher hands the predicate the event's LKI
// snapshot (the moving object as it was a moment before the move, CR 603.10),
// so a card imprinted into exile still reads as exile-linked while it is leaving
// exile, even though g.Obj(id) is already in the destination zone. Passing the
// live object in (the ordinary filter path) reads its live zone and expires
// exactly as imprintAssociationContains does. Token and SeekFound associations
// ignore the zone in both forms. A candidate on the battlefield also matches
// when it is in the ordinary Imprinted list: ImprintCards$ on a battlefield
// permanent (Winnowing, Eye of Singularity) records it there, and this
// predicate is the only reader that must see it; Defined$ Imprinted stays
// exile-gated.
func imprintAssociationContainsCandidate(g *state.Game, source *state.Object, o *state.Object) bool {
	if source == nil || o == nil {
		return false
	}
	if g.Obj(o.ID) == nil {
		return false
	}
	if imprintAssociationContainsInZone(source, o.ID, o.Zone) {
		return true
	}
	if o.Zone != state.ZBattlefield {
		return false
	}
	for _, linkedID := range source.Imprinted {
		if linkedID == o.ID {
			return true
		}
	}
	return false
}

// imprintCaptureAssociationContainsCandidate is the registration-capture twin
// of imprintAssociationContainsCandidate: membership in an api:Effect
// registration's ImprintCards$ snapshot (state.DelayedTrigger.Imprinted,
// bound to the resolving body as TriggerContext.DelayedImprinted) instead of
// the source object's live association, which the creating chain's Cleanup
// (ClearImprinted$ True) cleared before the trigger ever fired (Flickerform's
// end-step return, CR 603.7a/610.3). The zone rule is the live association's
// own, with the candidate's own zone in the linked-card slot: a candidate
// matches while it stands in exile (the ordinary Imprinted association's CR
// 607.2a liveness zone) or on the battlefield (the association recorded on a
// battlefield permanent, the Winnowing read).
func imprintCaptureAssociationContainsCandidate(ids []state.ObjID, o *state.Object) bool {
	if o == nil {
		return false
	}
	if o.Zone != state.ZExile && o.Zone != state.ZBattlefield {
		return false
	}
	for _, id := range ids {
		if id == o.ID {
			return true
		}
	}
	return false
}

// imprintAssociationContainsInZone is the shared membership rule behind both
// readers above: ordinary Imprinted links are live only while the linked card
// is in the zone the caller supplies (the live zone for the Defined$ reader,
// the candidate's own zone for the predicate); token and SeekFound links have
// no zone requirement.
func imprintAssociationContainsInZone(source *state.Object, id state.ObjID, zone state.Zone) bool {
	for _, linkedID := range source.Imprinted {
		if linkedID == id && zone == state.ZExile {
			return true
		}
	}
	for _, linkedID := range source.ImprintTokens {
		if linkedID == id {
			return true
		}
	}
	for _, linkedID := range source.SeekFound {
		if linkedID == id {
			return true
		}
	}
	return false
}

func rememberedWithSource(h Host, c *Ctx) []state.Target {
	return rememberedLKIGroup(h, c)
}

// lkiControllerFor returns the last-known controller ChangeZone's
// RememberLKI$ move captured for id, if this resolution captured one. The
// live object cannot answer it: events.Apply's Move resets a battlefield
// departure's controller to its owner (CR 400.7). This is the read Forge's
// Card LKI copy gives readers such as RepeatEach's TokenOwner$
// ImprintedController (Curse of the Swine).
func lkiControllerFor(c *Ctx, id state.ObjID) (state.PlayerID, bool) {
	if id == 0 {
		return 0, false
	}
	for _, e := range c.Snap.ChangeZone {
		if e.Obj == id {
			return e.Controller, true
		}
	}
	return 0, false
}

// lkiColorsFor returns the layer-5 colour letters a Destroy RememberLKI$
// capture recorded for id (CR 608.2h), if this resolution recorded them.
func lkiColorsFor(c *Ctx, id state.ObjID) (string, bool) {
	if c == nil || id == 0 {
		return "", false
	}
	for _, e := range c.Snap.ChangeZone {
		if e.Obj == id && e.ColorsKnown {
			return e.Colors, true
		}
	}
	return "", false
}

// withLKIColors binds the captured battlefield colours of o into a copy of
// sc's derived-colour table when o has left the battlefield and a capture
// exists; otherwise it returns sc unchanged. The shared table is never
// mutated.
func withLKIColors(c *Ctx, o *state.Object, sc SpecContext) SpecContext {
	if o == nil || o.Zone == state.ZBattlefield {
		return sc
	}
	letters, ok := lkiColorsFor(c, o.ID)
	if !ok {
		return sc
	}
	src := sc.Layers.DerivedColors
	table := make([]ObjectColors, 0, len(src)+1)
	for _, e := range src {
		if e.ID != o.ID {
			table = append(table, e)
		}
	}
	sc.Layers.DerivedColors = append(table, ObjectColors{ID: o.ID, Mask: ColorMaskFromLetters(letters)})
	return sc
}

// rememberedControllersLKI is the controller read of a Remembered$ group,
// with CR 608.2h look-back: a remembered object that is no longer on the
// battlefield answers with the controller RememberLKI$ captured before its
// departure (events.Apply's Move resets the live controller to the owner),
// falling back to the live controller when no capture exists.
//
// When the resolution carries a ChangeZone capture, its own body wrote the
// memory, so the group is the capture-excluded one (rememberedWithSource,
// the set ConditionDefined$ Remembered gates read): the trigger's seeded
// referent -- Unyielding Gatekeeper itself, in Ctx.Remembered because
// resolvedRemembered returns an ordinary trigger's context unchanged -- is
// not remembered by that body, and counting its controller made the Token
// line mint a second Detective for the Gatekeeper's controller.
func rememberedControllersLKI(h Host, c *Ctx) []state.Target {
	g := h.Game()
	if c == nil || len(c.Snap.ChangeZone) == 0 {
		return controllersOf(g, hostRemembered(h, c)) // persistent-aware, capture-excluded
	}
	ts := rememberedWithSource(h, c)
	rewritten := make([]state.Target, 0, len(ts))
	for _, t := range ts {
		if !t.IsPlayer {
			if o := g.Obj(t.Obj); o != nil && o.Zone != state.ZBattlefield {
				if p, ok := lkiControllerFor(c, t.Obj); ok {
					t = state.Target{Player: p, IsPlayer: true}
				}
			}
		}
		rewritten = append(rewritten, t)
	}
	return controllersOf(g, rewritten)
}

// objectsOf returns Remembered's object entries (IsPlayer false) as a fresh
// slice -- never aliasing Ctx.Remembered, for the reason copyTargets' own
// doc comment gives.
func objectsOf(ts []state.Target) []state.Target {
	var out []state.Target
	for _, t := range ts {
		if !t.IsPlayer {
			out = append(out, t)
		}
	}
	return out
}

// playersOf returns Remembered's player entries (IsPlayer true) as a fresh
// slice.
func oneTriggerPlayer(t state.Target) []state.Target {
	if !t.IsPlayer {
		return nil
	}
	return []state.Target{t}
}

// plainRememberedSelector reports whether a Defined$/ValidPlayers selector is
// the plain Remembered family: it starts with "Remembered" and does NOT end
// with Controller or Owner. Forge's AbilityUtils.addPlayer maps a remembered
// CARD to its controller/owner only for those two suffixes; for every other
// Remembered spelling a remembered card contributes no player at all. The
// shared PlayerOf mapping would instead read a remembered card's controller
// for EVERY spelling, which is the leak this guards: a RepeatEach iteration's
// Remembered is the loop subject PLUS whatever the previous iteration
// RememberChose$, so a chooser defined as `Remembered` would otherwise add
// the previously chosen card's controller as a second chooser and re-ask that
// player with the collective pool (Summon: Valefor re-asking the first
// opponent on the second iteration).
func plainRememberedSelector(sel string) bool { return params.PlainRememberedSelector(sel) }

// playerForTarget maps one resolved Defined$ target to a player seat under
// Forge's getDefinedPlayers/addPlayer rule: for the plain Remembered family
// (and RememberedPlayer) and for Targeted a CARD contributes NO player, so it
// is dropped: Aggressive Negotiations' Targeted spans its creature target as
// well, and that creature's controller's hand is not the one named. Every other
// selector maps an object to its controller (ChosenCardController, ...). The
// second result is false when the target contributes no player.
func playerForTarget(h Host, c *Ctx, selector string, t state.Target) (state.PlayerID, bool) {
	if !t.IsPlayer && (plainRememberedSelector(selector) || selector == "Targeted") {
		return 0, false
	}
	return definedPlayerOf(h, c, RefOf(selector), t), true
}

// playerIDsFromTargets applies playerForTarget to a resolved target set,
// deduplicating (keeping first-seen order) and bound-checking the seats. No
// map range reaches the output order: the seen map is a membership test only.
func playerIDsFromTargets(h Host, c *Ctx, selector string, ts []state.Target) []state.PlayerID {
	seen := make(map[state.PlayerID]bool, len(ts))
	out := make([]state.PlayerID, 0, len(ts))
	n := len(h.Game().Players)
	for _, t := range ts {
		p, ok := playerForTarget(h, c, selector, t)
		if !ok {
			continue
		}
		if int(p) < 0 || int(p) >= n || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// definedPlayerIDs resolves a Defined$/DefinedPlayer$ selector to player seats
// with Forge's getDefinedPlayers semantics: a remembered CARD contributes its
// controller/owner ONLY for the RememberedController/RememberedOwner
// spellings (which Defined already resolves to players); for the plain
// Remembered family (and RememberedPlayer) it contributes nothing. For every
// other selector an object still resolves to its controller (the pre-existing
// PlayerOf contract -- Targeted, ChosenCardController, ...).
func definedPlayerIDs(h Host, c *Ctx, selector string) []state.PlayerID {
	// Key the plain-Remembered rule off the selector SPELLING, not the SA:
	// DefinedSpec shares Defined's deterministic selector grammar without
	// touching the immutable compiled SA.
	return playerIDsFromTargets(h, c, selector, DefinedSpec(h, c, selector))
}

// definedPlayers is the SA-level spelling of definedPlayerIDs: it resolves the
// SA's own Defined$ selector through the full SA (so a ValidTgts$ fallback
// still applies) with the same plain-Remembered rule.
func definedPlayers(h Host, c *Ctx, sa *cards.SA) []state.PlayerID {
	r := DefinedRefOf(sa)
	if strings.TrimSpace(r.Raw) == "" && !TargetsOf(sa).Has(TgtValidPresent) {
		// No Defined$ and no targets: Forge's getDefinedPlayers default is the
		// ability's activating player ("you"), not the player who currently
		// controls the SOURCE. They differ once the source has left the
		// battlefield (a stolen permanent sacrificed as the activation's cost
		// or in response resets to its owner, CR 400.7), while the ability
		// stays under its activator (CR 113.8, 602.2).
		return []state.PlayerID{c.Controller}
	}
	return playerIDsFromTargets(h, c, r.Raw, DefinedRef(h, c, r, sa))
}

// EffectOwnerPlayers resolves an Effect's EffectOwner$ selector to the seats
// the created effect belongs to (CR 611.2): `""`/`You` is the resolving
// controller, `Opponent`/`Other` every other surviving seat, and every other
// spelling is a Defined$ referent resolved through the SHARED referent
// grammar and then mapped to seats under Forge's getDefinedPlayers rule --
// TriggeredTarget (the player the triggering event hit, Valiant Batrider),
// TriggeredDefendingPlayer (Nuka-Nuke Launcher), TargetedOwner (Palace
// Jailer), Targeted (Loch Larent), Player.IsRemembered (Chandra, Fire of
// Kaladesh). Every spelling is resolved through the SHARED referent grammar
// (definedSpec/knownDefinedTargets), so the effect-owner read and every
// other Defined$ consumer cannot drift apart. (Moved
// TargetedOwner into definedSpec, deleting this function's own ownersOf
// arm: the grammar resolves the same set from the same resolved targets.)
//
// The second result is false when the spelling is one this build does not
// model; a true result with NO players means the selector named nobody. The
// caller fails closed on either -- it registers nothing rather than guessing
// the source controller as the owner.
func EffectOwnerPlayers(h Host, c *Ctx, raw string) ([]state.PlayerID, bool) {
	sel := strings.TrimSpace(raw)
	switch effectOwnerPlayersCodes.Code(string(sel)) {
	case effectOwnerPlayersYou:
		return []state.PlayerID{c.Controller}, true
	case effectOwnerPlayersOpponent:
		out := make([]state.PlayerID, 0, len(h.Game().Players))
		for _, p := range h.Game().AliveFrom(0) {
			if p != c.Controller {
				out = append(out, p)
			}
		}
		return out, true
	}
	ts, ok := knownDefinedTargets(h, c, sel)
	if !ok {
		return nil, false
	}
	return playerIDsFromTargets(h, c, sel, ts), true
}

func playersOf(ts []state.Target) []state.Target {
	var out []state.Target
	for _, t := range ts {
		if t.IsPlayer {
			out = append(out, t)
		}
	}
	return out
}

func objectTargets(ts []state.Target) []state.Target {
	var out []state.Target
	for _, t := range ts {
		if !t.IsPlayer {
			out = append(out, t)
		}
	}
	return out
}

// targetsControllerLKI rewrites each object target that is no longer on the
// battlefield into the player who controlled it when c's resolution began, so
// controllersOf reads the last-known controller (CR 608.2h). Targets still on
// the battlefield, and those with no capture, are returned unchanged.
func targetsControllerLKI(g *state.Game, c *Ctx, ts []state.Target) []state.Target {
	if c == nil || len(c.Snap.TargetController) == 0 {
		return ts
	}
	out := make([]state.Target, len(ts))
	copy(out, ts)
	for i, t := range out {
		if t.IsPlayer {
			continue
		}
		o := g.Obj(t.Obj)
		if o == nil || o.Zone == state.ZBattlefield {
			continue
		}
		if p, ok := c.Snap.TargetController[t.Obj]; ok {
			out[i] = state.Target{Player: p, IsPlayer: true}
		}
	}
	return out
}

// captureLinkTargetController records the controller of a link's own
// mid-resolution target answer before the link moves it, so a later
// TargetedController read through chainTargets answers the controller the
// object had when it left (CR 608.2h; Resolve's entry capture covers only
// Ctx.Targets, the root's list). An entry already captured is kept: it is the
// earlier state, never the live post-move object.
func captureLinkTargetController(h Host, c *Ctx, ts []state.Target) {
	if c == nil || len(ts) == 0 {
		return
	}
	if c.Snap.TargetController == nil {
		c.Snap.TargetController = make(map[state.ObjID]state.PlayerID)
	}
	for _, t := range ts {
		if t.IsPlayer {
			continue
		}
		if _, ok := c.Snap.TargetController[t.Obj]; ok {
			continue
		}
		if o := h.Game().Obj(t.Obj); o != nil && o.Zone == state.ZBattlefield {
			c.Snap.TargetController[t.Obj] = o.Controller
		}
	}
}

func controllersOf(g *state.Game, ts []state.Target) []state.Target {
	return relatedPlayers(g, ts, false)
}

func ownersOf(g *state.Game, ts []state.Target) []state.Target {
	return relatedPlayers(g, ts, true)
}

func relatedPlayers(g *state.Game, ts []state.Target, owner bool) []state.Target {
	seen := map[state.PlayerID]bool{}
	var out []state.Target
	for _, t := range ts {
		p := t.Player
		if !t.IsPlayer {
			o := g.Obj(t.Obj)
			if o == nil {
				continue
			}
			p = o.Controller
			if owner {
				p = o.Owner
			}
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, state.Target{Player: p, IsPlayer: true})
		}
	}
	return out
}

// copyTargets returns a defensive copy of s: same elements, independent
// backing array. A nil s yields nil, not an empty-but-non-nil slice, so
// Defined's observable results are unchanged for every input — only the
// aliasing is fixed.
// eventRemember records one remembered card on the resolution's source with
// the event-backed Choose entry Forge's host.addRemembered writes. The
// ctx-level list a chained SubAbility reads is the caller's job; this is the
// persistent half -- the source object's event-backed Remembered list, which
// survives the resolution and is what Card.IsRemembered and
// Count$RememberedSize read later (Forge's host card remembered list).
func eventRemember(h Host, c *Ctx, id state.ObjID) {
	if c.Source == 0 {
		return
	}
	h.Emit(events.Event{Kind: events.Choose, Obj: c.Source, Counter: "remembered", IDs: []state.ObjID{id}})
}

// definedAliases spells Forge selectors that are exact compositions of
// modelled ones:
//   - TargetedOrController -- "the target if it is a player, else its
//     controller" (Flaming Gambit's ChooseCard chooser; Urza's and Rakdos's
//     Return's discard/sacrifice legs).
//   - TargetedAndYou -- the targeted players, then you (Negan's "you and
//     target opponent each secretly choose", the three Draw lines).
var definedAliases = map[string]string{
	"TargetedOrController": "TargetedPlayer & TargetedController",
	"TargetedAndYou":       "TargetedPlayer & You",
	// DirectRemembered -- the host's remembered objects as the RememberLKI$
	// copies stored them (Supplant Form, Dance of the Dead): the same
	// capture-excluding set RememberedLKI names.
	"DirectRemembered": "RememberedLKI",
	// Player.OpponentOf <referent> -- "each of that player's opponents"
	// spelled through the OpponentOf prefix (Bounty Board's dies trigger, over
	// TriggeredCardController): the same set the modelled
	// definedSpecTriggeredCardOpponent names through its own resolver.
	"Player.OpponentOf TriggeredCardController": "TriggeredCardOpponent",
}

// uniqueTargets drops repeated entries, keeping first-occurrence order.
func uniqueTargets(ts []state.Target) []state.Target {
	out := ts[:0:0]
	for _, t := range ts {
		dup := false
		for _, u := range out {
			if u == t {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, t)
		}
	}
	return out
}

// rememberTarget joins one chosen target -- a player or an object -- to both
// halves of the remembered state: the resolution's Ctx.Remembered (what the
// chain's later sub-abilities read) and the source's persistent event-backed
// list (Player.IsRemembered, Card.IsRemembered), a player through its
// PlayerRef id exactly as a RememberChosen$ player answer is recorded. A
// target already in the resolution's set is not added twice.
func rememberTarget(h Host, c *Ctx, t state.Target) {
	for _, r := range c.Remembered {
		if r.IsPlayer == t.IsPlayer && r.Player == t.Player && r.Obj == t.Obj {
			return
		}
	}
	c.Remembered = append(c.Remembered, t)
	if t.IsPlayer {
		eventRemember(h, c, state.PlayerRef(t.Player))
		return
	}
	eventRemember(h, c, t.Obj)
}

// rememberDefinedObjects is a RememberObjects$ write over the shared Defined$
// resolver: every object and player r names joins both halves of the
// remembered state through rememberTarget (the resolution's Ctx.Remembered
// for the chain, the source's event-backed list for later IsRemembered
// reads). ThisTargetedCard is the resolving ability's own targets
// (definedSpec). The resolver's strict tier (knownDefinedTargets) decides
// what is modelled, plus the Valid <filter> sweep and the Imprinted pile,
// which only DefinedRef's broader fallback resolves. Anything else is never
// guessed at: one Note naming api and the value, and nothing is remembered.
func rememberDefinedObjects(h Host, c *Ctx, r Ref, api string) {
	ts, ok := knownDefinedTargets(h, c, r.Raw)
	if !ok && !r.Has(RefCompound) && (r.Has(RefValid) || r.Is(RefImprinted) || r.Is(RefImprintedLKI)) {
		ts, ok = DefinedRef(h, c, r, nil), true
	}
	if !ok {
		h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
			Text: api + " RememberObjects$ " + r.Text + " is not implemented; nothing is remembered"})
		return
	}
	for _, t := range ts {
		if !t.IsPlayer && t.Obj == 0 {
			continue
		}
		if containsTarget(c.Remembered, t) {
			// The trigger's own capture already seeded this object into the
			// chain's Remembered (rememberTarget would stop there), but the
			// write also owes the source's persistent, event-backed list:
			// Cobra Trap's RememberObjects$ TriggeredCard is read back long
			// after the resolution by its alternative cost's
			// Remembered$Amount.
			persistRemembered(h, c, t)
			continue
		}
		rememberTarget(h, c, t)
	}
}

// persistRemembered writes t into the source's event-backed Remembered list
// unless it is already there (the persistent half of rememberTarget).
func persistRemembered(h Host, c *Ctx, t state.Target) {
	if containsTarget(sourceRemembered(h, c), t) {
		return
	}
	if t.IsPlayer {
		eventRemember(h, c, state.PlayerRef(t.Player))
		return
	}
	eventRemember(h, c, t.Obj)
}

// eventForgetChanged implements ForgetChanged$ True (Forge ChangeZoneEffect's
// host.removeRemembered on each moved card): the moved object leaves BOTH
// halves of the remembered state -- the resolution's Ctx.Remembered set and
// the source object's persistent event-backed Remembered list, which
// Card.IsRemembered and Count$RememberedSize read later. It self-gates on the
// parameter (Forge reads the key unconditionally per moved card), so callers
// pair it beside their RememberChanged$ handling without a second guard.
func eventForgetChanged(h Host, c *Ctx, sa *cards.SA, id state.ObjID) {
	if !strings.EqualFold(strings.TrimSpace(sa.ParamStr(cards.PKForgetChanged)), "True") {
		return
	}
	forgetRememberedOne(h, c, id)
}

// forgetRememberedOne drops ONE object from both halves of the remembered
// state -- the resolution's Ctx.Remembered set and the source object's
// persistent event-backed Remembered list (the "forget-remembered" Choose
// event engine/events/apply.go folds) -- and is the one shared body for every
// forget rider: ForgetChanged$ (a zone change forgets what it moved) and
// Play's ForgetPlayed$ (a card the Play actually began to play is no longer
// a "you didn't play it" candidate). Callers own their own parameter gate.
func forgetRememberedOne(h Host, c *Ctx, id state.ObjID) {
	next := make([]state.Target, 0, len(c.Remembered))
	for _, t := range c.Remembered {
		if !t.IsPlayer && t.Obj == id {
			continue
		}
		next = append(next, t)
	}
	c.Remembered = next
	if c.Source != 0 {
		h.Emit(events.Event{Kind: events.Choose, Obj: c.Source, Counter: "forget-remembered", IDs: []state.ObjID{id}})
	}
}

// clearEventRemembered mirrors Forge host.clearRemembered.  Rider primitives
// call it before replacing their ctx set, so Count$RememberedSize and a later
// resolution observe exactly the same persistent set as the current chain.
// clearImprinted runs ClearImprinted$ True: release the source's imprinted
// effects and emit an Imprint "clear" event only when something was held.
// Only a real clear is an event (the ClearRemembered$ discipline effCleanup
// documents): logging an already-empty clear hid a no-progress Repeat from
// effRepeat's guard (Rally the Horde over an empty library).
func clearImprinted(h Host, c *Ctx, sa *cards.SA) {
	if !strings.EqualFold(sa.ParamStr(cards.PKClearImprinted), "True") || c.Source == 0 {
		return
	}
	releaseImprintedEffects(h, c.Source)
	if o := h.Game().Obj(c.Source); o != nil &&
		(len(o.Imprinted) > 0 || len(o.ImprintTokens) > 0 || len(o.SeekFound) > 0) {
		h.Emit(events.Event{Kind: events.Imprint, Obj: c.Source, Text: "clear"})
	}
}

// imprint records Forge's host.addImprintedCards. TargetedSource names the
// source card of a targeted stack ability when one exists; ordinary targets
// are themselves cards. The one shared resolver is used by every API so a
// future ImprintCards$ rider cannot be accidentally skipped by its primitive.
func imprint(h Host, c *Ctx, sa *cards.SA) {
	spec := sa.ParamStr(cards.PKImprintCards)
	if c.Source == 0 || strings.TrimSpace(spec) == "" {
		return
	}
	if ids := imprintCaptureIDs(h, c, spec); len(ids) > 0 {
		h.Emit(events.Event{Kind: events.Imprint, Obj: c.Source, IDs: ids})
	}
}

// imprintCaptureIDs resolves an ImprintCards$ spec into the object ids it
// records: the set the rider `imprint` emits as the source's live
// association. effEffect snapshots the same resolver for an api:Effect that
// carries ImprintCards$ (Forge's EffectEffect imprints that set on the
// effect card it creates): the registration carries it
// (state.DelayedTrigger.Imprinted), because the chain's own Cleanup
// (ClearImprinted$ True) clears the source's live association before the
// Effect's delayed trigger ever fires (Flickerform's end-step return).
func imprintCaptureIDs(h Host, c *Ctx, spec string) []state.ObjID {
	var ids []state.ObjID
	targets := imprintCardsTargets(h, c, spec)
	if spec == "TargetedSource" {
		targets = targetedSourceTargets(h, targets)
	}
	for _, t := range targets {
		if t.IsPlayer || h.Game().Obj(t.Obj) == nil {
			continue
		}
		ids = append(ids, t.Obj)
	}
	return ids
}

// targetedSourceTargets resolves Forge's TargetedSource translation: each
// object target becomes the source card of the stack ability it targets when
// it has one, and otherwise stays the target itself (a spell card on the
// stack). Players are passed through unchanged. This is the one home for the
// word, shared by ImprintCards$ (imprintCaptureIDs) and RememberObjects$
// (effectRemembered), so the two capture routes cannot disagree about what
// "the targeted source" names.
func targetedSourceTargets(h Host, ts []state.Target) []state.Target {
	out := append([]state.Target(nil), ts...)
	for i := range out {
		if out[i].IsPlayer || out[i].Obj == 0 {
			continue
		}
		if o := h.Game().Obj(out[i].Obj); o != nil && o.Source != 0 {
			out[i].Obj = o.Source
		}
	}
	return out
}

// imprintCardsTargets resolves an ImprintCards$ spec. A bare Remembered is
// Forge's host remembered list (hostRemembered), never the firing-event
// capture this engine seeds into a trigger's Remembered: Faerie Artisans'
// "Then exile all other tokens created with Faerie Artisans" imprints the
// host's remembered tokens before the copy, and on the first trigger that
// list is empty -- the fallback imprinted the entering creature and the
// following ChangeZoneAll Card.IsImprinted exiled it (CR 608.2c).
func imprintCardsTargets(h Host, c *Ctx, spec string) []state.Target {
	if definedSpecCodes.Code(spec) == definedSpecRemembered {
		return hostRemembered(h, c)
	}
	return DefinedSpec(h, c, spec)
}

func clearEventRemembered(h Host, c *Ctx) {
	if c.Source != 0 {
		if o := h.Game().Obj(c.Source); o != nil && len(o.Remembered) > 0 {
			h.Emit(events.Event{Kind: events.Choose, Obj: c.Source, Counter: "clear-remembered"})
		}
	}
}

// resolutionChosenCards is the shared read of the current resolution's
// chosen-card set: the ChooseCard binding (Ctx.Chosen, live when the choice
// resolved in this walk) or, across an ask's suspension, the source object's
// event-backed Chosen list (the Choose "chosen" fold). Count$ChosenSize,
// Defined$ ChosenCard and CopySpellAbility's DefinedTarget$ ChosenCard all
// resolve through it, so a count, a defined fetch and a per-target copy can
// never disagree about what "the chosen cards" names.
func resolutionChosenCards(g *state.Game, c *Ctx) []state.Target {
	if c.ChosenValid || len(c.Chosen) > 0 {
		return copyTargets(c.Chosen)
	}
	if c.TriggerContext.SourceLKIValid {
		// The source left the battlefield after the ability was created:
		// its live Chosen was cleared by the move, the last-known one stands.
		return copyTargets(c.TriggerContext.SourceChosen)
	}
	if o := g.Obj(c.Source); o != nil {
		return copyTargets(o.Chosen)
	}
	return nil
}

func copyTargets(s []state.Target) []state.Target {
	return append([]state.Target(nil), s...)
}

// Contract: docs/design/2026-09-22-engine-contracts.md, “Trigger remembered readers intentionally differ.”
// resolvedRemembered removes trigger-captured referents that Forge's source
// card remembered list does not contain. Forge's Defined$ Remembered reads the
// host card's remembered list; this engine seeds the trigger REFERENT into
// Ctx.Remembered/Captured, so a body that names Remembered after a
// `RememberChanged$`/`RememberObjects$` write would otherwise act on the
// referent too (Puppeteer Clique's `DB$ Animate | Defined$ Remembered`
// granting Haste to the Clique itself, while the AtEOT$ rider correctly skips
// it). It is reached from both the bare `Defined$ Remembered` case and the
// dotted `Remembered.<spec>` path, so every consumer reads the same set.
//
// Three shapes must be told apart, and the capture alone cannot do it:
//
//   - The source has WRITTEN its own list (non-empty persistent Remembered).
//     The capture is a referent that list does not contain: when the context
//     is exactly the capture (the O-Ring return's self-referent), Forge's list
//     is the whole answer; otherwise (the Clique's `[self, reanimated]`)
//     filter the captured entries the list does not hold.
//
//   - An ordinary trigger whose source wrote nothing (empty persistent list,
//     empty DelayedRemembered). The capture is all the context has -- the
//     referent a Watcher pump reads, or an explicitly set per-resolution set
//     (VillainousChoice's victim, a gained trigger's remembered object) -- and
//     it is returned unchanged, exactly the read before this helper existed.
//
//   - A delayed-trigger REGISTRATION, which saves the target set it captured
//     at registration time in TriggerContext.DelayedRemembered and seeds that
//     same set into BOTH Remembered and Captured (a Mode$ Phase registration
//     has no firing event, so its saved list IS the referent). That set is the
//     body's own memory, not a firing-event referent: Forge reads it
//     independently of the source's later mutable remembered list, so a source
//     whose memory was cleared or replaced before the delayed trigger fires
//     (Turn to Mist's `TrigReturn: ChangeZone | Defined$ Remembered` after the
//     same card is recast) must still resolve to the registration's original
//     target. When Captured aliases DelayedRemembered it IS that saved set and
//     is handed back unchanged. An event-matched delayed registration seeds
//     Captured with the firing EVENT's object, a different list
//     (engine/rules/trigger_delayed.go), so it is filtered like an ordinary written
//     list -- the firing referent is not a card-list read even when the source
//     has written nothing else.
//
// The capture is a FALLBACK referent, never memory added to what the body
// itself wrote (CR 603.7). In the second shape, once the
// resolution has remembered something of its own (Avatar Destiny's
// RememberMilled$ before its `ChangeType$ Creature.IsRemembered` return) the
// seeded capture occurrence is dropped: Forge's host list holds the milled
// cards only, never the creature whose death fired the trigger. Only a
// context holding nothing but the capture keeps it.
func resolvedRemembered(h Host, c *Ctx) []state.Target {
	// A leaves-the-battlefield trigger on its own source, or a chain past a link
	// that remembers: the capture is no fallback (TriggerContext.SelfLeaves,
	// TriggerContext.RememberWriterAbove). A RepeatEach iteration (Giant
	// Albatross) binds its own subject, kept as is.
	noFallback := (c.SelfLeaves || c.RememberWriterAbove) && c.RepeatSubject == (state.Target{})
	if ts, ok := chapterLinkedRemembered(h, c); ok {
		return ts
	}
	if ts, ok := captureOnlyRemembered(c); ok {
		return ts
	}
	return selectRemembered(c.Remembered, c.Captured, c.DelayedRemembered, sourceRemembered(h, c), noFallback)
}

// selectRemembered is resolvedRemembered over plain slices -- the ONE home of
// the selection rule, shared with the Card.IsRemembered filter predicate
// (filter.go), which reads a SpecContext rather than a Ctx. remembered is the
// resolution's set, captured its fire-time seed, delayedRemembered a delayed
// registration's saved set, persistent the source object's event-backed list.
// noFallback reads a resolution that still holds only the capture as empty.
// The result never aliases remembered or persistent.
func selectRemembered(remembered, captured, delayedRemembered, persistent []state.Target, noFallback bool) []state.Target {
	if len(captured) > 0 && len(delayedRemembered) == 0 && len(persistent) == 0 {
		if noFallback && sameTargets(remembered, captured) {
			return nil
		}
		// The ordinary trigger whose source wrote nothing (the second shape
		// above): the capture is a fallback, kept only when the resolution
		// wrote nothing of its own.
		if written := excludeCaptureOccurrences(remembered, captured); len(written) > 0 {
			return written
		}
		return copyTargets(remembered)
	}
	return filterCapturedRemembered(remembered, captured, delayedRemembered, persistent)
}

// hostRemembered is Forge's host remembered list: resolvedRemembered
// WITHOUT its ordinary-trigger fallback, so a firing-event capture the
// source never wrote is dropped even when the source wrote nothing at all.
// It is the set every Remembered* PLAYER derivation reads (RememberedOwner,
// RememberedController, NonRememberedController, RememberedPlayer): those
// name the player tied to a card the ability remembered, and Forge's
// getDefinedPlayers never consults the triggered object for them. Unidentified
// Hovership is the measured case (CR 608.2b): its leave trigger is
// `DefinedPlayer$ RememberedOwner`, the trigger's capture is the Hovership
// itself, and an ETB that exiled nothing left the source's list empty -- the
// fallback made the Hovership's owner manifest dread instead of nobody.
// A RepeatEach iteration binds its subject as Remembered and keeps it even
// when it equals the capture (Bomb Squad's state trigger captures itself and
// its RepeatCards$ loop may visit itself), the guard
// rememberedWrittenByResolution applies for the same reason.
func hostRemembered(h Host, c *Ctx) []state.Target {
	if c.RepeatSubject != (state.Target{}) {
		return copyTargets(c.Remembered)
	}
	if ts, ok := chapterLinkedRemembered(h, c); ok {
		return ts
	}
	if ts, ok := captureOnlyRemembered(c); ok {
		return ts
	}
	return filterCapturedRemembered(c.Remembered, c.Captured, c.DelayedRemembered, sourceRemembered(h, c))
}

// captureOnlyRemembered is a capture-only delayed registration's read
// (TriggerContext.DelayedCaptureOnly): the body's own writes, never the
// capture (Forge: the delayed trigger remembered nothing; CR "those cards" =
// what this ability acted on). A RepeatEach iteration keeps its subject.
func captureOnlyRemembered(c *Ctx) ([]state.Target, bool) {
	if !c.DelayedCaptureOnly || c.RepeatSubject != (state.Target{}) {
		return nil, false
	}
	return excludeCaptureOccurrences(c.Remembered, c.Captured), true
}

// chapterLinkedRemembered is a Saga chapter's Defined$ Remembered read when
// its resolution has remembered nothing of its own: the Saga's persistent
// list, what its earlier chapters remembered (TriggerContext.Chapter; CR
// 607.2a). A chapter that has written its own set, a RepeatEach iteration,
// and every other ability answer !ok and keep their selection rule.
func chapterLinkedRemembered(h Host, c *Ctx) ([]state.Target, bool) {
	if !c.Chapter || len(c.Remembered) > 0 || len(c.Captured) > 0 || len(c.DelayedRemembered) > 0 ||
		c.RepeatSubject != (state.Target{}) {
		return nil, false
	}
	return copyTargets(sourceRemembered(h, c)), true
}

// filterCapturedRemembered is the shared tail of selectRemembered and
// hostRemembered: the capture entries the source's written list does not
// hold are dropped (the first and third shapes above).
func filterCapturedRemembered(remembered, captured, delayedRemembered, persistent []state.Target) []state.Target {
	if len(captured) == 0 {
		return copyTargets(remembered)
	}
	if len(delayedRemembered) > 0 && sameTargets(captured, delayedRemembered) {
		return copyTargets(remembered)
	}
	if sameTargets(remembered, captured) && len(persistent) > 0 {
		return copyTargets(persistent)
	}
	// A captured entry the written list holds is kept, but only its WRITTEN
	// occurrence: the seeded one leads Remembered, so keeping it as well walks
	// the object before the cards the body remembered (Brago exiles Vow of
	// Flight and itself, then returns them: the list is [Vow, Brago] and
	// Brago's own capture must not put it first).
	seeded := make(map[state.Target]int, len(captured))
	for _, t := range captured {
		if containsTarget(persistent, t) && countTarget(remembered, t) > countTarget(captured, t) {
			seeded[t]++
		}
	}
	out := make([]state.Target, 0, len(remembered))
	for _, t := range remembered {
		if containsTarget(captured, t) && !containsTarget(persistent, t) {
			continue
		}
		if seeded[t] > 0 {
			seeded[t]--
			continue
		}
		out = append(out, t)
	}
	return out
}

// countTarget is how many times t occurs in ts.
func countTarget(ts []state.Target, t state.Target) int {
	n := 0
	for _, u := range ts {
		if u == t {
			n++
		}
	}
	return n
}

// effectiveSourceRemembered is the ONE home of the pending-referent rule over
// the source's persistent Remembered list: a live object with no pending
// snapshot (and any mid-resolution write to it) reads its own list; an object
// whose Incarnation has moved past a queued trigger's fire-time stamp is a
// NEW object (CR 400.7), and the pending trigger resolves the OLD object's
// snapshot instead -- the entry fold's clear is the new object's forgetting,
// never a licence to strand the old object's pending referents. Every reader
// of the persistent list in a trigger resolution goes through here
// (sourceRemembered for the Defined$/host reads, anyRemembered for the
// IsRemembered filter), so the two can never disagree on what "the source's
// remembered list" answers while a re-entry is pending.
func effectiveSourceRemembered(g *state.Game, tc TriggerContext, src *state.Object) []state.Target {
	if src == nil {
		return nil
	}
	if tc.servesSnapshot(src) {
		return tc.SourceRemembered
	}
	return src.Remembered
}

// servesSnapshot reports whether effectiveSourceRemembered answers src from
// the trigger's fire-time snapshot rather than src's live list.
func (tc TriggerContext) servesSnapshot(src *state.Object) bool {
	return src != nil && len(tc.SourceRemembered) > 0 && tc.SourceIncarnation != src.Incarnation
}

// SourceRemembered is effectiveSourceRemembered for callers outside effects
// (rules' trigger-condition gate) that must ask the same pending-referent
// question without re-deriving it.
func SourceRemembered(g *state.Game, tc TriggerContext, src *state.Object) []state.Target {
	return effectiveSourceRemembered(g, tc, src)
}

// sourceRemembered is the resolving source's persistent, event-backed
// Remembered list (nil for a departed source). A pending trigger that queued
// a fire-time snapshot (TriggerContext.SourceRemembered, the CR 400.7
// pending-referent capture) answers with THAT list when the live source's
// Incarnation has moved past the fire-time one: the source re-entered the
// battlefield as a new object while the trigger waited, and the entry fold's
// clear (CR 400.7: a re-entry forgets its former existence) is the NEW
// object's forgetting -- the Skyclave Apparition leave trigger that resolves
// after its source was reanimated must still return the exiled card. An
// unchanged object (the common case, and every mid-resolution write to the
// live list) reads the live field exactly as before.
func sourceRemembered(h Host, c *Ctx) []state.Target {
	return effectiveSourceRemembered(h.Game(), c.TriggerContext, h.Game().Obj(c.Source))
}

func sameTargets(a, b []state.Target) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func containsTarget(ts []state.Target, want state.Target) bool {
	for _, t := range ts {
		if t == want {
			return true
		}
	}
	return false
}

// moveZoneEvent preserves an exile's source provenance in MoveZone's existing
// IDs carrier. All effect primitives that move a card into exile use this one
// constructor, so ExiledWithSource is derived from the logged move rather than
// a live-only side table.
func moveZoneEvent(c *Ctx, id state.ObjID, from, to state.Zone) events.Event {
	ev := events.MarkExileExiler(events.Event{Kind: events.MoveZone, Obj: id, From: from, To: to}, c.Controller)
	if to == state.ZExile && exileProvenanceNeeded(c) {
		ev.IDs = []state.ObjID{c.Source}
	}
	return ev
}

// exileProvenanceNeeded avoids changing every ordinary exile event merely
// because it shares the movement primitive. A source needs the association
// only when its own compiled script later names the provenance, in either
// spelling: ExiledWithSource, or the Effect-delivered filter word
// ".ExiledWithEffectSource" (the leading dot keeps the ChangeZone rider key
// ExiledWithEffectSource$ out, since that mover tags its own exile); testing
// the immutable SVar table makes that decision stable through replay.
func exileProvenanceNeeded(c *Ctx) bool {
	if c == nil || c.Source == 0 {
		return false
	}
	for _, body := range c.SVars {
		if strings.Contains(body, "ExiledWithSource") || strings.Contains(body, ".ExiledWithEffectSource") {
			return true
		}
	}
	// The A: spelling (Mimeoplasm, Revered One's `ValidTgts$
	// Creature.ExiledWithSource`) and the S: spelling (Maralen, Fae
	// Ascendant's MayPlay `Affected$ ...ExiledWithSource`, exiled by a Dig)
	// name it on the source face's own ability or static lines, which no SVar
	// carries. Ctx.Host is bound by effects.Resolve; a Ctx that never entered
	// Resolve has no host and keeps the SVar-only read.
	return c.Host != nil && faceNamesExiledWithSource(c.Host, c.Source)
}

// svarsReadExiledWith reports whether the source's SVar table reads the
// cards exiled with it (an ExiledWith$ count or a Defined$ ExiledWith). The
// hidden-hand mover writes the exiled-with association only for such a
// source, so an ordinary hand exile's event log is unchanged; the SVar table
// is immutable, so the answer is stable through replay.
func svarsReadExiledWith(c *Ctx) bool {
	if c == nil || c.Source == 0 {
		return false
	}
	for _, body := range c.SVars {
		if strings.Contains(body, "ExiledWith") {
			return true
		}
	}
	return false
}

// faceAbilitiesNameExiledWithSource reports whether the source CARD's own
// A: ability lines name ExiledWithSource in any param value -- the ability
// spelling of the provenance need exileProvenanceNeeded's SVar scan and
// faceStaticsNameExiledWithSource's S: scan cover. Iterating the param map
// only feeds a boolean OR, so map order never reaches an event, and the
// printed face is immutable, so the answer is stable through replay.
func faceAbilitiesNameExiledWithSource(h Host, src state.ObjID) bool {
	o := h.Game().Obj(src)
	if o == nil || o.Face() == nil {
		return false
	}
	for _, sa := range o.Face().Abilities {
		if sa == nil {
			continue
		}
		for _, v := range sa.Params {
			if strings.Contains(v, "ExiledWithSource") {
				return true
			}
		}
	}
	return false
}

// faceNamesExiledWithSource is the settle sites' source-face test: the S:
// static spelling or the A: ability spelling of the same provenance need.
func faceNamesExiledWithSource(h Host, src state.ObjID) bool {
	return faceStaticsNameExiledWithSource(h, src) || faceAbilitiesNameExiledWithSource(h, src)
}

// faceStaticsNameExiledWithSource reports whether the source CARD's own
// Static lines name ExiledWithSource -- the S: static spelling of the same
// provenance need the SVar scan in exileProvenanceNeeded covers (Intellect
// Devourer's MayPlay grant, the shared-fate family). Iterating the param map
// only feeds a boolean OR, so map order never reaches an event.
func faceStaticsNameExiledWithSource(h Host, src state.ObjID) bool {
	o := h.Game().Obj(src)
	if o == nil || o.Face() == nil {
		return false
	}
	for _, st := range o.Face().Statics {
		for k, v := range st.Params {
			switch exiledWithSourceKeyCodes.Code(k) {
			case exiledWithSourceKeyFilterOrText:
				// The keys a static names its card filters and text by; the
				// ExiledWithSource provenance claim lives in one of these.
				if strings.Contains(v, "ExiledWithSource") {
					return true
				}
			}
		}
	}
	return false
}

// PlayerOf resolves a target to a player: an explicit player target, or the
// controller of a targeted object.
func PlayerOf(h Host, c *Ctx, t state.Target) state.PlayerID {
	if t.IsPlayer {
		return t.Player
	}
	if o := h.Game().Obj(t.Obj); o != nil {
		return o.Controller
	}
	return c.Controller
}

// definedPlayerOf is PlayerOf for one target of the Defined$ selector r. With no
// Defined$ written the resolver answers with the source, and that names the
// ability's controller, "you" (CR 109.5), who need not control the source any more.
func definedPlayerOf(h Host, c *Ctx, r Ref, t state.Target) state.PlayerID {
	if !r.Set() && !t.IsPlayer && t.Obj == c.Source {
		return c.Controller
	}
	return PlayerOf(h, c, t)
}

// validStackToken is one comma-separated token of a Defined$ ValidStack spec.
// The kind half is state.StackKindToken -- the SAME kind/controller/card-type
// grammar target legality's TargetType$ census parses (rules delegates to
// state; effects cannot import rules, which is exactly why the grammar lives
// in state) -- plus the two qualifiers only a ValidStack spec carries:
//
//   - "Other" (Reverse the Polarity's, Swift Silence's `Spell.Other`): the
//     object is not the resolving ability's own source object. Same
//     relative-to-source reading the card-spec grammar's Other predicate
//     gives ValidTgts$.
//   - "sharesNameWith <card-spec>" (Grimoire Thief's
//     `Spell.sharesNameWith ExiledWithSource`): the object's face name is
//     the name of some card matching <card-spec>, evaluated with the
//     ordinary object matcher. An inner spec this build cannot resolve
//     (ExiledWithSource needs exile provenance it does not track) matches no
//     card, so the name set is empty and the token admits nothing -- the
//     fail-closed direction, never widened.
//   - "otherAbility" (Ulalek, Fused Atrocity's
//     `Ability.YouCtrl+otherAbility`): the object is not the ability
//     currently RESOLVING, nor any other instance or copy of that same
//     printed ability. The anchor is Ctx.ResolvingObj -- the stack-object
//     wrapper rules knows as e.resolvingObj / rp.obj -- NOT Ctx.Source,
//     which for an ability resolution is the source PERMANENT
//     and is not on the stack, so a Source-anchored exclusion would
//     exclude nothing and Ulalek's trigger would copy itself (each copy
//     asking its pay question again -- an unbounded regress). The family
//     half (same Source permanent AND same Ability pointer -- StackCopy
//     preserves both, and every mint of one printed trigger shares the
//     parsed slice's pointer) is the loop guard's second half, needed the
//     moment MORE THAN ONE instance of the trigger can be on the stack at
//     once: a paid Ulalek trigger's copy is itself an ability wrapper, the
//     copy asks the same {C}{C} question on resolution, and a
//     deterministic host answers it the same way every time -- the walk
//     never terminates. Oracle text would copy other instances and let
//     each copy's controller decline; this build's hosts cannot express a
//     decline (a recorded stand-in). A context with
//     ResolvingObj zero (a hand-built one, or a resolution path that never
//     set it) falls back to the Ctx.Source id alone -- never widened.
type validStackToken struct {
	kt             state.StackKindToken
	other          bool
	otherAbility   bool
	sharesNameWith string
}

// validStackTokens parses a Defined$ ValidStack spec into its tokens. A
// token whose base names no stack kind is skipped (the same non-stack-token
// rule the TargetType$ census applies); a spec with no usable token at all
// degrades to Spell-only -- the narrow default, never a widened one.
func validStackTokens(spec string) []validStackToken {
	spellOnly := validStackToken{kt: state.StackKindToken{Kinds: [3]bool{state.StackKindSpell: true}}}
	var toks []validStackToken
	for t := range strings.SplitSeq(spec, ",") {
		kt, ok := state.StackKindTokenOf(t)
		if !ok {
			continue
		}
		tok := validStackToken{kt: kt}
		_, rest, _ := strings.Cut(strings.TrimSpace(t), ".")
		for q := range strings.SplitSeq(rest, ".") {
			q = strings.TrimSpace(q)
			if inner, is := strings.CutPrefix(q, "sharesNameWith"); is {
				tok.sharesNameWith = strings.TrimSpace(inner)
				continue
			}
			// A `+`-compound qualifier (Ulalek's `YouCtrl+otherAbility`) is
			// one dot-split token; its halves are conjunctive. State's own
			// qualifier switch ignores the compound entirely, so the
			// controller half is recovered here onto tok.kt -- the token
			// validStackAdmits re-reads through state.StackKindAdmits. The
			// plain forms keep their exact state-side reading either way.
			for sub := range strings.SplitSeq(q, "+") {
				switch validStackTokensCodes.Code(string(strings.TrimSpace(sub))) {
				case validStackTokensYouCtrl:
					tok.kt.YouCtrl = true
				case validStackTokensOppCtrl:
					tok.kt.OppCtrl = true
				case validStackTokensOther:
					tok.other = true
				case validStackTokensOtherAbility:
					tok.otherAbility = true
				}
			}
		}
		toks = append(toks, tok)
	}
	if len(toks) == 0 {
		return []validStackToken{spellOnly}
	}
	return toks
}

// validStackTargets resolves a Defined$ ValidStack spec to the stack objects
// it names, at resolution time, in stack order (the stack zone's arena
// order -- the same enumeration the target census uses). Kind membership and
// controller qualifiers go through state.StackKindAdmits, so this arm cannot
// drift from what target legality offers; Other, otherAbility and
// sharesNameWith are the ValidStack-only qualifiers validStackToken carries.
// The otherAbility exclusion anchors on the RESOLVING WRAPPER
// (Ctx.ResolvingObj, falling back to Ctx.Source when zero) and its whole
// printed-ability family -- see validStackToken's doc.
func validStackTargets(g *state.Game, spec string, c *Ctx) []state.Target {
	toks := validStackTokens(spec)
	// One name set per distinct sharesNameWith inner spec, built before any
	// admission test so a card's position on the stack cannot order anything.
	// Distinct specs are collected in token order and matched cards are
	// walked in arena order -- no map range reaches a target list.
	var nameSets map[string]map[string]bool
	for _, tok := range toks {
		if tok.sharesNameWith == "" {
			continue
		}
		if nameSets == nil {
			nameSets = map[string]map[string]bool{}
		}
		if _, done := nameSets[tok.sharesNameWith]; done {
			continue
		}
		names := map[string]bool{}
		sc := c.SpecContext(c.Controller)
		for i := range g.Objs {
			o := &g.Objs[i]
			if o.Face() == nil {
				continue
			}
			if MatchesObjectCtx(g, tok.sharesNameWith, o, sc) {
				names[o.Face().Name] = true
			}
		}
		nameSets[tok.sharesNameWith] = names
	}
	anchorID := c.ResolvingObj
	if anchorID == 0 {
		anchorID = c.Source // a hand-built context degrades to the same shape, never widened
	}
	// The anchor's family identity: same source permanent AND same Ability
	// pointer (the resolving wrapper's own mint). Nil when the anchor is a
	// spell resolution (a card object has no Ability -- the exclusion then
	// degrades to the plain id test below) or the anchor object is gone.
	var anchor *state.Object
	if anchorID != 0 {
		anchor = g.Obj(anchorID)
	}
	var out []state.Target
	for _, oid := range g.Zone(state.ZStack, 0) {
		o := g.Obj(oid)
		if o == nil {
			continue
		}
		if !validStackAdmits(toks, state.StackKindOf(g, o), o, o.Controller, c.Controller, c.Source, anchor, anchorID, nameSets) {
			continue
		}
		out = append(out, state.Target{Obj: oid})
	}
	return out
}

// validStackAdmits reports whether any token admits the stack object o.
// Token semantics are OR, the same as the TargetType$ census; each token's
// kind/controller half is state.StackKindAdmits on that one token, and the
// ValidStack-only qualifiers narrow it further.
func validStackAdmits(toks []validStackToken, k state.StackObjKind, o *state.Object,
	controller, you state.PlayerID, source state.ObjID, anchor *state.Object, anchorID state.ObjID,
	nameSets map[string]map[string]bool) bool {
	for _, tok := range toks {
		if !state.StackKindAdmits([]state.StackKindToken{tok.kt}, k, o, controller, you) {
			continue
		}
		if tok.other && o.ID == source {
			continue
		}
		if tok.otherAbility {
			// Same printed ability as the resolving one: the resolving wrapper
			// itself, every other instance of it, and every copy of either.
			if anchor != nil && anchor.Ability != nil &&
				o.Ability == anchor.Ability && o.Source == anchor.Source {
				continue
			}
			if o.ID == anchorID {
				continue
			}
		}
		if tok.sharesNameWith != "" {
			f := o.Face()
			if f == nil || !nameSets[tok.sharesNameWith][f.Name] {
				continue
			}
		}
		return true
	}
	return false
}

type definedSpecCode uint16

const (
	definedSpecEmpty definedSpecCode = iota + 1
	definedSpecOriginalHost
	definedSpecSelf
	definedSpecYou
	definedSpecTopThirdOfLibrary
	definedSpecEnchantedPlayer
	definedSpecTopOrBottomOfLibrary
	definedSpecTriggeredOpponentVoted
	definedSpecFlipResult
	definedSpecRemembered
	definedSpecRememberedPlayer
	definedSpecExiled
	definedSpecCounterPutCards
	definedSpecImprintedLKI
	definedSpecImprinted
	definedSpecRememberedCard
	definedSpecChosen
	definedSpecPlayerIsRemembered
	definedSpecPlayerChosen
	definedSpecRememberedController
	definedSpecNonRememberedController
	definedSpecRememberedOwner
	definedSpecTargetedController
	definedSpecTargetedPlayer
	definedSpecTargetedOwner
	definedSpecChosenController
	definedSpecChosenCardController
	definedSpecCardController
	definedSpecTargeted
	definedSpecTargetedCard
	definedSpecRememberedFirst
	definedSpecParentTarget
	definedSpecParentTargetedController
	definedSpecThisTargetedCard
	definedSpecTriggeredAttackers
	definedSpecTriggeredAttacker
	definedSpecTriggeredTargetLKICopy
	definedSpecTriggeredObject
	definedSpecTriggeredCard
	definedSpecRememberedLKI
	definedSpecTriggeredBlocker
	definedSpecDelayTriggerRememberedLKI
	definedSpecDelayTriggerRemembered
	definedSpecTriggeredSpellAbility
	definedSpecTriggeredTarget
	definedSpecTriggeredSource
	definedSpecTriggeredSourceSAController
	definedSpecTriggeredTargets
	definedSpecTriggeredSourcesController
	definedSpecConvoked
	definedSpecPromised
	definedSpecPromisedSnapshot
	definedSpecReplacedCard
	definedSpecReplacedCards
	definedSpecReplacedTarget
	definedSpecReplacedSource
	definedSpecReplacedSourceController
	definedSpecReplacedTargetController
	definedSpecReplacedCardController
	definedSpecReplacedCardLKIController
	definedSpecTriggeredCardOpponent
	definedSpecTriggeredAttackerOwner
	definedSpecTriggeredDefendingPlayer
	definedSpecTriggeredPlayer
	definedSpecTriggeredAttackingPlayer
	definedSpecTriggeredAttackedTarget
	definedSpecTriggeredActivator
	definedSpecTriggeredCardController
	definedSpecTriggeredCardOwner
	definedSpecTriggeredCombatantController
	definedSpecExiledWith
	definedSpecEquipped
	definedSpecOpponent
	definedSpecReplacedPlayer
	definedSpecNonReplacedPlayer
	definedSpecPlayer
	definedSpecTriggeredSpellAbilityTargets
	definedSpecCardOwner
	definedSpecOriginalHostController
	definedSpecActivePlayer
	definedSpecAttackingPlayer
	definedSpecEnchantedController
	definedSpecEnchantedOwner
)

var definedSpecCodes = state.NewStrCodes(
	state.StrEntry[definedSpecCode]{Key: "", Val: definedSpecEmpty},
	state.StrEntry[definedSpecCode]{Key: "OriginalHost", Val: definedSpecOriginalHost},
	state.StrEntry[definedSpecCode]{Key: "Self", Val: definedSpecSelf},
	state.StrEntry[definedSpecCode]{Key: "Parent", Val: definedSpecSelf},
	state.StrEntry[definedSpecCode]{Key: "EffectSource", Val: definedSpecSelf},
	state.StrEntry[definedSpecCode]{Key: "CorrectedSelf", Val: definedSpecSelf},
	state.StrEntry[definedSpecCode]{Key: "You", Val: definedSpecYou},
	state.StrEntry[definedSpecCode]{Key: "TopThirdOfLibrary", Val: definedSpecTopThirdOfLibrary},
	state.StrEntry[definedSpecCode]{Key: "EnchantedPlayer", Val: definedSpecEnchantedPlayer},
	state.StrEntry[definedSpecCode]{Key: "TopOfLibrary", Val: definedSpecTopOrBottomOfLibrary},
	state.StrEntry[definedSpecCode]{Key: "BottomOfLibrary", Val: definedSpecTopOrBottomOfLibrary},
	state.StrEntry[definedSpecCode]{Key: "TriggeredOpponentVotedSame", Val: definedSpecTriggeredOpponentVoted},
	state.StrEntry[definedSpecCode]{Key: "TriggeredOpponentVotedDiff", Val: definedSpecTriggeredOpponentVoted},
	state.StrEntry[definedSpecCode]{Key: "FlippedHeads", Val: definedSpecFlipResult},
	state.StrEntry[definedSpecCode]{Key: "FlippedTails", Val: definedSpecFlipResult},
	state.StrEntry[definedSpecCode]{Key: "Remembered", Val: definedSpecRemembered},
	state.StrEntry[definedSpecCode]{Key: "RememberedPlayer", Val: definedSpecRememberedPlayer},
	state.StrEntry[definedSpecCode]{Key: "RememberedPlayers", Val: definedSpecRememberedPlayer},
	state.StrEntry[definedSpecCode]{Key: "Exiled", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "Revealed", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "ExiledCards", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "RevealedCards", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "Discarded", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "DiscardedCards", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "Tapped", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "TappedCards", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "Returned", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "ReturnedCards", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "Sacrificed", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "SacrificedCards", Val: definedSpecExiled},
	state.StrEntry[definedSpecCode]{Key: "CounterPutCards", Val: definedSpecCounterPutCards},
	state.StrEntry[definedSpecCode]{Key: "ImprintedLKI", Val: definedSpecImprintedLKI},
	state.StrEntry[definedSpecCode]{Key: "Imprinted", Val: definedSpecImprinted},
	state.StrEntry[definedSpecCode]{Key: "ImprintedController", Val: definedSpecImprinted},
	state.StrEntry[definedSpecCode]{Key: "RememberedCard", Val: definedSpecRememberedCard},
	state.StrEntry[definedSpecCode]{Key: "ChosenCard", Val: definedSpecChosen},
	state.StrEntry[definedSpecCode]{Key: "ChosenPlayer", Val: definedSpecChosen},
	state.StrEntry[definedSpecCode]{Key: "Player.IsRemembered", Val: definedSpecPlayerIsRemembered},
	state.StrEntry[definedSpecCode]{Key: "Player.Chosen", Val: definedSpecPlayerChosen},
	state.StrEntry[definedSpecCode]{Key: "RememberedController", Val: definedSpecRememberedController},
	state.StrEntry[definedSpecCode]{Key: "NonRememberedController", Val: definedSpecNonRememberedController},
	state.StrEntry[definedSpecCode]{Key: "OppNonRememberedController", Val: definedSpecNonRememberedController},
	state.StrEntry[definedSpecCode]{Key: "RememberedOwner", Val: definedSpecRememberedOwner},
	state.StrEntry[definedSpecCode]{Key: "TargetedController", Val: definedSpecTargetedController},
	state.StrEntry[definedSpecCode]{Key: "TargetedPlayer", Val: definedSpecTargetedPlayer},
	state.StrEntry[definedSpecCode]{Key: "TargetedOwner", Val: definedSpecTargetedOwner},
	state.StrEntry[definedSpecCode]{Key: "ChosenController", Val: definedSpecChosenController},
	state.StrEntry[definedSpecCode]{Key: "ChosenCardController", Val: definedSpecChosenCardController},
	state.StrEntry[definedSpecCode]{Key: "CardController", Val: definedSpecCardController},
	state.StrEntry[definedSpecCode]{Key: "Targeted", Val: definedSpecTargeted},
	state.StrEntry[definedSpecCode]{Key: "TargetedCard", Val: definedSpecTargetedCard},
	state.StrEntry[definedSpecCode]{Key: "RememberedFirst", Val: definedSpecRememberedFirst},
	state.StrEntry[definedSpecCode]{Key: "ParentTarget", Val: definedSpecParentTarget},
	state.StrEntry[definedSpecCode]{Key: "ParentTargeted", Val: definedSpecParentTarget},
	state.StrEntry[definedSpecCode]{Key: "ParentTargetedController", Val: definedSpecParentTargetedController},
	state.StrEntry[definedSpecCode]{Key: "ThisTargetedCard", Val: definedSpecThisTargetedCard},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttackers", Val: definedSpecTriggeredAttackers},
	state.StrEntry[definedSpecCode]{Key: "TriggeredTargetLKICopy", Val: definedSpecTriggeredTargetLKICopy},
	state.StrEntry[definedSpecCode]{Key: "TriggeredObject", Val: definedSpecTriggeredObject},
	state.StrEntry[definedSpecCode]{Key: "TriggeredObjectLKICopy", Val: definedSpecTriggeredObject},
	state.StrEntry[definedSpecCode]{Key: "TriggeredCard", Val: definedSpecTriggeredCard},
	state.StrEntry[definedSpecCode]{Key: "TriggeredCardLKICopy", Val: definedSpecTriggeredCard},
	state.StrEntry[definedSpecCode]{Key: "TriggeredNewCard", Val: definedSpecTriggeredCard},
	state.StrEntry[definedSpecCode]{Key: "TriggeredNewCardLKICopy", Val: definedSpecTriggeredCard},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSourceSA", Val: definedSpecTriggeredCard},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttacker", Val: definedSpecTriggeredAttacker},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttackerLKICopy", Val: definedSpecTriggeredAttacker},
	state.StrEntry[definedSpecCode]{Key: "TriggeredCards", Val: definedSpecTriggeredCard},
	state.StrEntry[definedSpecCode]{Key: "RememberedLKI", Val: definedSpecRememberedLKI},
	state.StrEntry[definedSpecCode]{Key: "TriggeredBlocker", Val: definedSpecTriggeredBlocker},
	state.StrEntry[definedSpecCode]{Key: "TriggeredBlockerLKICopy", Val: definedSpecTriggeredBlocker},
	state.StrEntry[definedSpecCode]{Key: "DelayTriggerRememberedLKI", Val: definedSpecDelayTriggerRememberedLKI},
	state.StrEntry[definedSpecCode]{Key: "DelayTriggerRemembered", Val: definedSpecDelayTriggerRemembered},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSpellAbility", Val: definedSpecTriggeredSpellAbility},
	state.StrEntry[definedSpecCode]{Key: "TriggeredTarget", Val: definedSpecTriggeredTarget},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSource", Val: definedSpecTriggeredSource},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSources", Val: definedSpecTriggeredSource},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSourceLKICopy", Val: definedSpecTriggeredSource},
	// TriggeredFighterLKICopy: the creature a Mode$ Fight trigger fired for
	// (Foe-Razer Regent), the fight hit's source role.
	state.StrEntry[definedSpecCode]{Key: "TriggeredFighterLKICopy", Val: definedSpecTriggeredSource},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSourceSAController", Val: definedSpecTriggeredSourceSAController},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSourceController", Val: definedSpecTriggeredSourceSAController},
	state.StrEntry[definedSpecCode]{Key: "TriggeredTargetController", Val: definedSpecTriggeredSourceSAController},
	state.StrEntry[definedSpecCode]{Key: "TriggeredTargets", Val: definedSpecTriggeredTargets},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSourcesController", Val: definedSpecTriggeredSourcesController},
	state.StrEntry[definedSpecCode]{Key: "Convoked", Val: definedSpecConvoked},
	state.StrEntry[definedSpecCode]{Key: "Promised", Val: definedSpecPromised},
	state.StrEntry[definedSpecCode]{Key: "PromisedSnapshot", Val: definedSpecPromisedSnapshot},
	state.StrEntry[definedSpecCode]{Key: "ReplacedCard", Val: definedSpecReplacedCard},
	state.StrEntry[definedSpecCode]{Key: "ReplacedCards", Val: definedSpecReplacedCards},
	state.StrEntry[definedSpecCode]{Key: "ReplacedTarget", Val: definedSpecReplacedTarget},
	state.StrEntry[definedSpecCode]{Key: "ReplacedSource", Val: definedSpecReplacedSource},
	state.StrEntry[definedSpecCode]{Key: "ReplacedSourceController", Val: definedSpecReplacedSourceController},
	state.StrEntry[definedSpecCode]{Key: "ReplacedTargetController", Val: definedSpecReplacedTargetController},
	state.StrEntry[definedSpecCode]{Key: "ReplacedCardController", Val: definedSpecReplacedCardController},
	state.StrEntry[definedSpecCode]{Key: "ReplacedCardLKIController", Val: definedSpecReplacedCardLKIController},
	state.StrEntry[definedSpecCode]{Key: "TriggeredCardOpponent", Val: definedSpecTriggeredCardOpponent},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttackerOwner", Val: definedSpecTriggeredAttackerOwner},
	state.StrEntry[definedSpecCode]{Key: "TriggeredDefendingPlayer", Val: definedSpecTriggeredDefendingPlayer},
	state.StrEntry[definedSpecCode]{Key: "TriggeredPlayer", Val: definedSpecTriggeredPlayer},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttackingPlayer", Val: definedSpecTriggeredAttackingPlayer},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttackedTarget", Val: definedSpecTriggeredAttackedTarget},
	state.StrEntry[definedSpecCode]{Key: "TriggeredActivator", Val: definedSpecTriggeredActivator},
	state.StrEntry[definedSpecCode]{Key: "TriggeredCardController", Val: definedSpecTriggeredCardController},
	state.StrEntry[definedSpecCode]{Key: "TriggeredCardOwner", Val: definedSpecTriggeredCardOwner},
	state.StrEntry[definedSpecCode]{Key: "NonTriggeredCardOwner", Val: definedSpecTriggeredCardOwner},
	state.StrEntry[definedSpecCode]{Key: "TriggeredAttackerController", Val: definedSpecTriggeredCombatantController},
	state.StrEntry[definedSpecCode]{Key: "TriggeredBlockerController", Val: definedSpecTriggeredCombatantController},
	state.StrEntry[definedSpecCode]{Key: "ExiledWith", Val: definedSpecExiledWith},
	state.StrEntry[definedSpecCode]{Key: "ExiledWithSource", Val: definedSpecExiledWith},
	state.StrEntry[definedSpecCode]{Key: "Equipped", Val: definedSpecEquipped},
	state.StrEntry[definedSpecCode]{Key: "Enchanted", Val: definedSpecEquipped},
	state.StrEntry[definedSpecCode]{Key: "AttachedTo", Val: definedSpecEquipped},
	state.StrEntry[definedSpecCode]{Key: "Opponent", Val: definedSpecOpponent},
	state.StrEntry[definedSpecCode]{Key: "Player.Opponent", Val: definedSpecOpponent},
	state.StrEntry[definedSpecCode]{Key: "Player.Other", Val: definedSpecOpponent},
	state.StrEntry[definedSpecCode]{Key: "ReplacedPlayer", Val: definedSpecReplacedPlayer},
	state.StrEntry[definedSpecCode]{Key: "NonReplacedPlayer", Val: definedSpecNonReplacedPlayer},
	state.StrEntry[definedSpecCode]{Key: "Player", Val: definedSpecPlayer},
	state.StrEntry[definedSpecCode]{Key: "TriggeredSpellAbilityTargets", Val: definedSpecTriggeredSpellAbilityTargets},
	state.StrEntry[definedSpecCode]{Key: "CardOwner", Val: definedSpecCardOwner},
	state.StrEntry[definedSpecCode]{Key: "OriginalHostController", Val: definedSpecOriginalHostController},
	state.StrEntry[definedSpecCode]{Key: "ActivePlayer", Val: definedSpecActivePlayer},
	state.StrEntry[definedSpecCode]{Key: "AttackingPlayer", Val: definedSpecAttackingPlayer},
	state.StrEntry[definedSpecCode]{Key: "EnchantedController", Val: definedSpecEnchantedController},
	state.StrEntry[definedSpecCode]{Key: "EnchantedOwner", Val: definedSpecEnchantedOwner},
)

type effectOwnerPlayersCode uint16

const (
	effectOwnerPlayersYou effectOwnerPlayersCode = iota + 1
	effectOwnerPlayersOpponent
)

var effectOwnerPlayersCodes = state.NewStrCodes(
	state.StrEntry[effectOwnerPlayersCode]{Key: "", Val: effectOwnerPlayersYou},
	state.StrEntry[effectOwnerPlayersCode]{Key: "You", Val: effectOwnerPlayersYou},
	state.StrEntry[effectOwnerPlayersCode]{Key: "Opponent", Val: effectOwnerPlayersOpponent},
	state.StrEntry[effectOwnerPlayersCode]{Key: "Other", Val: effectOwnerPlayersOpponent},
)

type validStackTokensCode uint16

const (
	validStackTokensYouCtrl validStackTokensCode = iota + 1
	validStackTokensOppCtrl
	validStackTokensOther
	validStackTokensOtherAbility
)

var validStackTokensCodes = state.NewStrCodes(
	state.StrEntry[validStackTokensCode]{Key: "YouCtrl", Val: validStackTokensYouCtrl},
	state.StrEntry[validStackTokensCode]{Key: "OppCtrl", Val: validStackTokensOppCtrl},
	state.StrEntry[validStackTokensCode]{Key: "Other", Val: validStackTokensOther},
	state.StrEntry[validStackTokensCode]{Key: "otherAbility", Val: validStackTokensOtherAbility},
)

type exiledWithSourceKeyCode uint16

const (
	exiledWithSourceKeyFilterOrText exiledWithSourceKeyCode = iota + 1
)

var exiledWithSourceKeyCodes = state.NewStrCodes(
	state.StrEntry[exiledWithSourceKeyCode]{Key: "Affected", Val: exiledWithSourceKeyFilterOrText},
	state.StrEntry[exiledWithSourceKeyCode]{Key: "AffectedZone", Val: exiledWithSourceKeyFilterOrText},
	state.StrEntry[exiledWithSourceKeyCode]{Key: "Description", Val: exiledWithSourceKeyFilterOrText},
	// The card-filter keys the other static modes name the exiled set by:
	// Agatha's Soul Cauldron's GainsAbilitiesOf$, Circu, Dimir Lobotomist's
	// CantBeCast ValidCard$, Ashiok's Erasure's SharedRestrictions$.
	state.StrEntry[exiledWithSourceKeyCode]{Key: "GainsAbilitiesOf", Val: exiledWithSourceKeyFilterOrText},
	state.StrEntry[exiledWithSourceKeyCode]{Key: "GainsTriggerAbsOf", Val: exiledWithSourceKeyFilterOrText},
	state.StrEntry[exiledWithSourceKeyCode]{Key: "SharedRestrictions", Val: exiledWithSourceKeyFilterOrText},
	state.StrEntry[exiledWithSourceKeyCode]{Key: "ValidCard", Val: exiledWithSourceKeyFilterOrText},
)

// triggeredCardQualified resolves `<base>.<qualifier>` when base is one of the
// Triggered-card family spellings (definedSpecTriggeredCard), the singular
// attacker spellings (definedSpecTriggeredAttacker) or the source spellings
// (definedSpecSelf: Iron Man Armor's `Self.nonCreature`), the imprinted cards
// (`Imprinted.ExiledWithSource`), the parent's targets
// (`ParentTarget.attacking`) or the paid exile/reveal list
// (definedSpecExiled): the base's objects filtered by definedCardQualifierMatches. A compound (" & ") value is not
// this shape and is left to the callers that split it.
func triggeredCardQualified(h Host, c *Ctx, spec string) ([]state.Target, bool) {
	// Miss Highwater's `TriggeredLastStateBattlefieldLKICopy.<filter>...` is
	// this dotted shape over the triggered player's battlefield as it stood
	// when they lost, not over a Triggered-card referent.
	if ts, ok := lostBoardDefined(h, c, spec); ok {
		return ts, true
	}
	base, qual, dotted := strings.Cut(spec, ".")
	code := definedSpecCodes.Code(base)
	if !dotted || strings.Contains(spec, " & ") || (code != definedSpecTriggeredCard && code != definedSpecTriggeredAttacker && code != definedSpecSelf &&
		code != definedSpecImprinted && code != definedSpecParentTarget && code != definedSpecExiled) {
		return nil, false
	}
	ts, _ := definedSpec(h, c, base)
	g := h.Game()
	qual = strings.TrimSpace(qual)
	var out []state.Target
	for _, t := range ts {
		if o := g.Obj(t.Obj); o != nil && definedCardQualifierMatches(h, g, c, qual, o) {
			out = append(out, t)
		}
	}
	return out, true
}

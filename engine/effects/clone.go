package effects

import (
	"slices"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

func init() { Register("Clone", effClone) }

// effClone implements DB$ Clone (api:Clone), CR 613.1a's layer-1 copy: an
// EXISTING permanent becomes a copy of another object. It is the ONE
// primitive both clone routes call -- the standalone "CARDNAME becomes a copy
// of target creature" family (Vesuvan Doppelganger, Lazav, Body Double) and
// the "you may have it enter as a
// copy" family (Vizier of Many Faces), whose body is the same DB$ Clone with
// CloneTarget$ ReplacedCard.
//
// Two operands, matching Forge's CloneEffect:
//
//   - the copy SOURCE, i.e. the object whose characteristics are copied:
//     Defined$ when present, else the SA's own chosen targets (the
//     ValidTgts$ "copy target creature" shape), else a Choices$ pick.
//   - the BECOME operand, i.e. the object that turns into the copy:
//     CloneTarget$ when present, else the SA's own source (Self) -- "this
//     permanent becomes a copy".
//
// The copy itself is one events.ClonePermanent event, folded in Apply onto
// the target object's CopyFace basis. Routing the basis through
// state.Object.Face() is what makes every reader in the tree (name, types,
// keywords, colours, P/T, abilities, triggers, statics, mana production) see
// the copied characteristics by construction (CR 707.2) instead of each call
// site having to consult the layer system.
//
// The characteristic EXCEPTIONS (AddTypes$/RemoveCardTypes$/
// RemoveCreatureTypes$/RemoveSubTypes$/NonLegendary$, SetColor$/AddColors$,
// SetPower$/SetToughness$, AddKeywords$) and the AddSVars$/AddTriggers$/
// AddAbilities$ grants are copiable values (CR 707.9a/b): one CopyExcept event writes their
// final values onto the copied basis face, so a copy of this copy inherits
// them (CR 707.3). NewName$ rides the ClonePermanent event (the copy's name)
// and GainThisAbility$ True keeps the resolving ability and its source face's
// SVar table on the copy.
//
// Duration$ is honoured through the ordinary continuous-effect lifetime: a
// permanent copy (no Duration$, or Permanent) is cleared by the become
// object leaving the battlefield (CR 400.7, Move clears the basis); an
// UntilEndOfTurn copy is cleared at that cleanup (EndOfTurnCleanup's
// clone sweep); UntilYourNextTurn / UntilTheEndOfYourNextTurn use the
// engine's turn boundary; UntilUnattached clears when the become object is no
// longer attached (the clone sweep's attached check). UntilFacedown expires
// at the become object's turn-down, and UntilTargetedUntaps at the copied
// target's actual untap. A duration this build
// cannot place gets one loud Note and the copy lasts until the object leaves
// the battlefield.
func effClone(h Host, c *Ctx, sa *cards.SA) {
	g := h.Game()
	cp := CloneOf(sa)
	noteUnreadParams(h, c, "Clone", cp.Unread)
	if c.CloneEnter.ETB {
		// The ETB election is answered before the move. A decline is a real
		// answer, not the deterministic Choices$ fallback.
		if !c.CloneEnter.ChoiceValid {
			// No recorded election: the ETB body is outside the whitelist (an
			// out-of-scope rider -- Vesuva's IntoPlayTapped$, Cursed Mirror's
			// Duration$), so the entry walker skipped the election. A non-cast
			// entry of an in-scope carrier DOES record one: the ask is posed at
			// the MoveZone boundary for every entry, cast or not, that reaches
			// it with no other decision outstanding (engine/rules/replacement_etb.go).
			// Those skipped paths keep the loud unimplemented-API fallback -- the
			// copy is never silently dropped.
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "unimplemented API " + sa.API})
			return
		}
		if c.CloneEnter.Choice == 0 {
			return
		}
		// The election was made while the spell was announced, but a player
		// may respond before it resolves. Recheck both battlefield presence
		// and the body selector now: the chosen creature may have left, or
		// changed controller and no longer satisfy Choices$ Creature.OppCtrl.
		// An invalidated optional template means the entering object simply
		// enters as itself, never as a copy of an object from a former zone.
		if !cloneETBTemplateLegal(g, c, cp, h) {
			// The copy is not made (CR 614.1c): the riders that ride this
			// body's chain read the same election, so clearing it keeps every
			// rider off the object that now enters as itself (CR 707.9b).
			c.CloneEnter.ChoiceValid = false
			return
		}
	}

	// Copy SOURCE. CopyFromChosenName$ uses the name recorded on the
	// equipment by NameCard, not a battlefield target. The universe is the
	// same immutable card set the name decision offered.
	chosenName := ""
	if cp.CopyFromChosenName {
		if o := g.Obj(c.Source); o != nil {
			chosenName = o.ChosenName
		}
		if _, _, found := g.NameUniverse.FaceByName(chosenName); !found {
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Text: "Clone CopyFromChosenName$ has no matching named card in the universe; no copy"})
			return
		}
	}
	var source []state.Target
	// chosenPick is the Choices$ pick's object id, recorded so ExcludeChosen$
	// (Forge's "each OTHER creature you control becomes a copy") can drop it
	// from the become pool. Zero on every other source route (there is no
	// chosen object to exclude).
	var chosenPick state.ObjID
	spec := cp.Defined
	switch {
	case chosenName != "":
		// A name has no source ObjID. The copied face is resolved in Apply
		// from the universe carried by the game, keyed by this chosen name.
		source = []state.Target{{Obj: c.Source}}
	case c.CloneEnter.ETB:
		source = []state.Target{{Obj: c.CloneEnter.Choice}}
	case spec != "":
		ts, ok := knownDefinedTargets(h, c, spec)
		if !ok {
			// Fail closed: a source this build cannot resolve is one loud Note
			// and NO copy, never a silent fall-through to a wrong object (the
			// CopyPermanent convention -- a wrong copy is worse than none).
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone source " + spec + " is not resolvable; no copy"})
			return
		}
		source = ts
	case cp.Choices != "":
		// Choices$ <filter> is Forge's mid-resolution chooser for the copy
		// source (CR 706.2): "you may have this creature enter as a copy of
		// any creature on the battlefield". A real host gets the per-player
		// pick over the eligible pool; a no-host run (an effects test double,
		// a fuzz run) keeps the deterministic first-eligible stand-in under a
		// Note (the no-host path).
		spec := cp.Choices
		// ChoiceZone$ names the zone the Choices$ pick draws from. An absent
		// value keeps the historical battlefield pool byte-for-byte; a value
		// this build does not implement (or a filter head that cannot resolve
		// over a plain card object) FAILS CLOSED: one loud Note and no copy,
		// never a silent fall-through to a battlefield object (the CloneZone$
		// convention -- a wrong copy is worse than none).
		zone, zoneOK := cp.ChoiceZoneKind, cp.ChoiceZoneOK
		optional := cp.ChoiceOptional
		if !zoneOK {
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone ChoiceZone$ " + cp.ChoiceZone +
					" is not a zone this build can choose from; no copy"})
			return
		} else {
			cands := cloneChoiceCandidates(h, c, spec, zone)
			if len(cands) == 0 {
				h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
					Text: "Clone Choices$ " + spec + " has no eligible object; no copy"})
				return
			}
			optionKind := "permanent"
			if zone != state.ZBattlefield {
				optionKind = "card"
			}
			prompt := "Choose an object to copy"
			if title := cp.ChoiceTitle; title != "" {
				prompt = title
			}
			min := 1
			if optional {
				min = 0
			}
			d := &decision.Decision{Player: c.Controller, Kind: decision.KChoose, Min: min, Max: 1,
				Source: c.Source, ResumeKind: "clone_choice", ResumeSA: sa, Prompt: prompt}
			for i, t := range cands {
				d.Options = append(d.Options, decision.Option{Index: i, Kind: optionKind,
					Label: objName(h.Game(), t.Obj), Obj: t.Obj, Player: c.Controller})
			}
			if optional {
				// ChoiceOptional$ True: an explicit decline. Option indices stay
				// the candidate indices, so the decline option rides LAST and an
				// existing carrier's permanent option order is unchanged.
				d.Options = append(d.Options, decision.Option{Index: len(cands), Kind: "decline",
					Label: "No — do not copy", Player: c.Controller})
			}
			if ans, ok := AskTape(h, d); ok {
				// Answered in place. A zero id is a real decline when the
				// ask offered one (ChoiceOptional$ True), and otherwise a
				// malformed or empty answer -- one loud Note and no copy,
				// never a silent fall-through to an object the chooser did
				// not name.
				pick := state.ObjID(0)
				if len(ans) > 0 {
					pick = ans[0].Obj
				}
				if pick == 0 {
					if optional {
						return
					}
					h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
						Text: "Clone Choices$ answer named no object; no copy"})
					return
				}
				source = []state.Target{{Obj: pick}}
				chosenPick = pick
			} else {
				h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
					Text: "Clone Choices$ picks the first eligible object (no engine host to ask)"})
				source = []state.Target{{Obj: cands[0].Obj}}
				chosenPick = cands[0].Obj
			}
		}
	default:
		// No Defined$/Choices$: the SA's own chosen target is the object to
		// copy (the "target creature you control becomes a copy of target
		// creature" family has one target being both source and become).
		// A link with its OWN ValidTgts$ whose become operand names the
		// PARENT's target (Shuri's DBClone, CloneTarget$ ParentTarget under a
		// targeting Pump root) copies its own answer (Ctx.PickedTargets),
		// never the root's list: reading c.Targets made the copy source the
		// root's target, a self-copy with no change. Other shapes keep
		// c.Targets (the placement ask's answer for a depth-0 body).
		own := c.Targets
		if c.PickedTargets != nil && DefinedIsTargetReuse(cp.CloneTarget) {
			own = c.PickedTargets
		}
		for _, t := range own {
			if !t.IsPlayer {
				source = append(source, t)
			}
		}
		if len(source) == 0 {
			return
		}
	}

	// BECOME operand(s).
	become, ok := cloneBecome(h, c, cp)
	if !ok {
		h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
			Text: "Clone CloneTarget$ " + cp.CloneTarget +
				" is not resolvable; no copy"})
		return
	}
	if len(become) == 0 {
		return
	}

	// ExcludeChosen$ True drops the Choices$ pick from the become pool: Forge's
	// "each OTHER creature you control becomes a copy of that creature"
	// (Sakashima's Will, Brudiclad). Without it the chosen source is paired with
	// itself and takes a replay-visible self-copy ClonePermanent plus copy
	// marker -- a wrong copy, not a harmless one. An emptied pool is no copy,
	// recorded loudly (never a silent no-op).
	if cp.ExcludeChosen && chosenPick != 0 {
		kept := become[:0]
		for _, b := range become {
			if !b.IsPlayer && b.Obj == chosenPick {
				continue
			}
			kept = append(kept, b)
		}
		become = kept
		if len(become) == 0 {
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone ExcludeChosen$ left no become object; no copy"})
			return
		}
	}

	// Eligible (source, become) pairs, computed ONCE, before the Optional$
	// ask. A pair whose source object is gone, or whose become object is no
	// longer on the battlefield, cannot act -- the copy loop at the bottom
	// would silently skip it -- so asking the may-copy election over a board
	// where every pair is dead poses a decision whose EVERY answer does
	// nothing (Sarkhan Soul Aflame leaves the battlefield while its
	// Dragon-entry trigger waits on the stack). Filtering
	// here means the election is only posed when a copy can actually be made,
	// and the bottom loop walks the same pre-filtered pairs the ask was built
	// from -- one eligibility home, never two.
	type clonePair struct{ src, become state.Target }
	var pairs []clonePair
	for _, t := range source {
		if t.IsPlayer {
			continue
		}
		if chosenName == "" {
			srcObj := g.Obj(t.Obj)
			if srcObj == nil || srcObj.Face() == nil {
				continue
			}
			if zone := cp.CloneZone; zone != "" && !strings.EqualFold(srcObj.Zone.String(), zone) {
				continue
			}
		}
		for _, b := range become {
			if b.IsPlayer {
				continue
			}
			if obj := g.Obj(b.Obj); obj == nil || obj.Zone != state.ZBattlefield {
				continue
			}
			pairs = append(pairs, clonePair{src: t, become: b})
		}
	}
	if len(pairs) == 0 {
		return
	}

	// Optional$ True: the copier -- the resolving controller, who for every
	// corpus carrier is also the become object's controller -- takes the real
	// may-copy election (Sarkhan Soul Aflame's
	// "you may have CARDNAME become a copy of it"), answered in place via
	// AskTape; the answered decline returns without copying. A no-host run (an effects test double, a fuzz run)
	// keeps the deterministic take stand-in the pre-election build shipped,
	// byte-identical (the same convention the optional-discard family
	// records) -- a "may" that cannot ask never wedges.
	if !c.CloneEnter.ETB && cp.Optional {
		prompt := "You may have a permanent become a copy?"
		if ob := g.Obj(pairs[0].become.Obj); ob != nil && ob.Face() != nil {
			prompt = "You may have " + ob.Face().Name + " become a copy?"
		}
		d := &decision.Decision{Player: c.Controller, Kind: decision.KChoose, Min: 1, Max: 1,
			Source:     c.Source,
			ResumeKind: "clone", ResumeSA: sa,
			Prompt: prompt,
			Options: []decision.Option{
				{Index: 0, Kind: "yes", Label: "Yes — make the copy", Player: c.Controller},
				{Index: 1, Kind: "no", Label: "No", Player: c.Controller},
			}}
		if ans, ok := AskTape(h, d); ok {
			// Answered in place: copy on a yes, decline otherwise.
			if len(ans) == 0 || ans[0].Kind != "yes" {
				return
			}
		} else {
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone Optional$ resolved as take (no engine host to ask)"})
		}
	}

	// Collect the modifier registrations once; every become object shares
	// them. An unreadable modifier is one Note per call (never per object).
	// The compiled lists are shared by every resolution, so each one handed
	// to a continuous effect is cloned (no state object aliases the record).
	addTypes := cp.TypeAdds
	nonLegendary := cp.NonLegendary
	removeSubTypes := cp.RemoveSubTypes
	// Resolve the named grants against the resolving face before replacing its
	// copy basis. A copied object's SVar table is not the grantor's table.
	grantTable, grantSVars := cloneGrantSVars(c, g, cp.AddSVars)
	addKeywords := cp.AddKeywords
	// PumpKeywords$ is the Clone sibling of CopyPermanent's temporary-keyword
	// rider: the copy gains the named keywords for the PumpDuration$ window,
	// independent of Clone's own Duration$ (the copy's lifetime). Absent
	// PumpDuration$ means "for as long as the copy exists", so the grant rides
	// the copy unit's own lifetime; a present PumpDuration$ gets its own unit
	// key so an EOT grant can expire while a permanent copy survives (The
	// Fourteenth Doctor).
	pumpKeywords := cp.PumpKeywords
	pumpDuration := cp.PumpDuration
	newName := cp.NewName
	gainThisAbility := cp.GainThisAbility
	removeCardTypes := cp.RemoveCardTypes
	removeCreatureTypes := cp.RemoveCreatureTypes
	setPowerPresent, setPower := clonePT(h, c, cp.SetPower)
	setToughPresent, setTough := clonePT(h, c, cp.SetToughness)
	colorSpec := cp.SetColor
	var setColors []string
	var setColorPresent bool
	if colorSpec != "" {
		if !cp.SetColorOK {
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone SetColor$ " + colorSpec + " is not a colour this build can set; the copy keeps its colours"})
		} else {
			// SetColor$ is an overwrite (CR 613.1e "becomes"); an empty parse
			// (Colorless) is an overwrite to colourless, which the layer walk
			// honours through OverwriteColors with an empty AddColors. The
			// PRESENCE bit is tracked separately from the letters for exactly
			// that case: keying the registration on len(setColors) would make
			// SetColor$ Colorless a silent no-op.
			setColors = cp.SetColors
			setColorPresent = true
		}
	}
	// AddColors$ is additive (CR 707.9b); an unparseable list is loud.
	var addColorsL []string
	if cp.AddColors != "" {
		if cp.AddColorsOK {
			addColorsL = cp.AddColorsL
		} else {
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone AddColors$ " + cp.AddColors + " is not a colour this build can add; the copy keeps its colours"})
		}
	}
	// Unknown rider values stay loud rather than pretending to apply.
	unread := cloneRemoveCostUnread(cp)
	var lostSVars, lostTriggers []string
	for _, name := range cp.AddSVars {
		if _, ok := grantSVars[name]; !ok {
			lostSVars = append(lostSVars, name)
		}
	}
	for _, name := range cp.AddTriggers {
		raw, ok := grantTable[name]
		if !ok {
			lostTriggers = append(lostTriggers, name)
		} else if _, ok := cards.ParseTriggerLine(raw); !ok {
			lostTriggers = append(lostTriggers, name)
		}
	}
	if len(lostSVars) > 0 {
		unread = append(unread, "AddSVars$ "+strings.Join(lostSVars, ","))
	}
	if len(lostTriggers) > 0 {
		unread = append(unread, "AddTriggers$ "+strings.Join(lostTriggers, ","))
	}
	if cp.IntoPlayTappedSet && !c.CloneEnter.ETB {
		unread = append(unread, "IntoPlayTapped$ "+cp.IntoPlayTapped+" (no entry)")
	}
	// Preserve every named static's original body: the event fold installs
	// it on the copy face, where ALL static readers use the printed S: path.
	var staticBodies []string
	for _, name := range cp.StaticNames {
		raw := grantTable[name]
		if CloneStaticGrantReadable(grantTable, name) {
			staticBodies = append(staticBodies, raw)
		} else {
			unread = append(unread, "AddStaticAbilities$ "+name)
		}
	}
	// Emitted once per call, after an Optional$ yes (the decline path
	// returned before this point) or on the no-host take.
	if len(unread) > 0 {
		h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
			Text: "Clone does not read: " + strings.Join(unread, ", ")})
	}

	dur := cp.Duration
	// permanent is the "no Duration$/Permanent" classification; every clone
	// effect is registered with Permanent=false (see reg below), so the flag
	// itself is not carried onto the effects -- the no-duration case is simply
	// a unit with no expiry field, kept until the become object leaves.
	_, untilEOT, untilTurn, untilUnattached, durNote := cloneDuration(dur)
	// PumpKeywords$' own lifetime: an explicit PumpDuration$ wins, an absent
	// one rides the copy unit (dur/untilEOT/untilTurn). EOT maps to UntilEOT;
	// a next-turn spelling leaves UntilTurn zero for AddContinuous to derive
	// from Duration; an unresolvable spelling is one loud Note plus the
	// copy's own lifetime (never a silent over-extension past the copy).
	pumpDur, pumpEOT, pumpTurn := dur, untilEOT, untilTurn
	if len(pumpKeywords) > 0 && pumpDuration != "" {
		switch {
		case IsNextTurnDuration(pumpDuration):
			pumpDur, pumpEOT, pumpTurn = pumpDuration, false, 0
		case clonePumpDurationEOT(pumpDuration):
			pumpDur, pumpEOT, pumpTurn = "", true, 0
		default:
			h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller,
				Text: "Clone PumpDuration$ " + pumpDuration + " is not implemented; the keyword lasts as long as the copy"})
		}
	}
	// Same shape as the unread-modifier Note above: emitted once per call.
	if durNote != "" {
		h.Emit(events.Event{Kind: events.Note, Obj: c.Source, Player: c.Controller, Text: durNote})
	}

	cloneAbilityIndex, cloneTriggerIndex, gainCounter := int32(-1), int32(-1), ""
	if gainThisAbility {
		cloneAbilityIndex, cloneTriggerIndex, gainCounter = cloneGainRoot(g.Obj(c.Source), sa)
	}
	// The characteristic exceptions and the AddSVars$/AddTriggers$/AddAbilities$
	// grants are part of the copy's copiable values (CR 707.9a/b): one CopyExcept per
	// become object writes their final values onto its basis face right after
	// the ClonePermanent, so a copy of this copy inherits them (CR 707.3).
	// Two riders stay continuous effects: PumpKeywords$ (temporary, not an
	// exception) and a Changeling grant -- "except it has
	// changeling" is a characteristic-defining ability, which rules' type walk
	// must seed ahead of every ordinary layer-4 effect (CDAAllCreatureTypes,
	// CR 707.9d/613.3), so it keeps its layer-4 marker and layer-6 keyword.
	exc := copyExceptSpec{addTypes: addTypes, removeCardTypes: removeCardTypes,
		removeCreatureTypes: removeCreatureTypes || cp.SetCreatureTypes, removeSubTypes: removeSubTypes,
		removeLegendary: nonLegendary, setColors: setColors, setColorsPresent: setColorPresent,
		addColors: addColorsL, setPower: setPower, setPowerPresent: setPowerPresent,
		setToughness: setTough, setToughnessPresent: setToughPresent, noManaCost: cp.NoManaCost && cp.Embalm}
	var changeling []string
	for _, k := range addKeywords {
		if cards.KeywordHeadIDOf(k) == cards.KeywordHeadIDOf("Changeling") {
			changeling = append(changeling, k)
		} else {
			exc.keywords = append(exc.keywords, k)
		}
	}
	for _, name := range cp.AddSVars {
		if raw, ok := grantSVars[name]; ok {
			exc.svars = append(exc.svars, [2]string{name, raw})
		}
	}
	exc.svars = append(exc.svars, cloneETBTapLockSVars(sa, grantTable, c.CloneEnter.ETB)...)
	for _, name := range cp.AddTriggers {
		if raw, ok := grantTable[name]; ok {
			if _, ok := cards.ParseTriggerLine(raw); ok {
				exc.triggers = append(exc.triggers, raw)
			}
		}
	}
	// An AddAbilities$ name resolves against the resolving face's table (the
	// grantor's, not the copied face's); the {name, body} pair rides the
	// CopyExcept so the copy's basis face carries the ability (CR 707.9b).
	for _, name := range cp.AddAbilities {
		if sa := cards.ResolveSVar(grantTable, name); sa != nil && sa.Kind == "AB" {
			exc.abilities = append(exc.abilities, [2]string{name, grantTable[name]})
		}
	}
	for _, p := range pairs {
		t := p.src
		srcObj := g.Obj(t.Obj)
		if chosenName == "" && (srcObj == nil || srcObj.Face() == nil) {
			continue
		}
		b := p.become
		obj := g.Obj(b.Obj)
		if obj == nil || obj.Zone != state.ZBattlefield {
			continue
		}
		// The Embalm$ gate, read before the ClonePermanent fold replaces obj's face.
		pairExc := cloneEmbalmGate(exc, cp, obj)
		// One ClonePermanent event per (source, become) pair; the fold
		// snapshots the source's printed face onto the become object.
		ev := events.Event{Kind: events.ClonePermanent, Obj: b.Obj,
			IDs: []state.ObjID{t.Obj}, Player: c.Controller, Text: newName, From: cloneBasisZone(spec, c.CloneEnter.ETB)}
		if chosenName != "" {
			ev.Counter = "chosen-name"
			ev.Text = chosenName
		} else if gainThisAbility {
			ev.Counter = gainCounter
			if cloneTriggerIndex > 0 {
				ev.Amount = cloneTriggerIndex
			} else {
				ev.Amount = cloneAbilityIndex
			}
		} else if kw := cloneIfNewPayload(h, c, cp, t.Obj); kw != "" {
			// The conditional keyword riders (CR 707.9b, Flesh Duplicate's
			// "vanishing 3 if that creature doesn't have vanishing") ride the
			// ClonePermanent event as an "ifnew " payload; the fold expands
			// them onto the copy basis face, where their printed-shaped
			// entry counters and triggers are ordinary face machinery.
			ev.Counter = "ifnew " + kw
		}
		h.Emit(ev)
		if cp.RememberCloneOrigin {
			// RememberCloneOrigin$ True: the copied object joins the become
			// object's remembered set (Forge's CloneEffect addRemembered), both
			// halves as every other remembering primitive: the chain-local list
			// (ConditionDefined$ Remembered, the reflexive body's referent) and
			// the source object's event-backed list.
			c.Remembered = append(copyTargets(c.Remembered), state.Target{Obj: t.Obj})
			eventRemember(h, c, t.Obj)
		}
		for _, raw := range staticBodies {
			h.Emit(events.Event{Kind: events.CloneStatic, Obj: b.Obj, Text: raw})
		}
		exceptText := ""
		if x := copyExceptions(g.Obj(b.Obj), pairExc); !x.Empty() {
			exceptText = x.Text()
			h.Emit(events.Event{Kind: events.CopyExcept, Obj: b.Obj, Text: exceptText})
		}

		// Modifier layers, scoped to the become object (Card.Self with
		// Source = its own id, the effPump convention). The lifetime is
		// ALWAYS the source-leaves rule (Permanent=false): CR 400.7 makes
		// the object a new object the instant it leaves the battlefield, so
		// the copy and its modifiers must not follow it. active() drops the
		// unit on the source-leaves check and effectMoveSweep removes it from
		// e.continuous when the become object leaves (the CR 611.2a
		// "Permanent" flag would keep it applying to a re-entered object).
		regDur := func(ce state.ContinuousEffect, d string, eot bool, turn int32) {
			ce.Source = b.Obj
			ce.Affects = "Card.Self"
			ce.Controller = c.Controller
			ce.Duration = d
			ce.Permanent = false
			ce.UntilEOT = eot
			ce.UntilTurn = turn
			ce.CloneTarget = b.Obj
			if strings.EqualFold(d, "UntilTargetedUntaps") {
				ce.CloneDurationTarget = t.Obj
			}
			if untilUnattached {
				// The attachment (the resolving ability's source, e.g. the
				// Equipment) whose staying attached to the become object
				// keeps the copy alive.
				ce.CloneDurationTarget = c.Source
			}
			h.AddContinuous(ce)
		}
		reg := func(ce state.ContinuousEffect) {
			regDur(ce, dur, untilEOT, untilTurn)
		}
		if len(changeling) > 0 {
			reg(state.ContinuousEffect{Layer: state.LType, CDAAllCreatureTypes: true})
			reg(state.ContinuousEffect{Layer: state.LAbilities, AddKeywords: slices.Clone(changeling)})
		}
		if len(pumpKeywords) > 0 {
			regDur(state.ContinuousEffect{Layer: state.LAbilities, AddKeywords: slices.Clone(pumpKeywords)}, pumpDur, pumpEOT, pumpTurn)
		}
		if raw := cp.AttachedTo; raw != "" {
			attached := false
			for _, target := range DefinedSpec(h, c, raw) {
				if target.IsPlayer || target.Obj == 0 {
					continue
				}
				if bear := g.Obj(target.Obj); bear != nil && bear.Zone == state.ZBattlefield {
					h.Emit(events.Event{Kind: events.Attach, Obj: b.Obj, IDs: []state.ObjID{target.Obj}})
					attached = true
					break
				}
			}
			if !attached {
				h.Emit(events.Event{Kind: events.Note, Obj: b.Obj, Text: "Clone AttachedTo$ has no battlefield bearer"})
			}
		}
		if cp.FaceDown && !obj.FaceDown {
			h.Emit(events.Event{Kind: events.TurnFaceDown, Obj: b.Obj})
		}
		if cp.KeepFacedownFalse && obj.FaceDown {
			h.Emit(events.Event{Kind: events.TurnFaceUp, Obj: b.Obj})
		}
		// A standalone copy did not enter. Entry tapping is applied by the
		// replacement body only; ordinary Clone never changes tap status.
		if c.CloneEnter.ETB && cp.IntoPlayTappedTrue {
			h.Emit(events.Event{Kind: events.Tap, Obj: b.Obj})
		}
		// The layer-1 LCopy MARKER owns the copy's lifetime. It is always
		// registered (even when no modifier effect is), so rules' clone
		// sweep has exactly one owner per copy to expire and can drop the
		// marker's sibling effects with it. UntilUnattached ends the moment the
		// source stops being attached (rules' expireClonesOnEvent), with
		// EndOfTurnCleanup as the backstop; every other duration rides UntilEOT/UntilTurn or the
		// source-leaves rule.
		//
		// The marker also CARRIES the copy (source id, NewName$,
		// GainThisAbility$) so that expiring one unit on an object that
		// carries ANOTHER live unit re-bases the object onto the
		// survivor instead of clearing the shared CopyFace basis.
		reg(state.ContinuousEffect{Layer: state.LCopy, CloneSource: t.Obj,
			CloneSeq:  g.Obj(b.Obj).CloneSeq,
			CloneName: newName, CloneChosenName: chosenName,
			CloneStaticBodies: staticBodies, CloneGainThisAbility: gainThisAbility,
			CloneAbilityIndex: cloneAbilityIndex, CloneTriggerIndex: cloneTriggerIndex,
			CloneExcept: exceptText})
	}
}

// cloneRemoveCostUnread is the RemoveCost$ half of effClone's loud unread
// riders. RemoveCost$ rides the Embalm$ gate (Vizier of Many Faces): "it has
// no mana cost" is one of the CR 707.9b clause's token exceptions, applied
// (exc.noManaCost) only when the become object is the card's own embalm
// token. RemoveCost$ without the Embalm$ gate (a standalone route; the ETB
// whitelist, cloneETBShapeOK, holds that shape off) or a spelling other than
// True is one loud Note, never a silently dropped mana-cost rewrite. A gated
// rider whose Embalm$ provenance answers "not the token" is NOT this case --
// the card's own clause ("except if CARDNAME was embalmed") declines it, and
// cloneEmbalmGate's per-become-object suppression is the correct plain copy,
// never a dropped rider.
func cloneRemoveCostUnread(cp *CloneParams) []string {
	if cp.RemoveCostPresent && (!cp.NoManaCost || !cp.Embalm) {
		return []string{"RemoveCost$ (not an Embalm$ token's no-mana-cost exception)"}
	}
	return nil
}

// cloneEmbalmGate settles the Embalm$ gate (CR 707.9b's "if CARDNAME was
// embalmed") for one become object: the gated exceptions (AddTypes$,
// SetColor$, RemoveCost$) apply only when obj is the card's own embalm token,
// so a hard-cast carrier enters as a plain copy. It must be read BEFORE the
// ClonePermanent fold replaces obj's basis face with the copied one: the
// token's own copiable face is what carries the mint's no-mana-cost mark.
func cloneEmbalmGate(exc copyExceptSpec, cp *CloneParams, obj *state.Object) copyExceptSpec {
	if cp.Embalm && !cloneEmbalmProvenance(obj) {
		exc.addTypes, exc.setColors, exc.setColorsPresent, exc.noManaCost = nil, nil, false, false
	}
	return exc
}

// cloneEmbalmProvenance reports whether o, an Embalm$-gated Clone body's
// become object, is that card's embalm token: Forge's Embalm$ True marks the
// body's exception riders as the CR 707.9b clause "except if CARDNAME was
// embalmed, the token has no mana cost, it's white, and it's a Zombie in
// addition to its other types" (Vizier of Many Faces), so they apply only to
// the token the card's own embalm ability minted -- a hard-cast carrier
// enters as a plain copy. The provenance is derived from the token's own
// copiable face, never recorded state: the embalm mint writes its "no mana
// cost" exception (CopyExcept's NoManaCost) onto the token's basis face
// BEFORE it enters, the one mark of the embalm family a hard-cast carrier
// can never carry; CR 707.3 makes it copiable, so a copy of the token keeps
// the predicate, as a copy of an embalmed token should.
func cloneEmbalmProvenance(o *state.Object) bool {
	return o != nil && o.IsToken && o.Face() != nil && o.Face().CopyNoManaCost()
}

// cloneChainContains reports whether sa is the root ability or any SubAbility
// beneath it. It is the pointer-identity walk that recovers Forge's
// sa.getRootAbility(): cards.SA links SubAbility$ downward only, so the root
// is found by walking each printed candidate's own chain.
func cloneChainContains(root, sa *cards.SA) bool {
	for cur := root; cur != nil; cur = cur.Sub {
		if cur == sa {
			return true
		}
	}
	return false
}

// CloneStaticGrantReadable is shared by the ETB offer gate and the clone
// resolver. A named static must parse as an actual S: body; the fold installs
// its entire mode/parameter set through the ordinary printed-static path.
func CloneStaticGrantReadable(svars map[string]string, name string) bool {
	statics, ok := cards.ParseStaticLines(svars[name])
	return ok && len(statics) > 0
}

// CloneNamedGrantsReadable is the ETB offer gate's check for the AddSVars$ /
// AddTriggers$ / AddAbilities$ riders: every named SVar must exist, every
// named trigger must exist and parse, and every named ability must resolve to
// an activated ability, the same tests effClone applies when it registers the
// grant, so an unresolvable grant fails closed before the election instead of
// being dropped with a Note after the copy entered.
func CloneNamedGrantsReadable(svars map[string]string, cp *CloneParams) bool {
	for _, name := range cp.AddSVars {
		if _, ok := svars[name]; !ok {
			return false
		}
	}
	for _, name := range cp.AddAbilities {
		if sa := cards.ResolveSVar(svars, name); sa == nil || sa.Kind != "AB" {
			return false
		}
	}
	for _, name := range cp.AddTriggers {
		raw, ok := svars[name]
		if !ok {
			return false
		}
		if _, ok := cards.ParseTriggerLine(raw); !ok {
			return false
		}
	}
	return true
}

// cloneNames splits a comma-separated SVar grant in printed order.
func cloneNames(raw string) []string {
	var names []string
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// cloneBecome resolves CloneTarget$. Absent means Self (the resolving
// ability's own source object) -- "this permanent becomes a copy" -- except
// on a targeting Choices$ ability, where the Choices$ pick is the source and
// the target is the become operand (CloneParams.ChoicesTargetBecome), read
// as CloneTarget$ Targeted. The named forms reuse the same Defined$ referent
// grammar the source half uses.
func cloneBecome(h Host, c *Ctx, cp *CloneParams) ([]state.Target, bool) {
	if c.CloneEnter.BecomeValid {
		return []state.Target{{Obj: c.CloneEnter.Become}}, true
	}
	spec := cp.CloneTarget
	if cp.ChoicesTargetBecome {
		spec = "Targeted"
	}
	if spec == "" {
		if c.Source == 0 {
			return nil, true
		}
		return []state.Target{{Obj: c.Source}}, true
	}
	if strings.EqualFold(spec, "Self") {
		return []state.Target{{Obj: c.Source}}, true
	}
	// CloneTarget$ Valid <spec>: every battlefield object the filter admits
	// (the "each other creature you control becomes a copy" shape), through
	// the same battlefield sweep Defined's Valid form uses.
	if rest, ok := strings.CutPrefix(spec, "Valid "); ok {
		return battlefieldValidTargets(h, c, strings.TrimSpace(rest)), true
	}
	return knownDefinedTargets(h, c, spec)
}

// cloneETBTemplateLegal revalidates the recorded ETB-copy template at
// replacement resolution. ETB choices are announced before the spell moves to
// the stack, so the cast-time option list is not sufficient: priority can
// remove the chosen object or change its controller before this replacement
// applies. The same CloneETBSelectorMatches used for the option list
// rechecks both the filter grammar and Mockingbird's captured cast spend.
func cloneETBTemplateLegal(g *state.Game, c *Ctx, cp *CloneParams, pt DerivedPTSource) bool {
	o := g.Obj(c.CloneEnter.Choice)
	// The template is checked in the zone the body chooses from (ChoiceZone$,
	// battlefield when absent): Echoing Deeps copies a land card in a
	// graveyard, which is no longer a legal template once it leaves it.
	if o == nil || o.Zone != cp.ChoiceZoneKind || o.Face() == nil {
		return false
	}
	return CloneETBSelectorMatches(g, cp.Choices, c.CloneEnter.Choice, c.TableSpecContext(c.Controller), pt)
}

// cloneChoiceZone classifies ChoiceZone$, the zone a Choices$ pick draws its
// pool from. An absent value (the historical body) and Battlefield both keep
// the battlefield pool; Graveyard and Exile are the two off-battlefield zones
// the standalone route supports. Any other value fails closed (ok == false),
// so an unimplemented zone can never silently win a battlefield pool. The two
// named zone spellings are matched case-insensitively, the same discipline
// cloneDuration keeps for Duration$.
func cloneChoiceZone(raw string) (state.Zone, bool) {
	switch cloneChoiceZoneCodes.Code(string(strings.ToLower(strings.TrimSpace(raw)))) {
	case cloneChoiceZoneBattlefield:
		return state.ZBattlefield, true
	case cloneChoiceZoneGraveyard:
		return state.ZGraveyard, true
	case cloneChoiceZoneExile:
		return state.ZExile, true
	default:
		return 0, false
	}
}

// cloneChoiceCandidates resolves a Choices$ <filter> pick to every eligible
// object of the named zone in deterministic scan order (alive players in seat
// order, each player's zone in insertion order). The first element is
// exactly the object the pre-ask build's deterministic first-eligible pick
// chose, so a no-host run keeps its byte-identical stand-in; a real host gets
// the whole pool to pose as options. Nil means nothing matched.
//
// The battlefield sweep is byte-for-byte the historical one, so every
// existing Battlefield carrier replays identically. An off-battlefield filter
// is evaluated over a plain card object against the Ctx's own Remembered
// (Kaya Spirits' `Card.TriggeredCards` now binds the trigger's captured
// exiles in real play, where a resolution carries that batch); when the Ctx
// carries no Remembered -- an effects-level harness, or an ask with no
// trigger capture -- it matches nothing here, which the caller records as one
// loud Note and no copy -- the fail-closed landing, never a battlefield
// fall-through.
func cloneChoiceCandidates(h Host, c *Ctx, spec string, zone state.Zone) []state.Target {
	g := h.Game()
	filter := spec
	if !strings.Contains(filter, ".") && !strings.HasPrefix(filter, "Card") {
		// A bare type word is a Card-basis filter ("Creature.Other" is
		// already a basis; "Creature" alone is not).
		filter = "Card." + filter
	}
	sc := c.SpecContext(c.Controller)
	var out []state.Target
	for _, p := range g.AliveFrom(0) {
		for _, id := range g.Zone(zone, p) {
			o := g.Obj(id)
			if o == nil {
				continue
			}
			if MatchesObjectCtx(g, filter, o, sc) {
				out = append(out, state.Target{Obj: id})
			}
		}
	}
	return out
}

// clonePT resolves a compiled SetPower$/SetToughness$ modifier through the
// shared numeric grammar (literal, X, or an SVar name). present reports
// whether the parameter was given at all, so a setter that names only one
// characteristic leaves the other alone (the continuous-effect StaticSet
// contract).
func clonePT(h Host, c *Ctx, p ParamText) (present bool, value int32) {
	if !p.Present {
		return false, 0
	}
	return true, numText(h, c, p, 0)
}

// cloneDuration maps a DB$ Clone Duration$ value onto the continuous-effect
// lifetime fields. untilTurn is left zero for the AddContinuous call to fill
// from the live rotation (the UntilYourNextTurn path). durNote, when
// non-empty, is the one loud Note for a duration this build cannot place.
//
// An UNKNOWN duration is deliberately NOT permanent: it gets the
// source-leaves lifetime (until the become object leaves the battlefield)
// rather than lasting for the rest of the game, so a value this build cannot
// place never silently over-extends a copy. Measured corpus values at
// FORGE_REF (raw `DB$ Clone` lines): UntilEndOfTurn 33, UntilYourNextTurn 5,
// UntilUnattached 5, one each of UntilTargetedUntaps, UntilNextEndStep,
// UntilHostLeavesPlay, UntilFacedown and EOT; 105 lines carry no Duration$
// (a permanent copy).
func cloneDuration(dur string) (permanent, untilEOT bool, untilTurn int32, untilUnattached bool, note string) {
	switch cloneDurationCodes.Code(string(strings.ToLower(strings.TrimSpace(dur)))) {
	case cloneDurationPermanent:
		return true, false, 0, false, ""
	case cloneDurationUntilEndOfCombat:
		// durationTiming's combat scope: dropped by EndOfTurnCleanup on the
		// same turn (the engine's UntilEndOfCombat reclamation).
		return false, false, 0, false, ""
	case cloneDurationUntilEndOfTurn:
		return false, true, 0, false, ""
	case cloneDurationUntilYourNextTurn:
		// AddContinuous computes the real turn boundary from Duration.
		return false, false, 0, false, ""
	case cloneDurationUntilNextEndStep:
		// The engine's until-next-end-step window is this turn's cleanup, the
		// same mapping effects.effectUntilEOT uses for this spelling (the one
		// corpus carrier is niko_light_of_hope).
		return false, true, 0, false, ""
	case cloneDurationUntilUnattached:
		return false, false, 0, true, ""
	case cloneDurationUntilHostLeavesPlay:
		// Exactly the source-leaves lifetime the default arm gives an unknown
		// duration, so no Note is needed (secret_invasion).
		return false, false, 0, false, ""
	case cloneDurationUntilFacedown, cloneDurationUntilEvent:
		// Settled on the actual turn-down or untap event, not at cleanup
		// (rules' expireClonesOnEvent matches UntilFacedown at the become
		// object's TurnFaceDown).
		return false, false, 0, false, ""
	default:
		return false, false, 0, false,
			"Clone Duration$ " + dur + " is not implemented; the copy lasts until the object leaves the battlefield"
	}
}

// splitAmp splits a Forge "&"-compound type list ("Shapeshifter & Rogue").
func splitAmp(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "&")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

type cloneChoiceZoneCode uint16

const (
	cloneChoiceZoneBattlefield cloneChoiceZoneCode = iota + 1
	cloneChoiceZoneGraveyard
	cloneChoiceZoneExile
)

var cloneChoiceZoneCodes = state.NewStrCodes(
	state.StrEntry[cloneChoiceZoneCode]{Key: "", Val: cloneChoiceZoneBattlefield},
	state.StrEntry[cloneChoiceZoneCode]{Key: "battlefield", Val: cloneChoiceZoneBattlefield},
	state.StrEntry[cloneChoiceZoneCode]{Key: "graveyard", Val: cloneChoiceZoneGraveyard},
	state.StrEntry[cloneChoiceZoneCode]{Key: "exile", Val: cloneChoiceZoneExile},
)

type cloneDurationCode uint16

const (
	cloneDurationPermanent cloneDurationCode = iota + 1
	cloneDurationUntilEndOfCombat
	cloneDurationUntilEndOfTurn
	cloneDurationUntilYourNextTurn
	cloneDurationUntilNextEndStep
	cloneDurationUntilUnattached
	cloneDurationUntilHostLeavesPlay
	// cloneDurationUntilFacedown is the UntilFacedown spelling on its own
	// code: the ETB shape gate admits exactly this spelling beside
	// UntilEndOfTurn (Vesuvan Shapeshifter's copy lasts until its granted
	// upkeep trigger turns it face down), while the shared event arm stays
	// out of the gate for every other spelling (UntilTargetedUntaps).
	cloneDurationUntilFacedown
	cloneDurationUntilEvent
)

var cloneDurationCodes = state.NewStrCodes(
	state.StrEntry[cloneDurationCode]{Key: "", Val: cloneDurationPermanent},
	state.StrEntry[cloneDurationCode]{Key: "permanent", Val: cloneDurationPermanent},
	state.StrEntry[cloneDurationCode]{Key: "untilendofcombat", Val: cloneDurationUntilEndOfCombat},
	state.StrEntry[cloneDurationCode]{Key: "untileadofturn", Val: cloneDurationUntilEndOfTurn},
	state.StrEntry[cloneDurationCode]{Key: "untilendofturn", Val: cloneDurationUntilEndOfTurn},
	state.StrEntry[cloneDurationCode]{Key: "eot", Val: cloneDurationUntilEndOfTurn},
	state.StrEntry[cloneDurationCode]{Key: "untilyournextturn", Val: cloneDurationUntilYourNextTurn},
	state.StrEntry[cloneDurationCode]{Key: "untiltheendofyournextturn", Val: cloneDurationUntilYourNextTurn},
	state.StrEntry[cloneDurationCode]{Key: "untilyournextendstep", Val: cloneDurationUntilNextEndStep},
	state.StrEntry[cloneDurationCode]{Key: "untilnextendstep", Val: cloneDurationUntilNextEndStep},
	state.StrEntry[cloneDurationCode]{Key: "untilunattached", Val: cloneDurationUntilUnattached},
	state.StrEntry[cloneDurationCode]{Key: "untilhostleavesplay", Val: cloneDurationUntilHostLeavesPlay},
	state.StrEntry[cloneDurationCode]{Key: "untilfacedown", Val: cloneDurationUntilFacedown},
	state.StrEntry[cloneDurationCode]{Key: "untiltargeteduntaps", Val: cloneDurationUntilEvent},
)

// cloneBasisZone is the ClonePermanent event's From: ZBattlefield when the
// effect copies an LKI Defined$ source (RememberedLKI, Triggered...LKICopy),
// meaning the copiable values it had on the battlefield (CR 707.2); the zero
// zone otherwise, so a card in a graveyard or exile copies its printed face
// (CR 400.7). An ETB copy's source is always a live battlefield object.
func cloneBasisZone(spec string, etb bool) state.Zone {
	if etb || !strings.Contains(spec, "LKI") {
		return 0
	}
	return state.ZBattlefield
}

// cloneGainRoot finds the GainThisAbility$ root: the trigger or ability whose
// chain holds sa, and the ClonePermanent Counter naming the face its one-based
// index is into.
//
// Forge's CloneEffect resolves GainThisAbility$ on sa.getRootAbility(): the
// ROOT of the resolving chain, not the innermost Clone body. A body reached
// through SubAbility$ (Kimahri's RonsoCounter -> RonsoTap -> RonsoClone,
// Volatile Chimera's activated ChooseCard -> DBClone) is a chain; identifying
// only the innermost sa with a printed ability or a trigger's Effect misses
// it. Recover the root by walking each trigger's and ability's own Sub chain
// -- the same pointer-identity contract rules.findTriggerForAbilityFace uses
// -- and index THAT root. When the root is a trigger Forge appends
// root.getTrigger().copy(...); when it is an activated/spell ability,
// root.copy(...). Merged/mutated pile under-card triggers and
// has-all-abilities-of granted wrappers are not reached; they stay on the
// AppendNothing path.
//
// CR 707.9b with 113.7a: the resolving ability exists independently of its
// source, so when the become object's face changed while it waited (it
// became a copy of something else in response) the root is looked up on the
// face it was activated from: the locked copy layers, newest first, then the
// printed face. The fold reads the same face through the Counter.
func cloneGainRoot(original *state.Object, sa *cards.SA) (abilityIdx, triggerIdx int32, counter string) {
	if original == nil {
		return -1, -1, "gain-this-ability"
	}
	if a, t, ok := cloneGainRootOn(original.Face(), sa); ok {
		if t > 0 {
			return a, t, "gain-this-trigger"
		}
		return a, t, "gain-this-ability"
	}
	for i := len(original.CloneLayers) - 1; i >= 0; i-- {
		l := original.CloneLayers[i]
		if a, t, ok := cloneGainRootOn(l.Face, sa); ok {
			return a, t, events.GainThisFromLayer(t > 0, l.Seq)
		}
	}
	if original.Card != nil && int(original.FaceIdx) < len(original.Card.Faces) {
		if a, t, ok := cloneGainRootOn(original.Card.Faces[original.FaceIdx], sa); ok {
			return a, t, events.GainThisFromPrinted(t > 0)
		}
	}
	return -1, -1, "gain-this-ability"
}

// cloneGainRootOn is cloneGainRoot's scan of one face: triggers first, then
// abilities, each a one-based index (-1 when absent).
func cloneGainRootOn(f *cards.Face, sa *cards.SA) (abilityIdx, triggerIdx int32, ok bool) {
	if f == nil {
		return -1, -1, false
	}
	for i := range f.Triggers {
		if t := f.Triggers[i].Effect; t != nil && cloneChainContains(t, sa) {
			return -1, int32(i + 1), true
		}
	}
	for i, ability := range f.Abilities {
		if cloneChainContains(ability, sa) {
			return int32(i + 1), -1, true
		}
	}
	return -1, -1, false
}

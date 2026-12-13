package rules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/rules/pay"
	"github.com/adams-shaun/gorge/engine/state"
)

// Cumulative upkeep is expanded by cards into an ordinary beginning-of-upkeep
// Phase trigger. Consequently it is ordered and placed with every other upkeep
// trigger and can be responded to or countered before it resolves (CR 702.46a).
// This file owns that trigger's resolution-time age counter and payment window.
// triggeredEffectCost is the narrower sibling window for Mana Vault's Cost$-
// bearing triggered Untap effect. Successive merges kept renumbering these
// two above main's growing chooseFor enum (chooseManaExile, then
// chooseOpening/chooseSuspendCast, now chooseStation/chooseUnlock): chooseFor
// values are transient engine RAM — Clone copies the struct, no event or wire
// field ever carries one — so the two windows move above the current highest.
const (
	chooseCumulative         chooseFor = chooseUnlock + 1
	chooseTriggeredCost      chooseFor = chooseUnlock + 2
	chooseTriggeredMandatory chooseFor = chooseExert + 1
)

type cumulativeAction struct {
	kind string
	n    int32
	spec string
}

type cumulativeUpkeep struct {
	stackObj   state.ObjID
	source     state.ObjID
	player     state.PlayerID
	amount     Cost
	action     *cumulativeAction
	costLabel  string
	windowDone bool
	// res is the pay-first funding state (respay.go): the pay/sacrifice
	// election comes before any mana window.
	res resPay

	// pips carries the flexible-pip payment announcement (CR 601.2b/107.4e-f)
	// for this window, exactly as triggeredEffectCost.pips does:
	// pipAnnounceAsk asks each of the cost's announcement pips, fold folds the
	// elected faces into the cost the pay gate prices and the pay arm charges,
	// and the answer arm advances through the shared accumulator. A value
	// struct, so a clone carries it.
	pips pipAnnounce

	// actionRemaining counts repeated action payments still to make. Most
	// action costs ask once per age counter; object sacrifices/discards ask
	// for the full scaled set at once, while PutCardToLibFromSameGrave uses
	// actionOwner between its graveyard and card-selection asks.
	actionRemaining int32
	actionOwner     state.PlayerID
}

type triggeredEffectCost struct {
	resume     *resumePoint
	source     state.ObjID
	player     state.PlayerID
	amount     Cost
	costLabel  string
	windowDone bool
	// tapIdx is the next unsettled dynamic tapXType part (engine/rules/mana.go's
	// dynTapCost heads) of amount: the tap election is this window's payment
	// for those parts, and the index keeps a multi-part cost asking in order.
	tapIdx int
	// mandatory marks a `Cost$ Mandatory <...>` body (TrigsMand1): a
	// mandatory cost has no "may" and therefore no pay/decline election, so
	// this window walks its choice-bearing non-mana components (Sac, Exile),
	// poses a real pick where one exists and a no-ask settle where it does
	// not, emits the settled events, and only then runs the parked body. A
	// component that cannot be paid skips the body (Forge: the payment gates
	// the effect). Only the Sac/Exile shapes enter this path
	// (mandatorySettleShape); everything else keeps the free-executor
	// carve-out in triggerBodyNeedsCostWindow.
	mandatory bool
	// trig is the trigger context of the ability the window parks:
	// a cost spec naming a trigger referent -- Forge's bare
	// Card.TriggeredNewCard in the `Cost$ ExileAnyGrave<1/Card.
	// TriggeredNewCard>` "you may exile it" family -- resolves against THIS
	// context when the window's candidate walk evaluates the part's spec, so
	// the cost exiles exactly the card the triggering event captured. Zero
	// (every non-trigger use, a hand-built push) leaves the filter's
	// fail-closed default: a referent-bearing spec matches nothing and the
	// cost is unpayable. A value struct, so the window clone carries it.
	trig effects.TriggerContext
	// costRemembered is the Remembered set this window's SVar and count
	// evaluation must see WHILE THE COST IS PAID: the parked ability's own
	// fire-time trigger capture, resolved through resolvingRemembered exactly
	// as the resumed body will bind it. The TriggeredCard$ referent resolves
	// through Ctx.Remembered (refTargets' refTargetsTriggeredCard arm), not
	// Ctx.TriggerCard, so an SVar read while the cost is paid -- Uncover the
	// Moon-Letters' X:TriggeredCard$CastTotalManaSpent through Cost$
	// Draw<X/You> -- otherwise saw an empty set and counted zero. Bound once,
	// at the window's creation, so the draw-count path and the fixed-X path
	// share one encoding of which capture a triggered cost binds; the parked
	// capture is stable for the window's life (runners only append to a
	// body's Remembered during resolution, after the cost settles).
	costRemembered []state.Target
	// part is the cursor into the flat choice-bearing component list
	// (triggeredMandatoryParts: Sac then Exile then Discard) a settle walks.
	part int
	// sacs, exiles and discards accumulate the settled picks (the same
	// reservation list the unless-pay and cast flows keep) so one object
	// cannot pay two parts and the settle can emit the exact events the
	// picks name.
	sacs      []state.ObjID
	exiles    []state.ObjID
	discards  []state.ObjID
	blights   []state.ObjID
	blightIdx int
	// moveGraves accumulates the settled ExiledMoveToGrave picks (the same
	// reservation list the other components keep) so the settle can emit the
	// owner's-graveyard moves the picks name.
	moveGraves []state.ObjID
	// returns accumulates the settled Return picks for the settle to move to
	// their owners' hands.
	returns []state.ObjID
	// evidence accumulates the cards exiled as this cost's CollectEvidence
	// payment (CR 701.30b), and evidenceSettled marks the evidence stage
	// complete. The settle emits events.EvidenceCost for each pick (the
	// canonical collect-evidence marker the T:Mode$ CollectEvidence trigger
	// and the ConditionDefined$ Collected group read), so the trigger costs
	// that carry CollectEvidence<N> genuinely exile and are never settled
	// for free. A dynamic (Dyn) amount is unresolvable here and declines.
	evidence        []state.ObjID
	evidenceSettled bool
	// pips carries this window's flexible-pip payment announcement (CR
	// 601.2b/107.4e-f) -- Alesha's `Cost$ WB WB` and the other
	// announcement-pip trigger costs. pipAnnounceAsk walks the cost's
	// combined announcement-pip list (Cost.annPipCount, the same order and
	// alternatives the cast flow's manaAsk offers, via the one shared
	// Cost.announcePip) one decision at a time; announcedCost folds the
	// elected faces back into the cost the gates price and the pay arm
	// charges. It is a value struct, so the window clone carries it.
	pips pipAnnounce
	// xPaid is the X this window's cost carried after the X fold: the
	// payer's announced value (the choose-X ask) or the face SVar:X's fixed
	// resolved value. It rides the resume point (rp.winPaidX) into the body
	// at the pay arm, so the body's Count$xPaid / NumCards$ X / TokenPower$ X
	// reads THIS payment, never the source permanent's cast-time X (which is
	// all o.X and triggerPaidX can supply for an attack, ETB or end-step
	// trigger). Zero when the cost carries no unfolded X.
	xPaid int32
	// xDone guards the X arm's once-ness: triggeredCostPaymentAsk re-enters
	// after every mana-ability window (the "done" continuation), and the
	// choose-X ask must be posed exactly once -- after its answer (or the
	// fixed fold) the cost carries no unfolded X any more, so the
	// costCarriesUnfoldedX guard alone would suffice for the re-entries;
	// the flag also keeps a payer-chooses ask from re-posing if a future
	// call path re-enters while the announcement is still unanswered.
	xDone bool
	// numTimes is the Announce$ NumTimes repeat-payment announcement (Tranquil
	// Frillback's {G} cost repeated an announced number of times, at most 3):
	// unit is the single-repetition mana text, max the AnnounceMax$ cap (0 =
	// none), done marks the answered ask. The announced count folds the cost
	// to the unit repeated that many times and rides xPaid into the body,
	// where the NumTimes SVar reads it (resolution.go).
	numTimes triggerNumTimes
	// counterPicks is the kind of each counter unit an "Any" SubCounter part
	// removes (RemoveAnyCounter<N/Any/CARDNAME>), recorded in cost order by
	// subCounterKindAsk and settled by subCounterSettle.
	counterPicks []string
	// counterObjs is the permanent each unit of a filtered fixed-kind part
	// (RemoveAnyCounter<3/QUEST/Permanent>) comes off, one entry per counter,
	// recorded by subCounterAmongAsk and settled by subCounterSettle.
	counterObjs []state.ObjID
	// forageDone marks the Forage election (trigger_cost_forage.go) already
	// posed or deterministically recorded, and forageFood is the elected
	// Food (zero = the exile-three arm). Recorded by forageElectionAsk and
	// settled by forageSettle.
	forageDone bool
	forageFood state.ObjID
	// beholds accumulates the settled Behold picks and beholdIdx is the next
	// unsettled Behold part (trigger_cost_behold.go): recorded by beholdAsk /
	// beholdAnswer, announced by beholdSettle.
	beholds   []state.ObjID
	beholdIdx int
	// res is the pay-first funding state (respay.go): the pay/decline
	// election is posed before any mana window, and a pay the pool does not
	// cover is funded afterwards, by the planner or the manual window.
	res resPay
}

// xFoldBoundCap is the defensive ceiling on an announced trigger-cost X when
// the potential pool is unbounded (an indeterminate source priced
// potentialUnbounded saturates Mana.Total): every value up to the cap is
// genuinely payable there, and no corpus X-fold carrier approaches it. The
// same hard-cap shape the multikickAsk/replicateAsk loops use.
const xFoldBoundCap int32 = 64

// costCarriesUnfoldedX reports whether the cost carries an X the payment
// cannot charge until it is folded: a printed {X} pip (Cost.X, Elenda and
// Azor's "Cost$ X W U B"), an announced PayLife<X> part (LifeX Spec X,
// Vizkopa Confessor's "pay any amount of life"), or a CollectEvidence<X> part
// whose amount names the announced X (Incinerator of the Guilty), or an
// announced Sac<X/Spec> part (Sephiroth, One-Winged Angel's "sacrifice any
// number of other creatures"; the fold makes it a literal Sac<X/Spec> the
// component settle pays). The other announced parts (SubCounter<X/Kind>) are
// NOT this shape: the trigger window has no settle for them, and they keep the
// decline-only hard-decline convention (the non-mana-settle follow-up family).
func costCarriesUnfoldedX(c Cost) bool {
	if c.X > 0 {
		return true
	}
	for _, part := range c.LifeX {
		if part.Spec == "X" {
			return true
		}
	}
	for _, part := range c.Energy {
		if part.Spec == "X" {
			return true
		}
	}
	return costCarriesEvidenceX(c) || costCarriesSacX(c)
}

// costCarriesSacX reports whether a Sac part is an announced Sac<X/Spec>.
func costCarriesSacX(c Cost) bool {
	for _, part := range c.Sac {
		if part.Announced {
			return true
		}
	}
	return false
}

// foldCostX folds a chosen X into the cost, once per unfolded shape: the
// printed {X} pips become that much generic mana (Cost.WithX), each announced
// PayLife<X> part becomes that much fixed life, a CollectEvidence<X> part
// becomes a literal threshold, and an announced Sac<X/Spec> part becomes a
// literal sacrifice count, so the folded cost's mana half is Priceable and the
// evidence / sacrifice stage can resolve it.
func foldCostX(c Cost, x int32) Cost {
	out := c.WithX(x)
	if len(out.LifeX) > 0 {
		for _, part := range out.LifeX {
			if part.Spec == "X" {
				out.Life = addClampedGeneric(out.Life, int64(x))
			}
		}
		out.LifeX = nil
	}
	if costCarriesEvidenceX(out) {
		// A collect-evidence X becomes a literal threshold, on a copied slice
		// (the parsed cost is shared).
		ev := append([]CostPart(nil), out.Evidence...)
		for i := range ev {
			if ev[i].Dyn == "X" {
				ev[i].N = x
				ev[i].Dyn = ""
			}
		}
		out.Evidence = ev
	}
	if costCarriesSacX(out) {
		// An announced sacrifice becomes a literal Sac<X/Spec>, on a copied
		// slice (the parsed cost is shared).
		sac := append([]CostPart(nil), out.Sac...)
		for i := range sac {
			if sac[i].Announced {
				sac[i].N = x
				sac[i].Announced = false
			}
		}
		out.Sac = sac
	}
	return out
}

// sacCandidateSource is the one query triggeredCostSacXBound needs: the
// engine's per-part candidate walk (triggeredMandatoryCandidatesWith), named
// through a narrow interface so the bound stays a free function rather than a
// new Engine method (the repo's home table).
type sacCandidateSource interface {
	triggeredMandatoryCandidatesWith(tc *triggeredEffectCost, idx int, part CostPart, extra map[state.ObjID]bool) []state.ObjID
}

// triggeredCostSacXBound is the most permanents the window's announced
// sacrifices can name together: each announced part pays X, so the smallest
// per-part candidate count bounds X (capped at xFoldBoundCap). The per-x
// triggeredCostComponentsPayable probe still reserves candidates across the
// parts, so the minimum is enough even when their pools overlap.
func triggeredCostSacXBound(c sacCandidateSource, tc *triggeredEffectCost) int32 {
	n := int32(-1)
	for i, part := range tc.amount.Sac {
		if !part.Announced {
			continue
		}
		if got := int32(len(c.triggeredMandatoryCandidatesWith(tc, i, part, nil))); n < 0 || got < n {
			n = got
		}
	}
	if n < 0 {
		return 0
	}
	return min(n, xFoldBoundCap)
}

// costCarriesEvidenceX reports whether an Evidence part names the announced X
// (Incinerator of the Guilty's CollectEvidence<X>).
func costCarriesEvidenceX(c Cost) bool {
	for _, part := range c.Evidence {
		if part.Dyn == "X" {
			return true
		}
	}
	return false
}

// scaleCost repeats every mana/life payment component once per age counter.
func scaleCost(c Cost, n int32) Cost {
	if n <= 1 {
		return c
	}
	out := Cost{}
	for i := range c.Colored {
		out.Colored[i] = c.Colored[i] * n
	}
	out.Generic, out.Life = c.Generic*n, c.Life*n
	// CR 702.24a / CR 107.4h: the upkeep cost is paid once per age counter, so a
	// {S} pip must count once per counter too. Snow is a first-class cost
	// component (engine/rules/mana.go's ParseCost), not a generic substitute, so it is
	// scaled like the mana it is -- without this a snow cumulative upkeep's
	// requirement vanished at the second age counter and the permanent could be
	// kept for free.
	out.Snow = c.Snow * n
	for i := int32(0); i < n; i++ {
		out.Hybrid = append(out.Hybrid, c.Hybrid...)
		out.Twobrid = append(out.Twobrid, c.Twobrid...)
		out.Phyrexian = append(out.Phyrexian, c.Phyrexian...)
	}
	out.Tap, out.X = c.Tap, c.X
	return out
}

// parseCumulativeAction recognizes the complete non-mana/action vocabulary in
// the pinned corpus. These are actions performed once per age counter, not
// malformed mana symbols; keeping the parser local prevents ordinary Cost$
// callers from acquiring cumulative-upkeep-only semantics.
func parseCumulativeAction(label string) (*cumulativeAction, bool) {
	label = strings.TrimSpace(label)
	open := strings.IndexByte(label, '<')
	if open <= 0 || !strings.HasSuffix(label, ">") {
		return nil, false
	}
	kind := label[:open]
	fields := strings.Split(label[open+1:len(label)-1], "/")
	if len(fields) == 0 {
		return nil, false
	}
	n64, err := strconv.ParseInt(fields[0], 10, 32)
	if err != nil || n64 <= 0 {
		return nil, false
	}
	a := &cumulativeAction{kind: kind, n: int32(n64)}
	switch parseCumulativeActionCodes.Code(string(kind)) {
	case parseCumulativeActionSacOrDiscard:
		if len(fields) < 2 {
			return nil, false
		}
		a.spec = fields[1]
	case parseCumulativeActionAddCounter:
		if len(fields) < 2 {
			return nil, false
		}
		a.spec = fields[1]
		if len(fields) >= 3 {
			a.spec += "/" + fields[2]
		}
	case parseCumulativeActionAddMana:
		if len(fields) < 2 || len(fields[1]) != 1 || !strings.ContainsRune("WUBRGC", rune(fields[1][0])) {
			return nil, false
		}
		a.spec = fields[1]
	case parseCumulativeActionDraw:
		if len(fields) < 2 || fields[1] != "You" {
			return nil, false
		}
	case parseCumulativeActionExileFromTop:
		if len(fields) < 2 || fields[1] != "Card" {
			return nil, false
		}
	case parseCumulativeActionFlipCoin:
	case parseCumulativeActionGainControl:
		if len(fields) < 2 {
			return nil, false
		}
		a.spec = fields[1]
	case parseCumulativeActionGainLife:
		if len(fields) < 2 || fields[1] != "Player.Opponent" {
			return nil, false
		}
	case parseCumulativeActionPutCardToLibFromSameGrave:
		if len(fields) < 3 || fields[2] != "Card" {
			return nil, false
		}
		a.spec = fields[2]
	default:
		return nil, false
	}
	return a, true
}

// startCumulativeUpkeep starts resolution of the already-stacked keyword
// trigger. No age counter exists before this point: responses and another
// simultaneous upkeep trigger therefore observe the pre-resolution value.
func (e *Engine) startCumulativeUpkeep(stackObj, source state.ObjID, sa *cards.SA) {
	o := e.G.Obj(source)
	stack := e.G.Obj(stackObj)
	// A source that left and returned since the trigger went on the stack is
	// a new object (CR 400.7): no age counter, no payment, no sacrifice.
	if !pay.ExistsOnBattlefield(o) || stack == nil || effects.SourceIsNewObject(e.G, stack) {
		e.finishResumption(stackObj)
		return
	}
	e.emit(events.Event{Kind: events.CounterChange, Obj: source, Counter: "AGE", Amount: 1})
	label := sa.ParamStr(cards.PKCost)
	parsed := e.parseCost(label)
	action, actionOK := parseCumulativeAction(label)
	// The triggered ability's controller was captured when it was placed on
	// the stack. A response may change control of the cumulative permanent,
	// but it must not transfer the already-triggered payment decision.
	cu := &cumulativeUpkeep{stackObj: stackObj, source: source, player: stack.Controller,
		amount: scaleCost(parsed, o.Counter("AGE")), costLabel: cumulativeCostLabel(label, action, parsed),
		actionRemaining: o.Counter("AGE")}
	if actionOK {
		cu.action = action
		cu.amount = Cost{}
	}
	e.cumulative = cu
	e.cumulativePaymentAsk()
}

// triggerBodyNeedsCostWindow reports whether a trigger effect (or an accepted
// optional trigger's body) found through findTriggerForAbility must enter the
// triggered-cost pay/decline window (startTriggeredEffectCost) BEFORE its
// body runs, rather than executing for free. Forge's `Cost$ <cost>` on a
// trigger body is the "you may pay <cost>. If you do, ..." idiom, so ANY
// non-Mandatory Cost$ arms the window -- not just the Untap / ImmediateTrigger /
// Draw / dyn-tap shapes the original allowlist served. The window itself keeps
// the split: a Priceable cost (plain mana, fixed PayLife<N>) offers a real
// "pay"; a cost whose choice-bearing components are exactly Sac/Exile/Discard
// parts and whose draws and mana half resolve offers a real pay and settles
// the components for real (triggeredCostComponentsPayable);
// everything else lands decline-only (the ParseUnlessCost hard-decline
// convention -- never a free execution, never a zero-amount payment).
//
// Carve-outs, each deliberate:
//   - API Mana: mana abilities have their own activation path.
//   - API CopySpellAbility: its window arming needs the trigger context's
//     event role (TriggerAbility/TriggerCard -- a context-less synthetic push
//     keeps the free-executor semantics), so the call sites arm it separately.
//   - a `Mandatory` cost prefix: the mandatory family (Cost$ Mandatory
//     Sac<1/CARDNAME>, PayLife<X>, Exile<...>) is NOT the pay idiom -- its
//     payment is a real non-mana settle rules does not yet run -- and the
//     window could only offer decline-only, which for a mandatory payment
//     would be the WORSE regression (the body would never run AND the payment
//     would never happen). Those bodies keep the established free-executor
//     semantics, EXCEPT the shapes the existing gate
//     already served: the Untap/ImmediateTrigger APIs and the dynamic
//     tapXType election (yotia_declares_war's "Mandatory tapXType<X/Artifact>")
//     -- the tap election is the payment there, so the window stays right.
func (e *Engine) triggerBodyNeedsCostWindow(sa *cards.SA) bool {
	if sa == nil || sa.ParamStr(cards.PKCost) == "" || sa.API == "Mana" || sa.API == "CopySpellAbility" {
		return false
	}
	if !strings.HasPrefix(sa.ParamStr(cards.PKCost), "Mandatory") {
		return true
	}
	if sa.API == "Untap" || sa.API == "ImmediateTrigger" {
		return true
	}
	c := e.abilityCompiledCost(sa).Cost
	// The dynamic tapXType heads (engine/rules/mana.go's dynTapCost): the tap
	// election is the payment, the empty election the decline.
	if costCarriesDynTap(c) {
		return true
	}
	// The `Mandatory Sac<...>` / `Mandatory Exile<...>` shapes are
	// now settled for real by the mandatory path in this window (a pick where
	// a choice exists, the exact Sacrifice/Exile event otherwise), so they
	// enter it. Any other mandatory component keeps the free-executor
	// carve-out: a Mandatory PayLife<X>/PayEnergy/replacement body has no
	// settle here (see the AGENTS.md approximation row), and arming it would
	// only land it decline-only -- the WORSE regression.
	return mandatorySettleShape(c)
}

// mandatorySettleShape reports whether a parsed `Mandatory` cost is one the
// mandatory window can fully settle: its non-mana components are exactly the
// choice-bearing Sac/Exile/MoveToGrave parts (settled with a real pick where
// a choice exists) and everything else it carries is chargeable by
// payManaConv (plain mana / fixed PayLife<N>). Any other component --
// PayEnergy, PayLife<X>, Discard, Reveal, Behold, SubCounter, a dynamic tap,
// ... -- returns false so the body keeps today's free execution rather than
// a decline-only ask.
func mandatorySettleShape(c Cost) bool {
	if len(c.Sac) == 0 && len(c.Exile) == 0 && len(c.MoveToGrave) == 0 && len(c.Evidence) == 0 {
		return false
	}
	stripped := c
	stripped.Sac = nil
	stripped.Exile = nil
	stripped.MoveToGrave = nil
	stripped.Evidence = nil
	return stripped.Priceable()
}

// cumulativeCostLabel renders the player-facing phrase for a cumulative
// upkeep's Cost$ value. A mana cost goes through the shared costPhrase; a
// non-mana ACTION (Forge's keyword-action vocabulary parseCost does not
// model -- AddMana, GainLife, FlipCoin, ...) has its own bounded prose
// renderer so the label never falls back to the raw token or to the
// one-generic parseCost degradation.
func cumulativeCostLabel(raw string, action *cumulativeAction, c Cost) string {
	if action != nil {
		return cumulativeActionPhrase(action)
	}
	return costPhrase(c)
}

// cumulativeActionPhrase renders one cumulative-upkeep action as prose. The
// kinds are the closed set parseCumulativeAction accepts.
func cumulativeActionPhrase(a *cumulativeAction) string {
	n := strconv.FormatInt(int64(a.n), 10)
	plural := ""
	if a.n != 1 {
		plural = "s"
	}
	switch cumulativeActionPhraseCodes.Code(string(a.kind)) {
	case cumulativeActionPhraseSac:
		return "sacrifice " + n + " " + specNoun(a.spec, "permanent")
	case cumulativeActionPhraseDiscard:
		return "discard " + n + " card" + plural
	case cumulativeActionPhraseAddCounter:
		kind, _, _ := strings.Cut(a.spec, "/")
		return "put " + n + " " + strings.ToUpper(kind) + " counter" + plural + " on this permanent"
	case cumulativeActionPhraseAddMana:
		return "add " + a.spec
	case cumulativeActionPhraseDraw:
		return "draw " + n + " card" + plural
	case cumulativeActionPhraseExileFromTop:
		return "exile the top " + n + " card" + plural + " of your library"
	case cumulativeActionPhraseFlipCoin:
		return "flip a coin"
	case cumulativeActionPhraseGainControl:
		return "gain control of " + specNoun(a.spec, "permanent")
	case cumulativeActionPhraseGainLife:
		return "an opponent gains " + n + " life"
	case cumulativeActionPhrasePutCardToLibFromSameGrave:
		return "put " + n + " card" + plural + " from your graveyard into your library"
	}
	return ""
}

// startTriggeredEffectCost parks Mana Vault's triggered Untap before it runs
// and opens the same mana-ability-only payment window used by mana cumulative
// upkeep. Callers gate this helper on triggerBodyNeedsCostWindow.
func (e *Engine) startTriggeredEffectCost(rp *resumePoint, source state.ObjID) {
	o := e.G.Obj(rp.obj)
	if o == nil || o.Zone != state.ZStack || rp.sa == nil {
		return
	}
	label := rp.sa.ParamStr(cards.PKCost)
	// AbilityCompiledCost is parseCost plus the ability's own XColor$: the
	// announced X of a trigger's Cost$ X must be paid with that colour
	// (Leyline Tyrant's "any amount of {R}", CR 107.3, 601.2b). parseCost
	// alone leaves the cost generic, so the X fold and every price/charge
	// read would spend any colour.
	amount := pay.AbilityCompiledCost(asPayer(e), rp.sa).Cost
	// A granted trigger's OriginalHost cost part names the granting static's
	// host (Sunfire Torch's "you may sacrifice [the Equipment]"), not the
	// recipient the window's source is (CR 603.5, 701.21a).
	bindGrantedCostReferents(&amount, o.GrantedBy)
	// Bind the trigger capture the window's SVar and count reads will see,
	// once, at creation -- the only encoding of which capture a triggered
	// cost binds: the parked ability's TriggeredCard capture, else the parked
	// object's own resolution Remembered.
	var remembered []state.Target
	if captured := e.triggerContexts[rp.obj]; captured.TriggerCard != 0 {
		remembered = []state.Target{{Obj: captured.TriggerCard}}
	} else {
		remembered = e.resolvingRemembered(o)
	}
	var nt triggerNumTimes
	if amount.NumTimes {
		nt = triggerNumTimes{active: true, unit: amount}
		amount = Cost{}
	}
	// A mandatory dynamic tap (Yotia Declares War's `Mandatory
	// tapXType<X/Artifact>`, "tap any number of untapped artifacts") is still
	// the player's election of which to tap (CR 603.12): it takes the window's
	// tap election, whose empty answer taps nothing and does nothing, rather
	// than the mandatory walk, which has no tap part and settled it unasked.
	e.triggerCost = &triggeredEffectCost{resume: rp, source: source,
		player: o.Controller, amount: amount, costLabel: costPhrase(amount),
		mandatory: strings.HasPrefix(label, "Mandatory") && !costCarriesDynTap(amount), trig: e.triggerContexts[rp.obj],
		costRemembered: remembered, numTimes: nt}
	if e.triggerCost.mandatory {
		e.advanceTriggeredMandatory(e.triggerCost)
		return
	}
	e.triggeredCostPaymentAsk()
}

// paymentWindowAsk is the continuation mana activation calls after it adds
// mana. Only one resolution-time payment can be live on the single stack.
func (e *Engine) paymentWindowAsk() {
	if e.triggerCost != nil {
		e.triggeredCostPaymentAsk()
		return
	}
	if e.echo != nil {
		// kw:Echo's mana window re-opens after each activated source (the
		// same continuation every other window uses).
		e.echoElectionAsk()
		return
	}
	e.cumulativePaymentAsk()
}

func (e *Engine) paymentManaAsk(player state.PlayerID, source state.ObjID, amount Cost, windowDone bool, prompt string, flow chooseFor) bool {
	return e.paymentManaAskClass(player, source, amount, windowDone, prompt, flow, paymentOther)
}

func (e *Engine) paymentManaAskClass(player state.PlayerID, source state.ObjID, amount Cost, windowDone bool, prompt string, flow chooseFor, class paymentClass) bool {
	rider := asEval(e).MayPlayRider(player, source)
	// A pool that already pays the announced amount needs no window. The
	// check deliberately suspends the payer's PayLifeInsteadOf:B grant
	// (costPayableClassLife's lifeGrant false, the same suspension the CR
	// 601.2g cast window makes in manaWindowAsk): a {B} pip K'rrik could
	// settle with 2 life is NOT "already paid" by the pool, so the window
	// must open and let the payer choose an untapped source over the life.
	// The subsequent payment keeps the grant: answering "done" still spends
	// the life through the ordinary payment, and the offer gate that follows
	// (cumulativePaymentAsk / echoElectionAsk) still prices the grant so a
	// cost only life can pay stays offered and charged as such.
	if windowDone || !amount.Priceable() || pay.CostPayableClassLife(asPayer(e), player, paymentDescriptor{ID: source, Class: class, Cost: &amount}, rider, amount, false) {
		return false
	}
	var sources []state.ObjID
	desc := paymentDescriptor{ID: source, Class: class, Cost: &amount}
	for _, id := range e.G.Zone(state.ZBattlefield, player) {
		// A source that would add no mana cannot help pay
		// (windowSourceYields), nor one whose every ability's mana this
		// payment may not spend (CR 106.6: Isolinear Processor's artifact-only
		// mana for an Aura's trigger cost): with no source left the window
		// does not open and the payer goes straight to the pay/decline ask.
		if e.untappedManaSourceFor(player, id, desc) && e.windowSourceYields(player, id) && !windowOnlyStallingConverters(e, e.availableManaAbilities(player, id), player, id, amount, func() state.Mana { return pay.AvailableFor(asPayer(e), player, desc).Pool }) {
			sources = append(sources, id)
		}
	}
	if len(sources) == 0 {
		return false
	}
	d := &decision.Decision{Player: player, Kind: decision.KChoose, Min: 1, Max: 1, Prompt: prompt, Source: source}
	for _, id := range sources {
		// The beyond-tap cost marker every "activate" offer carries
		// (legal.go, cast.go, ward.go), so an answerer can tell a
		// non-tapping pool converter from a tap source.
		d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "activate", Obj: id,
			Label: "Tap " + e.G.Obj(id).Face().Name + " for mana",
			Cost:  e.manaActivationCostMarker(e.availableManaAbilities(player, id))})
	}
	d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "done", Label: "Done"})
	windowAsk(e, d, flow)
	return true
}

func (e *Engine) cumulativePaymentAsk() {
	cu := e.cumulative
	if cu == nil {
		return
	}
	o := e.G.Obj(cu.source)
	if !pay.ExistsOnBattlefield(o) {
		e.finishCumulative()
		return
	}
	announced := cu.pips.fold(cu.amount)
	if cu.action == nil && e.pipAnnounceAsk(cu.player, cu.source, cu.amount, &cu.pips,
		cu.costLabel, chooseCumulative) {
		return
	}
	if cu.action == nil && cu.res.chosen {
		// The payer already elected to pay (respay.go): fund what the pool
		// lacks, then charge.
		if e.resPayFund(&cu.res, cu.player, cu.source, announced, cu.windowDone,
			"Activate mana abilities to pay cumulative upkeep", chooseCumulative, paymentCumulativeUpkeep) {
			return
		}
		e.cumulativeAnswer([]decision.Option{{Kind: "cumulative_pay", Obj: cu.source}})
		return
	}
	age := strconv.FormatInt(int64(o.Counter("AGE")), 10)
	var opts []decision.Option
	payLabel := capitaliseFirst(cu.costLabel) + " per age (" + age + " age counter(s))"
	payable := cu.action != nil && e.cumulativeActionPayable(cu)
	if cu.action == nil {
		payable = announced.Priceable() && pay.CostPayableClass(asPayer(e), cu.player, paymentDescriptor{ID: cu.source, Class: paymentCumulativeUpkeep, Cost: &announced}, asEval(e).MayPlayRider(cu.player, cu.source), announced)
	}
	var manual []decision.Option
	if cu.action == nil && e.resPayNeedsMana(cu.player, cu.source, announced, paymentCumulativeUpkeep) {
		// Pay first: an untapped source can fund what the pool lacks.
		routes := e.resPayOptions(cu.player, cu.source, announced, paymentCumulativeUpkeep, "cumulative_pay", "cumulative_pay_manual", payLabel)
		opts, manual = []decision.Option{routes[0]}, routes[1:]
	} else if payable {
		opts = append(opts, decision.Option{Kind: "cumulative_pay", Obj: cu.source, Label: payLabel})
	}
	opts = append(opts, decision.Option{Kind: "cumulative_sac", Obj: cu.source,
		Label: "Sacrifice " + o.Face().Name})
	opts = append(opts, manual...)
	for i := range opts {
		opts[i].Index = i
	}
	windowAsk(e, &decision.Decision{Player: cu.player, Kind: decision.KChoose, Min: 1, Max: 1,
		Prompt: o.Face().Name + " — cumulative upkeep: pay or sacrifice", Source: cu.source, Options: opts}, chooseCumulative)
}

// cumulativeSacObjects is the Sac arm's candidate walk, shared by every
// cumulative-upkeep-style Sac payment: the upkeep action's payable check and
// its choice ask, and echo's pay-gate and pick ask over the same shim. The
// payment is demanded by a triggered ability (the upkeep or echo trigger,
// CR 702.25a / CR 702.35), so the CantSacrifice cost gate runs with
// costCauseTriggered: an Effect-registered CantSacrifice or a bare
// `ForCost$ True` face static blocks the permanent, a `ValidCause$
// Spell,Activated` carrier (Angel of Jubilation) scopes past it, and a
// `ValidCause$ Triggered` one admits the block.
func (e *Engine) cumulativeSacObjects(cu *cumulativeUpkeep) []state.ObjID {
	var out []state.ObjID
	for _, id := range e.cumulativeObjects(cu, state.ZBattlefield, cu.action.spec) {
		if !e.sacrificeBlockedForCost(id, pay.CostCauseTriggered) {
			out = append(out, id)
		}
	}
	return out
}

func (e *Engine) cumulativeObjects(cu *cumulativeUpkeep, zone state.Zone, spec string) []state.ObjID {
	var out []state.ObjID
	players := []state.PlayerID{cu.player}
	if zone == state.ZBattlefield && (strings.Contains(spec, "OppCtrl") || strings.Contains(spec, "YouDontCtrl")) {
		players = e.G.AliveFrom(0)
	}
	if zone == state.ZGraveyard {
		players = e.G.AliveFrom(0)
	}
	for _, p := range players {
		for _, id := range e.G.Zone(zone, p) {
			if e.matchesSpecFrom(spec, id, cu.player, cu.source) {
				out = append(out, id)
			}
		}
	}
	return out
}

func (e *Engine) cumulativeActionPayable(cu *cumulativeUpkeep) bool {
	a := cu.action
	if a == nil || cu.actionRemaining <= 0 {
		return false
	}
	total := int(a.n * cu.actionRemaining)
	switch cumulativeActionPayableCodes.Code(string(a.kind)) {
	case cumulativeActionPayableSac:
		return len(e.cumulativeSacObjects(cu)) >= total
	case cumulativeActionPayableDiscard:
		return len(e.cumulativeObjects(cu, state.ZHand, a.spec)) >= total
	case cumulativeActionPayableFromLibrary:
		return len(e.G.Zone(state.ZLibrary, cu.player)) >= total
	case cumulativeActionPayableAlways:
		return true
	case cumulativeActionPayableAddCounter:
		if !strings.Contains(a.spec, "/") {
			return e.G.Obj(cu.source) != nil
		}
		_, targetSpec, _ := strings.Cut(a.spec, "/")
		return len(e.cumulativeObjects(cu, state.ZBattlefield, targetSpec)) > 0
	case cumulativeActionPayableGainControl:
		return len(e.cumulativeObjects(cu, state.ZBattlefield, a.spec)) >= total
	case cumulativeActionPayableGainLife:
		return len(e.G.AliveFrom(cu.player)) > 1
	case cumulativeActionPayablePutCardToLibFromSameGrave:
		groups := 0
		for _, p := range e.G.AliveFrom(0) {
			groups += len(e.G.Zone(state.ZGraveyard, p)) / int(a.n)
		}
		return groups >= int(cu.actionRemaining)
	}
	return false
}

func (e *Engine) cumulativeObjectDecision(cu *cumulativeUpkeep, ids []state.ObjID, min, max int, kind, prompt string) {
	d := &decision.Decision{Player: cu.player, Kind: decision.KChoose, Min: min, Max: max,
		Prompt: prompt, Source: cu.source}
	for _, id := range ids {
		label := "card"
		if o := e.G.Obj(id); o != nil && o.Face() != nil {
			label = o.Face().Name
		}
		d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: kind, Obj: id, Label: label})
	}
	windowAsk(e, d, chooseCumulative)
}

func (e *Engine) continueCumulativeAction() {
	cu := e.cumulative
	if cu == nil || cu.action == nil {
		return
	}
	if cu.actionRemaining <= 0 {
		e.finishCumulative()
		return
	}
	a := cu.action
	total := int(a.n * cu.actionRemaining)
	switch continueCumulativeActionCodes.Code(string(a.kind)) {
	case continueCumulativeActionSac:
		e.cumulativeObjectDecision(cu, e.cumulativeSacObjects(cu), total, total,
			"cumulative_action_sac", "Choose permanents to sacrifice for cumulative upkeep")
	case continueCumulativeActionDiscard:
		e.cumulativeObjectDecision(cu, e.cumulativeObjects(cu, state.ZHand, a.spec), total, total,
			"cumulative_action_discard", "Choose cards to discard for cumulative upkeep")
	case continueCumulativeActionDraw:
		for i := 0; i < total; i++ {
			effects.DrawFor(e, cu.player)
		}
		cu.actionRemaining = 0
		e.finishCumulative()
	case continueCumulativeActionExileFromTop:
		for i := 0; i < total; i++ {
			lib := e.G.Zone(state.ZLibrary, cu.player)
			if len(lib) == 0 {
				break
			}
			e.emit(events.Event{Kind: events.MoveZone, Obj: lib[0], From: state.ZLibrary, To: state.ZExile})
		}
		cu.actionRemaining = 0
		e.finishCumulative()
	case continueCumulativeActionAddMana:
		// Producer-type provenance: the upkeep mana is produced by the
		// permanent paying the cumulative cost, so the same
		// Treasure/Cave/Desert/Snow tag effMana stamps rides this ManaAdd's
		// Counter. Braid of Fire is an Enchantment, so its
		// corpus shape stays a plain "R"; a typed carrier is tagged.
		tag, snow := effects.ManaProducerTag(e, cu.source)
		counter := effects.ManaProducerCounter(tag, snow, a.spec)
		e.emit(events.Event{Kind: events.ManaAdd, Player: cu.player, Counter: counter, Amount: int32(total)})
		cu.actionRemaining = 0
		e.finishCumulative()
	case continueCumulativeActionFlipCoin:
		// The canonical coin-flip result Note effects.FlipCoinNote emits —
		// the ONE encoding the FlippedCoin trigger matcher
		// (engine/rules/trigmatch/actions.go's flippedCoinMatches) reads, so a
		// cost-side flip fires "whenever you win/lose a coin flip" exactly
		// like an effect-side one (Karplusan Minotaur).
		for i := 0; i < total; i++ {
			e.emit(effects.FlipCoinNote(cu.source, cu.player, effects.FlipCoinWin(e, cu.player)))
		}
		cu.actionRemaining = 0
		e.finishCumulative()
	case continueCumulativeActionAddCounter:
		counter, targetSpec, targeted := strings.Cut(a.spec, "/")
		if !targeted {
			// A cumulative-upkeep action cost is paid by cu.player, and this
			// window has no usable stack cause for the AddCounter class, so
			// publish the payer as the adder explicitly.
			prevAdder := e.SetCounterAdder(cu.player)
			e.emit(events.Event{Kind: events.CounterChange, Obj: cu.source, Counter: counter, Amount: int32(total)})
			e.SetCounterAdder(prevAdder)
			cu.actionRemaining = 0
			e.finishCumulative()
			return
		}
		e.cumulativeObjectDecision(cu, e.cumulativeObjects(cu, state.ZBattlefield, targetSpec), 1, 1,
			"cumulative_action_counter", "Choose a permanent to receive a "+counter+" counter")
	case continueCumulativeActionGainControl:
		e.cumulativeObjectDecision(cu, e.cumulativeObjects(cu, state.ZBattlefield, a.spec), total, total,
			"cumulative_action_control", "Choose permanents to gain control of")
	case continueCumulativeActionGainLife:
		d := &decision.Decision{Player: cu.player, Kind: decision.KChoose, Min: 1, Max: 1,
			Prompt: "Choose an opponent to gain life", Source: cu.source}
		for _, p := range e.G.AliveFrom(cu.player) {
			if p == cu.player {
				continue
			}
			d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "cumulative_action_life",
				Player: p, Label: e.G.SeatFacingName(p)})
		}
		windowAsk(e, d, chooseCumulative)
	case continueCumulativeActionPutCardToLibFromSameGrave:
		var owners []state.PlayerID
		for _, p := range e.G.AliveFrom(0) {
			if len(e.G.Zone(state.ZGraveyard, p)) >= int(a.n) {
				owners = append(owners, p)
			}
		}
		if len(owners) == 1 {
			cu.actionOwner = owners[0]
			e.cumulativeObjectDecision(cu, e.G.Zone(state.ZGraveyard, owners[0]), int(a.n), int(a.n),
				"cumulative_action_grave_card", "Choose cards from one graveyard")
			return
		}
		d := &decision.Decision{Player: cu.player, Kind: decision.KChoose, Min: 1, Max: 1,
			Prompt: "Choose a graveyard", Source: cu.source}
		for _, p := range owners {
			label := "Your graveyard"
			if name := e.G.SeatFacingName(p); name != "You" {
				label = name + "'s graveyard"
			}
			d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "cumulative_action_grave",
				Player: p, Label: label})
		}
		windowAsk(e, d, chooseCumulative)
	}
}

// triggeredCostDrawCounts resolves every Draw component of a trigger's Cost$
// at the window's source, so the ask can decide whether "pay" is answerable
// and the pay arm can settle the draws without re-deriving them. ok=false
// means a component is unpayable: a drawer spec with no binding in the cast
// flow, or a dynamic Draw<X/Spec> whose source SVar is absent or
// unresolvable (fail closed, the ParseUnlessCost hard-decline convention).
func (e *Engine) triggeredCostDrawCounts(tc *triggeredEffectCost) ([]int32, bool) {
	out := make([]int32, len(tc.amount.Draw))
	// The window parks a TRIGGER body, so a dynamic Draw<X/Spec> part's SVar
	// can name a trigger referent (Hordewing Skaab's
	// TriggeredPlayersTargets$Amount): seed the fire-time capture exactly
	// like evalTriggerCostFixedX does, else the count fails closed and the
	// window offers decline only.
	var tcx *effects.TriggerContext
	if tc.trig.TriggerCard != 0 {
		tcx = &tc.trig
	} else if t, ok := e.triggerContexts[tc.resume.obj]; ok {
		tcx = &t
	}
	for i, part := range tc.amount.Draw {
		if _, ok := pay.CastFlowDrawPlayer(part.Spec, tc.player); !ok {
			return nil, false
		}
		n, ok := pay.DrawCostCountTrig(asPayer(e), tc.source, tc.player, part, tcx, tc.costRemembered)
		if !ok {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// abilitySVarSource is the one query triggeredCostCtxInit needs: the SVar
// table an ability stack object resolves against (abilityResolutionSVars).
type abilitySVarSource interface {
	abilityResolutionSVars(id state.ObjID, o *state.Object) map[string]string
}

// triggeredCostCtxInit seeds the window's X and XMax$ reads with the parked
// ability's own SVar table, the one its body resolves with. The ability exists
// apart from its source (CR 113.7a), so a source that left -- a transformed
// card now front face up, a permanent that was a copy -- does not change what
// the cost's X means. A parked object that is no ability reads the source's
// current face.
func triggeredCostCtxInit(h abilitySVarSource, g *state.Game, tc *triggeredEffectCost) effects.CtxInit {
	if ro := g.Obj(tc.resume.obj); ro != nil && ro.Ability != nil {
		return effects.CtxInit{SVars: h.abilityResolutionSVars(tc.resume.obj, ro)}
	}
	if src := g.Obj(tc.source); src != nil && src.Face() != nil {
		return effects.CtxInit{SVars: src.Face().SVars}
	}
	return effects.CtxInit{}
}

// evalTriggerCostFixedX evaluates a FIXED X body (the ability's SVar:X
// names a resolvable expression OTHER than Count$xPaid -- Tomakul Phoenix's
// Count$CardPower, Tivash's Count$LifeYouGainedThisTurn), with the context
// the body will see -- Source and Controller bound the way fixLifeXCost/
// drawCostCount seed their evaluations, plus the trigger context the body's
// own resolution will carry (the TriggeredCard$/Targeted$ referent family).
// resolvable=false means the body is unresolvable (fail closed, the
// decline-only hard-decline convention, never a silent zero).
func (e *Engine) evalTriggerCostFixedX(tc *triggeredEffectCost, init effects.CtxInit, body string) (int32, bool) {
	ctx := effects.NewCtxPtr(tc.source, tc.player, init)
	if tcx, ok := e.triggerContexts[tc.resume.obj]; ok {
		ctx.TriggerContext = tcx
	}
	// The TriggeredCard$ referent resolves through Ctx.Remembered
	// (refTargets' refTargetsTriggeredCard arm), not Ctx.TriggerCard, so bind
	// the parked trigger's own capture exactly as the resumed body will.
	ctx.Remembered = tc.costRemembered
	lki, ok := e.triggerLKI[tc.resume.obj]
	bindTriggerObjectLKI(ctx, lki, ok)
	n, resolvable := effects.EvalCountOK(e, ctx, body)
	if !resolvable || n < 0 {
		return 0, false
	}
	return n, true
}

// bindTriggerObjectLKI binds a trigger's object LKI record (when one is held)
// for the resolving body and for a triggered-cost window's SVar read alike: a
// TriggeredCard$ referent naming a card that left the battlefield after the
// trigger fired is read as it last stood there, its counters and continuous
// effects applied (CR 603.10, 608.2h), not as the copy it now is. Madame
// Null, Power Broker's "pay life equal to its power" read the sacrificed
// creature's graveyard face (its static +1/+0 gone) instead of the LKI.
func bindTriggerObjectLKI(ctx *effects.Ctx, held triggerObjectLKI, ok bool) {
	if ok && held.object != nil {
		ctx.LKI = held.object
		ctx.Snap.Power, ctx.Snap.Toughness, ctx.Snap.PTValid =
			held.power, held.toughness, held.ptValid
	}
}

// triggeredCostXSupply is the total mana the payment's floating pool and
// sources can produce with each source tapped at most once, at its largest
// single production in the planner's payment-window census (units). Every
// alternative is filtered through admits -- the payment's own RestrictValid$
// (and OnlyTag) predicate potentialRestrictionAdmits, the same one the walk
// uses -- so a source the walk excludes cannot be added back here. It
// corrects potentialManaFor's per-ability over-bound, where a source's two
// one-mana abilities (Quirion Elves) count separately although one tap makes
// one mana; every source's best admitted alternative still counts.
func triggeredCostXSupply(pool int32, units []pay.WindowUnit, admits func(id state.ObjID, ma *cards.SA) bool) int32 {
	supply := pool
	for _, u := range units {
		best := int32(0)
		for _, a := range u.Alts {
			if a.Ma != nil && !admits(u.ID, a.Ma) {
				continue
			}
			best = max(best, windowManaAltTotal(a))
		}
		supply += best
	}
	return supply
}

// windowManaAltTotal is one payment-window alternative's mana count: an
// any-colour unit makes Amt mana of the one colour it chooses, never its
// whole mask; a fixed face makes Amt of each colour its mask names.
func windowManaAltTotal(a windowManaAlt) int32 {
	if a.Any {
		return a.Amt
	}
	n := int32(0)
	for _, c := range a.Counts {
		n += c
	}
	return n * a.Amt
}

// triggeredCostXAsk is the X arm of the payment ask: a cost carrying an
// unfolded {X}, PayLife<X>, CollectEvidence<X> or announced Sac<X/Spec> part
// needs its X announced BEFORE the mana activations that cover it (CR 601.2b's
// announce-then-activate ordering; the ordinary pay/decline election follows
// the fold). Two shapes:
//
//   - FIXED (SVar:X names a resolvable expression other than Count$xPaid):
//     the value is folded into the cost once, no ask is posed, and the
//     ordinary flow proceeds with the now-Priceable cost -- the corpus's
//     "where X is CARDNAME's power" family. The value binds the body at the
//     pay arm (rp.winPaidX).
//   - PAYER-CHOOSES (SVar:X is Count$xPaid): a real KChoose over
//     the payable values 0..bound in ASCENDING order, so option 0 -- what
//     botpolicy's default arm and a headless host take -- stays the
//     decline-equivalent (X = 0 pays only the cost's own pips). The bound is
//     finite and every offered value is genuinely payable against the seat's
//     potential pool (the floating pool plus every untapped source's
//     production -- the window then opens paymentManaAsk, so the activations
//     that cover X + pips are real): the payer's current life caps a
//     PayLife<X> part, the graveyard's mana value a CollectEvidence<X>, an
//     announced Sac<X/Spec>'s candidate count caps it (CR 118.3), and
//     PotentialMana caps a mana {X}.
//
// A face with NO SVar:X, and a face whose SVar:X body is unresolvable, both
// fail closed: no announcement ask, the amount stays
// unfolded, and the ordinary unpriceable path below poses decline only -- the
// no-SVar case is what keeps the synthetic copy-cost shapes (Verrak's
// PayLife<X> copy execute) hard-decline. Returns true
// when the announcement ask was posed; the answer re-enters through
// triggeredCostAnswer's trigger_cost_x arm.
func (e *Engine) triggeredCostXAsk(tc *triggeredEffectCost) bool {
	if tc.xDone || costCarriesDynTap(tc.amount) || !costCarriesUnfoldedX(tc.amount) {
		return false
	}
	// Never fold an X into a payment for a body this build cannot run: an
	// unregistered body API (Maralen of the Mornsong Avatar's AB$ StoreSVar,
	// the corpus's one X-fold carrier of the kind) would charge the payer
	// real mana or life and then emit only the unimplemented-API Note -- the
	// decline-only hard-decline below is the honest shape for it.
	if tc.resume == nil || tc.resume.sa == nil || !effects.Supported()["api:"+tc.resume.sa.API] {
		return false
	}
	tc.xDone = true
	own := triggeredCostCtxInit(e, e.G, tc)
	body, present := own.SVars["X"]
	if !present {
		// No SVar:X at all: nothing fixes the value AND nothing says the payer
		// announces one -- the corpus's every X-fold carrier names an SVar:X
		// (the census), and a synthetic no-SVar shape (Verrak's PayLife<X>
		// copy execute) keeps today's decline-only hard-decline. Fail closed.
		return false
	}
	if strings.EqualFold(strings.TrimSpace(body), "Count$xPaid") {
		// Payer-chooses by construction: fall through to the ask.
	} else if n, resolvable := e.evalTriggerCostFixedX(tc, own, body); !resolvable {
		// A PRESENT but unresolvable SVar:X body fails closed: no announcement ask, the amount stays
		// unfolded, and the ordinary unpriceable path below poses the
		// decline-only ask -- the same hard-decline convention the
		// unpayable-cost arm takes, never a silent zero.
		return false
	} else {
		tc.amount = foldCostX(tc.amount, n)
		tc.costLabel = costPhrase(tc.amount)
		tc.xPaid = n
		return false
	}
	// Payer-chooses (SVar:X is Count$xPaid): "you may pay {X}" is the
	// payer's announcement (CR 601.2b's announce-then-activate ordering).
	// The payment-aware bound (potentialManaFor): a Chosen-colour source makes
	// exactly its chosen colour, where the plain over-bound prices it
	// unbounded and offered X up to xFoldBoundCap (CR 106.1a).
	desc := paymentDescriptor{ID: tc.source, Class: paymentOther, Cost: &tc.amount}
	pot := e.potentialManaFor(tc.player, &desc)
	bound := int32(-1)
	if tc.amount.X > 0 {
		bound = pot.Total()
		if bound > xFoldBoundCap {
			bound = xFoldBoundCap
		}
		// potentialManaFor is a per-ABILITY over-bound: it folds every fixed
		// face of a source so no colour is lost, so a permanent with two
		// one-mana abilities (Quirion Elves' "{T}: Add {G}" and "{T}: Add one
		// mana of the chosen colour") counts twice even though only one tap is
		// available. Cap the announcement at the per-source one-tap supply --
		// each source at its largest single production, with every alternative
		// filtered through this payment's own restriction, so an excluded source
		// cannot add back the per-ability over-count. At the cap the correction
		// is skipped: the walk prices production open there (an any-colour or
		// storage-counter source), which no fixed per-source census can bound
		// without dropping a value the payment can really pay.
		if bound < xFoldBoundCap {
			admits := func(id state.ObjID, ma *cards.SA) bool {
				// a commander-identity source with no identity to read makes no
				// mana (CR 903.4f), though the census lists it as a unit
				return potentialRestrictionAdmits(e, tc.player, id, ma, &desc) && !potentialIdentityEmpty(e, tc.player, ma)
			}
			pool := pay.AvailableFor(asPayer(e), tc.player, desc).Pool.Total()
			win := paidSourceWindow{e.G, e.castWindowProbeAbilities, e.manaAbilityCC, e.castWindowAmount}
			units := triggeredCostXFeeFree(win, tc.player, pay.PaymentPlanQueryUnits(asPayer(e), tc.player))
			// a tap trigger's mana (Mana Flare's, Forsaken Monument's) is part of
			// what each source's tap makes (CR 605.1b), as the cast window counts
			// it; the census is shared, so the extras go on a copy
			supplyUnits := units
			if len(pay.PaymentPlanInterferenceCarriers(asPayer(e))) > 0 {
				supplyUnits = e.windowTapExtras(slices.Clone(units))
			}
			supply := triggeredCostXSupply(pool, supplyUnits, admits)
			supply += triggeredCostXPaidNet(win, tc.player, supply, units, admits)
			if supply < bound {
				bound = supply
			}
		}
	}
	for _, part := range tc.amount.LifeX {
		if part.Spec != "X" {
			continue
		}
		if life := e.G.Players[tc.player].Life; bound < 0 || life < bound {
			bound = life
		}
	}
	// A PayEnergy<X> part is bounded by the payer's energy counter total (the
	// same cap the cast path's xAsk applies to an energy X -- Forge
	// CostPayEnergy.getMaxAmountX). A fixed PayEnergy<N> part is charged as
	// its N regardless of the announced X, but it must still be affordable
	// for any offered value, so the total caps the bound too.
	if tc.amount.EnergyCostX() {
		if energy := e.G.Players[tc.player].Counter("ENERGY"); bound < 0 || energy < bound {
			bound = energy
		}
	}
	// XMax$ (Shanna, Purifying Blade's "X can't be greater than the amount of
	// life you gained this turn"): the body's own cap on the announced X, read
	// with the same context a fixed X body sees (cast_etbchoice.go's
	// etbPayLifeBound reads it the same way). An unresolvable cap fails
	// closed to no extra bound, the pre-XMax behaviour.
	if sa := tc.resume.sa; sa.ParamStr(cards.PKXMax) != "" {
		ctx := effects.NewCtxPtr(tc.source, tc.player, own)
		if tcx, ok := e.triggerContexts[tc.resume.obj]; ok {
			ctx.TriggerContext = tcx
		}
		ctx.Remembered = tc.costRemembered
		// The cap body reads the same captured referents a fixed X body does,
		// LKI binding included.
		lki, ok := e.triggerLKI[tc.resume.obj]
		bindTriggerObjectLKI(ctx, lki, ok)
		if cap, ok := effects.NumResolved(e, ctx, sa, "XMax", 0); ok {
			if cap < 0 {
				cap = 0
			}
			if bound < 0 || cap < bound {
				bound = cap
			}
		}
	}
	evidenceX := costCarriesEvidenceX(tc.amount)
	if evidenceX {
		// CR 701.59a: the graveyard's total mana value (less what the
		// window's component picks reserved) bounds the announced X.
		total := evidenceManaValue(e.G, tc.player,
			evidenceGraveCandidates(e.G, tc.player, tc.reservedComponents()))
		if total > xFoldBoundCap {
			total = xFoldBoundCap
		}
		if bound < 0 || total < bound {
			bound = total
		}
	}
	sacX := costCarriesSacX(tc.amount)
	if sacX {
		// CR 118.3: the permanents an announced sacrifice may name bound X.
		if n := triggeredCostSacXBound(e, tc); bound < 0 || n < bound {
			bound = n
		}
	}
	if bound < 0 {
		return false
	}
	var opts []decision.Option
	for x := int32(0); x <= bound; x++ {
		v := foldCostX(tc.amount, x)
		priced := v
		if sacX || evidenceX {
			// Cost.Priceable is false for a Sac or Evidence part, so the folded
			// half is gated by the component window's own payable check. X = 0
			// stays offered: the follow-up pay ask declines a zero count or
			// threshold, keeping option 0 the decline-equivalent the bots take.
			if x > 0 {
				probe := *tc
				probe.amount = v
				if !e.triggeredCostComponentsPayable(&probe) {
					continue
				}
			}
			priced.Sac, priced.Evidence = nil, nil
		}
		if !pay.EnergyPayable(e.G, tc.player, &priced) || !pay.CostPayablePool(asPayer(e), tc.player, tc.source, pay.SAOther, priced, pot, e.G.Players[tc.player].ManaUnits()) {
			continue
		}
		opts = append(opts, decision.Option{Index: len(opts), Kind: "trigger_cost_x",
			Label: "X = " + strconv.FormatInt(int64(x), 10), Amount: int(x), Obj: tc.source})
	}
	if len(opts) == 0 {
		// No X value is payable at all: the cost can never be paid. The amount
		// stays unfolded, so the ordinary unpriceable path below poses the
		// decline-only ask -- the same shape an unresolvable fixed body takes.
		return false
	}
	name := "triggered ability"
	if o := e.G.Obj(tc.source); o != nil && o.Face() != nil {
		name = o.Face().Name
	}
	// XAnnounceTitle$ (Leyline Tyrant: "any amount of red mana to pay") is
	// what the announced X counts: Forge's announce prompt names it.
	prompt := name + " — choose a value for X"
	if sa := tc.resume.sa; strings.TrimSpace(sa.ParamStr(cards.PKXAnnounceTitle)) != "" {
		t := strings.TrimSpace(sa.ParamStr(cards.PKXAnnounceTitle))
		prompt = name + " — choose " + t
	}
	windowAsk(e, &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: 1, Max: 1,
		Prompt: prompt, Source: tc.source, Options: opts}, chooseTriggeredCost)
	return true
}

// pipAnnounce carries the flexible-pip payment announcement (CR 601.2b /
// 107.4e-f) every announcement-pip window shares. idx is the next unsettled
// pip; color accumulates the coloured faces the announced pips chose, life
// the life a Phyrexian face paid with two life, and generic the generic a
// monocolour hybrid pip paid with its generic face. Plain data
// (a value array and scalars), so a window clone copies it without a
// deep-copy rule.
//
// It is embedded by every window that carries a cost with announcement pips
// -- triggeredEffectCost, echoFlow and cumulativeUpkeep -- so the fold, the
// ask and the answer-advance exist once. announcedCost's contract is the
// reason a shared home is required rather than three copies: the payability
// gate, the mana window and the pay arm must all price and charge the SAME
// resolved cost, so all three windows fold through this one method.
type pipAnnounce struct {
	idx     int
	color   state.Mana
	life    int32
	generic int32
}

// fold returns c with every announcement pip -- a two-colour hybrid, a
// monocolour hybrid, a Phyrexian pip or a hybrid-Phyrexian pip, in
// Cost.announcePip order -- replaced by the face the payer elected: the
// chosen colour is folded into Colored, a monocolour hybrid's generic face
// into Generic, a Phyrexian face's two life into Life. It is the window
// counterpart of pendingCast.resolvedMana (the cast flow's one folded-cost
// home), so the payability gate, the mana window and the pay arm all price
// and charge the SAME resolved cost and can never disagree. Before any pip is
// announced the accumulator lists are empty and the four pip lists are still
// present, so a cost with no announcement pip is returned byte-identical to
// c -- every non-hybrid window is unchanged.
func (pa *pipAnnounce) fold(c Cost) Cost {
	m := c
	m.Hybrid = nil
	m.Phyrexian = nil
	m.Twobrid = nil
	m.HybridPhyrexian = nil
	for i := range pa.color {
		m.Colored[i] += pa.color[i]
	}
	m.Generic = addClampedGeneric(m.Generic, int64(pa.generic))
	m.Life = addClampedGeneric(m.Life, int64(pa.life))
	return m
}

// accept consumes one pay_*/pay_life/pay_generic answer, recording the face
// the payer elected and advancing to the next pip. It reports whether the
// option Kind was an announcement answer (false leaves the caller's own arm
// to handle it). The option Kinds are the cast flow's own (castAnswer's
// pay_W family), so every window and the cast flow answer the same way and a
// replay records the same choice shape.
func (pa *pipAnnounce) accept(kind string, amount int) bool {
	switch cumulativeAcceptCodes.Code(string(kind)) {
	case cumulativeAcceptPayColour:
		pa.color[state.ManaIndex(kind[len("pay_"):][0])]++
	case cumulativeAcceptPayLife:
		pa.life += 2
	case cumulativeAcceptPayGeneric:
		pa.generic += int32(amount)
	default:
		return false
	}
	pa.idx++
	return true
}

// pipAnnounceAsk poses the CR 601.2b announcement for the next unsettled
// announcement pip of amount (Cost.annPipCount / Cost.announcePip -- the ONE
// shared alternative source the cast flow's manaAsk also reads, so the faces
// offered here and the faces the cast flow offers can never drift). It runs
// BEFORE the window's mana ask, exactly as manaAsk runs before a cast's
// payment, so the payer fixes each pip's face and the window then prices and
// charges that resolved cost (fold). Every face is offered without a pool
// pre-filter: an announcement is a CR 601.2b choice, not a solvency claim --
// an announced face the pool and untapped sources cannot actually cover ends
// in the decline-only pay ask, never a wedge. It returns true once it has
// asked (and therefore suspended).
func (e *Engine) pipAnnounceAsk(player state.PlayerID, source state.ObjID, amount Cost, pa *pipAnnounce, costLabel string, flow chooseFor) bool {
	if pa.idx >= amount.AnnPipCount() {
		return false
	}
	alts := pay.AnnouncePip(amount, pa.idx)
	name := "triggered ability"
	if o := e.G.Obj(source); o != nil && o.Face() != nil {
		name = o.Face().Name
	}
	d := &decision.Decision{Player: player, Kind: decision.KChoose, Min: 1, Max: 1,
		Prompt: "Choose how to pay a mana symbol of " + name + " — " + costLabel,
		Source: source}
	seen := map[byte]bool{}
	seenGeneric := false
	for _, alt := range alts {
		switch {
		case alt.Color != 0:
			if seen[alt.Color] {
				continue
			}
			seen[alt.Color] = true
			d.Options = append(d.Options, decision.Option{Index: len(d.Options),
				Kind: "pay_" + string(alt.Color), Label: "Pay " + string(alt.Color), Amount: 1})
		case alt.Generic > 0:
			if seenGeneric {
				continue
			}
			seenGeneric = true
			d.Options = append(d.Options, decision.Option{Index: len(d.Options),
				Kind: "pay_generic", Label: fmt.Sprintf("Pay %d generic", alt.Generic), Amount: int(alt.Generic)})
		case alt.Life > 0:
			d.Options = append(d.Options, decision.Option{Index: len(d.Options),
				Kind: "pay_life", Label: "Pay 2 life", Amount: 2})
		}
	}
	if len(d.Options) == 0 {
		// announcePip never returns an empty alternative list (every pip shape
		// has at least one face), so this is unreachable for a real cost; the
		// guard keeps a malformed one from posing an empty decision.
		return false
	}
	windowAsk(e, d, flow)
	return true
}

// specSource is the object the cost's spec reads as "this" and "another": the
// ability's source, or none once the source has left the battlefield and come back,
// so the new object can pay "sacrifice another creature" (CR 400.7).
func (tc *triggeredEffectCost) specSource(e *Engine) state.ObjID {
	if effects.SourceIsNewObject(e.G, e.G.Obj(tc.resume.obj)) {
		return 0
	}
	return tc.source
}

// announcedCost is the window's cost folded through its shared pip
// announcement accumulator (see pipAnnounce.fold).
func (tc *triggeredEffectCost) announcedCost() Cost {
	return tc.pips.fold(tc.amount)
}

// triggeredCostPayable reports whether the window's "pay" election is
// answerable: the payer's energy pool covers the cost's energy parts, no
// other unmodelled component rides the cost, and the remaining mana/life (and
// any Draw/Sac/Exile/Discard components) half is chargeable. It is the ONE
// home for the ask gate's payable decision, so the offered answers and the
// pay arm's charge can never disagree (the two energy sites are
// energyPayable here and chargeEnergyCost there). It prices the ANNOUNCED
// cost, so a hybrid pip is chargeable exactly when the face the payer elected
// is (CR 107.4e).
func (e *Engine) triggeredCostPayable(tc *triggeredEffectCost) bool {
	amt := tc.announcedCost()
	if len(amt.TapPermanent) > 0 && !costCarriesDynTap(amt) {
		// Only literal taps can be settled by triggeredTapAnswer. Check the
		// entire remainder, including fields Priceable does not read (Exert,
		// RollDice, etc.), before any irreversible tap is offered.
		rest := amt
		rest.TapPermanent = nil
		return rest.IsZero() && len(literalTapOptions(asPayer(e), tc.player, tc.specSource(e), amt.TapPermanent, 0)) > 0
	}
	if !pay.EnergyPayable(e.G, tc.player, &amt) {
		return false
	}
	rest := amt.WithoutEnergy()
	if len(rest.SubCounter) > 0 {
		// The counter-removal cost (trigger_cost_subcounter.go): payable from
		// the source's own counters beside a priceable mana/life half; any
		// other shape keeps the decline-only ask.
		return tc.subCounterPayable(e, rest)
	}
	if rest.Forage {
		// The forage cost (trigger_cost_forage.go): payable through the
		// either-or election (three graveyard cards or a controlled Food)
		// beside a priceable mana/life half; any other shape keeps the
		// decline-only ask.
		return tc.foragePayable(e, rest)
	}
	if len(rest.Behold) > 0 {
		// The behold cost (trigger_cost_behold.go): payable when every part
		// has its candidates beside a priceable mana/life half; any other
		// shape keeps the decline-only ask.
		return tc.beholdPayable(e, rest)
	}
	if len(rest.Sac)+len(rest.Discard)+len(rest.Exile)+len(rest.MoveToGrave)+len(rest.Return) > 0 || len(rest.Evidence) > 0 || len(rest.Blight) > 0 {
		// A component-bearing cost is payable ONLY through the settle gate:
		// the Draw arm alone would offer "pay" while silently
		// skipping the components. An Evidence part counts here too -- an
		// evidence-only cost must NEVER fall through to the mana half, which
		// is empty and would free-settle it.
		return e.triggeredCostComponentsPayable(tc)
	}
	if rest.Priceable() {
		return e.triggeredCostManaHalfPayable(tc, rest)
	}
	if len(rest.Draw) > 0 {
		_, ok := e.triggeredCostDrawCounts(tc)
		return ok && e.triggeredCostManaHalfPayable(tc, rest)
	}
	return false
}

// triggeredCostManaHalfPayable reports whether the pool can actually charge
// the cost's mana/life half RIGHT NOW -- the same costPayableOther pricing
// the pay arm's payManaConv (and the component-settle arm's stripped charge)
// runs, so an offered "pay" and the charge that follows can never disagree.
// A cost half with no mana payment at all is trivially payable. A half the
// pool does not cover keeps the decline-only ask: by the time the pay/decline
// ask is reached, paymentManaAskClass has already offered every untapped
// source and either the pool covers, the payer pressed Done (windowDone --
// the window is closed, no more mana can enter), or no untapped source
// exists -- so pool coverability here is exactly coverability, and an
// unpayable window never offers a "pay" that can only fail at the charge.
func (e *Engine) triggeredCostManaHalfPayable(tc *triggeredEffectCost, rest Cost) bool {
	mana := rest
	mana.Sac, mana.Discard, mana.Exile, mana.Draw, mana.MoveToGrave, mana.Blight = nil, nil, nil, nil, nil, nil
	if !mana.HasManaPayment() && mana.Life == 0 && mana.Snow == 0 &&
		len(mana.Hybrid) == 0 && len(mana.Phyrexian) == 0 &&
		len(mana.Twobrid) == 0 && len(mana.HybridPhyrexian) == 0 {
		return true
	}
	return pay.CostPayableOther(asPayer(e), tc.player, tc.source, mana)
}

// triggeredCostComponentsPayable reports whether the window can settle a
// non-Priceable cost's choice-bearing components for real: every
// component is a Sac/Exile/Discard/Return part (an announced Sac<X/Spec> is
// folded into a literal count first, by triggeredCostXAsk; one still
// announced here has no channel and is rejected), no OTHER non-mana component
// rides the cost,
// no {X}/tap demand needs an announcement the window cannot make, every
// Draw count resolves, every component is payable at ask time, and the
// mana/life half is chargeable from the pool (pool-only: the window never
// opens a mana-activation ask for a component cost, the same shape the
// unless-pay arm keeps). A cost failing any of these keeps the decline-only
// ask -- a half-paid commitment is unreachable, and so is the silent skip
// this gate replaces.
func (e *Engine) triggeredCostComponentsPayable(tc *triggeredEffectCost) bool {
	amt := tc.announcedCost()
	if len(amt.Sac)+len(amt.Discard)+len(amt.Exile)+len(amt.MoveToGrave)+len(amt.Return) == 0 && len(amt.Evidence) == 0 && len(amt.Blight) == 0 {
		return false
	}
	if amt.Tap || amt.X != 0 {
		return false
	}
	if costCarriesSacX(amt) {
		return false // the announced count folds first (triggeredCostXAsk)
	}
	// Every component outside the settleable set keeps the decline-only ask
	// (PayEnergy, AddCounter, PutToLib, Behold, Reveal, the dyn-tap
	// election, a dynamic life/counter value) -- never a
	// half-paid commitment (the ParseUnlessCost hard-decline convention).
	// Forage (trigger_cost_forage.go) and the SubCounter arm
	// (trigger_cost_subcounter.go) settle through their own gates before this
	// one, so they are not rejected here. AddCounter is parsed into the Cost
	// (engine/rules/mana.go) but priced FREE for
	// planeswalker activations; no settle reads it here, so it is rejected
	// structurally rather than by population -- the corpus carries no trigger
	// body with one today, and if one lands it must not be silently skipped.
	if len(amt.SubCounter) > 0 || len(amt.Reveal) > 0 || len(amt.RevealChosen) > 0 || len(amt.Behold) > 0 ||
		len(amt.TapPermanent) > 0 ||
		len(amt.AddCounter) > 0 || len(amt.PutToLib) > 0 ||
		len(amt.LifeX) > 0 || len(amt.DamageYou) > 0 || len(amt.GainLife) > 0 || len(amt.Exert) > 0 {
		return false
	}
	if _, ok := e.triggeredCostDrawCounts(tc); !ok {
		return false
	}
	for _, part := range amt.Blight {
		if part.Announced || part.N <= 0 || len(pay.BlightCandidates(asPayer(e), tc.player, tc.source)) == 0 {
			return false
		}
	}
	parts := triggeredMandatoryParts(amt)
	// Reserve candidates ACROSS parts while gating: parts sharing a pool must
	// be payable TOGETHER, not each in isolation -- two Discard parts of one
	// card over a one-card hand passed independently before and offered "pay"
	// that the walk then declined at the second part (an offer that cannot be
	// honoured). discardCostPayable's reservation walk is the model; the
	// settle walk itself reserves the same way through tc's component lists.
	reserved := map[state.ObjID]bool{}
	for i, part := range parts {
		if triggeredPartIsExile(amt, i) && isWholeZoneExileSpec(part.Spec) {
			// The Exile-All shape (ExileFromHand<1/All>, Herigast's "exile your
			// hand") pays the WHOLE zone: every still-available candidate is the
			// payment, and the token's count is satisfied when the zone holds at
			// least that many (the corpus writes 1). Unlike the whole-hand
			// reveal this is NOT payable empty -- a hand shorter than part.N
			// cannot pay -- and the same reservation the whole-hand discard arm
			// uses keeps two parts over one shared zone mutually payable.
			cands := e.triggeredMandatoryCandidatesWith(tc, i, part, reserved)
			if int32(len(cands)) < part.N {
				return false
			}
			for _, id := range cands {
				reserved[id] = true
			}
			continue
		}
		if triggeredPartIsDiscard(amt, i) && strings.EqualFold(part.Spec, "Hand") {
			// The Hand shape pays the whole hand: every card the hand still
			// holds is reserved, whatever count the token spells. "Discard
			// your hand" is payable with an EMPTY hand -- discarding zero
			// cards demands no resource the payer lacks (CR 118.3; Byway
			// Barterer's ruling: "You may discard your hand even if it has
			// no cards in it"), the reading the cast path's
			// pay.DiscardCostPayable already gives the same token and
			// Forge's CostDiscard ("an empty hand always works").
			cands := e.triggeredMandatoryCandidatesWith(tc, i, part, reserved)
			for _, id := range cands {
				reserved[id] = true
			}
			continue
		}
		if part.N <= 0 {
			// A zero-count ordinary component has no payment to settle; the
			// window declines rather than walking a degenerate ask.
			return false
		}
		eligible := e.triggeredMandatoryCandidatesWith(tc, i, part, reserved)
		if int32(len(eligible)) < part.N {
			return false
		}
		if len(amt.Evidence) > 0 && part.Zone == state.ZGraveyard {
			// Preserve the evidence threshold by reserving the lowest-value
			// eligible cards first. The player still chooses the component;
			// this is only the existential payability allocation.
			eligible = evidenceReserveOrder(e.G, eligible)
		}
		for j := int32(0); j < part.N; j++ {
			reserved[eligible[j]] = true
		}
	}
	// The CollectEvidence stage (CR 701.30b) runs LAST, after every
	// choice-bearing component has reserved its candidates. An
	// evidence-only cost reaches here with an empty parts list and must be
	// gated on its threshold -- never free-settled. A dynamic (Dyn) amount
	// is unresolvable in the trigger window, so it keeps the decline-only
	// ask (a loud Note at the stage, never a free body).
	if len(amt.Evidence) > 0 {
		need := tc.evidenceNeed()
		if need <= 0 {
			return false
		}
		cands := evidenceOrder(e.G, evidenceGraveCandidates(e.G, tc.player, reserved))
		if evidenceManaValue(e.G, tc.player, cands) < need {
			return false
		}
		for i := 0; i < evidenceGreedyMin(e.G, cands, need); i++ {
			reserved[cands[i]] = true
		}
	}
	mana := amt
	mana.Sac, mana.Discard, mana.Exile, mana.Draw, mana.Blight = nil, nil, nil, nil, nil
	mana.MoveToGrave, mana.Return = nil, nil
	mana.Evidence = nil
	if mana.HasManaPayment() || mana.Life > 0 || mana.Snow > 0 ||
		len(mana.Hybrid) > 0 || len(mana.Phyrexian) > 0 ||
		len(mana.Twobrid) > 0 || len(mana.HybridPhyrexian) > 0 {
		if !pay.CostPayableOther(asPayer(e), tc.player, tc.source, mana) {
			return false
		}
	}
	return true
}

// triggeredCostPipAsk poses the CR 601.2b announcement for the next unsettled
// hybrid, monocolour-hybrid, Phyrexian or hybrid-Phyrexian pip of the window's
// cost (Cost.annPipCount / Cost.announcePip -- the ONE shared alternative
// source the cast flow's manaAsk also reads, so the faces offered here and the
// faces the cast flow offers can never drift). It runs BEFORE the mana window,
// exactly as manaAsk runs before a cast's payment, so the payer fixes each
// triggeredCostPipAsk poses the CR 601.2b announcement for the next unsettled
// announcement pip of this window's cost, through the shared pipAnnounceAsk
// (every window that carries an announcement-pip cost uses it, so the faces
// offered here and at the cast flow can never drift). It returns true once it
// has asked (and therefore suspended).
func (e *Engine) triggeredCostPipAsk(tc *triggeredEffectCost) bool {
	return e.pipAnnounceAsk(tc.player, tc.source, tc.amount, &tc.pips, tc.costLabel, chooseTriggeredCost)
}

func (e *Engine) triggeredCostPaymentAsk() {
	tc := e.triggerCost
	if tc == nil {
		return
	}
	// The dynamic tapXType heads (tapXType<X/Spec>, tapXType<Any/Spec>): the
	// tap election IS their payment, so the window poses it directly instead
	// of the pay/decline ask. It opens only when the non-tap rest is an EMPTY
	// payment -- the corpus's dyn-tap trigger costs are all tap-only, and a
	// cost that also charges mana or life alongside the election would
	// otherwise risk a partially paid commitment -- anything else keeps the
	// decline-only ask below (the ParseUnlessCost hard-decline convention).
	// An empty election answer is the decline: tapping nothing does not pay
	// an Any-form cost, and an X-form cost paid with zero taps runs a body
	// scaled only by X at 0 -- the outcome a decline gives without emitting
	// the no-op body's events.
	if costCarriesDynTap(tc.amount) {
		// The X fold is deliberately NOT reached from this branch: a cost
		// carrying BOTH a dynamic tap election and an unfolded X keeps the
		// decline-only ask below (the corpus's dyn-tap trigger costs are all
		// tap-only), exactly as before the X fold existed.
		rest := withoutDynTaps(tc.amount)
		if rest.Priceable() && !rest.HasManaPayment() && rest.Life == 0 && rest.Snow == 0 {
			if e.paymentManaAsk(tc.player, tc.source, rest, tc.windowDone,
				"Activate mana abilities to "+tc.costLabel, chooseTriggeredCost) {
				return
			}
			if part, ok := e.nextDynTapPart(tc); ok {
				e.triggeredTapAsk(tc, part)
			}
			return
		}
		// fall through: the unpayable-cost decline-only ask below
	}
	if len(tc.amount.TapPermanent) > 0 && !costCarriesDynTap(tc.amount) &&
		(tc.tapIdx > 0 || e.triggeredCostPayable(tc)) {
		parts := tc.amount.TapPermanent
		if tc.tapIdx < len(parts) {
			part := parts[tc.tapIdx]
			candidates := literalTapOptions(asPayer(e), tc.player, tc.specSource(e), parts, tc.tapIdx)
			if len(candidates) > 0 {
				d := &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: int(part.N), Max: int(part.N),
					Prompt: tc.costLabel, Source: tc.source}
				for _, id := range candidates {
					d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "trigger_cost_tap", Obj: id, Label: e.targetName(id)})
				}
				windowAsk(e, d, chooseTriggeredCost)
				return
			}
		}
	}
	if e.triggeredCostNumTimesAsk(tc) {
		return
	}
	if e.triggeredCostXAsk(tc) {
		return
	}
	if e.triggeredCostPipAsk(tc) {
		return
	}
	announced := tc.announcedCost()
	if tc.res.chosen {
		// The payer already elected to pay: fund what the pool lacks (the
		// planner's taps, or the manual window), then charge.
		if e.resPayFund(&tc.res, tc.player, tc.source, announced, tc.windowDone,
			"Activate mana abilities to "+tc.costLabel, chooseTriggeredCost, paymentOther) {
			return
		}
		e.triggeredCostAnswer([]decision.Option{{Kind: "trigger_cost_pay", Obj: tc.source}})
		return
	}
	name := "triggered ability"
	if o := e.G.Obj(tc.source); o != nil && o.Face() != nil {
		name = o.Face().Name
	}
	opts := []decision.Option{{Index: 0, Kind: "trigger_cost_pay", Obj: tc.source, Label: capitaliseFirst(tc.costLabel)},
		{Index: 1, Kind: "trigger_cost_decline", Obj: tc.source, Label: "Do not pay"}}
	if e.resPayNeedsMana(tc.player, tc.source, announced, paymentOther) {
		// Pay first (respay.go): the pool does not cover the cost yet, but an
		// untapped source can help, so "pay" is offered and funded after the
		// election -- the planner's taps, or the manual route offered beside
		// it. An energy part the payer cannot cover still keeps the
		// decline-only ask.
		if pay.EnergyPayable(e.G, tc.player, &announced) {
			routes := e.resPayOptions(tc.player, tc.source, announced, paymentOther, "trigger_cost_pay", "trigger_cost_pay_manual",
				capitaliseFirst(tc.costLabel))
			opts = []decision.Option{routes[0], {Kind: "trigger_cost_decline", Obj: tc.source, Label: "Do not pay"}}
			opts = append(opts, routes[1:]...)
		} else {
			opts = []decision.Option{{Kind: "trigger_cost_decline", Obj: tc.source, Label: "Do not pay"}}
		}
		for i := range opts {
			opts[i].Index = i
		}
		windowAsk(e, &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: 1, Max: 1,
			Prompt: name + " — " + tc.costLabel + "?", Source: tc.source, Options: opts}, chooseTriggeredCost)
		return
	}
	// A Draw-bearing cost is Priceable()==false by construction (payMana
	// cannot charge the draw), but it IS payable when every Draw component's
	// count resolves and the mana half -- if any -- is covered. The dynamic
	// Draw<X/Spec> form (Champion of Wits' Cost$ Draw<X/You>) resolves its
	// count from the source's SVar table here, at the window, so an
	// unresolvable body offers decline only. An energy-bearing cost
	// (PayEnergy<N>) is likewise unPriceable but payable when the payer's
	// energy pool covers the parts and the mana/life half is chargeable --
	// the same split the cast path's nonManaCastable makes. The ONE shared
	// gate keeps the ask and the pay arm in lockstep.
	payable := e.triggeredCostPayable(tc)
	if !payable {
		if len(tc.announcedCost().Evidence) > 0 && tc.evidenceNeed() < 0 {
			e.emit(events.Event{Kind: events.Note, Player: tc.player,
				Text: "collect evidence amount is dynamic and cannot be resolved in a triggered cost; declining"})
		}
		// An unpriceable cost (PayLife<X>, Verrak, Warped Sengir's copy
		// trigger) is a hard decline per the ParseUnlessCost convention, and
		// since the pool-coverability gate (triggeredCostManaHalfPayable) the
		// same decline-only shape covers a Priceable cost the pool cannot
		// charge either (an empty pool over Alesha's WB WB, an X announced
		// larger than the mana that can be produced): the ask is still posed
		// and the decision recorded, but "pay" is not an answerable option --
		// never a free copy through a zero-amount read, never an offered pay
		// that can only fail at the charge. Options are renumbered: an ask's
		// option Index must equal its position.
		opts = []decision.Option{{Index: 0, Kind: "trigger_cost_decline", Obj: tc.source, Label: "Do not pay"}}
	}
	windowAsk(e, &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: 1, Max: 1,
		Prompt: name + " — " + tc.costLabel + "?", Source: tc.source, Options: opts}, chooseTriggeredCost)
}

func (e *Engine) cumulativeAnswer(chosen []decision.Option) {
	cu := e.cumulative
	if cu == nil || len(chosen) == 0 {
		return
	}
	e.choosing = chooseNone
	if cu.pips.accept(chosen[0].Kind, chosen[0].Amount) {
		e.cumulativePaymentAsk()
		return
	}
	switch cumulativeAnswerCodes.Code(string(chosen[0].Kind)) {
	case cumulativeAnswerActivate:
		e.activatePaymentMana(cu.player, chosen[0].Obj, paymentDescriptor{ID: cu.source, Class: paymentCumulativeUpkeep})
		return
	case cumulativeAnswerDone:
		cu.windowDone = true
		e.cumulativePaymentAsk()
		return
	case cumulativeAnswerCumulativePay:
		if cu.action != nil {
			e.continueCumulativeAction()
			return
		}
		announced := cu.pips.fold(cu.amount)
		if !cu.res.chosen && e.resPayNeedsMana(cu.player, cu.source, announced, paymentCumulativeUpkeep) {
			cu.res.elect(chosen[0].Kind == "cumulative_pay_manual")
			e.cumulativePaymentAsk()
			return
		}
		paid, spent := false, state.Mana{}
		if announced.Priceable() {
			paid, spent = pay.PayManaCumulativeSpent(asPayer(e), cu.player, cu.source, announced, asEval(e).Conv(cu.player, cu.source, pay.SAOther))
		}
		if paid {
			noteCumulativeUpkeepPaid(e.G, cu, spent, func(proposal *events.Event) {
				e.checkTriggers(proposal, nil, 0, 0, false)
			})
			e.finishCumulative()
			return
		}
	case cumulativeAnswerCumulativeActionSac:
		for _, option := range chosen {
			if o := e.G.Obj(option.Obj); o != nil && o.Zone == state.ZBattlefield {
				pay.PaySacrificeCost(asPayer(e), []state.ObjID{o.ID})
			}
		}
		cu.actionRemaining = 0
		e.finishCumulative()
		return
	case cumulativeAnswerCumulativeActionDiscard:
		for _, option := range chosen {
			if o := e.G.Obj(option.Obj); o != nil && o.Zone == state.ZHand && o.Owner == cu.player {
				pay.PayDiscardCost(asPayer(e), []state.ObjID{o.ID}, "")
			}
		}
		cu.actionRemaining = 0
		e.finishCumulative()
		return
	case cumulativeAnswerCumulativeActionCounter:
		counter, _, _ := strings.Cut(cu.action.spec, "/")
		prevAdder := e.SetCounterAdder(cu.player)
		e.emit(events.Event{Kind: events.CounterChange, Obj: chosen[0].Obj, Counter: counter, Amount: cu.action.n})
		e.SetCounterAdder(prevAdder)
		cu.actionRemaining--
		e.continueCumulativeAction()
		return
	case cumulativeAnswerCumulativeActionControl:
		for _, option := range chosen {
			e.emit(events.Event{Kind: events.ControlChange, Obj: option.Obj, Player: cu.player})
		}
		cu.actionRemaining = 0
		e.finishCumulative()
		return
	case cumulativeAnswerCumulativeActionLife:
		e.emit(events.Event{Kind: events.LifeChange, Player: chosen[0].Player, Amount: cu.action.n})
		cu.actionRemaining--
		e.continueCumulativeAction()
		return
	case cumulativeAnswerCumulativeActionGrave:
		cu.actionOwner = chosen[0].Player
		e.cumulativeObjectDecision(cu, e.G.Zone(state.ZGraveyard, cu.actionOwner), int(cu.action.n), int(cu.action.n),
			"cumulative_action_grave_card", "Choose cards from one graveyard")
		return
	case cumulativeAnswerCumulativeActionGraveCard:
		for _, option := range chosen {
			if o := e.G.Obj(option.Obj); o != nil && o.Zone == state.ZGraveyard && o.Owner == cu.actionOwner {
				e.emit(events.Event{Kind: events.MoveZone, Obj: o.ID, From: state.ZGraveyard, To: state.ZLibrary})
			}
		}
		cu.actionRemaining--
		e.continueCumulativeAction()
		return
	}
	if pay.ExistsOnBattlefield(e.G.Obj(cu.source)) {
		pay.PaySacrificeCost(asPayer(e), []state.ObjID{cu.source})
	}
	e.finishCumulative()
}

// noteCumulativeUpkeepPaid queues trig:PayCumulativeUpkeep (Hibernation's
// End, edh-trigF) for a just-settled cumulative-upkeep payment, exactly the
// way the pay-life settlement's marked proposal reaches the trigger walk
// (interceptPayLifeProposal): the cost was paid (CR 118.5 -- a cost payment
// is not an event), so the marker is handed to the walk unlogged and is never
// part of the replay log. The marker rides state.CumulativeUpkeepPaidCounter,
// an internal one (state.InternalCounterMarker), so no ordinary counter
// trigger can match the proposal, and the proposal is never emitted, so no
// counter is ever recorded. Amount is the upkeep age paid -- the AGE count at
// the settle -- what TriggerAmount binds and what the body's
// Count$CardCounters.AGE reads back at the same object. The queue drains
// through the ordinary putTriggersOnStack boundary the answer's caller runs.
func noteCumulativeUpkeepPaid(g *state.Game, cu *cumulativeUpkeep, spent state.Mana, queue func(*events.Event)) {
	o := g.Obj(cu.source)
	if o == nil || int(cu.player) < 0 || int(cu.player) >= len(g.Players) {
		return
	}
	// Text carries the per-colour mana the payment spent (the proposal is
	// never logged), what Count$TriggeredPayingMana reads back.
	proposal := events.Event{Kind: events.CounterChange, Obj: cu.source, Player: cu.player,
		Counter: state.CumulativeUpkeepPaidCounter, Amount: o.Counter("AGE"),
		Text: events.ManaColorSpentText(spent)}
	queue(&proposal)
}

func (e *Engine) finishCumulative() {
	cu := e.cumulative
	e.cumulative = nil
	e.choosing = chooseNone
	if cu == nil {
		return
	}
	e.finishResumption(cu.stackObj)
	e.emit(events.Event{Kind: events.Priority, Player: e.G.Active})
}

func (e *Engine) triggeredCostAnswer(chosen []decision.Option) {
	tc := e.triggerCost
	if tc == nil {
		return
	}
	e.choosing = chooseNone
	advanceBlight := func() {
		for tc.blightIdx < len(tc.amount.Blight) {
			candidates := pay.BlightCandidates(asPayer(e), tc.player, tc.source)
			if len(candidates) == 0 {
				e.triggeredCostDecline(tc)
				return
			}
			if len(candidates) == 1 {
				tc.blights = append(tc.blights, candidates[0])
				tc.blightIdx++
				continue
			}
			name := "triggered ability"
			if o := e.G.Obj(tc.source); o != nil && o.Face() != nil {
				name = o.Face().Name
			}
			d := &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: 1, Max: 1,
				Prompt: name + " — choose a creature to blight", Source: tc.source}
			for _, id := range candidates {
				d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "trigger_cost_blight", Obj: id, Label: e.targetName(id)})
			}
			windowAsk(e, d, chooseTriggeredCost)
			return
		}
		e.advanceTriggeredMandatory(tc)
	}
	if len(chosen) == 0 {
		// The empty answer of the Min-0 tap election (the dynamic tapXType
		// window) is the decline: tapping nothing pays nothing. A Min-0 KChoose
		// elsewhere (Dig's take-none) answers the same way, and the guard this
		// branch replaces would have dropped the answer and wedged the window.
		e.triggeredCostDecline(tc)
		return
	}
	switch triggeredCostAnswerCodes.Code(string(chosen[0].Kind)) {
	case triggeredCostAnswerActivate:
		e.activatePaymentMana(tc.player, chosen[0].Obj, paymentDescriptor{ID: tc.source, Class: paymentOther})
		return
	case triggeredCostAnswerDone:
		tc.windowDone = true
		e.triggeredCostPaymentAsk()
		return
	case triggeredCostAnswerTriggerCostTap:
		e.triggeredTapAnswer(tc, chosen)
		return
	case triggeredCostAnswerTriggerCostBlight:
		if len(chosen) != 1 || tc.blightIdx >= len(tc.amount.Blight) {
			e.triggeredCostDecline(tc)
			return
		}
		for _, candidate := range pay.BlightCandidates(asPayer(e), tc.player, tc.source) {
			if candidate == chosen[0].Obj {
				tc.blights = append(tc.blights, candidate)
				tc.blightIdx++
				advanceBlight()
				return
			}
		}
		e.triggeredCostDecline(tc)
		return
	case triggeredCostAnswerTriggerCostX:
		if tc.numTimes.active && !tc.numTimes.done {
			// The NumTimes announcement's answer: zero repetitions pays
			// nothing and is the decline; n >= 1 folds the cost to n copies
			// of the unit and re-opens the payment ask on it.
			n := 0
			if len(chosen) > 0 {
				n = chosen[0].Amount
			}
			tc.numTimes.done = true
			if n <= 0 {
				e.triggeredCostDecline(tc)
				return
			}
			tc.amount = tc.numTimes.times(int32(n))
			tc.costLabel = costPhrase(tc.amount)
			tc.xPaid = int32(n)
			e.triggeredCostPaymentAsk()
			return
		}
		// The X announcement's answer (the payer-chooses fold): the chosen
		// value folds into the cost and the payment ask re-opens, now pricing
		// the folded cost -- CR 601.2b's announce-then-activate ordering. The
		// answer cannot name an unoffered value (Decision.Validate clamps to
		// the offered indices); a chosen value the settle then cannot actually
		// pay ends in the decline at the pay arm, never a wedge.
		x := int32(0)
		if len(chosen) > 0 {
			x = int32(chosen[0].Amount)
		}
		tc.amount = foldCostX(tc.amount, x)
		tc.costLabel = costPhrase(tc.amount)
		tc.xPaid = x
		e.triggeredCostPaymentAsk()
		return
	case triggeredCostAnswerTriggerCostAmong:
		// The permanent pick of one unit of a filtered counter-removal part.
		tc.counterObjs = append(tc.counterObjs, chosen[0].Obj)
		e.triggeredCostAnswer([]decision.Option{{Kind: "trigger_cost_pay", Obj: tc.source}})
		return
	case triggeredCostAnswerTriggerCostCounter:
		// The counter-kind pick of an "Any" SubCounter unit: record it and
		// re-enter the pay arm, which asks for the next unit or settles.
		tc.counterPicks = append(tc.counterPicks, chosen[0].Counter)
		e.triggeredCostAnswer([]decision.Option{{Kind: "trigger_cost_pay", Obj: tc.source}})
		return
	case triggeredCostAnswerForageExile:
		// The forage election's exile arm: record it (forageFood stays zero)
		// and re-enter the pay arm, which settles.
		e.triggeredCostAnswer([]decision.Option{{Kind: "trigger_cost_pay", Obj: tc.source}})
		return
	case triggeredCostAnswerForageFood:
		// The forage election's Food arm: the named Food must still be a
		// live candidate; record the pick and re-enter the pay arm, which
		// settles. Anything else is the decline, with nothing yet moved to
		// un-pay.
		foods := pay.CostCandidates(asPayer(e), tc.player, tc.source, state.ZBattlefield, "Food.YouCtrl", false, false)
		if !tc.forageDone || !slices.Contains(foods, chosen[0].Obj) {
			e.triggeredCostDecline(tc)
			return
		}
		tc.forageFood = chosen[0].Obj
		e.triggeredCostAnswer([]decision.Option{{Kind: "trigger_cost_pay", Obj: tc.source}})
		return
	case triggeredCostAnswerBeholdcost:
		// The behold pick (trigger_cost_behold.go): record it and re-enter
		// the pay arm, which asks for the next part or settles.
		if !tc.beholdAnswer(e, chosen) {
			e.triggeredCostDecline(tc)
			return
		}
		e.triggeredCostAnswer([]decision.Option{{Kind: "trigger_cost_pay", Obj: tc.source}})
		return
	case triggeredCostAnswerPayPip:
		// A flexible-pip announcement answer (the cast flow's own pay_W
		// family): record the face the payer elected and advance to the next
		// pip, then re-open the payment ask. A hybrid, twobrid or Phyrexian
		// pip paid with pool mana, a Phyrexian face paid with two life, and a
		// monocolour hybrid's generic face all share the one accumulator
		// (pipAnnounce.accept), so this window, Echo and cumulative upkeep
		// answer identically and a replay records the same choice shape.
		var amount int
		if len(chosen) > 0 {
			amount = chosen[0].Amount
		}
		tc.pips.accept(chosen[0].Kind, amount)
		e.triggeredCostPaymentAsk()
		return
	}
	payArm := chosen[0].Kind == "trigger_cost_pay" || chosen[0].Kind == "trigger_cost_pay_manual"
	if payArm && !tc.res.chosen && e.resPayNeedsMana(tc.player, tc.source, tc.announcedCost(), paymentOther) {
		// The pay election on a cost the pool does not cover yet: fund it
		// first (respay.go). The re-entered ask funds and then charges.
		tc.res.elect(chosen[0].Kind == "trigger_cost_pay_manual")
		e.triggeredCostPaymentAsk()
		return
	}
	paid := false
	if payArm {
		// The announced cost: every hybrid/Phyrexian pip is folded to the face
		// the payer elected, so the mana half the gates priced and the pay arm
		// charges is exactly the cost triggeredCostPayable proved. A cost with
		// no announcement pip returns amount unchanged.
		announced := tc.announcedCost()
		if announced.Forage {
			// The forage cost (trigger_cost_forage.go): pose the either-or
			// election (a real KChoose when both arms are live, the
			// single-arm cases deterministic), then settle. The gate offered
			// "pay" only when the election was payable, and the window is
			// synchronous, so the settle's re-proof never fails mid-payment.
			if tc.forageElectionAsk(e) {
				return
			}
			paid = tc.forageSettle(e, announced)
		} else if len(announced.Behold) > 0 {
			// The behold cost: pick the beheld objects (unasked when a part's
			// candidates are exactly its count), then settle.
			if tc.beholdAsk(e, announced) {
				return
			}
			paid = tc.beholdSettle(e, announced)
		} else if len(announced.SubCounter) > 0 {
			// The counter-removal cost: pick the kind of every "Any" unit
			// (an ask only when more than one kind is left), then settle.
			if tc.subCounterKindAsk(e, announced) {
				return
			}
			paid = tc.subCounterSettle(e, announced)
		} else if len(announced.Sac)+len(announced.Discard)+len(announced.Exile)+len(announced.MoveToGrave)+len(announced.Return) > 0 || len(announced.Evidence) > 0 || len(announced.Blight) > 0 {
			// The settleable-component cost: the election is
			// "pay"; walk the components (the mandatory walk's picks -- a
			// real KChoose where a choice exists, the Hand/Random discard
			// specials without one) and settle. The walk ends in
			// settleTriggeredMandatory, which charges the stripped mana half,
			// emits the component events, executes the draws and resumes the
			// body. The gate offered "pay" only when every part was payable,
			// and the window is synchronous -- no priority pass runs between
			// its asks -- so a part the walk finds unpayable is the decline,
			// with nothing yet moved to un-pay.
			if len(announced.Blight) > 0 {
				advanceBlight()
			} else {
				e.advanceTriggeredMandatory(tc)
			}
			return
		} else if len(announced.Draw) > 0 {
			// The Draw-bearing cost: resolve every count (source SVar for the
			// dynamic form), charge the mana half, then draw. The window's ask
			// offered "pay" only when this resolution succeeds, so the pay
			// answer is never a partial payment. Any energy part is charged by
			// the shared helper beside the mana (payMana ignores Energy).
			draws, ok := e.triggeredCostDrawCounts(tc)
			if ok && pay.PayManaConv(asPayer(e), tc.player, announced.WithoutEnergy(), asEval(e).Conv(tc.player, tc.source, pay.SAOther)) {
				paid = true
				pay.ChargeEnergyCost(asPayer(e), tc.player, tc.amount, tc.xPaid)
				for i, part := range announced.Draw {
					if drawer, ok := pay.CastFlowDrawPlayer(part.Spec, tc.player); ok {
						for n := int32(0); n < draws[i]; n++ {
							e.drawCostCard(drawer)
						}
					}
				}
			}
		} else {
			// The mana/life half is charged by payManaConv; any energy part is
			// charged by the shared chargeEnergyCost helper (payMana ignores
			// Energy). The gate offered "pay" only when both halves were
			// covered, so a paid answer is never a partial payment.
			lower := announced.WithoutEnergy()
			paid = lower.Priceable() &&
				pay.PayManaConv(asPayer(e), tc.player, lower, asEval(e).Conv(tc.player, tc.source, pay.SAOther))
			if paid {
				pay.ChargeEnergyCost(asPayer(e), tc.player, tc.amount, tc.xPaid)
			}
		}
	}
	rp := tc.resume
	e.triggerCost = nil
	if paid {
		// The X fold's binding: the announced (or fixed) value rides the
		// frame into the body, the same channel the dyn-tap election's count
		// takes (rp.tapPaidX). The body's Count$xPaid then reads THIS
		// payment, not the source permanent's cast-time X.
		if tc.xDone || tc.xPaid != 0 {
			// An announced X of 0 binds too: the body reads the amount its
			// controller paid, not the causing permanent's X (CR 107.3m).
			rp.winPaidX, rp.winXBound = tc.xPaid, true
		}
		rp.kind = "effect_paid"
		e.resumeResolution(rp, nil)
		return
	}
	e.triggeredCostDecline(tc)
}

// triggeredCostDecline completes a declined window: the body never runs, and
// the continuation is the outer frame when one is parked or the plain
// resolution completion (the tail the decline option's answer has always
// taken).
func (e *Engine) triggeredCostDecline(tc *triggeredEffectCost) {
	rp := tc.resume
	e.triggerCost = nil
	e.finishResumption(rp.obj)
	e.emit(events.Event{Kind: events.Priority, Player: e.G.Active})
}

// triggeredMandatoryParts is the flat, ordered list of choice-bearing
// components a settle walks: every Sac part, then every Exile part, then
// every ExiledMoveToGrave part, then every Discard part, then every Return
// part. The order is deterministic (the cost grammar's own order, extended with
// Discard and Return last) so a replay settles the same picks in the same
// sequence. The mandatory walk only ever carries Sac/Exile
// (mandatorySettleShape); the Discard, MoveToGrave and Return ranges serve the
// optional window's pay arm, which walks the same list after the pay election.
func triggeredMandatoryParts(c Cost) []CostPart {
	parts := make([]CostPart, 0, len(c.Sac)+len(c.Exile)+len(c.MoveToGrave)+len(c.Discard)+len(c.Return))
	parts = append(parts, c.Sac...)
	parts = append(parts, c.Exile...)
	parts = append(parts, c.MoveToGrave...)
	parts = append(parts, c.Discard...)
	parts = append(parts, c.Return...)
	return parts
}

// triggeredMandatoryZone is the zone a mandatory component's candidates
// come from. A Sac part is always the battlefield; an Exile part carries its
// own Zone (ZBattlefield for the bare Exile<N/Spec> token -- Dalek
// Intensive Care's shape -- ZHand/ZGraveyard for the ExileFrom* heads), with
// the zero value defaulting to hand, exactly as exAsk reads it.
func triggeredMandatoryZone(part CostPart, isSac bool) state.Zone {
	if isSac {
		return state.ZBattlefield
	}
	if part.Zone == 0 {
		return state.ZHand
	}
	return part.Zone
}

// triggeredMandatoryCandidates returns the still-available objects that can
// pay one component: the battlefield permanents a Sac part names (never one
// a CantSacrifice restriction blocks, and never a source that has left the
// battlefield), the zone's cards an Exile part names, or the hand cards a
// Discard part names (through the cast flow's discardCandidates, so the
// Hand all-candidates and Random seeded-selection specials read identically
// there), deduped against every component already settled so one object
// cannot pay twice.
func (e *Engine) triggeredMandatoryCandidates(tc *triggeredEffectCost, idx int, part CostPart) []state.ObjID {
	return e.triggeredMandatoryCandidatesWith(tc, idx, part, nil)
}

// triggeredMandatoryCandidatesWith is triggeredMandatoryCandidates with an
// EXTRA reservation set merged in beside the window's own component lists --
// the offer-side gate uses it to reserve candidates ACROSS parts (two parts
// over one shared pool must be payable together, not each in isolation),
// while the settle walk passes nil and reserves through tc's lists alone.
func (e *Engine) triggeredMandatoryCandidatesWith(tc *triggeredEffectCost, idx int, part CostPart, extra map[state.ObjID]bool) []state.ObjID {
	isSac := idx < len(tc.amount.Sac)
	isReturn := triggeredPartIsReturn(tc.amount, idx)
	used := make(map[state.ObjID]bool, len(tc.sacs)+len(tc.exiles)+len(tc.discards))
	for _, id := range tc.sacs {
		used[id] = true
	}
	for _, id := range tc.exiles {
		used[id] = true
	}
	for _, id := range tc.discards {
		used[id] = true
	}
	for _, id := range tc.moveGraves {
		used[id] = true
	}
	for _, id := range tc.returns {
		used[id] = true
	}
	for id := range extra {
		used[id] = true
	}
	if triggeredPartIsDiscard(tc.amount, idx) {
		return pay.DiscardCandidates(asPayer(e), tc.player, tc.source, part, false, used)
	}
	if triggeredPartIsMoveToGrave(tc.amount, idx) {
		// An ExiledMoveToGrave part's candidates come from EVERY player's
		// exile zone (exiled cards live in their OWNER's exile zone --
		// engine/events/apply.go's zoneOwner), not tc.player's own.
		return pay.MoveToGraveCandidates(asPayer(e), tc.player, tc.source, part.Spec, used)
	}
	zone := triggeredMandatoryZone(part, isSac || isReturn)
	spec := part.Spec
	if isSac || isReturn {
		// NICKNAME is the same bare self-reference as CARDNAME.
		spec = pay.SacrificeMatchSpec(spec)
	}
	// The Exile-All shape names the WHOLE zone rather than a card filter
	// (ExileFromHand<1/All>, Herigast's "exile your hand"): every card the
	// zone still holds is a candidate, so the spec is never consulted. This
	// is the one home for candidate collection -- the offer gate and the
	// settle walk both read it -- so the whole-zone reading cannot diverge
	// between them.
	wholeZone := !isSac && !isReturn && !triggeredPartIsDiscard(tc.amount, idx) && isWholeZoneExileSpec(spec)
	// The window's trigger context rides the spec evaluation, so a
	// cost spec naming a trigger referent (Card.TriggeredNewCard -- the
	// "you may exile it" family) resolves the card the triggering event
	// captured. A zero context is the filter's fail-closed default.
	sc := e.withNames(effects.NewSpecContext(tc.player, tc.specSource(e)))
	sc.TriggerContext = tc.trig
	var out []state.ObjID
	for _, id := range pay.ExileZoneCards(e.G, zone, tc.player, part) {
		if used[id] {
			continue
		}
		if isSac && e.sacrificeBlockedForCost(id, pay.CostCauseTriggered) {
			// The window's cost components are demanded by the RESOLVING
			// triggered ability (a `Cost$ Mandatory Sac<...>` body),
			// so the cause is costCauseTriggered.
			continue
		}
		// A bound Referent (a granted trigger's OriginalHost) is the one
		// object the part names; the spec is not a filter then.
		if wholeZone || (part.Referent != 0 && id == part.Referent) ||
			(part.Referent == 0 && e.matchesSpec(spec, id, sc)) {
			out = append(out, id)
		}
	}
	return out
}

// triggeredPartIsDiscard reports whether the component at flat index idx of
// c's triggeredMandatoryParts list is a Discard part (the range after Sac,
// Exile and MoveToGrave).
func triggeredPartIsDiscard(c Cost, idx int) bool {
	n := len(c.Sac) + len(c.Exile) + len(c.MoveToGrave)
	return idx >= n && idx < n+len(c.Discard)
}

// triggeredPartIsReturn reports whether the component at flat index idx of
// c's triggeredMandatoryParts list is a Return part (the list's last range).
func triggeredPartIsReturn(c Cost, idx int) bool {
	return idx >= len(c.Sac)+len(c.Exile)+len(c.MoveToGrave)+len(c.Discard)
}

// triggeredPartIsExile reports whether the component at flat index idx of
// c's triggeredMandatoryParts list is an Exile part (the list's second
// range, after Sac and before MoveToGrave).
func triggeredPartIsExile(c Cost, idx int) bool {
	return idx >= len(c.Sac) && idx < len(c.Sac)+len(c.Exile)
}

// triggeredPartIsMoveToGrave reports whether the component at flat index idx
// of c's triggeredMandatoryParts list is an ExiledMoveToGrave part (the
// list's third range, after Sac and Exile).
func triggeredPartIsMoveToGrave(c Cost, idx int) bool {
	return idx >= len(c.Sac)+len(c.Exile) && idx < len(c.Sac)+len(c.Exile)+len(c.MoveToGrave)
}

// recordTriggeredMandatoryPick appends one settled component's picks to the
// window's reservation lists.
func (tc *triggeredEffectCost) recordMandatoryPick(idx int, ids []state.ObjID) {
	switch {
	case idx < len(tc.amount.Sac):
		tc.sacs = append(tc.sacs, ids...)
	case idx < len(tc.amount.Sac)+len(tc.amount.Exile):
		tc.exiles = append(tc.exiles, ids...)
	case idx < len(tc.amount.Sac)+len(tc.amount.Exile)+len(tc.amount.MoveToGrave):
		tc.moveGraves = append(tc.moveGraves, ids...)
	case triggeredPartIsReturn(tc.amount, idx):
		tc.returns = append(tc.returns, ids...)
	default:
		tc.discards = append(tc.discards, ids...)
	}
}

// advanceTriggeredMandatory settles every component of a cost in order: a
// component with an exact-candidate count records its picks without a
// decision (a decision nobody could answer differently is never emitted),
// a component with a genuine choice poses a real KChoose, and a component
// that cannot be paid at all skips the parked body. No pay/decline election
// is ever posed HERE -- for a mandatory cost there is no "may" (the window's
// pay election, where one exists, was answered before this walk started),
// and a Hand-spec Discard pays the whole hand and a Random-spec Discard pays
// seeded picks without ever asking (the cast flow's discardAsk specials).
func (e *Engine) advanceTriggeredMandatory(tc *triggeredEffectCost) {
	parts := triggeredMandatoryParts(tc.amount)
	for tc.part < len(parts) {
		part := parts[tc.part]
		isSac := tc.part < len(tc.amount.Sac)
		isDiscard := triggeredPartIsDiscard(tc.amount, tc.part)
		eligible := e.triggeredMandatoryCandidates(tc, tc.part, part)
		if triggeredPartIsExile(tc.amount, tc.part) && isWholeZoneExileSpec(part.Spec) {
			// Forge's "exile your whole zone" shape (ExileFromHand<1/All>):
			// every available card in the part's zone pays, whatever count the
			// token spells (the corpus writes the ignored count as 1). The
			// offer gate already refused the window when fewer than part.N
			// candidates existed, so eligible is the whole zone here.
			tc.recordMandatoryPick(tc.part, eligible)
			tc.part++
			continue
		}
		if isDiscard && strings.EqualFold(part.Spec, "Hand") {
			// Forge's "discard your hand" shape: every hand card pays,
			// whatever count the token spells (the corpus writes the ignored
			// count as both 0 and 1).
			tc.recordMandatoryPick(tc.part, eligible)
			tc.part++
			continue
		}
		if isDiscard && strings.EqualFold(part.Spec, "Random") {
			// A Random discard is a selection method, never a choice: the
			// seeded picks the cast flow's discardAsk takes.
			picks := make([]state.ObjID, 0, part.N)
			for i := int32(0); i < part.N && len(eligible) > 0; i++ {
				pick := e.Rand(len(eligible))
				picks = append(picks, eligible[pick])
				eligible = append(eligible[:pick], eligible[pick+1:]...)
			}
			tc.recordMandatoryPick(tc.part, picks)
			tc.part++
			continue
		}
		if int32(len(eligible)) < part.N {
			// A component that cannot be fully paid skips the body; nothing
			// has moved yet (the settle emits every event only at the end),
			// so the skip leaves the board untouched.
			e.triggeredCostDecline(tc)
			return
		}
		if int32(len(eligible)) == part.N {
			tc.recordMandatoryPick(tc.part, eligible)
			tc.part++
			continue
		}
		name := "triggered ability"
		if o := e.G.Obj(tc.source); o != nil && o.Face() != nil {
			name = o.Face().Name
		}
		kind, noun := "sacrifice", "permanent(s)"
		switch {
		case isDiscard:
			kind, noun = "discard", "card(s)"
		case triggeredPartIsMoveToGrave(tc.amount, tc.part):
			kind, noun = "graveyard_cost", "card(s)"
		case triggeredPartIsReturn(tc.amount, tc.part):
			kind, noun = "returncost", "permanent(s)"
		case !isSac:
			kind, noun = "exile_cost", "card(s)"
		}
		d := &decision.Decision{Player: tc.player, Kind: decision.KChoose,
			Min: int(part.N), Max: int(part.N), Source: tc.source,
			Prompt: name + " — choose " + strconv.FormatInt(int64(part.N), 10) + " " + noun + " to " + kind}
		if len(tc.amount.Evidence) > 0 && triggeredMandatoryZone(part, isSac) == state.ZGraveyard {
			// Every offered N-card combination must leave enough mana value
			// for evidence. Filtering individual options is insufficient when
			// N > 1: two individually safe cards can jointly consume the only
			// evidence-enabling cards.
			eligible = evidenceSafeComponentOptions(e.G, tc.player, eligible, int(part.N),
				tc.evidenceNeed(), tc.reservedComponents())
		}
		for _, id := range eligible {
			label := e.targetName(id)
			d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: kind, Obj: id, Label: label})
		}
		windowAsk(e, d, chooseTriggeredMandatory)
		return
	}
	if len(tc.amount.Evidence) > 0 {
		// The collect-evidence stage runs after every component part. The
		// stage poses a real selection (or records the whole list when no
		// choice exists), then resumes the parked body through the settle.
		tc.evidenceStage(e)
		return
	}
	e.settleTriggeredMandatory(tc)
}

// triggeredMandatoryAnswer validates one answered pick against the current
// board and advances the walk (the unless-pay re-validation discipline).
func (e *Engine) triggeredMandatoryAnswer(chosen []decision.Option) {
	tc := e.triggerCost
	if tc == nil {
		return
	}
	e.choosing = chooseNone
	parts := triggeredMandatoryParts(tc.amount)
	if tc.part >= len(parts) {
		// The component walk is complete; the only stage left is the
		// collect-evidence selection (posed through this same flow).
		if len(tc.amount.Evidence) > 0 && !tc.evidenceSettled {
			tc.answerEvidenceStage(e, chosen)
		}
		return
	}
	part := parts[tc.part]
	ids := make([]state.ObjID, 0, len(chosen))
	for _, o := range chosen {
		if o.Obj != 0 {
			ids = append(ids, o.Obj)
		}
	}
	eligible := e.triggeredMandatoryCandidates(tc, tc.part, part)
	allowed := make(map[state.ObjID]bool, len(eligible))
	for _, id := range eligible {
		allowed[id] = true
	}
	if int32(len(ids)) != part.N {
		e.triggeredCostDecline(tc)
		return
	}
	for _, id := range ids {
		if !allowed[id] {
			e.triggeredCostDecline(tc)
			return
		}
	}
	if len(tc.amount.Evidence) > 0 && triggeredMandatoryZone(part, tc.part < len(tc.amount.Sac)) == state.ZGraveyard {
		reserved := tc.reservedComponents()
		if reserved == nil {
			reserved = make(map[state.ObjID]bool, len(ids))
		}
		for _, id := range ids {
			reserved[id] = true
		}
		if !evidenceCanReach(e.G, tc.player, tc.evidenceNeed(), reserved) {
			e.advanceTriggeredMandatory(tc)
			return
		}
	}
	tc.recordMandatoryPick(tc.part, ids)
	tc.part++
	e.advanceTriggeredMandatory(tc)
}

// settleTriggeredMandatory finishes a fully settled cost: the mana half (if
// any) is charged, each picked object leaves its zone by the correct event
// (events.Sacrifice for a Sac part, a MoveZone to exile for an Exile part,
// events.DiscardCost for a Discard part -- the cast flow's provenance
// marker, so discard triggers and the CardsDiscardedThisTurn count see cost
// discards), the cost's own Draw components draw (the pay arm's draw half),
// and the parked body resumes. The mana charge is a totality guard -- the
// gates armed this window only when the mana half was chargeable, but a
// board that changed under the walk could in principle leave it uncovered,
// in which case the body is skipped rather than half paid.
func (e *Engine) settleTriggeredMandatory(tc *triggeredEffectCost) {
	stripped := tc.announcedCost()
	stripped.Sac, stripped.Discard, stripped.Exile, stripped.Draw, stripped.Blight = nil, nil, nil, nil, nil
	stripped.MoveToGrave, stripped.Return = nil, nil
	stripped.Evidence = nil
	if (stripped.HasManaPayment() || stripped.Life > 0) &&
		!pay.PayManaConv(asPayer(e), tc.player, stripped.WithoutEnergy(), asEval(e).Conv(tc.player, tc.source, pay.SAOther)) {
		e.triggeredCostDecline(tc)
		return
	}
	// The energy half of the component cost (payMana ignores Energy parts):
	// the gate already confirmed the payer covers it (triggeredCostPayable).
	pay.ChargeEnergyCost(asPayer(e), tc.player, tc.amount, tc.xPaid)
	rp := tc.resume
	e.triggerCost = nil
	e.choosing = chooseNone
	// Capture each settled sacrifice's LKI before the Sacrifice/MoveZone
	// events clear its counters, keyed by the stack object the parked body
	// resumes on. resumeResolution rebuilds the body's Ctx from
	// e.sacrificedLKI[rp.obj] (the same channel the cast flow's cost
	// sacrifices use), so a Cost$-bearing triggered body that reads
	// Sacrificed$CardPower/CardToughness/CardManaCost prices what THIS
	// window just sacrificed instead of an empty list (Rhovanion Rampager).
	// Blight is paid on a creature while it is still on the battlefield.
	// A cost can select the same creature for Blight and a zone-changing
	// component, so place its counters before settling sacrifices/exiles.
	e.emitBlightCostCounters(tc.blights, &tc.amount, tc.xPaid)
	// The blighted creatures are this body's "CounterPut" paid list (the
	// castCounterPut discipline): `Defined$ CounterPutCards` reads them.
	if len(tc.blights) > 0 {
		if e.castCounterPut == nil {
			e.castCounterPut = make(map[state.ObjID][]state.ObjID)
		}
		e.castCounterPut[rp.obj] = append(e.castCounterPut[rp.obj], tc.blights...)
	}
	var sacrificedLKI []state.SacrificedInfo
	var liveSacs []state.ObjID
	for _, id := range tc.sacs {
		if o := e.G.Obj(id); o != nil && o.Zone == state.ZBattlefield {
			sacrificedLKI = append(sacrificedLKI, effects.SacrificedLKI(e, id))
			liveSacs = append(liveSacs, id)
		}
	}
	if len(sacrificedLKI) > 0 {
		if e.sacrificedLKI == nil {
			e.sacrificedLKI = make(map[state.ObjID][]state.SacrificedInfo)
		}
		e.sacrificedLKI[rp.obj] = append(e.sacrificedLKI[rp.obj], sacrificedLKI...)
	}
	// One sacrifice action and, for several permanents, one simultaneous
	// departure (CR 701.21a, 610.3d): see emitSacrifices.
	e.emitSacrifices(liveSacs)
	// The cost's exiled cards are this body's "Exiled" paid list (the
	// castExiled discipline): `Defined$ ExiledCards` reads them (CR 118.12,
	// 603.4 -- Lamplight Phoenix returns the card its own cost exiled).
	if len(tc.exiles) > 0 {
		if e.castExiled == nil {
			e.castExiled = make(map[state.ObjID][]state.ObjID)
		}
		e.castExiled[rp.obj] = append(e.castExiled[rp.obj], tc.exiles...)
	}
	for _, id := range tc.exiles {
		if o := e.G.Obj(id); o != nil {
			e.emit(events.Event{Kind: events.MoveZone, Obj: id, From: o.Zone, To: state.ZExile, Text: "exiled as a cost"})
		}
	}
	// The collect-evidence picks (CR 701.30b) leave the graveyard for
	// exile carrying the canonical evidence marker -- emitted AFTER the
	// generic Exile parts so Lamplight Phoenix's `ExileAnyGrave<1/...>
	// CollectEvidence<4>` pays its exile first, then collects evidence.
	for _, id := range tc.evidence {
		if o := e.G.Obj(id); o != nil {
			e.emit(events.EvidenceCost(id))
		}
	}
	if len(tc.evidence) > 0 {
		e.emit(events.Event{Kind: events.CollectEvidenceAction, Player: tc.player})
	}
	for _, id := range tc.moveGraves {
		if o := e.G.Obj(id); o != nil {
			e.emit(events.Event{Kind: events.MoveZone, Obj: id, From: o.Zone, To: state.ZGraveyard, Text: "moved to its owner's graveyard as a cost"})
		}
	}
	for _, id := range tc.returns {
		if o := e.G.Obj(id); o != nil {
			e.emit(events.ReturnCost(id, o.Zone))
		}
	}
	// The settled discards are this body's "Discarded" paid list (the
	// castDiscarded discipline): `Discarded$<X>` reads them. Recorded before
	// the pay so the body, resumed after it, sees them.
	if len(tc.discards) > 0 {
		if e.castDiscarded == nil {
			e.castDiscarded = make(map[state.ObjID][]state.ObjID)
		}
		e.castDiscarded[rp.obj] = append(e.castDiscarded[rp.obj], tc.discards...)
	}
	pay.PayDiscardCost(asPayer(e), tc.discards, "")
	// The cost's own Draw components (the pay arm's draw half -- Ambergris'
	// "discard your hand. If you do, draw two cards"). The pay gate resolved
	// every count before offering "pay", so the belt-and-braces re-resolution
	// here failing is the decline: nothing to un-pay, the component events
	// above are the payment and the body never runs.
	if len(tc.amount.Draw) > 0 {
		draws, ok := e.triggeredCostDrawCounts(tc)
		if ok {
			for i, part := range tc.amount.Draw {
				if drawer, hasDrawer := pay.CastFlowDrawPlayer(part.Spec, tc.player); hasDrawer {
					for n := int32(0); n < draws[i]; n++ {
						e.drawCostCard(drawer)
					}
				}
			}
		}
		if !ok {
			e.triggeredCostDecline(tc)
			return
		}
	}
	// The announced X (the evidence fold) binds into the body exactly like
	// the pay arm's fold does.
	if tc.xDone || tc.xPaid != 0 {
		rp.winPaidX, rp.winXBound = tc.xPaid, true
	}
	rp.kind = "effect_paid"
	e.resumeResolution(rp, nil)
}

// nextDynTapPart returns the next unsettled dynamic tapXType part of the
// window's cost.
func (e *Engine) nextDynTapPart(tc *triggeredEffectCost) (CostPart, bool) {
	dyn := dynTapParts(tc.amount)
	if tc.tapIdx >= len(dyn) {
		return CostPart{}, false
	}
	return dyn[tc.tapIdx], true
}

// triggeredTapAsk poses one dynamic tapXType part's tap election: a KChoose
// over the untapped permanents matching the part's spec, Min 0 (the empty
// answer is the decline), Max the candidate count. An X-form part's answered
// count is the cost's announced {X} (engine/rules/mana.go's dynTapCost doc); the
// body the window then runs reads it through the resume point (rp.tapPaidX).
func (e *Engine) triggeredTapAsk(tc *triggeredEffectCost, part CostPart) {
	candidates := pay.CostCandidates(asPayer(e), tc.player, tc.specSource(e), state.ZBattlefield, part.Spec, false, true)
	if len(candidates) == 0 {
		// No eligible permanent: an X-form election could only announce 0 and
		// an Any-form part is not payable at all -- both are the decline, and
		// a decision nobody could answer differently is never emitted (the
		// strict-supersets convention).
		e.triggeredCostDecline(tc)
		return
	}
	name := "triggered ability"
	if o := e.G.Obj(tc.source); o != nil && o.Face() != nil {
		name = o.Face().Name
	}
	d := &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: 0, Max: len(candidates),
		Prompt: name + " — " + tc.costLabel, Source: tc.source}
	for _, id := range candidates {
		d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "trigger_cost_tap", Obj: id, Label: e.targetName(id)})
	}
	windowAsk(e, d, chooseTriggeredCost)
}

// triggeredTapAnswer settles one tap election: the chosen permanents tap
// (the Tap events every other cost tap takes), and when every dynamic part
// of the cost has settled the window's payment is complete and the parked
// body resumes with the X-form count bound. The window is synchronous -- no
// priority pass runs between its asks -- so the chosen objects cannot have
// moved; the zone guard is the same read the cumulative actions take.
func (e *Engine) triggeredTapAnswer(tc *triggeredEffectCost, chosen []decision.Option) {
	if len(dynTapParts(tc.amount)) == 0 {
		if tc.tapIdx >= len(tc.amount.TapPermanent) || len(chosen) == 0 {
			return
		}
		for _, option := range chosen {
			if o := e.G.Obj(option.Obj); o != nil && o.Zone == state.ZBattlefield && !o.Tapped {
				e.emit(events.Event{Kind: events.Tap, Obj: o.ID, Text: "tapped as a cost"})
			}
		}
		tc.tapIdx++
		if tc.tapIdx < len(tc.amount.TapPermanent) {
			e.triggeredCostPaymentAsk()
			return
		}
		rp := tc.resume
		e.triggerCost = nil
		rp.kind = "effect_paid"
		e.resumeResolution(rp, nil)
		return
	}
	dyn := dynTapParts(tc.amount)
	idx := tc.tapIdx
	if idx >= len(dyn) {
		return
	}
	part := dyn[idx]
	for _, o := range chosen {
		if ob := e.G.Obj(o.Obj); ob != nil && ob.Zone == state.ZBattlefield {
			e.emit(events.Event{Kind: events.Tap, Obj: o.Obj, Text: "tapped as a cost"})
		}
	}
	rp := tc.resume
	paidX := int32(0)
	if part.Dyn == "X" {
		paidX = int32(len(chosen))
	}
	tc.tapIdx++
	if tc.tapIdx < len(dyn) {
		e.triggeredCostPaymentAsk()
		return
	}
	e.triggerCost = nil
	if paidX != 0 {
		rp.tapPaidX = paidX
	}
	rp.kind = "effect_paid"
	e.resumeResolution(rp, nil)
}

func init() {
	effects.RegisterNonAPI("kw:Cumulative upkeep", "stat:UntapOtherPlayer")
}

type parseCumulativeActionCode uint16

const (
	parseCumulativeActionSacOrDiscard parseCumulativeActionCode = iota + 1
	parseCumulativeActionAddCounter
	parseCumulativeActionAddMana
	parseCumulativeActionDraw
	parseCumulativeActionExileFromTop
	parseCumulativeActionFlipCoin
	parseCumulativeActionGainControl
	parseCumulativeActionGainLife
	parseCumulativeActionPutCardToLibFromSameGrave
)

var parseCumulativeActionCodes = state.NewStrCodes(
	state.StrEntry[parseCumulativeActionCode]{Key: "Sac", Val: parseCumulativeActionSacOrDiscard},
	state.StrEntry[parseCumulativeActionCode]{Key: "Discard", Val: parseCumulativeActionSacOrDiscard},
	state.StrEntry[parseCumulativeActionCode]{Key: "AddCounter", Val: parseCumulativeActionAddCounter},
	state.StrEntry[parseCumulativeActionCode]{Key: "AddMana", Val: parseCumulativeActionAddMana},
	state.StrEntry[parseCumulativeActionCode]{Key: "Draw", Val: parseCumulativeActionDraw},
	state.StrEntry[parseCumulativeActionCode]{Key: "ExileFromTop", Val: parseCumulativeActionExileFromTop},
	state.StrEntry[parseCumulativeActionCode]{Key: "FlipCoin", Val: parseCumulativeActionFlipCoin},
	state.StrEntry[parseCumulativeActionCode]{Key: "GainControl", Val: parseCumulativeActionGainControl},
	state.StrEntry[parseCumulativeActionCode]{Key: "GainLife", Val: parseCumulativeActionGainLife},
	state.StrEntry[parseCumulativeActionCode]{Key: "PutCardToLibFromSameGrave", Val: parseCumulativeActionPutCardToLibFromSameGrave},
)

type cumulativeActionPhraseCode uint16

const (
	cumulativeActionPhraseSac cumulativeActionPhraseCode = iota + 1
	cumulativeActionPhraseDiscard
	cumulativeActionPhraseAddCounter
	cumulativeActionPhraseAddMana
	cumulativeActionPhraseDraw
	cumulativeActionPhraseExileFromTop
	cumulativeActionPhraseFlipCoin
	cumulativeActionPhraseGainControl
	cumulativeActionPhraseGainLife
	cumulativeActionPhrasePutCardToLibFromSameGrave
)

var cumulativeActionPhraseCodes = state.NewStrCodes(
	state.StrEntry[cumulativeActionPhraseCode]{Key: "Sac", Val: cumulativeActionPhraseSac},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "Discard", Val: cumulativeActionPhraseDiscard},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "AddCounter", Val: cumulativeActionPhraseAddCounter},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "AddMana", Val: cumulativeActionPhraseAddMana},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "Draw", Val: cumulativeActionPhraseDraw},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "ExileFromTop", Val: cumulativeActionPhraseExileFromTop},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "FlipCoin", Val: cumulativeActionPhraseFlipCoin},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "GainControl", Val: cumulativeActionPhraseGainControl},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "GainLife", Val: cumulativeActionPhraseGainLife},
	state.StrEntry[cumulativeActionPhraseCode]{Key: "PutCardToLibFromSameGrave", Val: cumulativeActionPhrasePutCardToLibFromSameGrave},
)

type cumulativeActionPayableCode uint16

const (
	cumulativeActionPayableSac cumulativeActionPayableCode = iota + 1
	cumulativeActionPayableDiscard
	cumulativeActionPayableFromLibrary
	cumulativeActionPayableAlways
	cumulativeActionPayableAddCounter
	cumulativeActionPayableGainControl
	cumulativeActionPayableGainLife
	cumulativeActionPayablePutCardToLibFromSameGrave
)

var cumulativeActionPayableCodes = state.NewStrCodes(
	state.StrEntry[cumulativeActionPayableCode]{Key: "Sac", Val: cumulativeActionPayableSac},
	state.StrEntry[cumulativeActionPayableCode]{Key: "Discard", Val: cumulativeActionPayableDiscard},
	state.StrEntry[cumulativeActionPayableCode]{Key: "Draw", Val: cumulativeActionPayableFromLibrary},
	state.StrEntry[cumulativeActionPayableCode]{Key: "ExileFromTop", Val: cumulativeActionPayableFromLibrary},
	state.StrEntry[cumulativeActionPayableCode]{Key: "AddMana", Val: cumulativeActionPayableAlways},
	state.StrEntry[cumulativeActionPayableCode]{Key: "FlipCoin", Val: cumulativeActionPayableAlways},
	state.StrEntry[cumulativeActionPayableCode]{Key: "AddCounter", Val: cumulativeActionPayableAddCounter},
	state.StrEntry[cumulativeActionPayableCode]{Key: "GainControl", Val: cumulativeActionPayableGainControl},
	state.StrEntry[cumulativeActionPayableCode]{Key: "GainLife", Val: cumulativeActionPayableGainLife},
	state.StrEntry[cumulativeActionPayableCode]{Key: "PutCardToLibFromSameGrave", Val: cumulativeActionPayablePutCardToLibFromSameGrave},
)

type continueCumulativeActionCode uint16

const (
	continueCumulativeActionSac continueCumulativeActionCode = iota + 1
	continueCumulativeActionDiscard
	continueCumulativeActionDraw
	continueCumulativeActionExileFromTop
	continueCumulativeActionAddMana
	continueCumulativeActionFlipCoin
	continueCumulativeActionAddCounter
	continueCumulativeActionGainControl
	continueCumulativeActionGainLife
	continueCumulativeActionPutCardToLibFromSameGrave
)

var continueCumulativeActionCodes = state.NewStrCodes(
	state.StrEntry[continueCumulativeActionCode]{Key: "Sac", Val: continueCumulativeActionSac},
	state.StrEntry[continueCumulativeActionCode]{Key: "Discard", Val: continueCumulativeActionDiscard},
	state.StrEntry[continueCumulativeActionCode]{Key: "Draw", Val: continueCumulativeActionDraw},
	state.StrEntry[continueCumulativeActionCode]{Key: "ExileFromTop", Val: continueCumulativeActionExileFromTop},
	state.StrEntry[continueCumulativeActionCode]{Key: "AddMana", Val: continueCumulativeActionAddMana},
	state.StrEntry[continueCumulativeActionCode]{Key: "FlipCoin", Val: continueCumulativeActionFlipCoin},
	state.StrEntry[continueCumulativeActionCode]{Key: "AddCounter", Val: continueCumulativeActionAddCounter},
	state.StrEntry[continueCumulativeActionCode]{Key: "GainControl", Val: continueCumulativeActionGainControl},
	state.StrEntry[continueCumulativeActionCode]{Key: "GainLife", Val: continueCumulativeActionGainLife},
	state.StrEntry[continueCumulativeActionCode]{Key: "PutCardToLibFromSameGrave", Val: continueCumulativeActionPutCardToLibFromSameGrave},
)

type cumulativeAcceptCode uint16

const (
	cumulativeAcceptPayColour cumulativeAcceptCode = iota + 1
	cumulativeAcceptPayLife
	cumulativeAcceptPayGeneric
)

var cumulativeAcceptCodes = state.NewStrCodes(
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_W", Val: cumulativeAcceptPayColour},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_U", Val: cumulativeAcceptPayColour},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_B", Val: cumulativeAcceptPayColour},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_R", Val: cumulativeAcceptPayColour},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_G", Val: cumulativeAcceptPayColour},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_C", Val: cumulativeAcceptPayColour},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_life", Val: cumulativeAcceptPayLife},
	state.StrEntry[cumulativeAcceptCode]{Key: "pay_generic", Val: cumulativeAcceptPayGeneric},
)

type cumulativeAnswerCode uint16

const (
	cumulativeAnswerActivate cumulativeAnswerCode = iota + 1
	cumulativeAnswerDone
	cumulativeAnswerCumulativePay
	cumulativeAnswerCumulativeActionSac
	cumulativeAnswerCumulativeActionDiscard
	cumulativeAnswerCumulativeActionCounter
	cumulativeAnswerCumulativeActionControl
	cumulativeAnswerCumulativeActionLife
	cumulativeAnswerCumulativeActionGrave
	cumulativeAnswerCumulativeActionGraveCard
)

var cumulativeAnswerCodes = state.NewStrCodes(
	state.StrEntry[cumulativeAnswerCode]{Key: "activate", Val: cumulativeAnswerActivate},
	state.StrEntry[cumulativeAnswerCode]{Key: "done", Val: cumulativeAnswerDone},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_pay", Val: cumulativeAnswerCumulativePay},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_pay_manual", Val: cumulativeAnswerCumulativePay},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_sac", Val: cumulativeAnswerCumulativeActionSac},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_discard", Val: cumulativeAnswerCumulativeActionDiscard},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_counter", Val: cumulativeAnswerCumulativeActionCounter},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_control", Val: cumulativeAnswerCumulativeActionControl},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_life", Val: cumulativeAnswerCumulativeActionLife},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_grave", Val: cumulativeAnswerCumulativeActionGrave},
	state.StrEntry[cumulativeAnswerCode]{Key: "cumulative_action_grave_card", Val: cumulativeAnswerCumulativeActionGraveCard},
)

type triggeredCostAnswerCode uint16

const (
	triggeredCostAnswerActivate triggeredCostAnswerCode = iota + 1
	triggeredCostAnswerDone
	triggeredCostAnswerTriggerCostTap
	triggeredCostAnswerTriggerCostBlight
	triggeredCostAnswerTriggerCostX
	triggeredCostAnswerPayPip
	triggeredCostAnswerTriggerCostCounter
	triggeredCostAnswerTriggerCostAmong
	triggeredCostAnswerForageExile
	triggeredCostAnswerForageFood
	triggeredCostAnswerBeholdcost
)

var triggeredCostAnswerCodes = state.NewStrCodes(
	state.StrEntry[triggeredCostAnswerCode]{Key: "activate", Val: triggeredCostAnswerActivate},
	state.StrEntry[triggeredCostAnswerCode]{Key: "done", Val: triggeredCostAnswerDone},
	state.StrEntry[triggeredCostAnswerCode]{Key: "trigger_cost_tap", Val: triggeredCostAnswerTriggerCostTap},
	state.StrEntry[triggeredCostAnswerCode]{Key: "trigger_cost_blight", Val: triggeredCostAnswerTriggerCostBlight},
	state.StrEntry[triggeredCostAnswerCode]{Key: "trigger_cost_x", Val: triggeredCostAnswerTriggerCostX},
	state.StrEntry[triggeredCostAnswerCode]{Key: "trigger_cost_counter", Val: triggeredCostAnswerTriggerCostCounter},
	state.StrEntry[triggeredCostAnswerCode]{Key: "trigger_cost_among", Val: triggeredCostAnswerTriggerCostAmong},
	state.StrEntry[triggeredCostAnswerCode]{Key: "forage_exile", Val: triggeredCostAnswerForageExile},
	state.StrEntry[triggeredCostAnswerCode]{Key: "forage_food", Val: triggeredCostAnswerForageFood},
	state.StrEntry[triggeredCostAnswerCode]{Key: "beholdcost", Val: triggeredCostAnswerBeholdcost},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_W", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_U", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_B", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_R", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_G", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_C", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_life", Val: triggeredCostAnswerPayPip},
	state.StrEntry[triggeredCostAnswerCode]{Key: "pay_generic", Val: triggeredCostAnswerPayPip},
)

// triggerNumTimes is the Announce$ NumTimes state of a triggered-cost window:
// unit is the parsed single repetition (Cost.NumTimes), done marks the
// answered ask.
type triggerNumTimes struct {
	active, done bool
	unit         Cost
}

// times returns the unit paid n times over.
func (nt triggerNumTimes) times(n int32) Cost {
	var out Cost
	for i := int32(0); i < n; i++ {
		out = out.Plus(nt.unit)
	}
	return out
}

// announceMaxBound is the AnnounceMax$ cap of a triggered-cost window: the
// presence gate is the census-visible read (NumResolved takes the key as a
// string, which the scanner cannot attribute), and NumResolved already
// reports ok=false for an absent key, so the gate changes no behaviour.
func announceMaxBound(h effects.Host, ctx *effects.Ctx, sa *cards.SA) (int32, bool) {
	if _, ok := sa.Params["AnnounceMax"]; !ok {
		return 0, false
	}
	return effects.NumResolved(h, ctx, sa, "AnnounceMax", 0)
}

// triggeredCostNumTimesAsk poses the repeat-count announcement (CR 601.2b's
// announce step for "pay this cost any number of times"): a choose over
// 0..N in ascending order, N bounded by AnnounceMax$ (else xFoldBoundCap) and
// by how many repetitions the payer's potential mana can cover, so option 0
// stays the decline-equivalent. Returns true when the ask was posed.
func (e *Engine) triggeredCostNumTimesAsk(tc *triggeredEffectCost) bool {
	if !tc.numTimes.active || tc.numTimes.done {
		return false
	}
	bound := xFoldBoundCap
	if sa := tc.resume.sa; sa != nil && sa.HasParam(cards.PKAnnounce) {
		ctx := effects.NewCtxPtr(tc.source, tc.player, effects.CtxInit{})
		if m, ok := announceMaxBound(e, ctx, sa); ok && m > 0 && m < bound {
			bound = m
		}
	}
	// The bound counts only the mana this payment may spend (CR 106.6): a
	// Plaza of Heroes' legendary-only mana does not fund {G} (Tranquil
	// Frillback), the same restriction-aware pool resPayNeedsMana reads.
	unit := tc.numTimes.unit
	desc := paymentDescriptor{ID: tc.source, Class: paymentOther, Cost: &unit}
	pot := e.potentialManaFor(tc.player, &desc)
	typed := pay.AvailableFor(asPayer(e), tc.player, desc).Typed
	opts := []decision.Option{{Index: 0, Kind: "trigger_cost_x", Label: "0 times", Amount: 0, Obj: tc.source}}
	for n := int32(1); n <= bound; n++ {
		v := tc.numTimes.times(n)
		if !v.Priceable() || !pay.CostPayablePool(asPayer(e), tc.player, tc.source, desc.SAKind(), v, pot, typed) {
			break
		}
		opts = append(opts, decision.Option{Index: len(opts), Kind: "trigger_cost_x",
			Label: capitaliseFirst(costPhrase(v)), Amount: int(n), Obj: tc.source})
	}
	if len(opts) == 1 {
		// Not even one repetition is payable: the ordinary decline-only ask
		// is the honest shape, with the unit as the priced cost.
		tc.numTimes.done = true
		tc.amount = tc.numTimes.unit
		tc.costLabel = costPhrase(tc.amount)
		return false
	}
	name := "triggered ability"
	if o := e.G.Obj(tc.source); o != nil && o.Face() != nil {
		name = o.Face().Name
	}
	windowAsk(e, &decision.Decision{Player: tc.player, Kind: decision.KChoose, Min: 1, Max: 1,
		Prompt: name + " — how many times to " + costPhrase(tc.numTimes.unit) + "?",
		Source: tc.source, Options: opts}, chooseTriggeredCost)
	return true
}

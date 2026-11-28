package pay

import (
	"fmt"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/effects"
	costvocab "github.com/adams-shaun/gorge/engine/rules/cost"
	"github.com/adams-shaun/gorge/engine/state"
)

// The mana ability's announced / anchored SubCounter stage (Haruspex,
// Petalmane Baku, Rasputin, Jetfire):
// the shared X announcement (once) and each announced or anchored part's
// removal election, over the session's ManaCost. It runs between
// ManaCostTapStage and ManaCostChoiceStages and reports a ManaCostStep like
// them, so "asked" is what the stage itself did, never a read of the
// engine's pending-choice marker.

// SubCounterPhrase renders the amount/kind half of a SubCounter part's
// removal prompt ("P1P1 counters").
func SubCounterPhrase(part costvocab.CostPart, amt int32) string {
	unit := "counter"
	if amt != 1 && !part.Announced {
		unit = "counters"
	}
	return strings.ToUpper(part.Spec) + " " + unit
}

// manaSubCounterReservations keeps an earlier counter-cost part from spending
// the same permanent as the current part (the cast path's reservations' mana
// twin). Units of the current part are deliberately absent: the "Any" stage
// accounts for them by (object, kind), so a wildcard part may take its second
// unit from the permanent its first came from (reserving it dropped the
// payment on re-entry from the first unit's answer).
func manaSubCounterReservations(md *ManaCostActivation) map[state.ObjID]bool {
	reserved := map[state.ObjID]bool{}
	for _, s := range md.Sacs {
		reserved[s] = true
	}
	for _, p := range md.SubCounterPays {
		if p.Part != md.SubPart {
			reserved[p.Obj] = true
		}
	}
	return reserved
}

// ManaAbilityWithSubX binds the announced SubCounter X into the activation's
// ability chain, exactly as ManaAbilityWithPaidX does for the dynamic tap
// election. It has two shapes:
//
//   - a literal Amount$ X (the storage-land and Mana Battery family) is
//     rewritten to the announced number;
//   - an Amount$ routed through an SVar indirection whose body reads
//     Count$xPaid (Kyren Toy's `Amount$ Y`, `SVar:Y:SVar$X/Plus.1`,
//     `SVar:X:Count$xPaid`) is EVALUATED with X bound and rewritten to the
//     number, because the off-stack mana resolution's Ctx has no announced X
//     for the Count$xPaid read and the bare name would otherwise resolve
//     against the source permanent's cast X (zero).
//
// The whole chain is walked, not just the head, because a mana ability may add
// its X in a chained body: the Mana Battery cycle's head adds a fixed {B} and
// its SubAbility$ DBMana is the "Amount$ X" body ("Add {B}, then add an
// additional {B} for each charge counter removed this way"), so rewriting only
// the head left the chained units priced from an announced X of zero. A chain
// with neither shape is untouched: an amount priced from a board count stays
// dynamic, never frozen at announcement time. Copy-on-write keeps every other
// activation of the same card unchanged.
func ManaAbilityWithSubX(e Engine, source state.ObjID, player state.PlayerID, ma *cards.SA, x int32, svars map[string]string) *cards.SA {
	if ma == nil || !manaChainAmountX(ma, svars) {
		return ma
	}
	return manaChainWithAmountX(e, source, player, ma, x, svars)
}

// manaChainAmountX reports whether any ability in the chain prices its output
// from the announced X: the literal Amount$ X, or an SVar-routed amount whose
// body reads Count$xPaid.
func manaChainAmountX(sa *cards.SA, svars map[string]string) bool {
	for d := 0; sa != nil && d < 32; d, sa = d+1, sa.Sub {
		if manaAmountFromPaidX(effects.ManaOf(sa).AmountTrim, svars) {
			return true
		}
	}
	return false
}

// manaAmountFromPaidX reports whether an Amount$ value reads the announced X:
// the literal "X" token, or a bare SVar name whose body eventually evaluates
// Count$xPaid.
func manaAmountFromPaidX(amt string, svars map[string]string) bool {
	if strings.EqualFold(amt, "x") {
		return true
	}
	return amt != "" && svarReadsXPaid(svars, amt, 0)
}

// svarReadsXPaid reports whether the SVar name's body reaches Count$xPaid,
// following the SVar$NAME/Op indirection chain (Kyren Toy spells its amount
// this way). depth bounds a self-referential table. A body the table does not
// name reads false: only an amount whose paid-X read this evaluator can see is
// rewritten.
func svarReadsXPaid(svars map[string]string, name string, depth int) bool {
	if svars == nil || depth > 16 {
		return false
	}
	body := strings.TrimSpace(svars[name])
	if body == "" {
		return false
	}
	if strings.Contains(strings.ToLower(body), "count$xpaid") {
		return true
	}
	for rest := body; ; {
		i := strings.Index(rest, "SVar$")
		if i < 0 {
			return false
		}
		rest = rest[i+len("SVar$"):]
		j := 0
		for j < len(rest) && isSVarNameByte(rest[j]) {
			j++
		}
		if j > 0 && svarReadsXPaid(svars, rest[:j], depth+1) {
			return true
		}
	}
}

func isSVarNameByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

// svarAmountWithX evaluates the SVar-routed Amount$ name with X bound to the
// announced value, so a /Op suffix on the Count$xPaid body (Kyren Toy's
// Plus.1) is applied by the same evaluator the resolution would use. source
// and player anchor any other head in the body, so a mixed amount never reads
// another object's board.
func svarAmountWithX(e Engine, source state.ObjID, player state.PlayerID, name string, x int32, svars map[string]string) (int32, bool) {
	ctx := effects.NewCtxPtr(source, player, effects.CtxInit{SVars: svars, X: x})
	ctx.XAnnounced = true
	return e.Eval().EvalCount(ctx, "SVar$"+strings.TrimSpace(name))
}

// manaChainWithAmountX copies the chain only down to its last X-referencing
// Amount$, binding each one to x; the untouched tail keeps its shared pointer
// so no caller's identity comparison sees a copy it did not need.
func manaChainWithAmountX(e Engine, source state.ObjID, player state.PlayerID, sa *cards.SA, x int32, svars map[string]string) *cards.SA {
	if sa == nil || !manaChainAmountX(sa, svars) {
		return sa
	}
	cp := *sa
	amt := effects.ManaOf(sa).AmountTrim
	bind := strings.EqualFold(amt, "x")
	var bound int32
	if bind {
		bound = x
	} else if svarReadsXPaid(svars, amt, 0) {
		var ok bool
		bound, ok = svarAmountWithX(e, source, player, amt, x, svars)
		bind = ok
	}
	if bind {
		cp.Params = make(map[string]string, len(sa.Params))
		for k, v := range sa.Params {
			cp.Params[k] = v
		}
		cp.SetParam(cards.PKAmount, fmt.Sprint(bound))
	}
	cp.Sub = manaChainWithAmountX(e, source, player, sa.Sub, x, svars)
	return &cp
}

// manaSubCounterSVars is the SVar table the activation resolves against: the
// gained ability's foreign face when the ability was granted, else the
// source's own face (the same table resolveManaEffectColor hands Resolve).
func manaSubCounterSVars(e Engine, md *ManaCostActivation) map[string]string {
	var face map[string]string
	if o := e.Game().Obj(md.Source); o != nil && o.Face() != nil {
		face = o.Face().SVars
	}
	return md.Gained.SVars(face)
}

// ManaCostSubCounterStage announces the shared X (once) and elects each
// announced or anchored SubCounter part's removal.
func ManaCostSubCounterStage(e Engine, md *ManaCostActivation) ManaCostStep {
	if !ManaSubCounterNeedsAsk(md.Cost) {
		return ManaCostNext
	}
	g := e.Game()
	if !md.SubXAnnounced {
		bound, _ := ManaSubCounterXBound(e, md.Player, g.Obj(md.Source), md.Source, md.Cost)
		min := md.Cost.XMin
		if min < 0 {
			min = 0
		}
		if bound < min {
			bound = min
		}
		if !md.Interactive || bound <= min {
			// No choice: a single legal value needs no zero-information ask
			// (the cast path's own convention), and a non-interactive caller
			// takes the maximum the board can settle so a silent activation
			// still produces all the mana it can. The removal-parts loop below
			// still records the mandatory payment.
			md.SubX = bound
			md.SubXAnnounced = true
			md.Ability = ManaAbilityWithSubX(e, md.Source, md.Player, md.Ability, md.SubX, manaSubCounterSVars(e, md))
		} else {
			d := &decision.Decision{Player: md.Player, Kind: decision.KChoose, Min: 1, Max: 1,
				Prompt: "Choose a value for X", Source: md.Source}
			// Descending, maximum first: the deterministic driver's first answer
			// (the audit's drive, the bot's first-legal arm) then takes the whole
			// amount the board can settle, which is what a mana ability is for.
			// Every lower value down to the floor stays legal.
			for x := bound; x >= min; x-- {
				d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "x",
					Label: fmt.Sprintf("X = %d", x), Amount: int(x)})
			}
			e.Ask(AskManaSubCounter, d)
			return ManaCostAsked
		}
	}
	for md.SubPart < len(md.Cost.SubCounter) {
		part := md.Cost.SubCounter[md.SubPart]
		if !part.Announced && costvocab.SubCounterTargetsSource(part.Target) {
			// A fixed source-anchored part stays with PayManaSourceParts.
			md.SubPart++
			continue
		}
		amt := part.N
		if part.Announced {
			amt = md.SubX
		}
		if amt <= 0 {
			md.SubPart++
			continue
		}
		if strings.EqualFold(part.Spec, "Any") {
			// The wildcard stage advances md.SubPart once the part's amount
			// is met; a completed part (its last unit forced, possibly on
			// re-entry from an earlier unit's answer) continues the walk.
			if st := manaSubCounterWildcardStage(e, md, part, amt); st != ManaCostNext {
				return st
			}
			continue
		}
		if costvocab.SubCounterTargetsSource(part.Target) {
			// Announced source-anchored: the settle emits on the source.
			md.SubCounterPays = append(md.SubCounterPays, SubCounterPay{Part: md.SubPart, Obj: md.Source})
			md.SubPart++
			continue
		}
		if SubCounterAmongKind(part) {
			if st := manaSubCounterAmongStage(e, md, part, amt); st != ManaCostNext {
				return st
			}
			continue
		}
		candidates := SubCounterRemovalCandidates(e, md.Player, md.Source, part, amt, manaSubCounterReservations(md))
		if len(candidates) == 0 {
			// The board changed under the offer: drop the payment rather than
			// ask an election no answer can satisfy.
			e.Session().ManaCost = nil
			return ManaCostDropped
		}
		if len(candidates) == 1 || !md.Interactive {
			md.SubCounterPays = append(md.SubCounterPays, SubCounterPay{Part: md.SubPart, Obj: candidates[0]})
			md.SubPart++
			continue
		}
		d := &decision.Decision{Player: md.Player, Kind: decision.KChoose, Min: 1, Max: 1,
			Prompt: "Choose a permanent to remove " + SubCounterPhrase(part, amt) + " from", Source: md.Source}
		for _, oid := range candidates {
			d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "subcounter", Obj: oid,
				Label: g.Obj(oid).Face().Name})
		}
		e.Ask(AskManaSubCounter, d)
		return ManaCostAsked
	}
	return ManaCostNext
}

// manaSubCounterAmongStage advances a filtered fixed-kind part (Jetfire's
// RemoveAnyCounter<X1+/P1P1/Artifact>, SubCounterAmongKind) one counter unit
// at a time, the cast path's amongCounterAsk mana twin: the amount is a total
// across the candidates (CR 118.3), a sole candidate (or a non-interactive
// caller) takes the first unit without an ask, and a shortfall drops the
// payment. It advances md.SubPart once the part's amount is picked.
func manaSubCounterAmongStage(e Engine, md *ManaCostActivation, part costvocab.CostPart, amt int32) ManaCostStep {
	g := e.Game()
	for {
		picked := md.SubCounterPicked(md.SubPart)
		if picked >= amt {
			md.SubPart++
			return ManaCostNext
		}
		taken := func(oid state.ObjID) int32 {
			n := int32(0)
			for _, p := range md.SubCounterPays {
				if p.Part == md.SubPart && p.Obj == oid {
					n++
				}
			}
			return n
		}
		candidates, total := SubCounterAmongUnits(e, md.Player, md.Source, part, manaSubCounterReservations(md), taken)
		if total < amt-picked {
			e.Session().ManaCost = nil
			return ManaCostDropped
		}
		if len(candidates) == 1 || !md.Interactive {
			md.SubCounterPays = append(md.SubCounterPays, SubCounterPay{Part: md.SubPart, Obj: candidates[0], Kind: part.Spec})
			continue
		}
		d := &decision.Decision{Player: md.Player, Kind: decision.KChoose, Min: 1, Max: 1,
			Prompt: "Choose a permanent to remove " + SubCounterPhrase(part, 1) + " from", Source: md.Source}
		for _, oid := range candidates {
			d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "subcounter", Obj: oid,
				Label: g.Obj(oid).Face().Name})
		}
		e.Ask(AskManaSubCounter, d)
		return ManaCostAsked
	}
}

// manaSubCounterWildcardStage advances one "Any" part by one counter unit at
// a time (the cast path's wildcard ask's mana twin), pausing on an ask when
// more than one (object, kind) unit is legal. It advances md.SubPart once
// the part's full amount is picked.
func manaSubCounterWildcardStage(e Engine, md *ManaCostActivation, part costvocab.CostPart, amt int32) ManaCostStep {
	g := e.Game()
	for md.SubCounterPicked(md.SubPart) < amt {
		candidates := SubCounterRemovalCandidates(e, md.Player, md.Source, part, 1, manaSubCounterReservations(md))
		if len(candidates) == 0 {
			e.Session().ManaCost = nil
			return ManaCostDropped
		}
		type unit struct {
			obj  state.ObjID
			kind string
		}
		var units []unit
		for _, oid := range candidates {
			o := g.Obj(oid)
			if o == nil {
				continue
			}
			for _, c := range o.Counters {
				if c.N <= 0 || state.InternalCounterMarker(c.Kind) || md.SubCounterKindUsed(md.SubPart, oid, c.Kind) {
					continue
				}
				units = append(units, unit{oid, c.Kind})
			}
		}
		if len(units) == 0 {
			e.Session().ManaCost = nil
			return ManaCostDropped
		}
		if len(units) == 1 || !md.Interactive {
			md.SubCounterPays = append(md.SubCounterPays, SubCounterPay{Part: md.SubPart, Obj: units[0].obj, Kind: units[0].kind})
			continue
		}
		d := &decision.Decision{Player: md.Player, Kind: decision.KChoose, Min: 1, Max: 1,
			Prompt: "Choose a counter to remove", Source: md.Source}
		for _, u := range units {
			d.Options = append(d.Options, decision.Option{Index: len(d.Options), Kind: "subcounter",
				Obj: u.obj, Counter: u.kind,
				Label: fmt.Sprintf("%s (%s counter)", g.Obj(u.obj).Face().Name, u.kind)})
		}
		e.Ask(AskManaSubCounter, d)
		return ManaCostAsked
	}
	md.SubPart++
	return ManaCostNext
}

// recordManaSubCounterAnswer records an AskManaSubCounter answer: the X
// announcement (re-clamped against the live board) while X is unannounced,
// else one removal pick. A wildcard "Any" part records one unit and stays on
// the part until its amount is met; every other part advances.
func recordManaSubCounterAnswer(e Engine, md *ManaCostActivation, chosen []decision.Option) {
	if !md.SubXAnnounced {
		if len(chosen) > 0 {
			md.SubX = int32(chosen[0].Amount)
		}
		md.SubXAnnounced = true
		// Re-clamp against the live board (counters may have moved): the
		// announced amount can never exceed what the settle can remove.
		if bound, _ := ManaSubCounterXBound(e, md.Player, e.Game().Obj(md.Source), md.Source, md.Cost); md.SubX > bound {
			md.SubX = bound
		}
		if md.SubX < md.Cost.XMin {
			md.SubX = md.Cost.XMin
		}
		md.Ability = ManaAbilityWithSubX(e, md.Source, md.Player, md.Ability, md.SubX, manaSubCounterSVars(e, md))
		return
	}
	if md.SubPart >= len(md.Cost.SubCounter) {
		return
	}
	part := md.Cost.SubCounter[md.SubPart]
	among := SubCounterAmongKind(part)
	for _, opt := range chosen {
		kind := opt.Counter
		if among {
			kind = part.Spec
		}
		md.SubCounterPays = append(md.SubCounterPays, SubCounterPay{Part: md.SubPart, Obj: opt.Obj, Kind: kind})
	}
	if strings.EqualFold(part.Spec, "Any") || among {
		amt := part.N
		if part.Announced {
			amt = md.SubX
		}
		if md.SubCounterPicked(md.SubPart) >= amt {
			md.SubPart++
		}
	} else {
		md.SubPart++
	}
}

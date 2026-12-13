package cards

import (
	"strconv"
	"strings"
)

// replPrimitive is the registry label for one R: line: "repl:"+Event, or
// "repl:<Event>.OtherShape" for an event whose implemented family covers only
// one shape of the line (the api:Craft.OtherShape precedent), so registering
// the event name cannot certify a shape the engine leaves inert.
func replPrimitive(f *Face, r Repl) string {
	switch r.Event {
	case "BeginTurn":
		if !BeginTurnExtraTurnSkipShape(r) {
			return "repl:BeginTurn.OtherShape"
		}
	case "RemoveCounter":
		if !RemoveCounterCantHappenShape(r) {
			return "repl:RemoveCounter.OtherShape"
		}
	case "CopySpell":
		if _, ok := CopySpellExtraOf(f, r); !ok {
			return "repl:CopySpell.OtherShape"
		}
	}
	return "repl:" + r.Event
}

// RemoveCounterCantHappenShape reports whether a RemoveCounter line is the
// implemented "can't be removed" shape: a With-less Layer$ CantHappen line
// naming the affected permanent (ValidCard$/ValidObject$) and the counter
// kind (ValidCounterType$), scoped by the matcher's ordinary keys only
// (Fear of Sleep Paralysis's stun-counter lock). Deification's damage-arm
// shape (ReplaceWith$ ReduceLoss, IsDamage$ True, Result$ LT1 -- "instead
// remove all but one") rewrites the removal rather than prohibiting it and
// is not implemented, so it stays repl:RemoveCounter.OtherShape. Anything
// the matcher does not read fails closed the same way, so a registered key
// never certifies a shape the engine leaves inert.
func RemoveCounterCantHappenShape(r Repl) bool {
	if r.With != nil {
		return false
	}
	if !r.IsCantHappenLayer() {
		return false
	}
	for k := range r.Params {
		switch k {
		case "Event", "ActiveZones", "ValidCard", "ValidObject", "ValidCounterType",
			"ValidPlayer", "Layer", "Description", "AILogic":
			// the event name itself, read by the matcher or display-only
		default:
			return false
		}
	}
	return true
}

// BeginTurnExtraTurnSkipShape reports whether a BeginTurn line is the
// implemented skip-an-extra-turn shape (Trouble in Pairs, Stranglehold,
// Ugin's Nexus, Gerrard's Hourglass Pendant: ExtraTurn$ True | Skip$ True,
// no ReplaceWith$). Time Vault's normal-turn optional skip is not.
func BeginTurnExtraTurnSkipShape(r Repl) bool {
	_, hasWith := r.Param(PKReplaceWith)
	return r.ParamStr(PKExtraTurn) == "True" && r.ParamStr(PKSkip) == "True" &&
		r.With == nil && !hasWith
}

// CopySpellExtraOf parses an R:Event$ CopySpell line of the Twinning Staff
// shape -- ActiveZones$ Battlefield | ValidSpell$ Spell | ReplaceWith$ <S>,
// <S> = DB$ ReplaceEffect | VarName$ Amount | VarValue$ <V>, and
// <V> = ReplaceCount$Amount/Plus.N with N >= 1 -- returning N. Any other body
// reports false (the line is then not registered: repl:CopySpell.OtherShape).
func CopySpellExtraOf(f *Face, r Repl) (int, bool) {
	if f == nil || r.Event != "CopySpell" || r.With == nil || r.With.API != "ReplaceEffect" {
		return 0, false
	}
	if r.ParamStr(PKActiveZones) != "Battlefield" || r.ParamStr(PKValidSpell) != "Spell" {
		return 0, false
	}
	if r.With.ParamStr(PKVarName) != "Amount" {
		return 0, false
	}
	body, ok := f.SVars[r.With.ParamStr(PKVarValue)]
	const prefix = "ReplaceCount$Amount/Plus."
	if !ok || len(body) <= len(prefix) || body[:len(prefix)] != prefix {
		return 0, false
	}
	n := 0
	for _, d := range body[len(prefix):] {
		if d < '0' || d > '9' || n > 1000 {
			return 0, false
		}
		n = n*10 + int(d-'0')
	}
	return n, n >= 1
}

// ProduceManaMultiplierShape reports the factor N of a ProduceMana
// replacement line the payment planner folds into a tapped source's
// production instead of deferring the source (CR 106.12, 614.1a; rules
// paymentPlanProductionReplaced's fold): the
// controller's own tap of a basic land produces N times as much of the same
// mana (Virtue of Strength). The shape is closed-world, the one the kernel
// lowers (dirac/kgen lower_producemana.go):
//
//	ActiveZones$ Battlefield | ValidActivator$ You | ValidCard$ Land.Basic,
//	ReplaceWith$ a ReplaceMana body whose only effect key is a literal
//	ReplaceAmount$ N, 2 <= N <= 20, and no SubAbility$.
//
// The real replacement matcher still decides whether the line reaches a given
// tap; this only says that, when it does, the production is the planned
// one multiplied (effects.effReplaceMana: ReplaceAmount multiplies the whole
// ManaAdd). Every other ProduceMana line (a colour rewrite, a permanent-wide
// doubler, an effect-created one) keeps deferring the source.
func ProduceManaMultiplierShape(r Repl) (int32, bool) {
	if r.Event != "ProduceMana" || r.With == nil || r.With.API != "ReplaceMana" || r.With.Sub != nil {
		return 0, false
	}
	// Each switch is the closed key whitelist: a key outside it (Optional$,
	// a ReplaceOnly$ colour gate, a ReplaceType$ rewrite) is not this shape.
	seen := 0
	for k, v := range r.Params {
		switch k {
		case "ActiveZones":
			if strings.TrimSpace(v) != "Battlefield" {
				return 0, false
			}
			seen++
		case "ValidActivator":
			if strings.TrimSpace(v) != "You" {
				return 0, false
			}
			seen++
		case "ValidCard":
			if strings.TrimSpace(v) != "Land.Basic" {
				return 0, false
			}
			seen++
		case "Event", "ReplaceWith", "Description", "AILogic":
			// the line's own event and body names, or display-only
		default:
			return 0, false
		}
	}
	if seen != 3 {
		return 0, false
	}
	n := 0
	for k, v := range r.With.Params {
		switch k {
		case "ReplaceAmount":
			x, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return 0, false
			}
			n = x
		case "SpellDescription", "StackDescription", "AILogic":
			// display-only
		default:
			return 0, false
		}
	}
	if n < 2 || n > 20 {
		return 0, false
	}
	return int32(n), true
}

package kgen

import (
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
)

// effectCantChangeLifeStatic lowers the Effect-delivered "your life total
// can't change" (CR 119.7, 119.8; Teferi's Protection) to the CantChangeLife
// static the emblem carries for its Duration$: the kernel's playerBanned
// reads it as a gain ban, loseLife skips the loss, and the payment readers
// price no positive life (static_cantchangelife.go). The keys are gorge
// effects.CantChangeLifeParamsReadable's; ValidPlayer$ You is the one scope
// the corpus spells (the emblem's player).
//
// gorge's lifeChangeForbidden swallows a Damage event to the player whole,
// so lifelink, damage triggers and commander damage are lost with the loss,
// where CR 120.3a deals the damage and skips only the loss. The kernel
// follows the rule, so the static lowers only where no damage reaches the
// player while it lasts: beside the same Effect's grant of protection from
// everything to the player for the same Duration$ (Teferi's Protection),
// which prevents all of it (CR 702.16). Flare of Fortitude keeps the refusal.
//
// gorge's cast offer also lets the bound player pay life (a Phyrexian pip)
// where pay.Eval.LifePaymentForbidden says no: measured over the
// cantchangelife pool, gorge offered Gut Shot with only life to pay in 12 of
// 64 games and withheld it in another. Until that is fixed the shape refuses.
func (lc *lowerCtx) effectCantChangeLifeStatic(s cards.Static) (lStatic, error) {
	keys := map[string]bool{"Mode": true, "ValidPlayer": true, "Description": true, "Secondary": true}
	for k := range s.Params {
		if !keys[k] {
			return lStatic{}, refuse("Effect static CantChangeLife param %s", k)
		}
	}
	if v := strings.TrimSpace(s.Params["ValidPlayer"]); v != "You" {
		return lStatic{}, refuse("Effect static CantChangeLife ValidPlayer %q", v)
	}
	if !lc.cantChangeLifeShielded() {
		return lStatic{}, refuse("Effect static CantChangeLife without protection from everything for its duration: damage to the player is still dealt (CR 120.3a), and gorge lifeChangeForbidden swallows the Damage event whole (no lifelink, no damage trigger)")
	}
	if !DebugAdmitCantChangeLife {
		return lStatic{}, refuse("Effect static CantChangeLife: gorge offers the bound player a cast paid with life (Gut Shot's Phyrexian pip with no mana, CR 119.8 forbids the payment), and withholds it only in some games, so the kernel's pay ban cannot follow it")
	}
	return lStatic{Kind: "CantChangeLife", Flags: []string{"BanYou"}}, nil
}

// DebugAdmitCantChangeLife lowers the Teferi's Protection shape despite
// gorge's life-paid cast offer under the lock (the refusal above): the
// kernel's CantChangeLife is complete, and the switch is the one place a
// gorge fix turns it on (TestCantChangeLifeShapes reads both sides).
var DebugAdmitCantChangeLife bool

// cantChangeLifeShielded reports that the face's Effect delivering a
// CantChangeLife static also gives its controller protection from everything
// with the Effect's own Duration$: a Pump Defined$ You KW$ Protection from
// everything in the Effect's SubAbility$ chain.
func (lc *lowerCtx) cantChangeLifeShielded() bool {
	if lc.face == nil {
		return false
	}
	for _, sa := range lc.face.Abilities {
		if sa == nil || sa.API != "Effect" || !lc.effectNamesCantChangeLife(sa) {
			continue
		}
		dur := sa.Params["Duration"]
		if dur == "" {
			return false
		}
		for sub := sa.Sub; sub != nil; sub = sub.Sub {
			if sub.API == "Pump" && sub.Params["Defined"] == "You" &&
				sub.Params["KW"] == "Protection from everything" && sub.Params["Duration"] == dur {
				return true
			}
		}
	}
	return false
}

// effectNamesCantChangeLife reports that the Effect's StaticAbilities$ list
// names a Mode$ CantChangeLife body.
func (lc *lowerCtx) effectNamesCantChangeLife(sa *cards.SA) bool {
	for _, n := range strings.Split(sa.Params["StaticAbilities"], ",") {
		if body, ok := lc.face.SVars[strings.TrimSpace(n)]; ok && strings.Contains(body, "Mode$ CantChangeLife") {
			return true
		}
	}
	return false
}

package kgen

import "strings"

func init() {
	apiPS("GainControlVariant", (*lowerCtx).gainControlVariant)
}

// gainControlVariant lowers GainControlVariant's ChangeController$ CardOwner
// (gorge gainControlVariantCardOwner, effects/choose_control.go): every
// battlefield permanent AllValid$ admits, listed in object order before any
// control moves, gets a control record giving it to its owner (CR 108.3,
// 613.1b), including one its owner already controls (CR 613.7: the newest
// record). It is OpGainControl with Obj RefNone, the filter F and the
// kop.GcToOwner rider (kernel gainControlSlots). Any other ChangeController$
// value (Random, the direction hand-offs) refuses by name.
func (lc *lowerCtx) gainControlVariant(ps *params) error {
	cc := strings.TrimSpace(ps.str("ChangeController"))
	if !strings.EqualFold(cc, "CardOwner") {
		return refuse("GainControlVariant ChangeController$ %q", cc)
	}
	if ps.peek("AllValid") == "" {
		return refuse("GainControlVariant with no AllValid$")
	}
	for _, k := range []string{"ValidTgts", "NewController", "AddKWs"} {
		if ps.peek(k) != "" {
			return refuse("GainControlVariant CardOwner beside %s$", k)
		}
	}
	allF, err := lc.gainControlAll(ps) // lower_gaincontrolall.go
	if err != nil {
		return err
	}
	dur, err := gainControlDur(ps.str("LoseControl"))
	if err != nil {
		return err
	}
	lc.emit(lInstr{Op: "GainControl", F: allF, CS: "owner|dur=" + dur})
	return nil
}

// gainControlDur maps LoseControl$ (gorge ParseControlDuration) onto the
// kernel's control-record durations: the effect lasts until the first listed
// end, and the layer-2 records (CR 613.1b) model these lists; anything else
// is refused (a silently permanent steal is wrong for any other lifetime).
func gainControlDur(lcv string) (string, error) {
	switch lcv {
	case "EOT":
		return "EOT", nil
	case "":
		return "Permanent", nil
	case "LeavesPlay":
		return "WhileSource", nil
	case "LeavesPlay,LoseControl", "LoseControl,LeavesPlay":
		return "WhileControlSource", nil
	case "UntilTheEndOfYourNextTurn":
		return "YourNextTurn", nil
	}
	return "", refuse("GainControl LoseControl %q", lcv)
}

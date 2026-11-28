package events

import (
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// The ClonePermanent GainThisAbility$ Counter forms. The bare forms index the
// become object's CURRENT face (Amount one-based). CR 707.9b with 113.7a: the
// kept ability is the resolving one, which exists on the stack independently
// of its source, so when the become object's face changed between activation
// and resolution (it became a copy of something else in response) the
// emitter names the face the ability was activated from instead: a locked
// copy layer ("@layer <Seq>", state.CloneLayer.Seq) or the printed face
// ("@printed"). Amount is then a one-based index into THAT face.
const (
	gainThisAbilityCounter = "gain-this-ability"
	gainThisTriggerCounter = "gain-this-trigger"
	gainThisLayerSuffix    = "@layer "
	gainThisPrintedSuffix  = "@printed"
)

func gainThisBase(trigger bool) string {
	if trigger {
		return gainThisTriggerCounter
	}
	return gainThisAbilityCounter
}

// GainThisFromLayer is the Counter for a GainThisAbility$ root found on the
// become object's locked copy layer seq.
func GainThisFromLayer(trigger bool, seq int32) string {
	return gainThisBase(trigger) + gainThisLayerSuffix + strconv.Itoa(int(seq))
}

// GainThisFromPrinted is the Counter for a GainThisAbility$ root found on the
// become object's printed face.
func GainThisFromPrinted(trigger bool) string {
	return gainThisBase(trigger) + gainThisPrintedSuffix
}

// gainThisFace parses a ClonePermanent Counter: ok reports a GainThisAbility$
// form, trigger its trigger flavour, and face the become object's face the
// one-based Amount indexes (nil when the named layer is gone).
func gainThisFace(o *state.Object, counter string) (face *cards.Face, trigger, ok bool) {
	rest, isAbility := strings.CutPrefix(counter, gainThisAbilityCounter)
	if !isAbility {
		var isTrigger bool
		if rest, isTrigger = strings.CutPrefix(counter, gainThisTriggerCounter); !isTrigger {
			return nil, false, false
		}
		trigger = true
	}
	switch {
	case rest == "":
		return o.Face(), trigger, true
	case rest == gainThisPrintedSuffix:
		if o.Card == nil || int(o.FaceIdx) >= len(o.Card.Faces) {
			return nil, trigger, true
		}
		return o.Card.Faces[o.FaceIdx], trigger, true
	}
	n, isLayer := strings.CutPrefix(rest, gainThisLayerSuffix)
	if !isLayer {
		return nil, false, false
	}
	seq, err := strconv.Atoi(n)
	if err != nil {
		return nil, trigger, true
	}
	for _, l := range o.CloneLayers {
		if l.Seq == int32(seq) {
			return l.Face, trigger, true
		}
	}
	return nil, trigger, true
}

// Tests for the canonical form of a resolution "you may" (CR 608.2d; free
// casts CR 601.2, 118.9): gorge's optional one-option pick of a resolving
// effect is the contract's YES / NO, as gaussian poses it (issue #3116).
package main

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

func mayDecision(kind decision.Kind, resume string, min, max, n int, params map[string]string) *decision.Decision {
	d := &decision.Decision{Player: 0, Kind: kind, Min: min, Max: max, Source: state.ObjID(9),
		ResumeKind: resume, ResumeSA: &cards.SA{Params: params}}
	for i := 0; i < n; i++ {
		k := "mode"
		if kind == decision.KChoose {
			k = resume
		}
		d.Options = append(d.Options, decision.Option{Index: i, Kind: k, Obj: state.ObjID(i + 1), Player: 0})
	}
	return d
}

func posedActs(t *testing.T, c *canonGame, buf interface{ String() string }) []uint8 {
	t.Helper()
	_ = c.sink.w.Flush()
	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) != 1 {
		t.Fatalf("posed %d canonical decisions, want 1:\n%s", len(decs), buf.String())
	}
	var acts []uint8
	for _, o := range decs[0].opts {
		acts = append(acts, xcanon.Unpack(o).Act)
	}
	return acts
}

// A resolving "play" ask (free cast of an exiled card or a card in hand, a
// hideaway card), optional with one option, is YES / NO.
func TestResolutionMayIsYesNo(t *testing.T) {
	for name, d := range map[string]*decision.Decision{
		"play": mayDecision(decision.KModes, "play", 0, 1, 1, nil),
	} {
		t.Run(name, func(t *testing.T) {
			c, buf := newTestCanonGame(1)
			c.pol[0] = highestPolicy{}
			c.handle(d)
			acts := posedActs(t, c, buf)
			if len(acts) != 2 || acts[0] != xcanon.ActYes || acts[1] != xcanon.ActNo {
				t.Fatalf("options %v, want [YES NO]", acts)
			}
		})
	}
}

// firstPolicy picks the first sorted canonical option (YES for a "may").
type firstPolicy struct{}

func (firstPolicy) Reset(uint64, uint8) {}

func (firstPolicy) Pick([]uint64, uint8, uint64, *xcanon.CanonCtx) uint16 { return 0 }

// A free cast a resolving "may" offers is still a cast (CR 601.2): after YES
// the cast's own decisions (targets, CR 601.2c) name it as their purpose,
// exactly as a cast announced from priority does (#3155); after NO nothing is
// in progress.
func TestResolutionMayYesOpensTheCast(t *testing.T) {
	c, _ := newTestCanonGame(1)
	c.pol[0] = firstPolicy{}
	c.handle(mayDecision(decision.KModes, "play", 0, 1, 1, nil))
	if c.ctxAct != xcanon.ActCast || c.ctxSrc != state.ObjID(1) {
		t.Fatalf("after YES: ctx act %d src %d, want CAST of object 1", c.ctxAct, c.ctxSrc)
	}

	c, _ = newTestCanonGame(1)
	c.pol[0] = highestPolicy{}
	c.handle(mayDecision(decision.KModes, "play", 0, 1, 1, nil))
	if c.ctxAct != 0 || c.ctxSrc != 0 {
		t.Fatalf("after NO: ctx act %d src %d, want none", c.ctxAct, c.ctxSrc)
	}
}

// A pick that is not one resolution "may" keeps its form: a mandatory ask, a
// list of several objects, a modal ask, and a dig (one card or several, any
// destination): gaussian poses a dig as PICK of the card + DONE (#3116).
func TestResolutionMayIsNarrow(t *testing.T) {
	for name, d := range map[string]*decision.Decision{
		"play min 1":    mayDecision(decision.KModes, "play", 1, 1, 1, nil),
		"play two":      mayDecision(decision.KModes, "play", 0, 1, 2, nil),
		"modes one":     mayDecision(decision.KModes, "modes", 0, 1, 1, nil),
		"dig two":       mayDecision(decision.KChoose, "dig", 0, 1, 2, map[string]string{"DestinationZone": "Battlefield"}),
		"dig to bottom": mayDecision(decision.KChoose, "dig", 0, 1, 1, map[string]string{"DestinationZone": "Library"}),
		"dig one":       mayDecision(decision.KChoose, "dig", 0, 1, 1, map[string]string{"DestinationZone": "Battlefield"}),
	} {
		t.Run(name, func(t *testing.T) {
			c, buf := newTestCanonGame(1)
			c.pol[0] = highestPolicy{}
			c.handle(d)
			_ = c.sink.w.Flush()
			for _, dec := range parseCanonDecisionsWithOpts(t, buf.String()) {
				for _, o := range dec.opts {
					if a := xcanon.Unpack(o).Act; a == xcanon.ActYes || a == xcanon.ActNo {
						t.Fatalf("%s posed as YES/NO", name)
					}
				}
			}
		})
	}
}

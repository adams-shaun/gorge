package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/kop"
)

// TestEarthbendOrderParkKeepsAHeldPre: the earthbend return's CR 616.1 order
// park must not overwrite a pre-entry hold it does not own. earthbendReturnPark
// guards s.g.pre.state != 0 above it; earthbendOrderPark needs the same guard,
// or an answered as-enters choice (state 2) or a hold that outlives priority
// (preReturnCost) is clobbered. The refused park leaves the hold exactly as it
// was, so the choice+order case stays the declared entryorder stall rather than
// asking the choice twice.
func TestEarthbendOrderParkKeepsAHeldPre(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state uint8
		kind  uint8
		val   objWord
	}{
		{"answered as-enters choice", 2, akColor, objWord(1)},
		{"return cost hold", preReturnCost, akNumber, objWord(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEntFix(t)
			sc, s, k := e.sc, e.sc.s, e.sc.k
			c := sc.perm(e.untapC, 0) // the "lands you control enter untapped" body
			if !sc.onBF(c) || !k.gen.anyEntUntap {
				t.Fatalf("untap body on battlefield %v anyEntUntap %v, want the competition the park reads", sc.onBF(c), k.gen.anyEntUntap)
			}
			o := sc.obj(e.tapLand, 0)
			s.place(o, kop.ZoneGraveyard, false)
			if s.objs[o].zone != kop.ZoneGraveyard {
				t.Fatalf("zone %d, want the tap land in the graveyard", s.objs[o].zone)
			}
			want := preAsk{obj: o, kind: tc.kind, state: tc.state, val: tc.val}
			s.g.pre = want
			if s.earthbendOrderPark(k, o) {
				t.Fatalf("parked the order ask over a held pre (state %d): the hold is clobbered", tc.state)
			}
			if s.g.pre != want {
				t.Fatalf("pre %+v, want the held %+v untouched", s.g.pre, want)
			}
			if s.g.ro.n != 0 || s.g.ro.pcol != 0 {
				t.Fatalf("order header %+v, want no ask posed", s.g.ro.replHdr)
			}
		})
	}
}

// TestEarthbendChoiceUnderOrderDoesNotReask: an earthbent land with an
// as-enters choice (a Thriving land's "enters tapped. As it enters, choose a
// color") returning beside an "enter untapped" body. The choice is asked once
// and its answer is the value the entry records; the tap/untap competition the
// order ask cannot park here stays the declared StallEntryOrder, never a
// second choice ask after the entry.
func TestEarthbendChoiceUnderOrderDoesNotReask(t *testing.T) {
	e := newEntFix(t)
	sc, s, k := e.sc, e.sc.s, e.sc.k
	c := sc.perm(e.untapC, 0) // the "lands you control enter untapped" body (Spelunking)
	if !sc.onBF(c) || !k.gen.anyEntUntap {
		t.Fatalf("untap body on battlefield %v anyEntUntap %v, want the competition the park reads", sc.onBF(c), k.gen.anyEntUntap)
	}
	o := sc.obj(e.choiceLand, 0)
	s.place(o, kop.ZoneGraveyard, false)
	if s.objs[o].zone != kop.ZoneGraveyard {
		t.Fatalf("zone %d, want the choice land in the graveyard", s.objs[o].zone)
	}
	trig := stackEntry{kind: seTrigger, obj: NoObj, trigObj: o, srcVer: s.objs[o].ver, card: e.choiceLand, ab: abDelayed, ctrl: 0, trigAmt: int16(kop.OpEarthbendReturn)}
	s.stack[0], s.sp = trig, 1
	s.res = resCtx{e: trig, active: true, lastTok: NoObj, eachObj: NoObj}
	s.ctl = ctlResolve
	s.resolveDelayed(k, &trig)
	if s.res.ask != raGenRetChoice || s.g.pre.state != preEarthbendRet {
		t.Fatalf("ask %d pre %+v, want the as-enters colour ask with the card in the graveyard", s.res.ask, s.g.pre)
	}
	if z := s.objs[o].zone; z != kop.ZoneGraveyard {
		t.Fatalf("zone %d, want the choice land still in the graveyard while its colour is asked", z)
	}
	d := s.Step()
	if d.Kind != DkChoose || d.Sub != ChGenColor || d.N < 1 {
		t.Fatalf("decision %d/%d options %d, want the as-enters colour ask", d.Kind, d.Sub, d.N)
	}
	want := objWord(d.Options[0].Mode())
	s.applyResolveGen(k, d.Options[0])
	if !sc.onBF(o) {
		t.Fatalf("zone %d, want the answered land entered", s.objs[o].zone)
	}
	if got := s.perms[s.objs[o].slot].chosen; got != want {
		t.Fatalf("chosen %d, want the answered colour %d", got, want)
	}
	if s.g.nask != 0 {
		t.Fatalf("%d queued asks, want none: the answered choice must not be asked again", s.g.nask)
	}
	if s.g.stalled != StallEntryOrder {
		t.Fatalf("stalled %d, want the declared StallEntryOrder (the order ask cannot park this competition)", s.g.stalled)
	}
}

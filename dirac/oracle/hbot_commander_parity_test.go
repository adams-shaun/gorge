package oracle

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/dirac/search/hbot"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestHBotParityCommanderPods is TestHBotParityFourSeat's commander half, in
// four-seat cmd5 pods: the native port reads its own commander in the
// command zone as gorge's bot does (CR 903.8, 903.9a). Every priority
// decision at which gorge offers that cast, every commander-zone ask, and
// every attacker and blocker declaration (the commander damage clock, CR
// 903.10a) agrees.
func TestHBotParityCommanderPods(t *testing.T) {
	t.Parallel()

	c, names := cmd5MiniCorpus(t, 40)
	set, err := cardset.ByName("cmd5")
	if err != nil {
		t.Skipf("no cmd5 table (make dirac-tables): %v", err)
	}
	set = cardset.AllowUnverified(set)
	decks := make([]PoolDeck, len(names))
	for i, n := range names {
		decks[i] = PoolDeck{Name: n}
	}
	mk := func(tbl *kop.Table) KernelBot { return hbot.New(HBotFactsSet(c.Reg, tbl, nil, set)) }
	casts, offered, zones, attackers, blockers := 0, 0, 0, 0, 0
	other := map[string][2]int{}
	for i := range 12 {
		p := PodAt(decks, i, 1, 4)
		// commander marks the decisions this test holds, in record order
		// (combat declarations are held by kind, below)
		var commander []bool
		observe := func(x *PickCtx, gorge []Canon) {
			gd := x.G.E.Pending()
			held := false
			switch gd.Kind {
			case decision.KPriority:
				for _, a := range gd.PaymentActions {
					if o := x.G.E.G.Obj(a.Cast.Object); o != nil && o.Zone == state.ZCommand {
						held = true
						offered++
						if len(gorge) == 1 && gorge[0].Kind() == ActCast && gorge[0].Src() == x.G.InstRef(a.Cast.Object) {
							casts++
						}
						break
					}
				}
			case decision.KCommanderZone:
				held = true
				zones++
			}
			commander = append(commander, held)
		}
		res, err := HBotParityPod(c, p.Decks(), p.Seed, Config{GorgeAutopaySurface: true, PassElision: true}, 1500, mk,
			HBotParityOptions{Set: set, Observe: observe})
		if err != nil {
			t.Fatalf("pod %d: %v", i, err)
		}
		if len(res.Recs) != len(commander) {
			t.Fatalf("pod %d: %d records for %d decisions", i, len(res.Recs), len(commander))
		}
		for j, r := range res.Recs {
			if r.Unoffered {
				continue
			}
			combat := r.Kind == "attackers" || r.Kind == "blockers"
			if !commander[j] && !combat {
				x := other[r.Kind]
				x[0]++
				if !r.Agree {
					x[1]++
					t.Logf("pod %d (no commander offer): %s", i, r.Where)
				}
				other[r.Kind] = x
				continue
			}
			if r.Kind == "attackers" {
				attackers++
			} else if r.Kind == "blockers" {
				blockers++
			}
			if !r.Agree {
				t.Errorf("pod %d: %s", i, r.Where)
			}
		}
	}
	t.Logf("commander offered at %d decisions, cast at %d, %d commander-zone asks, %d attackers and %d blockers held; elsewhere %v",
		offered, casts, zones, attackers, blockers, other)
	if offered < 20 || casts < 10 || zones < 1 || attackers < 100 || blockers < 50 {
		t.Fatalf("reach: commander offered at %d decisions, cast at %d, %d commander-zone asks, %d attackers and %d blockers held",
			offered, casts, zones, attackers, blockers)
	}
}

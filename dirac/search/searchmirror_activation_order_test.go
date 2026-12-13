package search_test

import (
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/dirac/oracle"
)

// searchMirrorActivationPod is the cmd5 pod whose priority decisions hold a
// hand ability and a battlefield ability on the same candidate list: azmcts
// keeps gorge's option order for them, which is not the decision order the
// kernel keeps.
const searchMirrorActivationPod = 51

// TestSearchMirrorOrdersPriorityActivations holds the two searches' priority
// candidate order equal where a decision offers a hand ability beside a
// battlefield one. Equal lists must give every candidate the same visits and
// pick the same one. azmcts lists the non-payment plays in gorge's option
// order, and dirac/search mirrors that order with gorgeActivateRank (gorge's
// ability walk). On the decision this pod reaches first, the kernel's
// decision order lists the hand ability first and loses the visit tie. The
// test fails only where the two lists hold the same candidates in another
// order.
func TestSearchMirrorOrdersPriorityActivations(t *testing.T) {
	set, c, decks := cmd5MirrorSetup(t)
	p := oracle.PodAt(decks, searchMirrorActivationPod, 1, 4)
	m, tbl, err := oracle.SetMatchupN(set, c, p.Decks(), 0)
	if err != nil {
		t.Fatalf("pod %d: %v", searchMirrorActivationPod, err)
	}
	res, err := oracle.SearchMirrorPod(m, tbl, set, p.Seed, [4]uint64{11, 22, 33, 44}, 10)
	if err != nil {
		t.Fatalf("pod %d: %v", searchMirrorActivationPod, err)
	}
	priority := 0
	for _, k := range res.Kinds {
		if k == "priority" {
			priority++
		}
	}
	if priority == 0 {
		t.Fatalf("pod %d compared no priority decision", searchMirrorActivationPod)
	}
	for i := range res.Mismatches {
		d := &res.Mismatches[i]
		if d.Kind != "priority" || (d.What != oracle.MirrorChoice && d.What != oracle.MirrorVisits) {
			continue
		}
		// Only an order parting is this test's: the same candidates listed
		// in another order. A visit parting over equal order has other
		// causes (TestSearchMirrorsAzmctsFourSeat's record).
		if slices.Equal(d.Gorge, d.Kernel) {
			continue
		}
		t.Errorf("pod %d: the priority candidate order parts: %s", searchMirrorActivationPod, d)
	}
}

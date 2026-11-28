package oracle

import (
	"strconv"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
)

// GainControlVariant ChangeController$ CardOwner (dirac/kgen/
// lower_gaincontrolvariant.go; kernel act_gaincontrolowner.go, gorge
// gainControlVariantCardOwner): Homeward Path, Trostani Discordant, Brooding
// Saurian and Alicia Masters hand every permanent their filter admits back to
// its owner, per object, beside until-end-of-turn steals (Threaten, Act of
// Treason) and lasting ones (Control Magic, Mind Control, Sower of
// Temptation). A four-seat pod of two steal decks and two return decks, so a
// creature one seat stole from another goes home when a third activates
// Homeward Path, and a later steal layers over the owner's record.
func kgcoDecks() [4][]string {
	expand := func(es []cardset.Entry) []string {
		var out []string
		for _, e := range es {
			for range e.Count {
				out = append(out, e.Name)
			}
		}
		return out
	}
	steal := expand([]cardset.Entry{
		{Name: "Homeward Path", Count: 4}, {Name: "Threaten", Count: 3}, {Name: "Act of Treason", Count: 3},
		{Name: "Control Magic", Count: 3}, {Name: "Mind Control", Count: 2}, {Name: "Sower of Temptation", Count: 2},
		{Name: "Grizzly Bears", Count: 2}, {Name: "Hill Giant", Count: 3}, {Name: "Alicia Masters, Skilled Sculptor", Count: 2},
		{Name: "Island", Count: 8}, {Name: "Mountain", Count: 8},
	})
	home := expand([]cardset.Entry{
		{Name: "Homeward Path", Count: 4}, {Name: "Trostani Discordant", Count: 2}, {Name: "Brooding Saurian", Count: 2},
		{Name: "Grizzly Bears", Count: 4}, {Name: "Craw Wurm", Count: 3}, {Name: "Control Magic", Count: 3},
		{Name: "Sower of Temptation", Count: 2}, {Name: "Mind Control", Count: 2},
		{Name: "Forest", Count: 7}, {Name: "Island", Count: 7}, {Name: "Plains", Count: 4},
	})
	return [4][]string{steal, home, append([]string(nil), steal...), append([]string(nil), home...)}
}

// kgcoRun plays seeds lo..hi of the pod (the seed rotates the seats, bit 2
// picks the autopay surface) and returns the first divergence ("" if none)
// and the games that ended in a declared kernel stall.
func kgcoRun(t *testing.T, lo, hi uint64) (div string, stalls map[string]int) {
	div, stalls, _ = kgcoRunTurns(t, lo, hi)
	return div, stalls
}

// kgcoRunTurns is kgcoRun that also returns the turns the games reached.
func kgcoRunTurns(t *testing.T, lo, hi uint64) (div string, stalls map[string]int, turns int) {
	t.Helper()
	reg := synthReg(t)
	set, err := cardset.RawByName("gctoowner")
	if err != nil {
		t.Fatal(err)
	}
	base := kgcoDecks()
	stalls = map[string]int{}
	for seed := lo; seed <= hi; seed++ {
		var decks [4][]string
		for i := range decks {
			decks[i] = base[(i+int(seed))%4]
		}
		tbl, _, err := set.MatchupN(podFixtureLists(t, decks[:]))
		if err != nil {
			t.Fatal(err)
		}
		r := &Repro{Format: reproFormat, Decks: [2]string{"x0", "x1"}, Cards: [2][]string{decks[0], decks[1]},
			MoreDecks: []string{"x2", "x3"}, MoreCards: [][]string{decks[2], decks[3]}, Seed: seed, PassElision: true, Surface: "full"}
		if seed/4%2 == 1 {
			r.Surface = "autopay"
		}
		m, err := r.Matchup(reg)
		if err != nil {
			t.Fatal(err)
		}
		rc := r.RunConfig()
		rc.MaxDecisions, rc.MaxTurns = 4000, 40
		k, err := SetSide(set, tbl, rc.Config)(m, seed)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		pol := castFirstPolicy(seed)
		if seed%8 == 0 {
			pol = RandomPolicy(seed)
		}
		res := Lockstep(m, seed, k, pol, rc)
		turns += int(res.Turns)
		CloseSide(k)
		if len(res.Stall) >= len(KernelStallPrefix) && res.Stall[:len(KernelStallPrefix)] == KernelStallPrefix {
			stalls[res.Stall]++
		}
		if res.StallUnmodelled {
			return "unmodelled stall " + res.Stall + " seed " + strconv.FormatUint(seed, 10), stalls, turns
		}
		if d := res.Div; d != nil {
			lo := max(d.At-8, 0)
			t.Logf("seed %d last actions %v\ndiff %v %s %v / %v", seed, actionStrings(res.Actions[lo:d.At]), d.Diff, d.Detail, d.RefOptions, d.KerOptions)
			return d.What + " " + d.Field + " seed " + strconv.FormatUint(seed, 10), stalls, turns
		}
	}
	return "", stalls, turns
}

// TestGainControlToOwnerLockstep: 64 four-seat games agree with gorge at
// every decision, with owner returns made, at least one of them three-way
// (stolen from one seat, returned by a third) and a later steal of a
// permanent back under its owner's record. A capacity stall is reported as a
// declared stall, never a divergence.
func TestGainControlToOwnerLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	st := &dirac.GcvOwnerStats
	div, stalls, turns := kgcoRunTurns(t, 1, 64)
	t.Logf("owner grants %d, moves %d, three-way returns %d, later steals over an owner record %d; %d turns played; declared stalls %v",
		st.Grants.Load(), st.Moves.Load(), st.ThreeWay.Load(), st.ReSteal.Load(), turns, stalls)
	if div != "" {
		t.Fatalf("diverged: %s", div)
	}
	if st.Moves.Load() == 0 {
		t.Error("no owner grant ever moved a permanent")
	}
	if st.ThreeWay.Load() == 0 {
		t.Error("no three-way return (stolen from one seat, returned by a third)")
	}
	if st.ReSteal.Load() == 0 {
		t.Error("no later steal of a permanent back under its owner's record")
	}
}

// TestGainControlToOwnerMutation: with DebugGcvOwnerSelf each permanent goes
// to the resolving player instead of its owner, and some game diverges.
func TestGainControlToOwnerMutation(t *testing.T) {
	if isolate(t) {
		return
	}
	dirac.DebugGcvOwnerSelf = true
	defer func() { dirac.DebugGcvOwnerSelf = false }()
	div, _ := kgcoRun(t, 1, 64)
	if div == "" {
		t.Fatal("no game diverged with each permanent given to the resolving player")
	}
	t.Logf("mutation diverged: %s", div)
}

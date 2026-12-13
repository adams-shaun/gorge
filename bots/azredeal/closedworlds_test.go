package azredeal

import (
	"fmt"
	"slices"
	"testing"

	"github.com/adams-shaun/gorge/bots"
	"github.com/adams-shaun/gorge/bots/azmcts"
	"github.com/adams-shaun/gorge/bots/searchprobe"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// TestClosedMaxNWorldsReachesTheSeat: the worlds count a host passes reaches
// the seat's azmcts SeatConfig.Worlds with the closed max^n search around
// it, zero is the fresh-deal default, and a negative count is refused.
func TestClosedMaxNWorldsReachesTheSeat(t *testing.T) {
	b := podBelief(t)
	if err := EnableClosedMaxNWorlds(b, 8, -1); err == nil {
		t.Error("negative worlds were accepted")
	}
	for _, worlds := range []int{0, 5} {
		s, err := ClosedMaxNWorldsFactory(b, 8, worlds)(bots.Options{Seed: 3, AutoPayMana: true})
		if err != nil {
			t.Fatal(err)
		}
		c := s.(*hostedSeat).SearchConfig()
		if c.Worlds != worlds || c.World != azmcts.WorldRedealClosed || c.Belief != b ||
			!c.Search.OpponentNodes || !c.Search.MaxN || c.Search.Sims != 8 {
			t.Errorf("worlds %d: config worlds %d, world %v, max^n %v, sims %d", worlds, c.Worlds, c.World, c.Search.MaxN, c.Search.Sims)
		}
	}
	s, err := ClosedMaxNFactory(b, 8)(bots.Options{Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	if w := s.(*hostedSeat).SearchConfig().Worlds; w != 0 {
		t.Errorf("ClosedMaxNFactory worlds %d, want 0 (a fresh deal per simulation)", w)
	}
}

// closedWorldsTurns caps the worlds games: enough turns for the seat to
// search every kind a few times, inside the test budget.
const closedWorldsTurns = 8

// playClosedWorlds plays the capped pod game with the closed max^n seat at
// seat 0 over worlds deals at sims simulations.
func playClosedWorlds(t *testing.T, sims, worlds int) podRun {
	t.Helper()
	b := podBelief(t)
	return playPodTurns(t, podSeed, 0, func(c *azmcts.SeatConfig) {
		*c = closedMaxNConfig(bots.Options{}, b, sims, worlds)
	}, closedWorldsTurns)
}

// TestClosedMaxNWorldsIsDeterministic: with five reused deals, as with a
// fresh deal per simulation, a seed plays one game: two runs reach the same
// chain head, and the search was asked and answered without a refused root.
func TestClosedMaxNWorldsIsDeterministic(t *testing.T) {
	if testing.Short() {
		t.Skip("plays 4-seat Commander games")
	}
	t.Parallel()
	for _, worlds := range []int{0, 5} {
		var runs [2]podRun
		for i := range runs {
			runs[i] = playClosedWorlds(t, maxnPodSims*2, worlds)
		}
		searched := 0
		for _, d := range runs[0].diags {
			if d.Searched {
				searched++
			}
			if d.Refused != "" || d.Stats.RootRefused > 0 {
				t.Errorf("worlds %d seq %d: the honest root was refused: %q", worlds, d.Seq, d.Refused)
			}
		}
		if searched == 0 {
			t.Fatalf("worlds %d: the seat never answered from the search", worlds)
		}
		if a, b := runs[0].e.L.Head(), runs[1].e.L.Head(); a != b {
			t.Errorf("worlds %d: the same seed gave two games: head %s, then %s", worlds, a, b)
		}
	}
}

// closedWorldsCostTurns caps the cost games: six rounds of the pod.
const closedWorldsCostTurns = 24

// TestClosedMaxNWorldsCostFresh and TestClosedMaxNWorldsCostFive log the
// searched decisions' wall ms at the hosted simulation budget
// (ClosedMaxNSims) with a fresh deal per simulation and with five reused
// deals: the -pod-bot-worlds cost note, one test a setting so each fits the
// budget. The mulligan asks, on their own budget, are reported apart. They
// are measurements, not bounds; each checks only that the seat searched.
func TestClosedMaxNWorldsCostFresh(t *testing.T) { closedWorldsCost(t, 0) }

func TestClosedMaxNWorldsCostFive(t *testing.T) { closedWorldsCost(t, 5) }

func closedWorldsCost(t *testing.T, worlds int) {
	if testing.Short() {
		t.Skip("plays a 4-seat Commander game at the hosted budget")
	}
	t.Parallel()
	b := podBelief(t)
	run := playPodTurns(t, podSeed, 0, func(c *azmcts.SeatConfig) {
		*c = closedMaxNConfig(bots.Options{}, b, ClosedMaxNSims, worlds)
	}, closedWorldsCostTurns)
	var play, mull []float64
	for _, d := range run.diags {
		switch {
		case !d.Searched:
		case d.Kind == "mulligan":
			mull = append(mull, d.MS)
		default:
			play = append(play, d.MS)
		}
	}
	if len(play) == 0 {
		t.Fatalf("worlds %d: the seat never searched", worlds)
	}
	t.Logf("worlds %d, %d sims, %d turns, %.0f ms wall: %s; mulligan %s", worlds, ClosedMaxNSims, run.out.Turns, run.wallMS, msStats(play), msStats(mull))
}

// msStats is "n decisions, mean M ms, p95 P ms, max X ms".
func msStats(ms []float64) string {
	if len(ms) == 0 {
		return "none"
	}
	ms = slices.Clone(ms)
	slices.Sort(ms)
	sum := 0.0
	for _, m := range ms {
		sum += m
	}
	return fmt.Sprintf("%d decisions, mean %.0f ms, p95 %.0f ms, max %.0f ms", len(ms), sum/float64(len(ms)), ms[(len(ms)*95)/100], ms[len(ms)-1])
}

// TestClosedMaxNImageDecksBelief plays the capped pod game with the belief the
// master-edh.net Deployment loads (-pod-bot-decks=/app/decks, the image's
// copy of testkit/testutil/decks: Commander and constructed lists together)
// over five deals: no honest root is refused and no deal fails, so the
// mixed corpus closes a Commander pod's lists.
func TestClosedMaxNImageDecksBelief(t *testing.T) {
	if testing.Short() {
		t.Skip("plays a 4-seat Commander game")
	}
	t.Parallel()
	b, err := searchprobe.LoadBeliefDir(testutil.CorpusRegistry(t), "../../testkit/testutil/decks", "")
	if err != nil {
		t.Fatal(err)
	}
	run := playPodTurns(t, podSeed, 0, func(c *azmcts.SeatConfig) {
		*c = closedMaxNConfig(bots.Options{}, b, maxnPodSims*2, 5)
	}, closedWorldsTurns*3)
	searched := 0
	for _, d := range run.diags {
		if d.Searched {
			searched++
		}
		if d.Refused != "" || d.Stats.RootRefused > 0 || d.Stats.RedealRefused > 0 || d.Stats.BadWorlds > 0 {
			t.Errorf("seq %d: refused %q, root refused %d, redeal refused %d, bad worlds %d",
				d.Seq, d.Refused, d.Stats.RootRefused, d.Stats.RedealRefused, d.Stats.BadWorlds)
		}
	}
	if searched == 0 {
		t.Fatal("the seat never answered from the search")
	}
}

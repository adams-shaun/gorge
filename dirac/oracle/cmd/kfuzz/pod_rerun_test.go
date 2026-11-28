package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
)

// TestPodPairsCapThePodCount: a pod run's -pairs caps -pods, so a rerun of one
// pod from a larger run (-pods 400 -first-pair 5 -pairs 1) deals and plays
// exactly the pod -first-pair names. PodAt makes pod p a pure function of
// (seed, p), so the one game is the same pod the larger run played.
func TestPodPairsCapThePodCount(t *testing.T) {
	corpus, err := cardset.CorpusDir()
	if err != nil {
		t.Skipf("gorge corpus: %v", err)
	}
	if _, err := os.Stat(filepath.Join(corpus, "cardsfolder")); err != nil {
		t.Skipf("gorge corpus has no cardsfolder: %v", err)
	}
	cardsettest.Synth(t, "std-fdn")
	code, stdout, stderr := runKFuzz(t, "-synth", "std-fdn", "-seats", "4", "-pods", "6", "-first-pair", "5",
		"-pairs", "1", "-policy", "heuristic", "-seed", "1", "-surface", "full", "-mulligans", "0",
		"-shrink", "0", "-workers", "1")
	if code > 1 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "std-fdn pods (4 seats): 1 games") {
		t.Errorf("-pods 6 -first-pair 5 -pairs 1 did not play exactly pod 5:\n%s", stdout)
	}
}

// TestPodCountWithoutASmallerPairs: the default -pairs does not cap -pods, and
// an explicit -pairs above it does not raise it either. Only an explicit
// -pairs below -pods selects a range (the replay above), so the evidence
// script's -pods 400 -pairs 1500 still plays 400 pods.
func TestPodCountWithoutASmallerPairs(t *testing.T) {
	corpus, err := cardset.CorpusDir()
	if err != nil {
		t.Skipf("gorge corpus: %v", err)
	}
	if _, err := os.Stat(filepath.Join(corpus, "cardsfolder")); err != nil {
		t.Skipf("gorge corpus has no cardsfolder: %v", err)
	}
	cardsettest.Synth(t, "std-fdn")
	for _, c := range []struct {
		name string
		args []string
		want int
	}{
		{"pods alone", []string{"-pods", "3"}, 3},
		{"pairs above pods", []string{"-pods", "3", "-pairs", "10"}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := append([]string{"-synth", "std-fdn", "-seats", "4", "-seed", "1", "-surface", "full",
				"-shrink", "0", "-workers", "1"}, c.args...)
			code, stdout, stderr := runKFuzz(t, args...)
			if code > 1 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if got := podsAttempted(stdout); got != c.want {
				t.Errorf("%v posed %d pods, want %d:\n%s", c.args, got, c.want, stdout)
			}
		})
	}
}

// podsAttempted is a synth run's posed pods: the games it played plus the pods
// a refusal skipped, from the legacy verdict line.
func podsAttempted(stdout string) int {
	m := regexp.MustCompile(`std-fdn: (\d+) games \((\d+) skipped as unsupported\)`).FindStringSubmatch(stdout)
	if m == nil {
		return -1
	}
	games, _ := strconv.Atoi(m[1])
	skipped, _ := strconv.Atoi(m[2])
	return games + skipped
}

// TestPodRerunHintKeepsPods: a pod run's rerun line keeps the run's -pods and
// -cmd-mini and appends -first-pair P -pairs 1, so pasting it replays that one
// pod under the same pod configuration. The appended -pairs caps the pods (the
// test above), so the hint is not the 400-pod run again.
func TestPodRerunHintKeepsPods(t *testing.T) {
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })
	os.Args = []string{"kfuzz", "-kernel", "hosted-cmdr", "-seats", "4", "-pods", "400", "-cmd-mini", "60",
		"-first-pair", "0", "-pairs", "400", "-seed", "1", "-policy", "heuristic"}
	got := rerunCmd(5)
	for _, want := range []string{"-pods 400", "-cmd-mini 60"} {
		if !strings.Contains(got, want) {
			t.Errorf("rerunCmd dropped %q: %q", want, got)
		}
	}
	if !strings.HasSuffix(got, "-first-pair 5 -pairs 1") {
		t.Errorf("rerunCmd does not end at the one pod's range: %q", got)
	}
}

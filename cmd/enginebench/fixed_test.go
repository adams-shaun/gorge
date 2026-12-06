// Tests for the fixed cross-engine policy, scripted start loader, fdc-common
// pod loading, and per-game digest format in cmd/enginebench.
//
// NOTE: Numbers collected on a loaded machine are not valid benchmark results.
// Measure only on an idle machine through scripts/perf-compare.sh.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

func TestFixedDigestFormat(t *testing.T) {
	row := digestRow{
		Seed:      42,
		Turns:     17,
		Lands:     29,
		Casts:     14,
		Attackers: 21,
		Life:      []int32{0, 15, 0, 0},
		Winner:    1,
	}
	got := row.format()
	want := "42\t17\t29\t14\t21\t0,15,0,0\t1"
	if got != want {
		t.Fatalf("digest = %q, want %q", got, want)
	}
	fields := strings.Split(got, "\t")
	if len(fields) != 7 {
		t.Fatalf("expected 7 tab-separated fields, got %d", len(fields))
	}
}

func TestFixedPolicyUnitDecisions(t *testing.T) {
	// Minimal engine state for unit-testing fixedPolicy.decide directly.
	g := state.NewGame([]string{"deck-1", "deck-2", "deck-3", "deck-4"})
	g.Active = 0
	g.Turn = 1
	g.Step = state.StepMain1
	g.Players[1].Lost = true // seat 2 is the lowest live opponent for seat 0

	e := &rules.Engine{G: g}
	fp := newFixedPolicy(4, nil)
	// Assign deterministic post-deal slots.
	fp.slots[10] = 2 // lower slot land / spell
	fp.slots[11] = 5 // higher slot land / spell
	fp.slots[20] = 1 // attacker A (lower slot)
	fp.slots[21] = 4 // attacker B (higher slot)

	// 1. Precombat main first priority: lowest-slot land.
	dLand := &decision.Decision{
		Seq:    1,
		Player: 0,
		Kind:   decision.KPriority,
		Min:    1,
		Max:    1,
		Options: []decision.Option{
			{Index: 0, Kind: "play_land", Obj: 11},
			{Index: 1, Kind: "play_land", Obj: 10},
			{Index: 2, Kind: "pass"},
		},
	}
	in, kind := fp.decide(e, dLand)
	if kind != actLand || len(in.Choices) != 1 || in.Choices[0] != 1 {
		t.Fatalf("main1 first land: got (%+v, %v), want choice 1 (actLand)", in, kind)
	}

	// 2. Precombat main second priority on same turn: commander when listed.
	dCmd := &decision.Decision{
		Seq:    2,
		Player: 0,
		Kind:   decision.KPriority,
		Min:    1,
		Max:    1,
		Options: []decision.Option{
			{Index: 0, Kind: "pass"},
		},
		PaymentActions: []decision.PaymentAction{
			{
				ID:   "cmd-1",
				Cast: decision.PlannedCast{Object: 99, Origin: "command_zone"},
				Plans: []decision.PaymentPlan{
					{ID: "p0"},
				},
			},
		},
	}
	in, kind = fp.decide(e, dCmd)
	if kind != actCast || in.Payment == nil || in.Payment.ActionID != "cmd-1" {
		t.Fatalf("main1 commander: got (%+v, %v), want Payment cmd-1 (actCast)", in, kind)
	}

	// 3. Postcombat main: lowest-slot castable spell via auto-pay plan.
	g.Step = state.StepMain2
	dCast := &decision.Decision{
		Seq:    3,
		Player: 0,
		Kind:   decision.KPriority,
		Min:    1,
		Max:    1,
		Options: []decision.Option{
			{Index: 0, Kind: "ability", Obj: 30},
			{Index: 1, Kind: "pass"},
		},
		PaymentActions: []decision.PaymentAction{
			{ID: "hi", Cast: decision.PlannedCast{Object: 11, Origin: "hand"}, Plans: []decision.PaymentPlan{{ID: "p0"}}},
			{ID: "lo", Cast: decision.PlannedCast{Object: 10, Origin: "hand"}, Plans: []decision.PaymentPlan{{ID: "p0"}}},
		},
	}
	in, kind = fp.decide(e, dCast)
	if kind != actCast || in.Payment == nil || in.Payment.ActionID != "lo" {
		t.Fatalf("main2 cast: got (%+v, %v), want Payment lo (actCast)", in, kind)
	}

	// 4. Postcombat main with no castable spells: first ability, at most 4/turn.
	dAb := &decision.Decision{
		Seq:    4,
		Player: 0,
		Kind:   decision.KPriority,
		Min:    1,
		Max:    1,
		Options: []decision.Option{
			{Index: 0, Kind: "ability", Obj: 30},
			{Index: 1, Kind: "ability", Obj: 31},
			{Index: 2, Kind: "pass"},
		},
	}
	for k := 0; k < maxFixedActivations; k++ {
		in, kind = fp.decide(e, dAb)
		if kind != actAbility || len(in.Choices) != 1 || in.Choices[0] != 0 {
			t.Fatalf("ability %d: got (%+v, %v), want choice 0 (actAbility)", k, in, kind)
		}
	}
	// 5th activation on the same turn must pass.
	in, kind = fp.decide(e, dAb)
	if kind != actNone || len(in.Choices) != 1 || in.Choices[0] != 2 {
		t.Fatalf("5th ability same turn: got (%+v, %v), want pass (choice 2)", in, kind)
	}

	// 5. Attackers: attack with everything at lowest live opponent (seat 2),
	// ordered by slot (obj 20 before obj 21).
	dAtk := &decision.Decision{
		Seq:    5,
		Player: 0,
		Kind:   decision.KAttackers,
		Min:    0,
		Max:    4,
		Options: []decision.Option{
			{Index: 0, Kind: "attack", Obj: 21, Player: 3, Group: "21"},
			{Index: 1, Kind: "attack", Obj: 21, Player: 2, Group: "21"},
			{Index: 2, Kind: "attack", Obj: 20, Player: 3, Group: "20"},
			{Index: 3, Kind: "attack", Obj: 20, Player: 2, Group: "20"},
		},
	}
	in, kind = fp.decide(e, dAtk)
	if kind != actAttack || len(in.Choices) != 2 || in.Choices[0] != 3 || in.Choices[1] != 1 {
		t.Fatalf("attackers: got (%+v, %v), want [3 1] (actAttack)", in, kind)
	}

	// 6. Blockers: never block.
	dBlk := &decision.Decision{
		Seq:    6,
		Player: 2,
		Kind:   decision.KBlockers,
		Min:    0,
		Max:    2,
		Options: []decision.Option{
			{Index: 0, Kind: "block", Obj: 40, Attacker: 20},
		},
	}
	in, kind = fp.decide(e, dBlk)
	if kind != actNone || len(in.Choices) != 0 {
		t.Fatalf("blockers: got (%+v, %v), want empty choices", in, kind)
	}

	// 7. Commander zone: return to command zone.
	dCmdZone := &decision.Decision{
		Seq:    7,
		Player: 0,
		Kind:   decision.KCommanderZone,
		Min:    1,
		Max:    1,
		Options: []decision.Option{
			{Index: 0, Kind: "command_zone"},
			{Index: 1, Kind: "leave"},
		},
	}
	in, _ = fp.decide(e, dCmdZone)
	if len(in.Choices) != 1 || in.Choices[0] != 0 {
		t.Fatalf("commander zone: got %+v, want choice 0", in)
	}
}

func TestFixedStartAndSeedListLoaders(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(dir, "seeds.txt")
	if err := os.WriteFile(seedPath, []byte("# comment\n11\n\n29\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seeds, err := loadSeedList(seedPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(seeds) != 2 || seeds[0] != 11 || seeds[1] != 29 {
		t.Fatalf("seeds = %v, want [11 29]", seeds)
	}

	fp := 2
	s1 := uint64(29)
	startPath := filepath.Join(dir, "start.json")
	raw, err := json.Marshal([]startEntryJSON{
		{
			Seed:        &s1,
			FirstPlayer: &fp,
			Seats: []startSeatJSON{
				{Hand: []int{1, 2, 3, 4, 5, 6, 7}, Library: []int{8, 9, 10}},
				{Hand: []int{1, 2, 3, 4, 5, 6, 7}, Library: []int{8, 9, 10}},
				{Hand: []int{1, 2, 3, 4, 5, 6, 7}, Library: []int{8, 9, 10}},
				{Hand: []int{1, 2, 3, 4, 5, 6, 7}, Library: []int{8, 9, 10}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(startPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	spec, gotFP := sf.forGame(0, 29)
	if spec == nil || len(spec.Seats) != 4 || gotFP == nil || *gotFP != 2 {
		t.Fatalf("forGame(0, 29) = (%+v, %v), want 4 seats and first_player=2", spec, gotFP)
	}
}

func TestFixedPodCommonDigestDeterministic(t *testing.T) {
	reg := testutil.CorpusRegistry(t)
	// Build a temporary 4-deck fdc-common directory from the repo's FDC decks
	// without embedding any card or precon names here.
	deckDir := t.TempDir()
	for i := 0; i < 4; i++ {
		f, err := testutil.LoadRepoDeckFile(fdcDecks[i])
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(deckDir, "deck-"+strconv.Itoa(i+1)+".json")
		if err := os.WriteFile(outPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	w := workload{reg: reg, deckDir: deckDir, paidManaCensus: true}

	// Zero-game RSS floor run writes an empty digest.
	zeroDigest := filepath.Join(t.TempDir(), "zero.tsv")
	var r0 result
	if err := runFixed(&r0, w, fixedRunOpts{pair: "fdc-common", games: 0, digestPath: zeroDigest}); err != nil {
		t.Fatal(err)
	}
	zb, err := os.ReadFile(zeroDigest)
	if err != nil || len(zb) != 0 {
		t.Fatalf("0-game digest: len=%d err=%v, want empty", len(zb), err)
	}

	// Two independent 2-game runs with explicit seeds must produce byte-equal digests.
	d1 := filepath.Join(t.TempDir(), "d1.tsv")
	d2 := filepath.Join(t.TempDir(), "d2.tsv")
	var r1, r2 result
	opts := fixedRunOpts{
		pair:     "fdc-common",
		seeds:    []uint64{101, 202},
		games:    2,
		baseSeed: 1,
	}
	opts.digestPath = d1
	if err := runFixed(&r1, w, opts); err != nil {
		t.Fatal(err)
	}
	opts.digestPath = d2
	if err := runFixed(&r2, w, opts); err != nil {
		t.Fatal(err)
	}
	b1, err := os.ReadFile(d1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(d2)
	if err != nil {
		t.Fatal(err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("non-deterministic digests:\nrun1:\n%s\nrun2:\n%s", b1, b2)
	}
	lines := strings.Split(strings.TrimSpace(string(b1)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 digest lines, got %d:\n%s", len(lines), b1)
	}
	for i, line := range lines {
		fs := strings.Split(line, "\t")
		if len(fs) != 7 {
			t.Fatalf("line %d: expected 7 fields, got %d (%q)", i, len(fs), line)
		}
		wantSeed := strconv.FormatUint(opts.seeds[i], 10)
		if fs[0] != wantSeed {
			t.Fatalf("line %d: seed=%q, want %q", i, fs[0], wantSeed)
		}
		lifeParts := strings.Split(fs[5], ",")
		if len(lifeParts) != 4 {
			t.Fatalf("line %d: life=%q, want 4 seats", i, fs[5])
		}
	}
	t.Logf("fdc-common fixed 2 games:\n%s", strings.TrimSpace(string(b1)))
}

func TestFixedTwoSeatPairDigestDeterministic(t *testing.T) {
	reg := testutil.CorpusRegistry(t)
	// Stage pair A from the repo's existing two-seat deck directory into a temp
	// directory as deck-1.dck and deck-2.dck (no card or deck names embedded here).
	srcDir := "testdata/decks"
	deckDir := t.TempDir()
	for i, name := range pairs["A"] {
		raw, err := os.ReadFile(filepath.Join(srcDir, name+".dck"))
		if err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(deckDir, "deck-"+strconv.Itoa(i+1)+".dck")
		if err := os.WriteFile(outPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	w := workload{reg: reg, deckDir: deckDir, paidManaCensus: true}
	d1 := filepath.Join(t.TempDir(), "d1.tsv")
	d2 := filepath.Join(t.TempDir(), "d2.tsv")
	var r1, r2 result
	opts := fixedRunOpts{
		pair:     "pair-common",
		seeds:    []uint64{11, 22},
		games:    2,
		baseSeed: 1,
	}
	opts.digestPath = d1
	if err := runFixed(&r1, w, opts); err != nil {
		t.Fatal(err)
	}
	opts.digestPath = d2
	if err := runFixed(&r2, w, opts); err != nil {
		t.Fatal(err)
	}
	b1, err := os.ReadFile(d1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(d2)
	if err != nil {
		t.Fatal(err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("non-deterministic 2-seat digests:\nrun1:\n%s\nrun2:\n%s", b1, b2)
	}
	lines := strings.Split(strings.TrimSpace(string(b1)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 digest lines, got %d:\n%s", len(lines), b1)
	}
	for i, line := range lines {
		fs := strings.Split(line, "\t")
		if len(fs) != 7 {
			t.Fatalf("line %d: expected 7 fields, got %d (%q)", i, len(fs), line)
		}
		if fs[0] != strconv.FormatUint(opts.seeds[i], 10) {
			t.Fatalf("line %d: seed=%q, want %d", i, fs[0], opts.seeds[i])
		}
		if len(strings.Split(fs[5], ",")) != 2 {
			t.Fatalf("line %d: life=%q, want 2 seats", i, fs[5])
		}
	}
	t.Logf("pair-common 2-seat fixed 2 games:\n%s", strings.TrimSpace(string(b1)))
}

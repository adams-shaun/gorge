// Tests for the fixed cross-engine policy, scripted start loader, dynamic
// pod loading, and per-game digest format in dirac/cmd/dpod.
//
// NOTE: Numbers collected on a loaded machine are not valid benchmark results.
// Measure only on an idle machine through scripts/perf-compare.sh.
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
)

func TestFixedDigestFormat(t *testing.T) {
	row4 := digestRow{
		Seed:      42,
		Turns:     17,
		Lands:     29,
		Casts:     14,
		Attackers: 21,
		Life:      []int{0, 15, 0, 0},
		Winner:    1,
	}
	if got, want := row4.format(), "42\t17\t29\t14\t21\t0,15,0,0\t1"; got != want {
		t.Fatalf("4-seat digest = %q, want %q", got, want)
	}
	row2 := digestRow{
		Seed:      7,
		Turns:     11,
		Lands:     13,
		Casts:     9,
		Attackers: 12,
		Life:      []int{14, 0},
		Winner:    0,
	}
	if got, want := row2.format(), "7\t11\t13\t9\t12\t14,0\t0"; got != want {
		t.Fatalf("2-seat digest = %q, want %q", got, want)
	}
	if fields := strings.Split(row2.format(), "\t"); len(fields) != 7 {
		t.Fatalf("expected 7 tab-separated fields, got %d", len(fields))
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
	st, gotFP := sf.forGame(0, 29)
	if st == nil || len(st.Seats) != 4 || gotFP == nil || *gotFP != 2 {
		t.Fatalf("forGame(0, 29) = (%+v, %v), want 4 seats and first_player=2", st, gotFP)
	}
	// seedForStarter must pick a seed whose CR 103.1 toss names seat 2.
	sAdj := seedForStarter(29, 4, 2)
	r := dirac.NewRand(sAdj, sAdj^0x9e3779b97f4a7c15)
	if got := r.IntN(4); got != 2 {
		t.Fatalf("seedForStarter(29, 4, 2) = %d drew seat %d, want 2", sAdj, got)
	}
}

// TestCanonStartFileLeadingComment checks that a canonical start file whose
// first line is a '#' comment (gaussian writes "# generated canonical start
// file") loads: blank and '#' lines are skipped before the start-line test,
// exactly as gorge's cmd/enginebench/loadStartFile does (cmd/enginebench's
// TestCanonStartFileLoadsWithLeadingComment pins the gorge side).
func TestCanonStartFileLeadingComment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "commented-start.jsonl")
	lines := "# generated canonical start file\n\n" +
		`{"schema":1,"game":0,"seed":7,"first":0,"life":40,"seats":[` +
		`{"deck":"a.json","commanders":[0],"hand":[1,2],"library":[3]},` +
		`{"deck":"b.json","commanders":[0],"hand":[2,1],"library":[3]}]}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	sf, err := loadStartFile(path)
	if err != nil {
		t.Fatalf("loadStartFile with a leading comment: %v", err)
	}
	if sf.canon == nil || len(sf.canon.games) != 1 || len(sf.entries) != 1 {
		t.Fatalf("commented canonical start file: canon=%v entries=%d", sf.canon, len(sf.entries))
	}
}

func TestFixedPodDigestAndFlags(t *testing.T) {
	_, p := testPod(t)
	cardsDir, err := cardset.CorpusDir()
	if err != nil {
		t.Fatal(err)
	}
	// Write 4 substituted decks into a temp dir as deck-1..deck-4.json to
	// exercise dynamic 4-deck pod loading and the shared CLI flag contract.
	podOut := t.TempDir()
	for i := 0; i < 4; i++ {
		b, err := json.MarshalIndent(p.files[i], "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(podOut, "deck-"+strconv.Itoa(i+1)+".json")
		if err := os.WriteFile(outPath, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	seedPath := filepath.Join(t.TempDir(), "seeds.txt")
	if err := os.WriteFile(seedPath, []byte("101\n202\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 0-game RSS floor run via CLI flags produces an empty digest and exits 0.
	zeroDigest := filepath.Join(t.TempDir(), "zero.tsv")
	var out0, err0 bytes.Buffer
	code := run([]string{
		"--cards", cardsDir,
		"--decks", podOut,
		"--games", "0",
		"--seed-list", seedPath,
		"--digest", zeroDigest,
	}, &out0, &err0)
	if code != 0 {
		t.Fatalf("0-game run exit %d: %s", code, err0.String())
	}
	zb, err := os.ReadFile(zeroDigest)
	if err != nil || len(zb) != 0 {
		t.Fatalf("0-game digest: len=%d err=%v, want empty", len(zb), err)
	}

	// Two 2-game runs with the shared flag contract must produce byte-equal digests.
	d1 := filepath.Join(t.TempDir(), "d1.tsv")
	d2 := filepath.Join(t.TempDir(), "d2.tsv")
	for _, dp := range []string{d1, d2} {
		var out, errBuf bytes.Buffer
		rc := run([]string{
			"--cards", cardsDir,
			"--decks", podOut,
			"--games", "2",
			"--seed-list", seedPath,
			"--digest", dp,
		}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("2-game run exit %d: %s", rc, errBuf.String())
		}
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
	wantSeeds := []string{"101", "202"}
	for i, line := range lines {
		fs := strings.Split(line, "\t")
		if len(fs) != 7 {
			t.Fatalf("line %d: expected 7 fields, got %d (%q)", i, len(fs), line)
		}
		if fs[0] != wantSeeds[i] {
			t.Fatalf("line %d: seed=%q, want %q", i, fs[0], wantSeeds[i])
		}
		if len(strings.Split(fs[5], ",")) != podSeats {
			t.Fatalf("line %d: life=%q, want %d seats", i, fs[5], podSeats)
		}
	}
	t.Logf("dpod fixed 2 games:\n%s", strings.TrimSpace(string(b1)))
}

func TestFixedPolicyUnitPick(t *testing.T) {
	// Verify fixedPolicy priority / blocker / attacker selection on a live State.
	_, p := testPod(t)
	for _, tbl := range p.tbls {
		dirac.Register(tbl)
	}
	gm := &game{
		cfg:   dirac.LockstepConfig(dirac.SurfaceAutopay),
		fixed: true,
	}
	gm.cfg.Commander = true
	var sum summary
	row := gm.playOneWith(p, 7, 0, nil, nil, &sum)
	if sum.Games != 1 || sum.Errors != 0 || sum.Decisions == 0 || row.Turns == 0 {
		t.Fatalf("fixed single game failed: sum=%+v row=%+v", sum, row)
	}
	if row.Lands == 0 {
		t.Fatalf("expected fixed policy to play lands, got row=%+v", row)
	}
}

func TestFixedTwoSeatPairDigestAndFlags(t *testing.T) {
	cardsDir, err := cardset.CorpusDir()
	if err != nil {
		t.Skipf("no corpus: %v", err)
	}
	// Stage two repo .dck files into a temp directory as deck-1.dck and
	// deck-2.dck without embedding any card or deck names here.
	dcks, err := filepath.Glob("../../../cmd/enginebench/testdata/decks/*.dck")
	if err != nil || len(dcks) < 2 {
		t.Fatalf("need >=2 repo .dck files, got %v (err=%v)", dcks, err)
	}
	pairDir := t.TempDir()
	for i := 0; i < 2; i++ {
		raw, err := os.ReadFile(dcks[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pairDir, "deck-"+strconv.Itoa(i+1)+".dck"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seedPath := filepath.Join(t.TempDir(), "seeds.txt")
	if err := os.WriteFile(seedPath, []byte("11\n22\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 0-game RSS floor run at --seats 2 writes an empty digest and exits 0.
	zdig := filepath.Join(t.TempDir(), "zero.tsv")
	var out0, err0 bytes.Buffer
	if rc := run([]string{
		"--cards", cardsDir,
		"--seats", "2",
		"--decks", pairDir,
		"--games", "0",
		"--seed-list", seedPath,
		"--digest", zdig,
	}, &out0, &err0); rc != 0 {
		t.Fatalf("2-seat 0-game run exit %d: %s", rc, err0.String())
	}
	if zb, err := os.ReadFile(zdig); err != nil || len(zb) != 0 {
		t.Fatalf("2-seat 0-game digest: len=%d err=%v, want empty", len(zb), err)
	}

	// Two 2-game runs at --seats 2 must produce byte-equal 2-seat digests.
	d1 := filepath.Join(t.TempDir(), "d1.tsv")
	d2 := filepath.Join(t.TempDir(), "d2.tsv")
	for _, dp := range []string{d1, d2} {
		var out, errBuf bytes.Buffer
		if rc := run([]string{
			"--cards", cardsDir,
			"--seats", "2",
			"--decks", pairDir,
			"--games", "2",
			"--seed-list", seedPath,
			"--digest", dp,
		}, &out, &errBuf); rc != 0 {
			t.Fatalf("2-seat 2-game run exit %d: %s", rc, errBuf.String())
		}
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
	wantSeeds := []string{"11", "22"}
	for i, line := range lines {
		fs := strings.Split(line, "\t")
		if len(fs) != 7 {
			t.Fatalf("line %d: expected 7 fields, got %d (%q)", i, len(fs), line)
		}
		if fs[0] != wantSeeds[i] {
			t.Fatalf("line %d: seed=%q, want %q", i, fs[0], wantSeeds[i])
		}
		if len(strings.Split(fs[5], ",")) != 2 {
			t.Fatalf("line %d: life=%q, want 2 seats", i, fs[5])
		}
	}
	t.Logf("dpod 2-seat fixed 2 games:\n%s", strings.TrimSpace(string(b1)))
}

// Tests for the portable bot view (canon_view.go) and canon-heuristic policy:
// facts-file joins, worked H8/H11/H13 hashes and choices through the adapter's
// types, and deterministic B/U/D traces over the canonical start fixture.
package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

func TestCanonViewFactsJoin(t *testing.T) {
	dir := t.TempDir()

	// Worked vector: seat 0 deck "a.dck", commanders [0], hand [5,9,2],
	// ref 17 -> DealtIndex (0, 5) -> row "a.dck\t5\t2\t02" -> CardFacts{17, 2, 0x02}.
	workedPath := filepath.Join(dir, "worked.tsv")
	workedRaw := "# facts/1 worked\n\n" +
		"a.dck\t0\t4\t02\n" +
		"a.dck\t5\t2\t02\n" +
		"a.dck\t9\t0\t01\n" +
		"a.dck\t2\t3\t40\n"
	if err := os.WriteFile(workedPath, []byte(workedRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	wf, err := loadCanonFacts(workedPath)
	if err != nil {
		t.Fatal(err)
	}
	workedStart := xcanon.StartGame{
		Schema: 1, Game: 0, Seed: 0x2a, First: 0, Life: 40,
		Seats: []xcanon.StartSeat{
			{Deck: "a.dck", Commanders: []uint16{0}, Hand: []uint16{5, 9, 2}, Library: []uint16{1, 3, 4}},
		},
	}
	seat, idx, ok := xcanon.DealtIndex(&workedStart, 17)
	if !ok || seat != 0 || idx != 5 {
		t.Fatalf("DealtIndex(17) = (%d, %d, %v), want (0, 5, true)", seat, idx, ok)
	}
	mv, ty, ok := wf.lookupRef(&workedStart, 17)
	if !ok {
		t.Fatal("lookupRef(17) missed")
	}
	got := xcanon.CardFacts{Card: 17, ManaValue: mv, Types: ty}
	want := xcanon.CardFacts{Card: 17, ManaValue: 2, Types: 0x02}
	if got != want {
		t.Fatalf("ref 17 facts = %+v, want %+v", got, want)
	}
	// Created refs yield (0, 0), true.
	if cmv, cty, cok := wf.lookupRef(&workedStart, xcanon.CreatedRef(0)); !cok || cmv != 0 || cty != 0 {
		t.Fatalf("lookupRef(created) = (%d, %d, %v), want (0, 0, true)", cmv, cty, cok)
	}
	// Dealt ref with no row in the facts file yields ok=false (ref 20 = library[0] = deck index 1).
	if _, _, mok := wf.lookupRef(&workedStart, xcanon.DealtRef(0, 4)); mok {
		t.Fatal("lookupRef(missing dealt ref) = true, want false")
	}

	// BP8 two-line start fixture with a hand-written facts file.
	startPath := filepath.Join(dir, "start.jsonl")
	startLines := `{"schema":1,"game":0,"seed":7,"first":2,"life":40,"seats":[` +
		`{"deck":"a.json","commanders":[0],"hand":[1,2],"library":[3]},` +
		`{"deck":"b.json","commanders":[0],"hand":[2,1],"library":[3]}]}` + "\n" +
		`{"schema":1,"game":1,"seed":8,"first":0,"life":40,"seats":[` +
		`{"deck":"a.json","commanders":[3],"hand":[1,2],"library":[0]},` +
		`{"deck":"b.json","commanders":[3],"hand":[2,1],"library":[0]}]}` + "\n"
	if err := os.WriteFile(startPath, []byte(startLines), 0o644); err != nil {
		t.Fatal(err)
	}
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	factsPath := filepath.Join(dir, "facts.tsv")
	factsRaw := "# facts/1 fixture\n" +
		"a.json\t0\t5\t02\n" +
		"a.json\t1\t0\t01\n" +
		"a.json\t2\t2\t20\n" +
		"a.json\t3\t3\t04\n" +
		"b.json\t0\t4\t10\n" +
		"b.json\t1\t1\t40\n" +
		"b.json\t2\t6\t08\n" +
		"b.json\t3\t0\t01\n"
	if err := os.WriteFile(factsPath, []byte(factsRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := loadCanonFacts(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		game int
		ref  uint16
		mv   uint8
		ty   uint8
	}{
		{0, xcanon.DealtRef(0, 0), 5, 0x02}, // g0 s0 cmd[0]=a[0]
		{0, xcanon.DealtRef(0, 1), 0, 0x01}, // g0 s0 hand[0]=a[1]
		{0, xcanon.DealtRef(0, 2), 2, 0x20}, // g0 s0 hand[1]=a[2]
		{0, xcanon.DealtRef(1, 1), 6, 0x08}, // g0 s1 hand[0]=b[2]
		{1, xcanon.DealtRef(0, 0), 3, 0x04}, // g1 s0 cmd[0]=a[3]
		{1, xcanon.DealtRef(1, 3), 4, 0x10}, // g1 s1 lib[0]=b[0]
	}
	for _, tc := range checks {
		mv, ty, ok := f.lookupRef(&sf.canon.games[tc.game], tc.ref)
		if !ok || mv != tc.mv || ty != tc.ty {
			t.Errorf("game %d ref %d: got (%d, %02x, %v), want (%d, %02x, true)",
				tc.game, tc.ref, mv, ty, ok, tc.mv, tc.ty)
		}
	}

	// Conflicting duplicate rows are rejected.
	badPath := filepath.Join(dir, "bad.tsv")
	if err := os.WriteFile(badPath, []byte("a.json\t0\t1\t01\na.json\t0\t2\t01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCanonFacts(badPath); err == nil {
		t.Fatal("expected error for conflicting facts rows")
	}
}

func TestCanonViewWorkedVectors(t *testing.T) {
	// Exercise adapter type/clamp helpers.
	if got := canonTypes([]string{"Legendary", "Basic", "Artifact", "creature", "Land", "Enchantment", "Planeswalker", "Instant", "Sorcery", "Battle"}); got != 0xFF {
		t.Fatalf("canonTypes(all) = %02x, want ff", got)
	}
	if got := clampI16(-40000); got != -32768 {
		t.Fatalf("clampI16(-40000) = %d, want -32768", got)
	}
	if got := clampI16(40000); got != 32767 {
		t.Fatalf("clampI16(40000) = %d, want 32767", got)
	}

	mkSeats := func(life [4]int32) []xcanon.SeatProjection {
		out := make([]xcanon.SeatProjection, 4)
		for i := range out {
			out[i] = xcanon.SeatProjection{
				Life: life[i], HandCount: 5, LibraryCount: 90,
				CommanderDamage: []uint16{0, 0, 0, 0},
			}
		}
		return out
	}
	mkBF := func(ref uint16, ctrl uint8, tapped bool) xcanon.BattlefieldEntry {
		return xcanon.BattlefieldEntry{
			ObjRef: ref, Controller: ctrl, Tapped: boolU8(tapped), AttachedTo: xcanon.RefNone,
		}
	}
	mkPerm := func(p, to int32, attacking bool, combat uint16) xcanon.PermFacts {
		var st uint8
		if attacking {
			st |= xcanon.StatusAttacking
		}
		return xcanon.PermFacts{
			Power:     clampI16(p),
			Toughness: clampI16(to),
			Types:     canonTypes([]string{"Creature"}),
			Status:    st,
			Combat:    combat,
		}
	}
	parseOpts := func(s string) []uint64 {
		parts := strings.Split(s, ",")
		out := make([]uint64, len(parts))
		for i, p := range parts {
			v, err := strconv.ParseUint(p, 16, 64)
			if err != nil {
				t.Fatalf("option %q: %v", p, err)
			}
			out[i] = v
		}
		return out
	}

	cases := []struct {
		name     string
		kind     uint8
		view     xcanon.BotView
		wantHash uint64
		opts     string
		wantPick uint16
	}{
		{
			name: "H8",
			kind: xcanon.KindAttack,
			view: xcanon.BotView{
				Projection: xcanon.Projection{
					Turn:     clampU16(5),
					Step:     canonStep(state.StepDeclareAttackers),
					Active:   0,
					Priority: 0,
					Seats:    mkSeats([4]int32{40, 30, 25, 25}),
					Battlefield: []xcanon.BattlefieldEntry{
						mkBF(20, 0, false),
						mkBF(280, 2, false),
						mkBF(410, 3, false),
					},
				},
				Seat: 0,
				Perm: []xcanon.PermFacts{
					mkPerm(3, 3, false, xcanon.RefNone),
					mkPerm(2, 2, false, xcanon.RefNone),
					mkPerm(1, 1, false, xcanon.RefNone),
				},
			},
			wantHash: 0xe9e51a5a7735c965,
			opts:     "7000140001000000,7000140002000000,7000140003000000,7100140000000000",
			wantPick: 2,
		},
		{
			name: "H11",
			kind: xcanon.KindBlock,
			view: xcanon.BotView{
				Projection: xcanon.Projection{
					Turn:     clampU16(6),
					Step:     canonStep(state.StepDeclareBlockers),
					Active:   1,
					Priority: 0,
					Seats:    mkSeats([4]int32{40, 40, 40, 40}),
					Battlefield: []xcanon.BattlefieldEntry{
						mkBF(20, 0, false),
						mkBF(150, 1, true),
						mkBF(151, 1, true),
					},
				},
				Seat: 0,
				Perm: []xcanon.PermFacts{
					mkPerm(3, 3, false, xcanon.RefNone),
					mkPerm(5, 5, true, xcanon.SeatRef(0)),
					mkPerm(2, 2, true, xcanon.SeatRef(0)),
				},
			},
			wantHash: 0xc8639448df406dec,
			opts:     "8000140096000001,8000140097000001,f000000000000000",
			wantPick: 1,
		},
		{
			name: "H13",
			kind: xcanon.KindBlock,
			view: xcanon.BotView{
				Projection: xcanon.Projection{
					Turn:     clampU16(6),
					Step:     canonStep(state.StepDeclareBlockers),
					Active:   1,
					Priority: 0,
					Seats:    mkSeats([4]int32{40, 40, 40, 40}),
					Battlefield: []xcanon.BattlefieldEntry{
						mkBF(20, 0, false),
						mkBF(21, 0, false),
						mkBF(150, 1, true),
					},
				},
				Seat: 0,
				Perm: []xcanon.PermFacts{
					mkPerm(3, 3, false, xcanon.RefNone),
					mkPerm(3, 3, false, xcanon.RefNone),
					mkPerm(2, 2, true, xcanon.SeatRef(0)),
				},
				Declared: []xcanon.Pick{{Creature: 20, Other: 150}},
			},
			wantHash: 0xfaa6b1eb93970ee0,
			opts:     "8000150096000001,f000000000000000",
			wantPick: 1,
		},
	}

	for _, tc := range cases {
		raw := tc.view.AppendBytes(nil)
		if gotHash := xcanon.FNV1a64(raw); gotHash != tc.wantHash {
			t.Errorf("%s: hash = %016x, want %016x", tc.name, gotHash, tc.wantHash)
		}
		if gotPick := xcanon.CanonHeuristic(&tc.view, parseOpts(tc.opts), tc.kind, 0, 0x2a); gotPick != tc.wantPick {
			t.Errorf("%s: pick = %d, want %d", tc.name, gotPick, tc.wantPick)
		}
	}
}

func writeTestFacts(t *testing.T, path string, pod *fdc) {
	t.Helper()
	var b strings.Builder
	b.WriteString("# facts/1 test\n")
	for s := range pod.decks {
		deckName := pod.names[s] + ".json"
		for idx, card := range pod.decks[s] {
			var mv uint8
			var ty uint8
			if len(card.Faces) > 0 && card.Faces[0] != nil {
				mv = clampU8(card.Faces[0].ManaValue())
				ty = canonTypes(card.Faces[0].Types)
			}
			fmt.Fprintf(&b, "%s\t%d\t%d\t%02x\n", deckName, idx, mv, ty)
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCanonHeuristicDeterministicTrace(t *testing.T) {
	w, pod := canonTestPod(t)
	dir := t.TempDir()
	startPath := filepath.Join(dir, "start.jsonl")
	writeCanonStarts(t, startPath, canonTestStarts(pod, 2))
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	factsPath := filepath.Join(dir, "facts.tsv")
	writeTestFacts(t, factsPath, pod)
	facts, err := loadCanonFacts(factsPath)
	if err != nil {
		t.Fatal(err)
	}

	var traces [2][]byte
	var hashes [2]string
	for i := range traces {
		path := filepath.Join(dir, "heur-"+strconv.Itoa(i)+".trace")
		var r result
		err := runCanon(&r, w, canonRunOpts{
			pair: "fdc-common", policy: xcanon.CanonHeuristicName,
			start: sf.canon, facts: facts, games: 1, trace: path, verbose: i == 0,
		})
		if err != nil {
			t.Fatal(err)
		}
		if traces[i], err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
		hashes[i] = r.TraceHash
	}
	// Stripping verbose O, P, U from run 0 must match plain run 1 byte-for-byte.
	var plain []string
	for _, l := range strings.Split(string(traces[0]), "\n") {
		if !strings.HasPrefix(l, "O\t") && !strings.HasPrefix(l, "P\t") && !strings.HasPrefix(l, "U\t") {
			plain = append(plain, l)
		}
	}
	if got := strings.Join(plain, "\n"); got != string(traces[1]) {
		t.Fatal("canon-heuristic: verbose trace minus O, P, U differs from plain trace")
	}
	if hashes[0] != hashes[1] || len(hashes[0]) != 16 {
		t.Fatalf("canon-heuristic: trace_hash %q vs %q", hashes[0], hashes[1])
	}

	// Second independent plain run must be byte-equal.
	againPath := filepath.Join(dir, "heur-again.trace")
	var r result
	if err := runCanon(&r, w, canonRunOpts{
		pair: "fdc-common", policy: xcanon.CanonHeuristicName,
		start: sf.canon, facts: facts, games: 1, trace: againPath,
	}); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(againPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(traces[1]) {
		t.Fatal("canon-heuristic: two runs of one game wrote different traces")
	}
	checkCanonTrace(t, xcanon.CanonHeuristicName, string(again), 1)

	// Verify B/U correspondence, record ordering (S -> B -> D -> O -> U), and
	// presence of B records for priority, attack and block decisions.
	lines := strings.Split(strings.TrimRight(string(traces[0]), "\n"), "\n")
	bHashes := map[uint64]string{}
	uHashes := map[uint64]string{}
	var bByKind [xcanon.KindOrder + 1]int
	var lastBKey uint64
	haveLastB := false
	for idx, l := range lines[1:] {
		f := strings.Split(l, "\t")
		switch f[0] {
		case "B":
			if len(f) != 4 {
				t.Fatalf("line %d: malformed B record %q", idx+2, l)
			}
			k, err := strconv.ParseUint(f[2], 10, 64)
			if err != nil {
				t.Fatalf("line %d: bad k in B record %q: %v", idx+2, l, err)
			}
			bHashes[k] = f[3]
			lastBKey = k
			haveLastB = true
		case "D":
			if len(f) != 10 {
				t.Fatalf("line %d: malformed D record %q", idx+2, l)
			}
			k, err := strconv.ParseUint(f[2], 10, 64)
			if err != nil {
				t.Fatalf("line %d: bad k in D record %q: %v", idx+2, l, err)
			}
			if !haveLastB || lastBKey != k {
				t.Fatalf("line %d: D at k=%d was not immediately preceded by B at k=%d", idx+2, k, k)
			}
			haveLastB = false
			kind, err := strconv.ParseUint(f[4], 10, 8)
			if err != nil {
				t.Fatalf("line %d: bad kind in D record %q: %v", idx+2, l, err)
			}
			if int(kind) < len(bByKind) {
				bByKind[kind]++
			}
		case "U":
			if len(f) != 4 {
				t.Fatalf("line %d: malformed U record %q", idx+2, l)
			}
			k, err := strconv.ParseUint(f[2], 10, 64)
			if err != nil {
				t.Fatalf("line %d: bad k in U record %q: %v", idx+2, l, err)
			}
			raw, err := hex.DecodeString(f[3])
			if err != nil {
				t.Fatalf("line %d: bad U hex at k=%d: %v", idx+2, k, err)
			}
			uHashes[k] = fmt.Sprintf("%016x", xcanon.FNV1a64(raw))
		}
	}
	if len(bHashes) == 0 || len(bHashes) != len(uHashes) {
		t.Fatalf("B count = %d, U count = %d", len(bHashes), len(uHashes))
	}
	for k := uint64(0); k < uint64(len(bHashes)); k++ {
		bh, okB := bHashes[k]
		uh, okU := uHashes[k]
		if !okB || !okU {
			t.Fatalf("missing B or U at k=%d (okB=%v, okU=%v)", k, okB, okU)
		}
		if bh != uh {
			t.Fatalf("k=%d: B hash %s != FNV1a64(U) %s", k, bh, uh)
		}
	}
	if bByKind[xcanon.KindPriority] == 0 {
		t.Fatal("expected at least one priority B record")
	}
	if bByKind[xcanon.KindAttack] == 0 {
		t.Fatal("expected at least one attack B record")
	}
	if bByKind[xcanon.KindBlock] == 0 {
		t.Fatal("expected at least one block B record")
	}
	t.Logf("canon-heuristic B records by kind: priority=%d attack=%d block=%d choose=%d order=%d",
		bByKind[xcanon.KindPriority], bByKind[xcanon.KindAttack], bByKind[xcanon.KindBlock],
		bByKind[xcanon.KindChoose], bByKind[xcanon.KindOrder])
}

func TestCanonViewMissingFactsStopsGame(t *testing.T) {
	w, pod := canonTestPod(t)
	dir := t.TempDir()
	startPath := filepath.Join(dir, "start.jsonl")
	writeCanonStarts(t, startPath, canonTestStarts(pod, 1))
	sf, err := loadStartFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	emptyFactsPath := filepath.Join(dir, "empty.tsv")
	if err := os.WriteFile(emptyFactsPath, []byte("# facts/1 empty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	facts, err := loadCanonFacts(emptyFactsPath)
	if err != nil {
		t.Fatal(err)
	}
	tracePath := filepath.Join(dir, "missing.trace")
	var r result
	if err := runCanon(&r, w, canonRunOpts{
		pair: "fdc-common", policy: xcanon.CanonHeuristicName,
		start: sf.canon, facts: facts, games: 1, trace: tracePath,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\tunencodable\tfacts ") {
		t.Fatalf("expected X unencodable facts record, got:\n%s", string(raw))
	}
}

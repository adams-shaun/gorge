package xcanon

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type cardFactsJSON struct {
	Ref       uint16 `json:"ref"`
	ManaValue uint8  `json:"mana_value"`
	Types     uint8  `json:"types"`
}

type permFactsJSON struct {
	Power     int16  `json:"power"`
	Toughness int16  `json:"toughness"`
	Types     uint8  `json:"types"`
	Keywords  uint8  `json:"keywords"`
	Status    uint8  `json:"status"`
	Combat    uint16 `json:"combat"`
}

type pickJSON struct {
	Creature uint16 `json:"creature"`
	Other    uint16 `json:"other"`
}

type botViewJSON struct {
	Projection projJSON        `json:"projection"`
	Seat       uint8           `json:"seat"`
	Mulligans  uint8           `json:"mulligans"`
	Hand       []cardFactsJSON `json:"hand"`
	Castable   []cardFactsJSON `json:"castable"`
	Perm       []permFactsJSON `json:"perm"`
	Declared   []pickJSON      `json:"declared"`
}

func (j *botViewJSON) botView() BotView {
	v := BotView{
		Projection: j.Projection.projection(),
		Seat:       j.Seat,
		Mulligans:  j.Mulligans,
	}
	for _, c := range j.Hand {
		v.Hand = append(v.Hand, CardFacts{Card: c.Ref, ManaValue: c.ManaValue, Types: c.Types})
	}
	for _, c := range j.Castable {
		v.Castable = append(v.Castable, CardFacts{Card: c.Ref, ManaValue: c.ManaValue, Types: c.Types})
	}
	for _, p := range j.Perm {
		v.Perm = append(v.Perm, PermFacts{
			Power: p.Power, Toughness: p.Toughness,
			Types: p.Types, Keywords: p.Keywords, Status: p.Status, Combat: p.Combat,
		})
	}
	for _, d := range j.Declared {
		v.Declared = append(v.Declared, Pick{Creature: d.Creature, Other: d.Other})
	}
	return v
}

func TestGoldenBotView(t *testing.T) {
	rows := goldenRows(t, "botview.tsv")
	for n, c := range rows {
		if len(c) != 4 {
			t.Fatalf("row %d: %d columns, want 4", n, len(c))
		}
		name := c[0]
		var bj botViewJSON
		if err := json.Unmarshal([]byte(c[1]), &bj); err != nil {
			t.Fatalf("row %d (%s): json: %v", n, name, err)
		}
		v := bj.botView()
		wantBytes, err := hex.DecodeString(c[2])
		if err != nil {
			t.Fatalf("row %d (%s): view_hex: %v", n, name, err)
		}
		got := v.AppendBytes(nil)
		if !bytes.Equal(got, wantBytes) {
			t.Errorf("row %d (%s): BotView bytes\n got %x\nwant %x", n, name, got, wantBytes)
		}
		wantHash := mustHex64(t, c[3])
		if h := FNV1a64(wantBytes); h != wantHash {
			t.Errorf("row %d (%s): FNV1a64(golden bytes) = %016x, want %016x", n, name, h, wantHash)
		}
		if h := v.Hash(); h != wantHash {
			t.Errorf("row %d (%s): BotView.Hash = %016x, want %016x", n, name, h, wantHash)
		}
	}
	if len(rows) < 12 {
		t.Errorf("botview.tsv has %d rows, want at least 12", len(rows))
	}
	t.Logf("checked %d botview.tsv golden rows", len(rows))
}

func TestGoldenHeuristic(t *testing.T) {
	rows := goldenRows(t, "heuristic.tsv")
	var seenKinds [KindOrder + 1]bool
	for n, c := range rows {
		if len(c) != 8 {
			t.Fatalf("row %d: %d columns, want 8", n, len(c))
		}
		name := c[0]
		seed := mustHex64(t, c[1])
		kind := uint8(mustUint(t, c[2], 8))
		purpose := mustHex64(t, c[3])
		opts := parseOptions(t, c[4])
		wantHash := mustHex64(t, c[5])
		want := uint16(mustUint(t, c[6], 16))
		var bj botViewJSON
		if err := json.Unmarshal([]byte(c[7]), &bj); err != nil {
			t.Fatalf("row %d (%s): json: %v", n, name, err)
		}
		v := bj.botView()
		if h := v.Hash(); h != wantHash {
			t.Errorf("row %d (%s): BotView.Hash = %016x, want %016x", n, name, h, wantHash)
		}
		if got := CanonHeuristic(&v, opts, kind, purpose, seed); got != want {
			t.Errorf("row %d (%s): CanonHeuristic = %d, want %d", n, name, got, want)
		}
		if int(kind) < len(seenKinds) {
			seenKinds[kind] = true
		}
	}
	if len(rows) < 40 {
		t.Errorf("heuristic.tsv has %d rows, want at least 40", len(rows))
	}
	for k, ok := range seenKinds {
		if !ok {
			t.Errorf("decision kind %d is not covered by heuristic.tsv", k)
		}
	}
	t.Logf("checked %d heuristic.tsv golden rows", len(rows))
}

func TestDrawSeedRows(t *testing.T) {
	if CanonHeuristicName != "canon-heuristic" {
		t.Fatalf("CanonHeuristicName = %q, want %q", CanonHeuristicName, "canon-heuristic")
	}
	if FocusSalt != 0x746965627265616b {
		t.Fatalf("FocusSalt = %016x, want 746965627265616b", FocusSalt)
	}
	path := filepath.Join(goldenDir(t), "..", "..", "..", "..", "crates", "gx-policy", "golden", "seed.tsv")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read seed.tsv: %v", err)
	}
	drawRows := 0
	sawTiebreak := false
	for ln, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		switch fields[0] {
		case "tag":
			if len(fields) == 3 && fields[1] == "tiebreak" {
				want := mustHex64(t, strings.TrimPrefix(fields[2], "0x"))
				if FocusSalt != want {
					t.Errorf("line %d: FocusSalt = %016x, want %016x", ln+1, FocusSalt, want)
				}
				sawTiebreak = true
			}
		case "draw":
			if len(fields) != 7 {
				t.Fatalf("line %d: draw row has %d fields, want 7", ln+1, len(fields))
			}
			gameSeed := mustHex64(t, strings.TrimPrefix(fields[1], "0x"))
			seat := uint8(mustUint(t, fields[2], 8))
			ordinal := mustHex64(t, strings.TrimPrefix(fields[3], "0x"))
			salt := mustHex64(t, strings.TrimPrefix(fields[4], "0x"))
			bound := uint32(mustUint(t, fields[5], 32))
			want := uint32(mustHex64(t, strings.TrimPrefix(fields[6], "0x")))
			if got := Draw(gameSeed, seat, ordinal, salt, bound); got != want {
				t.Errorf("line %d: Draw(%016x, %d, %016x, %016x, %d) = %08x, want %08x",
					ln+1, gameSeed, seat, ordinal, salt, bound, got, want)
			}
			drawRows++
		}
	}
	if !sawTiebreak {
		t.Error("seed.tsv missing tag tiebreak row")
	}
	if drawRows < 6 {
		t.Errorf("seed.tsv had %d draw rows, want at least 6", drawRows)
	}
	if got := Draw(0x2a, 0, 5, FocusSalt, 2); got != 1 {
		t.Errorf("H8 tiebreak Draw = %d, want 1", got)
	}
	if got := Draw(0x123456789abcdef0, 2, 7, FocusSalt, 4); got != 3 {
		t.Errorf("8-seat tiebreak Draw = %d, want 3", got)
	}
	t.Logf("checked %d seed.tsv draw rows", drawRows)
}

func TestBotViewRecords(t *testing.T) {
	bLine := string(AppendBotView(nil, 0, 1, 0xa2ee2988d040694c))
	if want := "B\t0\t1\ta2ee2988d040694c"; bLine != want {
		t.Errorf("AppendBotView = %q, want %q", bLine, want)
	}
	if got, want := string(AppendBotView(nil, 2, 7, 0xab)), "B\t2\t7\t00000000000000ab"; got != want {
		t.Errorf("AppendBotView padded = %q, want %q", got, want)
	}
	uLine := string(AppendViewBytes(nil, 0, 1, []byte{0x03, 0x00, 0xab}))
	if want := "U\t0\t1\t0300ab"; uLine != want {
		t.Errorf("AppendViewBytes = %q, want %q", uLine, want)
	}
	if got, want := string(AppendViewBytes(nil, 1, 2, nil)), "U\t1\t2\t"; got != want {
		t.Errorf("AppendViewBytes empty = %q, want %q", got, want)
	}
	if IsDigestLine([]byte(bLine)) || IsDigestLine([]byte(uLine)) {
		t.Error("B and U records must not be digest lines")
	}

	base := []string{
		"S\t0\t1\tfedcba9876543210",
		"D\t0\t1\t0\t0\t0000000000000000\t2\t1111222233334444\t0\t0100000000000000",
		"E\t0\t0\t5\t2\t2\t0",
	}
	with := []string{base[0], bLine, uLine, base[1], base[2]}
	digest := func(lines []string) uint64 {
		h := RollingInit
		for _, l := range lines {
			if IsDigestLine([]byte(l)) {
				h = Rolling(h, []byte(l))
			}
		}
		return h
	}
	if hBase := digest(base); hBase == RollingInit || digest(with) != hBase {
		t.Errorf("B/U lines altered rolling digest: base=%016x with=%016x", hBase, digest(with))
	}
}

func TestParseFactsLine(t *testing.T) {
	for _, line := range []string{"", "\n", "   ", "\r\n", "# facts/1 deck list\n"} {
		row, ok, err := ParseFactsLine([]byte(line))
		if err != nil || ok || row != (FactsRow{}) {
			t.Errorf("ParseFactsLine(%q) = (%+v, %v, %v), want zero/false/nil", line, row, ok, err)
		}
	}
	good := []struct {
		line string
		want FactsRow
	}{
		{"deck_a.txt\t12\t4\t02\n", FactsRow{Deck: "deck_a.txt", Index: 12, ManaValue: 4, Types: 0x02}},
		{"d\t65535\t255\tff\r\n", FactsRow{Deck: "d", Index: 65535, ManaValue: 255, Types: 0xff}},
		{"d\t0\t0\ta0", FactsRow{Deck: "d", Index: 0, ManaValue: 0, Types: 0xa0}},
	}
	for _, tc := range good {
		row, ok, err := ParseFactsLine([]byte(tc.line))
		if err != nil || !ok || row != tc.want {
			t.Errorf("ParseFactsLine(%q) = (%+v, %v, %v), want (%+v, true, nil)", tc.line, row, ok, err, tc.want)
		}
	}
	bad := []struct {
		line string
		want error
	}{
		{"d\t1\t2", ErrFactsMissingColumn},
		{"d", ErrFactsMissingColumn},
		{"d\t1\t2\t01\textra", ErrFactsExtraColumn},
		{"\t1\t2\t01", ErrFactsEmptyDeck},
		{"d\t65536\t2\t01", ErrFactsBadIndex},
		{"d\t-1\t2\t01", ErrFactsBadIndex},
		{"d\t+1\t2\t01", ErrFactsBadIndex},
		{"d\tx\t2\t01", ErrFactsBadIndex},
		{"d\t\t2\t01", ErrFactsBadIndex},
		{"d\t99999999999999999999\t2\t01", ErrFactsBadIndex},
		{"d\t1\t256\t01", ErrFactsBadManaValue},
		{"d\t1\tx\t01", ErrFactsBadManaValue},
		{"d\t1\t2\tFF", ErrFactsBadTypes},
		{"d\t1\t2\t0g", ErrFactsBadTypes},
		{"d\t1\t2\t1", ErrFactsBadTypes},
		{"d\t1\t2\t001", ErrFactsBadTypes},
		{"d\t1\t2\t", ErrFactsBadTypes},
		{"d\t1\t2\t\xc3\xa9", ErrFactsBadTypes},
	}
	for _, tc := range bad {
		_, ok, err := ParseFactsLine([]byte(tc.line))
		if ok || err != tc.want {
			t.Errorf("ParseFactsLine(%q) = (ok=%v, err=%v), want (false, %v)", tc.line, ok, err, tc.want)
		}
	}
}

func TestDealtIndex(t *testing.T) {
	line := `{"schema":1,"game":7,"seed":123456789,"first":2,"life":40,"seats":[` +
		`{"deck":"deck_a.txt","commanders":[0],"hand":[1,2,3],"library":[4,5]},` +
		`{"deck":"deck_b.txt","library":[9,8],"hand":[7],"commanders":[6]}]}`
	g, err := ParseStart([]byte(line))
	if err != nil {
		t.Fatalf("ParseStart: %v", err)
	}
	wantGood := []struct {
		r    uint16
		seat uint8
		idx  uint16
	}{
		{DealtRef(0, 0), 0, 0},
		{DealtRef(0, 2), 0, 2},
		{DealtRef(0, 5), 0, 5},
		{DealtRef(1, 0), 1, 6},
		{DealtRef(1, 3), 1, 8},
	}
	for _, tc := range wantGood {
		seat, idx, ok := DealtIndex(&g, tc.r)
		if !ok || seat != tc.seat || idx != tc.idx {
			t.Errorf("DealtIndex(%d) = (%d, %d, %v), want (%d, %d, true)", tc.r, seat, idx, ok, tc.seat, tc.idx)
		}
	}
	for _, r := range []uint16{DealtRef(0, 6), DealtRef(2, 0), DealtRef(7, 127), CreatedRef(0), SeatRef(0), RefNone} {
		if seat, idx, ok := DealtIndex(&g, r); ok {
			t.Errorf("DealtIndex(%d) = (%d, %d, true), want false", r, seat, idx)
		}
	}
	if _, _, ok := DealtIndex(nil, DealtRef(0, 0)); ok {
		t.Error("DealtIndex(nil, ...) = true, want false")
	}
}

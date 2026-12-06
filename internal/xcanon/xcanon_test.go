package xcanon

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// goldenDir returns GX_GOLDEN_DIR (tools/xengine/parity/golden of the
// gaussian repository). Unset, a run that selects the golden tests by name
// (-run Golden) fails; any other run skips them with an ENV message.
func goldenDir(t *testing.T) string {
	t.Helper()
	if d := os.Getenv("GX_GOLDEN_DIR"); d != "" {
		return d
	}
	if f := flag.Lookup("test.run"); f != nil && strings.Contains(f.Value.String(), "Golden") {
		t.Fatal("GX_GOLDEN_DIR is unset: export it as tools/xengine/parity/golden of the gaussian repository")
	}
	t.Skip("ENV: GX_GOLDEN_DIR is unset; the golden vectors are not available")
	return ""
}

// goldenRows returns the non-comment, non-empty lines of a golden file split
// on tabs. Empty cells are kept: an empty options cell is a valid row.
func goldenRows(t *testing.T, name string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(goldenDir(t), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var rows [][]string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
	return rows
}

func mustHex64(t *testing.T, s string) uint64 {
	t.Helper()
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		t.Fatalf("hex %q: %v", s, err)
	}
	return v
}

func mustUint(t *testing.T, s string, bits int) uint64 {
	t.Helper()
	v, err := strconv.ParseUint(s, 10, bits)
	if err != nil {
		t.Fatalf("uint %q: %v", s, err)
	}
	return v
}

func parseOptions(t *testing.T, s string) []uint64 {
	t.Helper()
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]uint64, len(parts))
	for i, p := range parts {
		out[i] = mustHex64(t, p)
	}
	return out
}

func TestGoldenPolicy(t *testing.T) {
	rows := goldenRows(t, "policy.tsv")
	fixed := NewCanonFixed()
	var random CanonRandom
	kinds := map[uint8]bool{}
	sawFixed, sawRandom := false, false
	for n, c := range rows {
		if len(c) != 15 {
			t.Fatalf("row %d: %d columns, want 15", n, len(c))
		}
		var cx CanonCtx
		cx.Seed = mustHex64(t, c[2])
		cx.Seat = uint8(mustUint(t, c[3], 8))
		cx.K = uint32(mustUint(t, c[4], 32))
		cx.Turn = uint16(mustUint(t, c[5], 16))
		cx.Step = uint8(mustUint(t, c[6], 8))
		cx.Active = uint8(mustUint(t, c[7], 8))
		cx.StackEmpty = c[8] == "1"
		cx.Live = uint8(mustUint(t, c[9], 8))
		for i, tok := range strings.Split(c[10], ",") {
			cx.Commanders[i] = uint8(mustUint(t, tok, 8))
		}
		kind := uint8(mustUint(t, c[11], 8))
		purpose := mustHex64(t, c[12])
		opts := parseOptions(t, c[13])
		want := uint16(mustUint(t, c[14], 16))
		reset := c[1] == "1"
		var got uint16
		switch c[0] {
		case "fixed":
			sawFixed = true
			if reset {
				fixed.Reset(cx.Seed, cx.Seat)
			}
			got = fixed.Pick(opts, kind, purpose, &cx)
		case "random":
			sawRandom = true
			if reset {
				random.Reset(cx.Seed, cx.Seat)
			}
			got = random.Pick(opts, kind, purpose, &cx)
		default:
			t.Fatalf("row %d: unknown policy %q", n, c[0])
		}
		if got != want {
			t.Errorf("row %d: %s picked %d, want %d: %s", n, c[0], got, want, strings.Join(c, "\t"))
		}
		kinds[kind] = true
	}
	if len(rows) < 60 {
		t.Errorf("only %d policy rows", len(rows))
	}
	if !sawFixed || !sawRandom {
		t.Error("both policies must be covered")
	}
	for k := uint8(0); k <= KindOrder; k++ {
		if !kinds[k] {
			t.Errorf("decision kind %d is not covered by policy.tsv", k)
		}
	}
}

type projSeatJSON struct {
	Life            int32    `json:"life"`
	Lost            uint8    `json:"lost"`
	Poison          uint8    `json:"poison"`
	Hand            uint16   `json:"hand"`
	Library         uint16   `json:"library"`
	CommanderTax    uint8    `json:"commander_tax"`
	CommanderDamage []uint16 `json:"commander_damage"`
}

type projBFJSON struct {
	Ref        uint16 `json:"ref"`
	Controller uint8  `json:"controller"`
	Tapped     uint8  `json:"tapped"`
	Damage     uint16 `json:"damage"`
	PlusOne    uint16 `json:"plus_one"`
	MinusOne   uint16 `json:"minus_one"`
	Loyalty    uint16 `json:"loyalty"`
	AttachedTo uint16 `json:"attached_to"`
}

type projJSON struct {
	Turn        uint16         `json:"turn"`
	Step        uint8          `json:"step"`
	Active      uint8          `json:"active"`
	Priority    uint8          `json:"priority"`
	Seats       []projSeatJSON `json:"seats"`
	Graveyard   []uint16       `json:"graveyard"`
	Exile       []uint16       `json:"exile"`
	Command     []uint16       `json:"command"`
	Battlefield []projBFJSON   `json:"battlefield"`
	Stack       []uint16       `json:"stack"`
}

func (j *projJSON) projection() Projection {
	p := Projection{
		Turn: j.Turn, Step: j.Step, Active: j.Active, Priority: j.Priority,
		Graveyard: j.Graveyard, Exile: j.Exile, Command: j.Command, Stack: j.Stack,
	}
	for _, s := range j.Seats {
		p.Seats = append(p.Seats, SeatProjection{
			Life: s.Life, Lost: s.Lost, Poison: s.Poison, HandCount: s.Hand,
			LibraryCount: s.Library, CommanderTax: s.CommanderTax, CommanderDamage: s.CommanderDamage,
		})
	}
	for _, e := range j.Battlefield {
		p.Battlefield = append(p.Battlefield, BattlefieldEntry{
			ObjRef: e.Ref, Controller: e.Controller, Tapped: e.Tapped, Damage: e.Damage,
			PlusOne: e.PlusOne, MinusOne: e.MinusOne, Loyalty: e.Loyalty, AttachedTo: e.AttachedTo,
		})
	}
	return p
}

func TestGoldenProjection(t *testing.T) {
	rows := goldenRows(t, "projection.tsv")
	for n, c := range rows {
		if len(c) != 3 {
			t.Fatalf("row %d: %d columns, want 3", n, len(c))
		}
		var pj projJSON
		if err := json.Unmarshal([]byte(c[0]), &pj); err != nil {
			t.Fatalf("row %d: json: %v", n, err)
		}
		p := pj.projection()
		wantBytes, err := hex.DecodeString(c[1])
		if err != nil {
			t.Fatalf("row %d: bytes hex: %v", n, err)
		}
		got := p.AppendBytes(nil)
		if !bytes.Equal(got, wantBytes) {
			t.Errorf("row %d: projection bytes\n got %x\nwant %x", n, got, wantBytes)
		}
		want := mustHex64(t, c[2])
		if h := FNV1a64(wantBytes); h != want {
			t.Errorf("row %d: FNV1a64(golden bytes) = %016x, want %016x", n, h, want)
		}
		if h := p.Hash(); h != want {
			t.Errorf("row %d: Projection.Hash = %016x, want %016x", n, h, want)
		}
	}
	if len(rows) != 12 {
		t.Errorf("projection.tsv has %d rows, want 12", len(rows))
	}
}

func TestGoldenOptions(t *testing.T) {
	rows := goldenRows(t, "options.tsv")
	for n, c := range rows {
		if len(c) != 2 {
			t.Fatalf("row %d: %d columns, want 2", n, len(c))
		}
		opts := parseOptions(t, c[0])
		if got, want := OptionsHash(opts), mustHex64(t, c[1]); got != want {
			t.Errorf("row %d: options hash %016x, want %016x", n, got, want)
		}
	}
	if len(rows) < 16 {
		t.Errorf("options.tsv has %d rows, want at least 16", len(rows))
	}
}

func TestPackUnpack(t *testing.T) {
	code := Pack(ActTarget, 0x0012, 0x0093, 0x0004, OwnerFlag(1))
	if code != 0x9000120093000402 {
		t.Fatalf("Pack = %016x", code)
	}
	u := Unpack(code)
	if u != (Unpacked{Act: ActTarget, A: 0x12, B: 0x93, X: 4, Flags: 2}) {
		t.Fatalf("Unpack = %+v", u)
	}
	if o, ok := FlagOwner(u.Flags); !ok || o != 1 {
		t.Fatalf("FlagOwner = %d, %v", o, ok)
	}
	if _, ok := FlagOwner(0); ok {
		t.Fatal("flags 0 has no owner")
	}
}

func TestRefs(t *testing.T) {
	r := DealtRef(1, 3)
	if r != 16+128+3 {
		t.Fatalf("DealtRef = %d", r)
	}
	if s, ok := DealtSeat(r); !ok || s != 1 {
		t.Fatalf("DealtSeat = %d, %v", s, ok)
	}
	if p, ok := DealtPos(r); !ok || p != 3 {
		t.Fatalf("DealtPos = %d, %v", p, ok)
	}
	if IsDealtRef(SeatRef(3)) || !IsSeatRef(7) || IsSeatRef(8) {
		t.Fatal("seat and dealt refs overlap")
	}
	if !IsCreatedRef(CreatedRef(5)) || IsCreatedRef(RefNone) {
		t.Fatal("created ref range")
	}
}

func TestTraceRecords(t *testing.T) {
	cases := []struct{ got, want string }{
		{
			string(AppendHeader(nil, Header{Engine: "gorge", Commit: "abc", Policy: "canon-fixed", View: ViewMasked, Start: "00", Seats: 4})),
			"# engine=gorge commit=abc policy=canon-fixed view=masked start=00 seats=4",
		},
		{
			string(AppendDecision(nil, DecisionRec{Game: 2, K: 7, Seat: 1, Kind: KindChoose, Purpose: 0x3000920000000002, N: 3, OptionsHash: 0xab, Chosen: 1, Action: 0x9000000094000002})),
			"D\t2\t7\t1\t4\t3000920000000002\t3\t00000000000000ab\t1\t9000000094000002",
		},
		{string(AppendSync(nil, SyncRec{Game: 0, K: 0, ProjectionHash: 0x4dfa4cffd1f7979f})), "S\t0\t0\t4dfa4cffd1f7979f"},
		{string(AppendEnd(nil, EndRec{Game: 3, Winner: -1, Turns: 12, CanonicalDecisions: 40, NativeDecisions: 55, Elided: 9})), "E\t3\t-1\t12\t40\t55\t9"},
		{string(AppendException(nil, 1, 9, ClassUnencodable, "a\tb\nc")), "X\t1\t9\tunencodable\ta b c"},
		{string(AppendOptions(nil, 1, 2, []uint64{0, 0x7001140000000000})), "O\t1\t2\t0000000000000000,7001140000000000"},
		{string(AppendProjectionBytes(nil, 1, 2, []byte{0x00, 0xab, 0x10})), "P\t1\t2\t00ab10"},
		{string(AppendHeader(nil, Header{Engine: "gorge", Commit: "abc", Policy: "canon-fixed", View: ViewMasked, Start: "00", Seats: 4, Pay: PayFollow})),
			"# engine=gorge commit=abc policy=canon-fixed view=masked start=00 seats=4 pay=follow"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d:\n got %q\nwant %q", i, c.got, c.want)
		}
	}
	if !IsDigestLine([]byte("D\t0")) || !IsDigestLine([]byte("S\t0")) || !IsDigestLine([]byte("E\t0")) ||
		IsDigestLine([]byte("X\t0")) || IsDigestLine([]byte("M\t0")) || IsDigestLine([]byte("# engine")) {
		t.Error("IsDigestLine")
	}
}

// TestPayRecMatchesRust pins the M record against the same golden literal the
// Rust test asserts (crates/gx-oracle/src/trace/pay.rs), so the two writers
// agree byte for byte.
func TestPayRecMatchesRust(t *testing.T) {
	const golden = "M\t3\t12\t2\t3000000000140001\t0\t0114/010000,~life:2\t01/000100\t000000,r000100"
	want := PayRec{Game: 3, K: 12, Seat: 2, Purpose: 0x3000000000140001, N: 0,
		Steps: "0114/010000,~life:2", Cost: "01/000100", Pool: "000000,r000100"}
	if got := string(AppendPay(nil, want)); got != golden {
		t.Fatalf("AppendPay:\n got %q\nwant %q", got, golden)
	}
	got, err := ParsePay(golden)
	if err != nil {
		t.Fatalf("ParsePay(%q): %v", golden, err)
	}
	if got != want {
		t.Fatalf("ParsePay = %+v, want %+v", got, want)
	}
	if got, err := ParsePay(golden + "\r\n"); err != nil || got != want {
		t.Fatalf("ParsePay with a trailing newline = %+v, %v", got, err)
	}
	for _, line := range []string{
		"M\t3\t12\t2\t3000000000140001\t0\t-\t00/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t~life:2\t02/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t~tap:0114,~sac:0200,~exile:0300\tff/012345\t000000,r000110",
		"M\t3\t12\t2\t3000000000140001\t0\t0114/010000,~unknown\t01/000100\t000000",
	} {
		rec, err := ParsePay(line)
		if err != nil {
			t.Fatalf("ParsePay(%q): %v", line, err)
		}
		if string(AppendPay(nil, rec)) != line {
			t.Fatalf("round trip %q != %q", string(AppendPay(nil, rec)), line)
		}
	}
	for _, line := range []string{
		"",
		"N\t3\t12\t2\t3000000000140001\t0\t-\t00/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t-\t00/000000",
		"M\t3\t12\t2\t30000000001400G1\t0\t-\t00/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t0114/01000\t00/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t~life:x\t02/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t-\t1/000000\t000000",
		"M\t3\t12\t2\t3000000000140001\t0\t-\t00/000000\t000000,r00100",
		golden + "\textra",
	} {
		if _, err := ParsePay(line); err == nil {
			t.Errorf("ParsePay(%q) accepted a malformed line", line)
		}
	}
}

// TestPayRecOfferTrailerIsOptional is XPAY5's half of the shared grammar: the
// tenth field is additive, so an 8-field record (every trace written before it)
// and a 9-field one both parse, and the writer emits no trailer when it has no
// set.
func TestPayRecOfferTrailerIsOptional(t *testing.T) {
	const golden = "M\t3\t12\t2\t3000000000140001\t0\t0114/010000\t01/000100\t000000"
	with := golden + "\toffer=0114:U,0119:R"
	rec, err := ParsePay(golden)
	if err != nil {
		t.Fatalf("ParsePay: %v", err)
	}
	if rec.Offer != "" {
		t.Fatalf("[expect] no offer set on an 8-field record, got %q", rec.Offer)
	}
	rec, err = ParsePay(with)
	if err != nil {
		t.Fatalf("ParsePay(%q): %v", with, err)
	}
	if rec.Offer != "0114:U,0119:R" {
		t.Fatalf("[expect] offer %q, got %q", "0114:U,0119:R", rec.Offer)
	}
	if got := string(AppendPay(nil, rec)); got != with {
		t.Fatalf("AppendPay = %q, want %q", got, with)
	}
	if rec, err = ParsePay(golden + "\toffer=-"); err != nil || rec.Offer != "-" {
		t.Fatalf("[expect] an empty set parses, got %q, %v", rec.Offer, err)
	}
	for _, bad := range []string{"offer=0114:u", "offer=0114:X", "offer=114:U",
		"offer=0114:UU", "offer=", "offer=0114:U,", "extra=0114:U"} {
		if _, err := ParsePay(golden + "\t" + bad); err == nil {
			t.Errorf("ParsePay accepted %q", bad)
		}
	}
}

func TestRollingMatchesFNVOverLines(t *testing.T) {
	lines := []string{"S\t0\t0\t00000000000000ff", "D\t0\t0\t0\t0\t0000000000000000\t1\t00000000000000aa\t0\t0000000000000000"}
	state := RollingInit
	var all []byte
	for _, l := range lines {
		state = Rolling(state, []byte(l))
		all = append(all, l...)
		all = append(all, '\n')
	}
	if state != FNV1a64(all) {
		t.Fatalf("rolling %016x != fnv over lines %016x", state, FNV1a64(all))
	}
}

func TestStartRoundTrip(t *testing.T) {
	line := `{"schema":1,"game":3,"seed":18446744073709551615,"first":2,"life":40,"seats":[` +
		`{"deck":"a.json","commanders":[0],"hand":[1,2],"library":[3,4,5]},` +
		`{"deck":"b.json","commanders":[],"hand":[],"library":[]}]}`
	g, err := ParseStart([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if g.Seed != 18446744073709551615 || g.First != 2 || g.Life != 40 || len(g.Seats) != 2 {
		t.Fatalf("parsed %+v", g)
	}
	if cards := g.Seats[0].Cards(); len(cards) != 6 || cards[0] != 0 || cards[1] != 1 || cards[5] != 5 {
		t.Fatalf("cards %v", cards)
	}
	if got := string(AppendStart(nil, &g)); got != line {
		t.Fatalf("round trip\n got %s\nwant %s", got, line)
	}
	if !IsStartLine([]byte(line)) || IsStartLine([]byte(`{"seats":[]}`)) {
		t.Fatal("IsStartLine")
	}
}

func TestStartErrors(t *testing.T) {
	base := `{"schema":1,"game":0,"seed":1,"first":0,"life":40,"seats":[{"deck":"a","hand":[1]}]}`
	if _, err := ParseStart([]byte(base)); err != nil {
		t.Fatalf("base line: %v", err)
	}
	cases := []struct {
		name string
		line string
		want error
	}{
		{"syntax", `{"schema":1,`, ErrStartSyntax},
		{"trailing", base + ` x`, ErrStartSyntax},
		{"schema", strings.Replace(base, `"schema":1`, `"schema":2`, 1), ErrStartSchema},
		{"no schema", strings.Replace(base, `"schema":1,`, ``, 1), ErrStartMissingField},
		{"no seed", strings.Replace(base, `"seed":1,`, ``, 1), ErrStartMissingField},
		{"no deck", strings.Replace(base, `"deck":"a",`, ``, 1), ErrStartMissingField},
		{"bad number", strings.Replace(base, `[1]`, `[70000]`, 1), ErrStartInvalidNumber},
		{"deck name", strings.Replace(base, `"a"`, `"`+strings.Repeat("x", 129)+`"`, 1), ErrStartDeckNameLong},
	}
	for _, c := range cases {
		if _, err := ParseStart([]byte(c.line)); err != c.want {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

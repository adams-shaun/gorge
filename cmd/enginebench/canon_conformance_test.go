// The gorge adapter against gaussian's canonical decision conformance fixtures
// (tools/xengine/parity/golden/decisions.tsv, design docs/hld/26-policies.md#canonical-decisions):
// each row with a gorge decision is posed through canonGame.handle, and the first
// canonical decision written must have the row's kind and options. The fixture
// is read through GX_GOLDEN_DIR like internal/xcanon's golden tests.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// conformanceRefs are the refs of the fixture's obj=1..8.
var conformanceRefs = []uint16{
	xcanon.DealtRef(0, 0), xcanon.DealtRef(0, 1), xcanon.DealtRef(0, 2), xcanon.DealtRef(0, 3),
	xcanon.DealtRef(1, 0), xcanon.DealtRef(1, 1), xcanon.DealtRef(1, 2), xcanon.DealtRef(1, 3),
}

var conformanceKinds = map[string]uint8{
	"PRIORITY": xcanon.KindPriority, "MULLIGAN": xcanon.KindMulligan, "ATTACK": xcanon.KindAttack,
	"BLOCK": xcanon.KindBlock, "CHOOSE": xcanon.KindChoose, "ORDER": xcanon.KindOrder,
	"ARRANGE": xcanon.KindArrange, "DIVISION": xcanon.KindDivision, "UNLESS": xcanon.KindUnless,
}

func conformancePath(t *testing.T) string {
	t.Helper()
	if d := os.Getenv("GX_GOLDEN_DIR"); d != "" {
		return filepath.Join(d, "decisions.tsv")
	}
	if f := flag.Lookup("test.run"); f != nil && strings.Contains(f.Value.String(), "Conformance") {
		t.Fatal("GX_GOLDEN_DIR is unset: export it as tools/xengine/parity/golden of the gaussian repository")
	}
	t.Skip("ENV: GX_GOLDEN_DIR is unset; the conformance fixtures are not available")
	return ""
}

// conformanceGame is a test game whose ObjIDs 1..8 are the fixture's objects
// (creatures; 1..4 owned by seat 0, 5..8 by seat 1) and its trace buffer.
func conformanceGame(t *testing.T) (*canonGame, *bytes.Buffer) {
	t.Helper()
	c, buf := newTestCanonGame(len(conformanceRefs))
	c.deal.dealt = append([]uint16(nil), conformanceRefs...)
	for i := range conformanceRefs {
		owner := state.PlayerID(i / 4)
		o := c.e.G.AddObject(&cards.Card{Faces: []*cards.Face{{Types: []string{"Creature"}}}}, owner)
		if o.ID != state.ObjID(i+1) {
			t.Fatalf("fixture object %d got ObjID %d", i+1, o.ID)
		}
	}
	return c, buf
}

func conformanceInt(t *testing.T, id, s string) int {
	t.Helper()
	v, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("%s: bad number %q", id, s)
	}
	return v
}

// conformanceDecision builds the decision of a gorge column:
// `<decision.Kind> [player=P] [min=M] [max=N] : opt; opt...`.
func conformanceDecision(t *testing.T, id, col string) *decision.Decision {
	t.Helper()
	head, opts, ok := strings.Cut(col, ":")
	if !ok {
		t.Fatalf("%s: bad gorge column %q", id, col)
	}
	hf := strings.Fields(head)
	d := &decision.Decision{Kind: decision.Kind(hf[0])}
	for _, kv := range hf[1:] {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "player":
			d.Player = state.PlayerID(conformanceInt(t, id, v))
		case "min":
			d.Min = conformanceInt(t, id, v)
		case "max":
			d.Max = conformanceInt(t, id, v)
		default:
			t.Fatalf("%s: unknown decision field %q", id, k)
		}
	}
	for i, o := range strings.Split(opts, ";") {
		of := strings.Fields(o)
		opt := decision.Option{Index: i, Kind: of[0]}
		for _, kv := range of[1:] {
			k, v, _ := strings.Cut(kv, "=")
			if k == "label" { // a word, '_' for a space
				opt.Label = strings.ReplaceAll(v, "_", " ")
				continue
			}
			n := conformanceInt(t, id, v)
			switch k {
			case "idx":
				opt.Index = n
			case "obj":
				opt.Obj = state.ObjID(n)
			case "player":
				opt.Player = state.PlayerID(n)
			case "amount":
				opt.Amount = n
			case "attacker":
				opt.Attacker = state.ObjID(n)
			default:
				t.Fatalf("%s: unknown option field %q", id, k)
			}
		}
		d.Options = append(d.Options, opt)
	}
	return d
}

func TestCanonConformanceFixtures(t *testing.T) {
	raw, err := os.ReadFile(conformancePath(t))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 9 {
			t.Fatalf("decisions.tsv column count: %q", line)
		}
		id, col := c[0], c[7]
		if col == "-" {
			continue
		}
		kind, ok := conformanceKinds[c[1]]
		if !ok {
			t.Fatalf("%s: unknown kind %q", id, c[1])
		}
		var want []uint64
		for _, h := range strings.Split(c[4], ",") {
			v, err := strconv.ParseUint(h, 16, 64)
			if err != nil {
				t.Fatalf("%s: expected %q: %v", id, h, err)
			}
			want = append(want, v)
		}
		g, buf := conformanceGame(t)
		d := conformanceDecision(t, id, col)
		g.handle(d)
		_ = g.sink.w.Flush()
		decs := parseCanonDecisionsWithOpts(t, buf.String())
		if len(decs) == 0 {
			t.Errorf("%s: no canonical decision posed (%v):\n%s", id, g.st.StopDetails, buf.String())
			continue
		}
		got := decs[0]
		if got.kind != kind {
			t.Errorf("%s: kind %d, want %s (%d)", id, got.kind, c[1], kind)
		}
		if fmt.Sprintf("%x", got.opts) != fmt.Sprintf("%x", want) {
			t.Errorf("%s: options %x, want %x", id, got.opts, want)
		}
		rows++
	}
	t.Logf("checked %d decisions.tsv rows against the gorge adapter", rows)
}

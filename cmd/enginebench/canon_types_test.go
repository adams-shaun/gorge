package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// The follower's creature-type list is the contract file's (gap G1).
func TestCreatureTypeListIsTheContractFile(t *testing.T) {
	dir := os.Getenv("GX_GOLDEN_DIR")
	if dir == "" {
		t.Skip("ENV: GX_GOLDEN_DIR is unset; the contract list is not available")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "creature_types.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\t")
	if strings.Join(creatureTypeList, "\t") != strings.Join(want, "\t") {
		t.Fatalf("creatureTypeList differs from creature_types.tsv (%d vs %d words)", len(creatureTypeList), len(want))
	}
}

// A type ask is MODE over the list place, whatever order gorge lists the
// vocabulary in, and a word off the list is withheld.
func TestTypeAskIsModeOverTheContractList(t *testing.T) {
	c, buf := newTestCanonGame(2)
	d := &decision.Decision{Kind: decision.KChoose, Min: 1, Max: 1}
	for i, l := range []string{"Zombie", "Armored", "Time Lord", "Advisor"} {
		d.Options = append(d.Options, decision.Option{Index: i, Kind: "type", Label: l})
	}
	c.handle(d)
	_ = c.sink.w.Flush()
	decs := parseCanonDecisionsWithOpts(t, buf.String())
	if len(decs) == 0 {
		t.Fatalf("no canonical decision posed: %v", c.st.StopDetails)
	}
	want := []uint64{
		xcanon.Pack(xcanon.ActMode, 0, 0, 0, 0),
		xcanon.Pack(xcanon.ActMode, 0, 0, 327, 0),
		xcanon.Pack(xcanon.ActMode, 0, 0, 365, 0),
	}
	if len(decs[0].opts) != len(want) {
		t.Fatalf("options %x, want %x", decs[0].opts, want)
	}
	for i := range want {
		if decs[0].opts[i] != want[i] {
			t.Fatalf("options %x, want %x", decs[0].opts, want)
		}
	}
}

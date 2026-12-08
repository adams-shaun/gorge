package main

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/state"
)

// A ward trigger's election names no source and no object; an ordinary
// "unless" ask names its source and is UNLESS too; a switched "you may pay"
// ask, and an ask with no ability behind it, stay a MODE pair.
func TestWardElectionIsTheSourcelessUnlessPair(t *testing.T) {
	ward := &decision.Decision{Kind: decision.KModes, ResumeKind: "unless_pay", Options: []decision.Option{
		{Index: 0, Kind: "mode", Mode: decision.ModeUnlessPay},
		{Index: 1, Kind: "mode", Mode: decision.ModeUnlessDecline},
	}}
	if !wardElection(ward) {
		t.Fatal("a sourceless unless_pay pair is a ward election")
	}
	ask := func(sa *cards.SA) *decision.Decision {
		return &decision.Decision{Kind: decision.KModes, ResumeKind: "unless_pay", Source: 7, ResumeSA: sa, Options: []decision.Option{
			{Index: 0, Kind: "mode", Obj: 7, Mode: decision.ModeUnlessPay},
			{Index: 1, Kind: "mode", Obj: 7, Mode: decision.ModeUnlessDecline},
		}}
	}
	if wardElection(ask(nil)) {
		t.Fatal("an unless ask with a source and no ability is not an election")
	}
	if !wardElection(ask(&cards.SA{Params: map[string]string{"UnlessCost": "Discard<1/Card>"}})) {
		t.Fatal("an ordinary unless ask is UNLESS (CR 118.12)")
	}
	if wardElection(ask(&cards.SA{Params: map[string]string{"UnlessCost": "Discard<1/Card>", "UnlessSwitched": "True"}})) {
		t.Fatal("a switched \"you may pay\" ask stays a MODE pair")
	}
}

// A mode index is the printed ordinal only for an unfiltered ask; a filtered
// "modes" ask maps through its eligible list.
func TestModeOrdinalWithoutResumeKeepsIndex(t *testing.T) {
	d := &decision.Decision{Kind: decision.KModes}
	o := &decision.Option{Index: 2, Kind: "mode"}
	if got := modeOrdinal(d, o); got != 2 {
		t.Fatalf("modeOrdinal = %d, want 2", got)
	}
}

// A filtered mode ask maps its dense option index back to the printed ordinal
// (CR 700.2, 700.2a), whether it is a "modes" ask or a cast's "cast_modes"
// ask (an escalate spell's, CR 702.120a).
func TestModeOrdinalMapsFilteredAsks(t *testing.T) {
	sa := &cards.SA{Params: map[string]string{"Choices": "DBA,DBB,DBC"}}
	for _, tc := range []struct {
		kind  string
		index int
		want  int
	}{
		{"modes", 1, 2},
		{"cast_modes", 1, 2},
		{"cast_modes", 0, 0},
		{"unless_pay", 1, 1},
	} {
		d := &decision.Decision{Kind: decision.KModes, ResumeKind: tc.kind, ResumeSA: sa, ResumeModes: []string{"DBA", "DBC"}}
		o := &decision.Option{Index: tc.index, Kind: "mode"}
		if got := modeOrdinal(d, o); got != tc.want {
			t.Errorf("%s index %d: modeOrdinal = %d, want %d", tc.kind, tc.index, got, tc.want)
		}
	}
}

func TestAltAddPayTotal(t *testing.T) {
	for _, tc := range []struct {
		label string
		n     int64
		pay   bool
	}{
		{"Pay 3 B", 4, true},
		{"Pay WW", 2, true},
		{"Sacrifice 1 creature", 0, false},
		{"Pay 2 life", 0, false},
	} {
		n, pay := altAddPayTotal(tc.label)
		if n != tc.n || pay != tc.pay {
			t.Errorf("altAddPayTotal(%q) = %d, %v; want %d, %v", tc.label, n, pay, tc.n, tc.pay)
		}
	}
}

// A ward election with no engine or no ability to price is never "unpayable":
// the follower poses it as before (CR 702.21a).
func TestWardUnpayableNeedsEngineAndAbility(t *testing.T) {
	c := &canonGame{}
	if c.wardUnpayable(&decision.Decision{}) {
		t.Fatal("no engine: not unpayable")
	}
}

// An ask with no placed trigger behind it has no placement index.
func TestPlacedAskWithoutStackIsNone(t *testing.T) {
	d := &decision.Decision{Kind: decision.KModes, ResumeKind: "modes", Source: 5}
	if at, _ := placedAsk(&state.Game{}, 0, d); at != -1 {
		t.Fatalf("placed index %d, want -1", at)
	}
}

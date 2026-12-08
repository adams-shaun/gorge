package main

import (
	"testing"

	"github.com/adams-shaun/gorge/internal/xcanon"
)

// The kicked cast is its own CAST code (the plain code with FlagKicked, CR
// 601.2b, 702.33a), owner bits and the alternative-cost ordinal untouched.
func TestCastCodeKickedIsTheCastPlusTheFlag(t *testing.T) {
	plain := castCode(7, 2, false, xcanon.OwnerFlag(1))
	kicked := castCode(7, 2, true, xcanon.OwnerFlag(1))
	if plain == kicked {
		t.Fatalf("kicked cast collapsed into the plain code %#x", plain)
	}
	if kicked != plain|uint64(xcanon.FlagKicked) {
		t.Fatalf("kicked = %#x, want plain %#x plus the flag", kicked, plain)
	}
	u := xcanon.Unpack(kicked)
	if u.Act != xcanon.ActCast || u.A != 7 || u.X != 2 {
		t.Fatalf("kicked cast unpacks to %+v", u)
	}
	if seat, ok := xcanon.FlagOwner(u.Flags); !ok || seat != 1 {
		t.Fatalf("owner = %d, %v, want seat 1", seat, ok)
	}
}

func TestKickedModeIsOnlyTheSingleKicker(t *testing.T) {
	for mode, want := range map[string]bool{"": false, "kicked": true, "kicked1": false, "kicked2": false, "flashback": false} {
		if got := kickedMode(mode); got != want {
			t.Errorf("kickedMode(%q) = %v, want %v", mode, got, want)
		}
	}
}

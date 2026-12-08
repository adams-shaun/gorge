package main

import "testing"

// A mayflash cost is the printed cost plus the keyword's extra; only plain
// mana symbols are priced.
func TestPlainManaCost(t *testing.T) {
	pc, ok := plainManaCost("U U 2")
	if !ok || pc.Generic != 2 || pc.Mana[1] != 2 {
		t.Fatalf("plainManaCost(U U 2) = %+v, %v", pc, ok)
	}
	for _, s := range []string{"W/U 2", "X U", "P/U"} {
		if _, ok := plainManaCost(s); ok {
			t.Errorf("plainManaCost(%q) priced a non-plain cost", s)
		}
	}
}

package dirac

import (
	"slices"
	"testing"
)

// bruteTrampleSplits is gorge's trampleSplits, written out: every split of p
// over the blockers (and the recipient, with hasDef) in lexicographic order,
// the recipient taking a point only when every blocker holds its lethal, with
// the lethal-first default moved to the front when it is legal.
func bruteTrampleSplits(p int, lethal []uint8, hasDef bool) [][]uint8 {
	n := len(lethal)
	bins := n
	if hasDef {
		bins++
	}
	var out [][]uint8
	cur := make([]uint8, 0, bins)
	var rec func(rem int)
	rec = func(rem int) {
		if len(cur) == bins-1 {
			sp := append(slices.Clone(cur), uint8(rem))
			legal := !hasDef || sp[n] == 0
			if !legal {
				legal = true
				for i, l := range lethal {
					if sp[i] < l {
						legal = false
					}
				}
			}
			if legal {
				out = append(out, sp)
			}
			return
		}
		for v := 0; v <= rem; v++ {
			cur = append(cur, uint8(v))
			rec(rem - v)
			cur = cur[:len(cur)-1]
		}
	}
	rec(p)
	var def [MaxPerm + 1]uint8
	if dn, ok := trampleDefault(p, lethal, hasDef, def[:]); ok {
		for i, sp := range out {
			if slices.Equal(sp, def[:dn]) {
				return append([][]uint8{sp}, append(out[:i:i], out[i+1:]...)...)
			}
		}
	}
	return out
}

// TestTrampleSplitAtMatchesGorgeOrder: CR 702.19b. TrampleSplits and
// TrampleSplitAt list exactly gorge's trampler splits in gorge's order, for
// one to three blockers, every lethal 0..3, power 0..7, with and without an
// attacked recipient.
func TestTrampleSplitAtMatchesGorgeOrder(t *testing.T) {
	var lethals [][]uint8
	for a := uint8(0); a < 4; a++ {
		lethals = append(lethals, []uint8{a})
		for b := uint8(0); b < 4; b++ {
			lethals = append(lethals, []uint8{a, b})
			for c := uint8(0); c < 4; c++ {
				lethals = append(lethals, []uint8{a, b, c})
			}
		}
	}
	for _, l := range lethals {
		for p := 0; p < 8; p++ {
			for _, hasDef := range []bool{false, true} {
				want := bruteTrampleSplits(p, l, hasDef)
				if got := TrampleSplits(p, l, hasDef); got != len(want) && !(got == 129 && len(want) > 128) {
					t.Fatalf("lethal %v p %d def %v: count %d, want %d", l, p, hasDef, got, len(want))
				}
				for i, w := range want {
					var out [MaxPerm + 1]uint8
					n := TrampleSplitAt(p, l, hasDef, i, out[:])
					if !slices.Equal(out[:n], w) {
						t.Fatalf("lethal %v p %d def %v: split %d = %v, want %v", l, p, hasDef, i, out[:n], w)
					}
				}
			}
		}
	}
}

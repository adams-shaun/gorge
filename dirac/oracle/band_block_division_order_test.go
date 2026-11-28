package oracle

import "testing"

// CR 702.22h/k: when one blocker is declared against a band, it blocks every
// member, so each of the band's blockers divides its combat damage among both
// attackers. Gorge asks those divisions in the order each attacker's block
// list holds them (the declared pair first, the band-added mates after).
// The kernel's band-expanded further-block records reused a declaration
// ordinal the declared pairs already held, so its block-key sort tied and
// asked the two blockers in the other order (tail-12 pair 33 of the
// Enduring Scalelord focus pool, decision 1018).
func TestBandBlockDivisionOrderLockstep(t *testing.T) {
	t.Parallel()
	stdReproNamed(t, "band_block_division_order")
}

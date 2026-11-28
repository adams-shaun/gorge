package rules

import "github.com/adams-shaun/gorge/engine/events"

// cleanupSBAPerformed reports whether evs, the events a cleanup step's CR
// 514.3a state-based check emitted, hold a performed state-based action. A
// soulbond unpair (CR 702.95e) rides the check's batch (unpairNoncreatures)
// but is not a state-based action: CR 704.5 does not list it, so an unpair
// alone gives no player priority in the cleanup step.
func cleanupSBAPerformed(evs []events.Event) bool {
	for i := range evs {
		if evs[i].Kind != events.Pair || len(evs[i].IDs) != 0 {
			return true
		}
	}
	return false
}

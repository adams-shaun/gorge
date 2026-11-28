package rules

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// After the payer announces X in a triggered-cost window (CR 601.2b), the pay
// option and the prompt name the announced count, not the unfolded "X". Inline
// synthetic fixtures only.

const sacXArtifactDrawScript = "Name:SacX Artifact Draw\nManaCost:B\nTypes:Creature Human\nPT:2/2\n" +
	"T:Mode$ ChangesZone | Origin$ Any | Destination$ Battlefield | ValidCard$ Card.Self | Execute$ TrigDraw\n" +
	"SVar:TrigDraw:AB$ Draw | NumCards$ X | Cost$ Sac<X/Artifact>\n" +
	"SVar:X:Count$xPaid\nOracle:x\n"

// announcedPayWindow announces X = 2 on d and returns the follow-up pay window
// and its pay option.
func announcedPayWindow(t *testing.T, e *Engine, d *decision.Decision) (*decision.Decision, decision.Option) {
	t.Helper()
	submitChoices(t, e, xOption(t, d, 2))
	d = e.Pending()
	if d == nil {
		t.Fatal("no pay window after announcing X = 2")
	}
	pay, _ := windowPayDecline(t, d)
	if pay < 0 {
		t.Fatalf("Sac<2> was not offered as payable: %+v", d.Options)
	}
	return d, d.Options[pay]
}

func assertLabelNamesTwo(t *testing.T, d *decision.Decision, label, want string) {
	t.Helper()
	if label != want {
		t.Fatalf("pay option label = %q, want %q", label, want)
	}
	_, phrase, _ := strings.Cut(d.Prompt, " — ")
	if strings.Contains(phrase, "X ") || !strings.Contains(phrase, "2 ") {
		t.Fatalf("prompt = %q, want the announced count 2 and no X", d.Prompt)
	}
}

func TestTriggerCostLabelNamesAnnouncedX(t *testing.T) {
	t.Parallel()
	t.Run("artifact", func(t *testing.T) {
		const relicA = "Name:SacX Relic A\nManaCost:1\nTypes:Artifact\nOracle:x\n"
		const relicB = "Name:SacX Relic B\nManaCost:1\nTypes:Artifact\nOracle:x\n"
		e, _, src := newFixtureDeck(t, 1, sacXArtifactDrawScript, relicA, relicB)
		e.pending = nil
		ids := []state.ObjID{
			namedCardInZones(t, e, 0, "SacX Relic A", state.ZHand, state.ZLibrary),
			namedCardInZones(t, e, 0, "SacX Relic B", state.ZHand, state.ZLibrary),
			src,
		}
		for _, id := range ids {
			if z := e.G.Obj(id).Zone; z != state.ZBattlefield {
				e.emit(events.Event{Kind: events.MoveZone, Obj: id, From: z, To: state.ZBattlefield})
			}
		}
		e.putTriggersOnStack()
		e.resolveTop()
		d := e.Pending()
		if d == nil || d.Kind != decision.KChoose || len(d.Options) != 3 {
			t.Fatalf("expected the trigger-cost X ask over X = 0..2, got %+v", d)
		}
		d, opt := announcedPayWindow(t, e, d)
		assertLabelNamesTwo(t, d, opt.Label, "Sacrifice 2 artifact")
	})
	t.Run("another creature", func(t *testing.T) {
		e, _, _, d := sacXWindow(t)
		d, opt := announcedPayWindow(t, e, d)
		assertLabelNamesTwo(t, d, opt.Label, "Sacrifice 2 other creature")
	})
}

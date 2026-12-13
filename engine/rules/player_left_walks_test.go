package rules

// The six player walks the census once classed `includes` (CR 800.4a, CR
// 104.3: a player who has lost leaves). Five now skip the leaver; the monarch
// exile counts them on purpose (CR 610.3b, 800.4i). Each test seats a pod of
// four, makes seat 2 lose, and exercises one walk. A two-seat game ends when a player leaves, so
// only a pod can tell these walks apart from their skipping siblings.

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/effects"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

const leftSeat = state.PlayerID(2)

// leftWalksPod is a four-seat engine parked on seat 0's first main phase,
// with named[i] put onto seat i's battlefield.
func leftWalksPod(t *testing.T, named [][]string) *Engine {
	t.Helper()
	reg := testutil.CorpusRegistry(t)
	decks := make([][]*cards.Card, 4)
	put := make([][]*cards.Card, 4)
	for i := range decks {
		if i < len(named) {
			for _, n := range named[i] {
				put[i] = append(put[i], mustCorpusCard(t, reg, n))
			}
		}
		decks[i] = append(append([]*cards.Card{}, put[i]...), mountainDeck(t, 40-len(put[i]))...)
	}
	e := New(seatZeroStart(Config{Seed: 4711, Names: []string{"a", "b", "c", "d"}, Decks: decks}))
	if e.choosing == chooseOpening {
		e.choosing = chooseNone
	}
	for seat, d := range put {
		for _, c := range d {
			for i := range e.G.Objs {
				o := &e.G.Objs[i]
				if o.Owner == state.PlayerID(seat) && o.Card == c && o.Zone != state.ZBattlefield {
					e.emit(events.Event{Kind: events.MoveZone, Obj: o.ID, From: o.Zone, To: state.ZBattlefield})
					break
				}
			}
		}
	}
	e.emit(events.Event{Kind: events.TurnChange, Player: 0, Amount: 2})
	e.emit(events.Event{Kind: events.StepChange, Step: state.StepMain1})
	if len(e.G.Players) != 4 {
		t.Fatalf("precondition: %d seats, want 4", len(e.G.Players))
	}
	return e
}

func leaveSeat(t *testing.T, e *Engine) {
	t.Helper()
	e.emit(events.Event{Kind: events.PlayerLost, Player: leftSeat, Text: "test"})
	if !e.G.Players[leftSeat].Lost {
		t.Fatal("precondition: seat 2 has not lost")
	}
}

// TestPlayerLeftWalksStepBoundaryPool: CR 500.4 empties the pools of the
// players in the game; no ManaClear names the leaver's seat.
func TestPlayerLeftWalksStepBoundaryPool(t *testing.T) {
	t.Parallel()
	e := leftWalksPod(t, nil)
	e.emit(events.Event{Kind: events.ManaAdd, Player: 1, Counter: "R", Amount: 1})
	e.emit(events.Event{Kind: events.ManaAdd, Player: leftSeat, Counter: "R", Amount: 1})
	leaveSeat(t, e)
	if e.G.Players[leftSeat].Pool.Total() == 0 || e.G.Players[1].Pool.Total() == 0 {
		t.Fatal("precondition: seats 1 and 2 must hold mana before the boundary")
	}
	mark := len(e.L.Events)
	e.finishStepBoundary(state.StepMain1, state.StepBeginCombat)
	cleared := map[state.PlayerID]bool{}
	for _, ev := range e.L.Events[mark:] {
		if ev.Kind == events.ManaClear {
			cleared[ev.Player] = true
		}
	}
	if !cleared[1] {
		t.Fatalf("seat 1's pool was not emptied at the boundary (the walk did not run)")
	}
	if cleared[leftSeat] {
		t.Fatalf("a ManaClear names seat %d, who has left the game", leftSeat)
	}
}

// TestPlayerLeftWalksMostLife: the leaver's higher life total does not set
// the "most life" bar for the players still in the game.
func TestPlayerLeftWalksMostLife(t *testing.T) {
	t.Parallel()
	e := leftWalksPod(t, nil)
	e.emit(events.Event{Kind: events.LifeChange, Player: leftSeat, Amount: 10})
	e.emit(events.Event{Kind: events.LifeChange, Player: 1, Amount: 5})
	if e.G.Players[leftSeat].Life <= e.G.Players[1].Life {
		t.Fatalf("precondition: leaver life %d must exceed seat 1's %d", e.G.Players[leftSeat].Life, e.G.Players[1].Life)
	}
	leaveSeat(t, e)
	if !effects.MatchesPlayerSpecCtx(e.G, "Player.withMostLife", 1, 0, effects.PlayerSpecCtx{}) {
		t.Fatalf("seat 1 (life %d) is not the player with the most life once seat 2 left", e.G.Players[1].Life)
	}
}

// TestPlayerLeftWalksControlReferents: the control/ownership referents
// (the NotedFor arm, the EnchantedBy arm, the Opponent.NonActive arm and the
// Player.<qualifier> arm)
// return no leaver, so the leaver's object matches none of them.
func TestPlayerLeftWalksControlReferents(t *testing.T) {
	t.Parallel()
	e := leftWalksPod(t, [][]string{{"Curse of the Pierced Heart"}, nil, {"Grizzly Bears"}})
	e.emit(events.Event{Kind: events.PlayerNoted, Player: leftSeat, Text: "Stargate"})
	e.emit(events.Event{Kind: events.LifeChange, Player: leftSeat, Amount: 10})
	bf := e.G.Zone(state.ZBattlefield, leftSeat)
	if len(bf) != 1 {
		t.Fatalf("precondition: seat 2 battlefield = %v, want the Bears", bf)
	}
	bears := e.G.Obj(bf[0])
	sc := effects.SpecContext{You: 0}
	specs := []string{
		"Card.OwnedBy Player.NotedForStargate",  // controlReferentPlayers#0
		"Card.ControlledBy Player.withMostLife", // playerSpecControlTargets#0
		"Card.ControlledBy Opponent.NonActive",  // playerSpecControlTargets#0 (Opponent.NonActive arm)
	}
	for _, spec := range specs {
		if !effects.MatchesObjectCtx(e.G, spec, bears, sc) {
			t.Fatalf("precondition: %q must match seat 2's Bears before seat 2 leaves", spec)
		}
	}
	// controlReferentPlayers#1: the Player.EnchantedBy arm, read against
	// seat 0's Curse attached to the leaver.
	var curse []state.ObjID
	for i := range e.G.Objs {
		if o := &e.G.Objs[i]; o.Owner == 0 && o.Face() != nil && o.Face().Name == "Curse of the Pierced Heart" {
			curse = append(curse, o.ID)
		}
	}
	if len(curse) != 1 {
		t.Fatalf("precondition: seat 0 owns curses %v, want one", curse)
	}
	if o := e.G.Obj(curse[0]); o.Zone != state.ZBattlefield {
		e.emit(events.Event{Kind: events.MoveZone, Obj: curse[0], From: o.Zone, To: state.ZBattlefield})
	}
	e.emit(events.Event{Kind: events.Attach, Obj: curse[0], Player: leftSeat, Text: "attach to player"})
	if o := e.G.Obj(curse[0]); !o.HasAttachedPlayer || o.AttachedPlayer != leftSeat {
		t.Fatal("precondition: the Curse must enchant seat 2")
	}
	curseSC := effects.SpecContext{You: 0, Source: curse[0]}
	const enchanted = "Card.ControlledBy Player.EnchantedBy"
	if !effects.MatchesObjectCtx(e.G, enchanted, bears, curseSC) {
		t.Fatalf("precondition: %q must match seat 2's Bears before seat 2 leaves", enchanted)
	}
	leaveSeat(t, e)
	for _, spec := range specs {
		if effects.MatchesObjectCtx(e.G, spec, bears, sc) {
			t.Errorf("%q still names seat 2, who has left the game", spec)
		}
	}
	if effects.MatchesObjectCtx(e.G, enchanted, bears, curseSC) {
		t.Errorf("%q still names seat 2, who has left the game", enchanted)
	}
}

// TestPlayerLeftWalksMonarchExile pins CR 610.3b with 800.4i over a pod: an
// opponent who took the crown after Palace Jailer's exile trigger went on the
// stack, and then left, still made the "until" event happen. Leaving does not
// undo it, so the Bears stay on the battlefield and no BecomeMonarch return is
// armed, even though the crown passed back to the Jailer's controller.
func TestPlayerLeftWalksMonarchExile(t *testing.T) {
	t.Parallel()
	e := leftWalksPod(t, [][]string{{"Palace Jailer"}, {"Grizzly Bears"}})
	victim := jailerExileOnStack(t, e)
	top := e.G.Obj(e.G.Stack[len(e.G.Stack)-1])
	e.emit(events.Event{Kind: events.MonarchChange, Player: leftSeat})
	if e.G.Players[leftSeat].BecameMonarchSeq <= top.PushMonarchSeq {
		t.Fatalf("precondition: seat 2 must take the crown after the push (became %d, push %d)",
			e.G.Players[leftSeat].BecameMonarchSeq, top.PushMonarchSeq)
	}
	leaveSeat(t, e)
	e.emit(events.Event{Kind: events.MonarchChange, Player: 0})
	e.resolveTop()
	if got := e.G.Obj(victim).Zone; got != state.ZBattlefield {
		t.Fatalf("victim zone = %s, want battlefield (an opponent became the monarch before it left, CR 610.3b, 800.4i)", got)
	}
	if n := countBecomeMonarchDelayed(e); n != 0 {
		t.Fatalf("BecomeMonarch registrations = %d, want 0", n)
	}
}

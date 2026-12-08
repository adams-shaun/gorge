package kgen

import "strings"

// handMoveEachOpp lowers a hand move whose owners are each opponent
// (DefinedPlayer$ Player.Other / Player.Opponent / Opponent: Hunted Wumpus).
// gorge effChangeZoneHandOwners walks the owners in AliveFrom(controller)
// order, each the chooser of their own hand's pick, each pick settled before
// the next owner is asked (handMoveOwnersWalk). The kernel's RepeatEach over
// the opponents (controller first, C 1, as repeatEachPlayers emits it) runs
// the one-owner ChooseMove with the repeated player as its owner (RefEach),
// the shape Worlds Within Worlds lowers to. Only the plain riders lower: a
// remembered set, a chooser other than the owner, a counted take, an
// attacking entry or an Aura's entry election (Charmed Griffin: the parked
// one-card Aura move is not walked per owner yet) refuses.
func (lc *lowerCtx) handMoveEachOpp(in lInstr, counted bool) error {
	who := in.Obj.Kind // rEachOpp, or rEachPlayer for DefinedPlayer$ Player
	if counted {
		return refuse("hand move of each opponent over a counted take")
	}
	for _, fl := range strings.Split(in.CS, "|") {
		switch fl {
		case "from=Hand", "Tapped", "Mandatory", "Confirm":
		default:
			return refuse("hand move of each opponent with %s", fl)
		}
	}
	at := len(lc.ab.Prog)
	// every player walks from the active player (C&1 clear, CR 101.4: gorge's
	// definedSpec lists Defined$ Player from Active); the opponents walk from
	// the controller (C 1)
	flag := 1
	if who == rEachPlayer {
		flag = 0
	}
	lc.emit(lInstr{Op: "RepeatEach", Obj: lRef{Kind: who}, C: flag})
	in.Obj = lRef{Kind: rEach}
	lc.emit(in)
	lc.ab.Prog[at].Skip = len(lc.ab.Prog) - at - 1
	return nil
}

// handOwnersEachOpp reports a DefinedPlayer$ spelling that names every
// opponent as the hand owners (gorge definedSpecOpponent). Spawner>
// TriggeredTarget also lowers to the opponent ref but names one player, the
// damaged one (Biting-Palm Ninja), and keeps its one-owner move.
func handOwnersEachOpp(dp string) bool {
	switch strings.TrimSpace(dp) {
	case "Player.Other", "Player.Opponent", "Opponent":
		return true
	}
	return false
}

// handOwnersEachPlayer: DefinedPlayer$ Player names every player as the hand
// owners (Kynaios and Tiro of Meletis, Sadistic Augermage, Mind Swords):
// gorge's searchPlayersFor walks them from the active player (APNAP, CR
// 101.4), each the chooser of their own pick, which the active-first
// RepeatEach over every player runs (handMoveEachOpp).
func handOwnersEachPlayer(dp string) bool {
	return strings.TrimSpace(dp) == "Player"
}

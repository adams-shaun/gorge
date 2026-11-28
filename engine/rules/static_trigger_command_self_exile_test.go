package rules

import (
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// TestStaticSelfExileFromCommandMeetsNoExileReturn: Blinding Beam's second
// mode is an Effect whose end is a Static$ True untap-step trigger exiling
// the Effect's own command-zone card (CR 611.2a, 611.2b: the effect simply
// ends, no stack object). An "exile until this leaves the battlefield" host
// whose exiled card asks as it returns cannot return anything while that
// body resolves, because the body moves only the Effect card and the Effect
// card is not the host. The gate must stay closed there; it must still open
// when the self-mover is the battlefield host itself (its own move returns
// the card in the same resolution). Fixtures are inline (the licensing rule).
func TestStaticSelfExileFromCommandMeetsNoExileReturn(t *testing.T) {
	t.Parallel()
	e := New(Config{Seed: 1, Names: []string{"a", "b"}, Decks: [][]*cards.Card{mountainDeck(t, 40), mountainDeck(t, 40)}})
	host := onBoard(t, e, 0, "Name:Test Grasp\nManaCost:2 W\nTypes:Enchantment\n"+
		"SVar:SelfExile:DB$ ChangeZone | Defined$ Self | Origin$ Battlefield | Destination$ Exile\nOracle:x\n")

	exiled := e.G.AddObject(card(t, siegeExiledCard), 1)
	exiled.Zone = state.ZExile
	e.G.SetZone(state.ZExile, 1, append(e.G.Zone(state.ZExile, 1), exiled.ID))
	e.G.Obj(host).ExileReturn = []state.ExileReturnEntry{{Obj: exiled.ID, From: state.ZBattlefield}}

	eff := e.G.AddObject(card(t, "Name:Blinding Beam Effect\nTypes:Effect\n"+
		"SVar:ExileEffect:DB$ ChangeZone | Defined$ Self | Origin$ Command | Destination$ Exile\nOracle:x\n"), 0)
	eff.Zone = state.ZCommand
	e.G.SetZone(state.ZCommand, 0, append(e.G.Zone(state.ZCommand, 0), eff.ID))
	e.staticEpoch, e.activeEpoch = -1, -1

	body := cards.ResolveSVar(eff.Face().SVars, "ExileEffect")
	hostBody := cards.ResolveSVar(e.G.Obj(host).Face().SVars, "SelfExile")
	if body == nil || hostBody == nil {
		t.Fatal("precondition: an ExileEffect / SelfExile body did not compile")
	}
	if !changeZoneMovesOnlySelfOffBattlefield(body) || !changeZoneMovesOnlySelfOffBattlefield(hostBody) {
		t.Fatal("precondition: the bodies are not self-only off-battlefield moves")
	}
	if !tapeExileReturnMayAsk(e) {
		t.Fatal("precondition: the host's exiled card does not ask as it returns")
	}
	if staticBodyCompetes(e, body, 0, eff.ID) {
		t.Error("the Effect's command-zone self-exile competes with the host's exile return; want ask-free")
	}
	if !staticBodyCompetes(e, hostBody, 0, host) {
		t.Error("the host's own self-exile does not compete with its exile return; want competing")
	}
}

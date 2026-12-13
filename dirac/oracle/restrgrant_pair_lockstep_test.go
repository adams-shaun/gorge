package oracle

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/cards"
)

// restrictedGrantPairScript gives every creature of its controller two
// "{T}: Add {G}" abilities; restrictA and restrictB put the creature-spell
// spend restriction (CR 106.6) on the first and the second.
func restrictedGrantPairScript(restrictA, restrictB bool) string {
	line := func(name string, restrict bool) string {
		r := ""
		if restrict {
			r = " | RestrictValid$ Spell.Creature"
		}
		return "SVar:" + name + ":AB$ Mana | Cost$ T | Produced$ G" + r + " | SpellDescription$ Probe mana {G}.\n"
	}
	return "Name:Twin Grant Probe\nManaCost:G\nTypes:Creature Elf\nPT:1/1\n" +
		"S:Mode$ Continuous | Affected$ Creature.YouCtrl | AddAbility$ TapA\n" +
		"S:Mode$ Continuous | Affected$ Creature.YouCtrl | AddAbility$ TapB\n" +
		line("TapA", restrictA) + line("TapB", restrictB) +
		"Oracle:Creatures you control have two mana abilities.\n"
}

// restrictedGrantPayOneScript is a {B} creature whose entering trigger may be
// paid with {G} (CR 118.12).
const restrictedGrantPayOneScript = "Name:Twin Pay Probe\nManaCost:B\nTypes:Creature Zombie\nPT:1/1\n" +
	"T:Mode$ ChangesZone | Origin$ Any | Destination$ Battlefield | ValidCard$ Card.Self | Execute$ TrigProbeDraw | TriggerDescription$ When CARDNAME enters, you may pay {G}. If you do, draw a card.\n" +
	"SVar:TrigProbeDraw:AB$ Draw | Cost$ G\n" +
	"Oracle:When Twin Pay Probe enters, you may pay {G}. If you do, draw a card.\n"

// TestRestrictedGrantPairLockstep: a creature holding two granted
// {T}: Add {G} abilities, one of them spendable only on creature spells
// (CR 106.6, 605.1a), funds a trigger's {G} (CR 118.12) through the manual
// window alike in both engines: the window takes the grant the payment may
// spend, wherever it is listed, so nothing is tapped for mana that only floats.
func TestRestrictedGrantPairLockstep(t *testing.T) {
	if isolate(t) {
		return
	}
	for _, c := range []struct {
		name   string
		ra, rb bool
		pay    string
	}{
		{"first restricted", true, false, restrictedGrantPayOneScript},
		{"second restricted", false, true, restrictedGrantPayOneScript},
		// {G}{G}: the potential bound counts the admitted grant alone, so a
		// lone creature offers no pay (CR 106.6, 118.12)
		{"first restricted pay two", true, false, twoGrantPayScript},
	} {
		t.Run(c.name, func(t *testing.T) {
			restrictedGrantPairLockstep(t, restrictedGrantPairScript(c.ra, c.rb), c.pay, c.pay == restrictedGrantPayOneScript)
		})
	}
}

// restrictedGrantPairLockstep plays seeds 41-100 of a mirror of grant
// creatures, pay creatures and basic lands, and reports every divergence. With
// needLone a run is vacuous unless some seed asks for the trigger's pay with
// one untapped grant creature and no untapped land (twoGrantLonePayAsk): the
// window then has only the creature's granted abilities to choose among.
func restrictedGrantPairLockstep(t *testing.T, grant, pay string, needLone bool) {
	t.Helper()
	dir := filters11Corpus(t, map[string]string{"Twin Grant Probe": grant, "Twin Pay Probe": pay}, "Forest", "Swamp")
	reg, err := cards.SharedCorpus(dir)
	if err != nil {
		t.Fatal(err)
	}
	deck := append(deckOf(10, "Twin Grant Probe"), append(deckOf(10, "Twin Pay Probe"),
		append(deckOf(10, "Forest"), deckOf(10, "Swamp")...)...)...)
	decks := [2][]string{deck, deck}
	var cardDecks [2][]*cards.Card
	var entries [2][]cardset.Entry
	for s, names := range decks {
		for _, n := range names {
			card, ok := reg.Lookup(n)
			if !ok {
				t.Fatalf("%s not in the corpus", n)
			}
			cardDecks[s] = append(cardDecks[s], card)
			entries[s] = append(entries[s], cardset.Entry{Name: n, Count: 1})
		}
	}
	set := printedDelveSetIn(t, dir, decks)
	tbl, _, _, err := set.Matchup(entries[0], entries[1])
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{}
	lone := 0
	for seed := uint64(41); seed <= 100; seed++ {
		m, err := NewMatchup(reg, [2]string{"restr-grant-a", "restr-grant-b"}, cardDecks, 1)
		if err != nil {
			t.Fatal(err)
		}
		k, err := SetSide(set, tbl, cfg)(m, seed)
		if err != nil {
			t.Fatal(err)
		}
		rnd := RandomPolicy(seed)
		pol := PolicyFunc(func(p *PickCtx) Canon {
			if twoGrantLonePayAsk(p.G) {
				lone++
			}
			return rnd.Pick(p)
		})
		res := Lockstep(m, seed, k, pol, RunConfig{Config: cfg, MaxDecisions: 6000, MaxTurns: 40})
		CloseSide(k)
		if d := res.Div; d != nil {
			t.Errorf("seed %d: diverged at decision %d: %s %s %v %s\nref %v\nker %v", seed, d.At, d.What, d.Field, d.Diff, d.Detail, d.RefOptions, d.KerOptions)
		}
		if strings.HasPrefix(res.Stall, KernelStallPrefix) || res.Stall == GorgeTriggerCapStall {
			t.Errorf("seed %d: stalled: %s", seed, res.Stall)
		}
	}
	t.Logf("lone-source pay asks: %d", lone)
	if needLone && lone == 0 && !t.Failed() {
		t.Fatal("no seed asked for the pay over a lone untapped grant creature, so the lockstep is vacuous")
	}
}

package oracle

import (
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/events"
	"github.com/adams-shaun/gorge/engine/state"
)

// The hosted-Commander census blockers this ticket lowers, played decision by
// decision against gorge (gorge leads) so the kernel takes the shape the same:
//
//   - Flayer of Loyalties: its cast trigger's DB$ GainControl carries
//     `AddKWs$ Haste & Trample & Annihilator:2` beside LoseControl$ EOT. The
//     kernel gains control of an opponent creature, grants it haste and
//     trample until end of turn (OpGrantKeyword) and rides a latent Attacks
//     trigger (the granted Annihilator 2) on an end-of-turn override record;
//     the stolen creature then attacks and the defending player sacrifices two
//     permanents, and at end of turn the creature returns.
//
//   - Ulalek, Fused Atrocity's shapes: a colourless-or-white hybrid pip in a
//     printed cost (CR 702.105: the caster announces {C} or {W} before
//     targets, gorge pay.AnnouncePip offers the printed first face), driven
//     by "Hybrid Probe"; and an AB$ CopySpellAbility trigger cost of
//     "you may pay {C}{C}" — a constant colourless resolution payment the
//     kernel pays from the pool's colourless units (kop.PayManaCPip on the
//     PayMana F), driven by "Copy Probe", an Eldrazi carrier whose SpellCast
//     trigger's copy resolves only once the {C}{C} was paid.
//
//   - Tesak, Judith's Hellhound: its Continuous static's AddKeyword$ Unleash
//     (the granted form, CR 702.86) lowered to kop.Static.Unleash. The
//     kernel reads each live static's grant beside CardDef.Unleash at the
//     can't-block gate (dirac/kw_unleash.go), as gorge's derived HasKW reads
//     it; a granted carrier asks no entry election, as gorge reads that
//     choice off the printed face. The real Tesak and Abzan Devotee drive its
//     case; the gate itself is forced by "Pack Leader Probe" and "Counter
//     Hound Probe", inline Dogs carrying the grant and the counter, whose
//     case FAILS unless some seed defends with the countered hound under
//     attack.
//
// The real Flayer costs {8}{C}{C}, which no 20-land mirror reaches, so its
// case only proves kgen lowers the printed card and the kernel agrees with
// gorge on every decision. The mechanism itself is driven by "Flayer Probe",
// an inline {2}{B} creature carrying the identical cast trigger script: its
// case FAILS unless some seed casts the probe, steals a creature, attacks
// with it, sees the defender sacrifice and sees the creature come back.
//
// Each case builds the kernel table with printedDelveSetIn (kgen), which is
// the RED signal: while kgen refuses the shape, printing the table fails. The
// policy casts the carrier, targets an opponent creature, attacks with
// everything and answers the rest at random from the seed's own stream.
type hostedCmdrCase struct {
	name    string
	carrier string
	seats   [2]string
	decks   [2][]string
	surface bool // GorgeAutopaySurface: offer payable casts gorge's planner will not price
	// fixtures are inline card scripts added to the corpus; real names the
	// corpus cards the decks also hold.
	fixtures map[string]string
	// reached, when set, must hold on some seed or the case fails.
	reached func(g *GorgeSide) bool
	// preferWarp makes the policy take a carrier cast for its warp cost
	// (canonical mode 8) whenever one is offered, so the warp arms are reached.
	preferWarp bool
	// refused names a deck card evidence refused (dirac/support/refused): the
	// case pins that refusal and plays no game, and fails once the refusal
	// clears so the lockstep games come back.
	refused string
}

// flayerProbeScript is Flayer of Loyalties' cast trigger on a {2}{B} body.
const flayerProbeScript = "Name:Flayer Probe\nManaCost:2 B\nTypes:Creature Eldrazi\nPT:2/2\n" +
	"T:Mode$ SpellCast | ValidCard$ Card.Self | Execute$ TrigGainControl | TriggerDescription$ Steal a creature for the turn.\n" +
	"SVar:TrigGainControl:DB$ GainControl | Untap$ True | ValidTgts$ Creature | AddKWs$ Haste & Trample & Annihilator:2 | LoseControl$ EOT | SubAbility$ DBAnimate\n" +
	"SVar:DBAnimate:DB$ Animate | Defined$ Targeted | Toughness$ 10 | Power$ 10\n" +
	"Oracle:When you cast this spell, gain control of target creature until end of turn.\n"

func hostedCmdrCases() []hostedCmdrCase {
	flayerDeck := append(deckOf(4, "Flayer of Loyalties"), deckOf(36, "Swamp")...)
	creatureDeck := append(deckOf(8, "Grizzly Bears"), deckOf(32, "Forest")...)
	probeDeck := append(deckOf(12, "Flayer Probe"), deckOf(28, "Swamp")...)
	probeHoundDeck := append(append(deckOf(12, "Pack Leader Probe"), deckOf(12, "Counter Hound Probe")...),
		deckOf(16, "Mountain")...)
	tesakDeck := append(append(deckOf(8, "Tesak, Judith's Hellhound"), deckOf(8, "Abzan Devotee")...),
		append(deckOf(16, "Mountain"), deckOf(8, "Forest")...)...)
	dogBearsDeck := append(deckOf(8, "Grizzly Bears"), deckOf(32, "Forest")...)
	hybridProbeDeck := append(append(deckOf(12, "Hybrid Probe"), deckOf(14, "Plains")...), deckOf(14, "Wastes")...)
	copyProbeDeck := append(deckOf(12, "Copy Probe"), deckOf(28, "Wastes")...)
	sweepProbeDeck := append(append(deckOf(8, "Sweep Probe"), deckOf(12, "Sweep Zap")...), deckOf(20, "Wastes")...)
	cullerDeck := append(deckOf(12, "Timeline Culler"), deckOf(28, "Swamp")...)
	// Ancient Ziggurat's mana may only be spent on a creature spell: the
	// graveyard warp's {B} has no other source (restricted-source pricing)
	zigguratCullerDeck := append(deckOf(12, "Timeline Culler"), deckOf(28, "Ancient Ziggurat")...)
	cataractsDeck := append(append(deckOf(14, "Cascading Cataracts"), deckOf(14, "Wastes")...), deckOf(12, "Tide Probe")...)
	// Static Orb is the opponent's: seat 1 casts it while seat 0's lands and
	// bears tap for their own spells, so seat 0's untap step reaches the cap.
	staticOrbDeck := append(deckOf(4, "Static Orb"), deckOf(36, "Swamp")...)
	orbBearsDeck := append(deckOf(20, "Grizzly Bears"), deckOf(20, "Forest")...)
	return append(append(devourCases(), []hostedCmdrCase{
		{
			name:     "flayer_probe_gain_control_granted_annihilator",
			carrier:  "Flayer Probe",
			seats:    [2]string{"hck-probe-a", "hck-probe-b"},
			decks:    [2][]string{probeDeck, creatureDeck},
			fixtures: map[string]string{"Flayer Probe": flayerProbeScript},
			reached:  flayerGrantedAnnihilatorSacrifices,
		},
		{
			name:    "flayer_gain_control_granted_annihilator",
			carrier: "Flayer of Loyalties",
			seats:   [2]string{"hck-flayer-a", "hck-flayer-b"},
			decks:   [2][]string{flayerDeck, creatureDeck},
			surface: true,
		},
		{
			name:     "hellhound_probe_granted_unleash_block",
			carrier:  "Pack Leader Probe",
			seats:    [2]string{"hck-hound-a", "hck-hound-b"},
			decks:    [2][]string{creatureDeck, probeHoundDeck},
			fixtures: map[string]string{"Pack Leader Probe": packLeaderProbeScript, "Counter Hound Probe": counterHoundProbeScript},
			reached:  grantedUnleashBlockGateReached,
		},
		{
			name:    "tesak_granted_unleash_other_dogs",
			carrier: "Tesak, Judith's Hellhound",
			seats:   [2]string{"hck-tesak-a", "hck-tesak-b"},
			decks:   [2][]string{tesakDeck, dogBearsDeck},
		},
		{
			name:     "ulalek_hybrid_pip",
			carrier:  "Hybrid Probe",
			seats:    [2]string{"hck-hyb-a", "hck-hyb-b"},
			decks:    [2][]string{hybridProbeDeck, creatureDeck},
			fixtures: map[string]string{"Hybrid Probe": hybridProbeScript},
			reached:  hybridPipCastReached,
		},
		{
			name:     "ulalek_five_hybrid_pip_cost",
			carrier:  "Five Hybrid Probe",
			seats:    [2]string{"hck-hyb5-a", "hck-hyb5-b"},
			decks:    [2][]string{fiveHybridProbeDeck(), creatureDeck},
			fixtures: map[string]string{"Five Hybrid Probe": fiveHybridProbeScript, "Prism Ritual Probe": prismRitualProbeScript},
			reached:  fiveHybridCastReached,
		},
		{
			name:     "ulalek_copyspell_resolution_cost",
			carrier:  "Copy Probe",
			seats:    [2]string{"hck-copy-a", "hck-copy-b"},
			decks:    [2][]string{copyProbeDeck, creatureDeck},
			fixtures: map[string]string{"Copy Probe": copyProbeScript},
			reached:  copyspellResolutionCostReached,
		},
		{
			name:     "ulalek_validstack_copy_body",
			carrier:  "Sweep Probe",
			seats:    [2]string{"hck-sweep-a", "hck-sweep-b"},
			decks:    [2][]string{sweepProbeDeck, creatureDeck},
			fixtures: map[string]string{"Sweep Probe": sweepProbeScript, "Sweep Zap": sweepZapScript},
			reached:  validStackCopiesResolved,
		},
		{
			name:       "timeline_culler_warp_paylife",
			carrier:    "Timeline Culler",
			seats:      [2]string{"hck-culler-a", "hck-culler-b"},
			decks:      [2][]string{cullerDeck, dogBearsDeck},
			preferWarp: true,
			reached:    func(g *GorgeSide) bool { return cullerWarpCast(g, state.ZHand) },
		},
		{
			name:       "timeline_culler_graveyard_warp",
			carrier:    "Timeline Culler",
			seats:      [2]string{"hck-culler-c", "hck-culler-d"},
			decks:      [2][]string{cullerDeck, dogBearsDeck},
			preferWarp: true,
			reached:    func(g *GorgeSide) bool { return cullerWarpCast(g, state.ZGraveyard) },
		},
		{
			name:       "timeline_culler_graveyard_warp_restricted_mana",
			carrier:    "Timeline Culler",
			seats:      [2]string{"hck-culler-e", "hck-culler-f"},
			decks:      [2][]string{zigguratCullerDeck, dogBearsDeck},
			preferWarp: true,
			reached:    func(g *GorgeSide) bool { return cullerWarpCast(g, state.ZGraveyard) },
		},
		{
			name:     "cascading_cataracts_combo_mana",
			carrier:  "Tide Probe",
			seats:    [2]string{"hck-cataracts-a", "hck-cataracts-b"},
			decks:    [2][]string{cataractsDeck, creatureDeck},
			fixtures: map[string]string{"Tide Probe": tideProbeScript},
			reached:  tideProbeCast,
			// Refused by evidence round 3 (7f4a947dbb): Cards[].Pos differs in its
			// hosted-Commander focus games (refused/cascading-cataracts.json).
			refused: "Cascading Cataracts",
		},
		{
			name:    "static_orb_untap_adjust",
			carrier: "Static Orb",
			seats:   [2]string{"hck-orb-a", "hck-orb-b"},
			decks:   [2][]string{orbBearsDeck, staticOrbDeck},
			reached: staticOrbCapElection,
		},
	}...), gambitRiderCases()...) // hosted_cmdr_gambit_rider_test.go
}

// hybridProbeScript carries Ulalek's first pip ({C/W}, CR 702.105): a
// colourless-or-white hybrid in a printed cast cost. The caster announces the
// face (gorge pay.AnnouncePip offers the printed first face, {C}) before
// targets; the deck's Plains ({W}) and Wastes ({C}) let either face be paid,
// so the kernel must offer the same feasible faces as gorge and price the
// announced one.
const hybridProbeScript = "Name:Hybrid Probe\nManaCost:CW\nTypes:Creature Eldrazi\nPT:2/2\n" +
	"Oracle:A colourless-or-white hybrid pip.\n"

// copyProbeScript is Ulalek's SpellCast copy trigger on a {C}{C} Eldrazi
// body: "whenever you cast an Eldrazi spell, you may pay {C}{C}. If you do,
// copy that spell" (gorge effCopySpellAbility, Defined$ TriggeredSpellAbility).
// The AB$ CopySpellAbility's Cost$ C C is the trigger's own colourless
// resolution payment (kop.PayManaCPip on the PayMana F, resColourlessOK); the
// copy is only created once that {C}{C} is paid, so the case's reached gate
// proves the constant-colourless payment was made and the copy resolved.
const copyProbeScript = "Name:Copy Probe\nManaCost:C C\nTypes:Creature Eldrazi\nPT:2/2\n" +
	"T:Mode$ SpellCast | ValidCard$ Card.Eldrazi | ValidActivatingPlayer$ You | Execute$ TrigCopy | TriggerZones$ Battlefield | TriggerDescription$ Whenever you cast an Eldrazi spell, if you pay {C}{C}, copy that spell.\n" +
	"SVar:TrigCopy:AB$ CopySpellAbility | Cost$ C C | Defined$ TriggeredSpellAbility | MayChooseTarget$ True\n" +
	"Oracle:Whenever you cast an Eldrazi spell, you may pay {C}{C}. If you do, copy that spell.\n"

// hybridPipCastReached: a Hybrid Probe was cast (entered the battlefield), so
// the {C/W} pip was announced and paid — the case is vacuous otherwise.
func hybridPipCastReached(g *GorgeSide) bool {
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind != events.MoveZone || e.To != state.ZBattlefield {
			continue
		}
		if o := g.E.G.Obj(e.Obj); o != nil && !o.IsToken && o.Face() != nil && o.Face().Name == "Hybrid Probe" {
			return true
		}
	}
	return false
}

// cullerWarpCast: a Timeline Culler was put on the stack from zone from and
// its cast's CastInfo carried FlagWarped (the warp cost was paid).
func cullerWarpCast(g *GorgeSide, from state.Zone) bool {
	origin := map[state.ObjID]state.Zone{}
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind != events.PutOnStack && e.Kind != events.CastInfo {
			continue
		}
		if o := g.E.G.Obj(e.Obj); o == nil || o.Face() == nil || o.Face().Name != "Timeline Culler" {
			continue
		}
		switch {
		case e.Kind == events.PutOnStack:
			origin[e.Obj] = e.From
		case origin[e.Obj] == from && events.FlagsFrom(e.Counter)&state.FlagWarped != 0:
			return true
		}
	}
	return false
}

// copyspellResolutionCostReached: a Copy Probe token entered the battlefield.
// The token only exists if the battlefield Copy Probe's SpellCast trigger was
// paid its {C}{C} (gorge's trigger-cost window declined copy leaves nothing)
// and the copy of the triggered spell resolved, so this proves the constant
// colourless resolution payment (two {C} pips) was made.
func copyspellResolutionCostReached(g *GorgeSide) bool {
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind != events.MoveZone || e.To != state.ZBattlefield {
			continue
		}
		if o := g.E.G.Obj(e.Obj); o != nil && o.IsToken && o.Face() != nil && o.Face().Name == "Copy Probe" {
			return true
		}
	}
	return false
}

// sweepProbeScript carries Ulalek, Fused Atrocity's two copy SVars (their
// parameters reordered: no Forge line is committed verbatim)
// (gorge effCopySpellAbility's Defined$ ValidStack arm) on a {C}{C} Eldrazi
// body, plus a cast trigger of its own: casting a second probe while one is on
// the battlefield puts the cast probe spell and its own life trigger on the
// stack beside the battlefield probe's copy trigger, so the copy trigger has
// a spell and another triggered ability you control to sweep.
const sweepProbeScript = "Name:Sweep Probe\nManaCost:C C\nTypes:Creature Eldrazi\nPT:2/2\n" +
	"T:Mode$ SpellCast | ValidCard$ Card.Eldrazi | ValidActivatingPlayer$ You | Execute$ TrigCopySpell | TriggerZones$ Battlefield | TriggerDescription$ Whenever you cast an Eldrazi spell, you may pay {C}{C}. If you do, copy all spells you control, then copy all other activated and triggered abilities you control.\n" +
	"T:Mode$ SpellCast | ValidCard$ Card.Self | Execute$ TrigGain | TriggerDescription$ When you cast this spell, you gain 1 life.\n" +
	"SVar:TrigCopySpell:AB$ CopySpellAbility | Defined$ ValidStack Spell.YouCtrl | Cost$ C C | SubAbility$ TrigCopyAbilities | MayChooseTarget$ True\n" +
	"SVar:TrigCopyAbilities:DB$ CopySpellAbility | MayChooseTarget$ True | Defined$ ValidStack Ability.YouCtrl+otherAbility\n" +
	"SVar:TrigGain:DB$ GainLife | LifeAmount$ 1 | Defined$ You\n" +
	"Oracle:Whenever you cast an Eldrazi spell, you may pay {C}{C}. If you do, copy all spells you control, then copy all other activated and triggered abilities you control.\nWhen you cast this spell, you gain 1 life.\n"

// sweepZapScript is a {C} Eldrazi instant with a target and a targeted cast
// trigger of its own: casting it fires the battlefield probe's copy trigger
// beside the zap's ping trigger, so the spell sweep copies a targeted spell
// and the ability sweep a targeted trigger, each copy posing its new-target
// election (CR 707.10c). Two zaps cast in response give a sweep two matches.
const sweepZapScript = "Name:Sweep Zap\nManaCost:C\nTypes:Kindred Instant Eldrazi\n" +
	"A:SP$ DealDamage | NumDmg$ 1 | ValidTgts$ Any | SpellDescription$ Sweep Zap deals 1 damage to any target.\n" +
	"T:Mode$ SpellCast | ValidCard$ Card.Self | Execute$ TrigPing | TriggerDescription$ When you cast this spell, it deals 1 damage to any target.\n" +
	"SVar:TrigPing:DB$ DealDamage | NumDmg$ 1 | ValidTgts$ Any\n" +
	"Oracle:Sweep Zap deals 1 damage to any target.\nWhen you cast this spell, it deals 1 damage to any target.\n"

// validStackCopiesResolved: the sweeps made and elected both kinds of copy,
// one resolution's sweep copied two or more objects of one kind, and a copy
// resolved. A TargetsChosen on a copy is its new-target election closing
// (rules AskCopyTargets -> finishCopyTargets, CR 707.10c); a spell copy
// (Ability nil) is the spell sweep's, a copied ability the ability sweep's.
// Two StackCopy events of one kind with no Resolve between them are one
// sweep's matches, so the sweep resumed across an election. Any part missing
// leaves the elections or the resume across them unreached.
func validStackCopiesResolved(g *GorgeSide) bool {
	var spellElect, abElect, multi, resolved bool
	var runSpell, runAb int
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind == events.Resolve {
			runSpell, runAb = 0, 0
		}
		o := g.E.G.Obj(e.Obj)
		if o == nil {
			continue
		}
		switch e.Kind {
		case events.StackCopy:
			if o.Ability != nil {
				runAb++
			} else {
				runSpell++
			}
			multi = multi || runSpell >= 2 || runAb >= 2
		case events.TargetsChosen:
			if o.IsCopy && o.Ability != nil {
				abElect = true
			} else if o.IsCopy {
				spellElect = true
			}
		case events.Resolve:
			resolved = resolved || o.IsCopy
		}
	}
	return spellElect && abElect && multi && resolved
}

// tideProbeScript is a {U}{U} body for a seat whose only lands are Cascading
// Cataracts and Wastes: its sole blue source is Cataracts' "{5}, {T}: Add
// five mana in any combination of colors" (Combo Any x5), so every cast of
// the probe is paid by that second mana ability's allocation ask (gorge's
// first 64 odometer answers, the kernel's filtCombo).
const tideProbeScript = "Name:Tide Probe\nManaCost:U U\nTypes:Creature Elemental\nPT:2/2\n" +
	"Oracle:A body only Cascading Cataracts' five-any ability can pay for.\n"

// tideProbeCast: a Tide Probe entered the battlefield, which seat 0 can only
// pay for with Cascading Cataracts' {5},{T} five-mana combination ability.
func tideProbeCast(g *GorgeSide) bool {
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind == events.MoveZone && e.To == state.ZBattlefield {
			if o := g.E.G.Obj(e.Obj); o != nil && o.Face() != nil && o.Face().Name == "Tide Probe" {
				return true
			}
		}
	}
	return false
}

// packLeaderProbeScript is Tesak's Other-Dogs Unleash grant on a {R} body,
// and counterHoundProbeScript the granted Dog: a Dog that enters with a
// +1/+1 counter of its own (not an Unleash election — gorge reads the entry
// choice off the printed face, so a granted carrier asks nothing) and would
// therefore be refused as a blocker while the grantor is there. The case
// FAILS unless some seed has the hound defending under attack: gorge refuses
// it as a blocker (combat/block.go's derived HasKW read) and the kernel must
// agree, decision for decision.
const packLeaderProbeScript = "Name:Pack Leader Probe\nManaCost:R\nTypes:Creature Dog\nPT:1/1\n" +
	"S:Mode$ Continuous | Affected$ Dog.Other+YouCtrl | AddKeyword$ Unleash | Description$ Dogs in the pack can't block with counters.\n" +
	"Oracle:Other Dogs you control have unleash.\n"

const counterHoundProbeScript = "Name:Counter Hound Probe\nManaCost:2 R\nTypes:Creature Dog\nPT:2/2\n" +
	"T:Mode$ ChangesZone | Origin$ Any | Destination$ Battlefield | ValidCard$ Card.Self | Execute$ TrigCtr | TriggerDescription$ Enters with a +1/+1 counter.\n" +
	"SVar:TrigCtr:DB$ PutCounter | Defined$ Self | CounterType$ P1P1 | CounterNum$ 1\n" +
	"Oracle:This creature enters the battlefield with a +1/+1 counter on it.\n"

// grantedUnleashBlockGateReached: seat 1's grantor and its +1/+1-countered
// hound were both on the battlefield while seat 0 declared attackers — the
// block prompt that gorge answers by refusing the hound (layer-6 granted
// Unleash plus a live counter), and whose option list the kernel must match.
func grantedUnleashBlockGateReached(g *GorgeSide) bool {
	grantor, houndIn, countered := false, map[state.ObjID]bool{}, false
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		switch e.Kind {
		case events.MoveZone:
			if e.To != state.ZBattlefield {
				continue
			}
			o := g.E.G.Obj(e.Obj)
			if o == nil || o.Face() == nil {
				continue
			}
			switch o.Face().Name {
			case "Pack Leader Probe":
				if o.Controller == 1 {
					grantor = true
				}
			case "Counter Hound Probe":
				houndIn[e.Obj] = true
			}
		case events.CounterChange:
			if e.Counter == "P1P1" && e.Amount > 0 && houndIn[e.Obj] {
				countered = true
			}
		case events.DeclareAttackers:
			if grantor && countered {
				return true
			}
		}
	}
	return false
}

// staticOrbCapElection: a cap election answered "keep" (the cap folds one
// Choose "untap" / "keep" per kept permanent). The case's decks carry no
// may-choose-not-to-untap carrier, so a keep event here is Static Orb's cap.
func staticOrbCapElection(g *GorgeSide) bool {
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind == events.Choose && e.Counter == "untap" && e.Text == "keep" {
			return true
		}
	}
	return false
}

// flayerGrantedAnnihilatorSacrifices: a probe entered, a seat-1 permanent
// changed controller to seat 0 (the GainControl), after that a seat-1
// permanent was sacrificed (the granted Annihilator 2 attack trigger forcing
// the defender's sacrifices; seat 1 has no other way to lose its own
// permanents), and the stolen creature then went back to seat 1 (the
// LoseControl$ EOT expiry, the granted keywords expiring with it).
func flayerGrantedAnnihilatorSacrifices(g *GorgeSide) bool {
	probeIn := false
	var stolen state.ObjID
	sacrificed := false
	for i := range g.E.L.Events {
		e := &g.E.L.Events[i]
		if e.Kind == events.MoveZone && e.To == state.ZBattlefield {
			if o := g.E.G.Obj(e.Obj); o != nil && o.Face() != nil && o.Face().Name == "Flayer Probe" {
				probeIn = true
			}
		}
		if probeIn && stolen == 0 && e.Kind == events.ControlChange {
			if o := g.E.G.Obj(e.Obj); o != nil && o.Owner == 1 && e.Player == 0 {
				stolen = e.Obj
			}
			continue
		}
		if stolen != 0 && !sacrificed && events.IsSacrifice(*e) {
			if o := g.E.G.Obj(e.Obj); o != nil && o.Owner == 1 && e.Obj != stolen {
				sacrificed = true
			}
		}
		if sacrificed && e.Kind == events.ControlChange && e.Obj == stolen && e.Player == 1 {
			return true
		}
	}
	return false
}

// hostedCmdrKwCostsPolicy plays a land, casts/activates the carrier, targets an
// opponent creature with a pending prompt, and declares every attacker; the
// tail is the seed's own random stream.
func hostedCmdrKwCostsPolicy(m *Matchup, c hostedCmdrCase, seed uint64) Policy {
	rnd := RandomPolicy(seed)
	return PolicyFunc(func(p *PickCtx) Canon {
		if p.D.Kind == DTarget && p.G != nil {
			for _, a := range p.D.Options {
				o, ok := p.G.GorgeOption(a)
				if !ok || a.Kind() != ActTarget {
					continue
				}
				if ob := p.G.E.G.Obj(o.Obj); ob != nil && ob.Face() != nil && ob.Owner == 1 {
					return a
				}
			}
		}
		if p.D.Kind == DAttackers {
			if p.D.Player == 0 {
				for _, a := range p.D.Options {
					if a.Kind() == ActAttack {
						return a
					}
				}
			} else {
				// seat 1 never attacks: it just declares none (a non-attack
				// option), so seat 0 lives long enough to cast the carrier.
				for _, a := range p.D.Options {
					if a.Kind() != ActAttack {
						return a
					}
				}
			}
		}
		if p.D.Kind == DPriority && c.preferWarp {
			for _, a := range p.D.Options {
				if a.Kind() == ActCast && a.Mode()&0x0f == 8 && m.InstanceCard(int(a.Src())) == c.carrier {
					return a
				}
			}
		}
		if p.D.Kind == DPriority {
			for _, a := range p.D.Options {
				if (a.Kind() == ActCast || a.Kind() == ActActivate) && m.InstanceCard(int(a.Src())) == c.carrier {
					return a
				}
			}
			for _, a := range p.D.Options {
				if a.Kind() == ActPlayLand {
					return a
				}
			}
			for _, a := range p.D.Options {
				if a.Kind() == ActCast || a.Kind() == ActActivate {
					return a
				}
			}
		}
		return rnd.Pick(p)
	})
}

// TestHostedCmdrKeywordsCostsLockstep plays each lowered shape's scripted game
// in both engines, gorge leading, and asserts:
//
//  1. kgen accepts the card: printedDelveSetIn runs kgen over the decks and
//     fails if a card is refused, so a case is RED while its shape is refused.
//  2. the kernel agrees with gorge on every decision (Lockstep diverges on a
//     projection, prompt or option list that differs).
//  3. a case with a reached predicate fails unless some seed reaches the
//     mechanism, so a game that never cast the carrier cannot pass it.
func TestHostedCmdrKeywordsCostsLockstep(t *testing.T) {
	for _, c := range hostedCmdrCases() {
		t.Run(c.name, func(t *testing.T) {
			dir := corpusDirOrSkip(t)
			if len(c.fixtures) > 0 {
				dir = filters11Corpus(t, c.fixtures, "Swamp", "Forest", "Grizzly Bears", "Mountain",
					"Plains", "Wastes", "Cascading Cataracts", "Island")
			}
			reg, err := cards.SharedCorpus(dir)
			if err != nil {
				t.Fatal(err)
			}
			entries := func(names []string) []cardset.Entry {
				es := make([]cardset.Entry, len(names))
				for i, n := range names {
					es[i] = cardset.Entry{Name: n, Count: 1}
				}
				return es
			}
			var decks [2][]*cards.Card
			for s, names := range c.decks {
				for _, n := range names {
					card, ok := reg.Lookup(n)
					if !ok {
						t.Fatalf("%s not in the corpus", n)
					}
					decks[s] = append(decks[s], card)
				}
				if len(decks[s]) != 40 {
					t.Fatalf("seat %d deck has %d cards, want 40", s, len(decks[s]))
				}
			}
			// printedDelveSet runs kgen over the decks: a refused card fails here.
			set := printedDelveSetIn(t, dir, c.decks)
			tbl, _, _, err := set.Matchup(entries(c.decks[0]), entries(c.decks[1]))
			if c.refused != "" {
				if err == nil || !strings.Contains(err.Error(), c.refused) || !strings.Contains(err.Error(), "refused") {
					t.Fatalf("%s: want the matchup to refuse %s, got %v (refusal cleared: drop the case's refused field)", c.name, c.refused, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cfg := Config{GorgeAutopaySurface: c.surface}
			seen := false
			played := 0
			for seed := uint64(1); seed <= 60 && !(seen && played >= 3); seed++ {
				m, err := NewMatchup(reg, c.seats, decks, 1)
				if err != nil {
					t.Fatal(err)
				}
				k, err := SetSide(set, tbl, cfg)(m, seed)
				if err != nil {
					t.Fatal(err)
				}
				rc := RunConfig{Config: cfg, MaxDecisions: 6000, MaxTurns: 40}
				rc.Finish = func(g *GorgeSide) {
					if !seen && c.reached != nil && c.reached(g) {
						seen = true
					}
				}
				res := Lockstep(m, seed, k, hostedCmdrKwCostsPolicy(m, c, seed), rc)
				if res.Div != nil {
					d := res.Div
					CloseSide(k)
					t.Fatalf("seed %d: divergence at %d: %s %s %v\ngorge %v\ndirac %v", seed, d.At, d.What, d.Field, d.Diff, d.RefOptions, d.KerOptions)
				}
				if res.Decisions > 100 {
					played++
				}
				CloseSide(k)
			}
			if played < 3 {
				t.Fatalf("only %d seeds played a real game for %s", played, c.name)
			}
			if c.reached != nil && !seen {
				t.Fatalf("%s: the mechanism was not reached on any seed played, so the lockstep is vacuous", c.name)
			}
		})
	}
	t.Run("windgrace_commander_keyword", hostedCmdrWindgrace)
	t.Run("necrodominance_paylife_x_trigger", hostedCmdrNecrodominance)
}

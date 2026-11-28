package oracle

import (
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/engine/decision"
)

// The multi-pick declarations the kernel poses pick by pick and gorge answers
// with one intent (dirac searchapi.go pickKeepsOpen): OrdinalCheck over fixed
// games that reach each kind, so a kept-open arm that is missing or closes
// at the wrong pick fails here. Each case first proves its declaration was
// reached: one gorge decision pending at two or more kernel picks of the
// named kernel kind.

// multiPickKey names a multi-pick declaration: gorge's decision kind and the
// kernel decision's kind and sub-kind.
type multiPickKey struct {
	gorge decision.Kind
	kind  dirac.DecisionKind
	sub   dirac.ChoiceKind
}

func (k multiPickKey) String() string {
	return fmt.Sprintf("%s/%d/%d", k.gorge, k.kind, k.sub)
}

// multiPickSeen wraps check, counting in seen each gorge decision (one
// Ordinal) the kernel posed as two or more picks, by its key.
func multiPickSeen(seen map[multiPickKey]int, check func(*GorgeSide, Side) *Divergence) func(*GorgeSide, Side) *Divergence {
	last, counted := ^uint64(0), false
	return func(ref *GorgeSide, k Side) *Divergence {
		if gd, rs := ref.Pending(), sideReal(k); gd != nil && rs != nil {
			if gd.Ordinal != last {
				last, counted = gd.Ordinal, false
			} else if !counted {
				seen[multiPickKey{gd.Kind, rs.d.Kind, rs.d.Sub}]++
				counted = true
			}
		}
		return check(ref, k)
	}
}

// sideReal is the kernel side as the real kernel (nil for another side).
func sideReal(k Side) *realSide {
	rs, _ := k.(*realSide)
	return rs
}

// ordinalArmCase is one recorded game and the multi-pick it must reach.
type ordinalArmCase struct {
	arm   string
	repro string
	own   bool // replayed on a raw table of its own decks (oneOffReproRun), not its pool's
	want  multiPickKey
	upTo  int // when set, the decisions compared (the game reaches a declaration not yet counted once after them)
}

var ordinalArmCases = []ordinalArmCase{
	{"modes", "bestowed_aura_subtypes", false, multiPickKey{decision.KModes, dirac.DkModes, 0}, 0},
	{"rearrange", "tapsdefer_subsume_run_offer", false, multiPickKey{decision.KArrange, dirac.DkChoose, dirac.ChArrange}, 0},
	{"search", "attacks_battle_is_not_planeswalker", false, multiPickKey{decision.KChoose, dirac.DkChoose, 81}, 0},
	{"each-player sacrifice", "paybeforeetb_effect_entry", false, multiPickKey{decision.KChoose, dirac.DkChoose, 7}, 0},
	{"pile split", skarrgRagePitsRepro, true, multiPickKey{decision.KChoose, dirac.DkChoose, 70}, 0},
	{"dig rest arrange", "advance_scout_flagbearer_changeling", false, multiPickKey{decision.KArrange, dirac.DkChoose, dirac.ChArrange}, 0},
	{"crew", "anycol_grant_census", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChCostTap}, 0},
	{"crew", "facedown_permanent_gains_all_creature_types", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChCostTap}, 0},
	{"charm target", "filter_free_prune_beside_tapx_gap", false, multiPickKey{decision.KTarget, dirac.DkTarget, 0}, 0},
	{"optional sacrifice", "salt_road_quartermasters_plain_anycolour_owed_colour", false, multiPickKey{decision.KChoose, dirac.DkChoose, 7}, 0},
	{"optional discard", "trigger_pay_x_damage_mana_source", false, multiPickKey{decision.KModes, dirac.DkChoose, 6}, 0},
	{"dig", "musttarget_divided_slot", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenDig}, 0},
	{"dig", "damage_prevention_order_alchemist_festivities", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenDig}, 0},
	{"proliferate", "life_fee_restr_gap_filter_cast", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenProlif}, 0},
	{"proliferate", "attached_creature_unattaches", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenProlif}, 0},
	{"support", "bedlam_reveler_reducecost_x", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenBolster}, 0},
	{"library placement", "mana_reflected_land_types", false, multiPickKey{decision.KArrange, dirac.DkChoose, dirac.ChArrange}, 0},
	// a convoke announcement (bsConvoke, not yet counted once) follows at decision 966
	{"untap pick", "stale_convoke_pick_hides_equip", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenUntapPick}, 900},
	{"alternative zones", "twin_cut_dual_type_funder", false, multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenKczZone}, 0},
}

// TestOrdinalMultiPickArms replays each case's recording under OrdinalCheck.
func TestOrdinalMultiPickArms(t *testing.T) {
	t.Parallel()
	for _, c := range ordinalArmCases {
		t.Run(c.arm+"/"+c.repro, func(t *testing.T) {
			r, err := ReadRepro(filepath.Join("testdata", "repro", c.repro+".repro.json"))
			if err != nil {
				t.Fatal(err)
			}
			var set cardset.Set
			if c.own {
				set = cardset.Raw(printedDelveSet(t, r.Cards))
			} else {
				set = globSet(t, r.Pool, r)
			}
			seen := map[multiPickKey]int{}
			var n int
			rc := r.RunConfig()
			check := multiPickSeen(seen, OrdinalCheck(&n))
			rc.Check = check
			if c.upTo > 0 {
				rc.Check = func(ref *GorgeSide, k Side) *Divergence {
					if n >= c.upTo {
						return nil // past the horizon: neither compared nor counted
					}
					return check(ref, k)
				}
			}
			res := replayWithConfig(t, set, r, rc)
			if seen[c.want] == 0 {
				t.Errorf("precondition: no %v multi-pick in %d decisions compared; reached %v", c.want, n, multiPickKeys(seen))
			}
			if d := res.Div; d != nil {
				t.Fatalf("divergence %s/%s at %d after %d decisions compared: %s", d.What, d.Field, d.At, n, d.Detail)
			}
			t.Logf("counters agree at all %d decisions; multi-picks %v", n, multiPickKeys(seen))
		})
	}
}

// multiPickKeys lists seen's keys with their counts, sorted.
func multiPickKeys(seen map[multiPickKey]int) []string {
	out := make([]string, 0, len(seen))
	for k, v := range seen {
		out = append(out, fmt.Sprintf("%v x%d", k, v))
	}
	sort.Strings(out)
	return out
}

// ordinalSeedCase is a pool's matchup played over seeds 1..seeds, and the
// multi-pick some game of it must reach.
type ordinalSeedCase struct {
	arm   string
	pool  string
	decks [2][]cardset.Entry
	seeds uint64
	pol   func(uint64) Policy
	want  multiPickKey
}

// TestOrdinalMultiPickSeeds is TestOrdinalMultiPickArms over seeded games,
// for the declarations no recording reaches: a free-cast offer (Infinite
// Diversity's AllowRepeats$ card included), a sacrifice of N (Pox Plague
// style), the ripple tail's arrangement, a library window's up-to pick.
func TestOrdinalMultiPickSeeds(t *testing.T) {
	t.Parallel()
	random := func(seed uint64) Policy { return RandomPolicy(seed) }
	cases := []ordinalSeedCase{
		{"free cast", "infdiv", kinfdivMatchups[0], 24, pkPolicy, multiPickKey{decision.KModes, dirac.DkChoose, dirac.ChGenCastFree}},
		{"sacrifice", "triggeredobjectrefs", triggeredObjectRefDecks, 12,
			func(seed uint64) Policy { return triggeredObjectRefPolicy(seed, map[string]int{}) }, multiPickKey{decision.KChoose, dirac.DkChoose, 7}},
		{"ripple", "staticzones", kstaticzonesRipple, 12, random, multiPickKey{decision.KArrange, dirac.DkChoose, dirac.ChArrange}},
		{"library window", "czallpos", kczallposDecks, 12, kczallposPolicy(&kczallposTally{}), multiPickKey{decision.KChoose, dirac.DkChoose, dirac.ChGenChooseCard}},
	}
	for _, c := range cases {
		t.Run(c.arm, func(t *testing.T) {
			reg, set, gd := lockstepPool(t, c.pool, c.decks)
			tbl, _, _, err := set.Matchup(c.decks[0], c.decks[1])
			if err != nil {
				t.Fatal(err)
			}
			seen := map[multiPickKey]int{}
			total := 0
			for seed := uint64(1); seed <= c.seeds; seed++ {
				cfg := Config{GorgeAutopaySurface: seed%2 == 0}
				m, err := NewMatchup(reg, [2]string{c.pool + "-a", c.pool + "-b"}, gd, 1)
				if err != nil {
					t.Fatal(err)
				}
				k, err := SetSide(set, tbl, cfg)(m, seed)
				if err != nil {
					t.Fatal(err)
				}
				var n int
				res := Lockstep(m, seed, k, c.pol(seed), RunConfig{Config: cfg, MaxDecisions: 6000, MaxTurns: 40, Check: multiPickSeen(seen, OrdinalCheck(&n))})
				CloseSide(k)
				total += n
				if d := res.Div; d != nil && d.What == "ordinal" {
					t.Fatalf("seed %d: divergence %s/%s at %d after %d decisions compared: %s", seed, d.What, d.Field, d.At, n, d.Detail)
				}
			}
			if seen[c.want] == 0 {
				t.Errorf("precondition: no %v multi-pick in %d decisions compared over %d seeds; reached %v", c.want, total, c.seeds, multiPickKeys(seen))
			}
			t.Logf("counters agree at all %d decisions; multi-picks %v", total, multiPickKeys(seen))
		})
	}
}

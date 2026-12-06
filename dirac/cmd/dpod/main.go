// Command dpod plays 4-seat Commander pods of the five official Foundations
// Commander (FDC) precons in dirac, with no other engine in the loop, for the
// cross-engine bench (scripts/xengine-bench.sh, PAIRS=fdc-sub).
//
// dirac does not lower every FDC card, so each card the kernel refuses is
// replaced, copy for copy, by the deck's most common basic land (the edh
// pool's rule for kernel-refused copies). -write DIR writes the substituted
// decks as deck files and substitutions.tsv, so gorge plays the same pods
// (cmd/enginebench -pair fdc -pod-dir DIR). Game g leaves out deck (g/4)%5 and
// rotates the other four seats by g%4, as enginebench's fdc row does; every
// seat plays the -policy player under dirac.LockstepConfig's auto-pay
// surface, with no mulligan round: random (the default) is
// dirac.RandomPolicy, hbot is dirac/search/hbot, the native port of gorge's
// auto-pay heuristic bot, over facts read from gorge's compiled cards
// (oracle.HBotFactsSet), one bot per pod table, built before timed play.
//
//	dpod -cards .cards -decks testkit/testutil/decks -secs 20 [-policy hbot] -summary out.json
//
// The summary is one JSON object with dplay's keys (games, turns, decisions,
// cpu_s, stalls, errors), so the bench summarizer records it as a dplay run.
// A run is bounded by process CPU seconds; no game reads a clock.
//
//	dpod -census DIR -census-out OUT [-cards .cards] [-census-chunk 50]
//
// -census plays no game: for every Commander deck file in DIR it writes
// OUT/decks.tsv (does dirac seat four copies of the deck, exactly and with up
// to 3 substituted copies) and OUT/blockers.tsv (every card in the way, with
// its status and refusal class); see census.go.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/kgen"
	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/dirac/oracle"
	"github.com/adams-shaun/gorge/dirac/search/hbot"
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/deck"
)

// fdcDecks are cmd/enginebench's fdcDecks, in the same order.
var fdcDecks = [...]string{
	"foundations-calling-all-angels",
	"foundations-keen-engineering",
	"foundations-reign-of-dragons",
	"foundations-tramplesaurus-rex",
	"foundations-wretched-ranks",
}

const (
	podSeats  = 4
	maxTurns  = 300
	maxIntent = 200000
	// randomSalt is dplay's: a game's random stream from its seed.
	randomSalt = 0x72616e64

	policyRandom = "random"
	policyHBot   = "hbot"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

type summary struct {
	Policy     string         `json:"policy,omitempty"`
	TraceHash  string         `json:"trace_hash,omitempty"`
	Games      int            `json:"games"`
	Turns      int64          `json:"turns"`
	Decisions  int64          `json:"decisions"`
	CPUSeconds float64        `json:"cpu_s"`
	Stalls     int            `json:"stalls"`
	StallKinds map[string]int `json:"stall_kinds,omitempty"`
	Errors     int            `json:"errors"`
	Wins       [podSeats]int  `json:"wins"`
	Substitute map[string]int `json:"substituted,omitempty"` // card -> copies replaced, over the five decks
	Detail     any            `json:"detail,omitempty"`
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dpod", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cardsDir := fs.String("cards", ".cards", "corpus directory (or GORGE_CARDS env)")
	deckDir := fs.String("decks", "testkit/testutil/decks", "directory holding the deck files")
	seats := fs.Int("seats", podSeats, "seat count: 2 (two-seat pair) or 4 (four-seat Commander pod)")
	secs := fs.Float64("secs", 20, "process CPU seconds of timed play (0: write and exit)")
	games := fs.Int("games", -1, "exact number of games to play (0: load corpus/decks and exit for RSS floor)")
	seed := fs.Uint64("seed", 1, "base seed; game g uses seed+g")
	seedListPath := fs.String("seed-list", "", "file with one uint64 seed per line")
	startPath := fs.String("start", "", "scripted start file (canonical start lines, or JSON/JSONL: libraries, opening hands, first_player)")
	factsPath := fs.String("facts", "", "canon-heuristic: card facts TSV file (deck, index, mana_value, types)")
	tracePath := fs.String("trace", "", "canon policy: write the canonical trace (header, D, S, B, E and X records) here")
	traceVerbose := fs.Bool("trace-verbose", false, "canon policy: also write each decision's sorted options (O), sync-point projection bytes (P) and bot view bytes (U)")
	digestPath := fs.String("digest", "", "write one per-game digest line here (seed, turns, lands, casts, attackers, life, winner)")
	write := fs.String("write", "", "write the substituted deck files and substitutions.tsv here")
	sumPath := fs.String("summary", "", "summary file (default: stdout)")
	censusDir := fs.String("census", "", "census every Commander deck file in this directory instead of playing")
	censusOut := fs.String("census-out", "", "directory -census writes decks.tsv and blockers.tsv to")
	censusChunk := fs.Int("census-chunk", 50, "decks per -census table build")
	policy := fs.String("policy", policyRandom, "every seat's player: random, hbot, fixed, canon-fixed, canon-random, or canon-heuristic")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *seats != 2 && *seats != podSeats {
		fmt.Fprintf(stderr, "dpod: -seats %d: want 2 or 4\n", *seats)
		return 2
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	if !setFlags["cards"] {
		if env := os.Getenv("GORGE_CARDS"); env != "" {
			*cardsDir = env
		}
	}
	// Shared cross-engine runner contract: invoking dpod with
	// --decks DIR --games G --seed-list FILE --digest FILE (without -policy)
	// selects the deterministic fixed policy.
	if !setFlags["policy"] && (*games >= 0 || *seedListPath != "" || *digestPath != "" || *startPath != "") {
		*policy = policyFixed
	}
	if *policy != policyRandom && *policy != policyHBot && *policy != policyFixed && !isCanonPolicy(*policy) {
		fmt.Fprintf(stderr, "dpod: -policy %q: want random, hbot, fixed, canon-fixed, canon-random or canon-heuristic\n", *policy)
		return 2
	}
	if *policy == policyCanonHeuristic && *factsPath == "" {
		fmt.Fprintln(stderr, "dpod: -policy canon-heuristic needs -facts FILE")
		return 2
	}
	if *censusDir != "" {
		if err := runCensus(*cardsDir, *censusDir, *censusOut, *censusChunk, stdout); err != nil {
			fmt.Fprintln(stderr, "dpod:", err)
			return 1
		}
		return 0
	}
	opts := playOpts{
		cardsDir:     *cardsDir,
		deckDir:      *deckDir,
		seats:        *seats,
		secs:         *secs,
		games:        *games,
		seed:         *seed,
		seedListPath: *seedListPath,
		startPath:    *startPath,
		factsPath:    *factsPath,
		tracePath:    *tracePath,
		traceVerbose: *traceVerbose,
		digestPath:   *digestPath,
		policy:       *policy,
		write:        *write,
		sumPath:      *sumPath,
	}
	if err := playWithOpts(opts, stdout); err != nil {
		fmt.Fprintln(stderr, "dpod:", err)
		return 1
	}
	return 0
}

// pod is the N substituted decks and the kernel tables of their pods/pairs.
// When seats == 2 there is 1 matchup table over 2 non-Commander decks; when
// seats == 4 and N == 4 there is 1 pod; when seats == 4 and N >= 5 there are
// N pods indexed by the left-out deck.
type pod struct {
	seats int
	names []string
	files []deck.File
	tbls  []*kop.Table     // by pod index
	ids   [][][]kop.CardID // [pod][deck]
	cmd   [][]int16        // [pod][deck]: the commander's index in ids (-1 for 2-seat)
	subst map[string]int
	rows  []string    // substitutions.tsv lines
	set   cardset.Set // the set the tables were built from
}

func readDeck(dir, name string) (deck.File, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		return deck.File{}, err
	}
	f, err := deck.Parse(raw)
	if err != nil {
		return deck.File{}, fmt.Errorf("%s: %w", name, err)
	}
	if len(f.CommanderNames()) != 1 {
		return deck.File{}, fmt.Errorf("%s: want one commander, have %v", name, f.CommanderNames())
	}
	return f, nil
}

// loadPodDecks reads the five canonical FDC decks in fdcDecks order if all
// five JSON files exist in deckDir; otherwise it loads all sorted *.json (or
// *.txt) Commander deck files from deckDir (requiring at least 4).
func loadPodDecks(deckDir string) ([]string, []deck.File, error) {
	allCanonical := true
	for _, name := range fdcDecks {
		if _, err := os.Stat(filepath.Join(deckDir, name+".json")); err != nil {
			allCanonical = false
			break
		}
	}
	if allCanonical {
		names := make([]string, len(fdcDecks))
		files := make([]deck.File, len(fdcDecks))
		for i, name := range fdcDecks {
			f, err := readDeck(deckDir, name)
			if err != nil {
				return nil, nil, err
			}
			names[i] = name
			files[i] = f
		}
		return names, files, nil
	}
	var names []string
	var files []deck.File
	jsonPaths, err := filepath.Glob(filepath.Join(deckDir, "*.json"))
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(jsonPaths)
	for _, path := range jsonPaths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		f, err := deck.Parse(raw)
		if err != nil || len(f.CommanderNames()) != 1 {
			continue
		}
		names = append(names, deck.Stem(path))
		files = append(files, f)
	}
	if len(files) == 0 {
		txtPaths, err := filepath.Glob(filepath.Join(deckDir, "*.txt"))
		if err != nil {
			return nil, nil, err
		}
		sort.Strings(txtPaths)
		for _, path := range txtPaths {
			f, err := parseTextCommanderDeck(path)
			if err != nil {
				return nil, nil, err
			}
			if len(f.CommanderNames()) != 1 {
				continue
			}
			names = append(names, deck.Stem(path))
			files = append(files, f)
		}
	}
	if len(files) < podSeats {
		return nil, nil, fmt.Errorf("%s: found %d commander decks, need at least %d", deckDir, len(files), podSeats)
	}
	return names, files, nil
}

func isBasic(n string) bool {
	switch n {
	case "Plains", "Island", "Swamp", "Mountain", "Forest", "Wastes":
		return true
	}
	return false
}

// basicOf is the replacement for the deck's refused cards (deck.SubstituteBasic).
func basicOf(f deck.File, reg *cards.Registry) string { return deck.SubstituteBasic(f, reg) }

// loadTwoSeatDecks reads two non-Commander deck files (.dck, .json, or .txt)
// in sorted filename order from deckDir.
func loadTwoSeatDecks(deckDir string) ([]string, []deck.File, error) {
	for _, pat := range []string{"*.dck", "*.json", "*.txt"} {
		paths, err := filepath.Glob(filepath.Join(deckDir, pat))
		if err != nil {
			return nil, nil, err
		}
		sort.Strings(paths)
		if len(paths) < 2 {
			continue
		}
		names := make([]string, 2)
		files := make([]deck.File, 2)
		for i := 0; i < 2; i++ {
			f, err := parseTwoSeatDeck(paths[i])
			if err != nil {
				return nil, nil, err
			}
			names[i] = deck.Stem(paths[i])
			files[i] = f
		}
		return names, files, nil
	}
	return nil, nil, fmt.Errorf("%s: need at least 2 deck files (.dck, .json, or .txt)", deckDir)
}

// buildPod builds the 4-seat Commander pod tables.
func buildPod(reg *cards.Registry, deckDir string) (*pod, error) {
	return buildPodForSeats(reg, deckDir, podSeats)
}

// buildPodForSeats substitutes until every table builds: for seats == 2, one
// 2-deck matchup table (no commander, TwoSeatOnly allowed); for seats == 4,
// every 4-deck Commander pod table.
func buildPodForSeats(reg *cards.Registry, deckDir string, seats int) (*pod, error) {
	var names []string
	var orig []deck.File
	var err error
	if seats == 2 {
		names, orig, err = loadTwoSeatDecks(deckDir)
	} else {
		names, orig, err = loadPodDecks(deckDir)
	}
	if err != nil {
		return nil, err
	}
	nDecks := len(orig)
	numPods := nDecks
	if seats == 2 || nDecks == podSeats {
		numPods = 1
	}
	p := &pod{
		seats: seats,
		names: names,
		files: make([]deck.File, nDecks),
		tbls:  make([]*kop.Table, numPods),
		ids:   make([][][]kop.CardID, numPods),
		cmd:   make([][]int16, numPods),
		subst: map[string]int{},
	}
	for k := 0; k < numPods; k++ {
		p.ids[k] = make([][]kop.CardID, nDecks)
		p.cmd[k] = make([]int16, nDecks)
		for i := range p.cmd[k] {
			p.cmd[k][i] = -1
		}
	}
	var pool []*cards.Card
	seen := map[string]bool{}
	commanders := map[string]bool{}
	for i, f := range orig {
		if seats == podSeats {
			commanders[cards.NormalizeName(f.CommanderNames()[0])] = true
		}
		for _, e := range f.Cards {
			if seen[e.Name] {
				continue
			}
			seen[e.Name] = true
			c, ok := reg.Lookup(e.Name)
			if !ok {
				return nil, fmt.Errorf("%s: %q is not in the corpus", names[i], e.Name)
			}
			pool = append(pool, c)
		}
	}
	pd, err := kgen.TableFromCards(reg, pool, "fdc-pod")
	if err != nil {
		return nil, err
	}
	// why[card]: the reason it is replaced. "not lowered" cards first; an
	// unverified card (no evidence yet) lowers and stays.
	why := map[string]string{}
	for i, st := range pd.Status {
		if i < len(pd.Names) && st != cardset.StatusSupported && st != cardset.StatusUnverified {
			why[pd.Names[i]] = strings.ReplaceAll(pd.Reason[i], "\t", " ")
		}
	}
	set := cardset.AllowUnverified(cardset.NewDataSet(pd))
	p.set = set
	for round := 0; ; round++ {
		if round > 64 {
			return nil, fmt.Errorf("substitution did not converge")
		}
		for i := range p.files {
			p.files[i] = orig[i]
			basic := basicOf(orig[i], reg)
			var out []deck.Entry
			for _, e := range orig[i].Cards {
				if _, bad := why[e.Name]; bad {
					out = append(out, deck.Entry{Name: basic, Count: e.Count})
				} else {
					out = append(out, e)
				}
			}
			p.files[i].Cards = out
		}
		grew := false
		for podIdx := 0; podIdx < numPods; podIdx++ {
			var decks [][]cardset.Entry
			var which []int
			for i, f := range p.files {
				if seats == podSeats && nDecks > podSeats && i == podIdx {
					continue
				}
				if len(which) >= seats {
					break
				}
				which = append(which, i)
				var es []cardset.Entry
				for _, e := range f.Cards {
					es = append(es, cardset.Entry{Name: e.Name, Count: e.Count})
				}
				decks = append(decks, es)
			}
			tbl, ids, err := set.MatchupN(decks)
			var re *cardset.RefusedError
			var ir *cardset.InteractionRefusal
			podLabel := names[podIdx]
			switch {
			case errors.As(err, &re):
				if commanders[cards.NormalizeName(re.Card)] || isBasic(re.Card) {
					return nil, fmt.Errorf("pod %s: %q refused: %v", podLabel, re.Card, err)
				}
				why[re.Card] = err.Error()
				grew = true
				continue
			case errors.As(err, &ir):
				n := 0
				for _, c := range ir.Cards {
					if !commanders[cards.NormalizeName(c)] && !isBasic(c) {
						why[c] = "interaction " + ir.Reason + ": " + strings.Join(ir.Cards, ", ")
						n++
					}
				}
				if n == 0 {
					return nil, fmt.Errorf("pod %s: %v", podLabel, err)
				}
				grew = true
				continue
			case err != nil:
				return nil, fmt.Errorf("pod %s: %v", podLabel, err)
			}
			if seats == podSeats && dirac.TwoSeatOnly(tbl) {
				// A lowered card that reads a two-player identity cannot sit in a
				// 4-seat pod: replace it like a refused card.
				causes := dirac.TwoSeatCauses(tbl)
				n := 0
				for id, cs := range causes {
					name := tbl.Cards[id].Name
					if len(cs) == 0 || commanders[cards.NormalizeName(name)] || isBasic(name) {
						continue
					}
					why[name] = "two-seat only: " + strings.Join(cs, ", ")
					n++
				}
				if n == 0 {
					return nil, fmt.Errorf("pod %s: the table is two-seat only: %v", podLabel, causes)
				}
				grew = true
				continue
			}
			p.tbls[podIdx] = tbl
			for k, i := range which {
				p.ids[podIdx][i] = ids[k]
				p.cmd[podIdx][i] = -1
				if seats == podSeats {
					want := cards.NormalizeName(p.files[i].CommanderNames()[0])
					for j, id := range ids[k] {
						if cards.NormalizeName(tbl.Cards[id].Name) == want {
							p.cmd[podIdx][i] = int16(j)
							break
						}
					}
					if p.cmd[podIdx][i] < 0 {
						return nil, fmt.Errorf("%s: commander %q not found in its kernel deck", names[i], want)
					}
				}
			}
		}
		if !grew {
			break
		}
	}
	for i, f := range orig {
		basic := basicOf(f, reg)
		for _, e := range f.Cards {
			if w, bad := why[e.Name]; bad {
				p.subst[e.Name] += e.Count
				p.rows = append(p.rows, fmt.Sprintf("%s\t%s\t%d\t%s\t%s", names[i], e.Name, e.Count, basic, w))
			}
		}
	}
	return p, nil
}

func (p *pod) writeTo(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i, f := range p.files {
		b, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, p.names[i]+".json"), append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	rows := append([]string{"deck\tcard\tcopies\treplacement\twhy"}, p.rows...)
	sort.Strings(rows[1:])
	return os.WriteFile(filepath.Join(dir, "substitutions.tsv"), []byte(strings.Join(rows, "\n")+"\n"), 0o644)
}

// seatingFor returns game g's decks in seat order and its pod table index
// for nDecks (>= 4).
func seatingFor(nDecks, g int) ([podSeats]int, int) {
	rot := g % podSeats
	var order []int
	podIdx := 0
	if nDecks == podSeats {
		order = []int{0, 1, 2, 3}
	} else {
		podIdx = (g / podSeats) % nDecks
		for i := 0; i < nDecks && len(order) < podSeats; i++ {
			if i != podIdx {
				order = append(order, i)
			}
		}
	}
	var out [podSeats]int
	for s := range out {
		out[s] = order[(s+rot)%podSeats]
	}
	return out, podIdx
}

// seating is game g's decks in seat order: (g/4)%5 left out, the rest rotated by g%4.
func seating(g int) [podSeats]int {
	out, _ := seatingFor(len(fdcDecks), g)
	return out
}

func cpuNow() float64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6
}

type game struct {
	s     dirac.State
	d     dirac.Decision
	proj  dirac.Projection
	cfg   dirac.Config
	hb    []*hbot.Bot // by pod index; nil: random or fixed
	fixed bool
	fp    fixedPolicy
}

// useHBot seats hbot on every seat of every pod: one bot per pod table over
// that table's facts. The bot is pure (it refills its board from the state at
// every pick), so one serves all four seats.
func (gm *game) useHBot(reg *cards.Registry, p *pod) {
	gm.hb = make([]*hbot.Bot, len(p.tbls))
	for skip, tbl := range p.tbls {
		gm.hb[skip] = hbot.New(oracle.HBotFactsSet(reg, tbl, nil, p.set))
	}
}

// playOne plays game g with seed+g and adds it to sum.
func (gm *game) playOne(p *pod, seed uint64, g int, sum *summary) {
	gm.playOneWith(p, seed+uint64(g), g, nil, nil, sum)
}

// seatingForSeats returns game g's deck indices (first ns entries) and pod
// table index for ns seats (2 or 4).
func seatingForSeats(ns, nDecks, g int) ([podSeats]int, int) {
	if ns == 2 {
		if g%2 == 1 {
			return [podSeats]int{1, 0}, 0
		}
		return [podSeats]int{0, 1}, 0
	}
	return seatingFor(nDecks, g)
}

// playOneWith plays game g with explicit logicalSeed, optional scripted start
// and optional first player, adding to sum and returning its per-game digest.
func (gm *game) playOneWith(p *pod, logicalSeed uint64, g int, st *dirac.Start, firstPlayer *int, sum *summary) digestRow {
	ns := p.seats
	if ns == 0 {
		ns = podSeats
	}
	var lands, casts, attackers int
	errored := false
	stall := ""
	var n int64
	func() {
		defer func() {
			if e := recover(); e != nil {
				sum.Errors++
				errored = true
			}
		}()
		seats, podIdx := seatingForSeats(ns, len(p.files), g)
		var decks [dirac.MaxSeats][]kop.CardID
		cfg := gm.cfg
		for i := range cfg.Commanders {
			cfg.Commanders[i] = [2]int16{-1, -1}
		}
		for s := 0; s < ns; s++ {
			i := seats[s]
			decks[s] = p.ids[podIdx][i]
			if cfg.Commander && p.cmd[podIdx][i] >= 0 {
				cfg.Commanders[s][0] = p.cmd[podIdx][i]
			}
		}
		gseed := logicalSeed
		if firstPlayer != nil {
			gseed = seedForStarter(gseed, ns, *firstPlayer)
		}
		gm.s.InitNStart(p.tbls[podIdx], decks, uint8(ns), gseed, cfg, st)
		if gm.fixed {
			gm.fp.reset(&gm.s, &gm.proj)
		}
		rnd := dirac.NewRandomPolicy(gseed ^ randomSalt)
		var bt *hbot.Bot
		if podIdx < len(gm.hb) {
			bt = gm.hb[podIdx]
		}
		for {
			gm.s.StepInto(&gm.d)
			if gm.d.Kind == dirac.DkNone {
				break
			}
			if n >= maxIntent {
				stall = "intents"
				break
			}
			if gm.s.Turn() >= maxTurns {
				stall = "turns"
				break
			}
			if gm.fixed {
				act, kind := gm.fp.pick(&gm.s, &gm.d)
				gm.s.Apply(act)
				switch kind {
				case actLand:
					lands++
				case actCast:
					casts++
				case actAttack:
					attackers++
				}
			} else if bt != nil {
				gm.s.Apply(gm.d.Options[bt.Pick(&gm.s, &gm.d)])
			} else {
				gm.s.Apply(rnd.Pick(&gm.d))
			}
			n++
		}
	}()
	life := make([]int, ns)
	for s := 0; s < ns; s++ {
		life[s] = gm.s.Life(s)
	}
	if errored {
		return digestRow{
			Seed:      logicalSeed,
			Turns:     gm.s.Turn(),
			Lands:     lands,
			Casts:     casts,
			Attackers: attackers,
			Life:      life,
			Winner:    -1,
		}
	}
	if why := gm.s.StallReason(); why != dirac.StallNone && stall == "" {
		stall = dirac.StallName(why)
	}
	over, win := gm.s.Terminal()
	if !over && stall == "" {
		stall = "unfinished"
	}
	sum.Games++
	sum.Turns += int64(gm.s.Turn())
	sum.Decisions += n
	winner := -1
	if stall != "" {
		sum.Stalls++
		if sum.StallKinds == nil {
			sum.StallKinds = map[string]int{}
		}
		sum.StallKinds[stall]++
	} else if win >= 0 && int(win) < ns {
		sum.Wins[win]++
		winner = int(win)
	}
	return digestRow{
		Seed:      logicalSeed,
		Turns:     gm.s.Turn(),
		Lands:     lands,
		Casts:     casts,
		Attackers: attackers,
		Life:      life,
		Winner:    winner,
	}
}

type playOpts struct {
	cardsDir     string
	deckDir      string
	seats        int
	secs         float64
	games        int // >= 0: exact game count; < 0: timed by secs
	seed         uint64
	seedListPath string
	startPath    string
	factsPath    string
	tracePath    string
	traceVerbose bool
	digestPath   string
	policy       string
	write        string
	sumPath      string
}

func play(cardsDir, deckDir string, secs float64, seed uint64, policy, write, sumPath string, stdout io.Writer) error {
	return playWithOpts(playOpts{
		cardsDir: cardsDir,
		deckDir:  deckDir,
		seats:    podSeats,
		secs:     secs,
		games:    -1,
		seed:     seed,
		policy:   policy,
		write:    write,
		sumPath:  sumPath,
	}, stdout)
}

func playWithOpts(opts playOpts, stdout io.Writer) error {
	if opts.seats == 0 {
		opts.seats = podSeats
	}
	reg, err := cards.SharedCorpus(opts.cardsDir)
	if err != nil {
		return err
	}
	if isCanonPolicy(opts.policy) {
		if opts.startPath == "" {
			return fmt.Errorf("-policy %s needs -start with canonical start lines", opts.policy)
		}
		sf, err := loadStartFile(opts.startPath)
		if err != nil {
			return err
		}
		if sf.canon == nil {
			return fmt.Errorf("-policy %s needs -start with canonical start lines", opts.policy)
		}
		var facts *canonFacts
		if opts.policy == policyCanonHeuristic {
			if opts.factsPath == "" {
				return fmt.Errorf("-policy %s needs -facts FILE", opts.policy)
			}
			facts, err = loadCanonFacts(opts.factsPath)
			if err != nil {
				return err
			}
		}
		var sum summary
		if err := runCanon(&sum, reg, opts.deckDir, canonRunOpts{
			policy:  opts.policy,
			start:   sf.canon,
			facts:   facts,
			games:   opts.games,
			trace:   opts.tracePath,
			verbose: opts.traceVerbose,
		}); err != nil {
			return err
		}
		b, err := json.Marshal(sum)
		if err != nil {
			return err
		}
		if opts.sumPath == "" {
			_, err = fmt.Fprintln(stdout, string(b))
			return err
		}
		return os.WriteFile(opts.sumPath, append(b, '\n'), 0o644)
	}
	p, err := buildPodForSeats(reg, opts.deckDir, opts.seats)
	if err != nil {
		return err
	}
	if opts.write != "" {
		if err := p.writeTo(opts.write); err != nil {
			return err
		}
	}
	var sf *startFile
	if opts.startPath != "" {
		sf, err = loadStartFile(opts.startPath)
		if err != nil {
			return err
		}
	}
	var seeds []uint64
	if opts.seedListPath != "" {
		seeds, err = loadSeedList(opts.seedListPath)
		if err != nil {
			return err
		}
	}
	seedFor := func(g int) uint64 {
		if len(seeds) > 0 {
			return seeds[g%len(seeds)]
		}
		return opts.seed + uint64(g)
	}
	sum := summary{Substitute: p.subst}
	for _, t := range p.tbls {
		dirac.Register(t)
	}
	var digests []string
	shouldPlay := opts.games > 0 || (opts.games < 0 && opts.secs > 0)
	if opts.games == 0 && opts.digestPath != "" {
		if err := os.WriteFile(opts.digestPath, nil, 0o644); err != nil {
			return err
		}
	}
	if shouldPlay {
		gm := &game{
			cfg:   dirac.LockstepConfig(dirac.SurfaceAutopay),
			fixed: opts.policy == policyFixed,
		}
		gm.cfg.Commander = (opts.seats == podSeats)
		if opts.policy == policyHBot {
			gm.useHBot(reg, p)
		}
		if opts.games < 0 {
			var warm summary
			for g := 0; g < 2; g++ { // untimed, as enginebench's warm games
				lseed := seedFor(g)
				var st *dirac.Start
				var fp *int
				if sf != nil {
					st, fp = sf.forGame(g, lseed)
				}
				gm.playOneWith(p, lseed, g, st, fp, &warm)
			}
		}
		c0 := cpuNow()
		for g := 0; ; g++ {
			if opts.games > 0 {
				if g >= opts.games {
					break
				}
			} else if cpuNow()-c0 >= opts.secs {
				break
			}
			lseed := seedFor(g)
			var st *dirac.Start
			var fp *int
			if sf != nil {
				st, fp = sf.forGame(g, lseed)
			}
			row := gm.playOneWith(p, lseed, g, st, fp, &sum)
			if opts.digestPath != "" {
				digests = append(digests, row.format())
			}
		}
		sum.CPUSeconds = cpuNow() - c0
	}
	if opts.digestPath != "" && opts.games != 0 {
		var buf strings.Builder
		for _, line := range digests {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
		if err := os.WriteFile(opts.digestPath, []byte(buf.String()), 0o644); err != nil {
			return err
		}
	}
	b, err := json.Marshal(sum)
	if err != nil {
		return err
	}
	if opts.sumPath == "" {
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	}
	return os.WriteFile(opts.sumPath, append(b, '\n'), 0o644)
}

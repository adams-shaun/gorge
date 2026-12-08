// Command enginebench measures gorge on a fixed set of rows:
// random
// play turns/s on two FDN pairs and the Pauper Burn mirror, the heuristic
// bot's games/s, Engine.Clone cost on a mid-game state, one search step
// (Clone + Submit), and the built-in searches' per-thread rates.
//
// One invocation runs ONE row once and appends one JSON line to -out, so a
// driver script can interleave builds and repetitions (A/B/C per repetition)
// and pin each run to one core. Every row is a pure function of its flags
// and the corpus except the wall-clock readings it reports.
//
// Compatibility: the harness uses only APIs that exist at a4af596 (the pin
// the comparison measured) and at today's main: rules.New/Advance/Pending/Submit/
// Clone, decision.Decision/Intent, heuristic.NewBot(+EnableAutoPayMana),
// botpolicy.BoardFromGameInto, testkit/bench.PlayGame, bots/searchseat
// (Feed, NewSearchBot, Watch) and testutil.OpenCorpusRegistry. The azmcts
// row lives behind the build tag enginebench_az (az.go), because
// bots/azmcts does not exist at a4af596; built without the tag, -row az
// reports "unavailable".
//
// The wall clock is read only to report elapsed time; no game, decision or
// seed reads it (internal/archtest's time allowlist names this command).
//
// Baseline break: the random and bot rows recycle a finished
// game's log and object arrays into the next game through a shared
// testkit/bench.SparePool (rules.Spare), the way production self-play does.
// The rows therefore no longer include a per-game events.NewLogInto /
// state.NewGameInto allocation, so their turns/s and games/s are not
// comparable to runs before this date; re-measure a baseline rather than
// diffing across it. The clone/step/sampler rows are unchanged.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"strings"
	"syscall"
	"time"

	"github.com/adams-shaun/gorge/engine/rules/resolve"
)

type result struct {
	Label string  `json:"label"`
	Row   string  `json:"row"`
	Pair  string  `json:"pair,omitempty"`
	Rep   int     `json:"rep"`
	Unix  int64   `json:"unix"`
	Load1 float64 `json:"load1"`
	Procs int     `json:"gomaxprocs"`
	// HeapMB is the live heap after the corpus is loaded (a forced GC): the
	// floor every GC cycle of the run marks. ScanHeapMB is the pointer-bearing
	// part of it (/gc/scan/heap:bytes) -- the bytes a GC actually re-marks --
	// and HeapObjects is the object count, both read by the same census the
	// internal/corpusheap ratchet pins.
	HeapMB      float64 `json:"heap_live_mb"`
	ScanHeapMB  float64 `json:"scan_heap_mb"`
	HeapObjects int64   `json:"heap_objects"`
	Corpus      string  `json:"corpus"`   // "full" (the only value)
	Secs        float64 `json:"secs"`     // wall seconds of the timed region
	CPU         float64 `json:"cpu_secs"` // process CPU seconds (user+sys) of the timed region
	Err         string  `json:"err,omitempty"`
	Detail      any     `json:"detail,omitempty"`

	// Policy and TraceHash are set by the canon row: the canonical policy
	// played and the FNV-1a 64 over every game's rolling trace digest (see
	// runCanon), equal to a parity run's only when the games were.
	Policy    string `json:"policy,omitempty"`
	TraceHash string `json:"trace_hash,omitempty"`

	Games     int     `json:"games,omitempty"`
	Turns     int     `json:"turns,omitempty"`
	Decisions int     `json:"decisions,omitempty"`
	Stalls    int     `json:"stalls,omitempty"`
	TurnsPS   float64 `json:"turns_per_s,omitempty"`
	GamesPS   float64 `json:"games_per_s,omitempty"`
	DecPS     float64 `json:"decisions_per_s,omitempty"`

	// clone/step rows: means over the roots of this run.
	USPer       float64 `json:"us_per_op,omitempty"`
	USPerCPU    float64 `json:"us_per_op_cpu,omitempty"`    // GC-free batches
	USPerCPUGC  float64 `json:"us_per_op_cpu_gc,omitempty"` // default GOGC, collections paid
	AllocBPer   float64 `json:"alloc_bytes_per_op,omitempty"`
	MallocsPer  float64 `json:"mallocs_per_op,omitempty"`
	RetainedPer float64 `json:"retained_bytes_per_clone,omitempty"`

	// search rows
	Roots   int     `json:"roots,omitempty"`
	Sims    int     `json:"sims,omitempty"`
	SimsPS  float64 `json:"sims_per_s,omitempty"`
	SimsPSC float64 `json:"sims_per_cpu_s,omitempty"`
	MSPerRt float64 `json:"ms_per_root,omitempty"`

	// Build and host provenance (provenance.go): commit, go_version,
	// cpu_model, gogc, pin. Embedded so the keys stay top-level.
	provenance
}

func main() {
	row := flag.String("row", "", "random | bot | fixed | canon | clone | step | az | sampler")
	pair := flag.String("pair", "A", "A | B | burn | pair-common | fdc | fdc-sub | fdc-common (random, bot, fixed; pair-common reads 2 decks from -decks; fdc/fdc-sub/fdc-common are 4-seat Commander pods); search rows use A+B")
	seats := flag.Int("seats", 0, "seat count override: 2 (two-seat pair) or 4 (four-seat Commander pod); 0 keeps the pair's default")
	podDir := flag.String("pod-dir", "", "pair fdc-sub/fdc-common: directory of Commander deck files")
	deckDir := flag.String("decks", "cmd/enginebench/testdata/decks", "directory of 2-seat deck files, or Commander deck lists for pair fdc-common")
	burn := flag.String("burn", "cmd/enginebench/testdata/decks/burn.json", "Burn mirror deck (SpellBench pauper-kernel JSON)")
	cardsDir := flag.String("cards", ".cards", "corpus directory (or GORGE_CARDS env)")
	secs := flag.Float64("secs", 20, "minimum timed wall seconds for game-playing and search rows")
	games := flag.Int("games", -1, "exact number of games to play for fixed policy (0: load corpus/decks and exit for RSS floor)")
	policy := flag.String("policy", "", "policy override: fixed (deterministic cross-engine policy, auto-pay always) | canon-fixed | canon-random | canon-heuristic (the canonical policies over refs, with a canonical trace; need canonical start lines; canon-heuristic also needs -facts)")
	startPath := flag.String("start", "", "scripted start file (canonical start lines, or JSON/JSONL: libraries, opening hands, first_player)")
	factsPath := flag.String("facts", "", "canon-heuristic: card facts TSV file (deck, index, mana_value, types)")
	tracePath := flag.String("trace", "", "canon row: write the canonical trace (header, D, S, B, E and X records) here")
	traceVerbose := flag.Bool("trace-verbose", false, "canon row: also write each decision's sorted options (O), sync-point projection bytes (P) and bot view bytes (U)")
	payTrace := flag.Bool("pay-trace", false, "canon row: also record every payment this run made as an M record (the run leads), read back out of gorge's event log; the header carries pay=lead")
	payFollow := flag.String("pay-follow", "", "canon row: pay every mana window from the M records of this leader trace (the run follows), through gorge's announce-then-pay window; the header carries pay=follow")
	scriptPath := flag.String("script", "", "canon row: leader trace (or D-record file) whose answers this engine submits, decision by decision (answer-script lockstep)")
	lslogPath := flag.String("lslog", "", "canon row: write the per-decision lockstep comparison log here")
	payMin := flag.Bool("pay-min", false, "canon row: force the canonical-minimum payment through the announce-then-pay window (measurement only; see paymin.go)")
	digestPath := flag.String("digest", "", "write one per-game digest line here (seed, turns, lands, casts, attackers, life, winner)")
	seedListPath := flag.String("seed-list", "", "file with one uint64 seed per line")
	seed := flag.Uint64("seed", 1, "base seed; game g uses seed+g")
	autopay := flag.Bool("autopay", false, "bot row: the auto-pay bot (EnableAutoPayMana) instead of manual taps; random row: draw over the auto-pay candidates (plans, no mana taps), recorded as row random-autopay")
	paidManaCensus := flag.Bool("paid-mana-census", true, "the paid-cost mana census (default on); =false sets rules.Config.DisablePaidManaCensus for every game")
	sims := flag.Int("sims", 100, "az row: simulations per searched decision")
	copies := flag.Int("copies", 2000, "clone/step rows: timed copies per root")
	label := flag.String("label", "", "build label recorded in the output")
	rep := flag.Int("rep", 0, "repetition index recorded in the output")
	out := flag.String("out", "", "append the JSON result line here (default stdout)")
	cpuprof := flag.String("cpuprofile", "", "write a CPU profile of the run (after the corpus loads) here")
	memprof := flag.String("memprofile", "", "write an allocation profile of the run (after the corpus loads; MemProfileRate 64KiB) here")
	walkstats := flag.Bool("walkstats", false, "random/bot rows: also print the priority legal-walk reuse table to stderr")
	quietstats := flag.Bool("quietstats", false, "print the quiet-seat proof counters at exit (needs -ldflags \"-X github.com/adams-shaun/gorge/engine/rules.quietStatsFlag=1\")")
	flag.Parse()
	setFlags := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	if !setFlags["cards"] {
		if env := os.Getenv("GORGE_CARDS"); env != "" {
			*cardsDir = env
		}
	}
	if *seats != 0 && *seats != 2 && *seats != 4 {
		fmt.Fprintf(os.Stderr, "enginebench: -seats %d: want 0, 2, or 4\n", *seats)
		os.Exit(2)
	}
	// Shared cross-engine runner contract: invoking enginebench with
	// --decks DIR --games G --seed-list FILE --digest FILE (and --seats 2|4)
	// selects the fixed policy over pair-common (2 seats) or fdc-common (4 seats).
	if *policy == "fixed" && *row == "" {
		*row = "fixed"
	}
	canonPolicy := *policy == "canon-fixed" || *policy == "canon-random" || *policy == "canon-heuristic"
	if canonPolicy && (*row == "" || *row == "fixed") {
		*row = "canon"
	}
	if *row == "" && (*games >= 0 || *seedListPath != "" || *digestPath != "" || *startPath != "") {
		*row = "fixed"
		if *policy == "" {
			*policy = "fixed"
		}
		if !setFlags["pair"] {
			if *seats == 2 {
				*pair = "pair-common"
			} else {
				*pair = "fdc-common"
			}
		}
	}
	if *row == "canon" && !setFlags["pair"] {
		*pair = "fdc-common"
	}
	if *seats == 2 && !setFlags["pair"] && *row == "fixed" {
		*pair = "pair-common"
	}
	if *seats == 4 && !setFlags["pair"] && *row == "fixed" {
		*pair = "fdc-common"
	}
	if *seats == 2 && (*pair == "fdc" || *pair == "fdc-sub" || *pair == "fdc-common") {
		fmt.Fprintf(os.Stderr, "enginebench: -seats 2 is incompatible with 4-seat pair %q\n", *pair)
		os.Exit(2)
	}
	if *seats == 4 && (*pair == "A" || *pair == "B" || *pair == "burn" || *pair == "pair-common") {
		fmt.Fprintf(os.Stderr, "enginebench: -seats 4 is incompatible with 2-seat pair %q\n", *pair)
		os.Exit(2)
	}
	if *policy != "" && *policy != "fixed" && !canonPolicy {
		fmt.Fprintf(os.Stderr, "enginebench: unknown -policy %q (want fixed, canon-fixed, canon-random or canon-heuristic)\n", *policy)
		os.Exit(2)
	}
	if *policy == "fixed" {
		*row = "fixed"
	}
	if *row == "canon" && !canonPolicy {
		fmt.Fprintln(os.Stderr, "enginebench: -row canon needs -policy canon-fixed, canon-random or canon-heuristic")
		os.Exit(2)
	}
	if *policy == "canon-heuristic" && *factsPath == "" {
		fmt.Fprintln(os.Stderr, "enginebench: -policy canon-heuristic needs -facts FILE")
		os.Exit(2)
	}
	if *payFollow != "" && !canonPolicy {
		fmt.Fprintln(os.Stderr, "enginebench: -pay-follow needs -policy canon-fixed, canon-random or canon-heuristic")
		os.Exit(2)
	}
	if (*scriptPath != "" || *lslogPath != "" || *payMin) && !canonPolicy {
		fmt.Fprintln(os.Stderr, "enginebench: -script, -lslog and -pay-min need -policy canon-fixed, canon-random or canon-heuristic")
		os.Exit(2)
	}
	walkStatsFlag = *walkstats
	quietStatsFlag = *quietstats
	setupQuietStats()
	// Both profiles start once the corpus is loaded, so the one-off gob
	// decode and catalog build do not crowd the row's own hotspots.
	if *memprof != "" {
		runtime.MemProfileRate = 0
	}
	startProfiles := func() {
		if *memprof != "" {
			runtime.MemProfileRate = 64 << 10
		}
		if *cpuprof != "" {
			f, err := os.Create(*cpuprof)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			pprof.StartCPUProfile(f)
		}
	}
	defer func() {
		if *cpuprof != "" {
			pprof.StopCPUProfile()
		}
		if *memprof != "" {
			f, err := os.Create(*memprof)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return
			}
			pprof.Lookup("allocs").WriteTo(f, 0)
			f.Close()
		}
	}()

	r := result{Label: *label, Row: *row, Pair: *pair, Rep: *rep, Unix: time.Now().Unix(), Load1: load1(), Procs: runtime.GOMAXPROCS(0), provenance: readProvenance()}
	err := func() error {
		var names []string
		if *pair != "fdc" && *pair != "fdc-sub" && *pair != "fdc-common" && *pair != "pair-common" {
			var err error
			names, err = allNames(*deckDir, *burn)
			if err != nil {
				return err
			}
		}
		reg, err := openCorpus(*cardsDir, names)
		if err != nil {
			return err
		}
		w := workload{reg: reg, deckDir: *deckDir, burn: *burn, paidManaCensus: *paidManaCensus, podDir: *podDir, announceActivations: *payMin}
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		r.HeapMB = float64(ms.HeapAlloc) / (1 << 20)
		samples := []metrics.Sample{{Name: "/gc/scan/heap:bytes"}}
		metrics.Read(samples)
		r.ScanHeapMB = float64(samples[0].Value.Uint64()) / (1 << 20)
		r.HeapObjects = int64(ms.HeapObjects)
		r.Corpus = corpusMode
		startProfiles()
		var sf *startFile
		if *startPath != "" {
			var err error
			sf, err = loadStartFile(*startPath)
			if err != nil {
				return err
			}
		}
		switch *row {
		case "random":
			w.expectedEvents = randomExpectedEvents
			return runRandom(&r, w, *pair, *seed, *secs, *autopay)
		case "bot":
			return runBot(&r, w, *pair, *seed, *secs, *autopay)
		case "fixed":
			var seeds []uint64
			if *seedListPath != "" {
				var err error
				seeds, err = loadSeedList(*seedListPath)
				if err != nil {
					return err
				}
			}
			return runFixed(&r, w, fixedRunOpts{
				pair:       *pair,
				baseSeed:   *seed,
				seeds:      seeds,
				secs:       *secs,
				games:      *games,
				start:      sf,
				digestPath: *digestPath,
			})
		case "canon":
			if sf == nil || sf.canon == nil {
				return fmt.Errorf("-policy %s needs -start with canonical start lines", *policy)
			}
			var facts *canonFacts
			if *policy == "canon-heuristic" {
				var err error
				facts, err = loadCanonFacts(*factsPath)
				if err != nil {
					return err
				}
			}
			return runCanon(&r, w, canonRunOpts{
				pair:      *pair,
				policy:    *policy,
				start:     sf.canon,
				facts:     facts,
				games:     *games,
				trace:     *tracePath,
				verbose:   *traceVerbose,
				pay:       *payTrace,
				payFollow: *payFollow,
				script:    *scriptPath,
				lslog:     *lslogPath,
				payMin:    *payMin,
			})
		case "clone":
			return runClone(&r, w, *seed, *copies, false)
		case "step":
			return runClone(&r, w, *seed, *copies, true)
		case "az":
			return runSearch(&r, w, *seed, *secs, "az", *sims)
		case "sampler":
			return runSearch(&r, w, *seed, *secs, "sampler", 0)
		default:
			return fmt.Errorf("unknown -row %q", *row)
		}
	}()
	if err != nil {
		r.Err = err.Error()
	}
	if walkStatsFlag {
		wm.report()
	}
	printQuietStats()
	if st := resolve.ReadStats(); st != (resolve.Stats{}) {
		// The resolution kernel's counters for this run (a kernel-on
		// binary), on stderr.
		fmt.Fprintf(os.Stderr, "resolve %+v\n", st)
	}
	b, _ := json.Marshal(r)
	if *out == "" {
		fmt.Println(string(b))
	} else {
		f, ferr := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if ferr != nil {
			fmt.Fprintln(os.Stderr, ferr)
			os.Exit(1)
		}
		f.Write(append(b, '\n'))
		f.Close()
		fmt.Println(string(b))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "enginebench:", err)
		os.Exit(1)
	}
}

func load1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	var l float64
	fmt.Sscanf(strings.Fields(string(b))[0], "%g", &l)
	return l
}

// cpuNow is the process's CPU seconds (user+sys). The box these runs share is
// loaded, so a pinned single-threaded run also reports CPU time: wall time
// there includes waiting for the core.
func cpuNow() float64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6
}

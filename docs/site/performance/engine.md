# gorge's speed

Engine speed matters twice: for hosting games, and because a search bot clones and steps the engine thousands of times per decision.
For contributors changing engine code: what `cmd/enginebench` measures, how to run it, the numbers and where the time goes. gorge against
other engines is on [Performance](index.md). Every table below is transcribed in
[`data/perf.json`](https://github.com/adams-shaun/gorge/blob/main/docs/site/performance/data/perf.json) (`gorge_rows`, `gorge_ops`,
`regression`, `profile`), and `scripts/docs_perf_figs.py` draws the figures from it.

## What is measured

```mermaid
flowchart LR
  D[committed workload decks<br/>FDN pairs A, B and Burn] --> EB[cmd/enginebench<br/>one row, one pinned core]
  EB -->|JSON line| ABS[absolute row:<br/>games per core-s, µs per turn]
  EB --> PAIR[make enginebench-pair<br/>BASE and CAND, ABBA interleaved]
  PAIR --> RATIO[cand/base ratio per row]
  EB --> PROF[make enginebench-profile<br/>CPU and alloc pprof]
  EB --> VER[make enginebench-verify<br/>memo checks, pass or fail]
```

??? info "Every tool and what it outputs"

    | Tool | Measures | Output |
    |---|---|---|
    | `cmd/enginebench`, one row | `random` and `bot` play, `clone` and `step` per operation, `az` and `sampler` search rows, live heap after the corpus loads | one JSON line per run, with commit, Go version, CPU, `GOGC` and core pin |
    | `make enginebench-pair BASE= CAND=` | a paired, interleaved ABBA comparison of two revisions, each built from `git archive` | JSONL and a text table: per-row medians and the median candidate/base ratio |
    | `make enginebench-profile [REV=]` | CPU and allocation pprof per row, and the GC share | pprof files and printed tops |
    | `make enginebench-verify [REV=]` | a memo-verifying build; fails on errors, stalls, panics or stale memos | pass or fail |
    | `scripts/xengine-bench.sh` | the cross-engine rows ([How it is measured](methodology.md)) | `runs.jsonl` and a summary table |
    | `make sim` | 20 verified four-seat games | replay OK count |
    | `make gc-gate` | GC CPU share of one package's tests (default `./server/host`, budget 0.30) | ratio |


The workloads are four 17lands Foundations (FDN) decks and an mtg-kernel Burn deck in
[`cmd/enginebench/testdata/decks`](https://github.com/adams-shaun/gorge/blob/main/cmd/enginebench/testdata/decks/README.md). Pair A is UG vs WG,
and pair B is WR vs UR. Seats alternate every game and game `g` uses seed `base + g`, so a row is reproducible. `-pair fdc` plays four-player Commander pods of
the Foundations Commander precons instead, and `-pair fdc-sub -pod-dir DIR` the same pods with dirac's refused cards replaced by basics
([Four-player Commander pods](index.md#four-player-commander-pods)).

??? info "What each row runs"

    | Row | What it runs |
    |---|---|
    | `random` | whole games, uniform over every option, each mana tap asked |
    | `random -autopay` | whole games, uniform over auto-pay candidates (payment plans) |
    | `bot` | whole games, `heuristic.NewBot`, manual taps |
    | `bot -autopay` | the same with `EnableAutoPayMana` |
    | `clone` | `Engine.Clone` of a mid-game position |
    | `step` | clone, then submit one candidate |
    | `az -sims N` | `azmcts` with an honest re-deal; needs build tag `enginebench_az` ([Bot speed](bots.md)) |
    | `sampler` | the older rollout sampler |


## How to run

From a checkout with the corpus fetched (`make fetch-cards`):

```sh
go run -trimpath ./cmd/enginebench -row random -pair A -secs 20    # one row, one JSON line
make enginebench-profile REV=.
make enginebench-verify REV=.
```

Knobs for the `make` targets are `BUDGET` (wall seconds for the whole measured phase, default 60), `ROWS`, `REPS`, `SECS`, `PIN`, `GOGC`,
`BUILD_ARGS`, `BENCH_DIR`, `MEM_MAX`, `NO_SCOPE` and `HEAVY_LOCK`; `scripts/enginebench-lib.sh` and `enginebench-pair.sh` document them.

## Current numbers

**Paired against the last published commit, 2026-11-28.** `make enginebench-pair BASE=b6db453064 CAND=.` (HEAD `e3f21c8fe9`; `PIN=26`,
`GOMAXPROCS=1`, `REPS=3` ABBA reps per row, `BUDGET=330`, so 8 CPU-seconds a run, at a 1-minute load of 7-12) measured HEAD at 1.00-1.13
times `b6db453064`'s CPU per turn: x1.00-1.06 on `random -autopay`, x1.08-1.10 on `random`, x1.01-1.10 on `bot -autopay`, x1.01-1.08 on `bot`
(all pair A) and x1.03-1.13 on the Burn mirror (`random`). `b6db453064` is the commit the 2026-11-25 rows on [Performance](index.md) were measured at.

The rows below are HEAD, `e3f21c8fe9`, measured 2026-11-28 by `scripts/xengine-bench.sh gorge`: Go 1.26.3, `GOMAXPROCS=1`, three reps per row
at once on cores 26, 28 and 30, 20 CPU-seconds a run (15 for Burn), at a 1-minute load of 7-9 (12-14 for Burn). They replace the
`b78e4c8b1` baseline rows of 2026-11-05.

<figure markdown="span">
--8<-- "performance/figs/regression.svg"
<figcaption>HEAD (e3f21c8fe9) costs 0-13% more CPU per turn than b6db453064, the commit of the 2026-11-25 cross-engine rows, on every row. The bars are the per-row range of the paired run's ratios; the dashed line is no change.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/gorge-rows.svg"
<figcaption>Whole games per core-second at e3f21c8fe9. The Burn mirror plays fastest; with the bot on both seats, games end sooner, so bot rows beat random ones despite the bot's own cost.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/gorge-turn.svg"
<figcaption>CPU per turn, the steadier number across policies. Auto-pay (payment planning) is the expensive part: compare each row with its manual-tap partner.</figcaption>
</figure>

??? info "The exact numbers"

    | Row | Pair A | Pair B | Burn |
    |---|---|---|---|
    | `random -autopay`, games per core-second | 59.1 (58.0-59.9) | 51.5 (51.4-51.6) | 111 (110-111) |
    | `random -autopay`, µs per turn / per decision | 744 / 31.0 | 743 / 31.5 | 364 / 16.6 |
    | `random`, games per core-second | 58.6 (58.2-58.8) | 64.4 (62.8-64.7) | 133 (130-133) |
    | `random`, µs per turn / per decision | 407 / 14.9 | 389 / 14.1 | 217 / 9.92 |
    | `bot -autopay`, games per core-second | 65.0 (64.0-65.8) | 69.8 (69.5-70.2) | 91.3 (90.1-91.6) |
    | `bot -autopay`, µs per turn / per decision | 857 / 34.1 | 805 / 33.1 | 572 / 24.5 |
    | `bot`, games per core-second | 82.1 (80.5-83.2) | 93.4 (93.1-94.2) | 118 (117-118) |
    | `bot`, µs per turn / per decision | 678 / 24.2 | 596 / 21.6 | 443 / 17.5 |
    | Turns per game: `random -autopay` / `random` / bots | 22.8 / 41.9 / 17.9-18.0 | 26.2 / 39.9 / 17.8-17.9 | 24.7 / 34.9 / 19.1-19.2 |
    | Peak RSS, corpus loaded¹ | 126-130 MB | 126-129 MB | 119-121 MB |

    ¹ Peak RSS is set by the corpus, not the engine revision (one run per rep, one core each; peak RSS is a distribution, so the range
    spans rows and reps). Live heap after the corpus loads is 36 MB.

    | One operation, pair A roots (turns 5-8), 2026-11-28 at `e3f21c8fe9` | No GC | With GC | Per operation |
    |---|--:|--:|---|
    | `clone` | 20.5 µs | 37.3 µs | 217 KB, 53 mallocs |
    | `step` | 66.5 µs | 95.2 µs | 405 KB, 155 mallocs |


## Comparing two revisions

Absolute rows on a shared machine mostly measure the machine: pinned rows repeat to within a few per cent inside one session, and unpinned
rows on a loaded machine move by 15-30%. To judge a change, compare it with its base, interleaved in one session:

```sh
make enginebench-pair BASE=main CAND=.                         # BUDGET=60s for the whole run
make enginebench-pair BASE=main CAND=. PIN=24 REPS=3           # pinned to one core, GOMAXPROCS=1
make enginebench-pair BASE=main CAND=. BUILD_ARGS="-tags enginebench_az" ROWS="-row az -sims 100"
```

The table it prints ends each row with the ratio. A value above 1 means the candidate is faster, for a higher-is-better unit:

```text
row                   unit             base med    cand med  cand/base  per-rep ratios
clone A               ops/cpu-s           27705       28020      1.015  1.064 0.967
```

That line came from two reps of the same code, with `BUDGET=30 PIN=26 REPS=2 ROWS='-row clone'`, so it also shows the size of the noise.

## Where the time goes

CPU profiles of one 20-second pair-A run each, 2026-11-28 at `e3f21c8fe9`, pinned to cores 28 and 30 at a 1-minute load of 7-9,
`GOMAXPROCS=1`. Flat time is grouped by package, and `engine/rules` includes its sub-packages.

<figure markdown="span">
--8<-- "performance/figs/profile.svg"
<figcaption>Flat CPU by package. engine/rules, the legal-action walk and payment planning, is more than half of every run; the bot's own packages are 6.8% of a bot game.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/calltree.svg"
<figcaption>The hot path by call tree in the random auto-pay run. Listing what a player may do, with payments planned, dominates; the shares nest, so they don't sum.</figcaption>
</figure>

??? info "The exact numbers"

    | Package | `random -autopay` | `bot -autopay` |
    |---|--:|--:|
    | `engine/rules` (legal-action walk, payment planning, resolution, triggers) | 63.9% | 56.0% |
    | Go runtime (GC, allocation, maps) | 13.9% | 12.8% |
    | `engine/state` | 6.6% | 7.6% |
    | `engine/cards` | 5.7% | 5.1% |
    | `engine/effects` | 4.3% | 3.9% |
    | Go standard library | 4.7% | 5.6% |
    | `engine/events` | 0.5% | 1.4% |
    | `bots/botpolicy` + `bots/heuristic` | - | 6.3% + 0.5% |


By call tree (cumulative), in the random auto-pay run: `Engine.Submit` 71% and `Engine.Advance` 37% (they nest), the legal-action walk
over the hand (`legalWalk.handWalk`) 27%, payment planning (`paymentActionsForPriority`) 26%, and emitting events through `events.Apply`
(`Engine.emit`) 15%. In the bot run, the bot's own work is about 17% cumulative: building its board (`botpolicy.BoardFromGameInto`) 12.8% and deciding
(`heuristic.(*Bot).DecideBoard`) 3.9%. In both, the engine rather than the policy is most of the cost. Listing what a player may do, with payments planned,
is the hot path.

To reproduce:

```sh
go run -trimpath ./cmd/enginebench -row random -autopay -pair A -secs 20 -cpuprofile ra.cpu
go tool pprof -top -cum ra.cpu
```

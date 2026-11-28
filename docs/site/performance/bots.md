# Bot speed

What a bot costs per game, per decision and per simulation, so a host can size a table and an author can budget a search. What each policy
does is on [Each bot in detail](../bots/catalogue.md#the-six-registered-bots). Figures are in [`data/perf.json`](https://github.com/adams-shaun/gorge/blob/main/docs/site/performance/data/perf.json)
(`bot_games`, `search`), measured with `cmd/enginebench` (gorge rows 2026-11-28 at `e3f21c8fe9`; dirac's search rows 2026-10-31); a bot's registry `Cost` field is a declared number, not one of these.

## The heuristic bot

Both seats on gorge, FDN pairs, `cmd/enginebench -row bot` and `-row random` through `scripts/xengine-bench.sh gorge`, 2026-11-28 at `e3f21c8fe9`,
one pinned core per run, three reps at once on cores 26, 28 and 30, at a 1-minute load of 7-9 ([gorge's speed](engine.md#current-numbers)).
A random player is there for comparison, because it costs almost nothing itself.

<figure markdown="span">
--8<-- "performance/figs/bot-games.svg"
<figcaption>CPU per gorge game with the same policy on both seats. A bot game costs no more than a random one, because the bot ends games in fewer turns.</figcaption>
</figure>

??? info "The exact numbers"

    | Policy (both seats) | Pair A | Pair B |
    |---|---|---|
    | `bot`, manual taps | 12.2 ms a game, 24.2 µs a decision | 10.7 ms, 21.6 µs |
    | `bot`, auto-pay | 15.4 ms a game, 34.1 µs a decision | 14.3 ms, 33.1 µs |
    | random legal action, auto-pay | 16.9 ms a game, 31.0 µs a decision | 19.4 ms, 31.5 µs |


A bot game costs no more than a random one, because the bot ends games in fewer turns (18 against 23-42). About 17% of a bot game's CPU (cumulative) is
the bot's own code ([Where the time goes](engine.md#where-the-time-goes)). [Performance](index.md#the-numbers) has the cost of its port on dirac.

## Search, per simulation

A search bot's cost is one simulation times its budget. These rows run an AlphaZero-style PUCT search with a heuristic leaf (`cmd/enginebench -row az`),
re-dealing what the seat can't see every simulation and answering unsearched decisions with the heuristic bot. One pinned core per run, three reps at once,
20 CPU-seconds. The gorge rows were re-measured 2026-11-28 at `e3f21c8fe9` on cores 26, 28 and 30 at a 1-minute load of 7-9; dirac's rows are
from 2026-10-31 (cores 24, 26 and 30) and can't be re-measured from this repository ([below](#measuring-it)).

```mermaid
flowchart LR
  R[searched decision] --> S{simulation<br/>budget left?}
  S -->|yes| D[re-deal what the seat<br/>can't see]
  D --> C[copy the position]
  C --> W[walk the tree by PUCT,<br/>replaying the line]
  W --> L[heuristic leaf value]
  L --> B[back up] --> S
  S -->|no| A[choose from the root's statistics]
```

<figure markdown="span">
--8<-- "performance/figs/search-per-sim.svg"
<figcaption>Cost of one simulation, log-log. dirac's (2026-10-31) is 22-27 times cheaper than gorge's (2026-11-28) at every budget, and both grow with the budget because deeper trees replay longer lines. Vertical ticks are the range over three reps; gorge at 1,000 covers only 15 roots a run.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/search-per-decision.svg"
<figcaption>What that means per searched decision: a 100-simulation search costs about 5 ms on dirac and about 0.14 s on gorge; 1,000 simulations on gorge take about 1.7 s.</figcaption>
</figure>

??? info "The exact numbers"

    | Engine | Simulations per decision | µs per simulation | Simulations per core-second | ms per searched decision | measured |
    |---|--:|--:|--:|--:|---|
    | dirac | 25 | 44.6 <small>(43.8-46.0)</small> | 22,400 | 1.11 | 2026-10-31 |
    | dirac | 100 | 52.4 <small>(51.6-55.5)</small> | 19,100 | 5.23 | 2026-10-31 |
    | dirac | 1,000 | 70.9 <small>(66.9-75.0)</small> | 14,100 | 70.7 | 2026-10-31 |
    | gorge | 25 | 989 <small>(989-991)</small> | 1,011 | 24.7 | 2026-11-28 at `e3f21c8fe9`, load 7 |
    | gorge | 100 | 1,411 <small>(1,410-1,418)</small> | 709 | 141 | 2026-11-28 at `e3f21c8fe9`, load 7 |
    | gorge | 1,000 | 1,736 <small>(1,731-1,746)</small> | 576 | 1,737 | 2026-11-28 at `e3f21c8fe9`, load 8 |


The two engines are counted differently, so the ratio is approximate. dirac's rows divide a whole game's CPU, unsearched decisions included, by the
simulations it ran, on pair A. gorge's rows take the search's own CPU on priority roots from turns 5-8 of games
alternating pairs A and B. The gorge row at 1,000 simulations covers only 15 roots per run.

Cost per simulation grows with the budget because deeper trees replay longer lines. Almost all of a simulation is the rules engine replaying and
extending a line of play: in a 15-second CPU profile of gorge's row at 100 simulations, `Engine.Submit` is 82% cumulative.

`az-redeal`'s registry entry also declares 247 ms mean per searched decision for a 4-seat Commander pod (`botbench -pod`, one az seat against three `bot`), a separate measurement from these rows.

These rows have no network leaf: `enginebench`'s `az` row has no network option, so a network's cost has to be measured with the network in question.

## Measuring it

For gorge:

```sh
go build -trimpath -tags enginebench_az -o eb-az ./cmd/enginebench
for n in 25 100 1000; do
  GOMAXPROCS=1 taskset -c 26 ./eb-az -row az -sims $n -secs 20
done
```

The search rows' JSON line reports `sims_per_cpu_s` and `ms_per_root`. dirac's rows ran a search on both seats through the port of it in a
private companion module, so they can't be reproduced from this repository ([Search and bots](../architecture/dirac/search.md)).

To measure a policy inside whole games, `testkit/bench` (`PlayGame`, `RunPairs`) plays seeded games and deck-pair matrices between any `seat.Seat`
implementations. `cmd/enginebench -row bot` measures the default bot on the committed workload decks.

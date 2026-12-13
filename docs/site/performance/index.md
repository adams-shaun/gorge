# Performance

How fast gorge and dirac play Magic, and how they compare with XMage, Forge and mtg-kernel on one machine, the same decks and one CPU
core each. [How it is measured](methodology.md) has the method and commands, [gorge's speed](engine.md) its benchmark rows and profile,
and [Bot speed](bots.md) the cost per decision and per simulation.

!!! abstract "The short version: one core, FDN limited decks"
    gorge and dirac re-measured 2026-11-28 at `e3f21c8fe9`; XMage and Forge from 2026-11-25 at `b6db453064`, mtg-kernel from
    2026-10-20. All on the same box, harness and cores.

    - **gorge plays about 55 random-policy games per core-second**, against 1.8 for XMage.
    - **With each engine's own AI on both seats, a gorge game costs 11-15 ms**, against 0.8 s for Forge and 1.2 s for XMage's
      default AI. The AIs aren't the same kind of player, so that is the price of a game with the bot each engine ships.
    - **dirac plays about 1,200 random-policy games per core-second** and plays
      only its [supported cards](../architecture/dirac/index.md#what-it-supports).
    - **Four-player Commander:** a random-policy pod of the Foundations Commander precons costs gorge about 4.4 ms a turn and dirac,
      on the same pods with the cards it doesn't play replaced, 0.22 ms; Forge's AI pod costs 0.36 s a turn
      ([below](#four-player-commander-pods)).
    - **mtg-kernel**, a public Rust engine with a few hundred cards, plays more games per core-second than gorge on its
      home Burn mirror at about gorge's auto-pay cost per turn, and is 4-8× slower per turn on the FDN pair it plays.
    - **Memory:** a game-playing process peaks at about 120-130 MB for gorge with the whole corpus loaded,
      about 140 MB for dirac, 0.6 GB for Forge, 0.9-1.1 GB
      for XMage with a 2 GB heap cap and 11-16 MB for mtg-kernel, with its cards compiled in.

!!! info "Where the numbers come from"
    Every figure on these pages is drawn by `scripts/docs_perf_figs.py` from
    [`data/perf.json`](https://github.com/adams-shaun/gorge/blob/main/docs/site/performance/data/perf.json), which transcribes the tables
    (`scripts/docs_perf_figs_test.py` checks the committed SVGs match it). Each table names its commit and date; the commands are in
    [Measuring again](methodology.md#measuring-again). These are measurements at those commits, not live numbers.

## The numbers

Each row is the median of six runs (`scripts/xengine-bench.sh`: FDN pairs A and B, three reps each); the spread is the slowest and
fastest run. All rows ran on cores 26, 28 and 30 of the owned gate box (Ryzen 9 9950X). The gorge and dirac rows were re-measured on
2026-11-28 at `e3f21c8fe9` at a 1-minute load of 7-9; the XMage and Forge rows are from one run on 2026-11-25 at `b6db453064`, at a load of 8-40
(see [What the comparison doesn't show](#what-the-comparison-doesnt-show)). The last column gives each row's date, commit and load. Turns count both players' turns. Compare µs per decision only within one engine, because each engine splits a game into decisions differently.

<figure markdown="span">
--8<-- "performance/figs/us-per-turn.svg"
<figcaption>Read across a row of bars, not down: every tick is ten times the last. dirac sits more than a decade under gorge, and gorge more than a decade under XMage's random row and nearly two under the AIs that search (XMage mad, Forge). Whiskers are the slowest and fastest of six runs.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/games-per-core-s.svg"
<figcaption>The same rows as whole games. A cheap turn doesn't always mean a cheap game: gorge's bot ends games in 18 turns, so its games cost no more than random ones, and XMage's simple AI plays 68-turn games.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/peak-rss.svg"
<figcaption>Peak resident memory of a process playing games, corpus loaded. gorge's and XMage's floor is their card database; mtg-kernel compiles its few hundred cards into the binary, so its figure is not comparable.</figcaption>
</figure>

??? info "The exact numbers, every row"

    | Engine · policy | games / core-s | ms / game | µs / turn | µs / decision | turns / game | peak RSS (MB) | measured |
    |---|--:|--:|--:|--:|--:|--:|---|
    | dirac · random | 1,180 <small>(1,040-1,310)</small> | 0.85 | 35.2 <small>(33.5-37.0)</small> | 6.93 | 24 | 139 | 2026-11-28 at `e3f21c8fe9`, load 7-8 |
    | gorge · random (auto-pay) | 54.8 <small>(51.4-59.9)</small> | 18.3 | 743 <small>(735-747)</small> | 31.2 | 25 | 128 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | gorge · random (manual) | 60.8 <small>(58.2-64.7)</small> | 16.4 | 401 <small>(389-408)</small> | 14.6 | 41 | 128 | 2026-11-28 at `e3f21c8fe9`, load 8-9 |
    | XMage · random | 1.82 <small>(1.69-2.02)</small> | 550 | 17,300 <small>(15,200-18,900)</small> | 651 | 32 | 947 | 2026-11-25 at `b6db453064` |
    | dirac · heuristic bot | 1,320 <small>(1,280-1,360)</small> | 0.758 | 42.8 <small>(41.9-43.5)</small> | 8.30 | 18 | 141 | 2026-11-28 at `e3f21c8fe9`, load 7-8 |
    | gorge · bot (auto-pay) | 67.6 <small>(64.0-70.2)</small> | 14.8 | 828 <small>(804-864)</small> | 33.6 | 18 | 127 | 2026-11-28 at `e3f21c8fe9`, load 8-9 |
    | gorge · bot (manual) | 88.2 <small>(80.5-94.2)</small> | 11.3 | 636 <small>(595-683)</small> | 22.8 | 18 | 128 | 2026-11-28 at `e3f21c8fe9`, load 8-9 |
    | XMage · simple AI | 16.0 <small>(13.6-18.4)</small> | 63.6 | 934 <small>(796-1,080)</small> | 59.2 | 68 | 933 | 2026-11-25 at `b6db453064` |
    | XMage · mad AI | 0.82 <small>(0.552-0.975)</small> | 1,220 | 73,000 <small>(63,600-99,600)</small> | 3,400 | 17 | 1,100 | 2026-11-25 at `b6db453064` |
    | Forge · Forge AI | 1.29 <small>(1.10-1.47)</small> | 773 | 42,500 <small>(37,700-49,200)</small> | n/a | 18 | 606 | 2026-11-25 at `b6db453064` |


**Engine cost.** The random rows use a policy that costs almost nothing, so they are as close to pure engine cost as each engine
allows. Per turn, dirac is about 21 times cheaper than gorge with auto-pay,
which is about 23 times cheaper than XMage (whose row is from the 2026-11-25 run).
gorge's manual-tap row is cheaper per turn but plays nearly twice as many turns, because a random player tapping lands one at a time
wastes mana. Forge ships no random player.

**AI cost.** The AI rows show what the built-in bot adds. gorge's heuristic bot ends games in fewer turns, so a bot game
costs about the same as a random one even though each turn costs more. XMage's base `ComputerPlayer` is its cheapest policy per
turn, but its games drift to about 68 turns. XMage's default `mad` AI searches the game tree at every priority, and Forge's AI is a
large rule-based player. Each costs tens of milliseconds a turn.

## Transitions and copies

A search copies a position and steps it many times per decision, so these two numbers decide what it can afford. dirac's transition
benchmark plays real decks with a random policy and counts one `Step` and `Apply` as one operation. Its whole-pool row loads a table of the
full FDN pool, as a search with a card belief does, so work that scales with the table shows there.

<figure markdown="span">
--8<-- "performance/figs/copy-vs-step.svg"
<figcaption>One copy and one transition, the two operations a search repeats. dirac copies a position in about 270 ns and steps it in about 4 µs, with no allocation; gorge's clone allocates 217 KB and its garbage collector nearly doubles the cost.</figcaption>
</figure>

<figure markdown="span">
--8<-- "performance/figs/dirac-ops.svg"
<figcaption>Instructions per operation, the number that holds still under machine load. Loading the whole FDN pool's table, as a search with a card belief does, costs about half again as much per transition.</figcaption>
</figure>


These ran on one core (`GOMAXPROCS=1`, pinned to core 26) of a Ryzen 9 9950X on 2026-11-28 at `e3f21c8fe9`, at a 1-minute load average of 7-11. Time per operation moves with the load, the machine and
code layout. Instructions per operation is the steadier number, and
[How it is measured](methodology.md#dirac) shows how to get it.

??? info "The exact numbers"

    | dirac benchmark, 2026-11-28 at `e3f21c8fe9` | ns per op, median of 5 | instructions per op | allocations |
    |---|--:|--:|--:|
    | Transition, Foundations (FDN) | 4,208 | 62,625 | 0 |
    | Transition, Bloomburrow (BLB) | 4,327 | 69,346 | 0 |
    | Transition, FDN whole-pool table | 6,112 | 91,223 | 0 |
    | `CopyFrom`, mid-game FDN position | 272.5 | 380 | 0 |

    Source: `BenchmarkTransitionFDN`, `BenchmarkTransitionBLB`, `BenchmarkTransitionFDNPool` and `BenchmarkCloneFDN` in `dirac/`,
    run as in [methodology](methodology.md#dirac) (instructions: `perf stat -e instructions:u` at 500,000 and 1,500,000 iterations, differenced). The
    four-seat Commander transition, `BenchmarkTransitionEDH4`, is measured by CI rather than here: 585,116 instructions per op at
    `f43e0d6ba0` (merge-queue run 46175804670, `scripts/dirac-gate.sh`'s instruction step: `GOGC=off`, (N500000 − N100000) / 400000, on the
    gate runner). The rows above are in [`data/perf.json`](https://github.com/adams-shaun/gorge/blob/main/docs/site/performance/data/perf.json) under `dirac_ops`.

    | gorge row, 2026-11-28 at `e3f21c8fe9` | µs per op, no GC | µs per op, with GC | bytes per op | mallocs per op |
    |---|--:|--:|--:|--:|
    | `clone`: `Engine.Clone` of a mid-game position | 20.5 | 37.3 | 217 KB | 53 |
    | `step`: clone, then submit one candidate | 66.5 | 95.2 | 405 KB | 155 |

    Source: `cmd/enginebench -row clone` and `-row step`, pair A roots from turns 5-8, median of three reps pinned to cores 26, 28
    and 30 at a 1-minute load of 7 (`perf.json` `gorge_ops`).


## A second workload: decks mtg-kernel plays

[mtg-kernel](https://github.com/jackmaiorino/mtg-kernel) is a public Rust rules kernel (MIT) built for reinforcement learning on a fixed card
pool. It can't play FDN pair B, so it isn't in the table above. It plays two workloads: **FDN pair A**, which is exactly its two FDN
fixture decks, and the **Burn mirror**, the mono-red Pauper deck from its own pool. It has no standalone bot, so it has random rows only. No
dirac pool holds the Burn deck.

<figure markdown="span">
--8<-- "performance/figs/kernel-workloads.svg"
<figcaption>On its home Burn mirror mtg-kernel costs about what gorge's auto-pay row does per turn; on FDN pair A it is 4-8 times slower than gorge. XMage stays around 12-19 ms a turn on both.</figcaption>
</figure>

??? info "The exact numbers"

    | Workload · engine · policy | games / core-s | µs / turn | turns / game | peak RSS (MB) | measured |
    |---|--:|--:|--:|--:|---|
    | Pair A · dirac · random | 1,310 | 33.5 | 23 | 140 | 2026-11-28 at `e3f21c8fe9`, load 7-8 |
    | Pair A · gorge · random (auto-pay) | 59.1 | 744 | 23 | 127 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | Pair A · gorge · random (manual) | 58.6 | 407 | 42 | 126 | 2026-11-28 at `e3f21c8fe9`, load 8-9 |
    | Pair A · mtg-kernel · random | 18.6 | 3,075 | 17 | 15.7 | 2026-10-20 at `058d075e3` |
    | Pair A · XMage · random | 1.73 | 18,700 | 30 | 945 | 2026-11-25 at `b6db453064` |
    | Burn · gorge · random (auto-pay) | 111 | 364 | 25 | 120 | 2026-11-28 at `e3f21c8fe9`, load 13-14 |
    | Burn · gorge · random (manual) | 133 | 217 | 35 | 120 | 2026-11-28 at `e3f21c8fe9`, load 12 |
    | Burn · mtg-kernel · random | 174 | 367 | 16 | 10.9 | 2026-10-20 at `058d075e3` |
    | Burn · XMage · random | 2.88 | 11,800 | 29 | 952 | 2026-11-25 at `b6db453064` |


Its random player asks every priority window and every mana ability separately, so gorge's manual row is the closest match. Its FDN cards
are a build option, and that build plays Burn several times slower than the default build, so pair A uses the FDN build and Burn the default
one. Its memory isn't comparable, since it compiles its few hundred cards into the binary rather than loading a card database.

## Four-player Commander pods

Commander is played four to a pod. These rows seat four of the five official Foundations Commander (FDC) precons
(`testkit/testutil/decks/foundations-*`) at 40 life with their commanders in the command zone; game `g` leaves out deck `(g/4) mod 5`
and rotates the other four seats by `g mod 4`, so every 20 games play every pod in every seat order. `fdc` is the precons as printed.
dirac's kernel doesn't play 2 of their 500 card copies at `e3f21c8fe9` (Cursed Mirror, refused, and Haven of the Spirit Dragon, not
lowered; 26 on 2026-11-25), so `fdc-sub` replaces each with its deck's basic land ([`dirac/cmd/dpod`](https://github.com/adams-shaun/gorge/tree/main/dirac/cmd/dpod) writes the decks
and the list), and gorge and Forge play the same substituted pods for a like-for-like row. XMage's bench driver seats two players, so it has no pod row.

<figure markdown="span">
--8<-- "performance/figs/commander-pods.svg"
<figcaption>A turn of a four-seat pod costs gorge 4-6 times a two-seat FDN turn: a 100-card deck, four boards, and commander rules. On the same substituted pods dirac's random player is about twenty times cheaper per turn than gorge's auto-pay random player. Forge's AI pod costs 0.36-0.48 s a turn (2026-11-25).</figcaption>
</figure>

??? info "The exact numbers"

    | Pods · engine · policy | games / core-s | µs / turn | µs / decision | turns / game | peak RSS (MB) | measured |
    |---|--:|--:|--:|--:|--:|---|
    | fdc · gorge · random (auto-pay) | 3.28 | 4,440 | 86.7 | 69 | 201 | 2026-11-28 at `e3f21c8fe9`, load 10-12 |
    | fdc · gorge · random (manual) | 3.43 | 2,240 | 44.9 | 130 | 189 | 2026-11-28 at `e3f21c8fe9`, load 10 |
    | fdc · gorge · bot (auto-pay) | 8.26 | 3,340 | 75.1 | 36 | 198 | 2026-11-28 at `e3f21c8fe9`, load 9-10 |
    | fdc · gorge · bot (manual) | 8.39 | 3,220 | 65.4 | 37 | 198 | 2026-11-28 at `e3f21c8fe9`, load 9 |
    | fdc · Forge · Forge AI | 0.0714 | 360,000 | n/a | 39 | 722 | 2026-11-25 at `b6db453064` |
    | fdc-sub · dirac · random | 83.0 | 218 | 31.1 | 55 | 203 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | fdc-sub · dirac · hbot | 99.4 | 259 | 38.6 | 39 | 201 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | fdc-sub · gorge · random (auto-pay) | 3.19 | 4,490 | 87.7 | 69 | 212 | 2026-11-28 at `e3f21c8fe9`, load 8-9 |
    | fdc-sub · gorge · random (manual) | 3.65 | 2,120 | 42.4 | 127 | 192 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | fdc-sub · gorge · bot (auto-pay) | 8.24 | 3,370 | 75.9 | 36 | 209 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | fdc-sub · gorge · bot (manual) | 8.51 | 3,150 | 63.9 | 37 | 194 | 2026-11-28 at `e3f21c8fe9`, load 8 |
    | fdc-sub · Forge · Forge AI | 0.0536 | 480,000 | n/a | 39 | 713 | 2026-11-25 at `b6db453064` |

    Median of three runs, 20 CPU-s per gorge and dirac run, on cores 26, 28 and 30. The gorge and dirac rows are from 2026-11-28 at
    `e3f21c8fe9`; the Forge rows from 2026-11-25 at `b6db453064` (40 s warm-up and 120 s per run, 6-9 games each), with the fork's
    `forge.oracle.GameReplay` at `2323286a00`, the first with Commander pods. dpod counted 122 of 4,980 random games and 205 of 5,990
    `hbot` games as stalled or failed (its stall and error counters, which the harness adds together); they stay in the rows' counts.
    No gorge or Forge game stalled or failed. `hbot` is `dpod -policy hbot`, dirac's native heuristic bot on all four seats: about
    1.2 times the games per core-second of random (its games are shorter, 39 turns against 55) at about 1.2 times the cost per turn.

## What the comparison doesn't show

- **Card coverage differs.** gorge's is on [Card support](../support/sets.md) (generated), dirac's on its [supported cards](../architecture/dirac/index.md#what-it-supports),
  and mtg-kernel plays a few hundred cards. A faster engine that plays fewer cards isn't doing the same job.
- **Dates differ.** The gorge and dirac rows are from 2026-11-28 at `e3f21c8fe9`; the XMage and Forge rows from 2026-11-25 at
  `b6db453064`; the mtg-kernel rows from 2026-10-20 (commit in Provenance). Every row's last column names its date and commit.
- **Load is real.** The box is shared: CI-gate test runs keep going beside a bench, sometimes on the other hardware thread of a bench
  core (which the harness's per-core contention figure doesn't see). The 2026-11-28 gorge and dirac rows ran at a 1-minute load of 7-9
  (12-14 for Burn); a first attempt the same day at a load of 17-37 measured gorge's FDN rows up to 2.2 times slower and was discarded.
  The 2026-11-25 XMage and Forge rows ran at a load of 8-40. A paired A/B separates the code's share from the load's
  ([gorge's speed](engine.md#comparing-two-revisions)): `e3f21c8fe9` costs 1.00-1.13 times `b6db453064`'s CPU per turn.
- **Policies differ.** XMage's random row answers non-priority asks with its base AI, and the AIs differ in kind. Each row is spelled out in
  [the policies](methodology.md#the-player-policies).
- **JVM numbers are steady state** after 40 s of warm-up games. Start-up isn't counted.

## Provenance

??? info "Commits, toolchains and errors per engine"

    | | |
    |---|---|
    | gorge | `e3f21c8fe9` (2026-11-28), go1.26.3, `cmd/enginebench`, on the owned gate box (Ryzen 9 9950X), cores 26, 28 and 30 |
    | dirac | `e3f21c8fe9` (2026-11-28) for the game and transition rows, `dirac/cmd/dplay` (two seats), `dirac/cmd/dpod` (pods) and the `dirac` test binary's benchmarks, with `-trimpath` |
    | XMage | gorge's fork `adams-shaun/mage` at `6e1ecefc46` (1.4.63, gorge-compliance's `XMAGE_REF`), Temurin JDK 17.0.20.1, driver `XEngineBench` (gorge-compliance), 2026-11-25 |
    | Forge | gorge's Forge fork at `0fe8c90e54` (two seats) and `2323286a00` (Commander pods), JDK 17.0.20.1, driver `forge.oracle.GameReplay`, 2026-11-25 |
    | mtg-kernel | `jackmaiorino/mtg-kernel` `058d075e3`, Rust 1.94.1, release build of `examples/bench_kernel` with gorge's `--xengine-json` mode, 2026-10-20 |
    | Measured time | 20 CPU-s per gorge and dirac run, 15 per gorge Burn run; 40 s warm-up and 60 CPU-s per XMage and Forge run (120 per Forge pod run); 30 CPU-s per mtg-kernel run |
    | Errors | no stalled, unfinished or failed game in any gorge, Forge or mtg-kernel row. dirac's random row counts 4 stalled games of 141,318, all on pair A, and its bot row none; XMage's random row has one game of 664 with no winner. They stay in the rows' counts. XMage's base AI on the Burn mirror never casts its burn spells and hit the 100-turn cap every game, so that row is left out |

# Cross-engine two-seat benchmark harness

> **Warning:** Numbers collected on a loaded machine are not valid benchmark results.
> Always run `scripts/perf-compare.sh check` before measuring; `scripts/perf-compare.sh run`
> runs `check` automatically and has no override flag.

This document specifies the shared binary flag contract, scripted start format, per-game
digest format, fixed policy, deck preparation script, and runner used to compare gorge,
dirac, gaussian, and the third-party engine on the same two-seat games. Four-seat rows stay out of the
common comparison until the third-party engine can seat four decks; four-seat paths (`--seats 4`) remain
supported in gorge and dirac where they already exist.

## Shared binary flag contract

Every engine binary passed as `name=path` to `scripts/perf-compare.sh run` must accept
these flags:

| Flag | Required | Meaning |
|---|---|---|
| `--seats N` | yes | Seat count (`2` for the common two-seat workload; `4` remains supported by gorge and dirac) |
| `--decks DIR` | yes | Directory holding the pair's two deck lists (`deck-1.*` and `deck-2.*` in `.dck`, `.json`, or `.txt` form) |
| `--games G` | yes | Exact number of games to play (`0`: load card database and decks, write an empty digest file, exit 0 for the RSS floor) |
| `--seed-list FILE` | yes | Text file with one unsigned 64-bit integer seed per non-empty, non-`#` line; game `g` uses line `g mod len(seeds)` |
| `--digest FILE` | yes | Output path where the engine writes exactly `G` digest lines, one per game, in game order |
| `--start FILE` | optional | Scripted start file (JSON object, JSON array, or JSONL) giving opening hands, library orders, and first player |

Notes for corpus-backed binaries:

- Both `cmd/enginebench` (gorge) and `dirac/cmd/dpod` (dirac) honor the shared flag contract
  directly without requiring extra engine-specific flags when `--games`, `--seed-list`, or
  `--digest` is passed (they default to `--policy fixed`, keeping each driver's existing
  default seat count unless `--seats` is specified).
- Both read `GORGE_CARDS` from the environment if `--cards` is omitted (default `.cards`).
- Every process is invoked single-threaded (`GOMAXPROCS=1`) and pinned to a physical core
  with `taskset -c`.

### Stats line and the deck-check modes

- The last line a run writes to stdout is one JSON object with at least `games`, `turns` and
  `decisions` (each engine counts decisions its own way: compare them per engine only). The
  runner reads it to difference decisions between its G and 3G runs. `secs` (wall seconds of the
  play loop) or `cpu_s` (its CPU seconds), when present, is recorded as a self-timed cross-check.
- `--check --seats 2 --decks DIR` prints one `<deck stem>\t<card>\t<reason>` line per card the
  engine refuses and plays nothing (the gaussian and third-party drivers; dirac answers through
  `dpod -write`, gorge through its corpus).
- `--list-cards` prints the cards the engine plays (gaussian: `name, mana value, colour identity,
  types, supertypes`; third party: names), for the common deck builder.
- `--start` is used by parity and canonical perf runs (`--policy canon-fixed|canon-random|canon-heuristic`): gaussian deals `--start-out start.jsonl --facts-out facts.tsv` over the seed list and every other engine plays that deal from `--start start.jsonl` (with `--facts`/`-facts facts.tsv` for `canon-heuristic`; in legacy `--policy fixed` runs without `--start`, each engine shuffles its own way).

The two drivers outside this repository: gaussian's `crates/gx-bench/examples/xengine.rs`, and the
third-party engine's, kept in gaussian's `tools/xengine/third-party/xengine.rs` and built inside that
engine's checkout by `scripts/perf-compare-build.sh` (nothing of it is copied here).

### Seating rotation

- **Two seats (`--seats 2`, 20 starting life, no command zone):** game `g` alternates
  seating: even games seat `(deck 1, deck 2)`, odd games seat `(deck 2, deck 1)`.
- **Four seats (`--seats 4`, optional):** with 4 decks, seat `s` plays `(s + g) mod 4`;
  with 5+ decks, deck `(g / 4) mod N` sits out and the remaining four rotate by `g mod 4`.

## Fixed policy

To ensure all engines play comparable games, the primary policy is a fixed deterministic
policy with automatic mana payment enabled on every engine:

1. **Opening hands:** every seat keeps its opening hand (no mulligans).
2. **Card slot ordering:** every deck card receives a fixed post-deal slot
   `seat * 100 + position`, where `position` counts opening-hand cards (`0..h-1`)
   followed by library cards from top to bottom (`h..h+l-1`).
3. **Precombat main (active seat, empty stack):**
   - On the first precombat-main priority of the turn, play the lowest-slot land in hand;
     otherwise pass.
   - On subsequent precombat-main priority of the turn, pass (in optional 4-seat Commander
     runs, cast the commander if listed).
4. **Postcombat main (active seat, empty stack):**
   - Cast the lowest-slot castable spell (auto-paid).
   - Otherwise activate the first listed non-mana ability, at most 4 activations per turn per seat.
   - Otherwise pass.
5. **All other priority windows:** pass.
6. **Attackers:** declare every legal attacker at the lowest-numbered live opponent, ordered by
   lowest card slot.
7. **Blockers:** never block.
8. **Other choices (targets, modes, trigger order, generic choices):** select the first listed
   legal option.

## File formats

### Seed list (`--seed-list FILE`)

Plain text, one unsigned 64-bit decimal integer per line. Blank lines and lines starting
with `#` are ignored.

### Scripted start (`--start FILE`)

A JSON object, JSON array of objects, or newline-delimited JSON objects (JSONL):

```json
{
  "seed": 1,
  "first_player": 0,
  "seats": [
    {"hand": [0, 1, 2, 3, 4, 5, 6], "library": [7, 8, 9]},
    {"hand": [0, 1, 2, 3, 4, 5, 6], "library": [7, 8, 9]}
  ]
}
```

- `hand` and `library` contain 0-based indices into each seat's deck list (`library` is top-first).
- `first_player` is the 0-based seat that takes the first turn.
- If an entry's `seed` matches the current game's seed, that entry is selected; otherwise
  entry `g mod len(entries)` is used.

### Per-game digest (`--digest FILE`)

Strictly one tab-separated line per game (no header line), with 7 fields:

```text
<seed>\t<turns>\t<lands>\t<casts>\t<attackers>\t<life0>,<life1>\t<winner>
```

- `seed`: logical game seed from `--seed-list` (or `base + g`).
- `turns`: turns played in the game.
- `lands`: land plays performed.
- `casts`: spells cast.
- `attackers`: individual attacker declarations.
- `life0,life1`: final life totals in seat order (2 values for `--seats 2`, 4 for `--seats 4`).
- `winner`: winning seat index (`0..seats-1`), or `-1` for a draw, cap, or stall.

## Deck preparation (`scripts/perf-compare-decks.sh`)

```sh
scripts/perf-compare-decks.sh --out OUT_DIR [--seats 2] [--pair A|B] [--decks SRC_DIR] \
    [--cards .cards] [--dpod BIN] [--no-dpod] [--gaussian BIN] [--third-party BIN] [--refusals ENGINE=FILE]
```

- **Zero stand-ins:** every engine plays the identical, unmodified deck lists. There are no
  basic-land swaps and no partial-retention threshold.
- Default (`--seats 2`): stages gorge's existing published two-seat pair (labelled deck 1
  and deck 2; or up to 16 decks from `--decks SRC_DIR`, labelled in name order) under `OUT_DIR` (never into the repo
  tree and never under `/tmp`).
- Runs each configured engine's refusal check (`dpod -seats 2`, optional
  `--gaussian --check --seats 2 --decks DIR`, optional `--third-party --check --seats 2 --decks DIR`,
  plus any `--refusals ENGINE=FILE`).
- Prints per-engine refused-card counts per deck (`deck 1..K`), the surviving deck count and
  the survivors' labels.
- Drops any deck where any engine refuses any card (zero stand-ins).
- `--no-dpod` skips the whole dirac block (no `dpod` build, no `dirac.tsv`), so the check covers
  only the engines the run seats; the runner passes it when dirac is not an active engine.
- A failed four-seat `dpod -write` is one dirac refusal row (`deck` `pod`, card `-`) instead of an
  abort: gaussian and gorge are still checked, `report.json` is written with
  `pod_check_failed`, and the check exits 3.
- Fails unless **at least two decks survive**.
- Copies surviving decks unmodified into `OUT_DIR/decks/deck-1.{dck,json,txt}`..`deck-K.*`
  and writes `OUT_DIR/report.json`; the first two survivors also go to `OUT_DIR/pair/` (the
  runner's `--decks`).
- Passing `--seats 4` checks 4-seat decks under the same zero-stand-in rule.

## Common decks (`scripts/perf-compare-common-decks.py`)

No published two-seat list is fully supported by all four engines (gaussian refuses cards in every
one of gorge's pairs A and B and the burn list; the third party refuses cards in the burn list), and
the comparison takes no stand-ins. The builder makes five mono-colour 40-card decks (17 basics, 23
different nonland cards of mana value 1 to 4, never legendary, chosen by shape and (mana value, name)
order) from the cards gaussian compiles, the third party plays and gorge's corpus holds, then runs
the four-engine deck check over the published lists (deck 1 to 5) and the built decks (deck 6 to
10). Any card refused anywhere leaves the pool and the built decks are rebuilt, until they pass.
Output under `--out` only: `candidates/` (with `index.tsv`, labels and sources, no card names),
`check/` (`report.json`, `decks/`, and `pair/`: the first two survivors, the runner's `--decks`).

## Building (`scripts/perf-compare-build.sh`)

`--out BIN --gaussian DIR [--third-party DIR [--third-party-lto]]` stages `files/internal/xcanon/` into the gorge checkout, builds `enginebench` and `dpod` (`go build -trimpath`), builds gaussian's driver (release profile: fat LTO, one codegen unit), and (on the quarantine box) copies `crates/gx-oracle/src/{canon,trace}.rs` (plus `canon/*.rs`) and the adapter files into the third-party checkout before building it (`--third-party-lto` adds a fat-LTO binary), writing `BIN/manifest.json` and `BIN/env.sh`.

## Parity phase (`--parity`)

Passing `--parity` to `scripts/perf-compare.sh run` (default `--seats 4`, `fdc-common` decks) runs a parity phase before the timed rounds: the runner applies the chance filter (dropping any card reported by `--check` or the first parity pass as drawing a random result after the deal, replacing it with the deck's basic land, and stopping if any deck falls below 60% nonland cards), has gaussian deal `--start-out start.jsonl --facts-out facts.tsv`, runs every active engine in trace mode under `canon-fixed`, `canon-random`, and `canon-heuristic` (with `facts.tsv`), and invokes `tools/xengine/parity/parity.py compare` for each policy. The heuristic row compares gaussian, gorge, and dirac under `canon-heuristic`, where the first-divergence class `botview` names the bot-input fields that differ (the third-party engine is skipped for `canon-heuristic` until it has a bot view). The timed rounds then run each engine in perf mode (rolling digest only, no `--trace`) on the same start; a perf row is valid only when its `trace_hash` equals the parity run's for that engine and policy, else it is marked `different game` and omitted from comparisons. Measured outputs stay on the box and in the owner's results directory, never in this repository.

| Output (under `--out`) | Meaning |
|---|---|
| `start.jsonl` | Shared start deals written by gaussian (`--start-out`) for every other engine |
| `facts.tsv` | Static card facts written by gaussian (`--facts-out`) and read by gaussian, gorge, and dirac under `canon-heuristic` |
| `excluded.tsv` | Cards dropped by the chance filter (`deck`, `card`, `engine`, `reason`) |
| `parity/<engine>.fixed.trace` | Full `canon-fixed` parity trace per active engine |
| `parity/<engine>.random.trace` | Full `canon-random` parity trace per active engine |
| `parity/<engine>.heuristic.trace` | Full `canon-heuristic` parity trace for gaussian, gorge, and dirac |
| `parity-fixed.json` | `parity.py compare` output for `canon-fixed` (also embedded in `results.json["parity"]`) |
| `parity-random.json` | `parity.py compare` output for `canon-random` (also embedded in `results.json["parity"]`) |
| `parity-heuristic.json` | `parity.py compare` output for `canon-heuristic` (also embedded in `results.json["parity"]`) |
| `results.json` | Perf rounds and summaries (with per-row `trace_hash` and `status`), plus `parity` |

### Payment (`--payment own|follow|both`)

Which sources pay a locked cost is the player's choice (CR 106.4, 107.4, 601.2b, 601.2f-h, 605.3a), so two engines that pay the same cost differently are a policy difference, not a rules difference — and in an own-versus-own run they are the largest class of first difference. `--payment follow` compares the payment instead of its choice: each leader records every window it paid (gaussian `--pay-trace`, gorge `-pay-trace`, one `M` record per window) and each follower pays that record back (gaussian `--pay-follow`, gorge `-pay-follow`, `X follow <detail>` when it cannot). One direction is one `parity.py compare` — `gorge-lead`: gorge, dirac and gaussian-f; `gaussian-lead`: gaussian and gorge-f — and `both` adds the own pairs. Every pair in `parity-<policy>.json` carries its `direction`; each follower's `pay_policy_diff` (its own canonical pick was not the leader's) is summed in `results.json["parity"]["pay_policy_diff"]`, and a `payment` class in a followed pair is printed as a driver defect (the follower failed to report a follow gap). `--batch-games N` plays the seed list N seeds per invocation and sums the batches, so one invocation stays inside ten minutes with one game process at a time. `--payment own` is the default: no flag reaches an engine and every earlier number still compares.

Report-only, from the same `M` records (XPAY5): each side also computes the set of sources its
window offered at the window's first pose, the leader writes it as an optional trailing
`offer=RRRR:t,…` field, and each follower compares the two. A difference is `pay_offer_diff` — a
statistic, never an `X` and never a class — and the first 20 of a policy are written to
`parity-<policy>.offer.tsv` with their `g k seat` keys. A source only one side offers is a real
finding (a summoning-sick `{T}` ability, CR 302.6; mana whose restriction forbids this spell,
CR 106.6) or a usefulness-filter difference; gorge records no set for a payment it settles from an
offered plan, which shows plans rather than sources.

## Running and reporting (`scripts/perf-compare.sh`)

1. `scripts/perf-compare.sh check` prints CPU model, physical core count, kernel and
   `load1_per_core`, and exits 1 unless `load1_per_core < 0.1` and no other process of this user
   is above 5% CPU.
2. `scripts/perf-compare.sh run --out DIR --decks PAIR_DIR [--rounds 6] [--target-secs 3]
   [--sweep "1 8 all"] [--instructions auto|perf|none] [--manifest BIN/manifest.json] name=path...`
   runs `check` first (no override), then `scripts/perf-compare-run.py`: per engine a 0-game run
   (memory floor) and a warm run that sizes its game count G (about `--target-secs` of play); then
   R rounds in rotated engine order, each running G and 3G games pinned to one physical core
   (`taskset`, `GOMAXPROCS=1`) under `perf stat -e instructions:u` where the PMU allows it. A
   round's figures are the 3G-minus-G differences over 2G games, so start-up and card loading
   cancel: wall ns per game, per decision and per turn (monotonic clock around the process), CPU
   ns per game (`wait4`), instructions per game and per decision, turns and decisions per game.
   Each is summarised over the rounds as median, mean, standard deviation, coefficient of
   variation, min and max. Determinism: every run's digest equals the first run's on the games
   they share. Last, the core sweep (N pinned copies at once). Everything is one file,
   `DIR/results.json` (schema `perf-compare/2`), never under `/tmp`.
3. `scripts/perf-compare.sh report --out DIR` prints the Markdown tables and digest agreement.

The fresh-box runbook (archives of the local branches, toolchains, builds, deck check, run, copy
out) is gaussian's `tools/xengine/runbook.md`.

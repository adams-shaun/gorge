#!/usr/bin/env bash
# perf-compare-check-test.sh: unit tests for scripts/perf-compare.sh `check`,
# `run` refusal of test hooks, and `report` Markdown/digest output.
#
# IMPORTANT: Numbers collected on a loaded machine are not valid benchmark
# results. This test uses synthetic load/process files via test-only env vars
# and writes temporary fixtures under --out (never under /tmp).
#
# Usage:
#   scripts/perf-compare-check-test.sh --out DIR

set -euo pipefail

REPO=$(cd "$(dirname "$0")/.." && pwd)
SCRIPT="$REPO/scripts/perf-compare.sh"

die() {
	printf 'perf-compare-check-test: FAIL: %s\n' "$*" >&2
	exit 1
}

out_dir=""
while [[ $# -gt 0 ]]; do
	case "$1" in
		--out)
			[[ $# -ge 2 ]] || die "--out requires a directory"
			out_dir=$2
			shift 2
			;;
		*)
			die "unknown argument: $1"
			;;
	esac
done

[[ -n "$out_dir" ]] || die "--out DIR is required (never /tmp)"
out_abs=$(realpath -m "$out_dir")
case "$out_abs" in
	/tmp|/tmp/*)
		die "--out must never be under /tmp (got $out_abs)"
		;;
esac

mkdir -p "$out_abs"
me=$(id -un)

# 1. Synthetic high load1/core must cause `check` to exit 1.
high_load="$out_abs/load-high.txt"
quiet_ps="$out_abs/ps-quiet.txt"
printf '99.90 50.00 25.00 10/500 12345\n' > "$high_load"
printf '1 0 root 0.0 systemd\n' > "$quiet_ps"

if PERF_COMPARE_TEST_LOADAVG="$high_load" PERF_COMPARE_TEST_PS="$quiet_ps" "$SCRIPT" check >"$out_abs/t1.out" 2>"$out_abs/t1.err"; then
	die "check accepted high synthetic load1"
fi
grep -q 'load1_per_core:' "$out_abs/t1.out" || die "check output missing load1_per_core"
grep -q 'cpu_model:' "$out_abs/t1.out" || die "check output missing cpu_model"
grep -q 'physical_cores:' "$out_abs/t1.out" || die "check output missing physical_cores"
grep -q 'kernel:' "$out_abs/t1.out" || die "check output missing kernel"

# 2. Synthetic busy process of this user (> 5% CPU) must cause `check` to exit 1
# even when load1 is 0.00.
low_load="$out_abs/load-low.txt"
busy_ps="$out_abs/ps-busy.txt"
printf '0.00 0.00 0.00 1/200 12345\n' > "$low_load"
printf '999999 1 %s 12.5 worker\n' "$me" > "$busy_ps"

if PERF_COMPARE_TEST_LOADAVG="$low_load" PERF_COMPARE_TEST_PS="$busy_ps" "$SCRIPT" check >"$out_abs/t2.out" 2>"$out_abs/t2.err"; then
	die "check accepted busy user process (> 5% CPU)"
fi
grep -q 'pid=999999' "$out_abs/t2.err" || die "check stderr did not name busy process"

# 3. Quiet synthetic load + quiet process list must exit 0 and print QUIET.
PERF_COMPARE_TEST_LOADAVG="$low_load" PERF_COMPARE_TEST_PS="$quiet_ps" "$SCRIPT" check >"$out_abs/t3.out" 2>"$out_abs/t3.err" ||
	die "check rejected quiet synthetic state: $(cat "$out_abs/t3.err")"
grep -q 'status: QUIET' "$out_abs/t3.out" || die "quiet check missing status: QUIET"

# 4. `run` must unconditionally refuse when test load hooks are set (no override).
if PERF_COMPARE_TEST_LOADAVG="$low_load" PERF_COMPARE_TEST_PS="$quiet_ps" \
	"$SCRIPT" run --out "$out_abs/run-out" --decks "$out_abs" gorge=/bin/true >"$out_abs/t4.out" 2>"$out_abs/t4.err"; then
	die "run accepted test load hooks"
fi

# 5. `report` parses results.json and 2-seat digest files, printing Markdown stats
# and first divergence per engine pair.
mkdir -p "$out_abs/rep/digests"
cat > "$out_abs/rep/digests/r0-gorge-g.tsv" <<'EOF'
1	12	10	14	18	0,14	1
2	15	12	19	22	10,0	0
EOF
cat > "$out_abs/rep/digests/r0-dirac-g.tsv" <<'EOF'
1	12	10	14	18	0,14	1
2	16	12	20	22	10,0	0
EOF
python3 -I - "$out_abs/rep" <<'PY'
import json, os, sys
d = sys.argv[1]
def s(med):
    return {"median": med, "mean": med, "stdev": 0.0, "cv": 0.0, "min": med, "max": med, "n": 2}
summ = lambda ns: {
    "wall_ns_per_game": s(ns), "wall_ns_per_decision": s(ns / 300), "wall_ns_per_turn": s(ns / 13),
    "cpu_ns_per_game": s(ns), "instructions_per_game": s(ns * 4), "instructions_per_decision": s(ns / 75),
    "turns_per_game": s(13.0), "decisions_per_game": s(300.0), "self_ns_per_game": s(ns),
    "peak_rss_kb": 122880, "floor_rss_kb": 102400, "deterministic": True, "all_rounds_quiet": True, "games_g": 2,
}
doc = {
    "schema": "perf-compare/2",
    "warning": "Numbers collected on a loaded machine are not valid benchmark results.",
    "host": {"cpu_model": "synthetic", "physical_cores": 16, "kernel": "6.0.0", "load1_before": 0.05,
             "load1_after": 0.06, "pinned_core": 15, "instructions": True, "instructions_note": "synthetic"},
    "config": {"decks": {"deck-1.txt": "0", "deck-2.txt": "0"}, "seats": 2, "rounds": 2,
               "games_g": {"gorge": 2, "dirac": 2}},
    "summary": {"gorge": summ(250000.0), "dirac": summ(12000.0)},
    "sweep": [{"engine": "gorge", "cores": 1, "aggregate_games_per_s": 4.1, "per_core_games_per_s": 4.1, "deterministic": True}],
    "digests": {"gorge": os.path.join(d, "digests", "r0-gorge-g.tsv"), "dirac": os.path.join(d, "digests", "r0-dirac-g.tsv")},
}
json.dump(doc, open(os.path.join(d, "results.json"), "w"), indent=1)
PY

"$SCRIPT" report --out "$out_abs/rep" >"$out_abs/t5.out" 2>"$out_abs/t5.err" ||
	die "report failed: $(cat "$out_abs/t5.err")"
grep -q '| gorge |' "$out_abs/t5.out" || die "report missing gorge row"
grep -q '| dirac |' "$out_abs/t5.out" || die "report missing dirac row"
grep -q 'All-engine identical games:\*\* 1/2 (50.0%)' "$out_abs/t5.out" || die "report missing identical share"
grep -q 'game 1 (seed 2)' "$out_abs/t5.out" || die "report missing first divergence"

printf 'perf-compare-check-test: PASS (5/5 checks)\n'

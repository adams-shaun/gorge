#!/usr/bin/env bash
# perf-compare.sh: cross-engine two-seat throughput harness (four-seat rows
# stay out until the third-party engine can seat four; --seats 4 remains supported where
# available).
#
# IMPORTANT: Numbers collected on a loaded machine are not valid benchmark
# results. Subcommand `run` executes `check` first and has no override flag.
#
# Subcommands:
#   check
#       Print CPU model, physical core count, kernel, and load1 per core.
#       Exits 1 unless load1/core < 0.1 and no process of this user other than
#       the shell is above 5% CPU (checked via `ps -eo`).
#
#   run --out DIR --decks DIR [--seats 2|4] [--parity] [--parity-only] [--dry-run]
#       [--parity-games N] [--parity-py PATH] [--seed-list FILE] [--trace-verbose]
#       [--perf-policies "canon-fixed canon-random"] [--rounds 6] [--target-secs 3]
#       [--core N] [--sweep "1 8 all"] [--instructions auto|perf|none]
#       [--manifest FILE] name=path [name=path ...]
#       Runs `check` (no override), then scripts/perf-compare-run.py. With
#       --parity (default --seats 4), runs a parity phase first (gaussian deals
#       start.jsonl and facts.tsv after the chance filter, each engine writes
#       canon-fixed, canon-random, and canon-heuristic traces with third-party
#       skipped for canon-heuristic, and parity.py compares), then runs timed perf rounds on
#       the same start (rows are valid only when their trace_hash matches the
#       parity run's). Otherwise runs per-engine 0-game floor, warm sizing, R
#       rotated rounds of G and 3G games pinned to one core (GOMAXPROCS=1) under
#       `perf stat -e instructions:u` differenced over 2G, and core sweep. One
#       results file: DIR/results.json (never under /tmp).
#
#   report --in RESULTS_JSON | --out DIR
#       Print the results as a Markdown table, plus digest agreement.
#
# Shared engine binary contract:
#   --seats N --decks DIR --games G --seed-list FILE --digest FILE, and a last
#   stdout line that is a JSON object with games, turns and decisions.
#   See docs/site/performance/perf-compare.md.

set -euo pipefail

die() {
	printf 'perf-compare: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat >&2 <<'EOF'
Usage:
  perf-compare.sh check
  perf-compare.sh run --out DIR --decks DIR [--seats 2|4] [--parity] [--parity-only] [--parity-games N] [--rounds R] [--target-secs S] [--sweep "1 8 all"] [--instructions auto|perf|none] name=path ...
  perf-compare.sh report [--in FILE | --out DIR]
EOF
	exit 2
}

cpu_model() {
	local model
	model=$(awk -F: '/^model name[[:space:]]*:/ { gsub(/^[[:space:]]+/, "", $2); print $2; exit }' /proc/cpuinfo 2>/dev/null || true)
	if [[ -z "$model" ]]; then
		model=$(lscpu 2>/dev/null | awk -F: '/^Model name:/ { gsub(/^[[:space:]]+/, "", $2); print $2; exit }' || true)
	fi
	if [[ -z "$model" ]]; then
		model="unknown"
	fi
	printf '%s\n' "$model"
}

# physical_cores prints one logical CPU ID per physical core (avoiding SMT siblings),
# one per line, sorted by (socket, core, cpu).
physical_cores() {
	local lines
	if command -v lscpu >/dev/null 2>&1; then
		lines=$(lscpu -p=CPU,CORE,SOCKET 2>/dev/null | grep -v '^#' || true)
		if [[ -n "$lines" ]]; then
			printf '%s\n' "$lines" | awk -F, '
				{
					key = $3 ":" $2
					if (!(key in seen) || ($1 + 0) < (seen[key] + 0)) {
						seen[key] = $1
					}
				}
				END {
					for (k in seen) print seen[k]
				}
			' | sort -n
			return 0
		fi
	fi
	local n
	n=$(nproc 2>/dev/null || printf '1\n')
	seq 0 $((n - 1))
}

cmd_check() {
	local model kernel cores_list phys_cores load_file load1 ps_file me
	model=$(cpu_model)
	kernel=$(uname -r)
	cores_list=$(physical_cores)
	phys_cores=$(printf '%s\n' "$cores_list" | grep -c '^[0-9]' || printf '1')
	if [[ "$phys_cores" -lt 1 ]]; then
		phys_cores=1
	fi

	# Test-only synthetic load/process hooks (rejected unconditionally by `run`).
	load_file="${PERF_COMPARE_TEST_LOADAVG:-/proc/loadavg}"
	if [[ ! -r "$load_file" ]]; then
		die "cannot read loadavg file: $load_file"
	fi
	load1=$(awk '{ print $1; exit }' "$load_file")
	if [[ -z "$load1" ]]; then
		die "empty loadavg file: $load_file"
	fi

	me=$(id -un)
	ps_file="${PERF_COMPARE_TEST_PS:-}"

	local ps_data
	if [[ -n "$ps_file" ]]; then
		if [[ ! -r "$ps_file" ]]; then
			die "cannot read process file: $ps_file"
		fi
		ps_data=$(cat "$ps_file")
	else
		ps_data=$(ps -eo pid=,ppid=,user=,pcpu=,comm=)
	fi

	python3 -I -c '
import sys

model = sys.argv[1]
phys_cores = int(sys.argv[2])
kernel = sys.argv[3]
load1 = float(sys.argv[4])
me = sys.argv[5]
self_pid = int(sys.argv[6])
parent_pid = int(sys.argv[7])

load_per_core = load1 / phys_cores
print(f"cpu_model: {model}")
print(f"physical_cores: {phys_cores}")
print(f"kernel: {kernel}")
print(f"load1: {load1:.2f}")
print(f"load1_per_core: {load_per_core:.4f}")

rows = []
ppid_of = {}
for raw in sys.stdin:
    parts = raw.split(None, 4)
    if len(parts) < 5:
        continue
    try:
        pid = int(parts[0])
        ppid = int(parts[1])
        user = parts[2]
        pcpu = float(parts[3])
        comm = parts[4].strip()
    except ValueError:
        continue
    ppid_of[pid] = ppid
    rows.append((pid, ppid, user, pcpu, comm))

# Exclude this shell, its ancestors, and its direct children (the check pipeline itself).
exempt = {self_pid, parent_pid}
cur = parent_pid
for _ in range(32):
    nxt = ppid_of.get(cur)
    if not nxt or nxt in exempt:
        break
    exempt.add(nxt)
    cur = nxt

busy = []
for pid, ppid, user, pcpu, comm in rows:
    if user != me:
        continue
    if pid in exempt or ppid == self_pid:
        continue
    if pcpu > 5.0:
        busy.append((pid, pcpu, comm))

ok = True
if load_per_core >= 0.1:
    print(f"FAIL: load1_per_core {load_per_core:.4f} >= 0.1000 (machine is loaded; numbers are not valid results)", file=sys.stderr)
    ok = False
if busy:
    for pid, pcpu, comm in sorted(busy, key=lambda x: -x[1]):
        print(f"FAIL: user process pid={pid} comm={comm} cpu={pcpu:.1f}% > 5.0% (machine is busy; numbers are not valid results)", file=sys.stderr)
    ok = False

if not ok:
    sys.exit(1)
print("status: QUIET")
' "$model" "$phys_cores" "$kernel" "$load1" "$me" "$$" "$PPID" <<<"$ps_data"
}

validate_out_dir() {
	local out_dir=$1
	if [[ -z "$out_dir" ]]; then
		die "--out DIR is required"
	fi
	local abs
	abs=$(realpath -m "$out_dir")
	case "$abs" in
		/tmp|/tmp/*)
			die "--out must never be under /tmp (got $abs)"
			;;
	esac
}

cmd_run() {
	# Test hooks are strictly forbidden in `run`: there is NO override for quietness.
	if [[ -n "${PERF_COMPARE_TEST_LOADAVG:-}" || -n "${PERF_COMPARE_TEST_PS:-}" ]]; then
		die "test hooks cannot be used with run; there is no quietness override"
	fi
	local arg out_dir=""
	local -a rest=("$@")
	for ((arg = 0; arg < ${#rest[@]}; arg++)); do
		if [[ "${rest[$arg]}" == "--out" ]]; then
			out_dir=${rest[$((arg + 1))]:-}
		fi
	done
	validate_out_dir "$out_dir"
	command -v taskset >/dev/null 2>&1 || die "taskset is required"

	# Always verify machine quietness first; no override exists.
	local check_out
	check_out=$(cmd_check) || exit 1
	printf '%s\n' "$check_out"
	exec python3 -I "$(dirname "$0")/perf-compare-run.py" run --check "$check_out" "$@"
}

cmd_report() {
	exec python3 -I "$(dirname "$0")/perf-compare-run.py" report "$@"
}

main() {
	[[ $# -ge 1 ]] || usage
	local sub=$1
	shift
	case "$sub" in
		check)
			cmd_check "$@"
			;;
		run)
			cmd_run "$@"
			;;
		report)
			cmd_report "$@"
			;;
		-h|--help|help)
			usage
			;;
		*)
			die "unknown subcommand: $sub"
			;;
	esac
}

main "$@"

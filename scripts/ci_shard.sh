#!/usr/bin/env bash
# ci_shard.sh <index|pkgs> <count> -- print the Go packages CI shard <index> of
# <count> runs, one per line (<index> is 0-based); `pkgs` prints the whole test
# package list before any split entry.
#
# Shards are balanced on measured time: scripts/ci-pkg-times.tsv holds each package's seconds from a CI run
# (scripts/ci-pkg-times.sh <run-id> refreshes it). A shard's cost is the wall its go test calls take, and the
# largest single call sets a floor the rest cannot parallelize past on the runner:
#   cost = largest_entry + (load - largest_entry) / PARALLEL
# PARALLEL is 3: the runner has 4 vCPUs, the largest call (a solo `go test`) holds one for its duration, and the
# shard's other packages share the remaining three. This is the model that tracks the measured shard walls: over
# 66 shard-runs (11 green 11-28 merge-queue batches) it correlates at 0.90 with the wall, against 0.0 for summed
# package time -- which is equal by construction and so could not see the largest-call floor that made shard 0,
# holder of engine/rules' ~135 s whole call, the pole. Packages go heaviest first to the shard with the lowest
# resulting cost; ties go to fewer entries (then lower index, then import path). A 0 s package costs only a
# process launch, not CPU, so it goes to the fewest-entry shard even when projected costs differ. A package with
# no measurement weighs DEFAULT_WEIGHT seconds. The split is deterministic on every runner.
#
# `ci_shard.sh all <count>` prints every entry with its shard, and scripts/
# ci-shard-check.sh (a step in ci.yml's prepare job) asserts every package in
# `pkgs` lands on exactly one shard and none is dropped or invented.
set -euo pipefail
idx=${1:?usage: ci_shard.sh <index|all|pkgs> <count>}
count=${2:?usage: ci_shard.sh <index|all|pkgs> <count>}
times=$(dirname "$0")/ci-pkg-times.tsv

# Experimental, benchmark, training-tool, fuzz and external-adapter packages,
# plus box-calibrated measurement ratchets (corpusheap's heap ceilings are
# tuned to the maintainers' machine and fail on a GitHub runner). PRs and pushes skip
# them; the nightly run sets CI_FULL=1 and runs everything. `go vet ./...` in
# the lint job still compiles every one of them, so a build break is caught.
EXCLUDE='^github\.com/adams-shaun/gorge/(cmd/(cardfuzz|mtgsim|enginebench|keywordbench)|bots/spellbench(/.*)?|internal/corpusheap|testkit/bench)$'

# dirac's oracle is a full lockstep suite, run on its own before a merge to main.
pkgs=$(go list ./... | grep -v '/dirac/oracle$')
if [ "${CI_FULL:-0}" != 1 ]; then
	pkgs=$(printf '%s\n' "$pkgs" | grep -Ev "$EXCLUDE")
fi
# `pkgs` prints the test packages before any split entry is added; ci.yml's
# ci-shard-check.sh compares the `all` placement of every entry against it.
if [ "${idx:-}" = pkgs ]; then printf '%s\n' "$pkgs"; exit 0; fi
# A package in ci-splits.tsv is one entry per row: the package, run minus every row's regex, and <package>#<label>
# (label defaults to A), the row's regex (ci.yml's test step). engine/rules has three rows (four groups; 11-27).
# Whole, engine/rules (242-269 s) and testkit/conformance (239 s) were the slowest shards' floors.
while IFS=$'\t' read -r sp _ label; do
	case $sp in '' | '#'*) continue ;; esac
	label=${label:-A}
	if printf '%s\n' "$pkgs" | grep -qx "$sp"; then pkgs=$(printf '%s\n' "$pkgs" "$sp#$label"); fi
done <"$(dirname "$0")/ci-splits.tsv"

printf '%s\n' "$pkgs" | awk -F'\t' -v idx="$idx" -v count="$count" -v def="${DEFAULT_WEIGHT:-3}" '
	FNR == NR { if ($0 !~ /^#/ && NF >= 2) w[$1] = $2; next }
	{ n++; p[n] = $0; wt[n] = ($0 in w) ? w[$0] + 0 : def }
	END {
		for (i = 1; i <= n; i++) o[i] = i
		for (i = 2; i <= n; i++) { k = o[i]; j = i - 1
			while (j >= 1 && (wt[o[j]] < wt[k] || (wt[o[j]] == wt[k] && p[o[j]] > p[k]))) { o[j + 1] = o[j]; j-- }
			o[j + 1] = k }
		par = 3
		for (s = 0; s < count; s++) { load[s] = 0; mx[s] = 0; cnt[s] = 0 }
		for (i = 1; i <= n; i++) { k = o[i]; b = 0; bc = 0
			# Cost = the largest single call in the shard (a `go test` that cannot split) plus its remaining
			# packages sharing `par` cores, per the header. Put each entry where the resulting cost is
			# lowest: this gives the shard pinned by the largest call less parallel work, instead of
			# filling every shard to the same summed time (which cannot lower the shard the big call
			# sets). A 0 s package costs only a process launch, not CPU, so place it on the shard with
			# the fewest entries even when projected costs differ (11-27: comparing cost first made the
			# unique lightest shard collect 64 entries against 21 on the rest); on a tie it takes the
			# lower cost. Ties elsewhere go to the fewest entries, then the lower index.
			for (s = 0; s < count; s++) {
				nm = (mx[s] > wt[k]) ? mx[s] : wt[k]
				c = nm + (load[s] + wt[k] - nm) / par
				if (s == 0) { b = 0; bc = c }
				else if (wt[k] == 0) {
					if (cnt[s] < cnt[b] || (cnt[s] == cnt[b] && c < bc)) { b = s; bc = c }
				} else if (c < bc || (c == bc && cnt[s] < cnt[b])) { b = s; bc = c }
			}
			load[b] += wt[k]; if (wt[k] > mx[b]) mx[b] = wt[k]; cnt[b]++; sh[k] = b }
		for (i = 1; i <= n; i++) {
			if (idx == "all") print sh[i], p[i]
			else if (sh[i] == idx) print p[i]
		}
	}' "$times" -

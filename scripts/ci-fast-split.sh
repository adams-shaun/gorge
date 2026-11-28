#!/usr/bin/env bash
# ci-fast-split.sh <a|b> [listfile]: print half <a|b> of the selected Go packages read from <listfile> (or stdin,
# when the argument is absent or "-"), balancing the two halves on measured `go test -short` cost.
#
# ci-fast.sh runs the pull request's selected packages as two `go test` calls side by side (S4d), each GOFLAGS -p=4,
# so eight packages build and run at once instead of four. The two halves used to be round-robin (odd/even lines),
# which ignores cost: on run 46176124793 that put ./dirac (64 s under -short) and ./dirac/shadow (57 s) in the
# heavier half together with ./server/gorged (25 s), ./draft/eventhost (23 s) and ./engine/effects (20 s), 293 s of
# package time against the other half's 202 s — and the heavier half sets the step's wall. This placement is a
# longest-processing-time-first greedy on scripts/ci-fast-times.tsv: the heaviest package goes to the lighter half,
# ties by path, so the two heaviest land apart and the loads meet (250 s / 250 s on that run, a 15% cut in the pole).
#
# The placement is deterministic: both ci-fast.sh calls for one job (the --precompile build and the test run) read
# the same table and the same selection, so they hand the two `go test` calls identical halves. Every package of the
# input appears in exactly one half; nothing is dropped, added or reordered within a half.
#
# CI_FAST_TIMES overrides the table (tests), CI_FAST_DEFAULT_WEIGHT the weight of a package with no row (3 s: its
# process launch and the small work a fresh selection does not yet have a measurement for).
set -euo pipefail
half=${1:?usage: ci-fast-split.sh <a|b> [listfile]}
case $half in a | b) ;; *) echo "ci-fast-split: half must be a or b, not $half" >&2; exit 2 ;; esac
listfile=${2:--}
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
times=${CI_FAST_TIMES:-$here/ci-fast-times.tsv}
def=${CI_FAST_DEFAULT_WEIGHT:-3}
[ -r "$times" ] || times=/dev/null
exec awk -F'\t' -v half="$half" -v def="$def" '
	FNR == NR { if ($0 !~ /^#/ && NF >= 2) w[$1] = $2; next }
	NF == 0 { next }
	{ n++; p[n] = $0; wt[n] = ($0 in w) ? w[$0] + 0 : def }
	END {
		for (i = 1; i <= n; i++) o[i] = i
		# Heaviest first; equal weights by path, so the order does not depend on the selection order.
		for (i = 2; i <= n; i++) { k = o[i]; j = i - 1
			while (j >= 1 && (wt[o[j]] < wt[k] || (wt[o[j]] == wt[k] && p[o[j]] > p[k]))) { o[j + 1] = o[j]; j-- }
			o[j + 1] = k }
		la = 0; lb = 0
		for (i = 1; i <= n; i++) { k = o[i]
			if (la <= lb) { s[k] = "a"; la += wt[k] } else { s[k] = "b"; lb += wt[k] } }
		for (i = 1; i <= n; i++) if (s[i] == half) print p[i]
	}' "$times" "$listfile"

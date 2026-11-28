#!/usr/bin/env bash
# dirac-evidence.sh <out>: play the evidence corpus in lockstep and write one verdict,
# coverage and reach file per run under <out>. Exit 0 when every run passes
# kfuzz -absolute, then scripts/dirac-first-refusals.py evidence <out> writes the lists.
#
#   the corpus  fdn, blb, pauper and hosted-cmdr real decks, one synthetic pool per Standard list and per draft
#               pool (dirac/cardset/draftpools.txt, dr-<code>), and one
#               focus pool per list in dirac/support/focus (fx-<set>: std-<set> dealt around
#               the cards that list names, kfuzz -focus); 1500 pairs each, seed 1, the random policy
#   the forms   surfaces autopay and full, mulligans 0 and 1
#   hosted-cmdr gorged's hosted Commander decks, played 2-seat as -kernel hosted-cmdr from
#               <pools>/hosted-cmdr, built from testkit/testutil/decks' format-commander decks
#               (refused copies replaced by basics, a deck with a refused commander left out):
#               python3 dirac/oracle/pools/decks.py --set HOSTED-CMDR --from-decks <those decks, each
#               copy's "name" set to its file stem> --deck-size 100 --max-refused 100 --allow-unverified
#               --label sim <pools>/hosted-cmdr;
#               the tree dirac/oracle/pools.go pins is a second pass over the previously pinned 17-deck
#               tree (digest 6f3ab46d..., the committed slice before the swap), not over a fresh run of
#               the command above, whose input decks have moved since: decks.py --from-decks
#               <that tree>/decks, the same other flags, and one --also-refuse for each card that kept
#               four-seat pods refused-pair: "Archangel of Tithes", "Ashaya, Soul of the Wild",
#               "Cabal Therapy", "Glacial Chasm", "Incubation Druid", "Lion's Eye Diamond", "Propaganda", "Six";
#               a later re-pin is decks.py --from-decks <the committed slice>/decks, the same other
#               flags, plus --four-seat (a card the kernel plays at two seats only stalls its pods)
#   fdc-gaps   dirac/support/pools/fdc-gaps: four committed 50-card decks holding the five Foundations
#               Commander cards the fdc-gaps lowerings add, played 2-seat as -kernel fdn -set cmd5
#               (its verdict line reads cmd5:, see run_kernel in scripts/dirac-first-refusals.py)
#   the pods    a run named pod-<pool> (POOLS="pod-cmd5 pod-edh") plays <pool>'s decks as
#               four-seat pods, PODS pods (one game each, 0: 1500) cut to CMD_MINI cards (0: the
#               full decks; unset: 60) under the POD_POLICY kfuzz -policy (unset: random): its
#               -evidence rows carry the seat count, which scripts/dirac-first-refusals.py
#               evidence --pools pod-<pool> copies into dirac/support/evidence, and its
#               evidence-games row carries the clean pod games; a pod run writes no coverage,
#               so it names no card's plays
#   POD_POOL_ROOT a directory of pool trees outside the repository, one <set>/ each (decks/ and pool.tsv,
#               dirac/oracle/pools/decks.py ... --four-seat --label decksample <tree>): a run pod-<set>
#               whose $POD_POOL_ROOT/<set>/pool.tsv exists plays -kernel fdn -set <set> -decks <tree>/decks
#               -pool <tree>/pool.tsv -seats 4 with the pod flags above (the deck sample's dsv1-<bracket>
#               sets, whose decks are never committed); unset, every run's command line is unchanged
#
# POOLS, SURFACES and MULLIGANS narrow a run, and only the named runs' files change.
# PLAY_REFUSED=1 plays the refused cards too; GATE_SLICE=1 plays a deck pool's supported cards
# only, as the gate does. WORKERS is games in parallel.
# The caller caps the process, for example:
#   systemd-run --user --scope -q -p MemoryMax=16G -p CPUQuota=800% env GOWORK=off GOMAXPROCS=8 GOMEMLIMIT=12GiB WORKERS=8 bash scripts/dirac-evidence.sh /tmp/evidence
set -uo pipefail
out=${1:?usage: dirac-evidence.sh <out>}
top=$(git rev-parse --show-toplevel)
cd "$top" || exit 2
mkdir -p "$out"
out=$(readlink -f "$out")
export GOWORK=off

make dirac-tables >"$out/tables.log" 2>&1 || { tail -5 "$out/tables.log"; exit 2; }
go build -trimpath -o "$out/kfuzz" ./dirac/oracle/cmd/kfuzz || exit 2

if [ -n "${POOLS:-}" ]; then
	pools=$POOLS
else
	pools="fdn blb pauper hosted-cmdr $("$out/kfuzz" -list-synth | grep -E '^(std|dr)-' | tr '\n' ' ')"
	for f in dirac/support/focus/fx-*.txt; do [ -e "$f" ] && pools="$pools $(basename "$f" .txt)"; done
	pools="$pools fdc-gaps"
fi
surfaces=${SURFACES:-autopay full}
mulligans=${MULLIGANS:-0 1}
workers=${WORKERS:-4}

fail=0
for pool in $pools; do
	case $pool in
	std-* | dr-* | tail-*) what=(-synth "$pool") ;;
	fx-*) what=(-synth "std-${pool#fx-}" -focus "$top/dirac/support/focus/$pool.txt") ;;
	pod-*)
		what=(-kernel "${pool#pod-}" -seats 4 -pods "${PODS:-1500}")
		# a pool tree outside the repository (the deck sample's brackets): its own set, decks and pool.tsv
		if [ -n "${POD_POOL_ROOT:-}" ] && [ -e "$POD_POOL_ROOT/${pool#pod-}/pool.tsv" ]; then
			what=(-kernel fdn -set "${pool#pod-}" -decks "$POD_POOL_ROOT/${pool#pod-}/decks"
				-pool "$POD_POOL_ROOT/${pool#pod-}/pool.tsv" -seats 4 -pods "${PODS:-1500}")
		fi
		# CMD_MINI=0 plays the full decks: kfuzz refuses an explicit -cmd-mini 0
		[ "${CMD_MINI:-60}" = 0 ] || what+=(-cmd-mini "${CMD_MINI:-60}")
		[ -z "${POD_POLICY:-}" ] || what+=(-policy "$POD_POLICY")
		;;
	fdc-gaps) what=(-kernel fdn -set cmd5 -decks "$top/dirac/support/pools/fdc-gaps/decks" -allow-unverified) ;;
	*) what=(-kernel "$pool") ;;
	esac
	for surface in $surfaces; do
		for m in $mulligans; do
			run=$out/$pool.$surface.m$m
			extra=()
			case $pool in
			std-* | dr-* | tail-* | fx-*) extra=(-reach "$run.reach") ;;
			*) [ -n "${GATE_SLICE:-}" ] || extra=(-evidence "$run.evidence") ;;
			esac
			[ -n "${PLAY_REFUSED:-}" ] && extra+=(-play-refused)
			# a pod run writes no coverage or branches: kfuzz refuses them with -seats above 2
			case $pool in
			pod-*) measured=() ;;
			*) measured=(-coverage "$run.coverage" -branches "$run.branches") ;;
			esac
			"$out/kfuzz" "${what[@]}" -first-pair 0 -pairs 1500 -seed 1 -keep-going \
				-surface "$surface" -mulligans "$m" -shrink 0 -workers "$workers" -absolute \
				-implicates-all "${measured[@]}" -out "$run.repros" "${extra[@]}" >"$run.out" 2>&1
			rc=$?
			echo "$rc" >"$run.rc"
			if [ "$rc" != 0 ]; then
				fail=1
				echo "FAIL $pool $surface m$m: $(grep -m1 "^$pool: .* clean" "$run.out" || tail -1 "$run.out")"
			fi
		done
	done
done
[ "$fail" = 0 ] && echo "evidence corpus: every run passed"
exit "$fail"

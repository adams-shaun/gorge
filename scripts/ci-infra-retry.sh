#!/usr/bin/env bash
# ci-infra-retry.sh --log LOGFILE [--name LABEL] -- CMD [ARGS...]: run a CI step's command, and run it ONCE more when it
# died of an infrastructure fault (ci.yml's test shards and dirac-slices).
#
# The command's stdout and stderr are merged, shown live and written to LOGFILE. On a non-zero exit the log is
# classified: a test verdict in it (a failed test, a bad game) never retries; a build or compile verdict never retries
# either, unless it is a Go build-cache entry that vanished mid-build (the same class scripts/ci-retry-cache.sh
# retries), which emits those very lines and is retried once. Otherwise the first row of ci-infra-signatures.txt that
# matches a line of the log names the fault, LOGFILE moves to LOGFILE.1 and the command runs again, its exit code being
# this script's. No match: the command's own exit code. LABEL defaults to the command's first word. CI_INFRA_RETRY=0
# turns the retry off. Usage error: exit 2.
#
# LC_ALL=C is set on the classifying commands only, so the wrapped command keeps the caller's environment.
set -uo pipefail

usage() {
	echo "usage: ci-infra-retry.sh --log LOGFILE [--name LABEL] -- CMD [ARGS...]" >&2
	exit 2
}

log= name= sep=
while [ $# -gt 0 ]; do
	case $1 in
	--log) [ $# -ge 2 ] || usage; log=$2; shift 2 ;;
	--name) [ $# -ge 2 ] || usage; name=$2; shift 2 ;;
	--) sep=1; shift; break ;;
	*) usage ;;
	esac
done
if [ -z "$log" ] || [ -z "$sep" ] || [ $# -eq 0 ]; then usage; fi
name=${name:-$1}
signatures=$(dirname "$0")/ci-infra-signatures.txt
# The vanished-build-cache class, defined once (ci-infra-signatures.txt) and read here and by ci-retry-cache.sh.
cache_vanish_ere=$(LC_ALL=C awk -F'\t' '$1 == "cache-vanish" { print $2; exit }' "$signatures")

# attempt runs the command once into $log and returns the command's exit code, not tee's.
attempt() {
	"$@" 2>&1 | tee "$log"
	return "${PIPESTATUS[0]}"
}

# verdict: the log says a test failed or a game went bad, so a second run is never allowed.
verdict() {
	LC_ALL=C grep -E -q -e '^--- FAIL: ' -e $'^bad-game\t' "$log"
}

# build_verdict: the log reports a build or compile failure. A vanished Go build-cache entry emits these same lines,
# so this forbids the retry only when the log carries no vanished-cache path (see the dispatch below).
build_verdict() {
	LC_ALL=C grep -E -q -e '\[build failed\]' -e '^[^ ]+\.go:[0-9]+:[0-9]+: ' "$log"
}

# cache_vanished: the log names a Go build-cache entry that vanished mid-build (the ci-retry-cache.sh class).
cache_vanished() {
	[ -n "$cache_vanish_ere" ] && LC_ALL=C grep -E -q "$cache_vanish_ere" "$log"
}

# signature prints the name of the first infrastructure fault the log matches; it fails when none does.
signature() {
	local sig re
	while IFS=$'\t' read -r sig re; do
		if LC_ALL=C grep -E -q -e "$re" "$log"; then
			printf '%s\n' "$sig"
			return 0
		fi
	done < <(LC_ALL=C awk -F'\t' '!/^#/ && $1 != "" && $2 != "" { print $1 "\t" $2 }' "$signatures")
	return 1
}

attempt "$@"
rc=$?
if [ "$rc" -eq 0 ] || [ "${CI_INFRA_RETRY:-1}" = 0 ] || verdict; then exit "$rc"; fi
# A build/compile verdict is the code's fault and final, unless the log names a vanished cache entry: then those
# lines are infra, and the cache-vanish signature below names it and grants the one retry. A genuine compile error
# carries no such path, so it still exits here without retrying.
if build_verdict && ! cache_vanished; then exit "$rc"; fi
if ! hit=$(signature); then exit "$rc"; fi

echo "::warning::ci-infra-retry: $name hit $hit (exit $rc); retrying once"
mv -f "$log" "$log.1"
attempt "$@"
rc=$?
echo "ci-infra-retry: $name attempt 2 exit $rc"
exit "$rc"

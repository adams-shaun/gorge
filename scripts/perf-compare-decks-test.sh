#!/usr/bin/env bash
# perf-compare-decks-test.sh: unit tests for scripts/perf-compare-decks.sh
# zero-stand-in rules (no basic-land swaps, no 60% threshold, drop any deck
# with a refused card, fail unless >= 2 decks survive, print per-engine counts),
# plus --no-dpod (dirac's block skipped) and a failed four-seat pod write (one
# dirac refusal row, report.json written, exit 3).
#
# IMPORTANT: Numbers collected on a loaded machine are not valid benchmark
# results. Writes fixtures strictly under --out (never under /tmp).
#
# Usage:
#   scripts/perf-compare-decks-test.sh --out DIR [--dpod BIN]

set -euo pipefail

REPO=$(cd "$(dirname "$0")/.." && pwd)
SCRIPT="$REPO/scripts/perf-compare-decks.sh"

die() {
	printf 'perf-compare-decks-test: FAIL: %s\n' "$*" >&2
	exit 1
}

out_dir=""
dpod_bin=""
while [[ $# -gt 0 ]]; do
	case "$1" in
		--out)
			[[ $# -ge 2 ]] || die "--out requires a directory"
			out_dir=$2
			shift 2
			;;
		--dpod)
			[[ $# -ge 2 ]] || die "--dpod requires a path"
			dpod_bin=$2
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

# Build dpod once for all sub-tests if not provided.
if [[ -z "$dpod_bin" ]]; then
	dpod_bin="$out_abs/dpod"
	(cd "$REPO" && go build -trimpath -o "$dpod_bin" ./dirac/cmd/dpod)
fi

# 1. Clean 2-seat pair A: both decks survive unmodified with zero stand-ins.
"$SCRIPT" --out "$out_abs/clean" --seats 2 --pair A --dpod "$dpod_bin" >"$out_abs/t1.out" 2>"$out_abs/t1.err" ||
	die "clean Pair A failed: $(cat "$out_abs/t1.err")"
grep -q 'deck 1: KEPT' "$out_abs/t1.out" || die "t1 missing deck 1 KEPT"
grep -q 'deck 2: KEPT' "$out_abs/t1.out" || die "t1 missing deck 2 KEPT"
grep -q 'surviving_decks: 2/2' "$out_abs/t1.out" || die "t1 missing surviving_decks: 2/2"
python3 -I - "$out_abs/clean/work/in/deck-1.json" "$out_abs/clean/decks/deck-1.json" "$out_abs/clean/report.json" <<'PY'
import json, sys
orig = json.load(open(sys.argv[1]))
kept = json.load(open(sys.argv[2]))
rep = json.load(open(sys.argv[3]))
assert orig["cards"] == kept["cards"], "clean deck was modified"
assert rep["zero_standins"] is True, "report missing zero_standins=true"
assert rep["surviving_decks"] == 2, f"unexpected surviving_decks: {rep['surviving_decks']}"
PY

# Dynamically pick one nonland card from staged deck-1 without naming any card
# in this script.
ref_file="$out_abs/synth-refusal.tsv"
python3 -I - "$out_abs/clean/work/in/deck-1.json" "$ref_file" <<'PY'
import json, sys
BASICS = {"Plains", "Island", "Swamp", "Mountain", "Forest", "Wastes"}
d = json.load(open(sys.argv[1]))
picked = next(c["name"] for c in d["cards"] if c["name"] not in BASICS)
with open(sys.argv[2], "w") as fh:
    fh.write(f"deck-1\t{picked}\tsynth\trefused\n")
PY

# 2. Single refused nonland card on deck 1 of a 2-deck pair must drop deck 1
# (no basic-land swap, no 60% threshold) and fail because only 1 deck survives.
if "$SCRIPT" --out "$out_abs/drop-fail" --seats 2 --pair A --dpod "$dpod_bin" \
	--refusals "synth=$ref_file" >"$out_abs/t2.out" 2>"$out_abs/t2.err"; then
	die "t2 should have failed when only 1 of 2 decks survived"
fi
grep -q 'deck 1: DROPPED' "$out_abs/t2.out" || die "t2 did not drop deck 1"
grep -q 'deck 2: KEPT' "$out_abs/t2.out" || die "t2 should have kept deck 2"
grep -q 'surviving_decks: 1/2' "$out_abs/t2.out" || die "t2 missing surviving_decks: 1/2"
grep -q 'synth=' "$out_abs/t2.out" || die "t2 missing per-engine count for synth"
[[ ! -f "$out_abs/drop-fail/decks/deck-2.json" ]] || die "t2 should only write 1 surviving deck"

# 3. Single refused nonland card on deck 1 of a 3-deck pool drops deck 1 and
# passes with decks 2 and 3 surviving unmodified (zero stand-ins).
pool3="$out_abs/pool3"
mkdir -p "$pool3"
python3 -I - "$REPO/cmd/enginebench/testdata/decks" "$pool3" <<'PY'
import glob, os, shutil, sys
dcks = sorted(glob.glob(os.path.join(sys.argv[1], "*.dck")))[:3]
assert len(dcks) == 3, f"expected >= 3 .dck files, got {len(dcks)}"
for i, p in enumerate(dcks, 1):
    shutil.copyfile(p, os.path.join(sys.argv[2], f"deck-{i}.dck"))
PY
# Pick a nonland card from pool3 deck-1.
ref_pool="$out_abs/synth-pool-refusal.tsv"
python3 -I - "$pool3/deck-1.dck" "$ref_pool" <<'PY'
import sys
BASICS = {"Plains", "Island", "Swamp", "Mountain", "Forest", "Wastes"}
picked = None
for raw in open(sys.argv[1]):
    line = raw.strip()
    if not line or line.startswith(("NAME:", "#", "[")):
        continue
    name = line.split(" ", 1)[1].strip()
    if name.startswith("[") and "]" in name:
        name = name.split("]", 1)[1].strip()
    if name not in BASICS:
        picked = name
        break
assert picked, "no nonland card found"
with open(sys.argv[2], "w") as fh:
    fh.write(f"deck-1\t{picked}\tsynth\trefused\n")
PY

"$SCRIPT" --out "$out_abs/drop-pass" --seats 2 --decks "$pool3" --dpod "$dpod_bin" \
	--refusals "synth=$ref_pool" >"$out_abs/t3.out" 2>"$out_abs/t3.err" ||
	die "t3 failed when 2 of 3 decks survived: $(cat "$out_abs/t3.err")"
grep -q 'deck 1: DROPPED' "$out_abs/t3.out" || die "t3 did not drop deck 1"
grep -q 'surviving_decks: 2/3' "$out_abs/t3.out" || die "t3 missing surviving_decks: 2/3"
python3 -I - "$out_abs/drop-pass/work/in/deck-2.json" "$out_abs/drop-pass/decks/deck-1.json" \
	"$out_abs/drop-pass/work/in/deck-3.json" "$out_abs/drop-pass/decks/deck-2.json" <<'PY'
import json, sys
assert json.load(open(sys.argv[1]))["cards"] == json.load(open(sys.argv[2]))["cards"], "surviving deck 2 was modified"
assert json.load(open(sys.argv[3]))["cards"] == json.load(open(sys.argv[4]))["cards"], "surviving deck 3 was modified"
PY

# 4. Refuses --out under /tmp.
if "$SCRIPT" --out /tmp/perf-compare-decks-forbidden --seats 2 --pair A --dpod "$dpod_bin" >/dev/null 2>&1; then
	die "t4 accepted --out under /tmp"
fi

# 5. Four-seat *-sub.txt fixture lists (invented names, 100 cards each) are staged
# unchanged into work/txt and work/in; a refusals file for one engine reports that deck.
sub4_in="$out_abs/sub4-in"
mkdir -p "$sub4_in"
python3 -I - "$sub4_in" <<'PY'
import json, os, sys

dst = sys.argv[1]
for idx, stem in enumerate(("001-sub", "002-sub"), 1):
    cmd = f"Standin Leader {idx}"
    cards = [{"count": 1, "name": cmd}] + [
        {"count": 1, "name": f"Standin Card {idx}-{k:02d}"} for k in range(1, 100)
    ]
    txt_lines = ["Commander\n", f"1 {cmd}\n", "\n", "Deck\n"] + [
        f"1 Standin Card {idx}-{k:02d}\n" for k in range(1, 100)
    ]
    with open(os.path.join(dst, f"{stem}.txt"), "w") as fh:
        fh.writelines(txt_lines)
    doc = {"name": stem, "format": "commander", "commander": cmd, "cards": cards}
    with open(os.path.join(dst, f"{stem}.json"), "w") as fh:
        json.dump(doc, fh, indent=2)
        fh.write("\n")
PY
sub4_ref="$out_abs/sub4-refusal.tsv"
printf 'deck-1\tStandin Card 1-01\tsynth\trefused\n' > "$sub4_ref"

"$SCRIPT" --out "$out_abs/sub4-out" --seats 4 --decks "$sub4_in" --dpod "$dpod_bin" \
	--refusals "synth=$sub4_ref" >"$out_abs/t5.out" 2>"$out_abs/t5.err" || true

[[ -f "$out_abs/sub4-out/report.json" ]] || die "t5 wrote no report.json: $(cat "$out_abs/t5.err")"
cmp -s "$sub4_in/001-sub.txt" "$out_abs/sub4-out/work/txt/deck-1.txt" ||
	die "t5 work/txt/deck-1.txt was modified (expected verbatim 001-sub.txt)"
cmp -s "$sub4_in/002-sub.txt" "$out_abs/sub4-out/work/txt/deck-2.txt" ||
	die "t5 work/txt/deck-2.txt was modified (expected verbatim 002-sub.txt)"
cmp -s "$sub4_in/001-sub.json" "$out_abs/sub4-out/work/in/deck-1.json" ||
	die "t5 work/in/deck-1.json was modified (expected verbatim 001-sub.json)"
cmp -s "$sub4_in/002-sub.json" "$out_abs/sub4-out/work/in/deck-2.json" ||
	die "t5 work/in/deck-2.json was modified (expected verbatim 002-sub.json)"
grep -q 'deck 1: DROPPED.*synth=1(nonland=1)' "$out_abs/t5.out" ||
	die "t5 did not report synth refusal on deck 1: $(cat "$out_abs/t5.out")"
python3 -I - "$out_abs/sub4-out/report.json" <<'PY'
import json, sys
rep = json.load(open(sys.argv[1]))
assert rep["seats"] == 4, f"expected seats=4, got {rep['seats']}"
assert rep["decks"][0]["status"] == "dropped", "deck 1 must be dropped"
assert rep["decks"][0]["per_engine"]["synth"]["refused_total"] == 1, "deck 1 synth count != 1"
assert rep["decks"][1]["per_engine"]["synth"]["refused_total"] == 0, "deck 2 synth count != 0"
PY

# 6. --no-dpod skips dirac's block entirely: no Go toolchain is needed, no dirac.tsv is
# written, and report.json covers only the engine the run actually seats.
nogo_bin="$out_abs/no-go-bin"
mkdir -p "$nogo_bin"
cat > "$nogo_bin/go" <<'SH'
#!/usr/bin/env bash
printf 'go must not run with --no-dpod\n' >&2
exit 1
SH
chmod +x "$nogo_bin/go"
if ! env PATH="$nogo_bin:$PATH" "$SCRIPT" --out "$out_abs/no-dpod" --seats 2 --pair A --no-dpod \
	>"$out_abs/t6.out" 2>"$out_abs/t6.err"; then
	die "t6 --no-dpod failed: $(cat "$out_abs/t6.err")"
fi
grep -q 'surviving_decks: 2/2' "$out_abs/t6.out" || die "t6 missing surviving_decks: 2/2"
[[ ! -f "$out_abs/no-dpod/work/refusals/dirac.tsv" ]] || die "t6 wrote a dirac.tsv with --no-dpod"
python3 -I - "$out_abs/no-dpod/report.json" <<'PY'
import json, sys
rep = json.load(open(sys.argv[1]))
assert rep["passed"] is True, "t6 deck check did not pass"
assert rep["engines"] == ["gorge"], f"t6 engines: {rep['engines']}"
assert all("dirac" not in d["per_engine"] for d in rep["decks"]), "t6 counted dirac"
PY

# 7. A failed four-seat dirac pod write is one refusal row, not an abort: gaussian and gorge
# are still checked, report.json is written with the dirac refusal, and the check exits 3.
pool4="$out_abs/pool4-in"
mkdir -p "$pool4"
python3 -I - "$pool4" <<'PY'
import json, os, sys

dst = sys.argv[1]
for idx, stem in enumerate(("001-sub", "002-sub", "003-sub", "004-sub"), 1):
    cmd = f"Standin Leader {idx}"
    cards = [{"count": 1, "name": cmd}] + [
        {"count": 1, "name": f"Standin Card {idx}-{k:02d}"} for k in range(1, 100)
    ]
    txt_lines = ["Commander\n", f"1 {cmd}\n", "\n", "Deck\n"] + [
        f"1 Standin Card {idx}-{k:02d}\n" for k in range(1, 100)
    ]
    with open(os.path.join(dst, f"{stem}.txt"), "w") as fh:
        fh.writelines(txt_lines)
    doc = {"name": stem, "format": "commander", "commander": cmd, "cards": cards}
    with open(os.path.join(dst, f"{stem}.json"), "w") as fh:
        json.dump(doc, fh, indent=2)
        fh.write("\n")
PY
mock_dpod="$out_abs/mock-dpod"
cat > "$mock_dpod" <<'SH'
#!/usr/bin/env python3
import os, sys
args = sys.argv[1:]
opts = {}
for i in range(0, len(args) - 1, 2):
    opts[args[i].lstrip("-")] = args[i + 1]
if "census-out" in opts:
    os.makedirs(opts["census-out"], exist_ok=True)
    with open(os.path.join(opts["census-out"], "blockers.tsv"), "w") as fh:
        fh.write("deck_id\tcard\tcopies\tcommander\tstatus\tclass\tclasses\treason\n")
    sys.exit(0)
print("mock dpod: 4-seat pod write refused", file=sys.stderr)
sys.exit(1)
SH
chmod +x "$mock_dpod"
t7_rc=0
"$SCRIPT" --out "$out_abs/pod-refusal" --seats 4 --decks "$pool4" --dpod "$mock_dpod" \
	>"$out_abs/t7.out" 2>"$out_abs/t7.err" || t7_rc=$?
[[ "$t7_rc" -eq 3 ]] || die "t7 expected exit 3, got $t7_rc: $(cat "$out_abs/t7.err")"
[[ -f "$out_abs/pod-refusal/report.json" ]] || die "t7 wrote no report.json: $(cat "$out_abs/t7.err")"
python3 -I - "$out_abs/pod-refusal/report.json" "$out_abs/pod-refusal/work/refusals/dirac.tsv" <<'PY'
import json, sys
rep = json.load(open(sys.argv[1]))
assert rep["pod_check_failed"] is True, "t7 report missing pod_check_failed"
assert rep["passed"] is False, "t7 report must not pass"
assert "dirac" in rep["engines"], f"t7 engines: {rep['engines']}"
rows = [ln for ln in open(sys.argv[2]).read().splitlines() if ln.strip()]
assert len(rows) == 1, rows
deck, card, eng, why = rows[0].split("\t")
assert (deck, card, eng) == ("pod", "-", "dirac"), rows[0]
assert "pod write refused" in why, why
PY

# 8. When census blockers leave fewer than 4 clean decks, 4-seat dpod -write is skipped:
# no synthetic pod/- refusal row is emitted and pod_check_failed stays false.
mock_dpod_census_drop="$out_abs/mock-dpod-census-drop"
cat > "$mock_dpod_census_drop" <<'SH'
#!/usr/bin/env python3
import os, sys
args = sys.argv[1:]
opts = {}
for i in range(0, len(args) - 1, 2):
    opts[args[i].lstrip("-")] = args[i + 1]
if "census-out" in opts:
    os.makedirs(opts["census-out"], exist_ok=True)
    with open(os.path.join(opts["census-out"], "blockers.tsv"), "w") as fh:
        fh.write("deck_id\tcard\tcopies\tcommander\tstatus\tclass\tclasses\treason\n")
        fh.write("deck-1\tStandin Card 1-01\t1\t0\tnot_lowered\tmock\tmock\tmock census blocker\n")
    sys.exit(0)
print("mock dpod: -write must not run when fewer than 4 census-clean decks remain", file=sys.stderr)
sys.exit(1)
SH
chmod +x "$mock_dpod_census_drop"
t8_rc=0
"$SCRIPT" --out "$out_abs/census-skip-write" --seats 4 --decks "$pool4" --dpod "$mock_dpod_census_drop" \
	>"$out_abs/t8.out" 2>"$out_abs/t8.err" || t8_rc=$?
[[ "$t8_rc" -ne 3 ]] || die "t8 must not exit 3 (dpod_failed=1) when <4 clean decks remain: $(cat "$out_abs/t8.err")"
[[ -f "$out_abs/census-skip-write/report.json" ]] || die "t8 wrote no report.json: $(cat "$out_abs/t8.err")"
python3 -I - "$out_abs/census-skip-write/report.json" "$out_abs/census-skip-write/work/refusals/dirac.tsv" <<'PY'
import json, sys
rep = json.load(open(sys.argv[1]))
assert rep["pod_check_failed"] is False, f"t8 pod_check_failed must be False: {rep}"
rows = [ln.split("\t") for ln in open(sys.argv[2]).read().splitlines() if ln.strip()]
assert len(rows) == 1, f"t8 unexpected dirac.tsv rows: {rows}"
assert rows[0][0] == "deck-1" and rows[0][1] == "Standin Card 1-01", rows[0]
assert not any(r[0] == "pod" and r[1] == "-" for r in rows), f"t8 emitted synthetic pod/- row: {rows}"
PY

# 9. When >= 4 census-clean decks remain in a 5-deck pool, only the clean decks are handed
# to 4-seat dpod -write (census-blocked decks are excluded).
pool5="$out_abs/pool5-in"
mkdir -p "$pool5"
python3 -I - "$pool5" <<'PY'
import json, os, sys

dst = sys.argv[1]
for idx, stem in enumerate(("001-sub", "002-sub", "003-sub", "004-sub", "005-sub"), 1):
    cmd = f"Standin Leader {idx}"
    cards = [{"count": 1, "name": cmd}] + [
        {"count": 1, "name": f"Standin Card {idx}-{k:02d}"} for k in range(1, 100)
    ]
    txt_lines = ["Commander\n", f"1 {cmd}\n", "\n", "Deck\n"] + [
        f"1 Standin Card {idx}-{k:02d}\n" for k in range(1, 100)
    ]
    with open(os.path.join(dst, f"{stem}.txt"), "w") as fh:
        fh.writelines(txt_lines)
    doc = {"name": stem, "format": "commander", "commander": cmd, "cards": cards}
    with open(os.path.join(dst, f"{stem}.json"), "w") as fh:
        json.dump(doc, fh, indent=2)
        fh.write("\n")
PY
t9_seen="$out_abs/t9-write-decks.txt"
mock_dpod_clean_only="$out_abs/mock-dpod-clean-only"
cat > "$mock_dpod_clean_only" <<'SH'
#!/usr/bin/env python3
import os, sys
args = sys.argv[1:]
opts = {}
for i in range(0, len(args) - 1, 2):
    opts[args[i].lstrip("-")] = args[i + 1]
if "census-out" in opts:
    os.makedirs(opts["census-out"], exist_ok=True)
    with open(os.path.join(opts["census-out"], "blockers.tsv"), "w") as fh:
        fh.write("deck_id\tcard\tcopies\tcommander\tstatus\tclass\tclasses\treason\n")
        fh.write("deck-1\tStandin Card 1-01\t1\t0\tnot_lowered\tmock\tmock\tmock census blocker\n")
    sys.exit(0)
seen = sorted(f for f in os.listdir(opts["decks"]) if f.endswith(".json"))
with open(os.environ["T9_SEEN"], "w") as fh:
    fh.write("\n".join(seen) + "\n")
os.makedirs(opts["write"], exist_ok=True)
with open(os.path.join(opts["write"], "substitutions.tsv"), "w") as fh:
    fh.write("deck\tcard\tcopies\treplacement\twhy\n")
sys.exit(0)
SH
chmod +x "$mock_dpod_clean_only"
T9_SEEN="$t9_seen" "$SCRIPT" --out "$out_abs/census-clean-write" --seats 4 --decks "$pool5" --dpod "$mock_dpod_clean_only" \
	>"$out_abs/t9.out" 2>"$out_abs/t9.err" || true
[[ -f "$t9_seen" ]] || die "t9 dpod -write did not run on 4 clean decks: $(cat "$out_abs/t9.err")"
python3 -I - "$t9_seen" "$out_abs/census-clean-write/report.json" <<'PY'
import json, sys
seen = [ln for ln in open(sys.argv[1]).read().splitlines() if ln.strip()]
assert seen == ["deck-2.json", "deck-3.json", "deck-4.json", "deck-5.json"], f"t9 handed wrong decks: {seen}"
rep = json.load(open(sys.argv[2]))
assert rep["pod_check_failed"] is False, f"t9 pod_check_failed must be False: {rep}"
PY

printf 'perf-compare-decks-test: PASS (9/9 checks)\n'

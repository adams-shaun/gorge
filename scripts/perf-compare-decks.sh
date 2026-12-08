#!/usr/bin/env bash
# perf-compare-decks.sh: verify and stage unmodified common deck lists across
# engines with ZERO stand-ins (no basic-land swaps, no retention threshold).
#
# Every engine plays the identical, unmodified deck lists. For each input deck
# (labelled deck 1..5), this script runs each configured engine's refusal check,
# prints per-engine refused-card counts per deck and how many decks survive,
# drops any deck with any refused card (zero stand-ins), and fails unless at
# least two decks survive.
#
# IMPORTANT: Numbers collected on a loaded machine are not valid benchmark
# results. Output is written strictly under --out (never into the repo tree and
# never under /tmp).
#
# Usage:
#   perf-compare-decks.sh --out DIR [--seats 2|4] [--pair A|B] [--decks DIR]
#       [--cards DIR] [--dpod BIN] [--no-dpod] [--gaussian BIN] [--third-party BIN]
#       [--refusals ENGINE=FILE]... [--min-decks 2]
#
# --decks DIR stages up to 16 lists (labelled deck 1..16, in name order).
# The first two survivors are also written as OUT/pair/deck-1.txt and
# deck-2.txt: the directory the runner (`perf-compare.sh run --decks`) seats.
# --no-dpod skips dirac's block entirely (no dpod build, no dirac.tsv): pass it
# when the run's engines do not include dirac, so the check covers only the
# active engines.

set -euo pipefail

REPO=$(cd "$(dirname "$0")/.." && pwd)

die() {
	printf 'perf-compare-decks: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat >&2 <<'EOF'
Usage:
  perf-compare-decks.sh --out DIR [--seats 2|4] [--pair A|B] [--decks DIR]
      [--cards DIR] [--dpod BIN] [--no-dpod] [--gaussian BIN] [--third-party BIN]
      [--refusals ENGINE=FILE]... [--min-decks 2]
EOF
	exit 2
}

validate_out_dir() {
	local out_dir=$1
	[[ -n "$out_dir" ]] || die "--out DIR is required"
	local abs
	abs=$(realpath -m "$out_dir")
	case "$abs" in
		/tmp|/tmp/*)
			die "--out must never be under /tmp (got $abs)"
			;;
	esac
}

main() {
	local out_dir="" decks_dir="" cards_dir="$REPO/.cards"
	local seats=2 pair="A"
	local dpod_bin="" gaussian_bin="" third_party_bin=""
	local no_dpod=0
	local min_decks=2
	local -a extra_refusals=()

	while [[ $# -gt 0 ]]; do
		case "$1" in
			--out)
				[[ $# -ge 2 ]] || die "--out requires a value"
				out_dir=$2
				shift 2
				;;
			--seats)
				[[ $# -ge 2 ]] || die "--seats requires a value"
				seats=$2
				shift 2
				;;
			--pair)
				[[ $# -ge 2 ]] || die "--pair requires a value"
				pair=$2
				shift 2
				;;
			--decks)
				[[ $# -ge 2 ]] || die "--decks requires a value"
				decks_dir=$2
				shift 2
				;;
			--cards)
				[[ $# -ge 2 ]] || die "--cards requires a value"
				cards_dir=$2
				shift 2
				;;
			--dpod)
				[[ $# -ge 2 ]] || die "--dpod requires a value"
				dpod_bin=$2
				shift 2
				;;
			--no-dpod)
				no_dpod=1
				shift
				;;
			--gaussian)
				[[ $# -ge 2 ]] || die "--gaussian requires a value"
				gaussian_bin=$2
				shift 2
				;;
			--third-party)
				[[ $# -ge 2 ]] || die "--third-party requires a value"
				third_party_bin=$2
				shift 2
				;;
			--refusals)
				[[ $# -ge 2 ]] || die "--refusals requires a value"
				extra_refusals+=("$2")
				shift 2
				;;
			--min-decks)
				[[ $# -ge 2 ]] || die "--min-decks requires a value"
				min_decks=$2
				shift 2
				;;
			-h|--help)
				usage
				;;
			*)
				die "unknown argument: $1"
				;;
		esac
	done

	[[ "$seats" == "2" || "$seats" == "4" ]] || die "--seats must be 2 or 4 (got $seats)"
	[[ "$min_decks" =~ ^[0-9]+$ && "$min_decks" -ge 2 ]] || die "--min-decks must be >= 2 (got $min_decks)"
	if [[ "$no_dpod" -eq 1 && -n "$dpod_bin" ]]; then
		die "give one of --dpod or --no-dpod, not both"
	fi

	validate_out_dir "$out_dir"
	out_dir=$(realpath -m "$out_dir")
	cards_dir=$(realpath "$cards_dir")
	[[ -d "$cards_dir/cardsfolder" ]] || die "corpus missing at $cards_dir/cardsfolder (run scripts/link-cards.sh)"

	mkdir -p "$out_dir/work/in" "$out_dir/work/txt" "$out_dir/work/refusals" "$out_dir/decks"

	# Stage input decks into $out_dir/work/in as normalized JSON (deck-1..deck-N.json)
	# and plain text (deck-1..deck-N.txt). Up to 5 decks (labelled deck 1..5).
	if [[ "$seats" == "2" ]]; then
		if [[ -z "$decks_dir" ]]; then
			decks_dir="$REPO/cmd/enginebench/testdata/decks"
			python3 -I - "$REPO/cmd/enginebench/decks.go" "$decks_dir" "$pair" "$out_dir/work/in" "$out_dir/work/txt" <<'PY'
import json, os, re, sys

go_src, src_dir, pair, in_dir, txt_dir = sys.argv[1:6]
text = open(go_src).read()
m = re.search(rf'"{re.escape(pair)}"\s*:\s*\{{\s*"([^"]+)"\s*,\s*"([^"]+)"\s*\}}', text)
if not m:
    sys.exit(f"could not locate two-seat pair {pair!r} in cmd/enginebench/decks.go")
names = [m.group(1), m.group(2)]

def parse_dck(path):
    cards = []
    with open(path) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#") or line.startswith("NAME:"):
                continue
            if line.startswith("["):
                if line.lower() == "[sideboard]":
                    break
                continue
            sp = line.find(" ")
            if sp < 0:
                continue
            cnt = int(line[:sp])
            name = line[sp + 1:].strip()
            if name.startswith("["):
                j = name.find("]")
                if j >= 0:
                    name = name[j + 1:].strip()
            if "|" in name:
                name = name.split("|", 1)[0].strip()
            cards.append({"name": name, "count": cnt})
    return cards

for idx, name in enumerate(names, 1):
    src = os.path.join(src_dir, f"{name}.dck")
    cards = parse_dck(src)
    with open(os.path.join(in_dir, f"deck-{idx}.json"), "w") as fh:
        json.dump({"name": f"deck {idx}", "cards": cards}, fh, indent=2)
        fh.write("\n")
    with open(os.path.join(txt_dir, f"deck-{idx}.txt"), "w") as fh:
        for c in cards:
            fh.write(f"{c['count']} {c['name']}\n")
PY
		else
			decks_dir=$(realpath "$decks_dir")
			[[ -d "$decks_dir" ]] || die "--decks directory does not exist: $decks_dir"
			python3 -I - "$decks_dir" "$out_dir/work/in" "$out_dir/work/txt" <<'PY'
import glob, json, os, sys

src_dir, in_dir, txt_dir = sys.argv[1:4]

def parse_lines(path):
    if path.lower().endswith(".json"):
        d = json.load(open(path))
        return d.get("cards", [])
    cards = []
    with open(path) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#") or line.startswith("//") or line.startswith("NAME:"):
                continue
            low = line.lower()
            if low.startswith("commander:") or low in ("deck", "main", "commander"):
                continue
            if line.startswith("["):
                if low == "[sideboard]":
                    break
                continue
            if low == "sideboard":
                break
            sp = line.find(" ")
            cnt = 1
            name = line
            if sp > 0 and line[:sp].rstrip("x").isdigit():
                cnt = int(line[:sp].rstrip("x"))
                name = line[sp + 1:].strip()
            if name.startswith("["):
                j = name.find("]")
                if j >= 0:
                    name = name[j + 1:].strip()
            if "|" in name:
                name = name.split("|", 1)[0].strip()
            if name:
                cards.append({"name": name, "count": cnt})
    return cards

picked = []
for pat in ("*.dck", "*.json", "*.txt"):
    cand = sorted(glob.glob(os.path.join(src_dir, pat)))
    if len(cand) >= 2:
        picked = cand[:16]
        break
if len(picked) < 2:
    sys.exit(f"expected at least 2 deck files (.dck, .json, or .txt) in {src_dir}")

for idx, p in enumerate(picked, 1):
    cards = parse_lines(p)
    with open(os.path.join(in_dir, f"deck-{idx}.json"), "w") as fh:
        json.dump({"name": f"deck {idx}", "cards": cards}, fh, indent=2)
        fh.write("\n")
    with open(os.path.join(txt_dir, f"deck-{idx}.txt"), "w") as fh:
        for c in cards:
            fh.write(f"{c['count']} {c['name']}\n")
PY
		fi
	else
		if [[ -z "$decks_dir" ]]; then
			decks_dir="$REPO/testkit/testutil/decks"
			python3 -I - "$REPO/cmd/enginebench/decks.go" "$decks_dir" "$out_dir/work/in" "$out_dir/work/txt" <<'PY'
import json, os, re, shutil, sys

go_src, src_dir, in_dir, txt_dir = sys.argv[1:5]
text = open(go_src).read()
m = re.search(r"var fdcDecks = \[\.\.\.\]string\{(.*?)\}", text, re.S)
if not m:
    sys.exit("could not locate fdcDecks in cmd/enginebench/decks.go")
names = re.findall(r'"([^"]+)"', m.group(1))
if len(names) != 5:
    sys.exit(f"expected 5 fdc decks, found {len(names)}")

for idx, name in enumerate(names, 1):
    src = os.path.join(src_dir, f"{name}.json")
    dst_json = os.path.join(in_dir, f"deck-{idx}.json")
    shutil.copyfile(src, dst_json)
    d = json.load(open(src))
    dst_txt = os.path.join(txt_dir, f"deck-{idx}.txt")
    with open(dst_txt, "w") as fh:
        cmd = d.get("commander", "")
        if cmd:
            fh.write(f"COMMANDER: {cmd}\n")
        for c in d.get("cards", []):
            fh.write(f"{c['count']} {c['name']}\n")
PY
		else
			decks_dir=$(realpath "$decks_dir")
			[[ -d "$decks_dir" ]] || die "--decks directory does not exist: $decks_dir"
			python3 -I - "$decks_dir" "$out_dir/work/in" "$out_dir/work/txt" <<'PY'
import glob, json, os, shutil, sys

src_dir, in_dir, txt_dir = sys.argv[1:4]
sub_txts = sorted(glob.glob(os.path.join(src_dir, "*-sub.txt")))
if sub_txts:
    if len(sub_txts) < 2:
        sys.exit(f"expected at least 2 *-sub.txt lists in {src_dir}, found {len(sub_txts)}")
    for idx, txt_path in enumerate(sub_txts, 1):
        json_path = txt_path[:-4] + ".json"
        if not os.path.isfile(json_path):
            sys.exit(f"missing JSON beside {txt_path}: {json_path}")
        shutil.copyfile(txt_path, os.path.join(txt_dir, f"deck-{idx}.txt"))
        shutil.copyfile(json_path, os.path.join(in_dir, f"deck-{idx}.json"))
else:
    paths = sorted(glob.glob(os.path.join(src_dir, "*.json")))
    decks = []
    for p in paths:
        try:
            d = json.load(open(p))
        except Exception:
            continue
        if d.get("commander") or d.get("commanders"):
            decks.append((p, d))
    if len(decks) < 2:
        sys.exit(f"expected at least 2 Commander deck JSON files in {src_dir}, found {len(decks)}")
    decks = decks[:5]

    for idx, (p, d) in enumerate(decks, 1):
        shutil.copyfile(p, os.path.join(in_dir, f"deck-{idx}.json"))
        with open(os.path.join(txt_dir, f"deck-{idx}.txt"), "w") as fh:
            cmd = d.get("commander", "")
            if cmd:
                fh.write(f"COMMANDER: {cmd}\n")
            for c in d.get("cards", []):
                fh.write(f"{c['count']} {c['name']}\n")
PY
		fi
	fi

	# 1. Build or use dpod to obtain dirac's refusal report (zero stand-ins:
	# we only read its refusal report and never write substituted decks).
	# --no-dpod skips the whole dirac block and writes no dirac.tsv: the check
	# then covers only the engines the run actually seats.
	local dpod_refusals="$out_dir/work/refusals/dirac.tsv"
	local dpod_failed=0
	if [[ "$no_dpod" -eq 0 ]]; then
		if [[ -z "$dpod_bin" ]]; then
			dpod_bin="$out_dir/work/dpod"
			(cd "$REPO" && go build -trimpath -o "$dpod_bin" ./dirac/cmd/dpod)
		fi
		[[ -x "$dpod_bin" ]] || die "dpod binary is not executable: $dpod_bin"

		: > "$dpod_refusals"
		local -a staged_decks=()
		local f
		for f in "$out_dir/work/in"/deck-*.json; do
			[[ -f "$f" ]] && staged_decks+=("$f")
		done
		local num_staged=${#staged_decks[@]}

		if [[ "$seats" == "2" ]]; then
			if [[ "$num_staged" -eq 2 ]]; then
				local dpod_out="$out_dir/work/dpod-out"
				if "$dpod_bin" -cards "$cards_dir" -seats 2 -decks "$out_dir/work/in" -secs 0 -write "$dpod_out" >/dev/null 2>"$out_dir/work/dpod.stderr"; then
					if [[ -f "$dpod_out/substitutions.tsv" ]]; then
						awk -F'\t' 'NR > 1 { print $1 "\t" $2 "\tdirac\t" $5 }' "$dpod_out/substitutions.tsv" > "$dpod_refusals"
					fi
				else
					die "dpod check failed: $(cat "$out_dir/work/dpod.stderr")"
				fi
			else
				# Check each staged deck individually in 2-seat mirror mode so
				# every deck 1..5 gets its exact dirac refusal list.
				local k
				for ((k = 1; k <= num_staged; k++)); do
					local pair_tmp="$out_dir/work/dpod-in-$k"
					local pair_out="$out_dir/work/dpod-out-$k"
					mkdir -p "$pair_tmp"
					cp "$out_dir/work/in/deck-${k}.json" "$pair_tmp/deck-a.json"
					cp "$out_dir/work/in/deck-${k}.json" "$pair_tmp/deck-b.json"
					if "$dpod_bin" -cards "$cards_dir" -seats 2 -decks "$pair_tmp" -secs 0 -write "$pair_out" >/dev/null 2>"$out_dir/work/dpod-${k}.stderr"; then
						if [[ -f "$pair_out/substitutions.tsv" ]]; then
							awk -F'\t' -v d="deck-${k}" 'NR > 1 && $1 == "deck-a" { print d "\t" $2 "\tdirac\t" $5 }' "$pair_out/substitutions.tsv" >> "$dpod_refusals"
						fi
					else
						die "dpod check failed on deck $k: $(cat "$out_dir/work/dpod-${k}.stderr")"
					fi
				done
			fi
		else
			local census_out="$out_dir/work/dpod-census"
			"$dpod_bin" -cards "$cards_dir" -census "$out_dir/work/in" -census-out "$census_out" >/dev/null
			if [[ -f "$census_out/blockers.tsv" ]]; then
				awk -F'\t' 'NR > 1 { print $1 "\t" $2 "\tdirac\t" $8 }' "$census_out/blockers.tsv" > "$dpod_refusals"
			fi
			# Stage only census-clean decks (not listed in blockers.tsv) for 4-seat dpod -write.
			local dpod_clean_in="$out_dir/work/dpod-clean-in"
			rm -rf "$dpod_clean_in"
			mkdir -p "$dpod_clean_in"
			local num_clean=0
			local base stem
			for f in "${staged_decks[@]}"; do
				base=${f##*/}
				stem=${base%.json}
				if [[ -f "$census_out/blockers.tsv" ]] && awk -F'\t' -v d="$stem" 'NR > 1 && tolower($1) == tolower(d) { found = 1; exit } END { exit !found }' "$census_out/blockers.tsv"; then
					continue
				fi
				cp "$f" "$dpod_clean_in/$base"
				num_clean=$((num_clean + 1))
			done
			if [[ "$num_clean" -ge 4 ]]; then
				local dpod_out="$out_dir/work/dpod-out"
				if "$dpod_bin" -cards "$cards_dir" -seats 4 -decks "$dpod_clean_in" -secs 0 -write "$dpod_out" >/dev/null 2>"$out_dir/work/dpod.stderr"; then
					if [[ -f "$dpod_out/substitutions.tsv" ]]; then
						awk -F'\t' 'NR > 1 { print $1 "\t" $2 "\tdirac\t" $5 }' "$dpod_out/substitutions.tsv" >> "$dpod_refusals"
					fi
				else
					local write_rows=0
					if [[ -f "$dpod_out/substitutions.tsv" ]]; then
						write_rows=$(awk -F'\t' 'NR > 1 { n++ } END { print n + 0 }' "$dpod_out/substitutions.tsv")
						if [[ "$write_rows" -gt 0 ]]; then
							awk -F'\t' 'NR > 1 { print $1 "\t" $2 "\tdirac\t" $5 }' "$dpod_out/substitutions.tsv" >> "$dpod_refusals"
						fi
					fi
					if [[ "$write_rows" -eq 0 ]]; then
						# A failed pod write with no per-card rows is one refusal row (the report
						# is still written and the caller ends 3 with per-engine counts), never an
						# abort before gaussian and gorge are checked.
						local why
						why=$(tail -n 1 "$out_dir/work/dpod.stderr" 2>/dev/null | tr '\t\n\r' '   ' | sed 's/[[:space:]]*$//' || true)
						[[ -n "$why" ]] || why="4-seat pod check failed with no stderr"
						printf 'pod\t-\tdirac\t%s\n' "$why" >> "$dpod_refusals"
						dpod_failed=1
					fi
				fi
			fi
			if [[ -s "$dpod_refusals" ]]; then
				awk -F'\t' '!seen[$1 FS $2]++' "$dpod_refusals" > "${dpod_refusals}.tmp"
				mv "${dpod_refusals}.tmp" "$dpod_refusals"
			fi
		fi
	fi

	# 2. Optional gaussian refusal report.
	local -a checked_engines=("gorge")
	local -a refusal_specs=()
	if [[ "$no_dpod" -eq 0 ]]; then
		checked_engines+=("dirac")
		refusal_specs+=("dirac=$dpod_refusals")
	fi

	if [[ -n "$gaussian_bin" ]]; then
		[[ -x "$gaussian_bin" ]] || die "--gaussian binary is not executable: $gaussian_bin"
		checked_engines+=("gaussian")
		local gaussian_refusals="$out_dir/work/refusals/gaussian.tsv"
		local g_raw="$out_dir/work/gaussian-check.out"
		if "$gaussian_bin" --check --seats "$seats" --decks "$out_dir/work/txt" >"$g_raw" 2>&1; then
			true
		fi
		python3 -I - "$g_raw" "$gaussian_refusals" "gaussian" <<'PY'
import re, sys
raw_path, out_path, eng = sys.argv[1:4]
seen = set()
with open(raw_path) as fh, open(out_path, "w") as out:
    for line in fh:
        line = line.strip()
        if not line:
            continue
        if "\t" in line:
            parts = line.split("\t")
            if len(parts) >= 2 and parts[0].lower() not in ("deck", "deck_id"):
                key = (parts[0], parts[1])
                if key not in seen:
                    seen.add(key)
                    why = parts[2] if len(parts) > 2 else "refused"
                    out.write(f"{parts[0]}\t{parts[1]}\t{eng}\t{why}\n")
        else:
            m = re.match(r"^(?:refused|unsupported)\s*:\s*(.+)$", line, re.I)
            if m:
                card = m.group(1).strip()
                if ("*", card) not in seen:
                    seen.add(("*", card))
                    out.write(f"*\t{card}\t{eng}\trefused\n")
PY
		refusal_specs+=("gaussian=$gaussian_refusals")
	fi

	# 3. Optional third-party refusal report.
	if [[ -n "$third_party_bin" ]]; then
		[[ -x "$third_party_bin" ]] || die "--third-party binary is not executable: $third_party_bin"
		checked_engines+=("third_party")
		local third_party_refusals="$out_dir/work/refusals/third_party.tsv"
		local c_raw="$out_dir/work/third-party-check.out"
		if "$third_party_bin" --check --seats "$seats" --decks "$out_dir/work/txt" >"$c_raw" 2>&1; then
			true
		fi
		python3 -I - "$c_raw" "$third_party_refusals" "third_party" <<'PY'
import re, sys
raw_path, out_path, eng = sys.argv[1:4]
seen = set()
with open(raw_path) as fh, open(out_path, "w") as out:
    for line in fh:
        line = line.strip()
        if not line:
            continue
        if "\t" in line:
            parts = line.split("\t")
            if len(parts) >= 2 and parts[0].lower() not in ("deck", "deck_id"):
                key = (parts[0], parts[1])
                if key not in seen:
                    seen.add(key)
                    why = parts[2] if len(parts) > 2 else "refused"
                    out.write(f"{parts[0]}\t{parts[1]}\t{eng}\t{why}\n")
        else:
            m = re.match(r"^(?:refused|unsupported)\s*:\s*(.+)$", line, re.I)
            if m:
                card = m.group(1).strip()
                if ("*", card) not in seen:
                    seen.add(("*", card))
                    out.write(f"*\t{card}\t{eng}\trefused\n")
PY
		refusal_specs+=("third_party=$third_party_refusals")
	fi

	# 4. Optional external refusal files (`ENGINE=FILE` or plain `FILE`).
	local spec eng rpath
	for spec in "${extra_refusals[@]}"; do
		if [[ "$spec" == *=* ]]; then
			eng=${spec%%=*}
			rpath=${spec#*=}
		else
			eng="external"
			rpath=$spec
		fi
		[[ -r "$rpath" ]] || die "--refusals file not readable: $rpath"
		checked_engines+=("$eng")
		refusal_specs+=("${eng}=${rpath}")
	done

	# 5. Evaluate ZERO-stand-in survival: drop any deck where any engine refuses
	# any card (nonland or land; zero stand-ins allowed). Print per-engine
	# refused-card counts per deck (deck 1..5 labels only) and surviving count.
	local rc=0
	python3 -I - "$cards_dir/cardsfolder" "$out_dir/work/in" "$out_dir/decks" "$out_dir" \
		"$seats" "$min_decks" "$(IFS=,; printf '%s' "${checked_engines[*]}")" "$dpod_failed" \
		"${refusal_specs[@]}" <<'PY' || rc=$?
import glob, json, os, re, shutil, sys

cardsfolder = sys.argv[1]
in_dir = sys.argv[2]
decks_out = sys.argv[3]
out_dir = sys.argv[4]
seats = int(sys.argv[5])
min_decks = int(sys.argv[6])
pod_check_failed = int(sys.argv[8]) != 0
engines_order = []
for e in sys.argv[7].split(","):
    if e and e not in engines_order:
        engines_order.append(e)
refusal_specs = sys.argv[9:]

BASICS = ("Plains", "Island", "Swamp", "Mountain", "Forest", "Wastes")

def norm_name(n):
    return n.strip().lower()

def script_slug(name):
    front = name.split("//")[0].strip().lower()
    s = re.sub(r"[^a-z0-9 \-]+", "", front)
    return re.sub(r"[\s\-]+", "_", s.strip())

# Cache corpus lookup (path or None) and Land classification from cardsfolder.
path_cache = {}
letter_index = {}

def find_script(name):
    key = norm_name(name)
    if key in path_cache:
        return path_cache[key]
    slug = script_slug(name)
    if slug:
        p = os.path.join(cardsfolder, slug[0], slug + ".txt")
        if os.path.isfile(p):
            path_cache[key] = p
            return p
        # Exact Name: fallback within the letter directory for punctuation/accents/split cards.
        letter = slug[0]
        if letter not in letter_index:
            idx = {}
            ldir = os.path.join(cardsfolder, letter)
            if os.path.isdir(ldir):
                for fn in os.listdir(ldir):
                    if not fn.endswith(".txt"):
                        continue
                    fp = os.path.join(ldir, fn)
                    try:
                        with open(fp, errors="replace") as fh:
                            for line in fh:
                                if line.startswith("Name:"):
                                    idx[norm_name(line.split(":", 1)[1])] = fp
                                    break
                    except OSError:
                        pass
            letter_index[letter] = idx
        front_key = norm_name(name.split("//")[0])
        hit = letter_index[letter].get(key) or letter_index[letter].get(front_key)
        path_cache[key] = hit
        return hit
    path_cache[key] = None
    return None

land_cache = {}
def is_land(name):
    if name in BASICS:
        return True
    key = norm_name(name)
    if key in land_cache:
        return land_cache[key]
    p = find_script(name)
    if p:
        with open(p, errors="replace") as fh:
            for line in fh:
                if line.startswith("Types:"):
                    val = "Land" in line.split(":", 1)[1].split()
                    land_cache[key] = val
                    return val
    land_cache[key] = False
    return False

def in_corpus(name):
    return find_script(name) is not None

# refused_by_eng[engine] -> dict[deck_key -> set[norm_card]]
# deck_key is either "*" (applies to all decks) or "deck-K" / "deck K".
refused_by_eng = {e: {} for e in engines_order}
for spec in refusal_specs:
    eng, rpath = spec.split("=", 1)
    if eng not in refused_by_eng:
        refused_by_eng[eng] = {}
        engines_order.append(eng)
    if not rpath or not os.path.isfile(rpath):
        continue
    with open(rpath) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            if "\t" in line:
                parts = line.split("\t")
                if parts[0].lower() in ("deck", "deck_id"):
                    continue
                dkey = parts[0].strip().lower()
                card = parts[1].strip() if len(parts) >= 2 else parts[0].strip()
                row_eng = parts[2].strip() if len(parts) >= 3 and parts[2].strip() else eng
            else:
                dkey = "*"
                card = line
                row_eng = eng
            if row_eng not in refused_by_eng:
                refused_by_eng[row_eng] = {}
                engines_order.append(row_eng)
            refused_by_eng[row_eng].setdefault(dkey, set()).add(norm_name(card))

deck_paths = sorted(glob.glob(os.path.join(in_dir, "deck-*.json")),
                    key=lambda p: int(re.search(r"deck-(\d+)\.json$", p).group(1)))
if len(deck_paths) < min_decks:
    sys.exit(f"perf-compare-decks: only {len(deck_paths)} input decks, need at least {min_decks}")

report_decks = []
gorge_refusals_rows = []
gorge_refusals_seen = set()
kept_idx = 0

for idx, path in enumerate(deck_paths, 1):
    label = f"deck {idx}"
    stem = f"deck-{idx}"
    d = json.load(open(path))
    cards = d.get("cards", [])

    # Check gorge corpus presence first (no stand-ins).
    gorge_missing_nonland = 0
    gorge_missing_land = 0
    for e in cards:
        if not in_corpus(e["name"]):
            rkey = (stem, norm_name(e["name"]))
            if rkey not in gorge_refusals_seen:
                gorge_refusals_seen.add(rkey)
                gorge_refusals_rows.append(f"{stem}\t{e['name']}\tgorge\tnot in corpus\n")
            if is_land(e["name"]):
                gorge_missing_land += int(e["count"])
            else:
                gorge_missing_nonland += int(e["count"])

    per_engine = {}
    any_refused_nonland = gorge_missing_nonland > 0
    any_refused_total = (gorge_missing_nonland + gorge_missing_land) > 0

    for eng in engines_order:
        if eng == "gorge":
            per_engine[eng] = {
                "refused_nonland": gorge_missing_nonland,
                "refused_land": gorge_missing_land,
                "refused_total": gorge_missing_nonland + gorge_missing_land,
            }
            continue
        emap = refused_by_eng.get(eng, {})
        ref_cards = set()
        for k in ("*", stem, label):
            ref_cards |= emap.get(k, set())
        nl = 0
        ld = 0
        for e in cards:
            if norm_name(e["name"]) in ref_cards:
                if is_land(e["name"]):
                    ld += int(e["count"])
                else:
                    nl += int(e["count"])
        # A `pod` row means the engine's own 4-seat pod write failed, so no deck can be
        # checked against it: count one refusal and drop every deck (zero stand-ins).
        if ("*" in ref_cards or "pod" in emap) and nl == 0 and ld == 0:
            nl += 1
        per_engine[eng] = {
            "refused_nonland": nl,
            "refused_land": ld,
            "refused_total": nl + ld,
        }
        if nl > 0:
            any_refused_nonland = True
        if nl + ld > 0:
            any_refused_total = True

    # Zero stand-ins: drop the deck if any engine refuses any nonland card (or any card).
    survived = (not any_refused_nonland) and (not any_refused_total)
    if survived:
        kept_idx += 1
        # Copy the unmodified deck verbatim (zero stand-ins).
        shutil.copyfile(path, os.path.join(decks_out, f"deck-{kept_idx}.json"))
        shutil.copyfile(
            os.path.join(out_dir, "work", "txt", f"deck-{idx}.txt"),
            os.path.join(decks_out, f"deck-{kept_idx}.txt"),
        )
        if seats == 2:
            with open(os.path.join(decks_out, f"deck-{kept_idx}.dck"), "w") as fh:
                fh.write(f"NAME:deck {kept_idx}\n")
                for c in cards:
                    fh.write(f"{c['count']} {c['name']}\n")

    report_decks.append({
        "label": label,
        "status": "kept" if survived else "dropped",
        "per_engine": per_engine,
    })

with open(os.path.join(out_dir, "work", "refusals", "gorge.tsv"), "w") as fh:
    fh.writelines(gorge_refusals_rows)

passed = kept_idx >= min_decks and not pod_check_failed
survivors = [rd["label"] for rd in report_decks if rd["status"] == "kept"]
if kept_idx >= 2:
    pair_dir = os.path.join(out_dir, "pair")
    os.makedirs(pair_dir, exist_ok=True)
    for k in (1, 2):
        with open(os.path.join(decks_out, f"deck-{k}.txt")) as src, open(os.path.join(pair_dir, f"deck-{k}.txt"), "w") as dst:
            dst.write(src.read())
report = {
    "warning": "Numbers collected on a loaded machine are not valid benchmark results.",
    "zero_standins": True,
    "seats": seats,
    "min_decks": min_decks,
    "input_decks": len(deck_paths),
    "surviving_decks": kept_idx,
    "survivors": survivors,
    "engines": engines_order,
    "passed": passed,
    "pod_check_failed": pod_check_failed,
    "decks": report_decks,
}
with open(os.path.join(out_dir, "report.json"), "w") as fh:
    json.dump(report, fh, indent=2)
    fh.write("\n")

# Print per-engine refused-card counts per deck (deck 1..5 labels only; no card names).
for rd in report_decks:
    parts = [
        f"{eng}={rd['per_engine'][eng]['refused_total']}(nonland={rd['per_engine'][eng]['refused_nonland']})"
        for eng in engines_order
    ]
    print(f"{rd['label']}: {rd['status'].upper()} {' '.join(parts)}")
print(f"surviving_decks: {kept_idx}/{len(deck_paths)} (min_required={min_decks}, zero_standins=true)")
print(f"survivors: {', '.join(survivors) if survivors else 'none'}")

if not passed:
    print(f"perf-compare-decks: FAIL: only {kept_idx} decks survive (need at least {min_decks}; zero stand-ins allowed)", file=sys.stderr)
    sys.exit(1)
print(f"perf-compare-decks: PASS (seats={seats}, {kept_idx} unmodified decks written to {decks_out})")
PY
	if [[ "$dpod_failed" -eq 1 ]]; then
		printf 'perf-compare-decks: REFUSED: dirac 4-seat pod check failed (report.json written)\n' >&2
		exit 3
	fi
	exit "$rc"
}

main "$@"

#!/usr/bin/env bash
# unrefuse-stale.sh <dir> [short-sha]: turn what TestRefusedEntriesStillDiverge recorded under
# DIRAC_UNREFUSE_STALE=<dir> (scripts/regen-main.sh) into the unrefusals a stale refusal asks
# for. Each stale.tsv line (card, slug, the pairs played, the pool searched) moves the card's
# recorded clean game into dirac/oracle/testdata/repro as its proof, runs kgen -unrefuse on the
# card, and appends the proof row to dirac/support/unrefused.tsv — the row TestUnrefusalNeedsProof
# demands for a card that had a refused entry and no longer has one. Nothing went stale (no
# stale.tsv): do nothing. GORGE_ROOT overrides the repo root (the test runs it on a fake tree),
# KGEN the kgen command (the test's stub).
#
# A refusal entry a lockstep repro test requires is never unrefused: do-not.md says a stale
# entry whose pinned game moved is re-recorded, not unrefused, and deleting one can only turn
# a regen red (PR #5462: nine MBC cards whose Test<Something>ReprosLockstep asserts their entry
# exists). required_lockstep_test names the test that pins a card, so the loop can keep it.
#
# A test-side expected-refusal list naming the card is updated in the same change, so the
# unrefusal can never land without it: 11-28 a regen unrefused Cursed Mirror and left
# `var fdcRefused = []string{"Cursed Mirror"}` in dirac/oracle/fdc_pods_mp_test.go, and every
# merge-queue batch carrying the regen failed oracle-sentinels. expected_refusal_register finds
# such a list; a single-line `[]string` register is rewritten here, and any other shape (map,
# struct, multi-line) is reported as a block naming file:line: the card is not unrefused until
# the register is edited by hand. The rewritten paths are listed in <dir>/register-updated.txt
# so regen-main.sh stages them into its own commit.
set -euo pipefail
[ $# -ge 1 ] || { echo "usage: unrefuse-stale.sh <dir> [short-sha]" >&2; exit 2; }
dir=$1
[ -f "$dir/stale.tsv" ] || { echo "unrefuse-stale: no stale.tsv under $dir: nothing went stale"; exit 0; }
root=${GORGE_ROOT:-$(git rev-parse --show-toplevel)}
kgen=${KGEN:-go run ./dirac/cmd/kgen}
short=${2:-$(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo unknown)}
edited=$dir/register-updated.txt
: > "$edited"

# required_lockstep_test <card>: print the name of a dirac/oracle test
# Test<Something>ReprosLockstep whose body contains the card's quoted name, or nothing.
# These tests read dirac/support/refused and fail when the entry is gone, so an entry any
# of them names must stay. The function name is the suffix, not one file: the pin tests
# live in many *_test.go files, so scan them all.
required_lockstep_test() {
	local f files=()
	for f in "$root"/dirac/oracle/*_test.go; do
		if [ -f "$f" ]; then files+=("$f"); fi
	done
	[ ${#files[@]} -gt 0 ] || return 0
	awk -v q="\"$1\"" '
		FNR == 1 { infn = 0 }
		/^func Test[A-Za-z0-9_]*ReprosLockstep\(/ { infn = 1; fn = $2; sub(/\(.*/, "", fn); next }
		infn && /^}/ { infn = 0 }
		infn && index($0, q) > 0 { print fn; exit }
	' "${files[@]}"
}

# expected_refusal_register <card>: one mode<TAB>file<TAB>line<TAB>var line for each top-level
# `var <name containing "refused">` in a dirac *_test.go whose declared body names the quoted
# card, in a file that compares against the support/refusal view (Supported(, StatusRefused,
# support/refused, RefusedDir, RefusedError). A lowering-form register is not tied to the
# support ledger and never goes stale on an unrefusal, so its file lacks those tokens.
# mode=edit is a single-line []string literal this script can rewrite; mode=block is any other
# shape (map, struct, multi-line), where a wrong edit would break the file.
expected_refusal_register() {
	python3 - "$root" "$1" <<'PY'
import os, re, sys

root, card = sys.argv[1], sys.argv[2]
needle = '"' + card + '"'
token = re.compile(r'Supported\(|StatusRefused|support/refused|RefusedDir|RefusedError')
decl = re.compile(r'^\s*var\s+([A-Za-z0-9_]*[Rr]efused[A-Za-z0-9_]*)\s*=')
edit_shape = re.compile(r'^\s*var\s+[A-Za-z0-9_]*[Rr]efused[A-Za-z0-9_]*\s*=\s*\[\]string\{')
top_var = re.compile(r'^var\s+([A-Za-z0-9_]+)\b')
status_refused = re.compile(r'\bStatusRefused\b')

for dirpath, _dirs, files in os.walk(os.path.join(root, 'dirac')):
    for fn in sorted(files):
        if not fn.endswith('_test.go'):
            continue
        path = os.path.join(dirpath, fn)
        try:
            with open(path, encoding='utf-8') as f:
                text = f.read()
        except OSError:
            continue
        # The tokens are checked in code, not comments or strings: a comment may name
        # StatusRefused and a path string may hold support/refused without the file
        # comparing against the support view (refused_decks_test.go only tolerates a
        # refused card in a fixed deck, and goes stale on no unrefusal).
        code = re.sub(r'/\*.*?\*/', '', text, flags=re.S)
        code = re.sub(r'//[^\n]*', '', code)
        code = re.sub(r'`[^`]*`', '', code)
        code = re.sub(r'"(?:[^"\\]|\\.)*"', '""', code)
        if not token.search(code):
            continue
        lines = text.splitlines()
        seen = set()
        i = 0
        while i < len(lines):
            m = decl.match(lines[i])
            if not m:
                i += 1
                continue
            name = m.group(1)
            depth, started, block = 0, False, []
            k = i
            while k < len(lines):
                ln = lines[k]
                block.append(ln)
                for ch in ln:
                    if ch == '{':
                        depth += 1
                        started = True
                    elif ch == '}':
                        depth -= 1
                k += 1
                if started and depth <= 0:
                    break
            body = '\n'.join(block)
            if needle in body:
                hit = i + next(j for j, b in enumerate(block) if needle in b) + 1
                mode = 'edit' if len(block) == 1 and edit_shape.match(lines[i]) else 'block'
                print('%s\t%s\t%d\t%s' % (mode, os.path.relpath(path, root), hit, name))
                seen.add(name)
            i = k
        # A status pin: any other top-level var whose line names the card beside StatusRefused
        # (the 11-29 regen unrefused Emrakul, the World Anew and left
        # `{"Emrakul, the World Anew", cardset.StatusRefused, ...}` in
        # hostedFilterPropsResidualCards: #6256 failed oracle-sentinels alone on main). Its
        # shape is a struct row, so it is always a block: the pin is edited by hand.
        var = None
        for n, ln in enumerate(lines, 1):
            m = top_var.match(ln)
            if m:
                var = m.group(1)
            elif re.match(r'^(func|type|const)\b', ln):
                var = None
            if var is None or var in seen or needle not in ln:
                continue
            bare = re.sub(r'//[^\n]*', '', re.sub(r'"(?:[^"\\]|\\.)*"', '""', ln))
            if status_refused.search(bare):
                print('block\t%s\t%d\t%s' % (os.path.relpath(path, root), n, var))
                seen.add(var)
PY
}

# remove_refused_element <file> <card>: drop the card's quoted element from the file's
# single-line []string refused register, and print nothing. Card names may hold a comma, so
# elements are matched as quoted Go string literals, never split on commas.
remove_refused_element() {
	python3 - "$1" "$2" <<'PY'
import re, sys

path, card = sys.argv[1], sys.argv[2]
with open(path, encoding='utf-8') as f:
    text = f.read()
pat = re.compile(r'^(?P<head>[ \t]*var[ \t]+[A-Za-z0-9_]*[Rr]efused[A-Za-z0-9_]*[ \t]*=[ \t]*\[\]string\{)(?P<body>.*)(?P<tail>\}[ \t]*)$', re.M)

def unquote(lit):
    return lit[1:-1].replace('\\"', '"').replace('\\\\', '\\')

for m in pat.finditer(text):
    items = re.findall(r'"(?:[^"\\]|\\.)*"', m.group('body'))
    if any(unquote(lit) == card for lit in items):
        kept, dropped = [], False
        for lit in items:
            if not dropped and unquote(lit) == card:
                dropped = True
                continue
            kept.append(lit)
        new = m.group('head') + ', '.join(kept) + m.group('tail')
        with open(path, 'w', encoding='utf-8') as f:
            f.write(text[:m.start()] + new + text[m.end():])
        sys.exit(0)
sys.exit('remove_refused_element: %s has no single-line []string refused register naming %s' % (path, card))
PY
}

while IFS=$'\t' read -r card slug played pool; do
	case $card in '' | \#*) continue ;; esac
	pinned=$(required_lockstep_test "$card") ||
		{ echo "unrefuse-stale: cannot scan dirac/oracle for a lockstep test pinning $card" >&2; exit 1; }
	if [ -n "$pinned" ]; then
		printf 'unrefused=no card=%s test=%s\n' "$card" "$pinned"
		continue
	fi
	regs=$(expected_refusal_register "$card") ||
		{ echo "unrefuse-stale: cannot scan for an expected-refusal register naming $card" >&2; exit 1; }
	blocked=0
	if [ -n "$regs" ]; then
		while IFS=$'\t' read -r mode file line name; do
			[ -n "$mode" ] || continue
			if [ "$mode" = block ]; then
				printf 'unrefused=no card=%s file=%s:%s register=%s names it: update the register by hand (a map, struct or multi-line list is not rewritten here)\n' \
					"$card" "$file" "$line" "$name"
				blocked=1
			fi
		done <<< "$regs"
	fi
	if [ "$blocked" = 1 ]; then
		continue
	fi
	if [ -n "$regs" ]; then
		while IFS=$'\t' read -r mode file line name; do
			[ "$mode" = edit ] || continue
			remove_refused_element "$root/$file" "$card"
			printf 'register-updated=%s:%s dropped %s from %s\n' "$file" "$line" "$card" "$name"
			printf '%s\n' "$file" >> "$edited"
		done <<< "$regs"
	fi
	src="$dir/$slug.repro.json"
	dst="dirac/oracle/testdata/repro/${slug}_auto_unrefused.repro.json"
	mv "$src" "$root/$dst"
	(cd "$root" && $kgen -unrefuse "$card")
	printf '%s\t%s\tauto-unrefused by regen-main: no divergence in %s pairs of %s at %s\n' \
		"$card" "$dst" "$played" "$pool" "$short" >> "$root/dirac/support/unrefused.tsv"
done < "$dir/stale.tsv"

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
#
# A package-level struct-slice that pins the card's status is updated too: 11-28 a regen
# unrefused Emrakul, the World Anew and left the `StatusRefused` / reason "options" entry in
# dirac/oracle/hosted_cmdr_filter_props_residual_test.go's hostedFilterPropsResidualCards,
# and every merge-queue batch carrying it failed oracle-sentinels. status_pin finds such a
# pin by shape, not by name (the struct may be renamed): a top-level `var` in a dirac
# *_test.go that compares against the support view and whose card entry carries
# StatusRefused. A single-line entry is rewritten to StatusUnverified, its refusal reason
# cleared, and a comment citing the unrefusal's proof added; any other shape is a block, the
# same as a register, so the card is never unrefused with its pin left refused.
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
            i = k
PY
}

# refused_status_pin <card>: one mode<TAB>file<TAB>line<TAB>var line for each package-level
# `var <name> = ...` struct-slice in a dirac *_test.go whose body names the quoted card on a
# line that pins `StatusRefused`, in a file that compares against the support view. The
# struct's name is not inspected (hostedFilterPropsResidualCards holds no "refused"), so a
# rename does not hide the pin. mode=status-edit is a single-line entry this script can
# rewrite; mode=status-block is any other shape (entry split over lines), where a wrong edit
# would break the file and the entry must be moved by hand.
refused_status_pin() {
	python3 - "$root" "$1" <<'PY'
import os, re, sys

root, card = sys.argv[1], sys.argv[2]
needle = '"' + card + '"'
token = re.compile(r'Supported\(|StatusRefused|support/refused|RefusedDir|RefusedError')
decl = re.compile(r'^var\s+([A-Za-z0-9_]+)\s*=')
status = re.compile(r'\b(?:cardset\.)?StatusRefused\b')

def blank_comments(text):
    # Replace comments with their own newlines so splitlines() keeps the file's lines.
    def block(m):
        return '\n' * m.group(0).count('\n')
    text = re.sub(r'/\*.*?\*/', block, text, flags=re.S)
    return re.sub(r'//[^\n]*', '', text)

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
        view = blank_comments(text).splitlines()
        gate = re.sub(r'`[^`]*`', '', blank_comments(text))
        gate = re.sub(r'"(?:[^"\\]|\\.)*"', '""', gate)
        if not token.search(gate):
            continue
        lines = text.splitlines()
        i = 0
        while i < len(lines):
            m = decl.match(lines[i])
            if not m:
                i += 1
                continue
            name = m.group(1)
            depth, started, k = 0, False, i
            while k < len(lines):
                for ch in lines[k]:
                    if ch == '{':
                        depth += 1
                        started = True
                    elif ch == '}':
                        depth -= 1
                k += 1
                if started and depth <= 0:
                    break
            rel = os.path.relpath(path, root)
            hit = -1
            for j in range(i, min(k, len(lines))):
                if needle in view[j] and status.search(view[j]):
                    hit = j
                    break
            if hit < 0:
                # A var that names the card but pins no status is some other register
                # (a []string list, a deck table): only a StatusRefused in the body makes
                # it a status pin whose entry must move with the unrefusal.
                body = '\n'.join(view[i:min(k, len(lines))])
                if needle in body and status.search(body):
                    print('status-block\t%s\t%d\t%s' % (rel, i + 1, name))
            elif view[hit].count('{') == view[hit].count('}'):
                print('status-edit\t%s\t%d\t%s' % (rel, hit + 1, name))
            else:
                print('status-block\t%s\t%d\t%s' % (rel, hit + 1, name))
            i = k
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

# unrefuse_status_entry <file> <card> <proof>: move the card's single-line status pin from
# StatusRefused to StatusUnverified, clear its refusal reason (the first string literal after
# the status), and add a comment citing <proof>, the unrefusal's recorded game. Every other
# field on the entry (the card, its game/cast expectation) is left as it was.
unrefuse_status_entry() {
	python3 - "$1" "$2" "$3" <<'PY'
import re, sys

path, card, proof = sys.argv[1], sys.argv[2], sys.argv[3]
with open(path, encoding='utf-8') as f:
    text = f.read()
lines = text.split('\n')
needle = '"' + card + '"'
status = re.compile(r'\b(?:cardset\.)?StatusRefused\b')
strlit = re.compile(r'"(?:[^"\\]|\\.)*"')

def blank_comments(s):
    s = re.sub(r'/\*.*?\*/', lambda m: '\n' * m.group(0).count('\n'), s, flags=re.S)
    return re.sub(r'//[^\n]*', '', s)

hit = -1
for i, line in enumerate(lines):
    view = blank_comments(line)
    if needle in view and status.search(view):
        hit = i
        break
if hit < 0:
    sys.exit('unrefuse_status_entry: %s has no line naming %s with StatusRefused' % (path, card))

raw = lines[hit]
code, sep, comment = raw.partition('//')
m = status.search(code)
head, tail = code[:m.start()], code[m.end():]
sm = strlit.search(tail)
if sm:
    tail = tail[:sm.start()] + '""' + tail[sm.end():]
token = 'cardset.StatusUnverified' if m.group(0).startswith('cardset.') else 'StatusUnverified'
code = head + token + tail
note = 'Unrefused by regen-main: %s (dirac/support/unrefused.tsv)' % proof
if comment.strip():
    code = code.rstrip() + ' // ' + comment.strip() + '; ' + note
else:
    code = code.rstrip() + ' // ' + note
lines[hit] = code
with open(path, 'w', encoding='utf-8') as f:
    f.write('\n'.join(lines))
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
	pins=$(refused_status_pin "$card") ||
		{ echo "unrefuse-stale: cannot scan for a refused status pin naming $card" >&2; exit 1; }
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
	if [ -n "$pins" ]; then
		while IFS=$'\t' read -r mode file line name; do
			[ -n "$mode" ] || continue
			if [ "$mode" = status-block ]; then
				printf 'unrefused=no card=%s file=%s:%s status-pin=%s names it: update the pin by hand (an entry split over lines is not rewritten here)\n' \
					"$card" "$file" "$line" "$name"
				blocked=1
			fi
		done <<< "$pins"
	fi
	if [ "$blocked" = 1 ]; then
		continue
	fi
	src="$dir/$slug.repro.json"
	dst="dirac/oracle/testdata/repro/${slug}_auto_unrefused.repro.json"
	if [ -n "$regs" ]; then
		while IFS=$'\t' read -r mode file line name; do
			[ "$mode" = edit ] || continue
			remove_refused_element "$root/$file" "$card"
			printf 'register-updated=%s:%s dropped %s from %s\n' "$file" "$line" "$card" "$name"
			printf '%s\n' "$file" >> "$edited"
		done <<< "$regs"
	fi
	if [ -n "$pins" ]; then
		while IFS=$'\t' read -r mode file line name; do
			[ "$mode" = status-edit ] || continue
			unrefuse_status_entry "$root/$file" "$card" "$dst"
			printf 'status-pin-updated=%s:%s %s in %s\n' "$file" "$line" "$card" "$name"
			printf '%s\n' "$file" >> "$edited"
		done <<< "$pins"
	fi
	mv "$src" "$root/$dst"
	(cd "$root" && $kgen -unrefuse "$card")
	printf '%s\t%s\tauto-unrefused by regen-main: no divergence in %s pairs of %s at %s\n' \
		"$card" "$dst" "$played" "$pool" "$short" >> "$root/dirac/support/unrefused.tsv"
done < "$dir/stale.tsv"

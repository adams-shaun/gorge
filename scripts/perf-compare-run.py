#!/usr/bin/env python3
"""perf-compare-run.py: cross-engine parity and timed throughput runner, one results file.

Called by `scripts/perf-compare.sh run` after its quietness check (load1 per physical core
below 0.1, no other busy process of this user); never run timed rounds on a loaded box.

  perf-compare-run.py run --out DIR --decks DIR [--cards DIR] [--seats 2|4] [--parity] [--parity-only]
      [--dry-run] [--parity-games N] [--parity-py PATH] [--seed-list FILE] [--trace-verbose]
      [--perf-policies "canon-fixed canon-random"] [--chance-exclude FILE]
      [--skip-engine NAME=REASON]... [--rounds 6] [--target-secs 3] [--min-games 40]
      [--max-games 20000] [--core N] [--sweep "1 8 all"] [--instructions auto|perf|none]
      [--manifest FILE] name=path [name=path ...]
  perf-compare-run.py report --out DIR | --in FILE

With `--parity` (default `--seats 4`), a parity phase runs first: gaussian deals `--start-out
start.jsonl --facts-out facts.tsv` over the seed list (for `*-sub.txt` substituted lists, runs the
zero-stand-in deck check first, exits 3 with a `subs.py` command on any refusal, and skips the
card-dropping chance filter; otherwise applies the chance filter, lists dropped cards in
`excluded.tsv`, and enforces the 60% nonland retention floor per deck); every active engine plays
`start.jsonl` under `canon-fixed`, `canon-random`, and `canon-heuristic` (gaussian, gorge, and
dirac with `facts.tsv`; third-party skipped for `canon-heuristic`) with full traces; `parity.py
compare` self-checks and compares each policy. Timed rounds then run each engine in perf mode on
the same start; a perf row is valid only when its `trace_hash` equals the parity run's for that
engine and policy, else it is marked `different game` and left out of every comparison.

Everything goes to DIR/results.json (one file); per-run artefacts under DIR/work, DIR/digests,
and DIR/parity. Never under /tmp.
"""

import argparse
import hashlib
import json
import math
import os
import platform
import re
import shlex
import shutil
import statistics
import struct
import subprocess
import sys
import time

# The payment phase is its own module (design 4.2, XPAY4). `-I` keeps the script's directory
# off sys.path and the file's name is not an identifier, so it is loaded by path.
import importlib.util

_HERE = os.path.dirname(os.path.abspath(__file__))
_spec = importlib.util.spec_from_file_location(
    "perf_compare_payment", os.path.join(_HERE, "perf-compare-payment.py"))
paymod = importlib.util.module_from_spec(_spec)
sys.modules["perf_compare_payment"] = paymod
_spec.loader.exec_module(paymod)

SCHEMA = "perf-compare/3"
WARNING = "Numbers collected on a loaded machine are not valid benchmark results."
METRICS = [
    "wall_ns_per_game", "wall_ns_per_decision", "wall_ns_per_turn", "cpu_ns_per_game",
    "instructions_per_game", "instructions_per_decision", "cycles_per_game", "ipc",
    "turns_per_game", "decisions_per_game", "self_ns_per_game",
]
PARITY_POLICIES = ("canon-fixed", "canon-random", "canon-heuristic")
POLICY_TAG = {"canon-fixed": "fixed", "canon-random": "random", "canon-heuristic": "heuristic"}
THIRD_PARTY_ENGINES = ("third-party", "third-party-lto")
THIRD_PARTY_HEURISTIC_SKIP = "two-seat driver, no bot view yet; owner question D-XB2"
# Seat counts each engine's canonical driver accepts under --parity (unlisted: any).
CANON_SEATS = {"gorge": (4,), "third-party": (2,), "third-party-lto": (2,)}
FNV1A_OFFSET = 0xCBF29CE484222325
FNV1A_PRIME = 0x00000100000001B3
MASK64 = 0xFFFFFFFFFFFFFFFF
BASICS = ("Plains", "Island", "Swamp", "Mountain", "Forest", "Wastes")
CHANCE_WORDS = ("chance", "random", "shuffle", "coin", "die", "dice")
MIN_NONLAND_RETENTION = 0.60
MAX_CHANCE_ROUNDS = 3


def die(msg):
    print(f"perf-compare: {msg}", file=sys.stderr)
    sys.exit(1)


def skips(policy, name):
    """Whether engine `name` has no canonical driver for `policy` (owner decision D-XB2)."""
    return policy == "canon-heuristic" and name in THIRD_PARTY_ENGINES


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def load1():
    with open("/proc/loadavg") as fh:
        return float(fh.read().split()[0])


def physical_cores():
    """One logical CPU id per physical core (no SMT siblings), sorted."""
    try:
        out = subprocess.run(["lscpu", "-p=CPU,CORE,SOCKET"], capture_output=True, text=True, check=True).stdout
        seen = {}
        for line in out.splitlines():
            if line.startswith("#") or not line.strip():
                continue
            cpu, core, sock = (int(x) for x in line.split(",")[:3])
            key = (sock, core)
            if key not in seen or cpu < seen[key]:
                seen[key] = cpu
        if seen:
            return sorted(seen.values())
    except (OSError, subprocess.CalledProcessError, ValueError):
        pass
    return list(range(os.cpu_count() or 1))


def cpu_model():
    try:
        with open("/proc/cpuinfo") as fh:
            for line in fh:
                if line.startswith("model name"):
                    return line.split(":", 1)[1].strip()
    except OSError:
        pass
    return platform.processor() or "unknown"


def perf_works():
    """Whether `perf stat -e instructions:u` counts here (needs PMU and paranoid <= 2)."""
    if not shutil.which("perf"):
        return False, "perf not installed"
    r = subprocess.run(["perf", "stat", "-x,", "-e", "instructions:u", "--", "true"], capture_output=True, text=True)
    for line in r.stderr.splitlines():
        f = line.split(",")
        if len(f) > 2 and "instructions" in f[2]:
            if f[0].strip().isdigit():
                return True, "perf stat instructions:u"
            return False, f"perf counter unavailable: {f[0].strip()}"
    return False, f"perf stat failed: {r.stderr.strip()[-300:]}"


def last_json(text):
    for line in reversed(text.strip().splitlines()):
        line = line.strip()
        if line.startswith("{") and line.endswith("}"):
            try:
                return json.loads(line)
            except json.JSONDecodeError:
                continue
    return {}


def fnv1a64_update(h, data):
    for b in data:
        h = ((h ^ b) * FNV1A_PRIME) & MASK64
    return h


def trace_prefix_hashes(trace_path, n_games):
    """Compute {k: hex16} for k in 0..n_games from a trace file's D/S/E lines."""
    per_game = {}
    with open(trace_path, "rb") as fh:
        for raw in fh:
            line = raw.rstrip(b"\r\n")
            if len(line) < 2 or line[1:2] != b"\t" or line[0:1] not in (b"D", b"S", b"E"):
                continue
            tab2 = line.find(b"\t", 2)
            if tab2 < 0:
                continue
            g = int(line[2:tab2])
            per_game[g] = fnv1a64_update(per_game.get(g, FNV1A_OFFSET), line + b"\n")
    fold = FNV1A_OFFSET
    out = {0: f"{fold:016x}"}
    for g in range(n_games):
        roll = per_game.get(g, FNV1A_OFFSET)
        fold = fnv1a64_update(fold, struct.pack("<Q", roll))
        out[g + 1] = f"{fold:016x}"
    return out


def run_once(core, binary, args, out_prefix, use_perf, extra_env=None):
    """Runs one engine process pinned to `core`; returns its measures."""
    perf_out = out_prefix + ".perf"
    cmd = ["taskset", "-c", str(core)]
    if use_perf:
        cmd += ["perf", "stat", "-x,", "-e", "instructions:u,cycles:u", "-o", perf_out, "--"]
    cmd += [binary] + args
    env = dict(os.environ, GOMAXPROCS="1")
    if extra_env:
        env.update(extra_env)
    with open(out_prefix + ".stdout", "w") as so, open(out_prefix + ".stderr", "w") as se:
        t0 = time.monotonic_ns()
        p = subprocess.Popen(cmd, stdout=so, stderr=se, env=env)
        _, status, ru = os.wait4(p.pid, 0)
        t1 = time.monotonic_ns()
    code = os.waitstatus_to_exitcode(status)
    if code != 0:
        die(f"{' '.join(cmd)} exited {code}: {open(out_prefix + '.stderr').read()[-2000:]}")
    stats = last_json(open(out_prefix + ".stdout").read())
    instr = None
    cyc = None
    if use_perf and os.path.isfile(perf_out):
        for line in open(perf_out):
            f = line.split(",")
            if len(f) > 2 and "instructions" in f[2] and f[0].strip().isdigit():
                instr = int(f[0])
            if len(f) > 2 and "cycles" in f[2] and f[0].strip().isdigit():
                cyc = int(f[0])
    return {
        "wall_ns": t1 - t0,
        "cpu_ns": int((ru.ru_utime + ru.ru_stime) * 1e9),
        "maxrss_kb": ru.ru_maxrss,
        "instructions": instr,
        "cycles": cyc,
        "games": stats.get("games"),
        "turns": stats.get("turns"),
        "decisions": stats.get("decisions"),
        "stalls": stats.get("stalls"),
        "self_secs": stats.get("secs", stats.get("cpu_s")),
        "self_clock": "wall" if "secs" in stats else ("cpu" if "cpu_s" in stats else None),
        "trace_hash": stats.get("trace_hash"),
        "policy": stats.get("policy"),
    }


def measure_floor(core, binary, args, out_prefix, use_perf, extra_env=None):
    """Zero-game floor, measured bare, plus a counters-only pass under perf stat.

    floor_wall_s, the floor's CPU time and floor_rss_kb are compared with the bare sweep and
    warm runs, so the `perf stat` wrapper must not be part of them; instructions and cycles
    can only come from perf, so a second zero-game pass supplies just those two fields.
    """
    fl = run_once(core, binary, args, out_prefix, False, extra_env=extra_env)
    if use_perf:
        counted = run_once(core, binary, args, out_prefix + "-perf", True, extra_env=extra_env)
        fl["instructions"] = counted["instructions"]
        fl["cycles"] = counted["cycles"]
    return fl


def digest_lines(path):
    with open(path) as fh:
        return [ln.rstrip("\n") for ln in fh if ln.strip()]


def read_seed_file(path):
    seeds = []
    with open(path) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            seeds.append(int(line))
    if not seeds:
        die(f"{path}: empty seed list")
    return seeds


def write_seed_file(path, seeds):
    with open(path, "w") as fh:
        fh.write("\n".join(str(s) for s in seeds) + "\n")


def summarise(values):
    v = [x for x in values if x is not None and not (isinstance(x, float) and math.isnan(x))]
    if not v:
        return None
    mean = statistics.fmean(v)
    sd = statistics.stdev(v) if len(v) > 1 else 0.0
    return {"median": statistics.median(v), "mean": mean, "stdev": sd, "cv": (sd / mean) if mean else None,
            "min": min(v), "max": max(v), "n": len(v)}


def diff(a, b, key):
    if a.get(key) is None or b.get(key) is None:
        return None
    return b[key] - a[key]


def ratio(num, den):
    return (num / den) if (num is not None and den) else None


# ---------------------------------------------------------------- parity helpers

def find_parity_py(explicit, engines):
    """Locate tools/xengine/parity/parity.py from --parity-py, env, or known tree roots."""
    cands = []
    if explicit:
        cands.append(explicit)
    gx_dir = os.environ.get("GX_GAUSSIAN_DIR", "")
    if gx_dir:
        cands.append(os.path.join(gx_dir, "tools", "xengine", "parity", "parity.py"))
    here = os.path.dirname(os.path.abspath(__file__))
    for up in range(6):
        root = os.path.abspath(os.path.join(here, *([".."] * up)))
        cands.append(os.path.join(root, "tools", "xengine", "parity", "parity.py"))
        cands.append(os.path.join(root, "parity", "parity.py"))
    for name, path in engines:
        if name == "gaussian":
            d = os.path.dirname(path)
            for _ in range(6):
                cands.append(os.path.join(d, "tools", "xengine", "parity", "parity.py"))
                d = os.path.dirname(d)
    for c in cands:
        if c and os.path.isfile(c):
            return os.path.realpath(c)
    die("cannot locate tools/xengine/parity/parity.py (pass --parity-py or set GX_GAUSSIAN_DIR)")


def parse_deck_txt(path):
    """Parse a .txt deck into commanders, main [(count, name)], and expanded card list."""
    commanders, hdr_commanders, cards = [], [], []
    section = "main"
    with open(path) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#") or line.startswith("//"):
                continue
            low = line.lower()
            if low.startswith("commander:"):
                name = line.split(":", 1)[1].strip()
                if name:
                    commanders.append(name)
                    hdr_commanders.append(name)
                continue
            hdr = low.rstrip(":").strip()
            if hdr in ("commander", "commanders", "[commander]"):
                section = "commander"
                continue
            if hdr in ("deck", "main", "mainboard", "main deck", "[deck]", "[main]"):
                section = "main"
                continue
            if hdr in ("sideboard", "maybeboard", "considering", "[sideboard]"):
                section = None
                continue
            if section is None:
                continue
            cnt, name = 1, line
            sp = line.find(" ")
            if sp > 0 and line[:sp].rstrip("xX").isdigit():
                cnt = int(line[:sp].rstrip("xX"))
                name = line[sp + 1:].strip()
            for marker in (" (", " ["):
                idx = name.find(marker)
                if idx >= 0:
                    name = name[:idx].strip()
            if "|" in name:
                name = name.split("|", 1)[0].strip()
            if not name or cnt <= 0:
                continue
            if section == "commander":
                commanders.extend([name] * cnt)
            else:
                cards.append((cnt, name))
    # Avoid duplicating a commander that appeared in both `COMMANDER:` and the card list.
    for cmd in hdr_commanders:
        clow = cmd.lower()
        for i, (cnt, name) in enumerate(cards):
            if name.lower() == clow:
                if cnt > 1:
                    cards[i] = (cnt - 1, name)
                else:
                    cards.pop(i)
                break
    expanded = list(commanders)
    for cnt, name in cards:
        expanded.extend([name] * cnt)
    return {"stem": os.path.splitext(os.path.basename(path))[0],
            "file": os.path.basename(path), "commanders": commanders,
            "cards": cards, "expanded": expanded}


def make_land_classifier():
    """Classify land cards using GORGE_CARDS/cardsfolder when present, else basic lands."""
    cardsfolder = os.path.join(os.environ.get("GORGE_CARDS", ""), "cardsfolder")
    has_corpus = os.path.isdir(cardsfolder)
    cache = {}

    def is_land(name):
        if name in BASICS:
            return True
        if not has_corpus:
            return False
        key = name.strip().lower()
        if key in cache:
            return cache[key]
        front = name.split("//")[0].strip().lower()
        slug = re.sub(r"[\s\-]+", "_", re.sub(r"[^a-z0-9 \-]+", "", front).strip())
        val = False
        if slug:
            p = os.path.join(cardsfolder, slug[0], slug + ".txt")
            if os.path.isfile(p):
                with open(p, errors="replace") as fh:
                    for ln in fh:
                        if ln.startswith("Types:"):
                            val = "Land" in ln.split(":", 1)[1].split()
                            break
        cache[key] = val
        return val

    return is_land


def deck_basic(deck):
    counts = {b: 0 for b in BASICS}
    for cnt, name in deck["cards"]:
        if name in counts:
            counts[name] += cnt
    best = max(BASICS, key=lambda b: (counts[b], -BASICS.index(b)))
    return best if counts[best] > 0 else "Wastes"


def write_deck_txt(path, deck, seats):
    with open(path, "w") as fh:
        if seats == 4 and deck["commanders"]:
            fh.write("Commander\n")
            for cmd in deck["commanders"]:
                fh.write(f"1 {cmd}\n")
            fh.write("Deck\n")
        for cnt, name in deck["cards"]:
            fh.write(f"{cnt} {name}\n")


def load_chance_exclude(path):
    out = {}
    if not path:
        return out
    with open(path) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split("\t")
            if parts[0].lower() in ("deck", "deck_id"):
                continue
            if len(parts) >= 2:
                dkey, card = parts[0].strip(), parts[1].strip()
                eng = parts[2].strip() if len(parts) >= 3 else "config"
                why = parts[3].strip() if len(parts) >= 4 else "chance"
            else:
                dkey, card, eng, why = "*", line, "config", "chance"
            out[(dkey.lower(), card.lower())] = (dkey, card, eng, why)
    return out


def static_chance_check(engines, decks_dir, seats, work):
    """Run `--check` on engines that support it and collect any chance/random refusals."""
    found = {}
    for name, binary in engines:
        if name not in ("gaussian", "third-party", "third-party-lto"):
            continue
        r = subprocess.run([binary, "--check", "--seats", str(seats), "--decks", decks_dir],
                           capture_output=True, text=True)
        raw = r.stdout + "\n" + r.stderr
        with open(os.path.join(work, f"check-{name}.out"), "w") as fh:
            fh.write(raw)
        for line in raw.splitlines():
            parts = line.strip().split("\t")
            if len(parts) < 3 or parts[0].lower() in ("deck", "deck_id"):
                continue
            dkey, card, why = parts[0].strip(), parts[1].strip(), parts[2].strip()
            if card != "*" and any(w in why.lower() for w in CHANCE_WORDS):
                found[(dkey.lower(), card.lower())] = (dkey, card, name, why)
    return found


def trace_chance_cards(trace_path, start_games, decks_by_stem, engine_name):
    """Map `X g k chance ...` lines back to the card whose cast/activation caused them."""
    found = {}
    last_src = {}
    with open(trace_path) as fh:
        for raw in fh:
            line = raw.rstrip("\r\n")
            if not line or line.startswith("# "):
                continue
            p = line.split("\t")
            tag = p[0]
            if tag == "D" and len(p) == 10:
                g = int(p[1])
                purpose = int(p[5], 16)
                action = int(p[9], 16)
                act = (action >> 56) & 0xFF
                ref = (action >> 40) & 0xFFFF
                if act in (0x10, 0x30, 0x40) and 16 <= ref < 0x4000:
                    last_src[g] = ref
                else:
                    pref = (purpose >> 40) & 0xFFFF
                    if 16 <= pref < 0x4000:
                        last_src[g] = pref
            elif tag == "X" and len(p) == 5 and p[3] == "chance":
                g = int(p[1])
                ref = last_src.get(g)
                if ref is None or g >= len(start_games):
                    continue
                seat = (ref - 16) // 128
                pos = (ref - 16) % 128
                seats_list = start_games[g].get("seats", [])
                if seat >= len(seats_list):
                    continue
                sd = seats_list[seat]
                order = list(sd.get("commanders", [])) + list(sd.get("hand", [])) + list(sd.get("library", []))
                if pos >= len(order):
                    continue
                stem = os.path.splitext(os.path.basename(sd["deck"]))[0]
                deck = decks_by_stem.get(stem)
                idx = order[pos]
                if deck is None or idx >= len(deck["expanded"]):
                    continue
                card = deck["expanded"][idx]
                found[(stem.lower(), card.lower())] = (stem, card, engine_name, f"chance: {p[4]}")
    return found


def apply_chance_filter(orig_decks, excluded, out_decks_dir, seats, is_land):
    """Replace excluded cards with each deck's basic land and enforce the 60% nonland floor."""
    os.makedirs(out_decks_dir, exist_ok=True)
    filtered = {}
    per_deck = []
    min_ret = 1.0
    below = []
    for deck in orig_decks:
        stem = deck["stem"]
        stem_low = stem.lower()
        basic = deck_basic(deck)
        for cmd in deck["commanders"]:
            if (stem_low, cmd.lower()) in excluded or ("*", cmd.lower()) in excluded:
                die(f"chance filter dropped commander of {stem}: library shuffles need a shared random stream first (gaussian has Tape in crates/gx-state/src/rng.rs)")
        orig_nonland = sum(1 for c in deck["commanders"] if not is_land(c)) + sum(
            cnt for cnt, c in deck["cards"] if not is_land(c))
        dropped_copies, dropped_nonland = 0, 0
        new_cards = []
        for cnt, name in deck["cards"]:
            if (stem_low, name.lower()) in excluded or ("*", name.lower()) in excluded:
                dropped_copies += cnt
                if not is_land(name):
                    dropped_nonland += cnt
                new_cards.append((cnt, basic))
            else:
                new_cards.append((cnt, name))
        kept_nonland = orig_nonland - dropped_nonland
        ret = (kept_nonland / orig_nonland) if orig_nonland > 0 else 1.0
        min_ret = min(min_ret, ret)
        rec = {"deck": stem, "orig_nonland": orig_nonland, "dropped_copies": dropped_copies,
               "dropped_nonland": dropped_nonland, "kept_nonland": kept_nonland,
               "retention_pct": round(100.0 * ret, 2)}
        per_deck.append(rec)
        if ret < MIN_NONLAND_RETENTION:
            below.append(rec)
        expanded = list(deck["commanders"])
        for cnt, name in new_cards:
            expanded.extend([name] * cnt)
        fdeck = {"stem": stem, "file": deck["file"], "commanders": list(deck["commanders"]),
                 "cards": new_cards, "expanded": expanded}
        write_deck_txt(os.path.join(out_decks_dir, deck["file"]), fdeck, seats)
        filtered[stem] = fdeck
    return filtered, {"per_deck": per_deck, "excluded_count": len(excluded),
                      "min_retention_pct": round(100.0 * min_ret, 2),
                      "passed_60pct": not below, "below_60pct": below}


def write_excluded_tsv(path, excluded):
    with open(path, "w") as fh:
        fh.write("deck\tcard\tengine\treason\n")
        for _, (dkey, card, eng, why) in sorted(excluded.items()):
            fh.write(f"{dkey}\t{card}\t{eng}\t{why}\n")


def canon_args(name, seats, decks_dir, games, policy, seeds_path, start_path, trace_path="",
               start_out="", facts_out="", facts_path="", verbose=False, digest_path=""):
    """Build engine-specific CLI flags for a canonical parity or perf-mode invocation."""
    args = ["--seats", str(seats), "--decks", decks_dir, "--games", str(games), "--policy", policy]
    if name == "gaussian":
        args += ["--seed-list", seeds_path]
        if start_out:
            args += ["--start-out", start_out]
        if facts_out:
            args += ["--facts-out", facts_out]
        if facts_path:
            args += ["--facts", facts_path]
        if digest_path:
            args += ["--digest", digest_path]
    else:
        args += ["--start", start_path]
        if facts_path:
            args += ["-facts", facts_path]
    if trace_path:
        args += ["--trace", trace_path]
        if verbose:
            args += ["--trace-verbose"]
    return args


def engine_env(name, manifest, start_sha=""):
    env = {}
    if start_sha:
        env["XENGINE_START_SHA256"] = start_sha
    if manifest and isinstance(manifest.get("engines"), dict):
        commit = (manifest["engines"].get(name) or {}).get("commit")
        if commit:
            env["XENGINE_ENGINE_COMMIT"] = str(commit)
    return env


def count_chance_games(trace_path):
    """Count distinct games in a trace file that emitted an `X ... chance` record."""
    games = set()
    with open(trace_path) as fh:
        for raw in fh:
            line = raw.rstrip("\r\n")
            if not line or line.startswith("# "):
                continue
            p = line.split("\t")
            if p[0] == "X" and len(p) >= 5 and p[3] == "chance":
                games.add(int(p[1]))
    return len(games)


def resolve_cards_dir(explicit=""):
    """Locate the gorge corpus directory (with cardsfolder/) from --cards, GORGE_CARDS, or repo .cards."""
    cands = []
    if explicit:
        cands.append(explicit)
    env_cards = os.environ.get("GORGE_CARDS", "")
    if env_cards:
        cands.append(env_cards)
    here = os.path.dirname(os.path.abspath(__file__))
    cands.append(os.path.join(os.path.dirname(here), ".cards"))
    for c in cands:
        if c and os.path.isdir(os.path.join(c, "cardsfolder")):
            return os.path.realpath(c)
    return ""


_REFUSAL_PLACEHOLDERS = frozenset({"", "-", "*"})


def _distinct_refused_cards(rows):
    """Return distinct refused card names (lowercased), excluding placeholder tokens."""
    return {
        p[1].strip().lower()
        for p in rows
        if len(p) >= 2 and p[1].strip() not in _REFUSAL_PLACEHOLDERS
    }


def _read_refusal_rows(path):
    """Read non-empty, non-header TSV rows from a refusals file."""
    rows = []
    if not os.path.isfile(path):
        return rows
    with open(path) as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split("\t")
            if parts[0].lower() in ("deck", "deck_id") and len(parts) >= 2 and parts[1].lower() in ("card", "name"):
                continue
            rows.append(parts)
    return rows


def run_sub_deck_check(decks_dir, sub_files, seats, out, engines, explicit_cards=""):
    """Run zero-stand-in deck check on *-sub.txt lists; on any refusal print counts + subs.py cmd and exit 3."""
    here = os.path.dirname(os.path.abspath(__file__))
    decks_sh = os.path.join(here, "perf-compare-decks.sh")
    if not os.path.isfile(decks_sh):
        die(f"cannot locate {decks_sh}")
    cards_dir = resolve_cards_dir(explicit_cards)
    if not cards_dir:
        die("gorge corpus missing for -sub deck check (pass --cards DIR or set GORGE_CARDS)")

    check_dir = os.path.join(out, "deck-check")
    if os.path.exists(check_dir):
        shutil.rmtree(check_dir)

    eng_map = dict(engines)
    cmd = [
        "bash", decks_sh, "--out", check_dir, "--seats", str(seats),
        "--decks", decks_dir, "--cards", cards_dir, "--min-decks", str(len(sub_files)),
    ]
    if "dirac" in eng_map:
        cmd += ["--dpod", eng_map["dirac"]]
    else:
        # dirac's block is skipped, not run: the check covers the active engines only.
        cmd += ["--no-dpod"]
    if "gaussian" in eng_map:
        cmd += ["--gaussian", eng_map["gaussian"]]
    if "third-party" in eng_map:
        cmd += ["--third-party", eng_map["third-party"]]
    elif "third-party-lto" in eng_map:
        cmd += ["--third-party", eng_map["third-party-lto"]]

    r = subprocess.run(cmd, capture_output=True, text=True)
    rep_path = os.path.join(check_dir, "report.json")
    if not os.path.isfile(rep_path):
        die(f"deck check failed without report.json: {r.stderr.strip()[-2000:]}")
    with open(rep_path) as fh:
        rep = json.load(fh)

    refusals_dir = os.path.join(check_dir, "work", "refusals")
    os.makedirs(refusals_dir, exist_ok=True)

    # Belt-and-suspenders: any data row in dirac's substitutions.tsv counts as a dirac refusal.
    has_subst_rows = False
    subst_path = os.path.join(check_dir, "work", "dpod-out", "substitutions.tsv")
    if os.path.isfile(subst_path):
        subst_rows = _read_refusal_rows(subst_path)
        if subst_rows:
            has_subst_rows = True
            dirac_ref = os.path.join(refusals_dir, "dirac.tsv")
            existing = _read_refusal_rows(dirac_ref)
            seen = {(p[0], p[1].lower()) for p in existing if len(p) >= 2}
            to_add = []
            for p in subst_rows:
                if len(p) >= 2 and (p[0], p[1].lower()) not in seen:
                    seen.add((p[0], p[1].lower()))
                    why = p[4] if len(p) >= 5 else "substituted"
                    to_add.append(f"{p[0]}\t{p[1]}\tdirac\t{why}\n")
            if to_add:
                with open(dirac_ref, "a") as fh:
                    fh.writelines(to_add)

    engines_order = list(rep.get("engines") or [])
    refused_counts = {}
    non_empty_refusals = []
    for eng in engines_order:
        rpath = os.path.join(refusals_dir, f"{eng}.tsv")
        rows = _read_refusal_rows(rpath)
        distinct_cards = _distinct_refused_cards(rows)
        rep_total = sum(
            d.get("per_engine", {}).get(eng, {}).get("refused_total", 0)
            for d in rep.get("decks", [])
        )
        refused_counts[eng] = len(distinct_cards) if rows else rep_total
        if rows:
            non_empty_refusals.append((eng, rpath))

    # Pick up any extra non-empty refusals file written under work/refusals.
    seen_engs = {eng for eng, _ in non_empty_refusals}
    if os.path.isdir(refusals_dir):
        for fn in sorted(os.listdir(refusals_dir)):
            if not fn.endswith(".tsv"):
                continue
            eng = fn[:-4]
            if eng in seen_engs:
                continue
            rpath = os.path.join(refusals_dir, fn)
            rows = _read_refusal_rows(rpath)
            if rows:
                non_empty_refusals.append((eng, rpath))
                if eng not in refused_counts:
                    distinct_cards = _distinct_refused_cards(rows)
                    refused_counts[eng] = len(distinct_cards)
                    engines_order.append(eng)

    any_refusal = (
        rep.get("surviving_decks", 0) < rep.get("input_decks", len(sub_files))
        or any(v > 0 for v in refused_counts.values())
        or bool(non_empty_refusals)
        or has_subst_rows
    )
    if any_refusal:
        for eng in engines_order:
            print(f"refused {eng}: {refused_counts.get(eng, 0)} cards", flush=True)
        stems = ",".join(f[:-len("-sub.txt")] for f in sub_files)
        subs_cmd = (
            f"python3 -I tools/decks/subs.py --lists <precon ids dir> --stems {stems} "
            f"--out <ids dir> --names-out <names dir> --carddb <file> "
            f"--engines gorge,dirac --prev <ids dir>"
        )
        for _, rpath in non_empty_refusals:
            subs_cmd += f" --exclude {rpath}"
        print(subs_cmd, flush=True)
        sys.exit(3)

    if r.returncode != 0:
        die(f"deck check exited {r.returncode} without refusals: {r.stderr.strip()[-2000:]}")

    return {
        "passed": True,
        "check_dir": check_dir,
        "report": rep_path,
        "engines": engines_order,
        "input_decks": rep.get("input_decks", len(sub_files)),
        "surviving_decks": rep.get("surviving_decks", len(sub_files)),
    }


def run_parity_compare(parity_py, traces, out_json, perf_path=None, skipped=None):
    cmd = [sys.executable, "-I", parity_py, "compare"]
    for eng, path in sorted(traces.items()):
        cmd += ["--trace", f"{eng}={path}"]
    if perf_path:
        cmd += ["--perf", perf_path]
    cmd += ["--out", out_json]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        die(f"parity.py compare failed: {r.stderr.strip()[-2000:]}")
    if r.stdout.strip():
        print(r.stdout.strip(), flush=True)
    with open(out_json, encoding="utf-8") as fh:
        doc = json.load(fh)
    if skipped:
        doc["skipped_engines"] = dict(sorted(skipped.items()))
        with open(out_json, "w", encoding="utf-8") as fh:
            json.dump(doc, fh, indent=1, sort_keys=True)
            fh.write("\n")
    return doc


def self_check_parity_trace(parity_py, policy, traces, work):
    """Verify a trace compared with itself is 100% identical (once per policy)."""
    if not traces:
        return
    eng = "gaussian" if "gaussian" in traces else sorted(traces)[0]
    tr_path = traces[eng]
    tag = POLICY_TAG[policy]
    out_json = os.path.join(work, f"selfcheck-{tag}.json")
    cmd = [
        sys.executable, "-I", parity_py, "compare",
        "--trace", f"self-a={tr_path}",
        "--trace", f"self-b={tr_path}",
        "--out", out_json,
    ]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        die(f"parity self-check failed for {policy} ({eng}): {r.stderr.strip()[-2000:]}")
    with open(out_json, encoding="utf-8") as fh:
        doc = json.load(fh)
    a = doc["all"]
    ok = (
        a["identical"] == a["games_compared"]
        and not a["class_histogram"]
        and (a["games_compared"] == 0 or a["identical_rate"] == 1.0)
    )
    if not ok:
        die(
            f"parity self-check failed for {policy} ({eng}): "
            f"{a['identical']}/{a['games_compared']} identical, classes={a['class_histogram']}"
        )


def print_parity_dry_run(a, out, decks_dir, engines, seats, parity_py, seeds_path, n_parity):
    """Print the parity phase's planned engine and compare commands without running engines."""
    if a.payment != "own":
        paymod.print_dry_run(a, out, decks_dir, engines, seats, parity_py, seeds_path, n_parity,
                             canon_args=canon_args, skips=skips,
                             skip_reason=THIRD_PARTY_HEURISTIC_SKIP)
        return
    ordered = [e for e in engines if e[0] == "gaussian"] + [e for e in engines if e[0] != "gaussian"]
    start_path = os.path.join(out, "start.jsonl")
    facts_path = os.path.join(out, "facts.tsv")
    parity_dir = os.path.join(out, "parity")
    for policy in PARITY_POLICIES:
        tag = POLICY_TAG[policy]
        traces = {}
        saw_tp = False
        for name, binary in ordered:
            if skips(policy, name):
                saw_tp = saw_tp or (name == "third-party")
                print(f"{name}: canon-heuristic skipped ({THIRD_PARTY_HEURISTIC_SKIP})", flush=True)
                continue
            tr_path = os.path.join(parity_dir, f"{name}.{tag}.trace")
            traces[name] = tr_path
            want_start_out = start_path if (name == "gaussian" and policy == "canon-fixed") else ""
            want_facts_out = facts_path if (name == "gaussian" and policy == "canon-fixed") else ""
            want_facts = facts_path if policy == "canon-heuristic" else ""
            args = canon_args(
                name, seats, decks_dir, n_parity, policy, seeds_path, start_path,
                trace_path=tr_path, start_out=want_start_out, facts_out=want_facts_out,
                facts_path=want_facts, verbose=a.trace_verbose,
            )
            print(shlex.join([binary] + args), flush=True)
        if policy == "canon-heuristic" and not saw_tp:
            print(f"third-party: canon-heuristic skipped ({THIRD_PARTY_HEURISTIC_SKIP})", flush=True)
        out_json = os.path.join(out, f"parity-{tag}.json")
        cmp_cmd = ["python3", "-I", parity_py, "compare"]
        for eng, path in sorted(traces.items()):
            cmp_cmd += ["--trace", f"{eng}={path}"]
        cmp_cmd += ["--out", out_json]
        print(shlex.join(cmp_cmd), flush=True)


def run_parity_phase(a, out, work, core, engines, orig_decks, seats, parity_py, manifest,
                     seeds, n_parity, skip_chance_filter=False):
    """Run chance filter (unless skipped for -sub lists), start/facts generation, traces, and parity.py compare."""
    parity_dir = os.path.join(out, "parity")
    os.makedirs(parity_dir, exist_ok=True)
    plan = paymod.Plan(a.payment, parity_dir)
    start_path = os.path.join(out, "start.jsonl")
    facts_path = os.path.join(out, "facts.tsv")
    excluded_path = os.path.join(out, "excluded.tsv")
    parity_seeds_path = os.path.join(work, "seeds-parity.txt")
    write_seed_file(parity_seeds_path, seeds[:n_parity])

    cur_decks_dir = os.path.realpath(a.decks)
    decks_by_stem = {d["stem"]: d for d in orig_decks}
    excluded = {}
    is_land = None
    filtered_decks_dir = os.path.join(parity_dir, "decks")

    if skip_chance_filter:
        cf_info = {
            "skipped": True,
            "reason": "substituted decks (chance cards excluded from substitute pool)",
            "per_deck": [],
            "excluded_count": 0,
            "min_retention_pct": 100.0,
            "passed_60pct": True,
            "below_60pct": [],
            "rounds": 0,
        }
    else:
        is_land = make_land_classifier()
        excluded = load_chance_exclude(a.chance_exclude)
        # Static --check chance filter pass.
        excluded.update(static_chance_check(engines, cur_decks_dir, seats, work))
        decks_by_stem, cf_info = apply_chance_filter(orig_decks, excluded, filtered_decks_dir, seats, is_land)
        write_excluded_tsv(excluded_path, excluded)
        if not cf_info["passed_60pct"]:
            bad = cf_info["below_60pct"][0]
            die(f"chance filter dropped {bad['deck']} to {bad['retention_pct']:.1f}% nonland "
                f"({bad['kept_nonland']}/{bad['orig_nonland']} < 60.0%): library shuffles need a shared "
                f"random stream first (gaussian has Tape in crates/gx-state/src/rng.rs)")
        cur_decks_dir = filtered_decks_dir

    # Ordered engine list: gaussian first so it writes start.jsonl and facts.tsv before the others read them.
    ordered = [e for e in engines if e[0] == "gaussian"] + [e for e in engines if e[0] != "gaussian"]
    ordered = plan.roster(ordered)
    traces_by_policy = {}
    parity_hashes = {}
    prefix_hashes = {}
    parity_runs = {}
    parity_stdout = {}
    policy_skipped = {}
    start_sha = ""
    facts_sha = ""
    cf_rounds = 0
    max_rounds = 1 if skip_chance_filter else MAX_CHANCE_ROUNDS

    for flt_round in range(1, max_rounds + 1):
        cf_rounds = flt_round
        traces_by_policy = {p: {} for p in PARITY_POLICIES}
        parity_hashes = {p: {} for p in PARITY_POLICIES}
        prefix_hashes = {p: {} for p in PARITY_POLICIES}
        parity_runs = {p: {} for p in PARITY_POLICIES}
        parity_stdout = {p: {} for p in PARITY_POLICIES}
        policy_skipped = {}
        start_games = []

        for policy in PARITY_POLICIES:
            tag = POLICY_TAG[policy]
            pol_skips = {}
            for name, binary in ordered:
                if skips(policy, name):
                    pol_skips[name] = THIRD_PARTY_HEURISTIC_SKIP
                    print(f"{name}: canon-heuristic skipped ({THIRD_PARTY_HEURISTIC_SKIP})", flush=True)
                    continue
                tr_path = plan.trace(name, tag)
                pre = os.path.join(work, f"parity-{name}-{tag}")
                want_start_out = start_path if (name == "gaussian" and policy == "canon-fixed") else ""
                want_facts_out = facts_path if (name == "gaussian" and policy == "canon-fixed") else ""
                want_facts = facts_path if policy == "canon-heuristic" else ""
                args = canon_args(plan.base(name), seats, cur_decks_dir, n_parity, policy,
                                  parity_seeds_path, start_path, trace_path=tr_path,
                                  start_out=want_start_out, facts_out=want_facts_out,
                                  facts_path=want_facts, verbose=a.trace_verbose)
                args += plan.extra_args(name, tag)
                m = run_once(core, binary, args, pre, False,
                             extra_env=engine_env(plan.base(name), manifest, start_sha))
                if want_start_out:
                    start_sha = sha256(start_path)
                    with open(start_path) as sfh:
                        start_games = [json.loads(ln) for ln in sfh if ln.strip()]
                    if len(start_games) != n_parity:
                        die(f"gaussian wrote {len(start_games)} start lines, expected {n_parity}")
                if want_facts_out:
                    if not os.path.isfile(facts_path):
                        die(f"gaussian did not write {facts_path}")
                    facts_sha = sha256(facts_path)
                ph = trace_prefix_hashes(tr_path, n_parity)
                reported = m.get("trace_hash")
                if reported and reported != ph[n_parity]:
                    die(f"parity {name} {policy}: stdout trace_hash {reported} != trace digest {ph[n_parity]}")
                traces_by_policy[policy][name] = tr_path
                parity_hashes[policy][name] = reported or ph[n_parity]
                prefix_hashes[policy][name] = ph
                parity_runs[policy][name] = m
                parity_stdout[policy][name] = pre + ".stdout"
                print(f"parity {policy} {name}: {n_parity} games, trace_hash={parity_hashes[policy][name]}", flush=True)
            if policy == "canon-heuristic" and "third-party" not in pol_skips:
                pol_skips["third-party"] = THIRD_PARTY_HEURISTIC_SKIP
                print(f"third-party: canon-heuristic skipped ({THIRD_PARTY_HEURISTIC_SKIP})", flush=True)
            if pol_skips:
                policy_skipped[policy] = pol_skips

        if skip_chance_filter:
            break

        # Scan traces for any random draws after the deal and drop offending cards.
        new_chance = {}
        for policy in PARITY_POLICIES:
            for name, tr_path in traces_by_policy[policy].items():
                for key, val in trace_chance_cards(tr_path, start_games, decks_by_stem, name).items():
                    if key not in excluded:
                        new_chance[key] = val
        if not new_chance:
            break
        excluded.update(new_chance)
        if flt_round >= max_rounds:
            # The decks and start.jsonl traced this round are the ones the timed rounds play;
            # rewriting them now would leave every timed row on a start that no trace covers.
            write_excluded_tsv(excluded_path, excluded)
            cards = ", ".join(sorted({val[1] for val in new_chance.values()}))
            die(f"chance filter did not converge in {max_rounds} rounds: {cards}")
        decks_by_stem, cf_info = apply_chance_filter(orig_decks, excluded, filtered_decks_dir, seats, is_land)
        write_excluded_tsv(excluded_path, excluded)
        print(f"chance filter round {flt_round}: dropped {len(new_chance)} new card(s), "
              f"min nonland retention {cf_info['min_retention_pct']:.1f}%", flush=True)
        if not cf_info["passed_60pct"]:
            bad = cf_info["below_60pct"][0]
            die(f"chance filter dropped {bad['deck']} to {bad['retention_pct']:.1f}% nonland "
                f"({bad['kept_nonland']}/{bad['orig_nonland']} < 60.0%): library shuffles need a shared "
                f"random stream first (gaussian has Tape in crates/gx-state/src/rng.rs)")

    if not skip_chance_filter:
        cf_info["rounds"] = cf_rounds
        cf_info["excluded_tsv"] = excluded_path
    chance_excluded_by_engine = {
        policy: {name: count_chance_games(tr_path) for name, tr_path in sorted(traces_by_policy[policy].items())}
        for policy in PARITY_POLICIES
    }
    parity_docs = {}
    for policy in PARITY_POLICIES:
        tag = POLICY_TAG[policy]
        self_check_parity_trace(parity_py, policy, traces_by_policy[policy], work)
        out_json = os.path.join(out, f"parity-{tag}.json")
        if a.payment == "own":
            parity_docs[policy] = run_parity_compare(
                parity_py, traces_by_policy[policy], out_json, skipped=policy_skipped.get(policy)
            )
        else:
            parity_docs[policy] = paymod.compare(
                parity_py, plan, traces_by_policy[policy], out_json, tag, work,
                skipped=policy_skipped.get(policy), stdout=parity_stdout[policy],
            )

    return {
        "decks_dir": cur_decks_dir,
        "start_path": start_path,
        "start_sha256": start_sha,
        "facts_path": facts_path,
        "facts_sha256": facts_sha,
        "games": n_parity,
        "chance_filter": cf_info,
        "chance_excluded_by_engine": chance_excluded_by_engine,
        "policy_skipped": policy_skipped,
        "traces": traces_by_policy,
        "parity_hashes": parity_hashes,
        "prefix_hashes": prefix_hashes,
        "parity_runs": parity_runs,
        "parity_stdout": parity_stdout,
        "payment": a.payment,
        "pay_policy_diff": paymod.totals(parity_docs),
        "pay_offer_diff": paymod.totals(parity_docs, "pay_offer_diff"),
        "docs": parity_docs,
    }


def make_summary_row(rs, floor_rss, sweep_rows, games_g, policy=None, expected_hash=None):
    """Build one engine summary row; invalid trace_hash marks it `different game` and clears metrics."""
    valid = all(x.get("valid", True) for x in rs) and bool(rs)
    if valid:
        row = {k: summarise([x[k] for x in rs]) for k in METRICS}
    else:
        row = {k: None for k in METRICS}
    row["peak_rss_kb"] = max(x["peak_rss_kb"] for x in rs) if rs else None
    row["floor_rss_kb"] = floor_rss
    row["deterministic"] = all(x["deterministic"] for x in rs) and all(s["deterministic"] for s in sweep_rows)
    row["all_rounds_quiet"] = all(x["quiet"] for x in rs)
    row["games_g"] = games_g
    if policy is not None:
        row["policy"] = policy
        row["valid"] = valid
        row["status"] = "valid" if valid else "different game"
        row["expected_trace_hash"] = expected_hash
        row["trace_hash"] = rs[0].get("trace_hash") if rs else None
    return row


def cmd_run(argv):
    ap = argparse.ArgumentParser(prog="perf-compare-run.py run")
    ap.add_argument("--out", required=True)
    ap.add_argument("--decks", required=True)
    ap.add_argument("--cards", default="", help="gorge corpus directory (default GORGE_CARDS or .cards)")
    ap.add_argument("--seats", type=int, default=0, help="seat count (default 4 with --parity, else 2)")
    ap.add_argument("--parity", action="store_true", help="run parity phase first, then timed canon perf rows")
    ap.add_argument("--parity-only", action="store_true", help="run parity phase only (skip timed rounds)")
    ap.add_argument("--dry-run", action="store_true", help="print planned parity commands without running engines")
    ap.add_argument("--payment", default="own", choices=list(paymod.PAYMENTS),
                    help="own: every engine pays its own way (default, today's numbers); "
                         "follow: each leader records its payments and each follower pays them; "
                         "both: follow plus the own-versus-own pairs")
    ap.add_argument("--batch-games", type=int, default=0,
                    help="with --payment follow|both and --parity-only: play the seed list in "
                         "batches of N seeds, one invocation per batch (needs --seed-list)")
    ap.add_argument("--parity-games", type=int, default=0, help="games for parity traces (0: auto)")
    ap.add_argument("--parity-py", default="", help="path to tools/xengine/parity/parity.py")
    ap.add_argument("--seed-list", default="", help="input seed list file (one u64 per line)")
    ap.add_argument("--trace-verbose", action="store_true", help="pass --trace-verbose during parity traces")
    ap.add_argument("--perf-policies", default="canon-fixed canon-random",
                    help="canonical policies for timed perf rounds in --parity mode")
    ap.add_argument("--chance-exclude", default="", help="pre-existing chance-filter exclusion list")
    ap.add_argument("--skip-engine", action="append", default=[], help="record NAME=REASON as skipped")
    ap.add_argument("--rounds", type=int, default=6)
    ap.add_argument("--target-secs", type=float, default=3.0)
    ap.add_argument("--min-games", type=int, default=40)
    ap.add_argument("--max-games", type=int, default=20000)
    ap.add_argument("--warm-games", type=int, default=20)
    ap.add_argument("--games", type=int, default=0, help="fixed G for every engine (0: size per engine)")
    ap.add_argument("--core", type=int, default=-1)
    ap.add_argument("--sweep", default="1 8 all")
    ap.add_argument("--instructions", default="auto", choices=["auto", "perf", "none"])
    ap.add_argument("--manifest", default="")
    ap.add_argument("--check", default="", help="the quietness check's output, recorded as is")
    ap.add_argument("engines", nargs="+")
    a = ap.parse_args(argv)
    if a.parity_only:
        a.parity = True
    seats = a.seats if a.seats > 0 else (4 if a.parity else 2)

    out = os.path.realpath(a.out)
    if out == "/tmp" or out.startswith("/tmp/"):
        die(f"--out must never be under /tmp (got {out})")
    decks = os.path.realpath(a.decks)
    deck_files = sorted(f for f in os.listdir(decks) if f.endswith(".txt"))
    sub_files = [f for f in deck_files if f.endswith("-sub.txt")]
    is_sub_decks = bool(sub_files)
    if is_sub_decks:
        deck_files = sub_files
    if len(deck_files) < seats:
        die(f"--decks {decks}: need {seats} *.txt lists")

    engines = []
    skipped_engines = {}
    for spec in a.skip_engine:
        sn, eq, reason = spec.partition("=")
        if sn and eq:
            skipped_engines[sn] = reason
    for spec in a.engines:
        name, _, path = spec.partition("=")
        if not name or not path:
            die(f"bad engine spec: {spec}")
        canon_seats = CANON_SEATS.get(name)
        if a.parity and canon_seats is not None and seats not in canon_seats:
            reason = (f"canonical driver seats {'/'.join(str(n) for n in canon_seats)} only "
                      f"(run uses --seats {seats})")
            skipped_engines[name] = reason
            print(f"parity: skipping {name}: {reason}", flush=True)
            continue
        if not a.dry_run and not os.access(path, os.X_OK):
            die(f"binary not executable: {spec}")
        engines.append((name, path if a.dry_run else os.path.realpath(path)))
    if a.parity and not any(n == "third-party" for n, _ in engines) and "third-party" not in skipped_engines:
        skipped_engines["third-party"] = "not provided (quarantine box only)"
        print("parity: skipping third-party: not provided (quarantine box only)", flush=True)
    if not engines:
        die("no active engine binaries left to run")
    if a.parity and not any(n == "gaussian" for n, _ in engines):
        die("--parity requires gaussian=<path> to deal start.jsonl")
    if a.dry_run:
        if not a.parity:
            die("--dry-run requires --parity or --parity-only")
        input_seeds = read_seed_file(a.seed_list) if a.seed_list else None
        if a.parity_games > 0:
            n_parity = a.parity_games
        elif input_seeds is not None:
            n_parity = len(input_seeds)
        elif a.parity_only:
            n_parity = a.games if a.games > 0 else 10
        elif a.games > 0:
            n_parity = 3 * a.games
        else:
            n_parity = max(a.min_games, 40)
        parity_py = find_parity_py(a.parity_py, engines)
        seeds_path = os.path.realpath(a.seed_list) if a.seed_list else os.path.join(out, "work", "seeds-parity.txt")
        print_parity_dry_run(a, out, decks, engines, seats, parity_py, seeds_path, n_parity)
        return

    if a.batch_games > 0:
        if a.payment == "own":
            die("--batch-games needs --payment follow or both (the own phase plays one batch)")
        if not a.parity_only:
            die("--batch-games needs --parity-only: the timed rounds play one trace per engine")
        if not a.seed_list:
            die("--batch-games needs --seed-list (a batch is a slice of the seed list)")
        paymod.run_batches(os.path.abspath(__file__), argv, out, read_seed_file(a.seed_list),
                           a.batch_games, a.payment, SCHEMA, WARNING)
        return

    phys = physical_cores()
    core = a.core if a.core >= 0 else phys[-1]
    use_perf, perf_note = False, "not requested"
    if not a.parity_only and a.instructions in ("auto", "perf"):
        use_perf, perf_note = perf_works()
        if a.instructions == "perf" and not use_perf:
            die(f"--instructions perf: {perf_note}")
    os.makedirs(os.path.join(out, "work"), exist_ok=True)
    os.makedirs(os.path.join(out, "digests"), exist_ok=True)
    work = os.path.join(out, "work")
    host = {
        "cpu_model": cpu_model(), "physical_cores": len(phys), "logical_cores": os.cpu_count(),
        "kernel": platform.release(), "load1_before": load1(), "pinned_core": core,
        "instructions": use_perf, "instructions_note": perf_note,
        "timestamp_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "quiet_check": a.check,
    }
    manifest = json.load(open(a.manifest)) if a.manifest and os.path.isfile(a.manifest) else None

    input_seeds = read_seed_file(a.seed_list) if a.seed_list else None
    parity_info = None
    deck_check_info = None
    active_decks_dir = decks
    parity_py = find_parity_py(a.parity_py, engines) if a.parity else ""

    if a.parity:
        if is_sub_decks:
            deck_check_info = run_sub_deck_check(decks, sub_files, seats, out, engines, explicit_cards=a.cards)
        orig_decks = [parse_deck_txt(os.path.join(decks, f)) for f in deck_files]
        if a.parity_games > 0:
            n_parity = a.parity_games
        elif input_seeds is not None:
            n_parity = len(input_seeds)
        elif a.parity_only:
            n_parity = a.games if a.games > 0 else 10
        elif a.games > 0:
            n_parity = 3 * a.games
        else:
            n_parity = max(a.min_games, 40)
        p_seeds = list(input_seeds) if input_seeds is not None else list(range(1, n_parity + 1))
        while len(p_seeds) < n_parity:
            p_seeds.append(p_seeds[-1] + 1)
        parity_info = run_parity_phase(a, out, work, core, engines, orig_decks, seats,
                                       parity_py, manifest, p_seeds, n_parity,
                                       skip_chance_filter=is_sub_decks)
        active_decks_dir = parity_info["decks_dir"]

    if a.parity_only:
        seeds_path = os.path.join(out, "seed-list.txt")
        write_seed_file(seeds_path, p_seeds[:parity_info["games"]])
        host["load1_after"] = load1()
        active_files = sorted(f for f in os.listdir(active_decks_dir) if f.endswith(".txt"))
        parity_doc = {
            "start_file": parity_info["start_path"],
            "start_sha256": parity_info["start_sha256"],
            "facts_file": parity_info["facts_path"],
            "facts_sha256": parity_info["facts_sha256"],
            "games": parity_info["games"],
            "chance_filter": parity_info["chance_filter"],
            "chance_excluded_by_engine": parity_info["chance_excluded_by_engine"],
            "skipped_engines": skipped_engines,
            "skipped_by_policy": parity_info["policy_skipped"],
            "payment": a.payment,
            "pay_policy_diff": parity_info["pay_policy_diff"],
            "pay_policy_diff_total": sum(parity_info["pay_policy_diff"].values()),
            "pay_offer_diff": parity_info["pay_offer_diff"],
            "pay_offer_diff_total": sum(parity_info["pay_offer_diff"].values()),
            "traces": parity_info["traces"],
            "trace_hashes": parity_info["parity_hashes"],
        }
        for pol in PARITY_POLICIES:
            parity_doc[pol] = parity_info["docs"][pol]
        if deck_check_info is not None:
            parity_doc["deck_check"] = deck_check_info
        doc = {
            "schema": SCHEMA, "warning": WARNING, "host": host,
            "config": {
                "decks_dir": active_decks_dir,
                "decks": {f: sha256(os.path.join(active_decks_dir, f)) for f in active_files},
                "seats": seats, "rounds": 0, "target_secs": a.target_secs, "games_g": {},
                "seed_list": seeds_path, "seed_list_sha256": sha256(seeds_path), "sweep": [],
                "engines": [{"name": n, "bin": b, "bin_sha256": sha256(b)} for n, b in engines],
                "manifest": manifest, "parity": True, "parity_only": True, "payment": a.payment,
            },
            "parity": parity_doc,
            "floor": {}, "warm": {}, "startup": {}, "runs": [], "rounds": [], "sweep": [], "summary": {}, "digests": {},
        }
        with open(os.path.join(out, "results.json"), "w") as fh:
            json.dump(doc, fh, indent=1)
            fh.write("\n")
        print(f"perf-compare: wrote {os.path.join(out, 'results.json')}")
        return

    # Timed phase: either canonical perf mode (on parity start.jsonl) or legacy fixed mode.
    perf_policies = [p for p in re.split(r"[\s,]+", a.perf_policies.strip()) if p] if a.parity else [None]
    for p in perf_policies:
        if p is not None and p not in PARITY_POLICIES:
            die(f"unknown policy in --perf-policies: {p}")

    def fixed_args(games, seeds_file, digest):
        return ["--seats", str(seats), "--decks", active_decks_dir, "--games", str(games),
                "--seed-list", seeds_file, "--digest", digest]

    warm_seeds = os.path.join(work, "seeds-warm.txt")
    warm_n = min(a.warm_games, parity_info["games"]) if a.parity else a.warm_games
    write_seed_file(warm_seeds, list(range(1, warm_n + 1)))

    # 1. Memory floor and warm run; the warm run sizes G.
    floor, warm, games_g = {}, {}, {}
    for name, binary in engines:
        pre = os.path.join(work, f"floor-{name}")
        if a.parity:
            fargs = canon_args(name, seats, active_decks_dir, 0, "canon-fixed",
                               warm_seeds, parity_info["start_path"])
            floor[name] = measure_floor(core, binary, fargs, pre, use_perf,
                                        extra_env=engine_env(name, manifest, parity_info["start_sha256"]))
            w = parity_info["parity_runs"]["canon-fixed"][name]
            w_games = parity_info["games"]
        else:
            floor[name] = measure_floor(core, binary, fixed_args(0, warm_seeds, pre + ".tsv"), pre, use_perf)
            pre = os.path.join(work, f"warm-{name}")
            w = run_once(core, binary, fixed_args(a.warm_games, warm_seeds, pre + ".tsv"), pre, False)
            w_games = a.warm_games
        warm[name] = w
        if a.games > 0:
            g = a.games
        else:
            per = (w["self_secs"] or max(w["wall_ns"] - floor[name]["wall_ns"], 1) / 1e9) / max(w_games, 1)
            g = int(math.ceil(a.target_secs / max(per, 1e-7)))
            g = max(a.min_games, min(a.max_games, g))
        games_g[name] = g + (g % 2)  # even: seatings balanced
        print(f"{name}: G={games_g[name]} (warm {w_games} games, floor RSS {floor[name]['maxrss_kb']} KB)", flush=True)

    n_seeds = 3 * max(games_g.values())
    if a.parity:
        n_seeds = max(n_seeds, parity_info["games"])
    seed_vals = list(input_seeds) if input_seeds is not None else list(range(1, n_seeds + 1))
    while len(seed_vals) < n_seeds:
        seed_vals.append(seed_vals[-1] + 1)
    seeds = os.path.join(out, "seed-list.txt")
    write_seed_file(seeds, seed_vals[:n_seeds])

    # In --parity mode, extend into work/start-perf.jsonl when any engine needs 3*G > n_parity,
    # keeping out/start.jsonl byte-identical to the parity traces' header sha256.
    start_path = parity_info["start_path"] if a.parity else ""
    start_sha = parity_info["start_sha256"] if a.parity else ""
    expected_hashes = parity_info["prefix_hashes"] if a.parity else {}
    if a.parity and n_seeds > parity_info["games"]:
        gx_bin = dict(engines)["gaussian"]
        with open(start_path) as fh:
            old_lines = fh.readlines()
        ext_start = os.path.join(work, "start-perf.jsonl")
        pre = os.path.join(work, "start-extend")
        args = canon_args("gaussian", seats, active_decks_dir, n_seeds, "canon-fixed",
                          seeds, ext_start, start_out=ext_start)
        run_once(core, gx_bin, args, pre, False, extra_env=engine_env("gaussian", manifest))
        with open(ext_start) as fh:
            new_lines = fh.readlines()
        if new_lines[:len(old_lines)] != old_lines:
            die("extended start-perf.jsonl differs from parity start.jsonl on shared prefix")
        start_path = ext_start
        start_sha = sha256(start_path)
    if a.parity:
        for policy in perf_policies:
            tag = POLICY_TAG[policy]
            want_facts = parity_info["facts_path"] if policy == "canon-heuristic" else ""
            for name, binary in engines:
                if skips(policy, name):
                    continue
                need = 3 * games_g[name]
                if need <= parity_info["games"]:
                    continue
                ref_tr = os.path.join(work, f"ref-{name}-{tag}.trace")
                pre = os.path.join(work, f"ref-{name}-{tag}")
                args = canon_args(name, seats, active_decks_dir, need, policy,
                                  seeds, start_path, trace_path=ref_tr, facts_path=want_facts)
                m = run_once(core, binary, args, pre, False,
                             extra_env=engine_env(name, manifest, start_sha))
                ph = trace_prefix_hashes(ref_tr, need)
                if ph[parity_info["games"]] != parity_info["parity_hashes"][policy][name]:
                    die(f"extended trace for {name} {policy} diverged from parity prefix")
                if m.get("trace_hash") and m["trace_hash"] != ph[need]:
                    die(f"extended trace for {name} {policy}: stdout hash mismatch")
                expected_hashes[policy][name] = ph

    # 2. Rounds: G and 3G per engine (and per perf policy in --parity mode), rotated order.
    runs, rounds = [], []
    canon_dig = {}
    for policy in perf_policies:
        ptag = POLICY_TAG[policy] if policy else "fixed"
        for r in range(a.rounds):
            l1 = load1()
            quiet = l1 / len(phys) < 0.1
            for pos in range(len(engines)):
                name, binary = engines[(pos + r) % len(engines)]
                if skips(policy, name):
                    continue
                g = games_g[name]
                res = {}
                want_facts = parity_info["facts_path"] if (a.parity and policy == "canon-heuristic") else ""
                for tag, n in (("g", g), ("3g", 3 * g)):
                    pre = os.path.join(work, f"r{r}-{ptag}-{name}-{tag}")
                    dig = os.path.join(out, "digests", f"r{r}-{ptag}-{name}-{tag}.tsv")
                    if a.parity:
                        args = canon_args(name, seats, active_decks_dir, n, policy,
                                          seeds, start_path, facts_path=want_facts,
                                          digest_path=dig if name == "gaussian" else "")
                        m = run_once(core, binary, args, pre, use_perf,
                                     extra_env=engine_env(name, manifest, start_sha))
                        exp_h = expected_hashes[policy][name].get(n)
                        got_h = m.get("trace_hash")
                        ok_h = bool(got_h and exp_h and got_h == exp_h)
                        if m["games"] is not None and m["games"] != n:
                            die(f"{name} {policy} round {r} {tag}: asked {n} games, stats say {m['games']}")
                        m.update({"engine": name, "policy": policy, "round": r, "order_pos": pos,
                                  "run": tag, "games_asked": n, "load1_before_round": l1,
                                  "expected_trace_hash": exp_h, "trace_hash_ok": ok_h,
                                  "status": "valid" if ok_h else "different game",
                                  "deterministic": ok_h})
                    else:
                        m = run_once(core, binary, fixed_args(n, seeds, dig), pre, use_perf)
                        lines = digest_lines(dig)
                        m.update({"engine": name, "round": r, "order_pos": pos, "run": tag, "games_asked": n,
                                  "digest_lines": len(lines), "digest_sha256": sha256(dig), "load1_before_round": l1})
                        if len(lines) != n or (m["games"] is not None and m["games"] != n):
                            die(f"{name} round {r} {tag}: asked {n} games, digest has {len(lines)}, stats say {m['games']}")
                        if name not in canon_dig:
                            canon_dig[name] = lines
                        common = min(len(lines), len(canon_dig[name]))
                        m["deterministic"] = lines[:common] == canon_dig[name][:common]
                        if m["deterministic"] and len(lines) > len(canon_dig[name]):
                            canon_dig[name] = lines
                    runs.append(m)
                    res[tag] = m
                gg, g3 = res["g"], res["3g"]
                dg = 2 * g
                ddec = diff(gg, g3, "decisions")
                dturns = diff(gg, g3, "turns")
                dwall = diff(gg, g3, "wall_ns")
                dinstr = diff(gg, g3, "instructions")
                dcyc = diff(gg, g3, "cycles")
                self_ns = (g3["self_secs"] * 1e9 / (3 * g)) if (g3["self_secs"] is not None) else None
                rnd_rec = {
                    "engine": name, "round": r, "order_pos": pos, "games_g": g, "quiet": quiet, "load1": l1,
                    "wall_ns_per_game": dwall / dg,
                    "wall_ns_per_decision": ratio(dwall, ddec),
                    "wall_ns_per_turn": ratio(dwall, dturns),
                    "cpu_ns_per_game": diff(gg, g3, "cpu_ns") / dg,
                    "instructions_per_game": ratio(dinstr, dg),
                    "instructions_per_decision": ratio(dinstr, ddec),
                    "cycles_per_game": ratio(dcyc, dg),
                    "ipc": ratio(dinstr, dcyc),
                    "turns_per_game": ratio(dturns, dg),
                    "decisions_per_game": ratio(ddec, dg),
                    "self_ns_per_game": self_ns,
                    "self_clock": g3["self_clock"],
                    "peak_rss_kb": max(gg["maxrss_kb"], g3["maxrss_kb"]),
                    "stalls_3g": g3["stalls"],
                    "deterministic": gg["deterministic"] and g3["deterministic"],
                }
                if a.parity:
                    ok_r = gg["trace_hash_ok"] and g3["trace_hash_ok"]
                    rnd_rec.update({"policy": policy, "trace_hash_g": gg["trace_hash"],
                                    "trace_hash_3g": g3["trace_hash"], "trace_hash": g3["trace_hash"],
                                    "trace_hash_ok": ok_r, "valid": ok_r,
                                    "status": "valid" if ok_r else "different game"})
                rounds.append(rnd_rec)
                note = "" if not a.parity else (f" [{rnd_rec['status']} {g3['trace_hash']}]")
                print(f"round {r + 1}/{a.rounds} {name}" + (f" ({policy})" if policy else "")
                      + f": {dwall / dg / 1e3:.1f} us/game"
                      + (f", {dinstr / dg / 1e6:.2f} M instr/game" if dinstr is not None else "") + note,
                      flush=True)

    # 3. Core sweep: N pinned copies at once, G and 3G games each (differenced over 2G so start-up cancels).
    sweep = []
    levels = []
    for tok in a.sweep.split():
        n = len(phys) if tok == "all" else int(tok)
        if 1 <= n <= len(phys) and n not in levels:
            levels.append(n)
    sweep_policy = perf_policies[0]
    sweep_skipped = {}

    def run_sweep_batch(name, binary, n_cores, n_games, tag):
        procs = []
        t0 = time.monotonic_ns()
        for w in range(n_cores):
            pre = os.path.join(work, f"sweep-{name}-c{n_cores}-{tag}-w{w}")
            if a.parity:
                want_facts = parity_info["facts_path"] if sweep_policy == "canon-heuristic" else ""
                sargs = canon_args(name, seats, active_decks_dir, n_games, sweep_policy, seeds, start_path,
                                   facts_path=want_facts)
                env = dict(os.environ, GOMAXPROCS="1", **engine_env(name, manifest, start_sha))
            else:
                sargs = fixed_args(n_games, seeds, pre + ".tsv")
                env = dict(os.environ, GOMAXPROCS="1")
            cmd = ["taskset", "-c", str(phys[w]), binary] + sargs
            so, se = open(pre + ".stdout", "w"), open(pre + ".stderr", "w")
            procs.append((subprocess.Popen(cmd, stdout=so, stderr=se, env=env), pre, so, se))
        ok = True
        for p, pre, so, se in procs:
            ok &= p.wait() == 0
            so.close()
            se.close()
        t1 = time.monotonic_ns()
        if not ok:
            die(f"sweep failed: {name} at {n_cores} cores ({tag})")
        if a.parity:
            exp_n = expected_hashes[sweep_policy][name].get(n_games)
            det = all(last_json(open(pre + ".stdout").read()).get("trace_hash") == exp_n
                      for _, pre, _, _ in procs)
        else:
            ref = canon_dig[name][:n_games] if name in canon_dig else digest_lines(procs[0][1] + ".tsv")
            det = all(digest_lines(pre + ".tsv") == ref for _, pre, _, _ in procs)
        return (t1 - t0) / 1e9, det

    for name, binary in engines:
        if skips(sweep_policy, name):
            sweep_skipped[name] = THIRD_PARTY_HEURISTIC_SKIP
            print(f"{name}: sweep ({sweep_policy}) skipped ({THIRD_PARTY_HEURISTIC_SKIP})", flush=True)
            continue
        g = games_g[name]
        for n in sorted(levels):
            wall_g, det_g = run_sweep_batch(name, binary, n, g, "g")
            wall_3g, det_3g = run_sweep_batch(name, binary, n, 3 * g, "3g")
            dwall = wall_3g - wall_g
            dg = 2 * g
            play_per_core = (dg / dwall) if dwall > 0 else None
            play_agg = (n * dg / dwall) if dwall > 0 else None
            play_us = (dwall * 1e6 / dg) if dwall > 0 else None
            sweep.append({
                "engine": name, "cores": n, "games_per_worker": g,
                "wall_s": wall_g, "wall_g_s": wall_g, "wall_3g_s": wall_3g,
                "play_games_per_worker": dg, "play_wall_s": dwall,
                "play_aggregate_games_per_s": play_agg,
                "play_per_core_games_per_s": play_per_core,
                "play_us_per_game": play_us,
                "aggregate_games_per_s": n * g / wall_g,
                "per_core_games_per_s": g / wall_g,
                "deterministic": det_g and det_3g,
            })
            play_str = f"{play_agg:.1f} play" if play_agg is not None else "n/a play"
            print(f"sweep {name} x{n}: {play_str}, {n * g / wall_g:.1f} raw games/s aggregate", flush=True)

    summary_by_policy = {}
    if a.parity:
        for policy in perf_policies:
            ps = {}
            for name, _ in engines:
                if skips(policy, name):
                    continue
                rs = [x for x in rounds if x["engine"] == name and x.get("policy") == policy]
                sw = [s for s in sweep if s["engine"] == name] if policy == sweep_policy else []
                ps[name] = make_summary_row(rs, floor[name]["maxrss_kb"], sw, games_g[name],
                                            policy=policy, expected_hash=expected_hashes[policy][name].get(3 * games_g[name]))
            summary_by_policy[policy] = ps
        summary = summary_by_policy[perf_policies[0]]
        # Refresh parity-*.json with valid perf rows joined per policy.
        for policy in PARITY_POLICIES:
            if policy not in summary_by_policy:
                continue
            tag = POLICY_TAG[policy]
            valid_only = {k: v for k, v in summary_by_policy[policy].items() if v.get("valid")}
            tmp_perf = os.path.join(work, f"perf-join-{tag}.json")
            with open(tmp_perf, "w") as fh:
                json.dump({"summary": valid_only}, fh)
            out_json = os.path.join(out, f"parity-{tag}.json")
            if a.payment == "own":
                parity_info["docs"][policy] = run_parity_compare(
                    parity_py, parity_info["traces"][policy], out_json, perf_path=tmp_perf,
                    skipped=parity_info["policy_skipped"].get(policy),
                )
            else:
                parity_info["docs"][policy] = paymod.compare(
                    parity_py, paymod.Plan(a.payment, os.path.join(out, "parity")),
                    parity_info["traces"][policy], out_json, tag, work, perf_path=tmp_perf,
                    skipped=parity_info["policy_skipped"].get(policy),
                    stdout=parity_info["parity_stdout"][policy],
                )
    else:
        summary = {}
        for name, _ in engines:
            rs = [x for x in rounds if x["engine"] == name]
            sw = [s for s in sweep if s["engine"] == name]
            summary[name] = make_summary_row(rs, floor[name]["maxrss_kb"], sw, games_g[name])

    startup = build_startup(floor, runs, sweep, games_g, [n for n, _ in engines])
    host["load1_after"] = load1()
    skipped_by_policy = {}
    if a.parity:
        skipped_by_policy = {pol: dict(sk) for pol, sk in (parity_info["policy_skipped"] or {}).items()}
        if sweep_skipped:
            skipped_by_policy.setdefault(sweep_policy, {}).update(sweep_skipped)
    active_files = sorted(f for f in os.listdir(active_decks_dir) if f.endswith(".txt"))
    doc = {
        "schema": SCHEMA, "warning": WARNING, "host": host,
        "config": {
            "decks_dir": active_decks_dir,
            "decks": {f: sha256(os.path.join(active_decks_dir, f)) for f in active_files},
            "seats": seats, "rounds": a.rounds, "target_secs": a.target_secs, "games_g": games_g,
            "seed_list": seeds, "seed_list_sha256": sha256(seeds), "sweep": levels,
            "engines": [{"name": n, "bin": b, "bin_sha256": sha256(b)} for n, b in engines],
            "manifest": manifest, "parity": a.parity, "payment": a.payment,
        },
        "floor": floor, "warm": warm, "startup": startup, "runs": runs, "rounds": rounds, "sweep": sweep, "summary": summary,
        "digests": {} if a.parity else {n: os.path.join(out, "digests", f"r0-fixed-{n}-3g.tsv") for n, _ in engines},
    }
    if a.parity:
        doc["summary_by_policy"] = summary_by_policy
        parity_doc = {
            "start_file": parity_info["start_path"],
            "start_sha256": parity_info["start_sha256"],
            "facts_file": parity_info["facts_path"],
            "facts_sha256": parity_info["facts_sha256"],
            "games": parity_info["games"],
            "chance_filter": parity_info["chance_filter"],
            "chance_excluded_by_engine": parity_info["chance_excluded_by_engine"],
            "skipped_engines": skipped_engines,
            "skipped_by_policy": skipped_by_policy,
            "payment": a.payment,
            "pay_policy_diff": parity_info["pay_policy_diff"],
            "pay_policy_diff_total": sum(parity_info["pay_policy_diff"].values()),
            "pay_offer_diff": parity_info["pay_offer_diff"],
            "pay_offer_diff_total": sum(parity_info["pay_offer_diff"].values()),
            "traces": parity_info["traces"],
            "trace_hashes": parity_info["parity_hashes"],
        }
        for pol in PARITY_POLICIES:
            parity_doc[pol] = parity_info["docs"][pol]
        if deck_check_info is not None:
            parity_doc["deck_check"] = deck_check_info
        doc["parity"] = parity_doc
    with open(os.path.join(out, "results.json"), "w") as fh:
        json.dump(doc, fh, indent=1)
        fh.write("\n")
    print(f"perf-compare: wrote {os.path.join(out, 'results.json')}")


def build_startup(floor, runs, sweep, games_g, engines_order=None):
    """Per-engine start-up metrics: floor wall, floor instructions, floor RSS, share of G-game run."""
    if not floor:
        return {}
    names = list(engines_order) if engines_order else list(floor.keys())
    out = {}
    for name in names:
        fl = floor.get(name)
        if not fl:
            continue
        fl_wall = fl["wall_ns"] / 1e9 if fl.get("wall_ns") is not None else None
        fl_rss_kb = fl.get("maxrss_kb")
        fl_rss_mb = (fl_rss_kb / 1024.0) if fl_rss_kb is not None else None
        fl_instr = fl.get("instructions")
        fl_cyc = fl.get("cycles")

        # G-run median wall and (3*I(G) - I(3G))/2 instruction intercept from paired runs.
        g_walls = []
        by_pair = {}
        for r in (runs or []):
            if r.get("engine") != name:
                continue
            tag = r.get("run")
            if tag == "g" and r.get("wall_ns") is not None:
                g_walls.append(r["wall_ns"] / 1e9)
            if tag in ("g", "3g") and r.get("instructions") is not None:
                key = (r.get("policy"), r.get("round"))
                by_pair.setdefault(key, {})[tag] = r["instructions"]
        intercepts = [
            (3 * pair["g"] - pair["3g"]) / 2.0
            for pair in by_pair.values()
            if "g" in pair and "3g" in pair
        ]
        intercept_instr = statistics.median(intercepts) if intercepts else None

        sw1 = next((s for s in (sweep or []) if s.get("engine") == name and s.get("cores") == 1), None)
        sw1_wall = sw1.get("wall_s") if sw1 else None
        g_wall = statistics.median(g_walls) if g_walls else sw1_wall
        share_g = (fl_wall / g_wall) if (fl_wall is not None and g_wall) else None
        share_sw1 = (fl_wall / sw1_wall) if (fl_wall is not None and sw1_wall) else None
        out[name] = {
            "floor_wall_s": fl_wall,
            "floor_instructions": fl_instr,
            "floor_cycles": fl_cyc,
            "intercept_instructions": intercept_instr,
            "floor_rss_kb": fl_rss_kb,
            "floor_rss_mb": fl_rss_mb,
            "games_g": (games_g or {}).get(name),
            "g_run_wall_s": g_wall,
            "startup_share_of_g": share_g,
            "sweep_1c_wall_s": sw1_wall,
            "startup_share_of_sweep_1c": share_sw1,
        }
    return out


def fmt(s, scale=1.0, unit=""):
    if not s:
        return "-"
    return f"{s['median'] / scale:.3g}{unit} (cv {100 * (s['cv'] or 0):.1f}%, {s['min'] / scale:.3g}-{s['max'] / scale:.3g})"


def print_perf_table(summary, title=None):
    if not summary:
        return
    if title:
        print()
        print(f"### {title}")
        print()
    has_hash = any("trace_hash" in s or "status" in s for s in summary.values())
    if has_hash:
        print("| Engine | status | trace_hash | us/game | ns/decision | M instr/game | instr/decision | IPC | turns/game | decisions/game | self-timed us/game | peak RSS MB | floor RSS MB | det. | quiet |")
        print("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
    else:
        print("| Engine | us/game | ns/decision | M instr/game | instr/decision | IPC | turns/game | decisions/game | self-timed us/game | peak RSS MB | floor RSS MB | det. | quiet |")
        print("|---|---|---|---|---|---|---|---|---|---|---|---|---|")
    for name, s in summary.items():
        if s.get("status") == "different game" or s.get("valid") is False:
            th = s.get("trace_hash") or "-"
            print(f"| {name} | **different game** | `{th}` | - | - | - | - | - | - | - | - | - | - | NO | - |")
            continue
        peak = f"{s['peak_rss_kb'] / 1024:.0f}" if s.get("peak_rss_kb") is not None else "-"
        flr = f"{s['floor_rss_kb'] / 1024:.0f}" if s.get("floor_rss_kb") is not None else "-"
        core_cells = (f"{fmt(s['wall_ns_per_game'], 1e3)} | {fmt(s['wall_ns_per_decision'])} | "
                      f"{fmt(s['instructions_per_game'], 1e6)} | {fmt(s['instructions_per_decision'])} | "
                      f"{fmt(s.get('ipc'))} | "
                      f"{fmt(s['turns_per_game'])} | {fmt(s['decisions_per_game'])} | "
                      f"{fmt(s['self_ns_per_game'], 1e3)} | {peak} | {flr} | "
                      f"{'yes' if s['deterministic'] else 'NO'} | {'yes' if s['all_rounds_quiet'] else 'NO'}")
        if has_hash:
            st = s.get("status", "valid")
            th = s.get("trace_hash") or "-"
            print(f"| {name} | {st} | `{th}` | {core_cells} |")
        else:
            print(f"| {name} | {core_cells} |")


def print_startup_section(doc):
    startup = doc.get("startup")
    if not startup:
        startup = build_startup(
            doc.get("floor"), doc.get("runs"), doc.get("sweep"),
            (doc.get("config") or {}).get("games_g"),
        )
    if not startup:
        return
    print()
    print("## Start-up")
    print()
    print("| Engine | floor wall s | floor G instr | floor RSS MB | G games | G-run wall s | start-up share of G |")
    print("|---|---:|---:|---:|---:|---:|---:|")
    for name, st in startup.items():
        w = f"{st['floor_wall_s']:.3f}" if st.get("floor_wall_s") is not None else "-"
        if st.get("floor_instructions") is not None:
            ins = f"{st['floor_instructions'] / 1e9:.2f}"
        elif st.get("intercept_instructions") is not None:
            ins = f"{st['intercept_instructions'] / 1e9:.2f} (intercept)"
        else:
            ins = "-"
        rss = f"{st['floor_rss_mb']:.0f}" if st.get("floor_rss_mb") is not None else "-"
        g = str(st["games_g"]) if st.get("games_g") is not None else "-"
        gw = f"{st['g_run_wall_s']:.3f}" if st.get("g_run_wall_s") is not None else "-"
        sh = f"{100.0 * st['startup_share_of_g']:.1f}%" if st.get("startup_share_of_g") is not None else "-"
        print(f"| {name} | {w} | {ins} | {rss} | {g} | {gw} | {sh} |")


def print_sweep_section(doc):
    sweep = doc.get("sweep")
    if not sweep:
        return
    floor = doc.get("floor") or {}
    has_diff = any("wall_3g_s" in s or "play_per_core_games_per_s" in s for s in sweep)
    has_floor_sub = (not has_diff) and any(
        s.get("wall_s") is not None and s.get("games_per_worker")
        and (floor.get(s["engine"]) or {}).get("wall_ns") is not None
        for s in sweep
    )
    print()
    print("## Core sweep")
    print()
    if has_diff:
        print("Play-only columns are differenced across 3G and G runs at each core count (2G games per worker); raw columns are the G-game wall rate including start-up.")
        print()
    elif has_floor_sub:
        print("Play-only columns subtract the 1-core floor wall time from the G-game sweep wall time (legacy results without G/3G sweep runs; multi-core play-only rates are approximate until re-measured with a G/3G sweep).")
        print()
    print("| Engine | cores | play agg games/s | play per-core games/s | play us/game | raw agg games/s (incl. start-up) | raw per-core games/s (incl. start-up) | det. |")
    print("|---|---:|---:|---:|---:|---:|---:|---|")
    for s in sweep:
        if "wall_3g_s" in s or "play_per_core_games_per_s" in s:
            play_agg = s.get("play_aggregate_games_per_s")
            play_pc = s.get("play_per_core_games_per_s")
            play_us = s.get("play_us_per_game")
        else:
            play_agg = play_pc = play_us = None
            fl = floor.get(s["engine"]) or {}
            if s.get("wall_s") is not None and s.get("games_per_worker") and fl.get("wall_ns") is not None:
                play_wall = s["wall_s"] - fl["wall_ns"] / 1e9
                if play_wall > 0:
                    g = s["games_per_worker"]
                    play_pc = g / play_wall
                    play_agg = s["cores"] * play_pc
                    play_us = play_wall * 1e6 / g
        pa = f"{play_agg:.1f}" if play_agg is not None else "-"
        pp = f"{play_pc:.1f}" if play_pc is not None else "-"
        pu = f"{play_us:.1f}" if play_us is not None else "-"
        print(f"| {s['engine']} | {s['cores']} | {pa} | {pp} | {pu} | "
              f"{s['aggregate_games_per_s']:.1f} | {s['per_core_games_per_s']:.1f} | "
              f"{'yes' if s['deterministic'] else 'NO'} |")


def print_parity_section(par):
    print()
    print("## Parity")
    print()
    print(f"- start file sha256: `{par.get('start_sha256', '-')}` ({par.get('games', 0)} games)")
    if par.get("facts_sha256"):
        print(f"- facts file sha256: `{par['facts_sha256']}`")
    skipped = par.get("skipped_engines") or {}
    for eng, reason in sorted(skipped.items()):
        print(f"- skipped `{eng}`: {reason}")
    cf = par.get("chance_filter") or {}
    if cf.get("skipped"):
        print(f"- chance filter: skipped ({cf.get('reason', 'substituted decks')})")
    elif cf.get("per_deck"):
        print()
        print("Chance filter (60% nonland floor):")
        print()
        print("| Deck | Orig nonland | Dropped copies | Dropped nonland | Kept nonland | Retention |")
        print("|---|---:|---:|---:|---:|---:|")
        for r in cf["per_deck"]:
            print(f"| {r['deck']} | {r['orig_nonland']} | {r['dropped_copies']} | "
                  f"{r['dropped_nonland']} | {r['kept_nonland']} | {r['retention_pct']:.1f}% |")
    ce = par.get("chance_excluded_by_engine") or {}
    for pol in PARITY_POLICIES:
        counts = ce.get(pol)
        if counts:
            parts = ", ".join(f"{e}={n}" for e, n in sorted(counts.items()))
            print(f"- chance-excluded games ({pol}): {parts}")
    if (par.get("payment") or "own") != "own":
        paymod.print_section(par, PARITY_POLICIES)
        return
    for pol in PARITY_POLICIES:
        pdoc = par.get(pol)
        if not pdoc:
            continue
        a = pdoc["all"]
        rate = "n/a" if a["identical_rate"] is None else f"{100.0 * a['identical_rate']:.1f}%"
        depth = "n/a" if a["mean_agreement_depth"] is None else f"{a['mean_agreement_depth']:.3f}"
        print()
        print(f"### Parity: {pol}")
        print()
        for eng, reason in sorted((pdoc.get("skipped_engines") or {}).items()):
            print(f"- skipped `{eng}`: {reason}")
        if pdoc.get("skipped_engines"):
            print()
        print(f"All engines ({', '.join(pdoc['engines'])}): **{a['identical']}/{a['games_compared']}** "
              f"identical ({rate}), mean agreement depth {depth}, {a['games_excluded']} excluded.")
        print()
        print("| Pair | Compared | Excluded | Identical | Rate | Mean depth | Classes |")
        print("|---|---:|---:|---:|---:|---:|---|")
        for label, p in [("all engines", a)] + sorted(pdoc["pairs"].items()):
            pr = "n/a" if p["identical_rate"] is None else f"{100.0 * p['identical_rate']:.1f}%"
            pd = "n/a" if p["mean_agreement_depth"] is None else f"{p['mean_agreement_depth']:.3f}"
            hist = ", ".join(f"{k}={v}" for k, v in sorted(p["class_histogram"].items())) or "none"
            print(f"| {label} | {p['games_compared']} | {p['games_excluded']} | {p['identical']} | {pr} | {pd} | {hist} |")


def cmd_report(argv):
    path = ""
    it = iter(argv)
    for x in it:
        if x == "--in":
            path = next(it, "")
        elif x == "--out":
            path = os.path.join(next(it, ""), "results.json")
        else:
            path = x
    if not path or not os.path.isfile(path):
        die("report needs --in results.json or --out DIR")
    doc = json.load(open(path))
    h, c = doc["host"], doc["config"]
    print(f"> **Note:** {doc['warning']}")
    print()
    print(f"- CPU: {h['cpu_model']} ({h['physical_cores']} physical cores), kernel {h['kernel']}, pinned core {h['pinned_core']}")
    print(f"- load1 before {h['load1_before']:.2f}, after {h.get('load1_after', 0):.2f}; instructions: {h['instructions_note']}")
    print(f"- seats {c['seats']}, rounds {c['rounds']}, decks {', '.join(sorted(c['decks']))}; G per engine {c['games_g']}")
    if doc.get("summary_by_policy"):
        for pol, summ in doc["summary_by_policy"].items():
            print_perf_table(summ, title=f"Performance ({pol})")
    elif doc.get("summary"):
        print()
        print_perf_table(doc["summary"])
    print_startup_section(doc)
    print_sweep_section(doc)
    if doc.get("parity"):
        print_parity_section(doc["parity"])
    lines = {n: digest_lines(p) for n, p in (doc.get("digests") or {}).items() if os.path.isfile(p)}
    names = list(lines)
    if len(names) >= 2:
        print()
        print("## Digest agreement")
        print()
        print("Same seeds on every engine; an engine that shuffles its own way plays other games, so")
        print("agreement is expected only between engines that share a shuffle.")
        print()
        n_games = min(len(v) for v in lines.values())
        same = sum(len({lines[e][k] for e in names}) == 1 for k in range(n_games))
        print(f"- **All-engine identical games:** {same}/{n_games} ({100.0 * same / n_games if n_games else 0:.1f}%)")
        print()
        print("| Pair | Identical | First divergence |")
        print("|---|---:|---|")
        for i in range(len(names)):
            for j in range(i + 1, len(names)):
                la, lb = lines[names[i]], lines[names[j]]
                m = min(len(la), len(lb))
                eq = sum(la[k] == lb[k] for k in range(m))
                first = next((k for k in range(m) if la[k] != lb[k]), None)
                where = "none" if first is None else f"game {first} (seed {la[first].split(chr(9))[0]})"
                print(f"| {names[i]} vs {names[j]} | {eq}/{m} | {where} |")


def main():
    if len(sys.argv) < 2:
        die("usage: perf-compare-run.py run|report ...")
    if sys.argv[1] == "run":
        cmd_run(sys.argv[2:])
    elif sys.argv[1] in ("report", "--report"):
        cmd_report(sys.argv[2:])
    elif sys.argv[1].startswith("-"):
        cmd_run(sys.argv[1:])
    else:
        die("usage: perf-compare-run.py run|report ...")


if __name__ == "__main__":
    main()

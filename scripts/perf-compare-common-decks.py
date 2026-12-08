#!/usr/bin/env python3
"""perf-compare-common-decks.py: build two-seat decks every engine plays as listed.

No published deck is fully supported by all four engines of the comparison, and the
comparison takes no stand-ins. So this builds candidate decks from the cards all of
them play, then proves them with the four-engine deck check
(scripts/perf-compare-decks.sh), which is the judge: a deck it keeps has no refused card
on any engine and is played exactly as listed.

  perf-compare-common-decks.py --out DIR --dpod BIN --gaussian BIN --third-party BIN
      [--cards DIR] [--rounds 6]

1. Card pool: every card the gaussian driver compiles (`--list-cards`: name, mana value,
   colour identity, types, supertypes), that the third-party driver plays
   (`--list-cards`), and that the gorge corpus holds. Multi-face names are left out.
2. Five mono-colour 40-card decks, one per colour: 17 basic lands and 23 different
   nonland cards of exactly that colour identity, mana value 1 to 4, never legendary:
   creatures by a fixed curve (3 at one, 6 at two, 5 at three, 3 at four), then 6
   noncreature spells; each bucket in (mana value, name) order, short buckets filled
   from the rest. Chosen by shape and order, never by name.
3. The candidates are the published two-seat lists (gorge's pairs A and B and the burn
   list, labelled deck 1 to 5) and the five built decks (deck 6 to 10). The deck check
   runs over all ten; every card it reports refused (by any engine) leaves the pool and
   the built decks are built again, up to --rounds times, until the built decks pass.

Writes under --out only (never /tmp): candidates/deck-NN.txt, candidates/index.tsv
(label and source, no card names), check/ (the final deck check: report.json, decks/,
pair/), excluded.tsv. Card names appear only in these untracked outputs.
"""

import argparse
import glob
import json
import os
import re
import shutil
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
COLOURS = [(1, "W", "Plains"), (2, "U", "Island"), (4, "B", "Swamp"), (8, "R", "Mountain"), (16, "G", "Forest")]
CREATURE, LAND = 1 << 3, 1 << 8
LEGENDARY = 2
CURVE = {1: 3, 2: 6, 3: 5, 4: 3}
SPELLS = 23
NONCREATURE = 6
BASICS = 17


def die(msg):
    sys.exit(f"perf-compare-common-decks: {msg}")


def run(cmd, **kw):
    r = subprocess.run(cmd, capture_output=True, text=True, **kw)
    if r.returncode != 0:
        die(f"{' '.join(cmd)} failed: {r.stderr.strip()[-2000:]}")
    return r.stdout


def corpus_names(cardsfolder):
    names = set()
    for path in glob.glob(os.path.join(cardsfolder, "*", "*.txt")):
        try:
            with open(path, errors="replace") as fh:
                for line in fh:
                    if line.startswith("Name:"):
                        names.add(line.split(":", 1)[1].strip())
                        break
        except OSError:
            pass
    return names


def stage_published(dst):
    """The published two-seat lists, as deck-01.txt .. deck-05.txt."""
    src = os.path.join(REPO, "cmd", "enginebench", "testdata", "decks")
    go = open(os.path.join(REPO, "cmd", "enginebench", "decks.go")).read()
    order = []
    for pair in ("A", "B"):
        m = re.search(rf'"{pair}"\s*:\s*\{{\s*"([^"]+)"\s*,\s*"([^"]+)"\s*\}}', go)
        if not m:
            die(f"pair {pair} not found in cmd/enginebench/decks.go")
        order += [(f"pair {pair} deck {i}", os.path.join(src, n + ".dck")) for i, n in enumerate(m.groups(), 1)]
    order.append(("burn list", os.path.join(src, "burn.json")))
    index = []
    for k, (label, path) in enumerate(order, 1):
        cards = []
        if path.endswith(".json"):
            cards = [(c["count"], c["name"]) for c in json.load(open(path))["cards"]]
        else:
            for raw in open(path):
                line = raw.strip()
                if not line or line.startswith(("NAME:", "#")):
                    continue
                if line.lower() == "[sideboard]":
                    break
                n, rest = line.split(" ", 1)
                if rest.startswith("[") and "]" in rest:
                    rest = rest.split("]", 1)[1].strip()
                cards.append((int(n), rest.split("|", 1)[0].strip()))
        with open(os.path.join(dst, f"deck-{k:02d}.txt"), "w") as fh:
            for n, name in cards:
                fh.write(f"{n} {name}\n")
        index.append((k, f"published: {label}"))
    return index


def build(pool, bit, basic):
    """One mono-colour deck: 23 different nonland cards by the fixed curve, 17 basics."""
    mono = sorted(
        (r for r in pool if r["id"] == bit and not r["types"] & LAND and not r["super"] & LEGENDARY and 1 <= r["mv"] <= 4),
        key=lambda r: (r["mv"], r["name"]),
    )
    creatures = [r for r in mono if r["types"] & CREATURE]
    others = [r for r in mono if not r["types"] & CREATURE]
    chosen = []
    for mv, n in CURVE.items():
        chosen += [r for r in creatures if r["mv"] == mv][:n]
    chosen += others[:NONCREATURE]
    rest = [r for r in creatures + others if r not in chosen]
    chosen += rest[: max(0, SPELLS - len(chosen))]
    chosen = chosen[:SPELLS]
    if len(chosen) < SPELLS:
        return None
    lines = [f"{BASICS} {basic}"] + [f"1 {r['name']}" for r in sorted(chosen, key=lambda r: (r["mv"], r["name"]))]
    return "\n".join(lines) + "\n"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--cards", default=os.environ.get("GORGE_CARDS", os.path.join(REPO, ".cards")))
    ap.add_argument("--dpod", required=True)
    ap.add_argument("--gaussian", required=True)
    ap.add_argument("--third-party", required=True)
    ap.add_argument("--rounds", type=int, default=6)
    a = ap.parse_args()
    out = os.path.realpath(a.out)
    if out == "/tmp" or out.startswith("/tmp/"):
        die(f"--out must never be under /tmp (got {out})")
    cardsfolder = os.path.join(os.path.realpath(a.cards), "cardsfolder")
    if not os.path.isdir(cardsfolder):
        die(f"corpus missing at {cardsfolder}")
    os.makedirs(out, exist_ok=True)

    gx = [ln.split("\t") for ln in run([a.gaussian, "--list-cards"]).splitlines() if ln.count("\t") == 4]
    tp = set(run([a.third_party, "--list-cards"]).splitlines())
    corpus = corpus_names(cardsfolder)
    pool = [
        {"name": n, "mv": int(mv), "id": int(i), "types": int(t), "super": int(s)}
        for n, mv, i, t, s in gx
        if n in tp and n in corpus and "//" not in n
    ]
    print(f"card pool: gaussian {len(gx)}, third-party {len(tp)}, gorge corpus {len(corpus)}, all three {len(pool)}")

    excluded = {}
    check = None
    for rnd in range(1, a.rounds + 1):
        cand = os.path.join(out, "candidates")
        shutil.rmtree(cand, ignore_errors=True)
        os.makedirs(cand)
        index = stage_published(cand)
        live = [r for r in pool if r["name"] not in excluded]
        built = []
        for k, (bit, letter, basic) in enumerate(COLOURS, len(index) + 1):
            text = build(live, bit, basic)
            if text is None:
                print(f"round {rnd}: colour {letter}: fewer than {SPELLS} cards left")
                continue
            with open(os.path.join(cand, f"deck-{k:02d}.txt"), "w") as fh:
                fh.write(text)
            index.append((k, f"built: mono {letter}, 17 basics + 23 singletons"))
            built.append(k)
        with open(os.path.join(cand, "index.tsv"), "w") as fh:
            fh.write("label\tsource\n")
            for k, src in index:
                fh.write(f"deck {k}\t{src}\n")
        check = os.path.join(out, "check")
        shutil.rmtree(check, ignore_errors=True)
        r = subprocess.run(
            [os.path.join(HERE, "perf-compare-decks.sh"), "--out", check, "--seats", "2", "--decks", cand,
             "--cards", os.path.dirname(cardsfolder), "--dpod", a.dpod, "--gaussian", a.gaussian,
             "--third-party", a.third_party],
            capture_output=True, text=True,
        )
        rep_path = os.path.join(check, "report.json")
        if not os.path.isfile(rep_path):
            die(f"deck check wrote no report: {r.stderr.strip()[-2000:]}")
        rep = json.load(open(rep_path))
        dropped_built = [d for d in rep["decks"] if d["status"] == "dropped" and int(d["label"].split()[-1]) in built]
        # Every refused card of a built deck leaves the pool.
        new = 0
        for f in glob.glob(os.path.join(check, "work", "refusals", "*.tsv")):
            eng = os.path.basename(f)[:-4]
            for line in open(f):
                parts = line.rstrip("\n").split("\t")
                if len(parts) >= 2 and parts[1] not in excluded:
                    excluded[parts[1]] = eng
                    new += 1
        print(f"round {rnd}: built {len(built)}, dropped built {len(dropped_built)}, survivors {rep['surviving_decks']}, newly excluded {new}")
        if not dropped_built:
            break
    with open(os.path.join(out, "excluded.tsv"), "w") as fh:
        for n, eng in sorted(excluded.items()):
            fh.write(f"{n}\t{eng}\n")
    rep = json.load(open(os.path.join(check, "report.json")))
    for d in rep["decks"]:
        counts = " ".join(f"{e}={v['refused_total']}" for e, v in d["per_engine"].items())
        print(f"{d['label']}: {d['status'].upper()} {counts}")
    print(f"survivors: {', '.join(rep.get('survivors', [])) or 'none'} (labels in {os.path.join(out, 'candidates', 'index.tsv')})")
    if not rep["passed"]:
        die(f"fewer than two decks survive on all four engines; see {check}")
    print(f"pair for the runner: {os.path.join(check, 'pair')}")


if __name__ == "__main__":
    main()

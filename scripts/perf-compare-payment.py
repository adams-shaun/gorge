"""perf-compare-payment.py: the `--payment` phase of perf-compare-run.py (D13, XPAY4).

Design: `xpar-payment-design-1204.md` sections 4.2 and 6. Two engines pay the same
window differently (which sources, in which order, which colour) and no rule is broken:
any set of sources that pays the locked cost is legal (CR 106.4, 107.4, 601.2b, 601.2f-h,
605.3a), so two legal picks that differ are a policy difference. Left alone, that policy
noise is most of every first-difference census. So one engine leads and writes down each
payment it made (the `M` record, `--pay-trace`), and the other follows it
(`--pay-follow`), and each seed is played in both roles.

  --payment own     today's behaviour and today's numbers: every engine pays its own way.
  --payment follow  each leader records its payments and each follower pays them:

                      gorge-lead     gorge ~ gaussian-f, dirac ~ gaussian-f, dirac ~ gorge
                      gaussian-lead  gaussian ~ gorge-f

  --payment both    `follow`, and the own-versus-own pairs (gaussian ~ gorge,
                    gaussian ~ dirac, gorge ~ dirac) in the same document.

XPAY5 (report-only): each side also computes the set of sources its window offers at the
window's first pose. The leader writes its own into the `M` record's optional `offer` trailer,
each follower compares it with its own and counts `pay_offer_diff` -- never an `X`, never a class
-- and the runner writes the first 20 differences, with their `g k seat` keys, to
`<parity>.offer.tsv`. A source only one side offers is a report line the owner reads, not a
difference (CR 302.6, 106.6).

A `payment` class in a followed pair is a **driver defect**: the follower failed to report
a follow gap it should have written as `X follow` (parity.py marks such a field
`after-follow`, XPAY1). `--payment follow` must show none; the report prints one line per
defect so it cannot be read as noise.

Seeds run in batches (`--batch-games N`, one invocation per batch, at most four game
processes at a time) so no engine invocation outlives the ten-minute limit; a batch's
documents are summed into one `parity-<policy>.json`.

This module is the phase; perf-compare-run.py owns the flag and the calls. Every run of a
direction is one `parity.py compare`, because parity.py compares every pair of the traces
it is given and a direction is exactly one group of traces:

    gorge-lead     gorge, dirac, gaussian-f      -> 3 pairs
    gaussian-lead  gaussian, gorge-f            -> 1 pair
    own            gaussian, gorge, dirac       -> 3 pairs

and the groups are merged into one document whose every pair carries its `direction`.

No card, vendor or machine names are read here; nothing is written outside the run's own
output directory.
"""
import json
import os
import shlex
import subprocess
import sys
import time

PAYMENTS = ("own", "follow", "both")
LEAD_FLAG = {"gaussian": "--pay-trace", "gorge": "-pay-trace"}
# follower -> (its own engine, the leader whose `M` records it reads, the flag that reads them).
# A leader that pays its own way makes the other engine follow; both directions run on every
# seed (design 4.2).
FOLLOWERS = {
    "gaussian-f": ("gaussian", "gorge", "--pay-follow"),
    "gorge-f": ("gorge", "gaussian", "-pay-follow"),
}
# (direction, engines in the group). A group is one parity.py comparison; its pairs are
# every pair among its engines, which is exactly the direction's pair list (design 4.2).
DIRECTIONS = (
    ("gorge-lead", ("gorge", "dirac", "gaussian-f")),
    ("gaussian-lead", ("gaussian", "gorge-f")),
    ("own", ("gaussian", "gorge", "dirac")),
)
POLICIES = ("canon-fixed", "canon-random", "canon-heuristic")
POLICY_TAG = {"canon-fixed": "fixed", "canon-random": "random", "canon-heuristic": "heuristic"}
BATCH_LIMIT_SECS = 540  # a batch invocation must stay inside the gate's ten minutes
OFFER_LIMIT = 20  # the report keeps the first 20 offered-set differences of a policy


def die(msg):
    print(f"perf-compare: {msg}", file=sys.stderr)
    sys.exit(1)


class Plan:
    """The payment roster of one parity phase, and each run's extra CLI flags."""

    def __init__(self, mode, parity_dir):
        self.mode = mode
        self.parity_dir = parity_dir

    @property
    def follows(self):
        return self.mode in ("follow", "both")

    def base(self, name):
        """The engine whose CLI a run speaks: a follower speaks its own engine's."""
        return FOLLOWERS[name][0] if name in FOLLOWERS else name

    def trace(self, name, tag):
        return os.path.join(self.parity_dir, f"{name}.{tag}.trace")

    def roster(self, leaders):
        """The leaders as given (gaussian first), then in follow mode each leader's follower."""
        if not self.follows:
            return list(leaders)
        out = list(leaders)
        have = dict(leaders)
        for name, (_, lead, _) in FOLLOWERS.items():
            if lead in have:
                out.append((name, have[FOLLOWERS[name][0]]))
        return out

    def extra_args(self, name, tag):
        """The payment flags for one run: the leader records, the follower reads."""
        if not self.follows:
            return []
        if name in LEAD_FLAG:
            return [LEAD_FLAG[name]]
        if name in FOLLOWERS:
            _, lead, flag = FOLLOWERS[name]
            return [flag, self.trace(lead, tag)]
        return []

    def groups(self, present):
        """(direction, engines) for every direction this run can compare.

        `own` is every leader present, which is exactly today's comparison, so `both` keeps
        the own-versus-own pairs of every engine that played (a third driver included).
        """
        out = []
        for name, names in DIRECTIONS:
            if name == "own":
                if self.mode != "both":
                    continue
                have = tuple(sorted(n for n in present if n not in FOLLOWERS))
            else:
                have = tuple(n for n in names if n in present)
            if len(have) >= 2:
                out.append((name, have))
        return out


# ---------------------------------------------------------------- reading a run


def _last_json(text):
    for line in reversed(text.splitlines()):
        line = line.strip()
        if line.startswith("{"):
            try:
                return json.loads(line)
            except ValueError:
                continue
    return {}


def follower_stats(stdout_path):
    """`pay_policy_diff` (and the follow-record count) from a follower's summary line.

    gaussian prints it top-level; gorge prints the run's stats struct under `detail`.
    """
    doc = _last_json(open(stdout_path, encoding="utf-8").read()) if os.path.isfile(stdout_path) else {}
    detail = doc.get("detail") or {}
    out = {}
    diff = doc.get("pay_policy_diff", detail.get("PayPolicyDiff"))
    if isinstance(diff, int):
        out["pay_policy_diff"] = diff
    offers = doc.get("pay_offer_diff", detail.get("PayOfferDiff"))
    if isinstance(offers, int):
        out["pay_offer_diff"] = offers
    follow = doc.get("follow", detail.get("Follow"))
    if isinstance(follow, int):
        out["follow"] = follow
    return out


def follow_details(trace_path):
    """{detail: count} over a trace's own `X ... follow` records (the follower's report)."""
    counts = {}
    if not os.path.isfile(trace_path):
        return {}
    with open(trace_path, encoding="utf-8", errors="replace") as fh:
        for raw in fh:
            line = raw.rstrip("\r\n")
            if not line.startswith("X\t"):
                continue
            p = line.split("\t")
            if len(p) >= 5 and p[3] == "follow":
                counts[p[4]] = counts.get(p[4], 0) + 1
    return dict(sorted(counts.items()))


def offer_differences(trace_path, limit=OFFER_LIMIT):
    """The follower's offered-set differences, from its `<trace>.offer.tsv` (XPAY5).

    One row per window whose leader offered a different `(ref, mana type)` set than the
    follower does: `g k seat ref-only-leader ref-only-follower`. Report data only.
    """
    rows = []
    path = trace_path + ".offer.tsv"
    if not os.path.isfile(path):
        return rows
    with open(path, encoding="utf-8", errors="replace") as fh:
        for raw in fh:
            line = raw.rstrip("\r\n")
            if not line or line.startswith("#"):
                continue
            p = line.split("\t")
            if len(p) != 5:
                continue
            rows.append({"g": p[0], "k": p[1], "seat": p[2],
                         "leader_only": p[3], "follower_only": p[4]})
            if len(rows) >= limit:
                break
    return rows


def offer_path(out_json):
    """Where a policy's first offer differences are written: beside its parity document."""
    root, _ = os.path.splitext(out_json)
    return f"{root}.offer.tsv"


def write_offer_file(by_follower, path):
    """Write the first offer differences with their keys; the file always exists."""
    with open(path, "w", encoding="utf-8") as fh:
        fh.write("# follower\tg\tk\tseat\tref-only-leader\tref-only-follower\n")
        for name in sorted(by_follower):
            for r in by_follower[name]:
                fh.write(f"{name}\t{r['g']}\t{r['k']}\t{r['seat']}\t"
                         f"{r['leader_only']}\t{r['follower_only']}\n")


# ---------------------------------------------------------------- comparing


def _compare(parity_py, traces, out_path, perf_path="", skipped=None):
    cmd = [sys.executable, "-I", parity_py, "compare"]
    for eng, path in sorted(traces.items()):
        cmd += ["--trace", f"{eng}={path}"]
    if perf_path:
        cmd += ["--perf", perf_path]
    cmd += ["--out", out_path]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        die(f"parity.py compare failed: {r.stderr.strip()[-2000:]}")
    if r.stdout.strip():
        print(r.stdout.strip(), flush=True)
    with open(out_path, encoding="utf-8") as fh:
        doc = json.load(fh)
    if skipped:
        doc["skipped_engines"] = dict(sorted(skipped.items()))
    return doc


def _sum_into(into, more):
    for k, v in (more or {}).items():
        into[k] = into.get(k, 0) + v


def merge_tallies(parts):
    """Sum parity.py tallies: rates and the mean depth are recomputed, never averaged."""
    out = {"games_compared": 0, "games_excluded": 0, "excluded_by_reason": {},
           "identical": 0, "identical_rate": None, "mean_agreement_depth": None,
           "class_histogram": {}, "first_divergences": {}}
    depth_sum = 0.0
    for p in parts:
        n = p.get("games_compared") or 0
        out["games_compared"] += n
        out["games_excluded"] += p.get("games_excluded") or 0
        out["identical"] += p.get("identical") or 0
        if p.get("mean_agreement_depth") is not None:
            depth_sum += p["mean_agreement_depth"] * n
        _sum_into(out["excluded_by_reason"], p.get("excluded_by_reason"))
        _sum_into(out["class_histogram"], p.get("class_histogram"))
        for cls, rows in (p.get("first_divergences") or {}).items():
            out["first_divergences"].setdefault(cls, []).extend(rows)
    n = out["games_compared"]
    out["identical_rate"] = round(out["identical"] / n, 6) if n else None
    out["mean_agreement_depth"] = round(depth_sum / n, 6) if n else None
    out["excluded_by_reason"] = dict(sorted(out["excluded_by_reason"].items()))
    out["class_histogram"] = dict(sorted(out["class_histogram"].items()))
    out["first_divergences"] = {k: out["first_divergences"][k]
                                for k in sorted(out["first_divergences"])}
    return out


def driver_defects(pairs):
    """The `payment` class of every pair, flagged `followed` when a follower is a side.

    A followed pair must not have one at all: it means a follow gap the follower kept to
    itself instead of writing `X follow` (design section 7). A leader-only pair's payment
    classes are the ordinary policy count the report states, not a defect.
    """
    out = []
    for key, tally in sorted(pairs.items()):
        games = (tally.get("class_histogram") or {}).get("payment", 0)
        if not games:
            continue
        rows = (tally.get("first_divergences") or {}).get("payment", [])
        fields = sorted({r.get("field", "") for r in rows} - {""})
        out.append({"pair": key, "direction": tally.get("direction"), "games": games,
                    "fields": fields,
                    "followed": any(f.endswith("after-follow") for f in fields)})
    return out


def compare(parity_py, plan, traces, out_json, tag, work, skipped=None, perf_path="",
            stdout=None):
    """Compare every direction of one policy and write the merged, direction-keyed document."""
    present = set(traces)
    doc = {"schema": "", "payment": plan.mode, "engines": sorted(traces)}
    dirs, pairs, per_engine, warnings = {}, {}, {}, []
    for name, names in plan.groups(present):
        sel = {n: traces[n] for n in names}
        sub = _compare(parity_py, sel, os.path.join(work, f"dir-{name}-{tag}.json"),
                       perf_path, skipped)
        doc["schema"] = doc["schema"] or sub.get("schema", "")
        dirs[name] = {"engines": sorted(sel), "pairs": sub["pairs"], "all": sub["all"]}
        for pair, tally in sorted(sub["pairs"].items()):
            pairs[f"{name} {pair}"] = dict(tally, direction=name)
        for eng, st in (sub.get("per_engine") or {}).items():
            per_engine[eng] = st
        for w in sub.get("warnings") or []:
            if w not in warnings:
                warnings.append(w)
    doc["directions"] = dirs
    doc["pairs"] = pairs
    doc["all"] = merge_tallies([d["all"] for d in dirs.values()])
    doc["per_engine"] = per_engine
    doc["warnings"] = warnings
    if skipped:
        doc["skipped_engines"] = dict(sorted(skipped.items()))
    diff, details, offers, first = {}, {}, {}, {}
    for name in sorted(FOLLOWERS):
        if name not in present:
            continue
        path = (stdout or {}).get(name)
        st = follower_stats(path) if path else {}
        if "pay_policy_diff" in st:
            diff[name] = st["pay_policy_diff"]
        if "pay_offer_diff" in st:
            offers[name] = st["pay_offer_diff"]
        details[name] = follow_details(traces[name])
        rows = offer_differences(traces[name])
        if rows:
            first[name] = rows
    doc["pay_policy_diff"] = diff
    doc["pay_policy_diff_total"] = sum(diff.values())
    doc["pay_offer_diff"] = offers
    doc["pay_offer_diff_total"] = sum(offers.values())
    doc["offer_differences"] = first
    doc["follow_details"] = details
    doc["driver_defects"] = driver_defects(pairs)
    _write_json(out_json, doc)
    if first:
        write_offer_file(first, offer_path(out_json))
        print(f"offer differences (report-only): {offer_path(out_json)}", flush=True)
    return doc


def _write_json(path, doc):
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(doc, fh, indent=1, sort_keys=False)
        fh.write("\n")


def totals(docs, key="pay_policy_diff"):
    """`pay_policy_diff` (or `pay_offer_diff`) summed over every policy's document."""
    out = {}
    for doc in docs.values():
        _sum_into(out, doc.get(key))
    return dict(sorted(out.items()))


def merge_docs(docs):
    """Sum the documents of the same policy across seed batches."""
    docs = [d for d in docs if d]
    if not docs:
        return {}
    if len(docs) == 1:
        return docs[0]
    out = dict(docs[0])
    out["engines"] = sorted({e for d in docs for e in d.get("engines") or []})
    dirs = {}
    for d in docs:
        for name, group in (d.get("directions") or {}).items():
            cur = dirs.setdefault(name, {"engines": [], "pairs": {}, "all": []})
            cur["engines"] = sorted(set(cur["engines"]) | set(group.get("engines") or []))
            for pair, tally in (group.get("pairs") or {}).items():
                cur["pairs"].setdefault(pair, []).append(tally)
            cur["all"].append(group["all"])
    out["directions"] = {}
    for name in sorted(dirs):
        cur = dirs[name]
        out["directions"][name] = {"engines": cur["engines"], "all": merge_tallies(cur["all"]),
                                   "pairs": {p: merge_tallies(t) for p, t in sorted(cur["pairs"].items())}}
    pairs = {}
    dirs_of = {}
    for d in docs:
        for key, tally in (d.get("pairs") or {}).items():
            pairs.setdefault(key, []).append(tally)
            dirs_of.setdefault(key, tally.get("direction"))
    out["pairs"] = {k: merge_tallies(v) for k, v in sorted(pairs.items())}
    for key, direction in dirs_of.items():
        out["pairs"][key]["direction"] = direction
    out["all"] = merge_tallies([d["all"] for d in docs])
    out["warnings"] = sorted({w for d in docs for w in d.get("warnings") or []})
    diff, details, offers, first = {}, {}, {}, {}
    for d in docs:
        _sum_into(diff, d.get("pay_policy_diff"))
        _sum_into(offers, d.get("pay_offer_diff"))
        for follower, hist in (d.get("follow_details") or {}).items():
            _sum_into(details.setdefault(follower, {}), hist)
        for follower, rows in (d.get("offer_differences") or {}).items():
            first.setdefault(follower, []).extend(rows)
    out["pay_policy_diff"] = dict(sorted(diff.items()))
    out["pay_policy_diff_total"] = sum(diff.values())
    out["pay_offer_diff"] = dict(sorted(offers.items()))
    out["pay_offer_diff_total"] = sum(offers.values())
    out["offer_differences"] = {k: v[:OFFER_LIMIT] for k, v in sorted(first.items())}
    out["follow_details"] = {k: dict(sorted(v.items())) for k, v in sorted(details.items())}
    out["driver_defects"] = [x for d in docs for x in d.get("driver_defects") or []]
    out["batches"] = len(docs)
    return out


# ---------------------------------------------------------------- reporting


def _hist(hist):
    return ", ".join(f"{k}={v}" for k, v in sorted((hist or {}).items())) or "-"


def _rate(tally):
    r = tally.get("identical_rate")
    return "n/a" if r is None else f"{100.0 * r:.1f}%"


def print_section(par, policies=POLICIES):
    """One row per (policy, direction, pair): identical / compared, classes, follow, noise."""
    mode = par.get("payment") or "own"
    print()
    print(f"Payment mode `{mode}`: a leader writes each payment it made, its follower pays the same.")
    if par.get("batches"):
        print(f"{par['batches']} seed batches, summed.")
    for pol in policies:
        pdoc = par.get(pol)
        if not isinstance(pdoc, dict) or not pdoc.get("pairs"):
            continue
        print()
        print(f"### Payment parity: {pol}")
        print()
        print("| Direction | Pair | Compared | Excluded | Identical | Rate | Classes | Follow details | pay_policy_diff | pay_offer_diff |")
        print("|---|---|---:|---:|---:|---:|---|---|---:|---:|")
        for key, tally in sorted(pdoc["pairs"].items()):
            direction = tally.get("direction", key.split(" ", 1)[0])
            pair = key.split(" ", 1)[1] if " " in key else key
            follower = next((s for s in pair.split("~") if s in FOLLOWERS), None)
            details = _hist((pdoc.get("follow_details") or {}).get(follower)) if follower else "-"
            diff = (pdoc.get("pay_policy_diff") or {}).get(follower)
            offers = (pdoc.get("pay_offer_diff") or {}).get(follower)
            print(f"| {direction} | {pair} | {tally['games_compared']} | {tally['games_excluded']} | "
                  f"{tally['identical']} | {_rate(tally)} | {_hist(tally.get('class_histogram'))} | "
                  f"{details} | {'-' if diff is None else diff} | "
                  f"{'-' if offers is None else offers} |")
    _print_defects(par, policies)


def _print_defects(par, policies=POLICIES):
    followed_total, policy_total = 0, 0
    for pol in policies:
        pdoc = par.get(pol)
        if not isinstance(pdoc, dict):
            continue
        found = pdoc.get("driver_defects")
        if found is None:
            found = driver_defects(pdoc.get("pairs") or {})
        for d in found:
            if not d.get("followed"):
                # Both sides led the payment: the ordinary policy count the census already names.
                policy_total += d["games"]
                print(f"- `payment` class ({pol}) `{d['pair']}`: {d['games']} game(s), no follower "
                      f"on either side — a policy difference, not a defect.")
                continue
            followed_total += d["games"]
            fields = ", ".join(sorted({f for f in d.get("fields") or [] if f})) or "-"
            print()
            print(f"**DRIVER DEFECT** ({pol}) `{d['pair']}`: {d['games']} game(s) differ at a "
                  f"payment with no `X follow` record ({fields}). A followed pair must never "
                  f"show the `payment` class: the follower failed to report a follow gap.")
    if followed_total == 0:
        print()
        print("- `payment` class in a followed pair: **none** (no driver defect).")
    print()
    if policy_total:
        print(f"- `payment` class in leader-only pairs: {policy_total} game(s), the policy count "
              f"the design leaves in the `own` direction.")
    diff = par.get("pay_policy_diff") or {}
    total = par.get("pay_policy_diff_total")
    if total is None:
        total = sum(diff.values())
    if diff:
        parts = ", ".join(f"{k}={v}" for k, v in sorted(diff.items()))
        print(f"- `pay_policy_diff` (the follower's own pick was not the leader's): {parts} "
              f"(total {total}); a statistic, never a difference.")
    else:
        print(f"- `pay_policy_diff`: total {total}.")
    offers = par.get("pay_offer_diff") or {}
    if offers:
        parts = ", ".join(f"{k}={v}" for k, v in sorted(offers.items()))
        print(f"- `pay_offer_diff` (the follower's window offered a different source set than the "
              f"leader's): {parts} (total {sum(offers.values())}); report-only, never a class.")
    first = par.get("offer_differences") or {}
    rows = sum(len(v) for v in first.values())
    if rows:
        print(f"- the first {rows} offered-set difference(s) are in the policy's "
              f"`*.offer.tsv`, keyed `g k seat`; each is a real finding or a usefulness-filter "
              f"difference (CR 302.6, 106.6), never a difference of this census.")


# ---------------------------------------------------------------- the dry run


def _batches(seeds, batch_games):
    if not seeds:
        return [[]]
    if batch_games <= 0 or batch_games >= len(seeds):
        return [seeds]
    return [seeds[i:i + batch_games] for i in range(0, len(seeds), batch_games)]


def print_dry_run(a, out, decks_dir, leaders, seats, parity_py, seeds_path, n_parity,
                  canon_args, skips, skip_reason):
    """The planned runs and comparisons of a payment phase, without running an engine."""
    plan = Plan(a.payment, os.path.join(out, "parity"))
    roster = plan.roster(leaders)
    start_path = os.path.join(out, "start.jsonl")
    facts_path = os.path.join(out, "facts.tsv")
    work = os.path.join(out, "work")
    batch_games = a.batch_games or n_parity
    batches = _batches(list(range(n_parity)), batch_games)
    for bi, batch in enumerate(batches):
        if len(batches) > 1:
            print(f"# batch {bi + 1}/{len(batches)}: {len(batch)} seed(s), "
                  f"{os.path.join(work, f'seeds-batch-{bi:04d}.txt')}", flush=True)
        b_seeds = os.path.join(work, f"seeds-batch-{bi:04d}.txt") if len(batches) > 1 else seeds_path
        for policy in POLICIES:
            tag = POLICY_TAG[policy]
            traces, planned = {}, []
            for name, binary in roster:
                base = plan.base(name)
                if skips(policy, base):
                    print(f"{name}: canon-heuristic skipped ({skip_reason})", flush=True)
                    continue
                tr_path = plan.trace(name, tag)
                leader = name not in FOLLOWERS
                args = canon_args(
                    base, seats, decks_dir, len(batch), policy, b_seeds, start_path,
                    trace_path=tr_path,
                    start_out=start_path if (name == "gaussian" and policy == "canon-fixed") else "",
                    facts_out=facts_path if (name == "gaussian" and policy == "canon-fixed") else "",
                    facts_path=facts_path if policy == "canon-heuristic" else "",
                    verbose=a.trace_verbose,
                )
                args += plan.extra_args(name, tag)
                traces[name] = tr_path
                planned.append((leader, name, binary, args))
            # Leaders first: every follower reads a finished leader trace.
            for leader, name, binary, args in planned:
                if leader:
                    print(shlex.join([binary] + args), flush=True)
            for leader, name, binary, args in planned:
                if not leader:
                    print(shlex.join([binary] + args), flush=True)
            for direction, names in plan.groups(set(traces)):
                cmp_cmd = ["python3", "-I", parity_py, "compare"]
                for eng in names:
                    cmp_cmd += ["--trace", f"{eng}={traces[eng]}"]
                cmp_cmd += ["--out", os.path.join(work, f"dir-{direction}-{tag}.json")]
                print(shlex.join(cmp_cmd), flush=True)
            print(f"merge -> {os.path.join(out, f'parity-{tag}.json')}", flush=True)


# ---------------------------------------------------------------- seed batches


_STRIPPED = ("--out", "--seed-list", "--batch-games")


def _batch_doc(run, key, default):
    """One block of a batch's own results.json (a batch is a whole `run` of its own)."""
    path = os.path.join(run["dir"], "results.json")
    if not os.path.isfile(path):
        return default
    with open(path, encoding="utf-8") as fh:
        return json.load(fh).get(key) or default


def host_of(runs):
    return _batch_doc(runs[0], "host", {})


def seats_of(runs):
    return (_batch_doc(runs[0], "config", {}) or {}).get("seats", 0)


def decks_of(runs):
    return (_batch_doc(runs[0], "config", {}) or {}).get("decks", {})


def _child_argv(argv, out, seed_file):
    """This run's argv with one batch's output directory and seed list substituted."""
    out_, i = [], 0
    while i < len(argv):
        tok = argv[i]
        key = tok.split("=", 1)[0]
        if key in _STRIPPED:
            i += 1 if "=" in tok else 2
            continue
        out_.append(tok)
        i += 1
    return out_ + ["--out", out, "--seed-list", seed_file]


def run_batches(script, argv, out, seeds, batch_games, mode, schema, warning, policies=POLICIES):
    """Run the payment phase one seed batch per invocation, then sum the batches.

    One process per batch, one game process at a time: the whole run is serial, so no box
    ever holds more than one engine. A batch is refused when it takes longer than
    BATCH_LIMIT_SECS, because the fix is a smaller batch, never a longer timeout.
    """
    batches = _batches(seeds, batch_games)
    work = os.path.join(out, "work")
    os.makedirs(work, exist_ok=True)
    runs = []
    for bi, batch in enumerate(batches):
        bdir = os.path.join(out, f"batch-{bi:04d}")
        seed_file = os.path.join(work, f"seeds-batch-{bi:04d}.txt")
        with open(seed_file, "w", encoding="utf-8") as fh:
            fh.write("\n".join(str(s) for s in batch) + "\n")
        cmd = [sys.executable, "-I", script, "run"] + _child_argv(argv, bdir, seed_file)
        log_path = os.path.join(work, f"batch-{bi:04d}.log")
        t0 = time.monotonic()
        with open(log_path, "w", encoding="utf-8") as log:
            r = subprocess.run(cmd, stdout=log, stderr=subprocess.STDOUT, text=True)
        secs = time.monotonic() - t0
        tail = open(log_path, encoding="utf-8", errors="replace").read().strip().splitlines()[-1:]
        print(f"batch {bi + 1}/{len(batches)} ({len(batch)} seeds): exit {r.returncode}, "
              f"{secs:.0f}s; {tail[0] if tail else ''}", flush=True)
        if r.returncode != 0:
            die(f"batch {bi + 1} failed: see {log_path} "
                f"({open(log_path, encoding='utf-8', errors='replace').read()[-2000:]})")
        if secs > BATCH_LIMIT_SECS:
            die(f"batch {bi + 1} took {secs:.0f}s, over the {BATCH_LIMIT_SECS}s limit: "
                f"run with a smaller --batch-games")
        runs.append({"dir": bdir, "seeds": len(batch), "secs": round(secs, 1),
                     "seed_list": seed_file, "log": log_path})
    parity = {"payment": mode, "batches": len(runs), "batch_games": batch_games,
              "games": sum(r["seeds"] for r in runs), "runs": runs}
    for pol in policies:
        tag = POLICY_TAG[pol]
        docs = []
        for r in runs:
            path = os.path.join(r["dir"], f"parity-{tag}.json")
            if os.path.isfile(path):
                with open(path, encoding="utf-8") as fh:
                    docs.append(json.load(fh))
        if not docs:
            continue
        merged = merge_docs(docs)
        _write_json(os.path.join(out, f"parity-{tag}.json"), merged)
        parity[pol] = merged
    diff, offers, first = {}, {}, {}
    details = {}
    for pol in policies:
        pdoc = parity.get(pol) or {}
        _sum_into(diff, pdoc.get("pay_policy_diff"))
        _sum_into(offers, pdoc.get("pay_offer_diff"))
        for follower, hist in (pdoc.get("follow_details") or {}).items():
            _sum_into(details.setdefault(follower, {}), hist)
        for follower, rows in (pdoc.get("offer_differences") or {}).items():
            first.setdefault(follower, []).extend(rows)
    parity["pay_policy_diff"] = dict(sorted(diff.items()))
    parity["pay_policy_diff_total"] = sum(diff.values())
    parity["pay_offer_diff"] = dict(sorted(offers.items()))
    parity["pay_offer_diff_total"] = sum(offers.values())
    parity["offer_differences"] = {k: v[:OFFER_LIMIT] for k, v in sorted(first.items())}
    parity["follow_details"] = {k: dict(sorted(v.items())) for k, v in sorted(details.items())}
    doc = {"schema": schema, "warning": warning,
           "host": host_of(runs), "config": {"seats": seats_of(runs), "rounds": 0,
                                             "decks": decks_of(runs), "games_g": {},
                                             "payment": mode, "batches": len(runs),
                                             "batch_games": batch_games},
           "parity": parity}
    _write_json(os.path.join(out, "results.json"), doc)
    print()
    print(f"payment `{mode}`: {len(runs)} batch(es), {parity['games']} seed(s) per policy, "
          f"at most one game process at a time.")
    print_section(parity, policies)
    print(f"perf-compare: wrote {os.path.join(out, 'results.json')}")

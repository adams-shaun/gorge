#!/usr/bin/env python3
"""queue_precheck.py: the merge queue's head, re-checked against the main of now (operator P0, 11-20).

A pull request's own checks ran against the main of when it was opened or last pushed. By the time Mergify batches
it, main has moved, and a PR that was green alone can fail once merged:
- a duplicate map key (#2514);
- a kgen refusal test (#2579, #2597);
- a pinned census (#2531);
- a game count over the supported set (#2803).
Each such red cost a 10-PR batch plus a bisect, 40-60 min of landing.

On every push to main (.github/workflows/queue-precheck.yml) this script:
1. Lists the queue in Mergify's order: open non-draft same-repo PRs to main whose fast and lint passed; priority
   (hotfix 3000, evl/ 2500, others 2000), then by when the later of fast and lint passed. It takes the first
   HEAD_N, Mergify's next two batches (batch_size 10, max_parallel_checks 2).
2. Merges them, in order, onto the new main in a scratch worktree. A PR that conflicts is left out; Mergify reports
   conflicts itself.
3. Runs the cheap checks once on the combined tree:
   - go vet ./... (compiles every package and its tests);
   - the census, ratchet and pin tests of the packages the queue touches;
   - ./dirac/kgen -short when the queue touches dirac/ or engine/.
4. Green: a success status `queue-precheck` on every checked head. Red: drops what fails on main alone (main itself
   is red, which is pipeline-fix's lane), then re-runs only the failing items on main plus each prefix of the
   queue. The PR whose merge first makes an item fail gets a failure status, which .mergify.yml's queue_conditions
   turn into a dequeue before its batch runs. An item that is not a vet error or a top-level test failure (a go test
   timeout, a panic, a dead test binary) cannot be re-run against a prefix, so no PR is blamed for it; the run exits
   non-zero and the queue is not reported green.
5. Re-checks, after the healthy queue and bounded by RETRY_N, the PRs an earlier run failed on this same head
   (retryable(), stalest status first). A failure status is only ever re-derived from a real merge onto the main of
   now: a stale one is never taken as proof, and a still-failing one is refreshed. Without this a PR that failed once
   is frozen for its head, and `@mergifyio requeue` leaves it waiting forever (11-28 #6204).

Run: python3 scripts/queue_precheck.py [--dry-run] [--head N]   (GITHUB_TOKEN, GITHUB_REPOSITORY in the env)
"""
import argparse
import concurrent.futures
import datetime
import json
import os
import re
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request

CONTEXT = "queue-precheck"
HEAD_N = 20
PRIO_HOTFIX, PRIO_EVL, PRIO_DEFAULT = 3000, 2500, 2000
# test-smart's census family (scripts/test-targets.sh C), the tests that read pinned data and ratchets.
CENSUS = ("Census|Covers|IsCurrent|Unchanged|Ratchet|Padded|HasAClass|FileNames|OnlyShrinks|OnlyFalls|IotaBlock|NoVerbatim|"
          "PublicBoundary|Acceptance|EnumConst|Pinned$|AreRegistered|ParamsAreRead|FilesWellFormed|KnownKeys|OnlyGrows")
# Packages whose census tests are minutes long; the batch runs them (the oracle's lockstep census, engine/rules' heads).
CENSUS_SKIP_PKGS = ("./dirac/oracle", "./engine/rules")
KGEN = "./dirac/kgen"
# The repro replays a dirac change on its own breaks (11-20: dirac/mana*.go moved the stdmeta and MBC replays; #2731
# and #2695 broke TestStdDskReprosLockstep, TestStdPoolReprosLockstep and TestReproManifest). PR fast skips the
# replays (CI_FAST_SKIP_ORACLE_REPLAY), so they first ran in the batch. When the queue touches dirac's Go code outside
# kgen, or a recording, the precheck runs exactly the dirac-repros job's set: replays_rx reads its expression from
# .github/workflows/ci.yml, so the two cannot drift (~7 min under load, once per main push).
ORACLE = "./dirac/oracle"
# dirac's State size and the per-pool bar sum every PR's growth (register cause 96; 11-20 batch #2874: #2708's cold
# store put tail-18 at 45184 B against the 45056 bar). Only a merged check sees the sum; the tests are cheap.
STATE_BAR = "^(TestEveryPoolFitsTheStateBar|TestStateSize|TestColdArraysHoldNoPointers)$"
CI_YML = ".github/workflows/ci.yml"


def replays_rx(ci_yml_text):
    """The -run (or -list) expression of ci.yml's dirac-repros job: the replays a batch runs."""
    job = re.search(r"^  dirac-repros:\n(.*?)(?=^  [A-Za-z0-9_-]+:\n)", ci_yml_text + "\n  end:\n", re.M | re.S)
    if not job:
        raise RuntimeError("ci.yml has no dirac-repros job")
    m = re.search(r"go test [^\n]*?-(?:run|list) '([^']+)' \./dirac/oracle", job.group(1))
    if not m:
        raise RuntimeError("ci.yml's dirac-repros job names no -run/-list expression over ./dirac/oracle")
    return m.group(1)


def priority(pr):
    head = pr["headRefName"]
    if head.startswith("hotfix/") or "hotfix" in pr.get("labels", ()):
        return PRIO_HOTFIX
    if head.startswith("evl/"):
        return PRIO_EVL
    return PRIO_DEFAULT


def queued(prs, repo):
    """The PRs Mergify queues (fast and lint passed, non-draft, this repo, base main), in its order."""
    out = []
    for pr in prs:
        if pr["isDraft"] or pr["baseRefName"] != "main" or pr.get("headRepo") != repo:
            continue
        if pr["headRefName"].startswith("mergify/"):
            continue
        checks = pr.get("checks", {})
        if checks.get("fast", ("", ""))[0] != "SUCCESS" or checks.get("lint", ("", ""))[0] != "SUCCESS":
            continue
        if pr.get("mergeable") == "CONFLICTING":
            continue  # Mergify leaves a conflicting PR out of its batches too
        if checks.get(CONTEXT, ("", ""))[0] in ("FAILURE", "ERROR"):
            continue  # retryable() re-checks it after the healthy queue; never taken as proof of anything
        at = max(checks["fast"][1] or "", checks["lint"][1] or "")
        out.append(dict(pr, queuedAt=at))
    out.sort(key=lambda p: (-priority(p), p["queuedAt"], p["number"]))
    return out


# Previously-failed PRs re-checked per run, after the healthy queue. Each one is another merge in the combined tree
# and, if it still breaks an item, another red run (attribution probes cost 400-650 s); 5 bounds that growth while
# still reaching the stalest failures. The status is refreshed on every re-check, so a PR that keeps failing moves
# to the back of this order and the next run reaches a different one.
RETRY_N = 5


def retryable(prs, repo, n=None):
    """The queueable PRs an earlier run failed on this same head (queue-precheck FAILURE/ERROR), stalest status first,
    at most n. The failure is re-derived by merging the head onto the main of now (merge_queue), never assumed stale:
    a green merge earns a success status and the PR can queue again; one that still breaks an item keeps its failure,
    refreshed so its age reflects the re-check. 11-28 #6204 was dequeued at 22:06Z, requeued at 22:14Z, and sat in
    Mergify's `waiting` state because queued() skipped its frozen failure forever."""
    out = []
    for pr in prs:
        if pr["isDraft"] or pr["baseRefName"] != "main" or pr.get("headRepo") != repo:
            continue
        if pr["headRefName"].startswith("mergify/"):
            continue
        checks = pr.get("checks", {})
        if checks.get("fast", ("", ""))[0] != "SUCCESS" or checks.get("lint", ("", ""))[0] != "SUCCESS":
            continue
        if pr.get("mergeable") == "CONFLICTING":
            continue
        state, at = checks.get(CONTEXT, ("", ""))
        if state not in ("FAILURE", "ERROR"):
            continue
        out.append(dict(pr, failedAt=at or ""))
    out.sort(key=lambda p: (p["failedAt"], p["number"]))
    return out[:RETRY_N if n is None else n]


# Mergify's own order (11-20: #2744 was in batch #2869 but outside this script's estimate of the head, which also
# held PRs Mergify had not batched). Mergify opens its batch PRs (mergify/merge-queue/*) 1-5 min after a push to
# main, and each body names its PRs. The script waits up to BATCH_WAIT s for them, puts their PRs first, in the
# order of the newest, largest batch, and fills the rest from the estimate.
# 0 since the gate (11-22): a batch forms only after this posts statuses, so waiting for one at the start of a run
# only delayed them (the 20:32Z run waited 6 min for "none yet"). The open batch PRs are read once.
BATCH_WAIT = 0
# The replay set runs in this many concurrent chunks of its listed names: whole, it was a run's longest command
# (448 s on the home box, 11-22; vet 50, kgen 107, the census 93), and a green run must fit inside a batch (~8 min).
REPLAY_CHUNKS = 3
# Attribution probes (11-22): a red run re-ran its failing items on one queue prefix at a time, each in a tree of
# its own with its own tables, and took 366-653 s (run 45081655420: 6 rounds of 42-95 s of tests plus 2-62 s of
# corpus and tables, then the main-alone check first). A round now checks up to ATTR_PROBES prefixes of each open
# range, ATTR_MAX_PROBES in all, concurrently, and the first round also checks main alone: about log4 rounds of the
# queue, not log2 plus one.
ATTR_PROBES = 3
ATTR_MAX_PROBES = 6


def batch_numbers(pulls, since):
    """The PR numbers of Mergify's batch PRs opened at or after since (ISO time), from the largest newest batch's
    body, in order; [] when none is open yet."""
    best = []
    for b in pulls:
        if not b["head"]["ref"].startswith("mergify/merge-queue/") or b["created_at"] < since:
            continue
        nums = []
        for m in re.findall(r"#(\d+)", b.get("body") or ""):
            if int(m) not in nums and int(m) != b["number"]:
                nums.append(int(m))
        if len(nums) >= len(best):
            best = nums
    return best


FRESH_N = 10  # PRs of the estimate beyond the batches this run also merges: one batch's worth


def head_order(batch, estimate, n, fresh=FRESH_N):
    """Mergify's batch PRs first (those still queued, at most n), then the next `fresh` PRs of the estimate.

    Every queued PR goes into the combined tree, whether or not it already carries a passing queue-precheck status.
    That status was earned against the queue as it stood then; it says nothing about a PR that arrived afterwards.
    11-28 batch 46174360242: #6078 (new) and #5994 (queued for an hour, already green) each compiled alone and,
    merged, declared TestPhasedOutUntapOtherStaticDoesNotUntap twice; the batch's prepare died in 9 s and the
    split cost ~10 min of landings. head_order had dropped #5994 because it held a passing status, so no run ever
    merged the pair. Without the fresh ones a run could check nothing but batches, and the queue would drain
    before any new PR earned its status."""
    by = {p["number"]: p for p in estimate}
    out = [by[x] for x in batch if x in by][:n]
    out += [p for p in estimate if p["number"] not in batch][:fresh]
    return out


def merge_until(order, target, merge):
    """Merges the PRs of order in turn until target of them merged; a PR whose merge fails (a conflict with main or
    with a PR ahead of it) is skipped and does not count. Returns the merged PRs."""
    merged = []
    for p in order:
        if len(merged) >= target:
            break
        if merge(p):
            merged.append(p)
        else:
            print("#%d conflicts; left to Mergify" % p["number"])
    return merged


def merge_queue(order, target, retry, merge):
    """Merges the healthy order until target of it merged, then every retry PR not already merged, each in turn; a
    conflicting PR is skipped. The retries go last so a stale red can never delay or displace the healthy queue, and
    they enter the same combined tree (and so the same checks and attribution) as every other PR."""
    merged = merge_until(order, target, merge)
    seen = {p["number"] for p in merged}
    rest = [p for p in retry if p["number"] not in seen]
    return merged + merge_until(rest, len(rest), merge)


QUERY = """query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){
pullRequests(states:OPEN,baseRefName:"main",first:100,after:$after){pageInfo{hasNextPage endCursor}
nodes{number isDraft mergeable baseRefName headRefName headRefOid headRepository{nameWithOwner} labels(first:20){nodes{name}}
commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){nodes{
__typename ... on CheckRun{name conclusion completedAt} ... on StatusContext{context state createdAt}}}}}}}}}}}"""


def api(path, token, data=None, method=None):
    req = urllib.request.Request("https://api.github.com" + path, method=method,
                                 data=json.dumps(data).encode() if data is not None else None,
                                 headers={"Authorization": "Bearer " + token, "Accept": "application/vnd.github+json"})
    with urllib.request.urlopen(req, timeout=60) as r:
        return json.loads(r.read() or b"null")


def list_prs(repo, token):
    owner, name = repo.split("/")
    prs, after = [], None
    while True:
        d = api("/graphql", token, {"query": QUERY, "variables": {"owner": owner, "name": name, "after": after}})
        page = d["data"]["repository"]["pullRequests"]
        for n in page["nodes"]:
            checks = {}
            for c in ((n["commits"]["nodes"] or [{}])[0].get("commit", {}).get("statusCheckRollup") or {}).get(
                    "contexts", {}).get("nodes", []):
                if c["__typename"] == "CheckRun":
                    checks[c["name"]] = (c["conclusion"] or "", c["completedAt"])
                else:
                    checks[c["context"]] = (c["state"], c["createdAt"])
            prs.append({"number": n["number"], "isDraft": n["isDraft"], "mergeable": n.get("mergeable"), "baseRefName": n["baseRefName"],
                        "headRefName": n["headRefName"], "sha": n["headRefOid"],
                        "headRepo": (n["headRepository"] or {}).get("nameWithOwner"),
                        "labels": [l["name"] for l in n["labels"]["nodes"]], "checks": checks})
        if not page["pageInfo"]["hasNextPage"]:
            return prs
        after = page["pageInfo"]["endCursor"]


def sh(*args, cwd=None, check=True):
    r = subprocess.run(args, cwd=cwd, capture_output=True, text=True)
    if check and r.returncode != 0:
        raise RuntimeError("%s: %s" % (" ".join(args), r.stderr[-2000:]))
    return r


class Tree:
    """A scratch worktree at a base commit, onto which PR heads are merged."""

    def __init__(self, path, base):
        self.path = path
        sh("git", "worktree", "remove", "--force", path, check=False)
        sh("git", "worktree", "add", "--detach", "-q", path, base)
        cards = os.path.abspath(".cards")
        if os.path.exists(cards) and not os.path.exists(os.path.join(path, ".cards")):
            os.symlink(os.path.realpath(cards), os.path.join(path, ".cards"))

    def merge(self, pr, fetch=True):
        """Merges the PR's head; fetch=False merges the ref an earlier merge fetched (attribution rebuilds a prefix
        of PRs this run already fetched, and its trees merge concurrently)."""
        ref = "refs/queue-precheck/%d" % pr["number"]
        if fetch:
            sh("git", "fetch", "-q", "origin", "+pull/%d/head:%s" % (pr["number"], ref), cwd=self.path)
        r = sh("git", "-c", "user.email=ci@invalid", "-c", "user.name=ci", "merge", "-q", "--no-edit",
               ref, cwd=self.path, check=False)
        if r.returncode != 0:
            sh("git", "merge", "--abort", cwd=self.path, check=False)
            return False
        return True

    def close(self):
        sh("git", "worktree", "remove", "--force", self.path, check=False)


def touched(path, base):
    """The changed files of the tree at path against base."""
    return sh("git", "diff", "--name-only", base, "HEAD", cwd=path).stdout.split()


def plan(files, census_pkgs):
    """The checks for a set of changed files: (census packages, run kgen, run the replays, run the State bar)."""
    dirs = {"./" + f.rsplit("/", 1)[0] for f in files if "/" in f}
    pk = sorted(p for p in census_pkgs if p in dirs and p not in CENSUS_SKIP_PKGS)
    kgen = any(f.startswith(("dirac/", "engine/", "tablesrc.go")) for f in files)
    # Generated files and ordinals (11-20 #2744: ask ordinal 157 taken twice): their IsCurrent/Unchanged pins live
    # in ./dirac (TestAskKindsUnchanged, TestManifestGenIsCurrent) and in the generator's own package.
    if any(f.startswith("dirac/manifest/") or f.endswith("_gen.go") for f in files):
        gen = {"./dirac"} | {"./" + f.rsplit("/", 1)[0] for f in files if f.endswith("_gen.go") and "/" in f}
        pk = sorted(set(pk) | {p for p in census_pkgs if p in gen and p not in CENSUS_SKIP_PKGS})
    code = any(f.startswith("dirac/") and f.endswith(".go") and not f.endswith("_test.go")
               and not f.startswith("dirac/kgen/") for f in files)
    replays = code or any(f.startswith("dirac/oracle/testdata/repro/") for f in files)
    # The State bar also follows kgen's output: lowering more cards into a pool grows its cold arrays without any
    # dirac/*.go change. So it runs whenever kgen does (dirac/, engine/, tablesrc.go); it takes about a second.
    return pk, kgen, replays, kgen


def census_packages(path):
    out = sh("git", "grep", "-lE", "^func Test[A-Za-z0-9_]*(%s)" % CENSUS, "--", "*_test.go", cwd=path,
             check=False).stdout.split()
    return sorted({"./" + f.rsplit("/", 1)[0] for f in out if "/" in f})


def chunk_names(names, n):
    """-run expressions for n round-robin chunks of the sorted test names (empty chunks dropped)."""
    names = sorted(set(names))
    return ["^(%s)$" % "|".join(names[k::n]) for k in range(n) if names[k::n]]


def replay_chunks(path, env, rx):
    """The replay set as REPLAY_CHUNKS -run expressions over the names go test -list finds; the one expression when
    listing fails (the test run then reports why)."""
    r = subprocess.run(["go", "test", "-list", rx, ORACLE], cwd=path, capture_output=True, text=True, env=env)
    names = [ln for ln in r.stdout.splitlines() if ln.startswith("Test")]
    return chunk_names(names, REPLAY_CHUNKS) if r.returncode == 0 and names else [rx]


# Tree-wide ratchets: tests that measure the whole module, so a change anywhere can trip them, but they live in their
# own packages, which "the touched packages' census" never selects (11-21 batch #3304: #3171 grew dirac
# (*State).scriptOffers to complexity 106 against internal/codeshape's ceiling of 105). They run whenever any Go file
# changes: internal/codeshape whole (~10 s: function length and complexity, code shape, strings), internal/archtest
# without its 386 cross-build (~25 s: import boundaries, the only-shrinks boards, the public boundary).
TREE_WIDE = ((["./internal/codeshape"], "", ""), (["./internal/archtest"], "", "^TestEngineCompilesFor32Bit$"))


def tree_wide(files):
    """Whether the tree-wide ratchets run: any Go file changed."""
    return any(f.endswith(".go") for f in files)


def run_checks(path, pk, kgen, replays=False, state=False, only=None, tree=False, vet_out=None):
    """Runs the checks in the tree at path; returns the failed items, each a (kind, package, test) tuple.
    only restricts the run to those items (attribution). vet_out, if given, receives go vet's stderr so the caller
    can name a compiler collision (a duplicate declaration is a semantic conflict between two PRs)."""
    env = dict(os.environ, GOFLAGS="-trimpath")
    t0 = time.time()
    if os.environ.get("QUEUE_PRECHECK_LOCAL"):  # a maintainer's dry run: the linked .cards, its own tables
        sh("make", "-s", "dirac-tables", cwd=path, check=False)
    else:
        sh("bash", "scripts/ci-corpus.sh", cwd=path, check=False)
    print("%s phase corpus+tables %.0f s" % (time.strftime("%H:%M:%S"), time.time() - t0), flush=True)
    fails = []
    vet_pkgs = sorted({p for k, p, _ in only if k == "vet"}) if only is not None else ["./..."]
    groups = []
    if only is None:
        if pk:
            groups.append((pk, CENSUS))
        if kgen:
            groups.append(([KGEN], ""))
        if state:
            groups.append((["./dirac"], STATE_BAR))
        if replays:
            with open(os.path.join(path, CI_YML)) as f:
                rx = replays_rx(f.read())
            groups.extend(([ORACLE], c) for c in replay_chunks(path, env, rx))
        if tree:
            groups.extend(TREE_WIDE)
    else:
        tests = {}
        for k, p, t in only:
            if k == "test":
                tests.setdefault(p, set()).add(t)
        groups = [([p], "^(%s)$" % "|".join(sorted(ts))) for p, ts in sorted(tests.items())]
    # Every command starts at once and the run waits for all of them: run one after another, vet, the censuses,
    # kgen, the State bar and the replays took 9-16 min, longer than the ~8 min batch the check is meant to gate
    # (11-21). Together the run is bound by its longest command (the replays, ~5-6 min).
    # Output goes to files, not pipes: a pipe the parent reads only in its turn fills (the replays' -json stream is
    # megabytes) and stalls its writer, which would serialise the commands again.
    def start(args):
        out, err = tempfile.TemporaryFile("w+"), tempfile.TemporaryFile("w+")
        p = subprocess.Popen(args, cwd=path, env=env, stdout=out, stderr=err, text=True)
        ended = {}
        threading.Thread(target=lambda: (p.wait(), ended.setdefault("t", time.time())), daemon=True).start()
        return p, out, err, time.time(), ended

    def finish(job):  # prints each command's own wall time (its end, not when its turn to be read came)
        p, out, err, began, ended = job
        p.wait()
        while "t" not in ended:
            time.sleep(0.05)
        print("%s phase %s: %.0f s, rc %d" % (time.strftime("%H:%M:%S"), " ".join(p.args[:2] + p.args[-2:])[:120],
                                              ended["t"] - began, p.returncode), flush=True)
        out.seek(0)
        err.seek(0)
        r = subprocess.CompletedProcess(p.args, p.returncode, out.read(), err.read())
        out.close()
        err.close()
        return r
    vet = start(["go", "vet", *vet_pkgs]) if vet_pkgs else None
    def test_args(g):  # (packages, -run regex[, -skip regex])
        pkgs, rx, skip = g[0], g[1], (g[2] if len(g) > 2 else "")
        return (["go", "test", "-short", "-json", "-timeout", "15m"] + (["-run", rx] if rx else [])
                + (["-skip", skip] if skip else []) + pkgs)
    procs = [(g[0], start(test_args(g))) for g in groups]
    if vet is not None:
        rv = finish(vet)
        if vet_out is not None:
            vet_out.append(rv.stderr)
        if rv.returncode != 0:
            bad = sorted(set(re.findall(r"^# (\S+)", rv.stderr, re.M))) or ["./..."]
            for b in bad:
                fails.append(("vet", b if b.startswith(".") or b == "./..." else "./" + b.split("/gorge/", 1)[-1], ""))
            print(rv.stderr[-4000:], file=sys.stderr)
    for pkgs, job in procs:
        r = finish(job)
        before = len(fails)  # this group's own failures, not an earlier group's (a later timeout must still show)
        for line in r.stdout.splitlines():
            try:
                e = json.loads(line)
            except ValueError:
                continue
            if e.get("Action") == "fail" and e.get("Test") and "/" not in e["Test"]:
                pkg = "./" + e["Package"].split("/gorge/", 1)[-1]
                fails.append(("test", pkg, e["Test"]))
        if r.returncode != 0 and len(fails) == before:
            print(r.stdout[-3000:] + r.stderr[-3000:], file=sys.stderr)
            fails.append(("build", ",".join(pkgs), ""))
    return fails


def parallel(jobs):
    """Runs the thunks concurrently; their results in order."""
    if len(jobs) <= 1:
        return [j() for j in jobs]
    with concurrent.futures.ThreadPoolExecutor(len(jobs)) as ex:
        return list(ex.map(lambda j: j(), jobs))


def probe_points(lo, hi, n=ATTR_PROBES):
    """Up to n prefixes splitting the open range: the first failing k is in [lo, hi], and hi is known to fail."""
    return sorted({lo + (hi - lo) * j // (n + 1) for j in range(1, n + 1)})


# A "build" item is a go test group that exited non-zero without a top-level test failure line: go test's own -timeout,
# a panic, or a test binary that died. run_checks(only=...) re-runs only vet and test items, so a build item runs no
# check and "passes" every prefix, which drove the bisect's hi to the queue's length and blamed order[hi-1] - always the
# queue tail (run 45942346738, 11-26: ./dirac/oracle's replay chunk hit -timeout 15m and #5467 was dequeued; its build
# and vet were clean). Re-running the group on each prefix would not be evidence either: a timeout reproduces on every
# prefix on the same loaded runner, blaming order[0]. So a build item is never attributed.
ATTRIBUTABLE = ("vet", "test")


def attributable(item):
    """Whether a prefix probe can re-run an item: an item of any other kind reports no culprit rather than a guess."""
    return item[0] in ATTRIBUTABLE


def attribute(fails, order, on_main, on_prefix, run=parallel):
    """Who to blame for each failed item: on_main(items) -> items failing on main alone (dropped: main is red);
    on_prefix(k, items) -> items failing on main plus the first k PRs. The first k at which an item fails blames
    order[k-1]. Each item's first failing k is found by a search over its open range (an item that fails at k fails
    at every later k, as the full queue showed). A round probes up to ATTR_PROBES prefixes of each open range,
    ATTR_MAX_PROBES in all, through run (concurrently); one probe checks every open item whose range holds it, and
    the first round also checks main alone. A red run builds about log4(len(order)) rounds of trees (11-21: one per
    PR took 24 min for a 9-PR head; 11-22: one per round took up to 653 s). Returns {pr: [items]}."""
    n = len(order)
    fails = [f for f in fails if attributable(f)]
    if not fails or n == 0:
        return {}
    left = list(fails)
    lo = {f: 1 for f in left}   # the first failing k is >= lo
    hi = {f: n for f in left}   # and <= hi (the full queue failed it)
    checked = {(n, f): True for f in left}
    first = True
    while True:
        open_ = [f for f in left if lo[f] < hi[f]]
        if not open_ and not first:
            break
        ks = []
        for f in open_:
            if len(ks) >= ATTR_MAX_PROBES:
                break
            if not any(lo[f] <= k < hi[f] for k in ks):
                ks.extend(k for k in probe_points(lo[f], hi[f]) if k not in ks)
        ks = sorted(ks[:ATTR_MAX_PROBES])
        groups = [(k, [f for f in open_ if lo[f] <= k < hi[f] and (k, f) not in checked]) for k in ks]
        groups = [(k, g) for k, g in groups if g]
        jobs = [(lambda k=k, g=g: set(on_prefix(k, g))) for k, g in groups]
        if first:
            jobs.append(lambda: set(on_main(left)))
        res = run(jobs)
        for (k, g), bad in zip(groups, res):
            for f in g:
                checked[(k, f)] = f in bad
                if f in bad:
                    hi[f] = min(hi[f], k)
                else:
                    lo[f] = max(lo[f], k + 1)
        if first:
            red = res[-1]
            left = [f for f in left if f not in red]
            first = False
    blame = {}
    for f in left:
        blame.setdefault(order[hi[f] - 1]["number"], []).append(f)
    return blame


def set_status(repo, token, sha, state, desc, dry):
    print("status %s %s %s: %s" % (CONTEXT, sha[:10], state, desc))
    if not dry:
        api("/repos/%s/statuses/%s" % (repo, sha), token,
            {"state": state, "context": CONTEXT, "description": desc[:140]})


def statuses(merged, blame, unattributable, short, red):
    """(pr, state, description) for every merged PR. A culprit is failed. Every other PR is cleared when the red is
    attributable (the failure was main's or another PR's), so it is not held for a later run: queue_conditions require
    this status. One exception, unchanged: an unattributable red (a go test timeout, a panic, a dead test binary) has
    no re-runnable item and clears nobody. A green run is red=False with no blame."""
    out, culprits = [], set(blame)
    for p in merged:
        if p["number"] in culprits:
            what = "; ".join("%s %s %s" % f for f in blame[p["number"]])
            out.append((p, "failure", "red merged onto main %s: %s" % (short, what)))
        elif unattributable:
            continue
        elif not red:
            out.append((p, "success", "green merged onto main %s with the queue ahead" % short))
        else:
            out.append((p, "success", "not the cause of a red merged onto main %s (culprits: %s)"
                        % (short, " ".join("#%d" % c for c in sorted(culprits)) or "main itself")))
    return out


def comment(repo, token, number, body, dry):
    """One comment on a PR. A compiler collision is a fact about two PRs; a status description has no room for both."""
    print("comment #%d: %s" % (number, body))
    if not dry:
        api("/repos/%s/issues/%d/comments" % (repo, number), token, {"body": body})


def duplicate_declarations(vet_stderr):
    """The symbol pairs go vet reports declared twice: [(file_a, line_a, symbol, file_b, line_b)].

    11-28 batch 46174360242 merged #6078's engine/rules/untapother_phasedout_test.go with main's (from #5994)
    engine/rules/untap_phased_source_test.go; each declares TestPhasedOutUntapOtherStaticDoesNotUntap."""
    rx = (r"^\s*(\S+?):(\d+):\d+: (\w+) redeclared in this block\n"
          r"\s+(\S+?):(\d+):\d+: other declaration of \3")
    return [(a, la, sym, b, lb) for a, la, sym, b, lb in re.findall(rx, vet_stderr, re.M)]


def files_to_prs(merged, base, path):
    """{changed path: {PR numbers}} over the merged heads against base. A path two PRs both change is a collision
    candidate; a path only main changes has no PR and so cannot be named as one side of a pair."""
    owners = {}
    for p in merged:
        ref = "refs/queue-precheck/%d" % p["number"]
        r = sh("git", "diff", "--name-only", base, ref, cwd=path, check=False)
        for f in r.stdout.split():
            owners.setdefault(f, set()).add(p["number"])
    return owners


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--head", type=int, default=HEAD_N)
    ap.add_argument("--base", default="origin/main")
    a = ap.parse_args()
    repo, token = os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_TOKEN"]
    base = sh("git", "rev-parse", a.base).stdout.strip()
    since = sh("git", "show", "-s", "--format=%cI", base).stdout.strip()
    since = datetime.datetime.fromisoformat(since).astimezone(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    batch = []
    prs = list_prs(repo, token)
    est = queued(prs, repo)
    # A PR an earlier run failed on this head is re-checked after the healthy queue, bounded by RETRY_N: its status is
    # frozen otherwise, and queue_conditions require a success, so a requeue would wait forever (11-28 #6204).
    retry = retryable(prs, repo)
    # A batch forms only from PRs that already passed here (queue_conditions, 11-21): with none passed there is no
    # batch to wait for, and waiting would only delay the statuses the queue needs.
    expect_batch = any(p["checks"].get(CONTEXT, ("", ""))[0] == "SUCCESS" for p in est)
    for _ in range(BATCH_WAIT // 30 + 1):
        pulls = api("/repos/%s/pulls?state=open&base=main&per_page=100" % repo, token)
        batch = batch_numbers(pulls, since)
        if batch or a.dry_run or not expect_batch:
            break
        time.sleep(30)
    print("Mergify's batches since %s: %s" % (since, " ".join("#%d" % x for x in batch) or "none yet"))
    # With no batch open, the next two batches' worth (Mergify runs two at once) earn their statuses in this run.
    fresh = FRESH_N if batch else 2 * FRESH_N
    # Every candidate, not a capped head: a PR that conflicts is skipped and does not use a slot (11-22: GitHub's
    # mergeable read UNKNOWN for 18 conflicting PRs at the head, every run merged none of them and posted no status,
    # and the gated queue merged nothing for 5.5 h).
    order = head_order(batch, est, a.head, fresh=len(est))
    seen = {p["number"] for p in order}
    candidates = order + [p for p in retry if p["number"] not in seen]
    print(time.strftime("%H:%M:%S"), "candidates (%d): %s (retries after the queue: %s)"
          % (len(candidates), " ".join("#%d" % p["number"] for p in order),
             " ".join("#%d" % p["number"] for p in retry) or "-"))
    if not candidates:
        return 0
    wt = os.path.abspath(".worktrees/queue-precheck")
    t = Tree(wt, base)
    nbatched = sum(1 for p in order if p["number"] in batch)
    merged = merge_queue(order, nbatched + fresh, retry, t.merge)
    print(time.strftime("%H:%M:%S"), "merged (%d): %s" % (len(merged), " ".join("#%d" % p["number"] for p in merged)))
    files = touched(wt, base)
    pk, kgen, replays, state = plan(files, census_packages(wt))
    tree = tree_wide(files)
    print(time.strftime("%H:%M:%S"), "checks: go vet ./...; census in %s; kgen=%s; replays=%s; state bar=%s; tree-wide=%s"
          % (" ".join(pk) or "-", kgen, replays, state, tree))
    vet_out = []
    fails = run_checks(wt, pk, kgen, replays, state, tree=tree, vet_out=vet_out)
    # Only a vet failure can name a colliding pair; a green run pays no per-PR git diff.
    owners = files_to_prs(merged, base, wt) if vet_out and vet_out[0] else {}
    t.close()
    short = base[:10]
    if not fails:
        for p, state, desc in statuses(merged, {}, [], short, red=False):
            set_status(repo, token, p["sha"], state, desc, a.dry_run)
        return 0
    print("%s combined tree failed: %s" % (time.strftime("%H:%M:%S"), fails))

    # Each probe has a tree of its own (they run concurrently) and merges the heads this run already fetched.
    def on_main(items):
        path = wt + "-main"
        tm = Tree(path, base)
        try:
            return run_checks(path, pk, kgen, replays, state, only=items)
        finally:
            tm.close()

    def on_prefix(k, items):
        path = "%s-k%d" % (wt, k)
        tp = Tree(path, base)
        try:
            for p in merged[:k]:
                tp.merge(p, fetch=False)
            print(time.strftime("%H:%M:%S"), "attribution: main + %d PRs, %d items" % (k, len(items)), flush=True)
            return run_checks(path, pk, kgen, replays, state, only=items)
        finally:
            tp.close()

    blame = attribute(fails, merged, on_main, on_prefix)
    # A compiler collision is a semantic conflict between two PRs, each green alone: name the pair in one comment.
    # The status loop below still vetoes the culprit (a failure status is a veto only, never a required success), so
    # the pair cannot reach a batch, but the split no longer has to start from a bisect.
    if vet_out:
        for a, la, sym, b, lb in duplicate_declarations(vet_out[0]):
            nums = sorted(owners.get(a, set()) | owners.get(b, set()))
            if not blame or len(nums) < 2:
                continue
            who = sorted(blame)[0]
            try:
                comment(repo, token, who,
                        "queue-precheck: the merged queue does not compile - `%s` and `%s` both declare `%s` "
                        "(%s:%s and %s:%s). %s: one of these must land first, or drop its duplicate, before the "
                        "queue can batch them together."
                        % (a, b, sym, a, la, b, lb, " / ".join("#%d" % n for n in nums)), a.dry_run)
            except Exception as e:  # diagnostics must never hide the status
                print("queue-precheck: could not comment the colliding pair: %s" % e, file=sys.stderr)
    # A build item (a go test timeout, a panic, a dead binary) cannot be re-run against a prefix, so it is never
    # blamed. With one present, no PR is reported green either: the red is real and must stay visible until a later
    # run or the batch shows it a flake. Posting no status is safe: queue_conditions only veto a failure (.mergify.yml
    # "a failing status keeps a PR out, a missing one does not"), and a red batch is split by Mergify itself, never
    # dumped (batch_max_failure_resolution_attempts is unset there, default null: split until the root cause).
    unattributable = [f for f in fails if not attributable(f)]
    for p, state, desc in statuses(merged, blame, unattributable, short, red=True):
        set_status(repo, token, p["sha"], state, desc, a.dry_run)
    if unattributable:
        print(time.strftime("%H:%M:%S"), "UNATTRIBUTABLE red (not a vet or top-level test failure): %s; no PR blamed"
              % unattributable, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

"""Tests of scripts/queue_precheck.py: the queue's order, the checks a diff gets, and who is blamed."""
import importlib.util
import pathlib

HERE = pathlib.Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("queue_precheck", HERE / "queue_precheck.py")
qp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(qp)

REPO = "o/gorge"


def pr(n, head="pr/x", fast=("SUCCESS", "2026-11-20T10:00:00Z"), lint=("SUCCESS", "2026-11-20T10:00:00Z"),
       draft=False, repo=REPO, extra=None, labels=()):
    checks = {"fast": fast, "lint": lint}
    checks.update(extra or {})
    return {"number": n, "isDraft": draft, "baseRefName": "main", "headRefName": head, "sha": "s%d" % n,
            "headRepo": repo, "labels": list(labels), "checks": checks}


def test_queue_order_is_mergifys_priority_then_queue_time():
    prs = [pr(1, fast=("SUCCESS", "2026-11-20T10:05:00Z")),
           pr(2, head="evl/a", fast=("SUCCESS", "2026-11-20T10:09:00Z")),
           pr(3, head="hotfix/b", fast=("SUCCESS", "2026-11-20T10:10:00Z")),
           pr(4, fast=("SUCCESS", "2026-11-20T10:01:00Z")),
           pr(5, labels=("hotfix",), fast=("SUCCESS", "2026-11-20T10:20:00Z"))]
    assert [p["number"] for p in qp.queued(prs, REPO)] == [3, 5, 2, 4, 1]


def test_queue_skips_what_mergify_does_not_queue():
    prs = [pr(1, draft=True), pr(2, repo="fork/gorge"), pr(3, fast=("FAILURE", "x")), pr(4, lint=("", None)),
           pr(5, head="mergify/merge-queue/abc"), pr(6, extra={"queue-precheck": ("FAILURE", "x")}), pr(7)]
    assert [p["number"] for p in qp.queued(prs, REPO)] == [7]


def test_plan_runs_census_of_touched_packages_and_kgen_for_dirac_or_engine():
    census = ["./dirac/kgen", "./dirac/manifest", "./engine/rules", "./dirac/oracle", "./internal/codeshape"]
    pk, kgen, rp, _ = qp.plan(["dirac/manifest/mech.go", "dirac/oracle/x_test.go", "engine/rules/a.go"], census)
    assert pk == ["./dirac/manifest"] and kgen and rp  # the oracle and rules censuses are the batch's (minutes long)
    pk, kgen, rp, _ = qp.plan(["server/gorged/main.go", "internal/codeshape/a.go"], census)
    assert pk == ["./internal/codeshape"] and not kgen and not rp


def test_plan_replays_for_dirac_code_outside_kgen_or_a_recording():
    # 11-20, the 7th red: dirac/mana*.go alone moved the stdmeta and MBC lockstep replays.
    assert qp.plan(["dirac/mana_pool.go"], [])[2]
    assert qp.plan(["dirac/oracle/testdata/repro/x.repro.json"], [])[2]
    assert not qp.plan(["dirac/kgen/lower.go"], [])[2]  # kgen's own tests cover it
    assert not qp.plan(["dirac/mana_test.go", "engine/rules/a.go"], [])[2]


def test_replays_are_the_dirac_repros_jobs_set():
    # 11-20 #2849: TestStdDsk/TestStdPool ReprosLockstep and TestReproManifest were outside a hand-written subset.
    # The manifest is the shards TestReproManifest0..7 (repro_manifest_test.go).
    rx = qp.replays_rx((HERE.parent / qp.CI_YML).read_text())
    import re
    for name in ("TestStdDskReprosLockstep", "TestStdMshReprosLockstep", "TestReproManifest0", "TestReproManifest7",
                 "TestStdMetaReprosLockstep", "TestMBCStormTheSeedcoreReprosLockstep", "TestRefusedEntriesStillDiverge0",
                 "TestRefusedEntriesStillDiverge7"):
        assert re.search(rx, name), (rx, name)
    assert qp.replays_rx("jobs:\n  dirac-repros:\n    steps:\n      - run: go test -list 'Repro|^X$' ./dirac/oracle | grep\n  other:\n") == "Repro|^X$"


def test_attribute_blames_the_first_prefix_that_fails_and_drops_main_reds():
    order = [pr(10), pr(11), pr(12)]
    a, b, m = ("test", "./dirac/kgen", "TestRefused"), ("vet", "./engine/cards", ""), ("test", "./x", "TestMainRed")
    fails_at = {1: set(), 2: {a}, 3: {a, b}}  # #11 breaks a; #12 (with #10, #11 ahead) breaks b
    blame = qp.attribute([a, b, m], order, lambda items: [i for i in items if i == m],
                         lambda k, items: [i for i in items if i in fails_at[k]])
    assert blame == {11: [a], 12: [b]}


def test_attribute_blames_nobody_when_only_main_is_red():
    m = ("test", "./x", "TestMainRed")
    assert qp.attribute([m], [pr(1)], lambda items: items, lambda k, items: items) == {}


def test_build_item_never_blames_the_queue_tail():
    # run 45942346738 (11-26): ./dirac/oracle's replay chunk hit go test's own -timeout 15m; every failure line
    # carried a subtest "/" or no Test at all, so the group was labelled "build". run_checks(only=...) re-runs vet
    # and test items only: the build item ran nothing, "passed" every prefix, attribute() drove hi to the queue's
    # length and blamed order[hi-1], the tail (#5467; its build and vet are clean). A build item is not
    # attributable: a timeout reproduces on every prefix on the same loaded runner, blaming order[0] instead.
    order = [pr(20), pr(21), pr(22)]
    b = ("build", "./dirac/oracle", "")
    t = ("test", "./engine/rules", "TestHeads")

    def on_prefix(k, items):
        return [i for i in items if i == t and k >= 2]  # #21 breaks t
    blame = qp.attribute([b, t], order, lambda items: [], on_prefix)
    assert blame == {21: [t]}  # no tail blame for a build item; the red test item still attributes
    assert not qp.attributable(b) and qp.attributable(t) and qp.attributable(("vet", "./x", ""))


def test_queue_skips_conflicting_prs():
    p = pr(1)
    p["mergeable"] = "CONFLICTING"
    assert [x["number"] for x in qp.queued([p, pr(2)], REPO)] == [2]


def test_mergifys_batches_set_the_order():
    # 11-20: batch #2869 held #2744, which the estimate had outside its head.
    pulls = [{"number": 2869, "head": {"ref": "mergify/merge-queue/a"}, "created_at": "2026-11-20T21:46:49Z",
              "body": "#2669 #2688 #2744"},
             {"number": 2870, "head": {"ref": "mergify/merge-queue/b"}, "created_at": "2026-11-20T21:47:05Z",
              "body": "#2669 #2688 #2744 #2745 and #2669 again"},
             {"number": 2862, "head": {"ref": "mergify/merge-queue/c"}, "created_at": "2026-11-20T21:30:00Z",
              "body": "#1 #2 #3 #4 #5 #6"},
             {"number": 2700, "head": {"ref": "pr/x"}, "created_at": "2026-11-20T21:50:00Z", "body": "#9"}]
    assert qp.batch_numbers(pulls, "2026-11-20T21:41:00Z") == [2669, 2688, 2744, 2745]
    est = [pr(n) for n in (2540, 2669, 2688, 2716, 2744)]
    assert [p["number"] for p in qp.head_order([2669, 2744, 9999], est, 4, fresh=2)] == [2669, 2744, 2540, 2688]


def test_head_order_always_reaches_prs_without_a_status():
    # 11-21: queue_conditions require a passing queue-precheck. The batched PRs already carry one; a run must still
    # reach the next PRs that do not, or the queue drains before any new PR may batch.
    passed = {"queue-precheck": ("SUCCESS", "2026-11-21T10:00:00Z")}
    est = [pr(n, extra=passed if n < 120 else None) for n in range(100, 130)]
    batch = list(range(100, 120))  # two full batches, all passed
    got = [p["number"] for p in qp.head_order(batch, est, 20)]
    assert got[:20] == batch and got[20:] == list(range(120, 130))
    # every queued PR enters the combined tree, passed or not: a passing status on #200 was earned against the
    # queue as it stood then, not against #201, which arrived afterwards.
    est2 = [pr(200, extra=passed), pr(201)]
    assert [p["number"] for p in qp.head_order([], est2, 20)] == [200, 201]


def test_head_order_merges_a_passed_pr_with_a_newcomer():
    # 11-28 batch 46174360242: #5994 had held a passing status for an hour when #6078 arrived; the two declared
    # TestPhasedOutUntapOtherStaticDoesNotUntap twice. head_order dropped #5994 (it held a status), so no run
    # ever compiled the pair together and the batch's prepare died instead.
    passed = {"queue-precheck": ("SUCCESS", "2026-11-28T14:30:00Z")}
    est = [pr(5994, extra=passed), pr(6078, extra=passed)]
    assert [p["number"] for p in qp.head_order([], est, 20)] == [5994, 6078]


def test_duplicate_declarations_names_both_files():
    # the exact go vet lines from run 46174360242's prepare (a semantic conflict between #6078 and #5994)
    stderr = (
        "# github.com/adams-shaun/gorge/engine/rules [github.com/adams-shaun/gorge/engine/rules.test]\n"
        "engine/rules/untapother_phasedout_test.go:14:6: "
        "TestPhasedOutUntapOtherStaticDoesNotUntap redeclared in this block\n"
        "\tengine/rules/untap_phased_source_test.go:40:6: "
        "other declaration of TestPhasedOutUntapOtherStaticDoesNotUntap\n")
    assert qp.duplicate_declarations(stderr) == [(
        "engine/rules/untapother_phasedout_test.go", "14", "TestPhasedOutUntapOtherStaticDoesNotUntap",
        "engine/rules/untap_phased_source_test.go", "40")]
    assert qp.duplicate_declarations("engine/rules/x.go:1:2: undefined: y\n") == []


def test_files_to_prs_names_both_sides_of_a_collision():
    # the two files in 46174360242 were changed by different PRs; that is the pair a comment must name
    class R:
        def __init__(self, out):
            self.stdout = out

    def fake(*args, cwd=None, check=True):
        return R({5994: "engine/rules/untap_phased_source_test.go\n",
                  6078: "engine/rules/untapother_phasedout_test.go\n"}[int(args[4].rsplit("/", 1)[-1])])
    orig, qp.sh = qp.sh, fake
    try:
        owners = qp.files_to_prs([pr(5994), pr(6078)], "b", "/tmp")
    finally:
        qp.sh = orig
    assert owners == {"engine/rules/untap_phased_source_test.go": {5994},
                      "engine/rules/untapother_phasedout_test.go": {6078}}


def test_generated_files_run_dirac_freshness_pins():
    # 11-20 #2744: ask ordinal 157 given twice; TestAskKindsUnchanged and TestManifestGenIsCurrent live in ./dirac.
    census = ["./dirac", "./dirac/manifest", "./engine/effects"]
    assert "./dirac" in qp.plan(["dirac/manifest/key/raProtectionChoice"], census)[0]
    assert "./engine/effects" in qp.plan(["engine/effects/kinds_gen.go"], census)[0]
    assert "./dirac" not in qp.plan(["engine/effects/a.go"], census)[0]
    import re
    assert re.search(qp.CENSUS, "TestAskKindsUnchanged") and re.search(qp.CENSUS, "TestManifestGenIsCurrent")


def test_dirac_code_runs_the_state_bar():
    # 11-20 batch #2874: tail-18 at 45184 B against the 45056 bar, summed over the batch's PRs (register cause 96).
    assert qp.plan(["dirac/coldstore.go"], [])[3]
    assert qp.plan(["dirac/kgen/lower.go"], [])[3]  # kgen's lowering sizes the pools' cold arrays
    assert qp.plan(["dirac/support/refused"], [])[3]  # so does the supported set
    assert qp.plan(["engine/effects/a.go"], [])[3]
    assert not qp.plan(["server/gorged/main.go", "bots/x.go"], [])[3]
    import re
    for n in ("TestEveryPoolFitsTheStateBar", "TestStateSize", "TestColdArraysHoldNoPointers"):
        assert re.match(qp.STATE_BAR, n)


def test_attribute_bisects_and_shares_runs():
    # 11-21: a linear prefix scan built one merged tree per queue PR (24 min for a 9-PR head).
    order = [pr(n) for n in range(100, 116)]  # 16 PRs
    a, b = ("test", "./dirac/oracle", "TestRainOfRust"), ("test", "./dirac", "TestAskKindsUnchanged")
    first = {a: 6, b: 13}  # #105 breaks a, #112 breaks b
    calls = []

    def on_prefix(k, items):
        calls.append(k)
        return [i for i in items if k >= first[i]]
    rounds = []

    def run(jobs):
        rounds.append(len(jobs))
        return [j() for j in jobs]
    blame = qp.attribute([a, b], order, lambda items: [], on_prefix, run=run)
    assert blame == {105: [a], 112: [b]}
    assert len(calls) == len(set(calls))  # each k run once
    # 11-22: one prefix per round was 8 rounds here; up to ATTR_PROBES per open range, concurrently, is 3
    assert len(rounds) <= 3 and max(rounds) <= qp.ATTR_MAX_PROBES + 1


def test_attribute_replays_the_11_22_red_in_two_rounds_with_main_in_the_first():
    # run 45081655420 (11-22 23:17Z): 14 PRs merged, #3124 (12th) and #3137 (13th) each broke a replay; the serial
    # bisection took the main-alone check plus 5 rounds of prefixes (653 s).
    order = [pr(n) for n in (3483, 3482, 3484, 3489, 3488, 3182, 3122, 3495, 3490, 3491, 3188, 3124, 3137, 3494)]
    a, b = ("test", "./dirac/oracle", "TestStdSetReprosLockstep"), ("test", "./dirac/oracle", "TestMBCSetessanBattlePriestReprosLockstep")
    first = {a: 12, b: 13}
    rounds, mains = [], []

    def run(jobs):
        rounds.append(len(jobs))
        return [j() for j in jobs]
    blame = qp.attribute([a, b], order, lambda items: mains.append(len(rounds)) or [],
                         lambda k, items: [i for i in items if k >= first[i]], run=run)
    assert blame == {3124: [a], 3137: [b]}
    assert mains == [1]  # main alone runs beside the first round's probes
    assert len(rounds) <= 3


def test_probe_points_split_the_open_range():
    assert qp.probe_points(1, 16) == [4, 8, 12]
    assert qp.probe_points(5, 8) == [5, 6, 7]
    assert qp.probe_points(12, 13) == [12]


def test_conflicting_prs_do_not_use_a_slot():
    # 11-22: 18 conflicting PRs (GitHub's mergeable read UNKNOWN) filled the head of every run; none merged, no
    # status was posted, and the gated queue merged nothing for 5.5 h.
    order = [pr(n) for n in range(1, 31)]
    conflicting = set(range(1, 19))
    merged = qp.merge_until(order, 10, lambda p: p["number"] not in conflicting)
    assert [p["number"] for p in merged] == list(range(19, 29))
    assert qp.merge_until(order, 50, lambda p: p["number"] not in conflicting)[-1]["number"] == 30


def test_replay_chunks_cover_every_name_once():
    # 11-22: the whole replay set (448 s) was a run's longest command; it now runs in REPLAY_CHUNKS concurrent chunks.
    import re
    names = ["TestStd%dReprosLockstep" % i for i in range(10)] + ["TestRefusedEntriesStillDiverge"]
    chunks = qp.chunk_names(names, 3)
    assert len(chunks) == 3
    hit = [n for n in names for c in chunks if re.match(c, n)]
    assert sorted(hit) == sorted(names)  # each name in exactly one chunk
    assert qp.chunk_names(["TestA"], 3) == ["^(TestA)$"]
    assert qp.BATCH_WAIT == 0


def test_tree_wide_ratchets_run_for_any_go_change():
    # 11-21 batch #3304: #3171 grew dirac (*State).scriptOffers past internal/codeshape's complexity ceiling; the
    # ratchet lives in internal/codeshape, which the touched packages' census never selects.
    assert qp.tree_wide(["dirac/script_offers.go"]) and qp.tree_wide(["server/host/x_test.go"])
    assert not qp.tree_wide(["dirac/support/evidence-games.tsv", "docs/site/index.md"])
    pkgs = {g[0][0]: g for g in qp.TREE_WIDE}
    assert pkgs["./internal/codeshape"][1:] == ("", "")  # the whole package: every function, shape and strings ratchet
    assert pkgs["./internal/archtest"][2] == "^TestEngineCompilesFor32Bit$"  # all but the ~50 s 386 build


def test_the_gate_runs_on_main_pushes_only():
    # 11-23 00:26-00:40Z: run 45088771344, started by a mergify/merge-queue/* push, held the one concurrency slot and
    # was cancelled when its batch closed; 22 main-push runs waited behind it and none ran (23 min with no green run).
    # A batch forms only from PRs a run already passed, so a batch-branch run only blocks the gate.
    import re
    wf = (HERE.parent / ".github/workflows/queue-precheck.yml").read_text()
    on = wf[wf.index("\non:\n"):wf.index("\npermissions:")]
    assert re.search(r"^  push:\n    branches: \[main\]$", on, re.M), on
    assert "mergify" not in on and "pull_request" not in on
    assert "schedule:" in on  # the floor
    assert re.search(r"^concurrency:\n  group: queue-precheck\n  cancel-in-progress: false$", wf, re.M)


def test_a_previously_failed_pr_is_rechecked_and_can_earn_a_success():
    # 11-28 #6204: dequeued 22:06Z, `@mergifyio requeue` at 22:14:16Z, then Mergify `waiting` forever because its
    # queue-precheck FAILURE was frozen for the head. A later run must merge it like any other PR; a green merge is a
    # success, never an assertion that main is now green.
    failed = {"queue-precheck": ("FAILURE", "2026-11-28T22:06:00Z")}
    prs = [pr(6204, head="pr/agent-20261128T134213Z-ebf5a538", extra=failed)]
    assert qp.queued(prs, REPO) == []                       # not in the healthy queue...
    retry = qp.retryable(prs, REPO)                         # ...but re-checked on the next run
    assert [p["number"] for p in retry] == [6204]
    merged = qp.merge_queue([], 0, retry, lambda p: True)   # a real merge of its head onto the main of now
    assert [p["number"] for p in merged] == [6204]
    assert [(p["number"], s) for p, s, _ in qp.statuses(merged, {}, [], "abcd1234", red=False)] == [(6204, "success")]


def test_a_previously_failed_pr_that_still_breaks_an_item_keeps_its_failure():
    failed = {"queue-precheck": ("FAILURE", "2026-11-28T22:06:00Z")}
    retry = qp.retryable([pr(6204, extra=failed)], REPO)
    merged = qp.merge_queue([], 0, retry, lambda p: True)
    item = ("test", "./dirac/oracle", "TestReproManifest1")
    blame = qp.attribute([item], merged, lambda items: [], lambda k, items: items)
    assert blame == {6204: [item]}
    # the failure is posted afresh, so its age reflects this re-check rather than a stale earlier run
    assert [(p["number"], s) for p, s, _ in qp.statuses(merged, blame, [], "abcd1234", red=True)] == [(6204, "failure")]


def test_retries_are_bounded_and_merge_after_the_healthy_queue():
    failed = {"queue-precheck": ("FAILURE", "2026-11-28T22:06:00Z")}
    stale = [pr(n, extra=failed) for n in range(100, 130)]  # far more than one run may re-check
    retry = qp.retryable(stale, REPO)
    assert 0 < qp.RETRY_N < len(stale) and len(retry) == qp.RETRY_N
    healthy = qp.queued([pr(1), pr(2)], REPO)
    order = qp.head_order([], healthy, 20)
    calls = []
    merged = qp.merge_queue(order, 2, retry, lambda p: calls.append(p["number"]) or True)
    assert calls[:2] == [1, 2]                              # the healthy queue first and unaltered
    assert calls[2:] == [p["number"] for p in retry]        # then the bounded stale set
    assert [p["number"] for p in merged] == [1, 2] + [p["number"] for p in retry]


def test_a_run_with_no_previously_failed_pr_is_unchanged():
    passed = {"queue-precheck": ("SUCCESS", "2026-11-21T10:00:00Z")}
    prs = [pr(1, extra=passed), pr(2)]
    assert qp.retryable(prs, REPO) == []
    est = qp.queued(prs, REPO)
    assert [p["number"] for p in est] == [1, 2]
    merged = qp.merge_queue(qp.head_order([], est, 20), 2, [], lambda p: True)
    assert [p["number"] for p in merged] == [1, 2]
    assert [s for _, s, _ in qp.statuses(merged, {}, [], "abcd1234", red=False)] == ["success", "success"]


def test_retryable_is_queueable_failed_prs_only_stalest_first():
    def fail_at(at):
        return {"queue-precheck": ("FAILURE", at)}
    ok = {"queue-precheck": ("SUCCESS", "2026-11-28T22:00:00Z")}
    conflict = pr(4, extra=fail_at("2026-11-28T22:00:00Z"))
    conflict["mergeable"] = "CONFLICTING"
    prs = [pr(1, draft=True, extra=fail_at("2026-11-28T22:00:00Z")),
           pr(2, repo="fork/gorge", extra=fail_at("2026-11-28T22:00:00Z")),
           pr(3, fast=("FAILURE", "x"), extra=fail_at("2026-11-28T22:00:00Z")),
           conflict,
           pr(5, head="mergify/merge-queue/a", extra=fail_at("2026-11-28T22:00:00Z")),
           pr(6, extra=ok),
           pr(7, extra=fail_at("2026-11-28T22:10:00Z")),
           pr(8, extra={"queue-precheck": ("ERROR", "2026-11-28T21:00:00Z")})]
    # only queueable FAILURE/ERROR PRs, oldest status first so a PR that keeps failing rotates to the back:
    assert [p["number"] for p in qp.retryable(prs, REPO)] == [8, 7]


def test_an_unattributable_red_still_clears_nobody():
    # a rule this change must not weaken: a red that cannot be re-run against a prefix (a go test timeout, a panic, a
    # dead binary) posts no success, so no PR is waiting on a lie. A named culprit is still failed.
    merged = [pr(1), pr(2)]
    build = [("build", "./dirac/oracle", "")]
    assert qp.statuses(merged, {}, build, "abcd1234", red=True) == []
    got = qp.statuses(merged, {2: [("test", "./x", "TestY")]}, build, "abcd1234", red=True)
    assert [(p["number"], s) for p, s, _ in got] == [(2, "failure")]

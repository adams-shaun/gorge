#!/usr/bin/env python3
"""The time limit on ci.yml's EDH4 instruction step: a hung bench must not hold a merge-queue batch. Stdlib only:

    python3 scripts/dirac_instr_batch_hang_test.py

The step's own `run:` block is read from ci.yml and run as GitHub runs it (bash -e), against a stub
scripts/dirac-instr-batch.sh. A stub `timeout` on PATH shrinks the step's limits to one second and
then runs the real one; a stub `date` picks the report-only or the enforcing side of 2026-12-18.
"""

import os
import shutil
import signal
import stat
import subprocess
import tempfile
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
WORKFLOW = os.path.join(HERE, "..", ".github", "workflows", "ci.yml")
STEP = "Four-seat Commander instructions against the committed base"
REPORT_DAY, ENFORCE_DAY = "20261217", "20261218"

STUB_TIMEOUT = """#!/usr/bin/env bash
# timeout -k <grace> <limit> <cmd...>, with both durations cut to 1 s. Anything else is refused.
[ "$1" = -k ] || { echo "stub timeout: unexpected arguments: $*" >&2; exit 99; }
shift 3
exec %s -k 1 1 "$@"
"""

STUB_DATE = """#!/usr/bin/env bash
echo "$STUB_DAY"
"""


def step_lines():
    """The workflow lines of the step named STEP, its name line first."""
    with open(WORKFLOW) as f:
        lines = f.read().splitlines()
    start = lines.index("      - name: " + STEP)
    end = start + 1
    while end < len(lines) and (not lines[end].strip() or lines[end].startswith("        ")):
        end += 1
    return lines[start:end]


def run_block():
    lines = step_lines()
    body = lines[lines.index("        run: |") + 1:]
    return "".join(ln[10:] + "\n" for ln in body if ln.startswith(" " * 10))


class TestStepTimeLimit(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="instr-hang-")
        os.makedirs(os.path.join(self.tmp, "scripts"))
        os.makedirs(os.path.join(self.tmp, "bin"))
        for name, body in (("timeout", STUB_TIMEOUT % shutil.which("timeout")), ("date", STUB_DATE)):
            p = os.path.join(self.tmp, "bin", name)
            with open(p, "w") as f:
                f.write(body)
            os.chmod(p, os.stat(p).st_mode | stat.S_IXUSR)

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def run_step(self, script, day):
        with open(os.path.join(self.tmp, "scripts", "dirac-instr-batch.sh"), "w") as f:
            f.write(script)
        env = dict(os.environ, STUB_DAY=day)
        env["PATH"] = os.path.join(self.tmp, "bin") + os.pathsep + env["PATH"]
        # A file, not a pipe: a surviving grandchild would hold a pipe open past the step's exit.
        out = os.path.join(self.tmp, "out")
        with open(out, "w") as f:
            p = subprocess.Popen(["bash", "-e", "-c", run_block()], cwd=self.tmp, env=env,
                                 stdout=f, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                rc = p.wait(timeout=15)
            except subprocess.TimeoutExpired:
                os.killpg(p.pid, signal.SIGKILL)
                p.wait()
                self.fail("the step has no time limit: the hung script was still running after 15 s")
        with open(out) as f:
            return rc, f.read()

    # The bench is a grandchild of the step, as under dirac-instr-batch.sh.
    HANG = 'echo "enforce=$INSTR_EDH4_ENFORCE"\nsleep 60 & echo $! >bench.pid\nwait\n'

    def assert_bench_killed(self):
        with open(os.path.join(self.tmp, "bench.pid")) as f:
            pid = int(f.read())
        for _ in range(50):
            try:
                with open("/proc/%d/stat" % pid) as f:
                    if f.read().rsplit(")", 1)[1].split()[0] == "Z":
                        return
            except FileNotFoundError:
                return
            time.sleep(0.1)
        os.kill(pid, signal.SIGKILL)
        self.fail("the hung bench outlived the step")

    def test_a_hang_is_reported_before_the_enforcing_date(self):
        rc, out = self.run_step(self.HANG, REPORT_DAY)
        self.assertIn("enforce=0", out)
        self.assertEqual(rc, 0, out)
        self.assertIn("BenchmarkTransitionEDH4: not measured: no result within", out)
        self.assert_bench_killed()

    def test_a_hang_fails_from_the_enforcing_date(self):
        rc, out = self.run_step(self.HANG, ENFORCE_DAY)
        self.assertIn("enforce=1", out)
        self.assertEqual(rc, 2, out)
        self.assertIn("BenchmarkTransitionEDH4: not measured: no result within", out)
        self.assert_bench_killed()

    def test_a_hang_that_ignores_term_is_killed(self):
        rc, out = self.run_step("trap '' TERM\n" + self.HANG, REPORT_DAY)
        self.assertEqual(rc, 0, out)
        self.assertIn("not measured: no result within", out)
        self.assert_bench_killed()

    def test_the_scripts_own_status_is_kept(self):
        for want in (0, 1, 2):
            rc, out = self.run_step("exit %d\n" % want, ENFORCE_DAY)
            self.assertEqual(rc, want, out)
            self.assertNotIn("not measured", out)

    def test_the_step_limit_is_above_the_shell_limit(self):
        # The step's own limit fails even a report-only run, so the shell's must expire first.
        minutes = [ln.split(":")[1] for ln in step_lines() if ln.startswith("        timeout-minutes:")]
        self.assertEqual(len(minutes), 1, "no step-level timeout-minutes")
        words = run_block().split()
        i = words.index("timeout")
        self.assertEqual(words[i + 1], "-k")
        self.assertGreater(int(minutes[0]) * 60, int(words[i + 2]) + int(words[i + 3]))


if __name__ == "__main__":
    unittest.main()

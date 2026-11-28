#!/usr/bin/env python3
"""dirac-evidence.sh's pod runs take POD_POLICY and CMD_MINI=0. Stdlib only:

    python3 scripts/dirac_evidence_pod_policy_test.py

The script runs from a copy in a temporary git root whose PATH holds a stub make
(the tables step) and a stub go whose build writes a stub kfuzz: that kfuzz records
its command line, one line per run, and exits 0.
"""

import os
import shutil
import stat
import subprocess
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))

STUB_MAKE = "#!/bin/sh\nexit 0\n"
# go build -trimpath -o <path> <pkg>: write the recording kfuzz at <path>.
STUB_GO = """#!/bin/sh
while [ $# -gt 0 ]; do
	if [ "$1" = -o ]; then shift; dst=$1; fi
	shift
done
cat >"$dst" <<'EOF'
#!/bin/sh
echo "$*" >>"$KFUZZ_LOG"
exit 0
EOF
chmod +x "$dst"
"""


def executable(path, text):
    with open(path, "w") as f:
        f.write(text)
    os.chmod(path, os.stat(path).st_mode | stat.S_IXUSR)


class TestPodPolicy(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.top = os.path.join(self.tmp.name, "root")
        os.makedirs(os.path.join(self.top, "scripts"))
        shutil.copy(os.path.join(HERE, "dirac-evidence.sh"), os.path.join(self.top, "scripts"))
        subprocess.run(["git", "init", "-q", self.top], check=True)
        self.bin = os.path.join(self.tmp.name, "bin")
        os.makedirs(self.bin)
        executable(os.path.join(self.bin, "make"), STUB_MAKE)
        executable(os.path.join(self.bin, "go"), STUB_GO)
        self.log = os.path.join(self.tmp.name, "kfuzz.log")

    # every variable the generated line reads, so a caller's environment cannot
    # reach the recorded command line (WORKERS, GATE_SLICE and PLAY_REFUSED leak
    # -workers, drop -evidence and add -play-refused).
    SCRUB = ("PODS", "CMD_MINI", "POD_POLICY", "WORKERS", "GATE_SLICE", "PLAY_REFUSED")

    def lines(self, pool, **env):
        """The kfuzz command lines one surface/mulligan run of pool records."""
        e = {k: v for k, v in os.environ.items() if k not in self.SCRUB}
        e.update(env)
        e.update(PATH=self.bin + os.pathsep + os.environ["PATH"], KFUZZ_LOG=self.log,
                 POOLS=pool, SURFACES="full", MULLIGANS="0")
        if os.path.exists(self.log):
            os.remove(self.log)
        out = os.path.join(self.tmp.name, "out")
        r = subprocess.run(["bash", os.path.join(self.top, "scripts", "dirac-evidence.sh"), out],
                           env=e, cwd=self.top, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        with open(self.log) as f:
            got = f.read().splitlines()
        self.assertEqual(len(got), 1, got)
        return got[0].replace(out, "<out>")

    def test_hosted_pod_heuristic_full_decks(self):
        line = self.lines("pod-hosted-cmdr", POD_POLICY="heuristic", CMD_MINI="0", PODS="400")
        self.assertIn("-kernel hosted-cmdr -seats 4 -pods 400 -policy heuristic ", line)
        self.assertNotIn("-cmd-mini", line)
        self.assertIn("-absolute", line)

    def test_unset_pod_cmd5_line_is_unchanged(self):
        line = self.lines("pod-cmd5")
        want = ("-kernel cmd5 -seats 4 -pods 1500 -cmd-mini 60 -first-pair 0 -pairs 1500 -seed 1 "
                "-keep-going -surface full -mulligans 0 -shrink 0 -workers 4 -absolute -implicates-all "
                "-out <out>/pod-cmd5.full.m0.repros -evidence <out>/pod-cmd5.full.m0.evidence")
        self.assertEqual(line, want)

    def test_policy_reaches_pod_runs_only(self):
        line = self.lines("fdn", POD_POLICY="heuristic", CMD_MINI="0")
        self.assertNotIn("-policy", line)
        self.assertNotIn("-cmd-mini", line)


if __name__ == "__main__":
    unittest.main()

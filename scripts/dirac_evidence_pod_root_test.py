#!/usr/bin/env python3
"""dirac-evidence.sh's pod runs play a pool tree outside the repository under POD_POOL_ROOT.
Stdlib only:

    python3 scripts/dirac_evidence_pod_root_test.py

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


class TestPodPoolRoot(unittest.TestCase):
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
        # one pool tree, dsv1-casual's: decks/ and pool.tsv
        self.root = os.path.join(self.tmp.name, "podroot")
        os.makedirs(os.path.join(self.root, "dsv1-casual", "decks"))
        open(os.path.join(self.root, "dsv1-casual", "pool.tsv"), "w").close()

    # every variable the generated line reads, so a caller's environment cannot
    # reach the recorded command line.
    SCRUB = ("PODS", "CMD_MINI", "POD_POLICY", "POD_POOL_ROOT", "WORKERS", "GATE_SLICE", "PLAY_REFUSED")

    def lines(self, pool, **env):
        """The kfuzz command line one surface/mulligan run of pool records."""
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
        return got[0].replace(out, "<out>").replace(self.root, "<root>")

    def test_pod_pool_root_plays_the_tree(self):
        line = self.lines("pod-dsv1-casual", POD_POOL_ROOT=self.root, POD_POLICY="heuristic",
                          CMD_MINI="0", PODS="400")
        self.assertIn("-kernel fdn -set dsv1-casual -decks <root>/dsv1-casual/decks "
                      "-pool <root>/dsv1-casual/pool.tsv -seats 4 -pods 400 -policy heuristic ", line)
        self.assertNotIn("-cmd-mini", line)
        self.assertIn("-absolute", line)
        self.assertIn("-evidence <out>/pod-dsv1-casual.full.m0.evidence", line)

    def test_pod_without_a_tree_under_the_root_is_unchanged(self):
        # the root holds no cmd5 tree: the run is the registered pool's, as before
        line = self.lines("pod-cmd5", POD_POOL_ROOT=self.root)
        self.assertIn("-kernel cmd5 -seats 4 -pods 1500 -cmd-mini 60 ", line)
        self.assertNotIn("-set", line)

    def test_unset_pod_cmd5_line_is_unchanged(self):
        line = self.lines("pod-cmd5")
        want = ("-kernel cmd5 -seats 4 -pods 1500 -cmd-mini 60 -first-pair 0 -pairs 1500 -seed 1 "
                "-keep-going -surface full -mulligans 0 -shrink 0 -workers 4 -absolute -implicates-all "
                "-out <out>/pod-cmd5.full.m0.repros -evidence <out>/pod-cmd5.full.m0.evidence")
        self.assertEqual(line, want)


if __name__ == "__main__":
    unittest.main()

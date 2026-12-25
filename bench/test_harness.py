#!/usr/bin/env python3
"""In-repo self-test for bench/harness.py using dummy binaries.

Run: python3 bench/test_harness.py   (or: make test-harness)

This makes the harness self-test reproducible in CI without needing the real
protocol stack: the dummies implement just the CLI contract surface (READY line,
HTTP PUT seed acceptance, yang validate exit code, loadgen rps line). It checks:
  - happy path emits exactly the six METRIC lines in contract order;
  - non-zero yang validate exits and prints no METRIC lines;
  - a padded READY line or any extra stdout line before READY is rejected;
  - a yang validate OK line that does not match
    "OK modules=<n> module-set-id=<64 hex>" is rejected;
  - loadgen stdout that is malformed or reports errors/zero counters is
    rejected even when the process exits 0;
  - loadgen failures print no METRIC lines.
"""

import errno
import os
import re
import socket
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
HARNESS = os.path.join(HERE, "harness.py")
METRIC_NAMES = [
    "startup_ms",
    "rss_mb",
    "binary_mb",
    "netconf_rps",
    "restconf_rps",
    "yang_parse_ms",
]

DUMMY_LIGHTY = """#!/usr/bin/env python3
import http.server
import os
import signal
import sys
import threading
import time

args = sys.argv[1:]
if args and args[0] == "version":
    print("lighty dummy")
    sys.exit(0)
if args and args[0] == "yang":
    time.sleep(float(os.environ.get("DUMMY_YANG_SLEEP", "0.01")))
    rc = int(os.environ.get("DUMMY_YANG_EXIT", "0"))
    if rc:
        print("dummy yang failure", file=sys.stderr)
        sys.exit(rc)
    print(os.environ.get("DUMMY_YANG_OK", "OK modules=1 module-set-id=" + "a" * 64))
    sys.exit(0)
if args and args[0] == "serve":
    rest = "127.0.0.1:18181"
    for i, a in enumerate(args):
        if a == "--restconf-addr" and i + 1 < len(args):
            rest = args[i + 1]
    host, port = rest.rsplit(":", 1)

    class H(http.server.BaseHTTPRequestHandler):
        def do_PUT(self):
            n = int(self.headers.get("Content-Length", "0"))
            self.rfile.read(n)
            self.send_response(204)
            self.end_headers()

        def log_message(self, *a):
            pass

    srv = http.server.ThreadingHTTPServer((host, int(port)), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()

    def on_term(*_):
        srv.shutdown()
        sys.exit(0)

    signal.signal(signal.SIGTERM, on_term)
    signal.signal(signal.SIGINT, on_term)
    noise = os.environ.get("DUMMY_SERVE_NOISE")
    if noise:
        print(noise, flush=True)
    print(os.environ.get("DUMMY_READY_TEXT", "LIGHTY READY"), flush=True)
    while True:
        time.sleep(0.05)
print("dummy lighty: unknown command", file=sys.stderr)
sys.exit(2)
"""

DUMMY_LOADGEN = """#!/usr/bin/env python3
import os
import sys

rc = int(os.environ.get("DUMMY_LOADGEN_EXIT", "0"))
if rc:
    print("dummy loadgen failure", file=sys.stderr)
    sys.exit(rc)
print(os.environ.get("DUMMY_LOADGEN_LINE", "rps=12345.5 ok=100 errors=0 seconds=0.1"))
"""


def free_port():
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


class HarnessSelfTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory(prefix="lighty-harness-test-")
        d = cls.tmp.name
        cls.lighty = os.path.join(d, "lighty-dummy")
        cls.loadgen = os.path.join(d, "loadgen-dummy")
        cls.seed = os.path.join(d, "seed.json")
        for path, content in ((cls.lighty, DUMMY_LIGHTY), (cls.loadgen, DUMMY_LOADGEN)):
            with open(path, "w", encoding="utf-8") as f:
                f.write(content)
            os.chmod(path, 0o755)
        with open(cls.seed, "w", encoding="utf-8") as f:
            f.write('{"example-system:system":{"hostname":"bench"}}')

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def run_harness(self, **overrides):
        netport, restport = free_port(), free_port()
        while restport == netport:
            restport = free_port()
        env = dict(os.environ)
        env.update({
            "LIGHTY_BIN": self.lighty,
            "LOADGEN_BIN": self.loadgen,
            "BENCH_SEED_JSON": self.seed,
            "BENCH_REPEAT": "2",
            "BENCH_LOAD_REPEAT": "2",
            "BENCH_WARMUP": "0.05",
            "BENCH_DURATION": "0.05",
            "BENCH_RSS_SETTLE": "0.02",
            "BENCH_READY_TIMEOUT": "1.5",
            "BENCH_NETCONF_ADDR": f"127.0.0.1:{netport}",
            "BENCH_RESTCONF_ADDR": f"127.0.0.1:{restport}",
        })
        env.update(overrides)
        return subprocess.run(
            [sys.executable, HARNESS],
            cwd=ROOT,
            env=env,
            capture_output=True,
            text=True,
            timeout=60,
        )

    def test_happy_path_outputs_six_medians(self):
        r = self.run_harness()
        self.assertEqual(r.returncode, 0, msg=f"stderr:\n{r.stderr}\nstdout:\n{r.stdout}")
        lines = r.stdout.strip().splitlines()
        self.assertEqual(len(lines), 6, msg=f"stdout:\n{r.stdout}")
        values = {}
        for name, line in zip(METRIC_NAMES, lines):
            m = re.fullmatch(r"METRIC ([a-z_]+)=([0-9]+(?:\.[0-9]+)?)", line)
            self.assertIsNotNone(m, msg=f"bad METRIC line: {line!r}")
            self.assertEqual(m.group(1), name, msg=f"order mismatch: {lines}")
            values[name] = float(m.group(2))
        self.assertGreater(values["startup_ms"], 0)
        self.assertGreater(values["rss_mb"], 0)
        self.assertGreaterEqual(values["binary_mb"], 0)
        self.assertAlmostEqual(values["netconf_rps"], 12345.5, delta=1.0)
        self.assertAlmostEqual(values["restconf_rps"], 12345.5, delta=1.0)
        self.assertGreater(values["yang_parse_ms"], 0)
        self.assertIn("loadgen netconf: rps=12345.5 ok=100 errors=0", r.stderr)
        self.assertEqual(r.stdout.strip().splitlines()[-1].split("=")[0], "METRIC yang_parse_ms")

    def test_yang_failure_produces_no_metrics(self):
        r = self.run_harness(DUMMY_YANG_EXIT="1")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("yang", r.stderr)

    def test_padded_ready_line_is_rejected(self):
        r = self.run_harness(DUMMY_READY_TEXT=" LIGHTY READY", BENCH_READY_TIMEOUT="0.4")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("LIGHTY READY", r.stderr)

    def test_loadgen_failure_produces_no_metrics(self):
        r = self.run_harness(DUMMY_LOADGEN_EXIT="1")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("loadgen", r.stderr)

    def test_extra_stdout_before_ready_is_rejected(self):
        r = self.run_harness(DUMMY_SERVE_NOISE="noise")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("unexpected stdout line", r.stderr)

    def test_bad_yang_ok_line_is_rejected(self):
        r = self.run_harness(DUMMY_YANG_OK="OK modules=1 module-set-id=dummy")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("module-set-id", r.stderr)

    def test_loadgen_error_line_is_rejected(self):
        r = self.run_harness(DUMMY_LOADGEN_LINE="rps=12345.5 ok=100 errors=1 seconds=0.1")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("errors=1", r.stderr)

    def test_loadgen_malformed_line_is_rejected(self):
        r = self.run_harness(DUMMY_LOADGEN_LINE="rps=12345.5 ok=100 errors=0")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
        self.assertIn("does not match", r.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)

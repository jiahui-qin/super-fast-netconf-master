#!/usr/bin/env python3
"""Measurement orchestration for lighty-go's benchmark contract.

Invoked by scripts/bench.sh after building bin/lighty and bin/lighty-bench.
Prints diagnostics to stderr and, on success, exactly six METRIC lines to
stdout (last lines of the run):

    METRIC startup_ms=...
    METRIC rss_mb=...
    METRIC binary_mb=...
    METRIC netconf_rps=...
    METRIC restconf_rps=...
    METRIC yang_parse_ms=...

No METRIC line is printed if any measurement fails.

Measurement definitions (also documented in docs/ARCH.md):

  binary_mb      on-disk size of bin/lighty (stat) in MiB (1 MiB = 1024*1024 B).
  yang_parse_ms  wall time of the complete `bin/lighty yang validate --models
                 <dir>` process (spawn + load + compile + exit), after one
                 warmup run, median of BENCH_REPEAT runs.
  startup_ms     wall time from just before spawning
                 `bin/lighty serve ...` to receiving the exact line
                 "LIGHTY READY" on stdout, median of BENCH_REPEAT cold starts
                 (fresh process each run).
  rss_mb         resident set size (VmRSS from /proc/<pid>/status) sampled
                 250 ms after "LIGHTY READY" on each startup run; median of
                 BENCH_REPEAT samples.
  netconf_rps    loadgen (bin/lighty-bench) with BENCH_NETCONF_WORKERS
                 persistent SSH sessions sending get-config (running, no
                 filter) synchronously; after BENCH_WARMUP seconds, requests
                 completed over BENCH_DURATION seconds; median of
                 BENCH_LOAD_REPEAT runs.
  restconf_rps   loadgen HTTP/1.1 keep-alive workers doing GET <path> with
                 Accept: application/yang-data+json; same warmup/duration;
                 median of BENCH_LOAD_REPEAT runs.

Before load runs the harness PUTs bench/data/seed.json (or BENCH_SEED_JSON) to
BENCH_SEED_PATH (default /restconf/data/example-system:system) using HTTP Basic
auth so both protocols serve a realistic payload (the committed seed has the
mandatory hostname and 32 interfaces; see bench/test_seed.py).

Strict output validation (fail without METRIC lines on any violation):
  - server stdout before READY must be empty; READY must match the exact line
    "LIGHTY READY" (any other line, including an empty line, fails at once);
  - `yang validate` stdout must be exactly one line matching
    "OK modules=<n> module-set-id=<64 lowercase hex>" (warm-up and every run);
  - loadgen stdout must be exactly one line matching
    "rps=<float> ok=<n> errors=<n> seconds=<s>" with ok>0, errors==0, rps>0,
    seconds>0 (checked even when the process exits 0).

Environment tunables are listed in bench/README.md. LIGHTY_BIN and LOADGEN_BIN
override the binary paths (used for harness self-tests).
"""

import base64
import json
import os
import queue
import re
import select
import signal
import statistics
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def env_str(name, default):
    v = os.environ.get(name)
    return v if v is not None and v != "" else default


def env_int(name, default):
    v = os.environ.get(name)
    return int(v) if v else default


def env_float(name, default):
    v = os.environ.get(name)
    return float(v) if v else default


LIGHTY_BIN = env_str("LIGHTY_BIN", os.path.join(ROOT, "bin", "lighty"))
LOADGEN_BIN = env_str("LOADGEN_BIN", os.path.join(ROOT, "bin", "lighty-bench"))
MODELS_DIR = env_str("BENCH_MODELS", "models")
REPEAT = env_int("BENCH_REPEAT", 5)
LOAD_REPEAT = env_int("BENCH_LOAD_REPEAT", 3)
WARMUP = env_float("BENCH_WARMUP", 2.0)
DURATION = env_float("BENCH_DURATION", 10.0)
NETCONF_WORKERS = env_int("BENCH_NETCONF_WORKERS", 16)
RESTCONF_WORKERS = env_int("BENCH_RESTCONF_WORKERS", 16)
NETCONF_ADDR = env_str("BENCH_NETCONF_ADDR", "127.0.0.1:18300")
RESTCONF_ADDR = env_str("BENCH_RESTCONF_ADDR", "127.0.0.1:18181")
USERNAME = env_str("BENCH_USERNAME", "admin")
PASSWORD = env_str("BENCH_PASSWORD", "admin")
SEED_JSON = env_str("BENCH_SEED_JSON", os.path.join(ROOT, "bench", "data", "seed.json"))
SEED_PATH = env_str("BENCH_SEED_PATH", "/restconf/data/example-system:system")
REST_PATH = env_str("BENCH_REST_PATH", "/restconf/data/example-system:system")
READY_TIMEOUT = env_float("BENCH_READY_TIMEOUT", 10.0)
RSS_SETTLE = env_float("BENCH_RSS_SETTLE", 0.25)
SHUTDOWN_TIMEOUT = 5.0


def log(msg):
    print(f"[bench] {msg}", file=sys.stderr, flush=True)


def die(msg, code=1):
    print(f"[bench] ERROR: {msg}", file=sys.stderr, flush=True)
    sys.exit(code)


def median(values):
    return float(statistics.median(values))


class ServerProc:
    """A running `lighty serve` process with stdout/stderr capture."""

    def __init__(self, proc, startup_ms):
        self.proc = proc
        self.startup_ms = startup_ms
        self.stderr_lines = []

    def stderr_tail(self, n=20):
        return "\n".join(self.stderr_lines[-n:])

    def stop(self):
        if self.proc.poll() is None:
            try:
                self.proc.send_signal(signal.SIGTERM)
                self.proc.wait(timeout=SHUTDOWN_TIMEOUT)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait(timeout=5)
        # Drain reader threads briefly.
        time.sleep(0.05)
        return self.proc.returncode


def start_server():
    """Start `lighty serve` and wait for the exact LIGHTY READY line.

    Returns (ServerProc, startup_ms). Raises RuntimeError with captured stderr
    on early exit or timeout.
    """
    cmd = [
        LIGHTY_BIN, "serve",
        "--models", MODELS_DIR,
        "--netconf-addr", NETCONF_ADDR,
        "--restconf-addr", RESTCONF_ADDR,
        "--username", USERNAME,
        "--password", PASSWORD,
    ]
    t0 = time.monotonic()
    proc = subprocess.Popen(
        cmd,
        cwd=ROOT,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        bufsize=0,
    )
    lines = queue.Queue()
    stderr_lines = []

    def read_stdout():
        try:
            for raw in iter(proc.stdout.readline, b""):
                lines.put(raw.decode("utf-8", "replace").rstrip("\r\n"))
        finally:
            lines.put(None)

    def read_stderr():
        try:
            for raw in iter(proc.stderr.readline, b""):
                stderr_lines.append(raw.decode("utf-8", "replace").rstrip("\r\n"))
        except Exception:
            pass

    threading.Thread(target=read_stdout, daemon=True).start()
    threading.Thread(target=read_stderr, daemon=True).start()

    deadline = t0 + READY_TIMEOUT
    startup_ms = None
    try:
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                break
            try:
                line = lines.get(timeout=min(remaining, 0.1))
            except queue.Empty:
                if proc.poll() is not None:
                    # Give the reader a moment to flush the EOF marker.
                    try:
                        line = lines.get(timeout=0.2)
                    except queue.Empty:
                        line = None
                    if line is None:
                        break
                continue
            if line is None:
                break
            # Contract: stdout before READY must be empty, and readiness is
            # exactly the line "LIGHTY READY" (no surrounding whitespace, no
            # other stdout content). Any other line (including an empty line)
            # is a contract violation and fails immediately.
            if line == "LIGHTY READY":
                startup_ms = (time.monotonic() - t0) * 1000.0
                break
            raise RuntimeError(f"unexpected stdout line before LIGHTY READY: {line!r}")
        if startup_ms is None:
            raise RuntimeError(
                f"server did not print LIGHTY READY within {READY_TIMEOUT:.1f}s "
                f"(exit={proc.poll()})"
            )
    except Exception as exc:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=5)
        time.sleep(0.05)
        tail = "\n".join(stderr_lines[-20:])
        if isinstance(exc, RuntimeError):
            raise RuntimeError(f"{exc}\nstderr:\n{tail}") from None
        raise

    sp = ServerProc(proc, startup_ms)
    sp.stderr_lines = stderr_lines
    return sp


def read_rss_mb(pid):
    try:
        with open(f"/proc/{pid}/status", "r", encoding="ascii") as f:
            for line in f:
                if line.startswith("VmRSS:"):
                    parts = line.split()
                    kb = int(parts[1])
                    return kb / 1024.0
    except OSError as e:
        raise RuntimeError(f"cannot read VmRSS for pid {pid}: {e}")
    raise RuntimeError(f"VmRSS not found for pid {pid}")


def measure_binary_mb():
    try:
        return os.path.getsize(LIGHTY_BIN) / (1024.0 * 1024.0)
    except OSError as e:
        raise RuntimeError(f"cannot stat {LIGHTY_BIN}: {e}")


# Contract line: OK modules=<n> module-set-id=<64 lowercase hex>.
OK_RE = re.compile(r"OK modules=([0-9]+) module-set-id=([0-9a-f]{64})")


def validate_yang_output(cmd, r, phase):
    if r.returncode != 0:
        raise RuntimeError(
            f"`{' '.join(cmd)}` failed during {phase} (exit {r.returncode}): "
            f"{r.stderr.strip() or r.stdout.strip()}"
        )
    lines = r.stdout.splitlines()
    if len(lines) != 1:
        raise RuntimeError(
            f"`{' '.join(cmd)}` {phase} stdout must be exactly one line "
            f"'OK modules=<n> module-set-id=<64 hex>', got {r.stdout!r}"
        )
    m = OK_RE.fullmatch(lines[0])
    if not m:
        raise RuntimeError(
            f"`{' '.join(cmd)}` {phase} stdout does not match "
            f"'OK modules=<n> module-set-id=<64 hex>': {lines[0]!r}"
        )
    if int(m.group(1)) <= 0:
        raise RuntimeError(f"`{' '.join(cmd)}` {phase} reported 0 modules")


def measure_yang_parse_ms():
    cmd = [LIGHTY_BIN, "yang", "validate", "--models", MODELS_DIR]
    # One warm-up invocation (not measured), validated like measured runs.
    warm = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True)
    validate_yang_output(cmd, warm, "warm-up")
    samples = []
    for _ in range(REPEAT):
        t0 = time.monotonic()
        r = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True)
        ms = (time.monotonic() - t0) * 1000.0
        validate_yang_output(cmd, r, "measurement")
        samples.append(ms)
    return median(samples)


def measure_startup_and_rss():
    startups, rss = [], []
    for i in range(REPEAT):
        sp = start_server()
        try:
            startups.append(sp.startup_ms)
            time.sleep(RSS_SETTLE)
            rss.append(read_rss_mb(sp.proc.pid))
        finally:
            rc = sp.stop()
        if rc != 0:
            raise RuntimeError(f"server exited with {rc} during startup run {i + 1}\n{sp.stderr_tail()}")
        log(f"startup[{i + 1}/{REPEAT}] {startups[-1]:.2f} ms, rss {rss[-1]:.2f} MiB")
    return median(startups), median(rss)


def put_seed():
    try:
        with open(SEED_JSON, "rb") as f:
            body = f.read()
    except OSError as e:
        raise RuntimeError(
            f"cannot read seed data {SEED_JSON}: {e} "
            "(benchmark requires bench/data/seed.json; see bench/README.md)"
        )
    # Validate it is JSON before sending.
    try:
        json.loads(body)
    except ValueError as e:
        raise RuntimeError(f"seed data {SEED_JSON} is not valid JSON: {e}")
    url = f"http://{RESTCONF_ADDR}{SEED_PATH}"
    req = urllib.request.Request(url, data=body, method="PUT")
    token = base64.b64encode(f"{USERNAME}:{PASSWORD}".encode()).decode()
    req.add_header("Authorization", "Basic " + token)
    req.add_header("Content-Type", "application/yang-data+json")
    req.add_header("Accept", "application/yang-data+json")
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            status = resp.status
            resp.read()
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", "replace")[:500]
        raise RuntimeError(f"seed PUT {url} failed with HTTP {e.code}: {detail}")
    except OSError as e:
        raise RuntimeError(f"seed PUT {url} failed: {e}")
    if status not in (200, 201, 204):
        raise RuntimeError(f"seed PUT {url} returned unexpected HTTP {status}")
    log(f"seeded {SEED_PATH} ({len(body)} bytes) -> HTTP {status}")


# Contract line: rps=<float> ok=<n> errors=<n> seconds=<s>
LOADGEN_RE = re.compile(
    r"rps=([0-9]+(?:\.[0-9]+)?) ok=([0-9]+) errors=([0-9]+) seconds=([0-9]+(?:\.[0-9]+)?)"
)


def run_loadgen(protocol):
    if protocol == "netconf":
        workers = NETCONF_WORKERS
        target = NETCONF_ADDR
    else:
        workers = RESTCONF_WORKERS
        target = RESTCONF_ADDR
    cmd = [
        LOADGEN_BIN,
        "--protocol", protocol,
        "--target", target,
        "--path", REST_PATH,
        "--workers", str(workers),
        "--warmup", f"{WARMUP:g}s",
        "--duration", f"{DURATION:g}s",
        "--username", USERNAME,
        "--password", PASSWORD,
    ]
    timeout = WARMUP + DURATION + 30.0
    try:
        r = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"loadgen {protocol} timed out after {timeout:.0f}s")
    if r.returncode != 0:
        raise RuntimeError(
            f"loadgen {protocol} failed (exit {r.returncode})\n"
            f"stdout: {r.stdout.strip()}\nstderr: {r.stderr.strip()}"
        )
    lines = r.stdout.splitlines()
    if len(lines) != 1:
        raise RuntimeError(
            f"loadgen {protocol} stdout must be exactly one line "
            f"'rps=<float> ok=<n> errors=<n> seconds=<s>', got {r.stdout!r}"
        )
    result_line = lines[0]
    m = LOADGEN_RE.fullmatch(result_line)
    if not m:
        raise RuntimeError(
            f"loadgen {protocol} stdout does not match "
            f"'rps=<float> ok=<n> errors=<n> seconds=<s>': {result_line!r}"
        )
    rps = float(m.group(1))
    ok = int(m.group(2))
    errors = int(m.group(3))
    seconds = float(m.group(4))
    if errors != 0:
        raise RuntimeError(f"loadgen {protocol} reported errors={errors}: {result_line}")
    if ok <= 0 or rps <= 0 or seconds <= 0:
        raise RuntimeError(f"loadgen {protocol} reported invalid counters: {result_line}")
    # Keep ok/errors/seconds visible in diagnostics for per-run auditability.
    log(f"loadgen {protocol}: {result_line}")
    return rps


def measure_load():
    sp = start_server()
    try:
        put_seed()
        netconf_rps, restconf_rps = [], []
        for i in range(LOAD_REPEAT):
            v = run_loadgen("netconf")
            netconf_rps.append(v)
            log(f"netconf_rps[{i + 1}/{LOAD_REPEAT}] {v:.0f}")
        for i in range(LOAD_REPEAT):
            v = run_loadgen("restconf")
            restconf_rps.append(v)
            log(f"restconf_rps[{i + 1}/{LOAD_REPEAT}] {v:.0f}")
    finally:
        rc = sp.stop()
    if rc != 0:
        raise RuntimeError(f"server exited with {rc} during load runs\n{sp.stderr_tail()}")
    return median(netconf_rps), median(restconf_rps)


def main():
    for path, what in ((LIGHTY_BIN, "lighty binary"), (LOADGEN_BIN, "loadgen binary")):
        if not os.path.isfile(path):
            die(f"{what} not found at {path}; run `make build` first")
    try:
        binary_mb = measure_binary_mb()
        log(f"binary_mb={binary_mb:.2f}")

        yang_ms = measure_yang_parse_ms()
        log(f"yang_parse_ms={yang_ms:.2f} (median of {REPEAT})")

        startup_ms, rss_mb = measure_startup_and_rss()
        log(f"startup_ms={startup_ms:.2f} (median of {REPEAT}), rss_mb={rss_mb:.2f} (median of {REPEAT})")

        netconf_rps, restconf_rps = measure_load()
        log(f"netconf_rps={netconf_rps:.0f} (median of {LOAD_REPEAT}), restconf_rps={restconf_rps:.0f} (median of {LOAD_REPEAT})")
    except RuntimeError as e:
        die(str(e))

    # Contract: these are the final stdout lines of scripts/bench.sh.
    print(f"METRIC startup_ms={startup_ms:.2f}")
    print(f"METRIC rss_mb={rss_mb:.2f}")
    print(f"METRIC binary_mb={binary_mb:.2f}")
    print(f"METRIC netconf_rps={netconf_rps:.0f}")
    print(f"METRIC restconf_rps={restconf_rps:.0f}")
    print(f"METRIC yang_parse_ms={yang_ms:.2f}")


if __name__ == "__main__":
    main()

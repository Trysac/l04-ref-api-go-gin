"""Booking bench with lock sampling (docs/docker-phase.md, ADR 0008/0010).

For each target rate: reset the test-mode stack to the seed, sample pg_stat_activity every 100 ms
inside the PostgreSQL container, run bench/k6-book.js from the compose network for DURATION, and
report achieved rate, p50/p99, failed requests and the lock waits seen during the k6 scenario.

Usage (stack up in test mode: compose.yaml + compose.test.yaml):
    python bench/book_bench.py --rates 200 400 800 --label after [--org <uuid>]
Needs Docker; k6 runs with a 512 MiB limit. Standard library only. Prints one JSON line per rate.
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
import urllib.request
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
K6 = "grafana/k6:1.8.3@sha256:2cd9cd09e4119340a122aaf06f30cf3009c19db23b87954909fba0d3eda58e08"
NORTHWIND = "a35371ea-7ea7-5fdc-8683-300fcba5912f"  # seed organization with an active webhook
SAMPLE = (
    "SELECT extract(epoch FROM clock_timestamp())::numeric(16,3), "
    "count(*) FILTER (WHERE wait_event_type = 'Lock'), "
    "coalesce(string_agg(substring(query FROM '-- name: ([A-Za-z]+)'), ',') "
    "FILTER (WHERE wait_event_type = 'Lock'), '') "
    "FROM pg_stat_activity WHERE datname = 'aforo'"
)


def docker() -> str:
    return shutil.which("docker") or "docker"


def container(project: str, service: str) -> str:
    out = subprocess.run([docker(), "ps", "-q", "--filter", f"label=com.docker.compose.project={project}",
                          "--filter", f"label=com.docker.compose.service={service}"],
                         capture_output=True, text=True, check=True).stdout.split()
    if not out:
        raise SystemExit(f"{service} of {project} is not running")
    return out[0]


def run_rate(args: argparse.Namespace, rate: int, pg: str, out_dir: Path) -> dict:
    req = urllib.request.Request(f"{args.edge}/__test__/reset", method="POST")
    with urllib.request.urlopen(req, timeout=60) as resp:  # noqa: S310 (loopback test stack)
        assert resp.status in (200, 204), resp.status
    time.sleep(1)
    samples = out_dir / f"samples-{rate}.txt"
    count = int((args.seconds + 180) / 0.1)
    with samples.open("w", encoding="utf-8") as fh:
        sampler = subprocess.Popen(  # one psql session, \watch every 100 ms
            [docker(), "exec", "-i", pg, "psql", "-U", "aforo", "-d", "aforo", "-At", "-F", "|"],
            stdin=subprocess.PIPE, stdout=fh, stderr=subprocess.DEVNULL, text=True)
        sampler.stdin.write(f"{SAMPLE} \\watch i=0.1 c={count}\n")
        sampler.stdin.flush()
        summary = f"k6-{rate}.json"
        k6 = subprocess.run(
            [docker(), "run", "--rm", "-i", "--memory", "512m", "--network", f"{args.project}_aforo",
             "-v", f"{out_dir}:/out", "-e", f"RATE={rate}", "-e", f"ORG={args.org}",
             "-e", f"DURATION={args.seconds}s", "-e", f"BASE={args.base}", K6, "run", "--quiet", f"--summary-export=/out/{summary}", "-"],
            stdin=(ROOT / "bench" / "k6-book.js").open("rb"), capture_output=True, check=False)
        ended = time.time()
        sampler.terminate()
        sampler.wait(timeout=10)
    if k6.returncode not in (0, 99):
        sys.stderr.write(k6.stderr.decode(errors="replace")[-2000:])
        raise SystemExit(f"k6 failed at {rate}/s")
    data = json.loads((out_dir / summary).read_text(encoding="utf-8"))
    dur = data["metrics"]["http_req_duration{expected_response:true}"] if \
        "http_req_duration{expected_response:true}" in data["metrics"] else data["metrics"]["http_req_duration"]
    reqs = data["metrics"]["iterations"]
    failed = data["metrics"].get("http_req_failed", {}).get("passes", 0)
    # samples inside the scenario window only (k6 ends right after it; setup comes before)
    window_end, window_start = ended - 1, ended - 1 - args.seconds
    waiting, names = [], Counter()
    for line in samples.read_text(encoding="utf-8").splitlines():
        parts = line.split("|")
        if len(parts) != 3:
            continue
        try:
            at, n = float(parts[0]), int(parts[1])
        except ValueError:
            continue
        if window_start <= at <= window_end:
            waiting.append(n)
            names.update(x for x in parts[2].split(",") if x)
    return {
        "label": args.label, "target": rate, "achieved": round(reqs["count"] / args.seconds, 1),
        "p50_ms": round(dur["med"], 1), "p99_ms": round(dur["p(99)"], 1), "max_ms": round(dur["max"], 1),
        "requests": reqs["count"], "failed": failed,
        "lock_wait_avg": round(statistics.mean(waiting), 2) if waiting else None,
        "lock_wait_max": max(waiting) if waiting else None, "samples": len(waiting),
        "waiting_on": dict(names.most_common(4)),
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--rates", type=int, nargs="+", default=[200, 400, 800])
    parser.add_argument("--label", default="run")
    parser.add_argument("--org", default=NORTHWIND)
    parser.add_argument("--seconds", type=int, default=20)
    parser.add_argument("--project", default=ROOT.name)
    parser.add_argument("--edge", default="http://127.0.0.1:20480")
    parser.add_argument("--base", default="http://edge:8080", help="the edge as k6 sees it")
    args = parser.parse_args()
    pg = container(args.project, "postgres")
    out_dir = Path(tempfile.mkdtemp(prefix="l04-book-"))
    os.environ.setdefault("MSYS_NO_PATHCONV", "1")
    for rate in args.rates:
        print(json.dumps(run_rate(args, rate, pg, out_dir)), flush=True)
    shutil.rmtree(out_dir, ignore_errors=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())

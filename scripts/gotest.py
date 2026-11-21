"""Go tests with coverage gate (sheet §7: lines >= 85 %) and a JUnit report for devlog/ci.jsonl.

Runs `go test ./internal/... -coverpkg=./internal/...` (coverage counted across packages, so the
sqlc layer is measured through the API tests), writes reports/go/junit.xml and fails below the
threshold. Usage: python scripts/gotest.py [--min 85]
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
import xml.etree.ElementTree as ET  # writes our own report only
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from tools import env, find  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--min", type=float, default=85.0)
    args = parser.parse_args()
    go = find("go")
    if go is None:
        print("go not found (install it per user, see README)", file=sys.stderr)
        return 2
    # internal/store/pg (PostgreSQL adapter) only runs with Docker: excluded from the gate.
    listed = subprocess.run([go, "list", "./internal/..."], cwd=ROOT, env=env(), capture_output=True,
                            text=True, check=True).stdout.split()
    measured = ",".join(p for p in listed if not p.endswith("/internal/store/pg"))
    cmd = [go, "test", "./internal/...", "-count=1", f"-coverpkg={measured}",
           "-coverprofile=coverage.out", "-json"]
    proc = subprocess.run(cmd, cwd=ROOT, env=env(), capture_output=True, text=True, check=False)
    results: dict[tuple[str, str], str] = {}
    output: list[str] = []
    for line in proc.stdout.splitlines():
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        if ev.get("Action") == "output":
            output.append(ev.get("Output", ""))
        if ev.get("Test") and ev.get("Action") in ("pass", "fail", "skip"):
            results[(ev["Package"], ev["Test"])] = ev["Action"]
    suite = ET.Element("testsuite", name="go", tests=str(len(results)),
                       failures=str(sum(v == "fail" for v in results.values())),
                       skipped=str(sum(v == "skip" for v in results.values())))
    for (pkg, test), status in sorted(results.items()):
        case = ET.SubElement(suite, "testcase", classname=pkg, name=test)
        if status == "fail":
            ET.SubElement(case, "failure", message="failed")
        elif status == "skip":
            ET.SubElement(case, "skipped")
    report = ROOT / "reports" / "go" / "junit.xml"
    report.parent.mkdir(parents=True, exist_ok=True)
    ET.ElementTree(suite).write(report, encoding="utf-8", xml_declaration=True)
    failed = [k for k, v in results.items() if v == "fail"]
    if proc.returncode != 0 or failed:
        sys.stdout.write("".join(output[-200:]))
        sys.stderr.write(proc.stderr[-4000:])
        print(f"go test: FAILED ({len(failed)} failing tests)", file=sys.stderr)
        return 1
    cover = subprocess.run([go, "tool", "cover", "-func=coverage.out"], cwd=ROOT, env=env(),
                           capture_output=True, text=True, check=False).stdout
    match = re.search(r"total:\s+\(statements\)\s+([\d.]+)%", cover)
    pct = float(match.group(1)) if match else 0.0
    (ROOT / "reports" / "go" / "coverage.json").write_text(json.dumps({"lines_pct": pct}), encoding="utf-8")
    print(f"go test: {len(results)} tests passed, coverage {pct:.1f} % (min {args.min:.0f} %)")
    if pct < args.min:
        print(f"coverage {pct:.1f} % is below {args.min:.0f} %", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

"""Short real fuzzing runs in ci (sheet §7): each Fuzz target for N seconds (default 5).

`go test` alone only replays the seed corpus; this step mutates inputs for a while.
Usage: python scripts/fuzz.py [--seconds 5]
"""

from __future__ import annotations

import argparse
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from tools import env, find  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
TARGETS = [
    ("./internal/security/", "FuzzSignerVerify"),
    ("./internal/security/", "FuzzVerifyToken"),
    ("./internal/domain/", "FuzzParseWire"),
]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--seconds", type=int, default=5)
    args = parser.parse_args()
    go = find("go")
    if go is None:
        print("go not found", file=sys.stderr)
        return 2
    for pkg, target in TARGETS:
        cmd = [go, "test", pkg, "-run", "^$", "-fuzz", f"^{target}$", "-fuzztime", f"{args.seconds}s"]
        out = subprocess.run(cmd, cwd=ROOT, env=env(), capture_output=True, text=True, check=False)
        if out.returncode != 0:
            print(out.stdout[-3000:] + out.stderr[-2000:], file=sys.stderr)
            print(f"fuzz: {target} FAILED", file=sys.stderr)
            return 1
        print(f"fuzz: {target} ok ({args.seconds}s)")
    return 0


if __name__ == "__main__":
    sys.exit(main())

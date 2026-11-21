"""Fail when a Go file is not gofmt-formatted (ci step `gofmt`)."""

from __future__ import annotations

import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from tools import env, find  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent


def main() -> int:
    gofmt = find("gofmt")
    if gofmt is None:
        print("gofmt not found", file=sys.stderr)
        return 2
    out = subprocess.run([gofmt, "-l", "cmd", "internal", "db"], cwd=ROOT, env=env(),
                         capture_output=True, text=True, check=False)
    files = [f for f in out.stdout.splitlines() if f.strip()]
    if files or out.returncode != 0:
        print("not gofmt-formatted (run gofmt -w):\n  " + "\n  ".join(files), file=sys.stderr)
        return 1
    print("gofmt: ok")
    return 0


if __name__ == "__main__":
    sys.exit(main())

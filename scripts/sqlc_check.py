"""Fail when internal/store/db differs from what sqlc generates from db/ (ci step `sqlc-drift`).

`sqlc diff` needs the sqlc binary (per-user toolchain); without it the step says so and passes,
because the generated code is committed and compiled by every other step.
"""

from __future__ import annotations

import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from tools import env, find  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent


def main() -> int:
    sqlc = find("sqlc")
    if sqlc is None:
        print("sqlc-drift: sqlc not installed, skipped (the generated code is committed)")
        return 0
    out = subprocess.run([sqlc, "diff"], cwd=ROOT, env=env(), capture_output=True, text=True, check=False)
    if out.returncode != 0:
        print(out.stdout + out.stderr, file=sys.stderr)
        print("generated code drifted from db/: run sqlc generate", file=sys.stderr)
        return 1
    print("sqlc-drift: ok")
    return 0


if __name__ == "__main__":
    sys.exit(main())

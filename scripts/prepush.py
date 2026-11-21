"""pre-push gate (protocol §3.4): run the ci target unless it already validated this code.

`make ci` appends its result to devlog/ci.jsonl, so committing that line creates a new commit
that would need another run (an endless loop). The gate is skipped only when the last
`ci` line is a success for an ancestor commit and every change since then is under devlog/.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def _git(*args: str) -> str:
    git = shutil.which("git") or "git"
    out = subprocess.run([git, *args], cwd=ROOT, capture_output=True, text=True, check=False)
    return out.stdout.strip() if out.returncode == 0 else ""


def already_validated() -> bool:
    lines = [
        json.loads(line)
        for line in (ROOT / "devlog" / "ci.jsonl").read_text(encoding="utf-8").splitlines()
        if line.strip()
    ]
    runs = [r for r in lines if r.get("target") == "ci"]
    if not runs or runs[-1].get("conclusion") != "success":
        return False
    sha = runs[-1]["sha"]
    if _git("status", "--porcelain"):
        return False
    git = shutil.which("git") or "git"
    ancestor = (
        subprocess.run(
            [git, "merge-base", "--is-ancestor", sha, "HEAD"],
            cwd=ROOT,
            capture_output=True,
            check=False,
        ).returncode
        == 0
    )
    if not ancestor:
        return False
    changed = [p for p in _git("diff", "--name-only", sha, "HEAD").splitlines() if p]
    return all(p.startswith("devlog/") for p in changed)


def main() -> int:
    if already_validated():
        print("pre-push: last make ci is green and only devlog/ changed since; skipping rerun")
        return 0
    return subprocess.run([sys.executable, str(ROOT / "scripts" / "run_ci.py"), "ci"], cwd=ROOT,
                          check=False).returncode


if __name__ == "__main__":
    sys.exit(main())

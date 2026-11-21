"""`make doctor`: explains what is missing for local development. Never fails silently."""

from __future__ import annotations

import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from tools import env, find  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent


def version(cmd: list[str]) -> str:
    try:
        out = subprocess.run(cmd, env=env(), capture_output=True, text=True, timeout=20, check=False)
        return (out.stdout or out.stderr).strip().splitlines()[0]
    except (OSError, IndexError, subprocess.TimeoutExpired):
        return ""


def main() -> int:
    checks = []

    def report(ok: bool, name: str, good: str, fix: str) -> None:
        checks.append(("ok" if ok else "!!", name, good if ok else fix))

    for tool, args, fix in [
        ("go", ["version"], "install Go 1.27 per user (go.dev/dl zip into ~/.toolchains) and put it on PATH"),
        ("golangci-lint", ["--version"], "go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest"),
        ("govulncheck", ["-version"], "go install golang.org/x/vuln/cmd/govulncheck@latest"),
        ("gitleaks", ["version"], "winget install Gitleaks.Gitleaks (the ci 'secrets' step needs it)"),
        ("sqlc", ["version"], "optional: sqlc release binary in ~/.toolchains (sqlc-drift is skipped without it)"),
        ("uv", ["--version"], "uv release binary in ~/.toolchains (the conformance suite needs it)"),
    ]:
        exe = find(tool)
        report(bool(exe), tool, version([exe, *args]) if exe else "", fix)
    spec = ROOT / ".aforo-spec" / "pyproject.toml"
    report(spec.exists(), "pinned spec (.aforo-spec)", "present", "make spec (clones ../r1-aforo-spec at v1.0.0)")
    hooks = version(["git", "config", "core.hooksPath"])
    report(hooks == ".githooks", "pre-push hook", "installed", "git config core.hooksPath .githooks")
    for status, name, detail in checks:
        print(f"{status}  {name:28} {detail}")
    missing = sum(1 for s, n, _ in checks if s == "!!" and n != "sqlc")
    print(f"\n{missing} item(s) to fix." if missing else "\nLocal development ready.")
    return 0


if __name__ == "__main__":
    sys.exit(main())

"""Write random secrets for the compose stack into deploy/secrets/ (git-ignored); prints no value.

jwt.pem comes from `go run ./cmd/aforo keygen`; webhook.key, postgres.password and redis.password
are 48 random URL-safe characters. Existing files are kept unless --force.
"""

from __future__ import annotations

import argparse
import secrets
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "deploy" / "secrets"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--force", action="store_true")
    args = parser.parse_args()
    OUT.mkdir(parents=True, exist_ok=True)
    for name in ("webhook.key", "postgres.password", "redis.password"):
        path = OUT / name
        if args.force or not path.exists():
            path.write_bytes(secrets.token_urlsafe(36).encode())
    jwt = OUT / "jwt.pem"
    if args.force or not jwt.exists():
        pem = subprocess.run(["go", "run", "./cmd/aforo", "keygen"], cwd=ROOT, check=True,
                             capture_output=True).stdout
        jwt.write_bytes(pem)
    print(f"secrets in {OUT.relative_to(ROOT)} (values not shown)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

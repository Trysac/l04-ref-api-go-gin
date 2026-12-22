"""Go tests on PostgreSQL (ADR 0007): the `docker`-tagged adapter tests and the whole suite with
AFORO_TEST_DB_URL, against a throwaway PostgreSQL 18 container (the compose stack's image,
deploy/postgres: official 18.7 Alpine pinned by digest; 512 MiB, own label).

Usage: python scripts/gotest_pg.py   (needs Docker; `make test-pg`)

The container listens on a free loopback port, gets a random password that is never printed, and
is removed at the end, green or red. Testcontainers' reaper is disabled (it would run without a
memory limit); the tagged tests terminate their own container in t.Cleanup.
"""

from __future__ import annotations

import os
import secrets
import shutil
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
from tools import env as tool_env  # noqa: E402

IMAGE = "aforo-l04-postgres:local"  # built from deploy/postgres when missing (ADR 0010)


def docker(*args: str, check: bool = True) -> str:
    exe = shutil.which("docker") or "docker"
    out = subprocess.run([exe, *args], capture_output=True, text=True, check=False)
    if check and out.returncode != 0:
        raise SystemExit(f"docker {args[0]} failed: {out.stderr.strip()[:300]}")
    return out.stdout.strip()


def main() -> int:
    if not shutil.which("docker"):
        print("test-pg: docker not found")
        return 2
    if subprocess.run([shutil.which("docker") or "docker", "image", "inspect", IMAGE],
                      capture_output=True, check=False).returncode != 0:
        print(f"test-pg: building {IMAGE} from deploy/postgres")
        docker("build", "-q", "-t", IMAGE, str(ROOT / "deploy" / "postgres"))
    password = secrets.token_urlsafe(18)
    name = f"l04-pgci-{os.getpid()}"
    env = tool_env()
    started = time.monotonic()
    exe = shutil.which("docker") or "docker"
    run = subprocess.run([exe, "run", "-d", "--name", name, "--label", "l04-pgci=1", "--memory", "512m",
                          "-e", "POSTGRES_USER=aforo", "-e", "POSTGRES_DB=aforo", "-e", "POSTGRES_PASSWORD",
                          "-p", "127.0.0.1::5432", IMAGE],
                         env={**os.environ, "POSTGRES_PASSWORD": password}, capture_output=True, text=True,
                         check=False)
    if run.returncode != 0:
        print(f"test-pg: cannot start PostgreSQL: {run.stderr.strip()[:300]}")
        return 1
    try:
        for _ in range(120):
            ready = subprocess.run([exe, "exec", name, "pg_isready", "-U", "aforo", "-d", "aforo", "-h", "127.0.0.1"],
                                   capture_output=True, check=False)
            if ready.returncode == 0:
                break
            time.sleep(0.5)
        else:
            print("test-pg: PostgreSQL did not become ready")
            return 1
        port = docker("port", name, "5432/tcp").splitlines()[0].rsplit(":", 1)[1]
        env["AFORO_TEST_DB_URL"] = f"postgres://aforo:{password}@127.0.0.1:{port}/aforo?sslmode=disable"
        env["TESTCONTAINERS_RYUK_DISABLED"] = "true"
        env["AFORO_TEST_PG_IMAGE"] = IMAGE
        steps = [
            ("docker-tagged adapter tests", ["go", "test", "-count=1", "-tags", "docker", "./internal/store/pg/"]),
            ("suite on PostgreSQL", ["go", "test", "-count=1", "-p", "1", "./..."]),
        ]
        for label, cmd in steps:
            t0 = time.monotonic()
            rc = subprocess.run(cmd, cwd=ROOT, env=env, check=False).returncode
            print(f"--- test-pg {label}: {'ok' if rc == 0 else 'FAILED'} in {time.monotonic() - t0:.0f}s")
            if rc != 0:
                return rc
        print(f"test-pg: green in {time.monotonic() - started:.0f}s")
        return 0
    finally:
        docker("rm", "-f", "-v", name, check=False)


if __name__ == "__main__":
    sys.exit(main())

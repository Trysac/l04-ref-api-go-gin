# Aforo API Go Gin — state

Last update: 2026-11-21 (conformance green: fast 246/246, full 344/344; reviews next)
Phase: F5 — Conformance green; reviews and release 1.0.0

## Waiting on Miguel
- Review ADRs tagged revisable-por-miguel (since 2026-11-21; ref odd/tasks/l04-aforo-api.md T10)
- Decide when to make the repository public (since 2026-11-21; ref odd/tasks/l04-aforo-api.md T11)
- Authorize Docker for PostgreSQL 18, Redis 8, two replicas, image, ZAP, -race and the bench (since 2026-11-21; ref odd/tasks/docker-phase.md D1-D7)

## Blocked
none

## Next step
- Independent reviews, fixes, README and release v1.0.0.

## Blocks
| Block | Content | Status | Verify |
|---|---|---|---|
| B1 | Full Aforo contract 1.0.0 in Go / Gin, green on the conformance suite | in-progress | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| DP | Docker phase (PostgreSQL, Redis, replicas, image, ZAP, -race, bench) | needs-miguel | `odd/tasks/docker-phase.md` |

# Aforo API Go Gin — state

Last update: 2026-11-21 (v1.0.0 released; full conformance 344/344 on 1ec2487; repo private)
Phase: F6 — Released 1.0.0; publication and Docker phase wait on Miguel

## Waiting on Miguel
- Review ADRs 0002-0006 tagged revisable-por-miguel (since 2026-11-21; ref odd/tasks/l04-aforo-api.md T10)
- Decide when to make the repository public (since 2026-11-21; ref odd/tasks/l04-aforo-api.md T11)
- Authorize Docker for PostgreSQL 18, Redis 8, two replicas, image, ZAP, -race and the bench (since 2026-11-21; ref odd/tasks/docker-phase.md D1-D7)

## Blocked
none

## Next step
- Next on the R1 line: L02 (C# / ASP.NET Core). Docker phase D1-D7 when authorized.

## Blocks
| Block | Content | Status | Verify |
|---|---|---|---|
| B1 | Full Aforo contract 1.0.0 in Go / Gin, green on the conformance suite | done (344/344, v1.0.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| DP | Docker phase (PostgreSQL, Redis, replicas, image, ZAP, -race, bench) | needs-miguel | `odd/tasks/docker-phase.md` |

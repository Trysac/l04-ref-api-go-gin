# Aforo API Go Gin — state

Last update: 2026-12-21 (wave 2: API on PostgreSQL through one store port, ADR 0007; full conformance 379/379 through Caddy against two replicas on PostgreSQL; docs/docker-phase.md; repo is PUBLIC)
Phase: F6 — Released 1.1.1 (contract 2.0.0); closed in code, remaining items under Falta (Miguel)

## Estado: CERRADO EN CÓDIGO (2026-12-16)

Código completo y verificado en local (make ci verde: 360 pruebas, conformidad rápida 273/273, govulncheck, osv-scanner y gitleaks limpios). Lo que sigue solo lo puede hacer Miguel.

## Falta (Miguel)

- [ ] CI en Linux — ejecutar `make setup && make ci` en una máquina Linux — no hay WSL Ubuntu en el PC principal y no se usa Actions
- [ ] Revisión independiente pendiente — la lanza la sesión padre; este repo no incluye `docs/review/independent-review-*.md` — la revisión debe venir de un revisor distinto
- [ ] Preparación de publicación: licencia (MIT o Apache-2.0), reescribir historial o publicar sin historial — ver odd/tasks/public-prep.md P4-P6 — la visibilidad y la licencia son decisión de Miguel (el repo ya es PUBLIC; no se cambió)
- [ ] Revisar los ADR 0002-0006 marcados revisable-por-miguel — comprobar que cada línea de estado dice accepted o el cambio pedido — son decisiones de Miguel (T10)

## Blocked
none

## Next step
- Bigger improvements, proposed (not started):
  - Finer locks on PostgreSQL: today every mutation locks its organization row (ADR 0007), so one busy tenant serializes its own writes. Lock the event row for booking mutations and the organization only for membership changes, with a deadlock-order rule and a contention bench (k6 POST /bookings with many members of one org) before and after.
  - Trace SQL and Redis calls (otelpgx, redisotel): Jaeger shows HTTP spans only, so a slow query is invisible.
  - Run `-tags docker` tests (Testcontainers) in `make ci` when Docker is available, and the Go suite on PostgreSQL (`AFORO_TEST_DB_URL`) as a CI target, so the PostgreSQL path cannot regress silently; today only `vet-docker` compiles it.
  - Keyset pagination instead of offset over the organization's rows (ADR 0006) once per-organization data grows.
  - Caddy ended the bench at 55 of its 64 MiB: raise its limit (or measure its peak) before longer runs.
  - Lock-contention sampling (pg_stat_activity / pg_locks under the booking race) — the D6 item left open.

## Blocks
| Block | Content | Status | Verify |
|---|---|---|---|
| B1 | Full Aforo contract 1.0.0 in Go / Gin, green on the conformance suite | done (344/344, v1.0.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B2 | Contract 1.1.0 (#7 no-op PATCH, #15 UTC iCal; #16-#18 pinned) | done (350/350, v1.0.1) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B3 | Contract 2.0.0 (RN-15 uniform invitations, `invite` limit, issue #3) | done (379/379, v1.1.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| DP | Docker phase (PostgreSQL, Redis, replicas, image, ZAP, -race, bench) | done (wave 2 2026-12-21: two replicas on PostgreSQL, 379/379; lock-contention sampling open) | `odd/tasks/docker-phase.md` |

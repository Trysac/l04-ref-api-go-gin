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
- Done in the wave 2 follow-up (2026-12-21): booking contention sampled and bookings lock their event (ADR 0008, ~4× booking throughput of one organization); `make test-pg` (Go suite + docker-tagged tests on PostgreSQL, 90 s; not in `make ci`, ADR 0008); failover measured (0 failed with stop or kill after E024/E025); Caddy limit set from its measured peak (E026).
- Proposed (not started, not cheap):
  - Trace SQL and Redis calls (otelpgx, redisotel): Jaeger shows HTTP spans only, so a slow query is invisible. Also: without `--profile full` the replicas log a failed trace export every 5 s (OTEL endpoint set, Jaeger absent).
  - Keyset pagination instead of offset over the organization's rows (ADR 0006) once per-organization data grows.
  - Webhook worker: `LeaseDelivery` was the most frequent lock wait under the booking bench at 200-400/s (both replicas' workers); a `SKIP LOCKED` lease would remove it.

## Blocks
| Block | Content | Status | Verify |
|---|---|---|---|
| B1 | Full Aforo contract 1.0.0 in Go / Gin, green on the conformance suite | done (344/344, v1.0.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B2 | Contract 1.1.0 (#7 no-op PATCH, #15 UTC iCal; #16-#18 pinned) | done (350/350, v1.0.1) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B3 | Contract 2.0.0 (RN-15 uniform invitations, `invite` limit, issue #3) | done (379/379, v1.1.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| DP | Docker phase (PostgreSQL, Redis, replicas, image, ZAP, -race, bench) | done (wave 2 2026-12-21: two replicas on PostgreSQL, 379/379; contention sampled, ADR 0008; failover measured) | `odd/tasks/docker-phase.md` |

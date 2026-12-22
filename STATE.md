# Aforo API Go Gin — state

Last update: 2026-12-22 (wave 3: vulnerability sweep to 0 Critical / 0 High except Jaeger's own binary, HAProxy edge, SQL and Redis spans, SKIP LOCKED lease, keyset pages; full conformance 379/379 through HAProxy against two replicas; repo is PUBLIC)
Phase: F6 — Released 1.1.1 (contract 2.0.0); closed in code, remaining items under Falta (Miguel)

## Estado: CERRADO EN CÓDIGO (2026-12-16)

Código completo y verificado en local (make ci verde: 360 pruebas, conformidad rápida 273/273, govulncheck, osv-scanner y gitleaks limpios). Lo que sigue solo lo puede hacer Miguel.

## Falta (Miguel)

- [x] CI en Linux — `make setup && make ci` en verde el 2026-12-22 sobre 713715c (clon limpio, Ubuntu 24.04 en WSL2, Go 1.27.5): 382 pruebas, 0 fallos, 5 omitidas (las de dos réplicas, que necesitan PostgreSQL: `AFORO_TEST_DB_URL`; las cubre `make test-pg`, no ejecutado en esta pasada); conformidad rápida 273/273
- [ ] Revisión independiente pendiente — la lanza la sesión padre; este repo no incluye `docs/review/independent-review-*.md` — la revisión debe venir de un revisor distinto
- [ ] Preparación de publicación: licencia (MIT o Apache-2.0), reescribir historial o publicar sin historial — ver odd/tasks/public-prep.md P4-P6 — la visibilidad y la licencia son decisión de Miguel (el repo ya es PUBLIC; no se cambió)
- [ ] Revisar los ADR 0002-0006 marcados revisable-por-miguel — comprobar que cada línea de estado dice accepted o el cambio pedido — son decisiones de Miguel (T10)

## Blocked
none

## Next step
- Done in wave 3 (2026-12-22; every decision "Accepted (decision delegated by Miguel, 2026-12-22)"; details in odd/tasks/docker-phase.md W3-*, docs/docker-phase.md "Wave 3", docs/security-notes.md):
  - Vulnerabilities: Trivy 0.77.0 at all severities went from 14 Critical / 444 High over the compose images to 0 / 0, except the Jaeger 2.23.0 binary (0 / 9, profile `full` only, needs a Jaeger release; IDs in docs/security-notes.md). HAProxy 3.2 LTS edge, Alpine-based derived images, distroless Debian 13 (ADR 0010). govulncheck, osv-scanner and `trivy fs` clean.
  - SQL and Redis spans (ADR 0009); no exporter without an endpoint (0 export errors in the default profile, was one every 5 s per replica).
  - Webhook lease with `FOR UPDATE SKIP LOCKED`: the `LeaseDelivery` lock waits seen under the booking bench (9 / 62 / 36 samples at 200 / 400 / 800 per s) are gone (0 / 0 / 0).
  - Keyset pages for an event's bookings, deliveries and the audit (ADR 0011); other listings stay on offset pages, bounded or filtered in Go.
  - Found and fixed: the compose receiver never ran (E027), Redis stopped writes on a read-only filesystem (E031), Jaeger's unbounded memory store (E032).
  - Coverage 85.0 % -> 85.5 % (108 tests; new tests for keyset walks under writes, redeliver during an attempt, the dial guard, list filters, expired idempotency keys, the probe and tracing).
- Closing checks (coordinator, 2026-12-22): final images re-scanned (0 findings except the documented Jaeger IDs; no Jaeger release newer than 2.23.0); ZAP through HAProxy 1 Low CORP -> fixed at the edge, re-run 0 alerts; `-race` on Linux found a real idempotency defect on PostgreSQL (E033), fixed, clean on re-run; pool sizes 10/25/40/48 measured, 25 stays (ADR 0012). Final image after these fixes (from 6636493): full conformance 379/379 through HAProxy, failover kill/stop 0 failed.
- Proposed (not started):
  - Booking throughput at saturation: fewer statements inside the booking transaction (the wait is the event row, ADR 0012), not a bigger pool.
  - Members listing by keyset once an organization has thousands of members (needs an `(org_id, created_at, seq)` index on memberships).
  - Events listing by keyset would need the derived status (clock + counters) in SQL; not worth it at the current sizes.
  - Re-scan Jaeger when 2.24 is released.
- Done in the wave 2 follow-up (2026-12-21): booking contention sampled and bookings lock their event (ADR 0008, ~4× booking throughput of one organization); `make test-pg` (Go suite + docker-tagged tests on PostgreSQL, 90 s; not in `make ci`, ADR 0008); failover measured (0 failed with stop or kill after E024/E025); Caddy limit set from its measured peak (E026).

## Blocks
| Block | Content | Status | Verify |
|---|---|---|---|
| B1 | Full Aforo contract 1.0.0 in Go / Gin, green on the conformance suite | done (344/344, v1.0.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B2 | Contract 1.1.0 (#7 no-op PATCH, #15 UTC iCal; #16-#18 pinned) | done (350/350, v1.0.1) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B3 | Contract 2.0.0 (RN-15 uniform invitations, `invite` limit, issue #3) | done (379/379, v1.1.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| DP | Docker phase (PostgreSQL, Redis, replicas, image, ZAP, -race, bench) | done (wave 2 2026-12-21: two replicas on PostgreSQL, 379/379; contention sampled, ADR 0008; failover measured. Wave 3 2026-12-22: HAProxy edge, images 0 Critical / 0 High except Jaeger, 379/379 again) | `odd/tasks/docker-phase.md` |

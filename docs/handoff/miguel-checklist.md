# Miguel's checklist — L04 Aforo API Go / Gin

## Estado: CERRADO EN CÓDIGO (2026-12-16)

Código completo y verificado en local (make ci verde: 360 pruebas, conformidad rápida 273/273, govulncheck, osv-scanner y gitleaks limpios). Lo que sigue solo lo puede hacer Miguel.

## Falta (Miguel)

- [x] CI en Linux — `make setup && make ci` en verde el 2026-12-22 sobre 713715c (clon limpio, Ubuntu 24.04 en WSL2, Go 1.27.5): 382 pruebas, 0 fallos, 5 omitidas (las de dos réplicas, que necesitan PostgreSQL: `AFORO_TEST_DB_URL`; las cubre `make test-pg`, no ejecutado en esta pasada); conformidad rápida 273/273
- [ ] Fase Docker D1-D7 (PostgreSQL 18, Redis 8, dos réplicas, imagen distroless, Trivy, ZAP, bench) — `docker compose up -d --wait && make conformance TARGET=http://127.0.0.1:8080` — requiere la autorización de Docker de Miguel
- [ ] Revisión independiente pendiente — la lanza la sesión padre; este repo no incluye `docs/review/independent-review-*.md` — la revisión debe venir de un revisor distinto
- [ ] Preparación de publicación: licencia (MIT o Apache-2.0), reescribir historial o publicar sin historial — ver odd/tasks/public-prep.md P4-P6 — la visibilidad y la licencia son decisión de Miguel (el repo ya es PUBLIC; no se cambió)
- [ ] Revisar los ADR 0002-0006 marcados revisable-por-miguel — comprobar que cada línea de estado dice accepted o el cambio pedido — son decisiones de Miguel (T10)

Everything that only the account owner can do, in order. The code side is finished and validated
locally; each item says what, why and how to verify. It mirrors `STATE.md` → _Waiting on Miguel_.

## Decisions

1. **ADRs tagged `revisable-por-miguel`** (0002 SQLite local-lite, 0003 fixed windows instead of
   the sheet's sliding window, 0004 hand-written handlers instead of oapi-codegen strict-server,
   0005 versions and operations). _Verify:_ each ADR's status line says `accepted` or names the
   change you want.
2. **Publication** — the repository is already PUBLIC (unchanged by this closure); licence and history decisions are listed under Falta above.

## Docker phase (`odd/tasks/docker-phase.md`)

3. **Authorize Docker** for this repository. That unlocks D1–D7: the PostgreSQL 18 adapter,
   two replicas behind Caddy with Redis 8, the distroless image with Trivy, ZAP, `go test -race`,
   the k6 bench (1 vs 2 replicas) and Jaeger. Estimated peak RAM: 3 GB. _Verify:_
   ```bash
   docker compose up -d --wait && make conformance TARGET=http://127.0.0.1:8080
   ```

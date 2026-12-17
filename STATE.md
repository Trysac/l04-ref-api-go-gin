# Aforo API Go Gin — state

Last update: 2026-12-17 (docker phase: D1, D3, D4, D5, D7 done; D2 fast 273/273 through Caddy + Redis; D2/D6 two replicas need the API wired to PostgreSQL; docs/docker-phase.md; repo is PUBLIC)
Phase: F6 — Released 1.1.1 (contract 2.0.0); closed in code, remaining items under Falta (Miguel)

## Estado: CERRADO EN CÓDIGO (2026-12-16)

Código completo y verificado en local (make ci verde: 360 pruebas, conformidad rápida 273/273, govulncheck, osv-scanner y gitleaks limpios). Lo que sigue solo lo puede hacer Miguel.

## Falta (Miguel)

- [ ] CI en Linux — ejecutar `make setup && make ci` en una máquina Linux — no hay WSL Ubuntu en el PC principal y no se usa Actions
- [ ] Fase Docker: hecha en el portátil el 2026-12-17 salvo dos réplicas sobre PostgreSQL (D2/D6) — el adaptador pasa sus pruebas, pero la API usa los tipos de SQLite; conectar la API a PostgreSQL (77 métodos sqlc con tipos distintos) es una decisión de alcance — propuesta: una capa de puertos en internal/store con dos implementaciones y la conformidad completa como prueba
- [ ] Revisión independiente pendiente — la lanza la sesión padre; este repo no incluye `docs/review/independent-review-*.md` — la revisión debe venir de un revisor distinto
- [ ] Preparación de publicación: licencia (MIT o Apache-2.0), reescribir historial o publicar sin historial — ver odd/tasks/public-prep.md P4-P6 — la visibilidad y la licencia son decisión de Miguel (el repo ya es PUBLIC; no se cambió)
- [ ] Revisar los ADR 0002-0006 marcados revisable-por-miguel — comprobar que cada línea de estado dice accepted o el cambio pedido — son decisiones de Miguel (T10)

## Blocked
none

## Next step
- Docker phase: full conformance on the compose stack; two replicas after the PostgreSQL wiring decision.

## Blocks
| Block | Content | Status | Verify |
|---|---|---|---|
| B1 | Full Aforo contract 1.0.0 in Go / Gin, green on the conformance suite | done (344/344, v1.0.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B2 | Contract 1.1.0 (#7 no-op PATCH, #15 UTC iCal; #16-#18 pinned) | done (350/350, v1.0.1) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| B3 | Contract 2.0.0 (RN-15 uniform invitations, `invite` limit, issue #3) | done (379/379, v1.1.0) | `python scripts/run_ci.py ci && python scripts/run_ci.py e2e` |
| DP | Docker phase (PostgreSQL, Redis, replicas, image, ZAP, -race, bench) | in-progress (D1, D3-D5, D7 done; D2/D6 partial) | `odd/tasks/docker-phase.md` |

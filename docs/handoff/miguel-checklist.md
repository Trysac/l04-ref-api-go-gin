# Miguel's checklist — L04 Aforo API Go / Gin

Everything that only the account owner can do, in order. The code side is finished and validated
locally; each item says what, why and how to verify. It mirrors `STATE.md` → _Waiting on Miguel_.

## Decisions

1. **ADRs tagged `revisable-por-miguel`** (0002 SQLite local-lite, 0003 fixed windows instead of
   the sheet's sliding window, 0004 hand-written handlers instead of oapi-codegen strict-server,
   0005 versions and operations). _Verify:_ each ADR's status line says `accepted` or names the
   change you want.
2. **Make the repository public** when you decide (kept private by your instruction).
   _Verify:_
   ```bash
   gh repo edit Trysac/l04-ref-api-go-gin --visibility public --accept-visibility-change-consequences
   ```

## Docker phase (`odd/tasks/docker-phase.md`)

3. **Authorize Docker** for this repository. That unlocks D1–D7: the PostgreSQL 18 adapter,
   two replicas behind Caddy with Redis 8, the distroless image with Trivy, ZAP, `go test -race`,
   the k6 bench (1 vs 2 replicas) and Jaeger. Estimated peak RAM: 3 GB. _Verify:_
   ```bash
   docker compose up -d --wait && make conformance TARGET=http://127.0.0.1:8080
   ```

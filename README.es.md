# Aforo API · Go / Gin

[English](README.md)

Una API de reservas para eventos con cupo (charlas, talleres, salas) que nunca vende una plaza
que no tiene. Implementa el [contrato común Aforo 1.0.0](https://github.com/Trysac/r1-aforo-spec)
(OpenAPI 3.1, 41 operaciones) en Go y la califica la suite de conformidad de caja negra de la
familia. Es el gemelo de **rendimiento y huella mínima** de R1: un solo `UPDATE` atómico decide
cada reserva, SQL tipado con sqlc y Redis para el límite de tasa compartido entre réplicas.

## Resultado en la suite de conformidad

| Perfil | Resultado | Evidencia |
|---|---|---|
| Completo (aceptación, seguridad, webhooks, carrera con 300 clientes sobre 50 plazas, Schemathesis con 500 ejemplos por operación, Newman) | **344 / 344** | [`evidence/2026-11-21/conformance-L04.json`](evidence/2026-11-21/conformance-L04.json) |
| Rápido (`make ci`) | 246 / 246 | `devlog/ci.jsonl` |
| Pruebas propias | Pruebas unitarias y de integración en Go, carrera propia con 500 goroutines, fuzzing, ≥ 85 % de líneas | `make test` |

Las cifras de latencia (p95, RPS máximo con 1 y 2 réplicas) necesitan PostgreSQL y las dos
réplicas: llegan con la fase Docker ([`odd/tasks/docker-phase.md`](odd/tasks/docker-phase.md)).

## Inicio en 3 comandos

Go 1.27 (por usuario), Python 3 y `uv` para la suite. El modo local no necesita Docker.

```bash
make spec            # fija r1-aforo-spec v1.0.0 en .aforo-spec e instala la suite
make up              # API en modo prueba en 127.0.0.1:20480 (SQLite + Redis embebido)
make e2e             # perfil completo de conformidad contra dos instancias nuevas
```

Sin `make`: `python scripts/run_ci.py ci | e2e | eval | load`. `make doctor` explica qué falta.

## Arquitectura

```mermaid
flowchart LR
  c[cliente] --> g[router Gin: 405, 413, 401, 429]
  g --> h[handlers: 404, 403, 400, 422, 428/412, 409]
  h -->|lecturas| r[(SQLite lectores, WAL)]
  h -->|una transacción por mutación| w[(SQLite escritor único)]
  h --> rd[(Redis: límites de tasa, claves en curso)]
  w -->|filas outbox| o[goroutine despachadora]
  o -->|POST firmado HMAC| hook[receptores de webhooks]
```

El diseño de producción es PostgreSQL 18 (`db/postgres/schema.sql`), Redis 8 y dos réplicas detrás
de Caddy (`compose.yaml`) con imagen distroless (`Dockerfile`).

## Estrategia de concurrencia

```sql
UPDATE events SET seats_taken = seats_taken + @seats
WHERE id = @id AND status = 'published' AND seats_taken + @seats <= capacity
RETURNING seats_taken;
```

Si no devuelve fila, las plazas no caben: un segundo `UPDATE` condicional prueba la lista de
espera, y si tampoco devuelve fila la respuesta es `409 event-full`. Un `CHECK (seats_taken <=
capacity)` es la red de seguridad y un índice único parcial impone una reserva activa por usuario.
Por qué esto y no `SELECT … FOR UPDATE` (lo que eligió L01): [ADR 0001](docs/adr/0001-conditional-update.md).

## Decisiones

[ADR 0001](docs/adr/0001-conditional-update.md) UPDATE condicional ·
[0002](docs/adr/0002-sqlc-and-local-lite.md) sqlc en lugar de ORM, SQLite en modo local ·
[0003](docs/adr/0003-redis-only-for-what-can-be-lost.md) Redis solo para lo que se puede perder ·
[0004](docs/adr/0004-hand-written-handlers.md) handlers escritos a mano por la precedencia de errores ·
[0005](docs/adr/0005-toolchain-and-operations.md) versiones, operación y fase Docker.

## Cómo se construyó

Lo construyó un agente de IA (Claude) en una sesión, a partir de las fichas R1, el contrato y el
oráculo de referencia de la spec, con cada paso registrado en [`devlog/`](devlog/) (tokens, tiempo,
errores): ver [`docs/development-report.md`](docs/development-report.md). Las revisiones
independientes están en [`docs/reviews/`](docs/reviews/).

## Limitaciones

- El modo local corre sobre SQLite con un solo escritor; PostgreSQL 18, Redis 8, la demo de dos
  réplicas, la imagen, ZAP, `-race` y el benchmark son la fase Docker.
- `go test -race` necesita cgo, que este Windows no tiene.
- Sin despliegue público: la API es una demo local (ficha R1).

## Trabaja conmigo

¿Necesitas un backend que aguante la concurrencia, o una segunda opinión sobre uno? Mira el
[hub del portafolio](https://github.com/Trysac).

# Aforo API · Go / Gin

[English](README.md)

> **El contrato aún no es público.** Vive con su suite de conformidad en `r1-aforo-spec`, por ahora un repositorio
> privado: sus enlaces dan 404, y los comandos que lo descargan (`make setup`, los perfiles de conformidad) solo
> le funcionan al dueño. Los resultados de abajo salen de corridas locales, con su evidencia en este repositorio.

Una API de reservas para eventos con cupo (charlas, talleres, salas) que nunca vende una plaza
que no tiene. Implementa el [contrato común Aforo 2.0.0](https://github.com/Trysac/r1-aforo-spec)
(OpenAPI 3.1, 45 operaciones) en Go y la califica la suite de conformidad de caja negra de la
familia. Es el gemelo de **rendimiento y huella mínima** de R1: un solo `UPDATE` atómico decide
cada reserva, SQL tipado con sqlc y Redis para el límite de tasa compartido entre réplicas.

## Resultado en la suite de conformidad

| Perfil | Resultado | Evidencia |
|---|---|---|
| Completo (aceptación, seguridad, webhooks, carrera con 300 clientes sobre 50 plazas, Schemathesis con 500 ejemplos por operación, Newman) | **379 / 379** | [`evidence/2026-11-21/conformance-L04.json`](evidence/2026-11-21/conformance-L04.json) |
| Rápido (`make ci`) | 273 / 273 | `devlog/ci.jsonl` |
| Pruebas propias | Pruebas unitarias y de integración en Go, carrera propia con 500 goroutines, fuzzing, ≥ 85 % de líneas | `make test` |

El 2026-12-21 el perfil completo también pasó **379/379 a través de Caddy contra dos réplicas sobre
PostgreSQL 18** ([ADR 0007](docs/adr/0007-one-store-port-two-backends.md)); las cifras de latencia
con 1 y 2 réplicas están en [`docs/docker-phase.md`](docs/docker-phase.md).

## Inicio en 3 comandos

Go 1.27 (por usuario), Python 3 y `uv` para la suite. El modo local no necesita Docker.

```bash
make spec            # fija r1-aforo-spec v2.0.0 en .aforo-spec e instala la suite
make up              # API en modo prueba en 127.0.0.1:20480 (SQLite + Redis embebido)
make e2e             # perfil completo de conformidad contra dos instancias nuevas
```

Sin `make`: `python scripts/run_ci.py ci | e2e | eval | load`. `make doctor` explica qué falta.
Puertos en 127.0.0.1: 20480 API en modo prueba, 20481 instancia sin modo prueba, 20486 Jaeger
(fase Docker), 20490 receptor local (reservado).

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
de un edge HAProxy (`compose.yaml`, ADR 0010) con imagen distroless (`Dockerfile`).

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
[0005](docs/adr/0005-toolchain-and-operations.md) versiones, operación y fase Docker ·
[0006](docs/adr/0006-local-lite-to-postgres-mapping.md) correspondencia entre el modo local y PostgreSQL ·
[0007](docs/adr/0007-one-store-port-two-backends.md) un puerto de persistencia con SQLite y PostgreSQL; cada mutación bloquea su organización ·
[0008](docs/adr/0008-bookings-lock-their-event.md) las reservas bloquean su evento, no su organización (medido).

Qué prueban hoy las carreras: en local cada mutación pasa por el escritor único de SQLite, así que
prueban que los casos de uso se mantienen exactos bajo tráfico HTTP concurrente; el `UPDATE`
condicional frente a transacciones concurrentes de PostgreSQL lo prueban las pruebas con la etiqueta
`docker`.

## Cómo se construyó

Todo el código y la documentación los escribió un agente de IA (Claude) en una sesión (100 %
generado); la revisión del dueño se limita a los ADR marcados `revisable-por-miguel`. Se construyó a partir de las fichas R1, el contrato y el
oráculo de referencia de la spec, con cada paso registrado en [`devlog/`](devlog/) (tokens, tiempo,
errores): ver [`docs/development-report.md`](docs/development-report.md). Las revisiones
independientes están en [`docs/reviews/`](docs/reviews/).

## Limitaciones

- El modo local corre sobre SQLite con un solo escritor; PostgreSQL (`AFORO_DB_URL=postgres://…`),
  Redis 8 y las dos réplicas necesitan Docker (`compose.yaml`, `docs/docker-phase.md`). En
  PostgreSQL las reservas bloquean su evento y las mutaciones de toda la organización su fila
  (ADR 0007, 0008); `make test-pg` corre la suite Go allí (no forma parte de `make ci`).
- `go test -race` necesita cgo, que este Windows no tiene; corre en la imagen Linux fijada de golang.
- Sin despliegue público: la API es una demo local (ficha R1).

## Trabaja conmigo

¿Necesitas un backend que aguante la concurrencia, o una segunda opinión sobre uno? Mira el
[hub del portafolio](https://github.com/Trysac).

## Cómo verificar

Requisitos: Go (go.mod fija 1.27.5), Python 3.12, uv, Node 24 y `make` (en Windows, Git Bash).

```bash
make setup   # clona r1-aforo-spec en la etiqueta fijada dentro de .aforo-spec, instala su suite y el hook pre-push
make ci      # gofmt, vet, fuzz, lint, deriva de sqlc, pruebas con umbral del 85 %, conformidad rápida, govulncheck
```

Esperado: `make ci` termina con `conclusion: success`; el perfil rápido de conformidad da 273 aprobadas, 0 fallidas. Notas: si `go` es más antiguo que la toolchain de `go.mod`, exporta `GOTOOLCHAIN=auto` (los scripts usan `local` por defecto). En Windows la capa Hurl pasa unas 65 rutas a `hurl`; con una ruta de clon larga `hurl.cmd` supera el límite de 8191 caracteres de `cmd.exe`. Pon `hurl.exe` (de `.aforo-spec/node_modules/@orangeopensource/hurl/dist`) en el `PATH` y aparta los shims `.cmd`.

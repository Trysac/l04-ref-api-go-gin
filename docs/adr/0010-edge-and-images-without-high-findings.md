# ADR-0010: HAProxy edge and derived images with no Critical or High finding

- Status: accepted
- Date: 2026-12-22
- Deciders: L04 principal engineer (agent). Accepted (decision delegated by Miguel, 2026-12-22): Miguel asked for every vulnerability that has a fix to be fixed; the image choices below are the ones whose scans reach 0 Critical / 0 High, measured with Trivy 0.77.0 in this run.
- Amends: ADR-0005 (the docker phase named Caddy as the edge)

## Context and problem statement

Trivy 0.77.0 at all severities on the wave 2 stack (counts are Critical / High / Medium / Low / Unknown):

| Image | Before |
|---|---|
| API, `distroless/static-debian12` | 0 / 0 / 0 / 0 / 4 |
| `caddy:2.10.2` | 7 / 119 / 133 / 60 / 1 |
| `postgres:18.7-trixie` | 2 / 104 / 200 / 156 / 23 |
| `redis:8.6.10` (Debian) | 0 / 53 / 72 / 68 / 19 |
| `jaegertracing/jaeger:2.11.0` | 5 / 101 / 111 / 74 / 1 |
| `python:3.13.18-slim` (receiver) | 0 / 67 / 103 / 90 / 19 |

Most of the Debian findings have no fixed package (Debian marks them `will_not_fix` or
`affected`), so a newer tag of the same image does not remove them. The newest Caddy
(2.11.9) still carries `github.com/go-jose/go-jose/v3` with CVE-2026-116587 (High, no fixed
version) plus 21 more Highs in its Go binary.

## Decision drivers

- 0 Critical and 0 High at any severity Trivy reports, with fixes applied rather than accepted.
- Official images only, pinned by tag and digest (BRIEF); a memory limit on every container.
- Keep the edge's behaviour: one entry point, health checks every 2 s, a replica out after one
  failed request, retry of a request that never reached a replica, retry of reads only, security
  headers, `/debug/*` and `/metrics` hidden (E020, E025).

## Considered options

1. Keep the images, list the findings as accepted.
2. Newer tags of the same images: Caddy 2.11.9 scans 0 / 22 / 26 / 13 / 1, `postgres:18.7-trixie`
   2 / 104 / 200 / 156 / 23; most Debian Highs have no fixed package.
3. **Alpine-based official images plus `apk upgrade` in a two-line derived Dockerfile; HAProxy
   3.2 LTS as the edge; distroless Debian 13 for the API.**
4. nginx 1.30.9-alpine-slim as the edge: 0 / 9 / 7 / 3 / 0 before the upgrade, and the retry and
   active health checks (probing `/readyz`) are in the commercial edition only.

## Decision

Option 3. `deploy/<service>/Dockerfile` for each service, built by compose:

- Edge: `haproxy:3.2.29-alpine3.25` (LTS until 2030). `deploy/haproxy/haproxy.cfg` reproduces the
  Caddyfile: `option httpchk GET /readyz` every 2 s, `observe layer4 error-limit 1 on-error
  mark-down`, `retries 2` + `option redispatch` + `retry-on conn-failure empty-response
  response-timeout 502 503 504`, `disable-l7-retry` for anything but GET/HEAD, the same headers,
  the client's `X-Forwarded-For` replaced by the peer address. A loopback-only `monitor-uri`
  serves the image's HEALTHCHECK.
- PostgreSQL: `postgres:18.7-alpine3.25`, `apk upgrade`, the `gosu` binary removed and `USER
  postgres` (the entrypoint only uses gosu when started as root; gosu, built with Go 1.24.6,
  carried the Critical and most Highs of the Alpine image).
- Redis: `redis:8.6.10-alpine3.23`, `apk upgrade`, `USER redis`.
- Jaeger (profile `full`, dev only): `jaegertracing/jaeger:2.23.0`, `apk upgrade`.
- Receiver (profile `full`, the suite's webhook receiver): `python:3.13.18-alpine3.25`, `apk
  upgrade`, `pip`/`setuptools`/`wheel` uninstalled (the receiver uses the standard library; pip's
  vendored packages carried 5 of its Highs).
- API: `gcr.io/distroless/static-debian13:nonroot` (the 4 Unknown Debian 12 advisories do not apply).
- Every derived image has a HEALTHCHECK (Trivy DS-0026).

## Consequences

- Good: the stack's images scan at 0 Critical and 0 High except Jaeger (below). Counts after the
  change and the residual IDs are in docs/security-notes.md.
- Good: HAProxy's retry and health check rules are explicit and per-request; conformance and the
  failover runs re-measured on it (docs/docker-phase.md, wave 3).
- Bad: `apk upgrade` makes the build depend on the Alpine mirror at build time: two builds on
  different days can differ. The base digest is pinned; the upgrade is the point.
- Bad: Jaeger 2.23.0's own binary keeps Go findings (x/net 0.61.0, stdlib 1.27.3, collector
  config modules) that only a Jaeger release can fix. It runs only in the `full` profile, bound to
  127.0.0.1, with no data but local traces; tracked in docs/security-notes.md until a Jaeger
  release ships the fixed modules.
- Bad: one more config language (HAProxy) instead of the Caddyfile.

## Validation

- Trivy 0.77.0 on each built image and on the tracked files (docs/security-notes.md).
- Full conformance through the HAProxy edge against two replicas, failover with `docker stop`
  and `docker kill` under load (docs/docker-phase.md, wave 3).

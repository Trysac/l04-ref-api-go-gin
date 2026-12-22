# Security notes (closure 2026-12-16)

Scans run on the closure checkout (fresh clone of `main`), from the main PC.

| Tool | Scope | Result |
|---|---|---|
| gitleaks 8.30.1 | full git history (`gitleaks git`) | no leaks found |
| semgrep 1.180.0 `p/default` | whole tree | 2 findings, both accepted below |
| osv-scanner 2.6.0 | `go.mod` / `go.sum` | 1 advisory (`golang.org/x/net` 0.62.0, GO-2026-7051), fixed |
| govulncheck (inside `make ci`, step `vulns`) | called symbols | failed before the fix (GO-2026-7052, `x/net` 0.62.0), clean after |
| Trivy (image, config) | not run | needs Docker and the distroless image; listed under Falta (Miguel) |

## Fixed

- `golang.org/x/net` 0.62.0 -> 0.64.0 (GO-2026-7051, GO-2026-7052: excessive CPU in
  `httputil.ReverseProxy` with many trailers) and `golang.org/x/crypto` 0.59.0 -> 0.60.0
  (pulled by `go get`). `go mod tidy`.
- Go standard library: govulncheck reported 6 advisories reachable in `net/http` and `encoding/json` on go1.27.4
  (for example GO-2026-7037), all fixed in go1.27.5. `go.mod`, `aforo.impl.yaml` and the Dockerfile base
  image (`golang:1.27.5-bookworm`, not built here: Docker phase) now use 1.27.5. `make ci` re-run.

## Accepted findings

- `dynamic-urllib-use-detected` in `scripts/conformance.py`: the URL is the loopback address of the
  instance the script starts. Dev tooling, not shipped.
- `use-defused-xml-parse` in `scripts/run_ci.py`: parses the JUnit XML the same run has just
  written. Dev tooling, not shipped.

## Not covered (closure)

- Container image scan, ZAP, race-detector runs under Linux and Linux CI: see `STATE.md`, "Falta (Miguel)".
  The image scan is covered by the wave 3 sweep below.

## Wave 3 sweep (2026-12-22)

Every finding with a fix is fixed (Miguel: every vulnerability has to be fixed; the choices are
delegated, ADR-0010). Trivy 0.77.0 (`aquasec/trivy:0.77.0@sha256:6c905f47…`, shared DB cache),
all severities, `--scanners vuln` on images and `vuln,misconfig,secret` on the tracked files.

| Scope | Before (C / H / M / L / U) | After (C / H / M / L / U) |
|---|---|---|
| `govulncheck ./...` (also `-tags docker`) | no vulnerabilities | no vulnerabilities (after adding otelpgx and redisotel) |
| osv-scanner 2.8.0, `go.mod` (119 packages) | no issues | no issues (122 packages, with otelpgx and redisotel) |
| `trivy fs`, tracked files | 0 vulns, 0 secrets, 1 misconfig (DS-0026 LOW, no HEALTHCHECK) | 0 / 0 / 0 / 0 / 0, 0 misconfig |
| API image | 0 / 0 / 0 / 0 / 4 (debian 12) | 0 / 0 / 0 / 0 / 0 (`distroless/static-debian13`) |
| Edge | 7 / 119 / 133 / 60 / 1 (`caddy:2.10.2`) | 0 / 0 / 0 / 0 / 0 (`haproxy:3.2.29-alpine3.25` + `apk upgrade`) |
| PostgreSQL | 2 / 104 / 200 / 156 / 23 (`postgres:18.7-trixie`) | 0 / 0 / 0 / 0 / 0 (`postgres:18.7-alpine3.25` + `apk upgrade`, no gosu) |
| Redis | 0 / 53 / 72 / 68 / 19 (`redis:8.6.10`) | 0 / 0 / 0 / 0 / 0 (`redis:8.6.10-alpine3.23` + `apk upgrade`) |
| Jaeger (profile `full`) | 5 / 101 / 111 / 74 / 1 (`2.11.0`) | 0 / 9 / 6 / 0 / 1 (`2.23.0` + `apk upgrade`) |
| Receiver (profile `full`) | 0 / 67 / 103 / 90 / 19 (`python:3.13.18-slim`) | 0 / 0 / 0 / 0 / 0 (`python:3.13.18-alpine3.25` + `apk upgrade`, no pip) |

The DS-0026 misconfig (no HEALTHCHECK) is fixed with `/aforo probe` (GET `/readyz` on the
instance's own port) in the API image and a HEALTHCHECK in every derived image.

### Residual findings (no fix available to this repo)

All in the Jaeger 2.23.0 binary (`cmd/jaeger/jaeger-linux`); Trivy lists a fixed module version,
but the binary is Jaeger's: only a Jaeger release can ship it. 2.23.0 was the newest tag found
when the images were chosen (2026-12-22). Jaeger runs only in the `full` profile, on 127.0.0.1, with local traces only.

| Severity | ID | Module | In binary | Fixed in |
|---|---|---|---|---|
| High | CVE-2026-78661 | golang.org/x/net | 0.61.0 | 0.62.0 |
| High | CVE-2026-97044 | golang.org/x/net, stdlib | 0.61.0, 1.27.3 | 0.64.0, 1.27.5 |
| High | CVE-2026-97048 | stdlib | 1.27.3 | 1.27.5 |
| High | CVE-2026-97049 | stdlib | 1.27.3 | 1.27.5 |
| High | CVE-2026-97050 | stdlib | 1.27.3 | 1.27.5 |
| High | CVE-2026-97053 | stdlib | 1.27.3 | 1.27.5 |
| High | GHSA-vf52-ppm4-c35w | go.opentelemetry.io/collector/config/configgrpc, confighttp | 1.69.0, 0.163.0 | 1.71.0 |
| Medium | CVE-2026-128085 | go.opentelemetry.io/otel/sdk/log | 0.21.0 | 1.47.0 |
| Medium | CVE-2026-97045 | golang.org/x/net | 0.61.0 | 0.62.0 |
| Medium | CVE-2026-97047 | golang.org/x/net, stdlib | 0.61.0, 1.27.3 | 0.64.0, 1.27.5 |
| Medium | CVE-2026-97054 | stdlib | 1.27.3 | 1.27.4 |
| Medium | GHSA-cx3c-rmcx-ff35 | go.opentelemetry.io/collector/exporter/exporterhelper | 0.163.0 | 0.164.0 |
| Unknown | GO-2026-5932 | golang.org/x/crypto | 0.58.0 | 0.58.1-0.20261009181718-2f1f834330b2 |

Rebuilding Jaeger from source with patched modules would be a fork of a third-party image, so it
was not done (the BRIEF allows official images only). Re-scan when Jaeger 2.24 is out.

### Re-scan of the final images (2026-12-22, after the HEALTHCHECK rebuild)

The six images as committed (API `aforo-l04:local` on distroless Debian 13.8, edge, PostgreSQL,
Redis, Jaeger, receiver) rebuilt from the tree and scanned again with the same Trivy and options:
0 findings on five of them; Jaeger the same 9 High / 6 Medium / 1 Unknown IDs as the table above
(identical list). `trivy fs` on the tracked files: 0 vulnerabilities, 0 misconfigurations, 0
secrets across `go.mod`, the API `Dockerfile` and the five `deploy/*/Dockerfile`s.

Jaeger: no newer official release than 2.23.0 on 2026-12-22 (Docker Hub `jaegertracing/jaeger`:
`latest` has the 2.23.0 digest `sha256:3823829974cc…`; the GitHub latest release is v2.23.0), so
the residue above stays, documented by ID: dev-only (`full` profile) and inside Jaeger's own binary.

Rebuilding an official image only to `apk upgrade` its distribution packages is accepted (the
coordinator's note on ADR 0010): the base stays official and pinned by digest; only the
distribution's own packages change.

### ZAP after the edge swap (2026-12-22)

ZAP 2.17.1 authenticated API scan through the HAProxy edge: 1 Low (90004, Cross-Origin-Resource-
Policy missing), fixed at the edge (`same-origin`); re-run 0 alerts, 120 passed. The edge image was
re-scanned with Trivy after that change: 0 findings.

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

## Not covered

- Container image scan, ZAP, race-detector runs under Linux and Linux CI: see `STATE.md`, "Falta (Miguel)".

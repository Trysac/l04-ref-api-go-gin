# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub's "Report a vulnerability" (Security tab of
https://github.com/Trysac/l04-ref-api-go-gin). Do not open a public issue. You should receive an
answer within 7 days.

## Supported versions

Only the latest release receives fixes.

## Controls in this repository

- Authentication: ES256 access tokens (15 min, `kid`, algorithm pinned, `jwk`/`jku`/`x5u`/`x5c`/
  `crit` headers rejected), refresh tokens stored as SHA-256 and rotated with reuse detection,
  argon2id passwords (m = 19 MiB, t = 2, p = 1).
- Tenancy: resources of another organization answer 404, never 403 (RN-11).
- SQL only through sqlc-generated, parameterized queries.
- Webhooks: secrets sealed with AES-GCM at rest (`AFORO_WEBHOOK_SECRET_KEY`), HMAC-SHA256
  signatures, SSRF guard at creation and at dial time on every attempt (https only, every address
  globally routable), no redirects followed.
- Test mode (`/__test__/*`, fixed clock, seed) is off by default and answers 404 when off; the
  conformance suite proves it with a non-test instance on every run.
- Secrets never live in the repository; gitleaks runs in `ci` and in the pre-push hook (the
  embedded seed's synthetic secrets are allow-listed). govulncheck runs in `ci`.
- Local servers bind to `127.0.0.1`; the production image is distroless and non-root (docker phase).

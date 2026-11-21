# ADR-0004: Hand-written Gin handlers validated against the embedded contract

- Status: accepted
- Date: 2026-11-21
- Deciders: L04 principal engineer (agent)
- Tags: revisable-por-miguel

## Context and problem statement

The sheet asks for oapi-codegen in `strict-server` mode, so "if the contract changes, it does not
compile". Strict-server binds and validates parameters and bodies before the handler runs. Spec
§3.1 requires 404 (tenant, resource) and 403 (role) before 400 and 422, which a generated
pre-validation cannot know; L01 reached the same conclusion (its ADR-0002).

## Decision

- One hand-written handler per operation (`internal/api`), registered from a route table that
  mirrors `contract/openapi.yaml`. Each handler applies the precedence explicitly: tenant 404,
  resource 404, role 403, then body parsing 400, schema 422, merged-field rules 422, `If-Match`
  428/412 and business 409. 405 (with `Allow`), 413, test-mode 404, per-IP 429, 401 and per-user
  429 come first, in the oracle's order.
- Request bodies are validated at runtime against `#/components/schemas/<Name>` of the
  **embedded** OpenAPI (JSON Schema 2020-12, santhosh-tekuri/jsonschema), so the contract stays
  the source of truth. A test fails when the embedded copy drifts from the pinned spec.
- On open spec issues where L01 and the spec's reference oracle disagree, L04 follows the oracle:
  #3 an unknown email on addMember was `422 /email` until spec 2.0.0 closed #3 (L04 1.1.0):
  `addMember` is now a uniform `202` invitation that never reads the users table (RN-15), and
  the `invite` limit runs right after the `user` limit in `endpoint` (route field `userLimit`).
- Spec 1.1.0 settled #7, #15, #16, #17 and #18, and L04 follows it: a no-op PATCH (event, venue,
  member) keeps version and ETag with no audit entry and no webhook (#7, changed in L04 1.0.1;
  1.0.0 bumped the version as the oracle did then), the iCal feed is UTC with no `TZID` or
  `VTIMEZONE` (#15, changed in 1.0.1), revoking a revoked calendar token is `204` with no second
  audit entry (#16), delivery timestamps use the business clock (#17) and `Accept-Language` is
  ranked by q-value with replays keeping their recorded `Content-Language` (#18).

## Consequences

- Good: the precedence is readable in each handler, and the suite's precedence tests pass.
- Bad: a contract change does not break the build by itself; the drift test plus the conformance
  suite catch it instead.

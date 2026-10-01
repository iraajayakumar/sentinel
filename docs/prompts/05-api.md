# Stage 05 — Secure API (FastAPI)

Read `.github/copilot-instructions.md` and SPEC §10, §12. Postgres/Redis/ClickHouse are populated (Stage 04).

## Tasks
1. `services/api` (Python 3.12, FastAPI, SQLModel/SQLAlchemy 2, Pydantic v2, asyncpg or psycopg3, redis-py, clickhouse-connect, PyJWT + cryptography, pybreaker or a small hand-rolled circuit breaker). Layout: `app/{routers,services,repositories,domain,security,core}`; routers = HTTP only, services = use cases, repositories = SQL only. `requirements.txt` pinned; `pyproject.toml` for ruff/pytest config.
2. **Auth**: `POST /auth/token` for seeded demo users → RS256 JWT (keys from `infra/secrets/jwt_*.pem`), claims `sub, tenant_id, role, exp, iss`. Dependency that verifies JWT and role. Document that real OIDC/Keycloak is the production swap (ADR 0005).
3. **Tenant isolation**: each request runs in a transaction that executes `SET LOCAL app.tenant_id = :tid` so Postgres RLS applies; connect as `sentinel_app`. Never filter tenants only in application code.
4. Endpoints per SPEC §10 including **keyset pagination** (opaque base64 cursor of `(detected_at, id)`), vehicle timeline in a **single joined query (no N+1)**, `/v1/map/cells` (Redis geohash aggregates, ≤2,000 features), SSE `/v1/alerts/stream` fed from `alerts.v1` (use `aiokafka`; tenant-filtered; heartbeat comments every 15 s), `/v1/alerts/top`, `/v1/stats/fleet` (materialised view), `GET /v1/audit`, erasure `DELETE /v1/vehicles/{vin}/personal-data`.
5. **Rate limiting**: Redis token bucket (Lua script for atomicity), per user, configurable; 429 with `Retry-After`; tested.
6. **Resilience**: circuit breaker + timeout around ClickHouse and Kafka calls; graceful degradation (map keeps working if ClickHouse is down); `/readyz` reflects dependencies.
7. **Audit and privacy**: middleware writes `audit_log` for every read of vehicle/trip/location data and every erasure/admin action; **location masking** per role (SPEC §10) done server-side; erasure flow per SPEC §10 returns a receipt.
8. **Errors**: RFC 7807 `application/problem+json`; validation errors normalised; no stack traces leaked. Security headers; CORS restricted to the web origin; input validation (VIN regex etc.).
9. OpenAPI exported to `docs/openapi.json` by a script; `/metrics` (prometheus-client) on :9104 with `api_request_seconds`.
10. Dockerfile `infra/docker/api.Dockerfile` (python:3.12-slim, non-root, pinned deps, multi-stage wheel build), compose service in profile `app` (`mem_limit: 384m`).
11. **Tests (pytest, ≥80% coverage on services/security):** unit tests (cursor encode/decode, masking, rate limiter, JWT verification incl. expired/forged/wrong-tenant), integration tests with Testcontainers (RLS: Metro token cannot see Northstar vehicle/alert, 404 not 403 to avoid enumeration; keyset stability under inserts; audit rows written), contract test of OpenAPI schema (schemathesis if quick, else pytest-based), BDD with `behave` for: "analyst sees only own tenant", "alert shows evidence", "erasure removes data and is audited".
12. `tests/load/api.k6.js`: k6 script (login → map → alerts → vehicle timeline), thresholds p95<200 ms, p99<500 ms; run it and save the summary to `evidence/k6-api.txt` (real numbers).
13. Update FEATURES (F-12, F-16), `docs/security.md` (OWASP Top-10 + API Top-10 checklist mapped to controls), `docs/stride.md` (STRIDE for ingestion path and API, top-5 threats + controls), ADR 0005. Commit often.

## Done when
`pytest` green with coverage ≥80%; k6 thresholds met (or honest numbers recorded); cross-tenant access impossible even with crafted requests.

## Do not
Put SQL in routers; use OFFSET pagination; log tokens or passwords; return different errors that reveal cross-tenant existence.

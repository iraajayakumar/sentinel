# Standing instructions for GitHub Copilot — Sentinel

You are helping build **Sentinel**, a fleet behaviour-intelligence engine for a hackathon. The authoritative design is `docs/SPEC.md`. **Read it before writing any code**, and re-read the relevant section before each task. If the spec and a prompt conflict, the spec wins; if the spec is ambiguous, make the simplest choice, record it in `docs/adr/` or `docs/DECISIONS.md` (one line), and continue.

## Non-negotiables
1. **Correctness over cleverness.** This project is judged on engineering rigour: algorithms, data structures, tests, evidence. Every non-trivial algorithm gets (a) a doc comment stating problem, approach, time and space complexity, and (b) unit tests including property or reference-model tests where possible.
2. **Thin slice first.** Never build a stage for 100k vehicles before it works for 10. Get end-to-end working, then scale.
3. **Every change ships with tests.** No stage is "done" until `go vet ./...` and `go test ./... -race` pass. Target ≥80% coverage on `pkg/` and core service logic.
4. **Small, conventional commits** after each logical unit: `feat(brain): ...`, `test(codec): ...`, `docs: ...`, `chore(ci): ...`. Never commit secrets, `.env`, certs, keys, or generated data. Never rewrite history on `main`.
5. **Config only via environment variables** (12-factor). Defaults in code must be safe for local dev. Document every variable in `.env.example`.
6. **Do not invent scope.** Do not add features, services or dependencies that aren't in the spec without recording why in the decisions log. Keep dependencies minimal; prefer the standard library.
7. **Synthetic data only.** Never include real personal data, real VINs of real vehicles, or real credentials.

## Go conventions
- Go 1.24 language level (`go.mod`). One module at repo root: `github.com/iraajayakumar/sentinel`.
- Layout: `cmd/<service>/main.go` (wiring only) · `pkg/` (pure, reusable, dependency-free domain libraries: codec, geohash, vin, dtc, dedup, segment, sketch, geofence) · `internal/<service>/{domain,app,ports,adapters}` (hexagonal).
- **Dependency rule:** `domain` imports nothing from infrastructure. `app` depends on `ports` (interfaces) only. `adapters` implement ports (Kafka, Redis, Postgres, ClickHouse, HTTP) and are the only place vendor types appear.
- Hot paths: avoid allocations in per-event code, reuse buffers, avoid reflection and `encoding/json` on the hot path (use Protobuf), shard state by partition and never share per-vehicle state across goroutines without ownership (one goroutine owns a partition's state; communicate via channels).
- Use `context.Context` everywhere; graceful shutdown on SIGTERM; bounded channels and queues only (back-pressure, never unbounded buffers).
- Logging: `log/slog` JSON. Metrics: Prometheus client. Each service exposes `/metrics`, `/healthz` (liveness) and `/readyz` (readiness) on its metrics port (gateway 9101, integrity 9102, brain 9103, api 9104, simulator 9105).
- Errors are wrapped with `%w`; no panics in library code; no `init()` side effects.
- Tests: table-driven; `testing/quick` or fuzz for codecs and parsers; benchmarks (`go test -bench`) for hot-path algorithms with results copied into `docs/algorithms.md`.

## Python (API) conventions
- Python 3.12, FastAPI, SQLModel/SQLAlchemy 2.x, Pydantic v2, `ruff`, `pytest`. Layered: `routers` (HTTP only) → `services` (use cases) → `repositories` (SQL only). No SQL in routers; no business rules in repositories. Use keyset pagination, never OFFSET on large tables. Avoid N+1 (use `selectinload`/joins).

## Frontend conventions
- React + Vite + TypeScript, MapLibre GL. Keep it clean and simple: no heavy UI frameworks. The browser must never receive more than ~2,000 map features at once (server-side geohash aggregation).

## Security defaults
- Validate all input at boundaries. Parameterised SQL only. No secrets in code or logs. Tenant isolation enforced twice: in the API (claims) and in Postgres (row-level security). Every read of vehicle, trip or location data writes an `audit_log` row.

## Windows note
The developer is on Windows with WSL2. Shell scripts that run in containers must use LF endings. Developer helper scripts are PowerShell (`scripts/*.ps1`). Do not rely on `make`.

## Definition of done for any task
Code + tests + metrics where relevant + `docs/FEATURES.md` row updated (Feature ID, status, code path) + a conventional commit. Then **stop and summarise**: what was built, how to run it, how it was verified, what was deliberately left out.

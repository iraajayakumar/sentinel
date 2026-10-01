# Stage 04 — Persistence, seeding, hot state

Read `.github/copilot-instructions.md` and SPEC §9. Stages 00–03 exist.

## Tasks
1. `db/migrations/*.sql` (applied automatically on first Postgres start via compose mount): the **3NF schema** in SPEC §9.2; enums; foreign keys; **RLS policies** on every tenant-owned table (`tenant_id = current_setting('app.tenant_id')::uuid`); roles (`sentinel_migrator`, `sentinel_app` non-superuser, subject to RLS); `audit_log` append-only (revoke UPDATE/DELETE); `pg_stat_statements` extension; **initial indexes only the obvious ones** (PKs, FKs) — the optimisation exhibits need a "before" state. Add `docs/er-diagram.md` with a Mermaid ER diagram.
2. ClickHouse DDL in `db/clickhouse/001_telemetry.sql` per SPEC §9.3 plus a daily-aggregate materialised view; apply via a small init step in `scripts/` (and compose one-shot service in profile `app`).
3. Real adapters in `internal/brain/adapters`: `RedisHotState` (veh hash, cell-count hashes for precisions 4/5/6 maintained on cell change, cool-down SET NX EX, checkpoint store, top-K key), `PostgresSink` (idempotent upserts for trips, stops, alerts, alert_evidence; batched with pgx), `ClickHouseSink` (batched native-protocol inserts via `clickhouse-go/v2`, ≥5,000 rows or 1 s). Keep the JSONL adapters selectable by env for tests.
4. Wire the integrity tenant lookup to Postgres (cached, read-through).
5. `simulator seed`: generate 14 sim-days at **trip/stop granularity** for all 100,000 vehicles directly into Postgres (COPY, in batches) and **ClickHouse daily summaries**; full-fidelity reduced event streams for a 2,000-vehicle sample cohort into ClickHouse `telemetry` and **Parquet files in MinIO** (`s3://sentinel-cold/...`, use `github.com/parquet-go/parquet-go` + MinIO's S3 API via `minio-go`); fleet, drivers, geofences, tenants, subscriptions, demo users (bcrypt hashes; passwords from env); and write per-vehicle **baselines** into Redis `base:{vin}`. Seeding must finish in a reasonable time on this laptop (target <15 min; report real time). Idempotent (safe to re-run).
6. `cmd/evaluator batch`: DuckDB (via `go-duckdb`, or run DuckDB CLI from a container if CGO is a problem on Windows — choose and record in DECISIONS.md) over the Parquet files to rebuild baselines and replay detection for historical analysis; document the **hot/warm/cold lifecycle** with a measured size table.
7. **SQL optimisation exhibits** (SPEC §9.2): load enough rows (≥1M trips if feasible), capture `EXPLAIN (ANALYZE, BUFFERS)` BEFORE adding the three targeted indexes/materialised view, add them in a new migration, capture AFTER; write `docs/sql-optimisation.md` with both plans, ms timings and what changed, plus the keyset-vs-OFFSET comparison.
8. Integration tests with Testcontainers for each sink (idempotency: replaying the same alerts twice leaves one row), RLS test (tenant A cannot read tenant B even with a crafted query), erasure primitives.
9. Update FEATURES, DECISIONS, ER diagram. Commit often.

## Done when
`docker compose up -d` + `simulator seed` yields a populated system; live demo cohort alerts appear in Postgres and Redis; RLS test passes; `docs/sql-optimisation.md` has real before/after numbers.

## Do not
Use an ORM in the Go services; store secrets in migrations; use OFFSET pagination anywhere; disable RLS for convenience.

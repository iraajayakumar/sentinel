# Stage 02 — Gateway and Ingestion Integrity (completes the thin slice front half)

Read `.github/copilot-instructions.md` and SPEC §3, §5, §6, §7, §13. Stages 00–01 exist. Infra: `docker compose up -d` provides Redpanda (`localhost:19092`), Redis, Postgres, ClickHouse, MinIO. Create topics with `.\scripts\dev.ps1 topics`.

## Tasks
1. `scripts/gen-certs.ps1` exists: document running it. Gateway mTLS: TLS 1.3 only, client cert required, CN `oem-alpha|beta|gamma` → dialect allow-list.
2. `internal/gateway` (hexagonal: `domain`, `app`, `ports`, `adapters`): `POST /v1/frames` over HTTP/2; parse a length-prefixed batch of `Frame`; size limits; VIN validation; structural checks; publish to `frames.raw` keyed by VIN via a Kafka-protocol client (use `github.com/twmb/franz-go` — pure Go, fast, supports idempotent producer, record the choice in DECISIONS.md). `acks=all`, linger 5–10 ms, batching. **Back-pressure:** bounded two-lane queue (CRITICAL vs normal); on saturation return 429 + `Retry-After`; shed normal before critical; metrics for depth and shedding. `/healthz`, `/readyz`, `/metrics` on :9101 (Prometheus client).
3. Add an **HTTP sink** to the simulator (`--sink http --target https://localhost:8443 --client-cert ...`) with connection pooling and retry-with-backoff; plus a **direct Kafka sink** (`--sink kafka`) that bypasses the gateway for the maximum-throughput load tests (record both paths in docs).
4. `internal/integrity` (hexagonal): consumer group on `frames.raw`; **partition-owned state** (one goroutine per assigned partition); pipeline decode → validate (`pkg/vin`, `pkg/dtc`) → adapter normalise → `pkg/dedup` → gap-aware reorder (SPEC §7.5) → emit `CanonicalEvent` to `events.canonical`; failures → `events.dlq` with reason (SPEC §7.7). Commit offsets after emit. Bounded queues and **consumer pause** for back-pressure.
5. **Adapter registry** (SPEC §7.3): three built-in dialects with the unit/encoding differences in the table; atomic hot-registration via `POST /admin/adapters` (JSON dialect spec: field mapping + unit conversions, versioned) on the integrity admin port; unknown `(dialect,version)` → DLQ `UNKNOWN_DIALECT`; registering triggers **DLQ replay** for that dialect (idempotent). Adapters are pure functions; panic recovery → DLQ.
6. **Gap-aware reorder buffer** per vehicle: release immediately when contiguous; hold only when a known gap exists, up to lateness L (stream time); mark `late=true` for events that fill a gap after release. Per-vehicle watermark.
7. Tenant resolution: map VIN → tenant via a read-through cache of the Postgres `vehicle` table (for now an in-memory table loaded from the simulator's fleet manifest `data/fleet.jsonl`; wire to Postgres in Stage 04). Put `tenant_id` on the canonical event.
8. Metrics exactly as SPEC §13 (integrity + gateway ones). Structured logs with partition/offset.
9. Add gateway/integrity/simulator **Dockerfiles** in `infra/docker/*.Dockerfile` (multi-stage, distroless, non-root, BuildKit caches) and add them to `docker-compose.yml` under `profiles: ["app"]` with healthchecks, `mem_limit` (gateway 128m, integrity 384m), env from `.env`. Keep running them natively for dev (`go run`).
10. **Tests:** unit (adapters per dialect incl. unit conversions, reorder buffer, DLQ routing, back-pressure lane logic); a **chaos integration test** (build tag `integration`, Testcontainers Redpanda): simulator-generated stream with duplicates/out-of-order/gaps goes in → assert the output is deduplicated, ordered per vehicle, **no real event dropped** (compare to the simulator's ground-truth event set), DLQ contains only the injected bad frames; plus a hot-registration test (unknown dialect → DLQ → register → replayed → zero crash).
11. Update FEATURES (F-03, F-04, F-05, F-06), `docs/algorithms.md` (interval-set dedup, gap-aware reorder), ADR drafts 0001 (log choice + VIN partitioning), 0003 (interval set vs Bloom), 0004 (edge reduction + seq ranges). Commit often.

## Thin-slice order
10 vehicles → gateway → `frames.raw` → integrity → `events.canonical`; verify with `rpk topic consume events.canonical -n 20`. Then scale.

## Done when
End-to-end for 10 then 10,000 vehicles works with the chaos layer on; the integration test passes; metrics visible at :9101/:9102; per-stage throughput measured and written to `evidence/integrity-throughput.md` (honest, with hardware).

## Do not
Use a Bloom filter for dedup; buffer unboundedly; share per-vehicle state across goroutines; commit offsets before emit.

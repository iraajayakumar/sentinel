# Sentinel — Design Specification (source of truth)

> Fleet behaviour-intelligence engine for the *Connected Vehicle Intelligence Hackathon* (industry reference: Motorq; no affiliation).
> **Problem:** A lender or fleet operator with 100,000 vehicles needs to know *where each vehicle is* and *whether it is behaving abnormally relative to what is normal for that vehicle*, with alerts in <5 s and dashboard freshness <2 s, while the raw feed is ~100 MB/s of duplicated, out-of-order, multi-dialect telemetry.
> **Thesis:** solve it from the algorithms up: edge reduction, sequence-range integrity, geohash-indexed per-vehicle streaming state, explainable alerts.

## 0. Hardware reality (read first)
Dev machine: **Windows, 7.9 GB RAM total**, WSL2 capped at ~5 GB. Therefore:
- Infra is Redpanda (not Kafka), with hard container memory limits (see `docker-compose.yml`). Total infra budget ≈ 3.5 GB.
- Go services must be memory-frugal. Per-vehicle state ≤ ~1 KB hot. 100k vehicles ≈ 100 MB per stateful service at most.
- The **100k-vehicle simulator must run in-process, sharded, vectorised-style** (struct-of-arrays or compact structs, no goroutine per vehicle; goroutine per shard).
- The load test is **scaled and honestly reported** (see §14). Never fabricate or round up a measurement. Always report hardware.

## 1. Users, tenants, world
Primary user: **lender collateral-monitoring analyst** at *Northstar Auto Finance*. Question: *"Which of my vehicles is behaving like it is about to be lost, hidden or tampered with, and what is the evidence?"*

| Tenant | Vehicles | Type | OEM dialects |
|---|---|---|---|
| Northstar Auto Finance | 60,000 | lender, personal vehicles | alpha 50% / beta 30% / gamma 20% |
| Metro Delivery Co. | 30,000 | delivery fleet, shifts | alpha 40% / beta 60% |
| CityRide Rentals | 10,000 | rental fleet | gamma 100% |

Roles: `admin`, `analyst`, `auditor` (see §11). Demo users seeded: `analyst@northstar.test`, `analyst@metro.test`, `auditor@northstar.test`, `admin@northstar.test` (password from env, documented in README).

### 1.1 Personas (behaviour templates)
| Persona | Share | Normal behaviour |
|---|---|---|
| Commuter | 40% | home→work 08:00±45 min, work→home 17:30±60 min, weekdays; weekend errands; sleeps at home |
| Homebody | 15% | 3–6 short local trips/week; parked mostly |
| Gig/rideshare | 10% | 8–12 h/day, many stops across varied cells, active at night |
| Field/traveller | 5% | occasional long trips with 1–2 **legitimate** overnight stays elsewhere, then returns home (**false-positive trap**) |
| Delivery van | 25% (Metro) | depot→loop of 8–20 stops→depot, fixed shift 06:00–14:00 or 14:00–22:00 |
| Rental | 5% (CityRide) | irregular, long rentals, many different drivers |

Realism targets: 75–85% of vehicles parked at any instant; personal vehicles move 1–2 h/day.

### 1.2 Geography
Synthetic city clusters (centre lat/lon, radius km): Chennai (13.08,80.27,25), Bangalore (12.97,77.59,25), Mumbai (19.08,72.88,25), Surat (21.17,72.83,15), Delhi (28.61,77.21,30). Homes/works/depots scattered by a seeded Gaussian around centres. Inter-city corridors are straight-line waypoint paths with speed profile (urban 20–50 km/h, highway 60–100 km/h). No real road data. Permitted-region polygons (per tenant): a bounding polygon around the five clusters ∪ corridors. Geofences also include approved depots/sites and no-go zones (small polygons near each city: "port yard", "scrap yard"). Store as GeoJSON in `infra/seed/geofences.json`.

### 1.3 Simulated time
One **simulation clock per run**. Event timestamps are simulated event time (UTC ms). Modes:
- `seed`: bulk-generate N days (default 14) of history for all 100k vehicles at **trip/stop granularity** directly into stores (Postgres trips/stops, ClickHouse daily summaries, Parquet in MinIO) + **full-fidelity reduced event streams for a 2,000-vehicle sample cohort**. This trains baselines and is the "seeded 100K dataset".
- `live --mode load`: speedup=1, up to 100,000 vehicles at 1 Hz sim-time = wall-time (raw or reduced output). Used for NFR proof.
- `live --mode demo`: speedup S (default 60: 1 real second = 1 sim minute), a smaller live fleet (default 5,000) **plus a scripted cohort** that performs each anomaly/decoy on a timeline so the demo shows alerts within minutes. All vehicles in a run share the same clock.
- The brain's timers are driven by **partition stream time** = max event time seen in that partition (valid because all vehicles share one clock and every partition always has heartbeat traffic). Record in an ADR that production would add a wall-clock fallback.

### 1.4 What a raw event contains
Raw mode: 1 event/sec/vehicle **even when parked** (ignition off, same position ± a few metres of noise). Fields: `vin, ts, lat, lon, speed_kmh, heading, soc_pct (EV only, else null), fuel_pct, odo_km, ignition, dtc[], evt, seq`. `evt` ∈ {NONE, HARSH_BRAKE, HARSH_ACCEL, IGN_ON, IGN_OFF, DTC_SET}. GPS noise: Gaussian σ=4 m (open sky), σ=12 m with 2% outlier spikes (urban canyon). Odometer increments from true distance (+0.2% scale error). Faults: ~0.5%/vehicle/week DTC set (valid OBD-II codes). Raw JSON ≈ 1 KB (report actual).

## 2. Anomalies (labelled ground truth) and decoys
Prevalence per simulated day: ≈0.5% of vehicles true anomaly (~500/100k), ≈2% benign decoys. Every injected case writes a row to the **label table** (`labels.jsonl`: vin, kind, is_decoy, start_ts, end_ts, params). The detector never reads labels; only `cmd/evaluator` does.

| ID | Anomaly | True case | Decoy (must NOT alert) |
|---|---|---|---|
| A1 | Gone-to-ground | Vehicle sleeps ≥2 consecutive nights in a geohash-6 cell outside its habitual set, >50 km from home, one-way journey | Field/traveller 1-night hotel stay then return |
| A2 | Region/no-go breach | Sustained exit from permitted region (≥60 s and ≥3 consecutive pings outside), or ≥120 s dwell inside a no-go zone | GPS jitter oscillating across the border line; brief pass-through of a boundary cell |
| A3 | Odometer tamper | Odometer delta over a ≥10 km GPS path disagrees by >30% **and** >5 km, or odometer decreases | Slow crawl in traffic that inflates integrated GPS distance (tolerance must be speed-gated) |
| A4 | Went dark | Moving (>10 km/h, ignition on) → silence >10 min event time, no IGN_OFF, >5 km from habitual cells | Tunnel/dead zone: vehicle reappears and **uploads buffered events late** → alert must be **retracted** |
| A5 (stretch) | Convergence cluster | ≥3 flagged vehicles in adjacent geohash-6 cells (connected components) | — |

Each alert carries: `id` (deterministic hash of vin+rule+window_start), `rule`, `severity`, `status` (OPEN → CONFIRMED / RETRACTED / RESOLVED), `reason` (human text), `evidence` (JSON: timeline points, baseline vs observed, counters), `first_event_ts`, `detected_at_ts`, `latency_ms`.

Example: *"HIGH · Gone-to-ground · …4352 · Northstar — Slept at an unseen location 312 km from home for 2 consecutive nights. No prior history there in 30 days. Last 3 trips show a one-way journey with no return."*

## 3. Architecture & data flow
```
simulator(+edge agent) ──HTTP/2 mTLS, Protobuf batches──▶ gateway ──▶ [frames.raw]
   [frames.raw] ──▶ integrity ──▶ [events.canonical] (+ [events.dlq])
   [events.canonical] ──▶ brain ──▶ Redis hot state · ClickHouse telemetry · Postgres alerts/trips/stops · [alerts.v1]
   api (FastAPI) ◀── Redis/Postgres/ClickHouse ──▶ web (React+MapLibre)  · SSE/WebSocket alert feed from [alerts.v1]
   batch: `cmd/evaluator` + DuckDB over Parquet(MinIO) for replay, baseline build and detector evaluation
```
Services (Go unless noted): `simulator`, `gateway`, `integrity`, `brain`, `evaluator`, `api` (Python/FastAPI), `web` (React). Metrics ports: gateway 9101, integrity 9102, brain 9103, api 9104, simulator 9105.

Topics (Redpanda; partition key = **VIN**; default 12 partitions, configurable; replication 1 locally, 3 in production — document):
| Topic | Key | Value | Retention |
|---|---|---|---|
| `frames.raw` | vin | Protobuf `Frame` | 24 h |
| `events.canonical` | vin | Protobuf `CanonicalEvent` | 24 h |
| `events.dlq` | vin | Protobuf `DeadLetter` (reason, original bytes) | 7 d |
| `alerts.v1` | vin | Protobuf/JSON `Alert` | 7 d |

Partitioning by VIN gives per-vehicle ordering and state locality; **hot-spot analysis**: VIN hash is uniform, tenant-skew cannot create hot partitions; a mega-tenant is fine. Document in an ADR.

## 4. Edge reduction (the "Volume" lever) — `pkg/codec`, `internal/edge`
Agent runs per simulated vehicle (inside the simulator). Pipeline per 1 Hz tick:
1. **Dead-band filter:** emit a sample only if |Δposition| ≥ 5 m, |Δspeed| ≥ 2 km/h, |ΔSoC| ≥ 1 pt, ignition changed, or DTC set changed. Parameters configurable.
2. **Safety bypass:** HARSH_BRAKE/HARSH_ACCEL/IGN_*/DTC_SET frames flush immediately, never filtered.
3. **Douglas–Peucker** over the buffered position window (flush every 10 s or at stop) with ε=10 m (configurable); keeps shape-defining points only. Iterative implementation (explicit stack) to avoid recursion depth issues. O(n log n) average, O(n²) worst; report measured.
4. **Heartbeat mode:** ignition off and unchanged → one compact heartbeat frame per 60 s.
5. **Encoding:** timestamps delta-of-delta, odometer delta, lat/lon int32 microdegrees delta, all **zigzag + varint**, packed in the `Frame` Protobuf (hand-rolled varint codec in `pkg/codec`, property-tested).
6. **Sequence-range framing:** the edge increments `seq` on **every 1 Hz tick including suppressed ticks**. A frame carries `seq_start..seq_end` (inclusive) covering all ticks it represents. Cloud can therefore distinguish *intentionally suppressed* ticks (covered by a range) from *lost* ticks (a gap between ranges).

Guarantees to test and report: (a) reconstruction max position error ≤ ε + noise bound; (b) **100% of safety events delivered**; (c) reduction ratio vs raw JSON and vs raw Protobuf, overall and for parked vs moving cohorts; (d) encode/decode round trip is exact for lossless fields.

Reconstructor (`pkg/codec`) decodes a Frame to samples and linearly interpolates positions between kept points when a dense series is requested.

## 5. Wire schemas (`proto/`)
Use `buf` + `protoc-gen-go` (`buf.yaml`, `buf.gen.yaml`). Files: `frame.proto`, `event.proto`, `alert.proto`. Sketch:
```proto
message Frame {
  string vin = 1; uint32 dialect = 2; uint32 schema_version = 3;
  uint64 seq_start = 4; uint64 seq_end = 5;      // inclusive tick range this frame covers
  FrameKind kind = 6;                             // SAMPLES | HEARTBEAT | CRITICAL
  int64 base_ts_ms = 7; int32 base_lat_e6 = 8; int32 base_lon_e6 = 9; int64 base_odo_m = 10;
  bytes packed = 11;                              // zigzag/varint deltas (see pkg/codec)
  repeated string dtc = 12; EventType evt = 13;
  // dialect-specific encodings (units, field names, epoch s vs ms) are applied to `packed` by the dialect rules in §7.3
}
message CanonicalEvent {
  string vin = 1; string tenant_id = 2; int64 ts_ms = 3; int32 lat_e6 = 4; int32 lon_e6 = 5;
  float speed_kmh = 6; int64 odo_m = 7; bool ignition = 8; repeated string dtc = 9; EventType evt = 10;
  uint64 seq = 11; uint32 dialect = 12; int64 ingest_ts_ms = 13; bool late = 14; bool synthetic_heartbeat = 15;
}
```
Schema evolution: only add fields with new numbers; `schema_version` selects adapter version. Document in `docs/adr/`.

## 6. Gateway — `internal/gateway`
HTTP/2 over **TLS 1.3 with mTLS** (client cert per OEM cloud: oem-alpha/beta/gamma; CN → dialect). Endpoint `POST /v1/frames` accepting a length-prefixed batch of `Frame`. Checks: size limit, cert CN allowed, structural validity, **VIN validation** (§7.1), then publishes to `frames.raw` keyed by VIN with idempotent producer, `acks=all`, batching (linger 5–10 ms). **Back-pressure:** bounded internal queue; when full, respond `429` with `Retry-After` and increment a metric; non-critical frames (SAMPLES/HEARTBEAT) are shed before CRITICAL ones (priority queue with two lanes). Stateless; scales horizontally.

## 7. Integrity — `internal/integrity` (the "Velocity/Messiness" lever)
Consumes `frames.raw` (consumer group, partition-owned state), emits `events.canonical`.

### 7.1 VIN validation (`pkg/vin`)
17 chars, `[A-HJ-NPR-Z0-9]` (no I, O, Q). **ISO 3779 check digit** at position 9: transliterate letters (A=1…H=8, J=1…R=9, S=2…Z=9), weights `8 7 6 5 4 3 2 10 0 9 8 7 6 5 4 3 2`, sum mod 11, result 10 → `X`. Simulator generates valid VINs by computing this digit. Property test: generate→validate always true; flipping any single character (non-identity) fails validation for the large majority (report the measured rate).

### 7.2 DTC parsing (`pkg/dtc`)
Regex `^[PCBU][0-3][0-9A-F]{3}$`; classify system (P powertrain, C chassis, B body, U network) and generic vs manufacturer-specific (second char 0/2 = generic SAE, 1/3 = manufacturer). Invalid codes → quarantine in DLQ event with reason.

### 7.3 OEM adapters (`internal/integrity/adapters`)
Registry `map[(dialect,schema_version)] → Adapter` behind `RWMutex`/atomic pointer, **hot-registered at runtime** (admin endpoint `POST /admin/adapters` on the integrity metrics port, or file-watch of `infra/adapters/*.json`) with **zero downtime**: new Frames of an unknown `(dialect,version)` go to DLQ with `UNKNOWN_DIALECT`; registering an adapter triggers **replay of the DLQ for that dialect** (idempotent via dedup). Three built-in dialects:
| Dialect | Timestamp | Position | Speed | Odometer | DTC |
|---|---|---|---|---|---|
| alpha (1) | epoch ms | float degrees ×1e6 int | km/h | km ×10 (0.1 km) | strings |
| beta (2) | epoch **seconds** | microdegrees | **mph** ×10 | **miles** ×10 | strings |
| gamma (3) | epoch ms | **centi-degrees offset** from a per-vehicle base | km/h ×100 | metres | packed 16-bit codes |
An adapter must be a pure function `Frame → []CanonicalEvent`. Adapter panic or error → DLQ, never crash. Demonstrate in the demo/tests: mid-stream, introduce `beta schema_version 2` (e.g. speed unit change) and show zero downtime.

### 7.4 Exact de-duplication via interval sets (`pkg/dedup`)
Per vehicle keep a **sorted interval set of received seq ranges** with contiguous-prefix compaction (`contiguousUpTo uint64` + small slice of ranges above it, bounded at K=64 gaps; beyond K the oldest gap is declared *lost* and the prefix advances).
- Insert(range): fully covered → **DUPLICATE** (drop, count); partially overlapping → **CONFLICT** (flag, forward the non-overlapping part); otherwise new → merge adjacent ranges. O(log k), k ≤ 64.
- Gaps between ranges = **missing ticks** (late or lost). Ranges *inside* a frame = intentionally suppressed ticks (not missing).
- **Why not a Bloom filter:** a false positive silently drops a real event; the interval set is exact, O(log k), and ~constant memory. (ADR required.)
- Test against a reference model (`map[uint64]bool`) with randomised insert order, duplicates and overlaps.

### 7.5 Seq-gap-aware reordering and watermark
Per vehicle, release events **as soon as the contiguous prefix allows** (zero added latency in the common case). If a gap exists, hold later events up to **allowed lateness L=30 s of stream time** (configurable); then release anyway and mark `late=true` for events that later fill the gap. Per-vehicle watermark = max event ts seen − L. This is the unique piece: waiting only when a gap is *known*, because sequence ranges tell us.

### 7.6 Back-pressure & failure
Bounded in-memory queues between decode, dedup, emit. If downstream Kafka produce slows, stop polling (consumer pause) rather than buffering. Commit offsets only after emit (at-least-once) + idempotent downstream (dedup + deterministic alert ids) ⇒ **effectively-once**. Document the exactly-once-vs-at-least-once discussion.

### 7.7 Dead-letter queue
`events.dlq` records: reason ∈ {BAD_VIN, BAD_SCHEMA, UNKNOWN_DIALECT, ADAPTER_ERROR, BAD_DTC, CONFLICT}, original bytes, partition/offset. Metric per reason.

## 8. Brain — `internal/brain` (the core)
Consumes `events.canonical`. One goroutine owns each assigned partition's state (no locks on vehicle state). State per vehicle (~≤1 KB): last position/ts, segmentation state, current trip accumulators, baseline summary, open-alert flags.

### 8.1 Trip/stop segmentation FSM (`pkg/segment`)
States `PARKED → MOVING → STOPPED → MOVING … → PARKED` with hysteresis:
- PARKED→MOVING: speed ≥ 5 km/h for ≥ 10 s **or** displacement from park centroid > 50 m.
- MOVING→STOPPED: speed < 2 km/h for ≥ 120 s with ignition on.
- STOPPED→MOVING: speed ≥ 5 km/h for ≥ 10 s.
- Trip ends (→PARKED): ignition off, or STOPPED ≥ 5 min. Stops ≥ 5 min are recorded (centroid = running mean, geohash-7 + geohash-6).
GPS-jitter test: a parked vehicle with σ=12 m noise for 8 hours must produce **zero** trips.
(DP alternative for segmentation of noisy tracks is documented; FSM chosen for streaming O(1)/event.)

### 8.2 Geofence index (`pkg/geofence`, `pkg/geohash`)
Implement geohash encode/decode/neighbours. Each polygon is **pre-covered with geohash-7 cells**: cells fully inside → `INSIDE`; cells intersecting the boundary → `BOUNDARY` (needs exact point-in-polygon: ray casting); everything else outside. Lookup: encode ping → map lookup → O(1); exact test only for boundary cells. Report: lookups/sec vs naive scan with 1, 100, 1,000 polygons (benchmark).

### 8.3 Per-vehicle baseline (`internal/brain/domain/baseline.go`)
Built from the seeded history by a batch step and updated online: habitual **night cells** (geohash-6 counts over 30 days with exponential decay), home centroid (most frequent night cell), **EWMA daily distance** (α=0.2), 24-bin **active-hour histogram**, typical trip count. Cold start: load from Redis `base:{vin}`; unknown vehicles have a "learning" flag (no A1 alerts until ≥7 days of history).

### 8.4 Rules (strategy pattern; each rule is a `Rule` interface: `OnEvent`, `OnTick`, `OnLate`)
Thresholds as in §2. Night = 22:00–05:00 local (IST for all sim cities). Severity: A1 HIGH after 2 nights (watch state after 1 night, no alert), A2 HIGH (no-go) / MEDIUM (region), A3 HIGH, A4 MEDIUM→HIGH if not retracted within 30 min. Alert hygiene: **cool-down** (Redis `SET NX EX`) per `(vin, rule)` = 6 h simulated.
**Late-data retraction:** when late events arrive inside an alert's evidence window and invalidate it (A4 especially), emit an `Alert` update with status `RETRACTED` and reason; never silently delete.
**Static baseline detector** (for comparison, in `cmd/evaluator`): no per-vehicle baseline; fixed thresholds: any overnight >100 km from fleet depot, single ping outside region, silence >5 min, odometer mismatch >10%. This is the "evaluated against a baseline" requirement: report precision, recall, F1, decoy false-positive rate, median time-to-detect for both.

### 8.5 A5 convergence
Every 60 s stream time per tenant: bucket flagged vehicles by geohash-6; union-find over adjacent cells; clusters of ≥3 vehicles emit a cluster alert.

### 8.6 Fleet-wide Top-K (`pkg/sketch`)
Count-Min Sketch (w=2^14, d=4, conservative update) of per-vehicle anomaly-score increments + min-heap of size K=20 (candidate set verified by CMS estimate). Compare against an exact Redis ZSET in tests; report error. Exposes `GET /v1/alerts/top` data via Redis key `topk:{tenant}`.

### 8.7 Hot state and sinks
Redis: `veh:{vin}` hash (lat, lon, speed, ts, state, tenant); `cells:p{4,5,6}:{tenant}` hashes of geohash→count updated with HINCRBY on cell change (powers the map); `base:{vin}`; `alert:cool:{vin}:{rule}`; `ckpt:{topic}:{partition}`; `topk:{tenant}`.
ClickHouse: batched inserts (≥5,000 rows or 1 s). Postgres: trips, stops, alerts, alert_evidence (idempotent upserts by deterministic ids).
Alerts also published to `alerts.v1`.
**Checkpointing:** every 10 s per partition, snapshot partition state (Protobuf) to Redis with the committed offset; on restart restore, then resume from the offset. Chaos test: kill the brain mid-stream, restart, verify alert set unchanged (idempotent ids).

## 9. Data stores & schemas
### 9.1 Polyglot map + CAP/PACELC
| Store | Holds | Why | CAP / PACELC |
|---|---|---|---|
| Redpanda | frames, canonical events, alerts | durable partitioned log, replay | CP-ish (acks=all, RF3 prod); PC/EL |
| Redis | hot state, cell counts, cool-downs, rate limits, checkpoints | sub-ms reads, tiny working set | AP; PA/EL (stale reads ok) |
| ClickHouse | telemetry history | append-heavy columnar, DoubleDelta/Delta codecs | AP; PA/EL |
| PostgreSQL | tenants, fleets, vehicles, drivers, geofences, trips, stops, alerts, evidence, subscriptions, users, audit | ACID, RLS, FKs | **CP**; PC/EC |
| MinIO+Parquet | cold telemetry, labels, seed dataset | cheap, S3-compatible, cloud-agnostic | AP |
| (optional) pgvector | trip-signature embeddings for "similar incident" | only if time | CP |
Billing/subscription/access = CP. Raw telemetry = AP. Document trade-offs; **no MongoDB** (ADR: alert evidence = Postgres JSONB; Redis + ClickHouse are the non-relational stores with real jobs).

### 9.2 Postgres 3NF (migrations in `db/migrations/NNN_*.sql`)
`tenant(id, name, ...)`, `fleet(id, tenant_id→, name)`, `vehicle(id, fleet_id→, vin UNIQUE, oem_dialect, persona, make_model_year…)`, `driver(id, tenant_id→, display_name, …)`, `vehicle_assignment(vehicle_id→, driver_id→, valid_from, valid_to)`, `geofence(id, tenant_id→, kind ENUM[permitted_region,approved_site,no_go], name, geom GEOMETRY/GeoJSON)`, `trip(id, vehicle_id→, start_ts, end_ts, start_cell, end_cell, distance_m, odo_delta_m)`, `stop(id, trip_id→ NULLABLE, vehicle_id→, start_ts, end_ts, cell6, cell7, lat, lon, is_overnight)`, `alert(id, vehicle_id→, rule, severity, status, reason, first_event_ts, detected_at, resolved_at, latency_ms)`, `alert_evidence(alert_id→, evidence jsonb, version)`, `subscription(id, tenant_id→, plan, status, valid_to)`, `app_user(id, tenant_id→, email UNIQUE, password_hash, role)`, `audit_log(id, ts, tenant_id, user_id, action, resource_type, resource_id, detail jsonb, ip)` (append-only: revoke UPDATE/DELETE).
Deliberate denormalisation (document): `trip.start_cell/end_cell`, `stop.cell6` derived from lat/lon for index-friendly queries; `alert.latency_ms`.
**Row-level security** on all tenant-owned tables: policy `tenant_id = current_setting('app.tenant_id')::uuid`; API sets it per request in a transaction. Superuser role for migrations only.
**Indexes & the three optimisation exhibits** (capture `EXPLAIN (ANALYZE, BUFFERS)` before/after into `docs/sql-optimisation.md`, with ≥1M `trip` rows and ≥10M `stop`/`alert` rows if feasible):
1. Alert feed: open alerts for a tenant, newest first, keyset-paginated → partial index `ON alert(tenant_id, detected_at DESC, id DESC) WHERE status='OPEN'`.
2. Vehicle timeline: trips+stops for a vehicle in a date range → composite index `(vehicle_id, start_ts)`; remove ORM N+1 by single joined query.
3. Fleet summary (alerts by rule/day by tenant) → materialised view + refresh job.

### 9.3 ClickHouse
```sql
CREATE TABLE telemetry (
  tenant_id LowCardinality(String), vin FixedString(17), bucket UInt8 MATERIALIZED cityHash64(vin) % 64,
  ts DateTime64(3) CODEC(DoubleDelta, ZSTD), lat_e6 Int32 CODEC(Delta, ZSTD), lon_e6 Int32 CODEC(Delta, ZSTD),
  speed_kmh Float32 CODEC(Gorilla, ZSTD), odo_m Int64 CODEC(Delta, ZSTD), ignition UInt8, evt LowCardinality(String),
  dtc Array(LowCardinality(String)), seq UInt64, late UInt8
) ENGINE = MergeTree PARTITION BY toYYYYMM(ts) ORDER BY (tenant_id, bucket, vin, ts)
TTL toDateTime(ts) + INTERVAL 30 DAY;
```
Plus daily aggregate table via materialised view. Report compressed bytes/row.

### 9.4 Data lifecycle & cost estimate (document in solution doc)
Hot (Redis, now) → warm (ClickHouse, 30 d, reduced stream) → cold (Parquet on S3-compatible storage, 13 months). Provide a computed estimate: raw 8.6 TB/day → reduced (measured ratio) → compressed ClickHouse (measured bytes/row) → monthly storage at published S3-standard/IA prices (state the assumed prices and date).

## 10. API — `services/api` (FastAPI)
Versioned `/v1`. JSON errors RFC 7807 (`application/problem+json`). OpenAPI at `/openapi.json`, exported to `docs/openapi.json` in CI.
- `POST /auth/token` (demo users) → RS256 JWT with `sub, tenant_id, role, exp`. 
- `GET /v1/map/cells?bbox=&zoom=` → geohash-aggregated counts from Redis (precision by zoom: ≤6→p4, 7–9→p5, 10–12→p6, ≥13→individual vehicles within bbox, max 2,000, from Redis geo-index or ClickHouse).
- `GET /v1/vehicles?cursor=&limit=` (keyset); `GET /v1/vehicles/{vin}`; `GET /v1/vehicles/{vin}/timeline?from&to` (trips + stops + alerts in one query)
- `GET /v1/alerts?status=&severity=&cursor=&limit=` (keyset); `GET /v1/alerts/{id}` (+evidence); `GET /v1/alerts/stream` (SSE from `alerts.v1`, tenant-filtered); `GET /v1/alerts/top`
- `GET /v1/stats/fleet` (materialised view)
- `DELETE /v1/vehicles/{vin}/personal-data` (admin only): right-to-erasure — pseudonymise driver links, delete telemetry in ClickHouse (`ALTER TABLE … DELETE`), purge Redis keys, write audit row, return receipt.
- `GET /v1/audit` (auditor/admin).
- `/healthz`, `/readyz`, `/metrics`.
Rate limit: token bucket in Redis, 100 req/min/user default (config), `429` + `Retry-After`. Circuit breaker (e.g. `pybreaker` or hand-rolled) around ClickHouse calls with graceful degradation (map still serves from Redis). Target API p95 <200 ms, p99 <500 ms (measure with k6).
Security middleware: JWT verify, role check, tenant claim → `SET LOCAL app.tenant_id`, **audit every read of vehicle/trip/location data**, location masking.
**Location masking policy:** `analyst` sees full precision only for vehicles with an OPEN alert; otherwise positions are coarsened to geohash-6 centre; `auditor` never sees exact coordinates; `admin` sees all. Implemented server-side.

## 11. Web UI — `web/`
React + Vite + TS + MapLibre GL (OSM raster tiles are not allowed offline; use a plain dark style with no external tiles OR a free demo style — prefer an offline blank style with drawn geohash cells and city labels so the demo works without internet).
Screens: **Login** (tenant switch demo) · **Live map** (geohash cell choropleth zoomed out, vehicles zoomed in, alert markers) · **Alert feed** (live via SSE, severity badges, filters, keyset "load more") · **Alert detail / Vehicle page** with **trip timeline** (story form: "left depot 08:02 → stopped 40 min → drove 120 km → parked overnight at …"), baseline-vs-observed panel and **"Why was this flagged?"** evidence · **Fleet stats** (alerts by rule/day, top-K) · **Audit** (auditor). Show retracted alerts struck-through with the retraction reason (demo moment). Clean, readable, no clutter.

## 12. Security & compliance
OAuth2/OIDC-style JWT (RS256), RBAC (`admin`,`analyst`,`auditor`), tenant isolation in API **and** Postgres RLS; mTLS gateway (TLS 1.3); AES-256 at rest (documented: encrypted volumes in cloud; Postgres `pgcrypto` for any stored secrets; MinIO SSE); secrets via env/Docker secrets locally, **vault (HashiCorp/AWS SM) documented as the production swap**; OWASP Top-10 + API Top-10 checklist in `docs/security.md`; STRIDE table for ingestion path and public API (`docs/stride.md`, top-5 threats + controls); privacy: location masking, retention (ClickHouse TTL 30 d; trips/alerts per retention policy), erasure flow, DPDP/GDPR mapping, audit log for every data access and agent action. Declare Keycloak/real OIDC as production swap (ADR).

## 13. Observability
Prometheus metrics (names fixed so dashboards stay stable): `gateway_frames_total{result}`, `gateway_queue_depth`, `gateway_shed_total{lane}`, `integrity_events_total{result=ok|dup|late|dlq}`, `integrity_dlq_total{reason}`, `integrity_reorder_hold_seconds` (histogram), `brain_events_total`, `brain_alerts_total{rule,severity}`, `brain_alert_latency_seconds` (histogram, event→alert), `brain_state_vehicles`, `brain_checkpoint_age_seconds`, `consumer_lag{topic,group,partition}`, `e2e_ingest_to_hotstate_seconds`, `sim_events_total{mode}`, `sim_bytes_total{mode}`, `api_request_seconds` (histogram by route). Grafana dashboard JSON provisioned from `infra/grafana/dashboards/sentinel.json`: throughput, consumer lag, error/DLQ rate, latency percentiles, alert latency, reduction ratio. Structured JSON logs with `trace_id`. OpenTelemetry tracing = stretch. Troubleshooting walk-through doc: `docs/troubleshooting.md` (latency spike → Grafana panel → lag per partition → structured log by trace_id → pprof).

## 14. Testing, load, chaos — evidence goes in `/evidence`
| Type | What | Tools |
|---|---|---|
| Unit | codec round-trip & error bound, VIN, DTC, dedup vs reference model, segmentation (known tracks + jitter), geofence (vs naive), CMS vs exact, rules, adapters | `go test -race -cover`, `testing/quick`, fuzz; pytest (API) |
| Integration | real Redpanda/Redis/Postgres/ClickHouse via Testcontainers (`-tags=integration`) | testcontainers-go |
| Contract | frame/event protobuf compatibility (`buf breaking`), API OpenAPI schema tests (schemathesis or pytest) | buf, pytest |
| Acceptance (BDD) | Gherkin scenarios for A1–A4 + decoys + retraction + tenant isolation + erasure | godog (Go) and/or behave (Python) |
| Performance | **scaled** load: simulator in raw mode → gateway → integrity → brain at 10k, 25k, 50k, 100k ev/s *as far as hardware allows*, record throughput, consumer lag, CPU/RAM, p95/p99; simulator-only generation benchmark at 100k vehicles (sink=discard) to prove generation ≥100k ev/s; per-stage microbenchmarks; k6 on API (p95/p99); one 20-min soak at reduced scale | k6, go bench, Grafana |
| Security | Semgrep, Trivy fs+image, SBOM, OWASP ZAP baseline against API, dependency audit | CI |
| Compliance & chaos | audit-trail test; erasure test; kill brain & redpanda container mid-stream → prove recovery (no lost alerts, no duplicates) | script in `tests/chaos/` |
**Honest-reporting rule:** every benchmark records hardware, config, duration, and raw numbers. Extrapolation = per-partition rate × partitions, clearly labelled as estimate, with the single-machine limiting resource named.

## 15. DevOps
`infra/docker/<service>.Dockerfile` (multi-stage; Go: `golang:1.24` builder → `gcr.io/distroless/static`; non-root; `CGO_ENABLED=0`; BuildKit cache mounts for `go mod`/build cache), compose `app` profile (services depend on healthy infra; env from `.env`), **GitHub Actions** (`.github/workflows/ci.yml`: build, vet, lint, tests+coverage, integration, Semgrep, Trivy, SBOM, image build+push to GHCR with layer cache), `infra/k8s/` plain manifests (Deployments with replicas/probes/resources, HPA, Secrets refs, NetworkPolicy) and a minimal Helm chart if time, `infra/terraform/` for **one** cloud (single VM + security group + user-data that installs Docker and runs `docker compose --profile app up` pulling GHCR images) with variables so provider swap is a module change. Cloud-agnostic claim: identical images + compose/K8s manifests; only the Terraform provider module differs; local MinIO ≡ S3 API. 

## 16. Repository & documentation deliverables
`README.md` (problem, architecture image, quick start for Windows+Linux, env vars, test commands, known issues), `docs/`: `architecture.md` (+Mermaid C4 L1/L2, data-flow with per-hop latency), `er-diagram.md`, `adr/0001..0005`, `algorithms.md` (pseudocode, complexity, measured runtime), `sql-optimisation.md`, `stride.md`, `security.md`, `troubleshooting.md`, `FEATURES.md`, `DECISIONS.md`, `ai-and-oss-declaration.md` (Copilot used for code generation; OSS list; data is synthetic). `evidence/`: coverage, load results, Grafana screenshots, scan reports. Final tag `v1.0-submission`.

ADRs (3–5, format Context → Options → Decision → Consequences): (1) Redpanda/Kafka-API log vs RabbitMQ, partition by VIN; (2) polyglot persistence & no MongoDB (+CAP/PACELC); (3) interval-set exact dedup vs Bloom; (4) edge reduction with sequence-range framing; (5) auth: self-issued JWT now, OIDC/Keycloak in production.

## 17. Priorities and cut lines
P0: simulator(+labels), edge, gateway, integrity, brain (A1–A4 + retraction), sinks, API (auth, RLS, keyset, map), UI (map, alerts, evidence), compose.
P1: evaluator (baseline vs adaptive), unit+integration tests, scaled load + Grafana, CI+scans, ER/ADRs, SQL optimisation, mTLS, erasure, audit.
P2 (cut first): agent, pgvector, A5, K8s/Helm, Terraform (minimal), OTel, BDD suite breadth.

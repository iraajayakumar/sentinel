# Stage 03 — The stream brain (the core)

Read `.github/copilot-instructions.md` and SPEC §2, §8, §13. Stages 00–02 exist and `events.canonical` is flowing.

## Tasks
1. `pkg/segment`: trip/stop segmentation FSM with the hysteresis parameters in SPEC §8.1; table-driven tests on hand-built tracks; **jitter test** (parked 8 h at σ=12 m → zero trips); streaming O(1) per event; benchmark.
2. `pkg/geofence`: polygon → geohash-7 cell covering (INSIDE vs BOUNDARY cells) + exact ray-casting for boundary cells; index supports many polygons per tenant; **benchmark vs naive scan** at 1/100/1,000 polygons, results into `docs/algorithms.md`. Load geofences from `infra/seed/geofences.json` (create it: permitted region polygon covering the five city clusters + corridors, approved depots, no-go zones near each city).
3. `internal/brain` (hexagonal): consumer group on `events.canonical`; **one goroutine owns each partition's state**; per-vehicle state ≤ ~1 KB; stream-time per partition (SPEC §1.3) with a ticker producing `OnTick`.
4. **Baseline** (SPEC §8.3): night-cell counts with exponential decay, home centroid, EWMA daily distance, active-hour histogram, learning flag. Loader from Redis `base:{vin}` (Stage 04 fills it; for now allow an in-memory/file loader from `data/baselines.jsonl` which the simulator can emit for the seed cohort).
5. **Rules** as a `Rule` interface (Strategy): A1 gone-to-ground, A2 region/no-go breach with hysteresis, A3 odometer tamper (speed-gated GPS distance), A4 went-dark. Thresholds exactly per SPEC §2/§8.4. Each rule produces evidence JSON (timeline points, baseline vs observed, counters) and a human-readable `reason`.
6. **Late-data retraction**: `OnLate` path; A4 alert RETRACTED when buffered events prove the vehicle parked normally; alert updates are new versions with status transitions (OPEN→CONFIRMED/RETRACTED/RESOLVED); never delete.
7. **Alert hygiene**: deterministic alert id = hash(vin, rule, window_start); cool-down per `(vin,rule)` using an in-process cache now and Redis `SET NX EX` later (behind a port).
8. **Top-K** via `pkg/sketch` + heap fed by anomaly-score increments; expose current top-K via a port. A5 convergence via union-find over adjacent geohash-6 cells (mark P2: implement only after everything else works).
9. **Checkpointing** behind a `StateStore` port: snapshot per-partition state every 10 s with the committed offset (file-backed adapter now, Redis adapter in Stage 04); on restart restore + resume. Test: kill/restore yields identical alert set (idempotent ids).
10. **Ports & sinks (adapters, stub-first):** `AlertSink`, `TripSink`, `HotStateSink`, `TelemetrySink`; this stage provide a **log/JSONL adapter** for each plus the Kafka `alerts.v1` publisher. Real Redis/Postgres/ClickHouse adapters come in Stage 04.
11. `cmd/evaluator`: reads `labels.jsonl` + alerts (JSONL or `alerts.v1`) and computes **precision, recall, F1, decoy false-positive rate, median time-to-detect** for (a) the adaptive detector and (b) the **static-threshold baseline detector** (SPEC §8.4), writing `evidence/detector-eval.md`. Implement the static baseline as its own `Rule` set so both run on the same stream.
12. Metrics per SPEC §13 (`brain_*`) and `/metrics` on :9103; `brain_alert_latency_seconds` measured from the triggering event's ingest time to alert emission.
13. Tests: rule unit tests with hand-built scenarios (true case + decoy for each rule), retraction test, determinism, `go test -race`; an integration test replaying a seeded cohort and asserting the evaluator's precision/recall exceed documented thresholds (record the real numbers; the adaptive detector must beat the static baseline on decoy false-positive rate).
14. Update FEATURES (F-07…F-11, F-15, F-18), `docs/algorithms.md`, ADR 0002 draft notes. Commit often.

## Thin-slice order
One vehicle doing each anomaly → alert appears in JSONL. Then the demo cohort. Then the full seeded fleet.

## Done when
In `--mode demo`, each scripted anomaly yields an alert within the expected time and each decoy does not (retraction for the tunnel case); `evidence/detector-eval.md` exists with real numbers; tests pass with `-race`.

## Do not
Lock per-vehicle state with mutexes; read ground-truth labels inside the detector; use wall-clock time inside rules (use event/stream time).

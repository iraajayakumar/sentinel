# Stage 01 — Fleet simulator and edge agent

Read `.github/copilot-instructions.md` and SPEC §0–§2, §4, §5. Stage 00 libraries (`pkg/*`) already exist; reuse them.

## Tasks
1. `internal/sim`: **fleet generator** (deterministic from `SIM_SEED`): 100,000 vehicles across the three tenants with exact shares/dialects from SPEC §1, valid VINs (`pkg/vin`), personas with home/work/depot placement around the five city clusters, driving style parameters. Compact struct-of-arrays or tight structs — memory for 100k vehicles must stay under ~150 MB.
2. `internal/sim`: **per-vehicle behaviour state machine** (parked → drive → stop → drive → parked) following persona schedules (SPEC §1.1) along waypoint paths with speed profiles; GPS noise model (σ=4 m, urban σ=12 m with 2% spikes), odometer with 0.2% scale error, heading, SoC/fuel drain, rare DTC faults and harsh-braking events. Parked vehicles still emit 1 Hz raw events with jitter.
3. **Sharded execution:** vehicles partitioned into shards, one goroutine per shard (NOT per vehicle), each advancing sim-time ticks. A `SimClock` with speedup S (use `internal/clock`). Provide `Step(tick)` that produces events for a shard without per-event heap allocations.
4. **Anomaly and decoy injector** (SPEC §2): A1–A4 true cases and their decoys, A5 optional. Prevalence 0.5% anomalies / 2% decoys per sim-day. Write ground truth to `labels.jsonl`. Include the **scripted demo cohort** (e.g. 40 vehicles) with a timeline so each anomaly and each decoy (including the tunnel/late-upload case) occurs within a few real minutes under `--mode demo`.
5. **Network chaos layer** between edge and output: duplicates (1–3%), out-of-order delivery (reorder window up to 20 s), delayed bursts, dropout bursts with buffered late upload, 3× burst at shift start. All parameters configurable and seeded.
6. `internal/edge`: the **edge agent** exactly per SPEC §4: dead-band filter, safety bypass, iterative Douglas–Peucker, heartbeat mode, delta/varint packing via `pkg/codec`, **sequence-range framing** (seq increments every tick including suppressed ticks). Also a **reconstructor** that decodes frames back to samples.
7. `cmd/simulator` CLI (stdlib `flag` or `cobra`-free): subcommands `seed`, `live`, `bench`. Flags: `--vehicles`, `--mode load|demo`, `--output raw|reduced|both`, `--sink discard|stdout|file|http`, `--speedup`, `--seed`, `--labels`. For now implement sinks `discard`, `file` (length-prefixed Protobuf Frames) and a **stats printer**. (HTTP/gateway sink comes in Stage 02; Parquet/DB seeding in Stage 04.)
8. **Measurement harness** (`simulator bench`): run the fleet for N sim-minutes and print a table: raw bytes (JSON ≈1KB/event and Protobuf), reduced bytes, **reduction ratio overall / parked cohort / moving cohort**, max reconstruction position error vs ε, **safety events generated vs delivered (must be 100%)**, generation throughput events/sec on this machine, peak RSS. Save the output to `evidence/sim-reduction.md`.
9. Tests: persona realism (fraction parked 75–85% at midday), determinism (same seed → same output hash), edge round-trip within ε, safety-bypass 100%, DP vs brute-force reference on random polylines, chaos layer statistics within tolerance. ≥80% coverage on `internal/edge` and `pkg/codec`.
10. Update `docs/FEATURES.md` (F-01, F-02), `docs/algorithms.md` (DP, delta-of-delta, seq-range framing with pseudocode/complexity/measured), `docs/DECISIONS.md`. Commit in small conventional commits.

## Thin-slice order
First make 10 vehicles produce frames end-to-end (generate → edge → decode → compare), THEN scale to 100,000 and optimise.

## Done when
`go run ./cmd/simulator bench --vehicles 100000 --mode load --sink discard` runs, prints the table, generation throughput ≥100,000 events/s on this machine (if not, report the real number and the bottleneck, do not fake), tests pass.

## Do not
Use a goroutine per vehicle; use `encoding/json` on the hot path; allocate per event; fake any measurement.

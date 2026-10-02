# Running decisions log (one line each; promote important ones to docs/adr/)
Format: `YYYY-MM-DD | decision | reason`
- 2026-10-02 | Redpanda instead of Apache Kafka | Kafka API compatible, ~1/3 memory; dev machine has 8 GB RAM
- 2026-10-02 | Interval-set dedup instead of bitmap/Bloom | edge frames carry seq *ranges*; exact; gap detection for free
- 2026-10-02 | No MongoDB | no workload justifies it; alert evidence in Postgres JSONB
- 2026-10-02 | Assign Metro vehicles to delivery and CityRide vehicles to rental; distribute personal personas inside Northstar | SPEC persona shares total 100% before tenant-qualified delivery/rental shares; tenant assignment keeps dialect quotas exact and avoids inventing unclassified vehicles
- 2026-10-02 | Compress the two-night A1 condition in the scripted demo timeline | Demo must show every rule/decoy within minutes; synthetic history remains evaluator-labelled and production detection thresholds are unchanged
- 2026-10-02 | Use franz-go as the Kafka protocol client | Pure Go client supports idempotent producers and bounded manual-commit consumers without a C toolchain
- 2026-10-02 | Add speed_value, ignition, and sample_seq to Frame using new field numbers | Integrity needs lossless speed/ignition inputs and exact per-retained-sample sequence attribution for dialect normalization and overlap filtering
- 2026-10-02 | Replay durable UNKNOWN_DIALECT DLQ entries by rescanning retained DLQ records on adapter registration | Keeps unknown-frame recovery available across process restarts; deterministic sequence dedup makes repeated scans idempotent
- 2026-10-02 | Use bounded in-process channels in cmd/demo while retaining Kafka in stage 02 | The broker endpoint is reachable, but the single-binary demo does not yet own a verified frames.raw consumer-to-events.canonical lifecycle

# Running decisions log (one line each; promote important ones to docs/adr/)
Format: `YYYY-MM-DD | decision | reason`
- 2026-10-02 | Redpanda instead of Apache Kafka | Kafka API compatible, ~1/3 memory; dev machine has 8 GB RAM
- 2026-10-02 | Interval-set dedup instead of bitmap/Bloom | edge frames carry seq *ranges*; exact; gap detection for free
- 2026-10-02 | No MongoDB | no workload justifies it; alert evidence in Postgres JSONB

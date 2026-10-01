# Simulator and Edge Reduction Evidence

Date: 2026-10-02  
Command: `go run ./cmd/simulator bench --vehicles 100000 --mode load --sink discard`  
Platform: Windows/amd64, 8 logical CPUs; 12th Gen Intel Core i3-1215U; 7.9 GB host RAM.  
Measured generation window: 60 simulated seconds, 6,000,000 events, 3.527 s wall time. No C compiler or race instrumentation was used.

| Metric | Measurement |
|---|---:|
| Raw JSON bytes (actual manual JSON encoding) | 1,332,309,762 |
| Raw canonical Protobuf bytes | 337,428,468 |
| Reduced length-prefixed Frame bytes | 20,105,016 |
| Reduction vs raw JSON | 98.49% |
| Reduction vs raw Protobuf | 94.04% |
| Parked reduction vs JSON / Protobuf | 99.45% / 97.78% |
| Moving reduction vs JSON / Protobuf | 95.07% / 81.80% |
| Safety events generated / delivered | 21,933 / 21,933 (100%) |
| Generation throughput | 1,701,194 events/s |
| Estimated retained fleet + edge state | 68,800,000 bytes (688 bytes/vehicle) |
| Process peak working set | 315,981,824 bytes |
| Maximum reconstruction position error | 10.000 m at ε=10 m |

The simulator's actual raw JSON encoding averaged about 222 bytes/event; this is the measured project schema encoding, not the SPEC's approximate 1 KB planning estimate. The retained-state estimate counts each compact vehicle struct, each edge-agent value, and its configured sample window; it excludes Go allocator metadata, shard event buffers, and runtime overhead. Peak working set includes those runtime and process costs.

Coverage: `internal/edge` 88.6% and `internal/sim` 88.2% in the final `go test ./... -cover` run; `pkg/codec` coverage is 88.3%. The iterative Douglas–Peucker microbenchmark on 120 points measured 33,687 ns/op, 5,248 B/op, 3 allocs/op. The generator run uses seeded synthetic data only.

Live worker smoke: an accelerated 40-vehicle demo run completed 432,000 simulated ticks across persistent shard workers, wrote 40 evaluator labels, and delivered all 23 generated safety frames. This smoke used `--speedup 10800` to keep validation short; it is not a load or latency claim.

Limitations: this evidence is simulator-only; it does not measure gateway/integrity/brain throughput, actual Kafka/Redpanda transport, Parquet/DB seeding, or detector precision/recall. Scripted A1 is time-compressed for the demo, and the event-level late-upload marker is not a detector retraction test.
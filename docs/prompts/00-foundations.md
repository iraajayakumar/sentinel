# Stage 00 — Foundations and shared libraries

Read `.github/copilot-instructions.md` and ALL of `docs/SPEC.md` first. We are building Sentinel. This stage creates the shared, dependency-free building blocks every service uses. Do NOT build services yet.

## Tasks
1. Verify the toolchain builds: `go vet ./...` on the empty module. Add a `tools.go`/Makefile-free approach; use `scripts/dev.ps1` only.
2. Protobuf: create `buf.yaml`, `buf.gen.yaml` and `proto/{frame,event,alert}.proto` per SPEC §5 (package `sentinel.v1`, go_package `github.com/iraajayakumar/sentinel/gen/sentinelv1`). Generate Go code into `gen/sentinelv1` with `buf generate` (document the command in the README). Add `buf lint` and `buf breaking` config.
3. Implement these pure libraries under `pkg/`, each with doc comments (problem, approach, time/space complexity), table-driven tests, and a benchmark where noted:
   - `pkg/vin`: validate/generate VINs with the ISO 3779 check digit (SPEC §7.1). Property test: generate→validate always true. Measure single-char-flip detection rate in a test and log it.
   - `pkg/dtc`: parse/classify OBD-II codes (SPEC §7.2) with the regex; fuzz test.
   - `pkg/geohash`: encode/decode/neighbours/bbox-cover for precisions 1–9, integer-based fast path (no allocations in encode). Benchmark. Tests vs known reference vectors (e.g. (57.64911, 10.40744) → `u4pruydqqvj`).
   - `pkg/codec`: zigzag+varint, delta and delta-of-delta encoders/decoders for int64 series; microdegree conversion helpers; frame pack/unpack helpers. `testing/quick` round-trip properties (decode(encode(x)) == x), fuzz tests for malformed input (must return error, never panic).
   - `pkg/dedup`: the **sequence-range interval set** exactly as in SPEC §7.4 (Insert returns DUPLICATE / NEW / CONFLICT + the novel sub-ranges; Gaps() returns missing ranges; contiguous-prefix compaction; max K gaps). Test against a reference model `map[uint64]bool` with 1M randomised operations (duplicates, overlaps, shuffled order). Benchmark.
   - `pkg/geo`: haversine distance, point-in-polygon (ray casting), small helpers.
   - `pkg/sketch`: Count-Min Sketch (conservative update) and a fixed-size min-heap top-K. Test estimate error against an exact map on a Zipf-distributed stream; log the error.
4. Add `internal/clock`: a `Clock` interface with `Now()`, a real clock and a controllable simulated clock (needed later).
5. Update `scripts/dev.ps1 test`, run `go vet ./... && go test ./... -race -cover`, and report coverage for `pkg/`. Target ≥85%.
6. Update `docs/FEATURES.md` statuses for F-04 (library part) and add `docs/algorithms.md` with a section per library (problem, algorithm, pseudocode, complexity, benchmark results copied from `go test -bench`).
7. Commit in small conventional commits (e.g. `feat(pkg/vin): ...`).

## Done when
`go vet ./... && go test ./... -race` pass; `buf lint` passes; benchmarks recorded in docs/algorithms.md.

## Do not
Add any service, Docker image, or third-party library beyond `google.golang.org/protobuf`. Do not use `encoding/json` in `pkg/`.

Finish with a summary: what exists, how to run tests, anything left out.

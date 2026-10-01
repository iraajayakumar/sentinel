# Shared Algorithms

This document records the foundation libraries' approach, complexity, and local benchmark evidence. Measurements: Windows/amd64, Go 1.27.0, 12th Gen Intel Core i3-1215U. Regenerate with `go test ./pkg/... -run '^$' -bench . -benchmem`.

## VIN (`pkg/vin`)
Problem: validate identifiers and synthesize valid VINs without external data. Approach: validate the permitted 17-character alphabet, transliterate by ISO 3779, then compare the weighted modulo-11 check digit; generation deterministically fills the other positions and computes position 9.

```text
validate(vin): reject wrong length or illegal character; weighted_sum = sum(transliterate(c[i]) * weight[i]); compare position 9 with weighted_sum mod 11 (10 maps to X)
```

Complexity: O(17) time, O(1) auxiliary space. Property testing: 10,000 generated VINs; all 10,000 distinct single-character substitutions were detected.

Benchmark: `BenchmarkValidate` 54.80 ns/op, 0 B/op, 0 allocs/op.

## DTC (`pkg/dtc`)
Problem: reject malformed OBD-II codes and classify valid codes. Approach: validate the system nibble, category digit, and three hexadecimal suffix digits; category 0/2 is generic SAE and 1/3 manufacturer-specific.

```text
parse(code): require 5 uppercase bytes; require system in P/C/B/U, category in 0..3, suffix in 0..9/A..F; return system and category classification
```

Complexity: O(1) time and O(1) space.

Benchmark: `BenchmarkParse` 5.275 ns/op, 0 B/op, 0 allocs/op.

## Geohash (`pkg/geohash`)
Problem: map coordinates to stable spatial buckets and query their rectangular cells. Approach: interleave longitude/latitude binary subdivisions into five-bit base32 characters; decode reverses the subdivision, neighbors re-encode adjacent centers, and bbox cover enumerates cell centers.

```text
encode(point, p): bisect longitude then latitude repeatedly; append each five interleaved bits as one base32 digit
decode(hash): replay each digit bit to narrow longitude/latitude bounds
```

Complexity: encode/decode O(p) time and O(1) auxiliary space (`EncodeTo` reuses output); neighbors O(p) time per neighbor; bbox cover O(c*p) for c covered cells.

Benchmark: `BenchmarkEncodeTo` 109.9 ns/op, 0 B/op, 0 allocs/op.

## Codec (`pkg/codec`)
Problem: compact signed telemetry deltas with exact lossless reconstruction and reject malformed payloads. Approach: zigzag maps signed values to unsigned integers, base-128 varint writes seven data bits per byte, first differences encode series, second differences encode timestamp deltas, and sample packing uses timestamp delta-of-delta plus coordinate/odometer deltas.

```text
for each value: delta = value - previous; append zigzag_varint(delta); previous = value
for each sample: append(timestamp_delta - previous_timestamp_delta, lat_delta, lon_delta, odo_delta)
```

Complexity: O(n) time and O(n) encoded/output space; varint decode is bounded to 10 bytes and O(1) space.

Benchmark: `BenchmarkPackSamples` 95.28 ns/op, 56 B/op, 3 allocs/op.

## Sequence Interval Set (`pkg/dedup`)
Problem: exact deduplication of inclusive sequence ranges while bounding per-vehicle gap state. Approach: retain a contiguous prefix and sorted disjoint intervals; compute uncovered subranges before merging; compact adjacent prefix ranges; when interval count exceeds K, declare the oldest gap lost and advance the prefix.

```text
insert([a,b]): clip prefix; subtract existing intervals to produce novel ranges; if none duplicate; merge ranges; compact prefix; if gaps exceed K advance prefix through oldest range
```

Complexity: O(k log k) worst-case with the sorted-slice merge in this implementation, where k <= K+1; O(K) state. The reference-model test executes 1,000,000 deterministic randomized inserts.

Benchmark: `BenchmarkInsert` 12,040 ns/op, 12,816 B/op, 157 allocs/op for building the benchmark's 32 disjoint intervals. The 1,000,000-operation reference test passes in approximately 1.1 s.

## Geometry (`pkg/geo`)
Problem: measure point distance and test geofence polygon membership without dependencies. Approach: haversine great-circle distance and ray casting with an explicit edge check.

```text
point_in_polygon(p): for every edge, return inside if p is on edge; toggle inside when a horizontal ray crosses the edge
```

Complexity: haversine O(1) time/space; polygon membership O(n) time and O(1) auxiliary space.

Benchmark: `BenchmarkHaversineMeters` 128.3 ns/op, 0 B/op, 0 allocs/op.

## Count-Min and Top-K (`pkg/sketch`)
Problem: estimate vehicle anomaly-score counts and maintain a bounded heavy-hitter set. Approach: independently seeded hashes map each key to one counter per row; conservative update increments only counters at the current minimum; a min-heap maintains the K highest estimated candidates.

```text
update(key, n): find minimum row counter; add n only to counters equal to that minimum
top_k(key): update sketch; update existing heap member or replace the minimum when the new estimate is larger
```

Complexity: sketch update/estimate O(d*|key|) time, O(w*d) space; candidate heap storage O(K). Top-K update is O(d*|key| + K*(d*|key|+log K)) because candidate estimates are refreshed after every sketch update to account for collisions.

Benchmark: `BenchmarkCountMinUpdate` 159.4 ns/op, 0 B/op, 0 allocs/op. On a 200,000-update Zipf stream with 1,000 distinct keys, mean and maximum relative estimate error were both 0.0000 at width 16,384 and depth 4.

## Clock (`internal/clock`)
Problem: make event-time-dependent logic deterministic in tests and replay. Approach: expose one `Now()` interface implemented by wall-clock and lock-protected simulated clocks.

Complexity: real clock O(1); simulated read/update O(1), with O(1) state.
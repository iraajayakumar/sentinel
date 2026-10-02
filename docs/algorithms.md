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

Gamma transports DTCs as network-order 16-bit values: two system bits, two category bits, and a 12-bit hexadecimal suffix. `pkg/dtc.Pack` and `Unpack` validate the same SAE grammar while converting in O(n) time and O(n) output space for n codes; round-trip tests cover all four systems and both generic/manufacturer categories.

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

## Edge simplification and framing (`internal/edge`)
Problem: reduce the 1 Hz edge stream without losing shape-defining positions, safety events, or the distinction between suppressed and lost ticks. Approach: compare each tick with the last retained sample; flush critical events immediately; simplify moving windows with iterative Douglas–Peucker; send unchanged parked state as a 60-second heartbeat. Every emitted frame carries the inclusive sequence interval since the previous frame, including suppressed ticks.

```text
push(tick): seq += 1
	if safety(tick): flush pending through seq-1; emit CRITICAL [seq,seq]; reset window
	else if unchanged_parked: emit HEARTBEAT [window_start,seq] every 60 ticks
	else if deadband(tick): append tick to pending
	if moving_window_age == 10: simplify pending; emit SAMPLES [window_start,seq]; reset window
```

Complexity: dead-band O(1) per tick; iterative Douglas–Peucker O(n log n) average and O(n²) worst for n buffered points, O(n) auxiliary space; frame packing O(n) time and space. Reconstruction interpolates retained samples in O(n+m) time and O(m) output space for n retained points and m requested timestamps.

Benchmark: `BenchmarkSimplify` on 120 points measured 33,687 ns/op, 5,248 B/op, 3 allocs/op (Windows/amd64, 12th Gen Intel Core i3-1215U). The 100k-vehicle run measured 10.000 m maximum simplification error at ε=10 m and delivered all 21,933 generated safety events.

## Delta-of-delta and sequence ranges (`pkg/codec`, `internal/edge`)
Problem: compact monotonically sampled telemetry and make intentional edge suppression observable to downstream integrity checks. Approach: encode timestamp first-differences as second differences; encode latitude, longitude, and odometer as first differences; zigzag signed deltas and write seven-bit base-128 varints. Sequence numbers advance on every source tick and each frame records the contiguous inclusive tick range it represents.

```text
previous_ts = previous_delta = 0
for sample:
	delta = sample.ts - previous_ts
	append_varint(zigzag(delta - previous_delta))
	append_varint(zigzag(sample.lat - previous_lat))
	append_varint(zigzag(sample.lon - previous_lon))
	append_varint(zigzag(sample.odo - previous_odo))
	previous_ts, previous_delta = sample.ts, delta
```

Complexity: O(n) time and encoded space for n retained samples; sequence-range bookkeeping is O(1) per tick. A downstream gap between frame ranges is missing data; ticks inside a range were intentionally suppressed or represented by the frame.

Measured 60 simulated seconds at 100,000 vehicles: 6,000,000 source events, 1,332,309,762 actual bytes from the raw JSON encoder, 337,428,468 raw canonical Protobuf bytes, and 20,105,016 reduced length-prefixed Frame bytes. The measurements and hardware context are recorded in `evidence/sim-reduction.md`.

Each retained sample also carries its exact source sequence in `Frame.sample_seq`. This prevents the cloud from guessing which retained point is novel when a sequence range partially overlaps an earlier frame. `seq_start..seq_end` still describes all ticks covered by the frame, including intentionally suppressed ticks; `sample_seq` attributes only the positions actually packed.

## Gap-aware Integrity reorder (`internal/integrity/domain`)
Problem: preserve per-vehicle source sequence order without adding latency when Frames arrive contiguously. Approach: the exact interval set first advances the received-coverage prefix (a Frame range includes suppressed ticks); only retained events inside newly received subranges enter a per-vehicle pending slice. The slice is sorted by exact `sample_seq`, released through the contiguous prefix immediately, or released after the known gap reaches the configured stream-time lateness. Any later event behind the released sequence is marked `late`.

```text
on_frame(frame):
	result, novel = intervals.insert(frame.seq_start, frame.seq_end)
	if result == DUPLICATE: drop
	events = normalize(frame).filter(event.seq in novel)
	pending += events
	sort pending by event.seq
	release pending through intervals.contiguous_up_to
	if a known gap has lasted L: release remaining pending
```

Complexity: range insertion is O(k log k + k) in the current sorted-slice implementation for at most k=64 gaps; ordering is O(p log p) for p events held behind a known gap. Space is O(k+p), with worker queues bounded by configuration. Unit tests cover immediate release, range suppression, partial overlaps, timeout release, and late arrival; hold duration is recorded in `integrity_reorder_hold_seconds`.

## Gateway bounded priority queue (`internal/gateway/domain`)
Problem: prevent normal telemetry from consuming all ingress queue capacity while keeping critical frames ahead of ordinary frames. Approach: bound total depth, cap the normal lane below that total, evict the oldest queued normal frame when a critical enqueue hits total capacity, and dequeue critical frames first. If the queue contains only critical frames at capacity, return full so HTTP ingress responds `429` with `Retry-After`.

Complexity: enqueue/dequeue are O(1) time and O(capacity) space. The gateway handler tests cover priority, normal shedding, and full-queue rejection.
# ADR 0003: Exact Sequence-Range Deduplication
- Status: Accepted
- Date: 2026-10-02

## Context
Edge Frames represent inclusive ranges of source ticks, including ticks suppressed by the dead-band filter. Integrity must distinguish intentional suppression from lost ranges and must not silently discard a real event.

## Options considered
1. Bloom filter for compact approximate duplicate detection.
2. Per-sequence bitmap with a fixed retention window.
3. Sorted exact intervals above a compacted contiguous prefix.

## Decision
Use `pkg/dedup`'s exact interval set, capped at 64 out-of-order gaps. Fully covered ranges are duplicates; partial overlap is a conflict and returns only uncovered ranges. When the gap cap is exceeded, advance the prefix through the oldest known range and declare the preceding gap lost. `Frame.sample_seq` identifies which packed events belong to uncovered ranges.

## Consequences (positive / negative / follow-ups)
There are no probabilistic false positives, and the same structure exposes missing ranges for reordering. A sorted slice costs O(k) movement in the worst case, bounded by k=64. The deterministic randomized reference-model test compares inserts with a per-sequence map.
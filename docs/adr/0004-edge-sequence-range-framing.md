# ADR 0004: Edge Reduction with Sequence-Range Framing
- Status: Accepted
- Date: 2026-10-02

## Context
The simulator emits one source tick per vehicle per second, but dead-band filtering, Douglas-Peucker simplification, and parked heartbeats intentionally suppress many ticks. The cloud must still detect missing transport ranges and normalize packed OEM units.

## Options considered
1. Forward every source tick and rely on transport compression.
2. Reduce at the edge without retaining source sequence coverage.
3. Reduce at the edge and attach inclusive coverage plus exact retained-sample sequence IDs.

## Decision
Keep the current edge reduction pipeline. Increment sequence on every source tick, attach inclusive `seq_start..seq_end` coverage to each Frame, and add `sample_seq` aligned to packed retained samples. Additive Frame fields `speed_value`, `ignition`, and `packed_dtc` preserve normalization inputs. Dialect adapters convert alpha 0.1-km odometer units, beta seconds/mph/miles units, and gamma centidegree offsets/scaled speed/16-bit DTC codes to canonical units.

## Consequences (positive / negative / follow-ups)
The interval set can treat covered but absent ticks as intentional suppression and can forward only truly novel packed samples on conflicts. The additive Protobuf fields use new numbers and remain backward-readable by old Protobuf decoders, but mixed deployments must upgrade Integrity before enabling Frames that require the new fields. Beta epoch-second timestamps have one-second wire precision; sub-second beta telemetry would require a higher-resolution schema representation.
# ADR 0001: Kafka-Compatible Log Partitioned by VIN
- Status: Accepted
- Date: 2026-10-02

## Context
Sentinel needs durable replayable topics for Frames, canonical events, dead letters, and alerts. The development host is memory constrained, while production requires Kafka-compatible semantics and per-vehicle ordering.

## Options considered
1. Apache Kafka with its standard broker footprint.
2. Redpanda exposing the Kafka protocol.
3. RabbitMQ queues.

## Decision
Use Redpanda locally and preserve the Kafka protocol contract. Use franz-go, a pure-Go client, for producers and consumers. Key records by VIN, require all in-sync replica acknowledgements, use an idempotent producer, and keep local replication at one; production replication is three.

## Consequences (positive / negative / follow-ups)
The local broker has a smaller resource footprint and existing Kafka-compatible clients/tools remain usable. Local durability is intentionally weaker than production RF=3. Topic partition count remains configurable; a changed count can remap a VIN and requires an operational migration plan.
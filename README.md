# Sentinel — fleet behaviour intelligence at 100k-vehicle scale
*Connected Vehicle Intelligence Hackathon. Independent academic exercise; Motorq used only as an industry reference.*

> README is completed in the final stage. Design source of truth: [`docs/SPEC.md`](docs/SPEC.md).

## Quick start (Windows PowerShell or Linux)
```
# PowerShell
Copy-Item .env.example .env
./scripts/gen-certs.ps1
./scripts/dev.ps1 up
./scripts/dev.ps1 topics
docker compose --profile app up -d --build
```
The certificate script creates a local CA, TLS 1.3 gateway certificate, and distinct alpha/beta/gamma client certificates. The Compose app profile starts the 10-vehicle demo path: simulator → mTLS gateway → `frames.raw` → Integrity → `events.canonical`/`events.dlq`. The simulator writes `data/fleet.jsonl` for tenant resolution. For Linux, use `cp .env.example .env`, `bash`-equivalent Docker commands, and run the certificate script in PowerShell or generate equivalent certificates with OpenSSL.

Helper commands: `./scripts/dev.ps1 help`, `./scripts/dev.ps1 test`.

Service endpoints: gateway mTLS `https://localhost:8443/v1/frames`, gateway metrics `http://localhost:9101/metrics`, Integrity admin/metrics `http://localhost:9102`, simulator metrics `http://localhost:9105`.

To use the HTTP sink natively after starting Redpanda, creating topics, and starting `go run ./cmd/gateway`, run `go run ./cmd/simulator live --mode demo --vehicles 10 --sink http --target https://localhost:8443/v1/frames --client-cert infra/secrets/oem-alpha.crt --client-key infra/secrets/oem-alpha.key --client-ca infra/secrets/ca.crt`. The sink loads all three OEM certificates from the same directory. For max-throughput tests that intentionally bypass gateway TLS and queueing, use `go run ./cmd/simulator live --mode load --vehicles 10000 --sink kafka`; set `KAFKA_BROKERS` for the broker address. These paths are not directly comparable: direct Kafka excludes gateway validation, mTLS, and back-pressure.

Integrity requires the simulator manifest before startup. Its admin registration endpoint requires `Authorization: Bearer $INTEGRITY_ADMIN_TOKEN`; an empty token disables registration. Unknown dialect frames are sent to the DLQ and kept in a bounded per-partition memory buffer for replay after registration while that process remains alive.

## Demo Build vs Full Design
Run the single-process demo with `go run ./cmd/demo` or `./scripts/demo.ps1`; defaults are 3,000 synthetic vehicles at 120× simulation speed, with an accelerated scripted cohort and the control room at `http://localhost:8080`. The demo uses bounded in-process frame and canonical-event channels, existing edge encoding, chaos, and Integrity processing. `--report` writes measured adaptive-versus-static metrics to `evidence/detector-eval.md`; labels and metrics come from the run. The process serves the API and offline dashboard until Ctrl+C.

This demo build is deliberately smaller than [`docs/SPEC.md`](docs/SPEC.md): it does not wire Kafka into the single binary, persist state, use polygon geofences or a trained multi-day baseline, implement production authentication/RLS/location masking, or provide A5 clustering. Brain rules and segmentation are simplified; evaluator numbers reflect only cases actually detected. Redis, Postgres, ClickHouse, FastAPI, React, deployment images, and infrastructure are outside this demo build.

## Status
See [`docs/FEATURES.md`](docs/FEATURES.md).

## Go and Protobuf development
Run `./scripts/dev.ps1 test` for `go vet ./...` and `go test ./... -cover` (the local Windows workflow does not use `-race`; CI owns race testing). Generate Go bindings with `buf generate` or `./scripts/dev.ps1 buf-generate`, and lint schemas with `./scripts/dev.ps1 buf-lint`. Install `protoc-gen-go` and make it available on `PATH` before generation.

## Simulator
Run the 100k-vehicle simulator and write its measured reduction table to stdout with `go run ./cmd/simulator bench --vehicles 100000 --mode load --sink discard`. `go run ./cmd/simulator live --mode demo --speedup 60` runs the scripted cohort through its accelerated timeline and writes evaluator-only ground truth to `labels.jsonl`; demo mode enables seeded network chaos by default. For raw JSONL and length-prefixed Protobuf Frames in separate files, use `--output both --sink file`. Simulator settings can be supplied through the documented `SIM_*` environment variables or overridden with CLI flags. The local measurements are recorded in [`evidence/sim-reduction.md`](evidence/sim-reduction.md).

# Sentinel — fleet behaviour intelligence at 100k-vehicle scale
*Connected Vehicle Intelligence Hackathon. Independent academic exercise; Motorq used only as an industry reference.*

> README is completed in the final stage. Design source of truth: [`docs/SPEC.md`](docs/SPEC.md).

## Quick start (Windows PowerShell or Linux)
```
cp .env.example .env          # Windows: copy .env.example .env
docker compose up -d          # infra only (redpanda, redis, postgres, clickhouse, minio)
```
Helper: `.\scripts\dev.ps1 help`

## Status
See [`docs/FEATURES.md`](docs/FEATURES.md).

## Go and Protobuf development
Run `\.\scripts\dev.ps1 test` for `go vet ./...` and `go test ./... -cover` (the local Windows workflow does not use `-race`; CI owns race testing). Generate Go bindings with `buf generate` or `\.\scripts\dev.ps1 buf-generate`, and lint schemas with `\.\scripts\dev.ps1 buf-lint`. Install `protoc-gen-go` and make it available on `PATH` before generation.

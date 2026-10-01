# Sentinel dev helper (Windows PowerShell). Usage: .\scripts\dev.ps1 <command>
param([Parameter(Position=0)][string]$Cmd = "help")
$ErrorActionPreference = "Stop"
if (-not (Test-Path .env)) { Copy-Item .env.example .env; Write-Host "Created .env from .env.example" }

switch ($Cmd) {
  "pull"    { docker compose --profile obs pull }
  "up"      { docker compose up -d; docker compose ps }
  "up-obs"  { docker compose --profile obs up -d; docker compose ps }
  "up-all"  { docker compose --profile app --profile obs up -d --build }
  "down"    { docker compose --profile app --profile obs down }
  "reset"   { docker compose --profile app --profile obs down -v }   # DESTROYS data volumes
  "topics"  { $p = if ($env:KAFKA_PARTITIONS) { $env:KAFKA_PARTITIONS } else { 12 }; docker compose exec redpanda rpk topic create frames.raw events.canonical events.dlq alerts.v1 -p $p }
  "test"    { go vet ./...; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; go test ./... -cover }
  "buf-generate" { buf generate }
  "buf-lint" { buf lint }
  "buf-breaking" { buf breaking --against '.git#branch=main' }
  "psql"    { docker compose exec postgres psql -U sentinel -d sentinel }
  "ch"      { docker compose exec clickhouse clickhouse-client -u sentinel --password change_me_local_only -d sentinel }
  "mem"     { docker stats --no-stream --format "table {{.Name}}\t{{.MemUsage}}\t{{.CPUPerc}}" }
  default   { Write-Host "Commands: pull | up | up-obs | up-all | down | reset | topics | test | buf-generate | buf-lint | buf-breaking | psql | ch | mem" }
}

# Stage 07 — Observability, load/chaos evidence, CI hardening, deployment pack

Read `.github/copilot-instructions.md` and SPEC §13–§15. All services exist.

## Tasks
1. **Grafana dashboard JSON** `infra/grafana/dashboards/sentinel.json` (auto-provisioned): throughput per stage, consumer lag per partition, DLQ/error rate by reason, p50/p95/p99 stage latency, end-to-end ingest→hot-state latency, alert latency histogram, reduction ratio, Redpanda/Redis health, API p95/p99. Make sure all metric names match SPEC §13. Add pprof endpoints (behind an env flag) on each Go service.
2. **Scaled load test** (`tests/load/`, scripts in PowerShell + docs): drive the simulator in raw mode through gateway→integrity→brain at 10k, 25k, 50k, 100k events/s as far as the machine allows (watch `docker stats`; stop when RAM or CPU saturates and say so). For each step record sustained throughput, consumer lag, CPU/RAM, p95/p99 latency, DLQ rate. Run a **3× burst** step for 5 minutes at the highest sustainable base rate and verify zero loss (count in = count out + DLQ'd-by-design). Add a **soak** run (≥20 min at ~30% of peak). Write `evidence/load-test.md` with graphs/screenshots paths, the hardware spec (7.9 GB RAM laptop, WSL2 5 GB) and an **honest extrapolation**: per-partition rate × partitions, naming the limiting resource. Also run the simulator's generation-only benchmark at 100,000 vehicles to prove generation ≥100k events/s, and a **reduced-mode** comparison showing the wire/volume saving.
3. **Chaos tests** (`tests/chaos/*.ps1`, plus a Go integration test where practical): (a) kill the brain container mid-stream, restart, assert alert set identical to an uninterrupted run (idempotent ids + checkpoint); (b) stop Redpanda for 60 s then start it, assert gateway sheds with 429 (no crash), recovery occurs and no accepted frame is lost; (c) kill an integrity instance in a 2-instance consumer group, assert rebalance and no loss/duplicates. Record outputs in `evidence/chaos.md`.
4. **CI hardening**: make `.github/workflows/ci.yml` fully green; add coverage thresholds (fail <80% for `pkg/` and the brain core), `buf lint/breaking`, `go vet`, `staticcheck` or `golangci-lint`, OWASP ZAP baseline against a compose-launched API (job `dast`, report-only), Trivy image scans (flip `exit-code` to 1 for CRITICAL once clean), SBOM artifact, publish OpenAPI. Add a status badge to README. Make sure images push to GHCR on `main` and tags with layer caching.
5. **Kubernetes manifests** `infra/k8s/`: Namespace, Deployments (replicas, readiness/liveness probes on /readyz /healthz, resource requests/limits, non-root securityContext), Services, HPA for gateway/integrity (CPU), ConfigMap/Secret references, NetworkPolicy (default deny + allow lists), Ingress. Validate with `kubectl apply --dry-run=client` or `kubeconform` in CI. (Helm chart only if time permits.)
6. **Terraform** `infra/terraform/` for ONE cloud (default AWS; make provider a module so GCP/Azure variants are a swap): single VM, security group (22/80/443 restricted by variable), user-data installing Docker and running `docker compose --profile app up -d` pulling GHCR images, outputs public IP. `terraform validate` + `terraform fmt -check` in CI. Do not commit state or credentials. Document that deployment evidence may be a recorded run or a local compose run if cloud credits are unavailable.
7. `docs/troubleshooting.md`: the latency-spike walk-through using Grafana → per-partition lag → structured logs by `trace_id` → pprof.
8. Update FEATURES (F-17) and `evidence/`. Commit often.

## Done when
CI green on `main`; `evidence/` contains real load, chaos and scan outputs; Grafana dashboard loads with data.

## Do not
Fabricate numbers or round them up; commit state files; weaken a failing test to pass it.

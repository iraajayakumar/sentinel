# Feature tracker (maps to Solution Document §4). Update as each feature lands.
Priority: MoSCoW. Status: Done / Partial / Planned. Video: fill timestamp when the demo is recorded.

| ID | Feature | User Story | Priority | Status | Code Path | Video |
|---|---|---|---|---|---|---|
| F-01 | 100k-vehicle simulator with personas, noise, chaos, labels | As a platform engineer I want realistic synthetic fleets so detection can be evaluated honestly | Must | Partial | cmd/simulator, internal/sim | |
| F-02 | Edge reduction (dead-band, DP, delta/varint, heartbeat, safety bypass, seq ranges) | As an OEM-cloud operator I want to ship less data without losing safety events | Must | Partial | pkg/codec, internal/edge | |
| F-03 | mTLS gateway with back-pressure and load shedding | As a platform engineer I want a safe, bounded front door | Must | Done | internal/gateway, cmd/gateway | |
| F-04 | Exact dedup via seq interval sets | As an analyst I want no duplicate and no dropped events | Must | Done | pkg/dedup, internal/integrity/app | |
| F-05 | Gap-aware reordering + watermark | As an analyst I want ordered data without needless delay | Must | Done | internal/integrity/domain, internal/integrity/app | |
| F-06 | OEM adapter registry with hot registration + DLQ replay | As a platform team I want to onboard a new OEM format with zero downtime | Must | Done | internal/integrity/adapters, cmd/integrity | |
| F-07 | Trip/stop segmentation FSM | As an analyst I want a vehicle's day as a story | Must | Partial | internal/brain/brain.go | |
| F-08 | Geohash geofence index | As a lender I want instant region/no-go checks | Must | Partial | internal/brain/brain.go, pkg/geohash | |
| F-09 | Per-vehicle baseline + rules A1–A4 | As a lender I want alerts relative to each vehicle's normal | Must | Partial | internal/brain/brain.go, cmd/demo | |
| F-10 | Late-data alert retraction | As an analyst I want false alarms from dead zones withdrawn automatically | Must | Partial | internal/brain/brain.go, cmd/demo | |
| F-11 | Top-K via Count-Min Sketch | As an analyst I want the most anomalous vehicles now | Should | Partial | pkg/sketch, internal/brain/brain.go | |
| F-12 | Secure API (JWT, RBAC, RLS, rate limit, keyset) | As a tenant admin I want my data isolated | Must | Partial | internal/brain/api.go | |
| F-13 | Live map with geohash aggregation | As an analyst I want the fleet at a glance | Must | Partial | web/index.html, internal/brain/api.go | |
| F-14 | Alert feed + evidence + trip timeline | As an analyst I want to know why a vehicle was flagged | Must | Partial | web/index.html, internal/brain/api.go | |
| F-15 | Detector evaluation vs static baseline | As a reviewer I want measured precision/recall | Must | Partial | internal/evaluator, cmd/demo | |
| F-16 | Audit log + location masking + right-to-erasure | As a compliance officer I want DPDP/GDPR controls | Should | Partial | internal/brain/api.go | |
| F-17 | Observability dashboards | As an SRE I want throughput, lag, latency visibility | Should | Partial | internal/brain/api.go, infra/grafana | |
| F-18 | Convergence cluster (A5) | As an investigator I want to find hiding places | Could | Planned | internal/brain | |
| F-19 | AI agent with audit trail | As an analyst I want to ask why a vehicle is flagged | Could | Planned | — | |

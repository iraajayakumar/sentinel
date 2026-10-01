# Stage 06 — Web UI

Read `.github/copilot-instructions.md` and SPEC §11. The API is up with seeded data and a live demo cohort.

## Tasks
1. `web/`: Vite + React + TypeScript + MapLibre GL + a tiny state library (zustand or plain context) + `fetch`. No UI mega-framework. A clean, professional, dark "control room" look: consistent spacing, clear severity colours, readable typography. Provide a **tenant/user switcher on the login screen** (demo users) so the demo can show Northstar vs Metro isolation.
2. **Live map**: use a self-contained map style (no external tile server requirement) — dark background with country/state outlines or just graticule + city labels (embed a small GeoJSON of the five city clusters); render **geohash cell choropleth** (server aggregates) when zoomed out and individual vehicles when zoomed in (≤2,000 features); alert markers pulse by severity; click → vehicle drawer. Debounced bbox/zoom queries. Show the **data freshness** ("updated 1.2 s ago").
3. **Alert feed** (left/right panel): live via SSE with reconnect; severity badges; filters (rule, severity, status); keyset "Load more"; retracted alerts shown struck-through with the retraction reason (demo moment); toast on a new HIGH alert.
4. **Alert detail / vehicle page**: header (masked VIN ending, tenant, persona label), **trip timeline** rendered as a vertical story ("08:02 left depot → 40 min stop at … → 120 km drive → parked overnight at … (312 km from home)"), a small map of the evidence track, **baseline vs observed** panel (habitual night cells vs where it slept; EWMA distance vs today; active hours), and a prominent **"Why was this flagged?"** section with the rule, thresholds crossed and counters.
5. **Fleet stats** page: alerts by rule/day, top-K most anomalous vehicles, detection latency, edge-reduction ratio (from API if exposed, else static from evidence).
6. **Audit** page for auditor role. Role-based nav. Handle 401/403/429 gracefully.
7. Accessibility basics (labels, contrast), responsive down to a laptop screen. No console errors.
8. `web/Dockerfile` → `infra/docker/web.Dockerfile` (node build → nginx-unprivileged serving static files, reverse-proxy `/api` to the API service), compose service in profile `app` (`mem_limit: 64m`).
9. Tests: Vitest unit tests for the cursor/pagination hook and the timeline-story formatter; one Playwright smoke test (login → map renders → alert feed shows → open evidence) runnable locally; `npm run lint` and `npm run build` pass in CI.
10. Take screenshots later (for the solution document) — add `docs/screenshots/README.md` listing the exact screens needed. Update FEATURES (F-13, F-14). Commit often.

## Done when
Logging in as Northstar shows the live map, alerts streaming in demo mode, evidence panel and timeline; logging in as Metro shows none of Northstar's data.

## Do not
Send >2,000 features to the browser; fetch all alerts at once; put secrets in the frontend; rely on external tile servers for the core demo.

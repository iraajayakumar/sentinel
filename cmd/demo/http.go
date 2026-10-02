package main

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/iraajayakumar/sentinel/internal/brain"
	webassets "github.com/iraajayakumar/sentinel/web"
)

func startDashboard(addr string, store *brain.Store, stats *counters, started time.Time) (*http.Server, <-chan error, error) {
	api, err := brain.NewAPI(store, nil, func() map[string]any {
		elapsed := time.Since(started).Seconds()
		alerts := collectAlerts(store)
		latencies := make([]int64, 0, len(alerts))
		byRule := make(map[string]int)
		for _, alert := range alerts {
			latencies = append(latencies, alert.LatencyMS)
			byRule[alert.Rule]++
		}
		sort.Slice(latencies, func(first, second int) bool { return latencies[first] < latencies[second] })
		var median int64
		if len(latencies) > 0 {
			median = latencies[len(latencies)/2]
			if len(latencies)%2 == 0 {
				median = (latencies[len(latencies)/2-1] + latencies[len(latencies)/2]) / 2
			}
		}
		rawBytes, reducedBytes := stats.rawBytes.Load(), stats.frameBytes.Load()
		var reductionRatio any
		if reducedBytes > 0 {
			reductionRatio = float64(rawBytes) / float64(reducedBytes)
		}
		return map[string]any{
			"events_per_second": float64(stats.events.Load()) / max(elapsed, 0.001),
			"raw_bytes":         rawBytes, "reduced_bytes": reducedBytes, "reduction_ratio": reductionRatio,
			"duplicates_dropped": stats.dups.Load(), "dlq_count": stats.dlq.Load(), "late_events": stats.late.Load(),
			"alerts_by_rule": byRule, "median_alert_latency_ms": median,
		}
	})
	if err != nil {
		return nil, nil, err
	}
	server := &http.Server{Addr: addr, Handler: api.Handler(http.FileServer(http.FS(webassets.Static))), ReadHeaderTimeout: 5 * time.Second}
	serverErrors := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			serverErrors <- nil
			return
		}
		serverErrors <- err
	}()
	return server, serverErrors, nil
}

func stopDashboard(ctx context.Context, server *http.Server) {
	shutdown, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}

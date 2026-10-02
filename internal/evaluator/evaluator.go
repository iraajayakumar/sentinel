// Package evaluator compares detector alerts with simulator-only ground-truth labels.
package evaluator

import (
	"fmt"
	"math"
	"os"
	"sort"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/brain"
	"github.com/iraajayakumar/sentinel/internal/sim"
	"github.com/iraajayakumar/sentinel/pkg/geo"
)

type Metrics struct {
	Precision       float64
	Recall          float64
	F1              float64
	DecoyFPR        float64
	MedianLatencyMS int64
	TruePositives   int
	FalsePositives  int
	FalseNegatives  int
}

type Report struct {
	Adaptive  Metrics
	Static    Metrics
	Positives int
	Decoys    int
}

// StaticDetector implements the fixed-threshold comparison from SPEC §8.4.
// Event handling is O(1) per event with O(v) vehicle history; timer advancement
// scans only states with a known moving timestamp for this demo-sized cohort.
type StaticDetector struct {
	states map[string]*staticState
	alerts map[string]brain.Alert
}

type staticState struct {
	last     *sentinelv1.CanonicalEvent
	movingAt int64
	moving   *sentinelv1.CanonicalEvent
	alerted  map[string]bool
}

func NewStaticDetector() *StaticDetector {
	return &StaticDetector{states: make(map[string]*staticState), alerts: make(map[string]brain.Alert)}
}

func (detector *StaticDetector) Handle(event *sentinelv1.CanonicalEvent) []brain.Alert {
	state := detector.states[event.Vin]
	if state == nil {
		state = &staticState{alerted: make(map[string]bool)}
		detector.states[event.Vin] = state
	}
	updates := make([]brain.Alert, 0, 2)
	point := geo.Point{Lat: float64(event.LatE6) / 1e6, Lon: float64(event.LonE6) / 1e6}
	local := time.UnixMilli(event.TsMs).UTC().Add(5*time.Hour + 30*time.Minute)
	if (local.Hour() >= 22 || local.Hour() < 5) && geo.HaversineMeters(geo.Point{Lat: 13.08, Lon: 80.27}, point) > 100_000 {
		updates = append(updates, detector.emit(event, "A1", "HIGH", "Static threshold: overnight location is more than 100 km from the fleet depot."))
	}
	if point.Lat < 8 || point.Lat > 30 || point.Lon < 72 || point.Lon > 90 {
		updates = append(updates, detector.emit(event, "A2", "HIGH", "Static threshold: one ping fell outside the fixed permitted-region bounds."))
	}
	if previous := state.last; previous != nil {
		path := geo.HaversineMeters(geo.Point{Lat: float64(previous.LatE6) / 1e6, Lon: float64(previous.LonE6) / 1e6}, point)
		odoDelta := float64(event.OdoM - previous.OdoM)
		if path > 0 && math.Abs(odoDelta-path)/path > 0.10 {
			updates = append(updates, detector.emit(event, "A3", "HIGH", "Static threshold: odometer and GPS distance differ by more than 10 percent."))
		}
	}
	state.last = event
	if event.Evt == sentinelv1.EventType_EVENT_TYPE_IGN_OFF {
		state.movingAt, state.moving = 0, nil
	} else if event.Ignition && event.SpeedKmh > 10 {
		state.movingAt, state.moving = event.TsMs, event
	}
	return updates
}

func (detector *StaticDetector) Advance(streamTimeMS int64) []brain.Alert {
	updates := make([]brain.Alert, 0)
	for vin, state := range detector.states {
		if state.movingAt == 0 || streamTimeMS-state.movingAt < 5*60*1000 || state.moving == nil {
			continue
		}
		if !state.alerted["A4"] {
			updates = append(updates, detector.emit(state.moving, "A4", "MEDIUM", "Static threshold: moving vehicle silent for more than 5 minutes."))
			state.alerted["A4"] = true
		}
		_ = vin
	}
	return updates
}

func (detector *StaticDetector) emit(event *sentinelv1.CanonicalEvent, rule, severity, reason string) brain.Alert {
	state := detector.states[event.Vin]
	if state.alerted[rule] {
		return brain.Alert{}
	}
	state.alerted[rule] = true
	alert := brain.Alert{ID: fmt.Sprintf("static-%s-%s-%d", event.Vin, rule, event.TsMs), VIN: event.Vin, TenantID: event.TenantId,
		Rule: rule, Severity: severity, Status: brain.StatusOpen, Reason: reason, FirstEventTS: event.TsMs, DetectedAtTS: event.TsMs}
	detector.alerts[alert.ID] = alert
	return alert
}

func Evaluate(labels []sim.Label, adaptive, static []brain.Alert) Report {
	report := Report{}
	for _, label := range labels {
		if label.IsDecoy {
			report.Decoys++
		} else {
			report.Positives++
		}
	}
	report.Adaptive = evaluateOne(labels, adaptive)
	report.Static = evaluateOne(labels, static)
	return report
}

func evaluateOne(labels []sim.Label, alerts []brain.Alert) Metrics {
	labelByVIN := make(map[string]sim.Label, len(labels))
	for _, label := range labels {
		labelByVIN[label.VIN] = label
	}
	detected := make(map[string]bool)
	latencies := make([]int64, 0)
	metrics := Metrics{}
	for _, alert := range alerts {
		if alert.Status == brain.StatusRetracted || alert.ID == "" {
			continue
		}
		label, matched := labelByVIN[alert.VIN]
		if matched && kindRule(label.Kind) == alert.Rule {
			key := alert.VIN + "/" + alert.Rule
			if !detected[key] {
				detected[key] = true
				if label.IsDecoy {
					metrics.FalsePositives++
				} else {
					metrics.TruePositives++
					latencies = append(latencies, alert.LatencyMS)
				}
			}
		} else {
			metrics.FalsePositives++
		}
	}
	for _, label := range labels {
		if !label.IsDecoy && !detected[label.VIN+"/"+kindRule(label.Kind)] {
			metrics.FalseNegatives++
		}
		if label.IsDecoy && detected[label.VIN+"/"+kindRule(label.Kind)] {
			metrics.DecoyFPR++
		}
	}
	if len(labels) > 0 {
		decoyCount := 0
		for _, label := range labels {
			if label.IsDecoy {
				decoyCount++
			}
		}
		if decoyCount > 0 {
			metrics.DecoyFPR /= float64(decoyCount)
		}
	}
	if metrics.TruePositives+metrics.FalsePositives > 0 {
		metrics.Precision = float64(metrics.TruePositives) / float64(metrics.TruePositives+metrics.FalsePositives)
	}
	positiveCount := metrics.TruePositives + metrics.FalseNegatives
	if positiveCount > 0 {
		metrics.Recall = float64(metrics.TruePositives) / float64(positiveCount)
	}
	if metrics.Precision+metrics.Recall > 0 {
		metrics.F1 = 2 * metrics.Precision * metrics.Recall / (metrics.Precision + metrics.Recall)
	}
	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		middle := len(latencies) / 2
		metrics.MedianLatencyMS = latencies[middle]
		if len(latencies)%2 == 0 {
			metrics.MedianLatencyMS = (latencies[middle-1] + latencies[middle]) / 2
		}
	}
	return metrics
}

func kindRule(kind string) string {
	if len(kind) >= 2 {
		return kind[:2]
	}
	return ""
}

func WriteMarkdown(path string, report Report) error {
	body := fmt.Sprintf("# Demo Detector Evaluation\n\nGround truth cases: %d positive, %d decoy. Metrics are computed from the generated labels and detector outputs for this run.\n\n| Detector | Precision | Recall | F1 | Decoy false-positive rate | Median time-to-detect (ms) | TP | FP | FN |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|\n| Adaptive | %.4f | %.4f | %.4f | %.4f | %d | %d | %d | %d |\n| Static threshold | %.4f | %.4f | %.4f | %.4f | %d | %d | %d | %d |\n",
		report.Positives, report.Decoys,
		report.Adaptive.Precision, report.Adaptive.Recall, report.Adaptive.F1, report.Adaptive.DecoyFPR, report.Adaptive.MedianLatencyMS, report.Adaptive.TruePositives, report.Adaptive.FalsePositives, report.Adaptive.FalseNegatives,
		report.Static.Precision, report.Static.Recall, report.Static.F1, report.Static.DecoyFPR, report.Static.MedianLatencyMS, report.Static.TruePositives, report.Static.FalsePositives, report.Static.FalseNegatives)
	return os.WriteFile(path, []byte(body), 0o644)
}

package evaluator

import (
	"testing"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/brain"
	"github.com/iraajayakumar/sentinel/internal/sim"
)

func TestEvaluateComputesMetricsAndExcludesRetractedAlerts(t *testing.T) {
	labels := []sim.Label{
		{VIN: "true-a1", Kind: "A1_GONE_TO_GROUND"},
		{VIN: "missed-a2", Kind: "A2_REGION_BREACH"},
		{VIN: "decoy-a3", Kind: "A3_SLOW_TRAFFIC", IsDecoy: true},
	}
	alerts := []brain.Alert{
		{ID: "one", VIN: "true-a1", Rule: "A1", Status: brain.StatusOpen, LatencyMS: 100},
		{ID: "two", VIN: "decoy-a3", Rule: "A3", Status: brain.StatusOpen},
		{ID: "three", VIN: "missed-a2", Rule: "A2", Status: brain.StatusRetracted},
		{ID: "four", VIN: "unlabelled", Rule: "A1", Status: brain.StatusOpen},
	}
	report := Evaluate(labels, alerts, nil)
	got := report.Adaptive
	if got.TruePositives != 1 || got.FalsePositives != 2 || got.FalseNegatives != 1 || got.DecoyFPR != 1 {
		t.Fatalf("counts = %+v", got)
	}
	if got.Precision != 1.0/3 || got.Recall != 0.5 || got.F1 != 0.4 || got.MedianLatencyMS != 100 {
		t.Fatalf("metrics = %+v", got)
	}
}

func TestStaticDetectorUsesSinglePingAndFiveMinuteThresholds(t *testing.T) {
	detector := NewStaticDetector()
	base := time.Date(2026, time.January, 5, 12, 0, 0, 0, time.UTC).UnixMilli()
	event := &sentinelv1.CanonicalEvent{Vin: "synthetic", TenantId: "northstar", TsMs: base, LatE6: 31_000_000, LonE6: 80_000_000}
	alerts := detector.Handle(event)
	if len(alerts) != 1 || alerts[0].Rule != "A2" {
		t.Fatalf("single outside-region ping alerts = %+v", alerts)
	}
	moving := &sentinelv1.CanonicalEvent{Vin: "moving", TenantId: "northstar", TsMs: base, LatE6: 13_080_000, LonE6: 80_500_000, SpeedKmh: 30, Ignition: true}
	detector.Handle(moving)
	if got := detector.Advance(base + 5*60*1000 - 1); len(got) != 0 {
		t.Fatalf("early silence alert = %+v", got)
	}
	if got := detector.Advance(base + 5*60*1000); len(got) != 1 || got[0].Rule != "A4" {
		t.Fatalf("five-minute silence alert = %+v", got)
	}
}

package sim

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type Label struct {
	VIN     string         `json:"vin"`
	Kind    string         `json:"kind"`
	IsDecoy bool           `json:"is_decoy"`
	StartTS int64          `json:"start_ts"`
	EndTS   int64          `json:"end_ts"`
	Params  map[string]any `json:"params"`
}

var demoCases = [...]struct {
	kind   string
	decoy  bool
	span   time.Duration
	params string
}{
	{"A1_GONE_TO_GROUND", false, 2 * time.Minute, "one_way_overnight"},
	{"A1_FIELD_HOTEL", true, time.Minute, "one_night_return"},
	{"A2_REGION_BREACH", false, 90 * time.Second, "sustained_outside_region"},
	{"A2_BOUNDARY_JITTER", true, 10 * time.Second, "oscillating_boundary"},
	{"A3_ODOMETER_TAMPER", false, time.Minute, "distance_mismatch"},
	{"A3_SLOW_TRAFFIC", true, time.Minute, "speed_gated_crawl"},
	{"A4_WENT_DARK", false, 12 * time.Minute, "moving_silence"},
	{"A4_TUNNEL_LATE_UPLOAD", true, 11 * time.Minute, "buffered_late_upload"},
}

// ScriptedLabels assigns a deterministic 40-vehicle demo cohort. Each scenario
// repeats five times with staggered starts inside a four-minute accelerated run.
func ScriptedLabels(fleet *Fleet, start time.Time) []Label {
	count := min(40, len(fleet.Vehicles))
	labels := make([]Label, count)
	for index := range labels {
		vehicle := fleet.Vehicles[index]
		definition := demoCases[index%len(demoCases)]
		startTime := start.Add(time.Duration(index/len(demoCases))*30*time.Minute + time.Duration(index%len(demoCases))*5*time.Minute)
		labels[index] = Label{
			VIN: vehicle.VIN, Kind: definition.kind, IsDecoy: definition.decoy,
			StartTS: startTime.UnixMilli(), EndTS: startTime.Add(definition.span).UnixMilli(),
			Params: map[string]any{"scenario": definition.params, "timeline_index": index},
		}
	}
	return labels
}

// WriteLabels emits evaluator-only ground truth as one JSON object per line.
func WriteLabels(path string, labels []Label) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create labels file: %w", err)
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	encoder := json.NewEncoder(writer)
	for _, label := range labels {
		if err := encoder.Encode(label); err != nil {
			return fmt.Errorf("encode label: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("flush labels file: %w", err)
	}
	return nil
}

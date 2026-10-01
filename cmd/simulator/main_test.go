package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/iraajayakumar/sentinel/internal/sim"
	"github.com/iraajayakumar/sentinel/pkg/codec"
)

func TestRawJSONIsValidAndContainsTelemetryFields(t *testing.T) {
	event := sim.Event{VIN: "SYNTHETICVIN000001", Timestamp: time.UnixMilli(1234), Dialect: 2, Sample: codec.Sample{TimestampMS: 1234, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: 12345}, SpeedKmh: 12.5, Heading: 90, SoCPct: 80, FuelPct: 50, Ignition: true, EventType: "HARSH_BRAKE", Seq: 7}
	encoded := appendRawJSON(make([]byte, 0, 512), event)
	if !json.Valid(encoded) {
		t.Fatalf("invalid JSON: %s", encoded)
	}
	for _, field := range []string{`"vin"`, `"ts"`, `"lat"`, `"lon"`, `"speed_kmh"`, `"heading"`, `"soc_pct"`, `"fuel_pct"`, `"odo_m"`, `"ignition"`, `"evt"`, `"seq"`, `"dtc"`} {
		if !strings.Contains(string(encoded), field) {
			t.Fatalf("JSON missing field %s: %s", field, encoded)
		}
	}
}

func TestEstimatedStateFitsHundredThousandVehicleBudget(t *testing.T) {
	options := options{vehicles: 1, seed: 1, mode: "load", shards: 16}
	fleet, agents, err := setup(options)
	if err != nil {
		t.Fatal(err)
	}
	perVehicle := uint64(unsafe.Sizeof(fleet.Vehicles[0])) + agents[0].EstimatedRetainedBytes()
	projected := perVehicle * 100_000
	if projected > 150*1024*1024 {
		t.Fatalf("projected fleet and edge state is %d bytes, over the 150 MiB budget", projected)
	}
}

func TestLoadEnvironmentParsesSimulatorSettings(t *testing.T) {
	t.Setenv("SIM_SEED", "42")
	t.Setenv("SIM_VEHICLES", "250")
	t.Setenv("SIM_SHARDS", "5")
	t.Setenv("SIM_SPEEDUP", "30")
	t.Setenv("SIM_CHAOS", "false")
	t.Setenv("SIM_DUPLICATE_RATE", "0.03")
	config := options{vehicles: 100_000, shards: 16, speedup: 1, duplicateRate: 0.02}
	if err := loadEnvironment(&config); err != nil {
		t.Fatal(err)
	}
	if config.seed != 42 || config.vehicles != 250 || config.shards != 5 || config.speedup != 30 || !config.speedupConfigured || config.chaos || !config.chaosConfigured || !config.vehiclesConfigured || config.duplicateRate != 0.03 {
		t.Fatalf("environment was not applied: %#v", config)
	}
}

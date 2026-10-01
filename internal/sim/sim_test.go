package sim

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/iraajayakumar/sentinel/pkg/vin"
)

func TestFleetDeterministicAndValidVINs(t *testing.T) {
	config := Config{Vehicles: 100, Seed: 42, Shards: 4}
	first, err := NewFleet(config)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewFleet(config)
	if err != nil {
		t.Fatal(err)
	}
	if fleetHash(first) != fleetHash(second) {
		t.Fatal("same seed did not produce the same fleet")
	}
	for _, vehicle := range first.Vehicles {
		if !vin.Validate(vehicle.VIN) {
			t.Fatalf("generated invalid synthetic VIN %q", vehicle.VIN)
		}
	}
}

func TestTenantDialectShares(t *testing.T) {
	fleet, err := NewFleet(Config{Vehicles: 1000, Seed: 7, Shards: 8})
	if err != nil {
		t.Fatal(err)
	}
	counts := [3][4]int{}
	for _, vehicle := range fleet.Vehicles {
		counts[vehicle.TenantID][vehicle.Dialect]++
	}
	if counts[0][1] != 300 || counts[0][2] != 180 || counts[0][3] != 120 || counts[1][1] != 120 || counts[1][2] != 180 || counts[2][3] != 100 {
		t.Fatalf("unexpected tenant dialect distribution: %#v", counts)
	}
}

func TestParkedFleetRealismAndShardCoverage(t *testing.T) {
	const vehicles = 1000
	fleet, err := NewFleet(Config{Vehicles: vehicles, Seed: 100, Shards: 16})
	if err != nil {
		t.Fatal(err)
	}
	timestamp := time.Date(2026, time.January, 5, 6, 30, 0, 0, time.UTC)
	parked, eventCount := 0, 0
	for shard := 0; shard < fleet.Shards; shard++ {
		events := fleet.StepShard(shard, timestamp, make([]Event, 0, vehicles/fleet.Shards+1))
		for _, event := range events {
			if !event.Ignition {
				parked++
			}
		}
		eventCount += len(events)
	}
	if eventCount != vehicles {
		t.Fatalf("shards emitted %d of %d events", eventCount, vehicles)
	}
	parkedRatio := float64(parked) / vehicles
	if parkedRatio < 0.75 || parkedRatio > 0.85 {
		t.Fatalf("midday parked ratio %.3f outside 75-85%%", parkedRatio)
	}
}

func TestSameSeedProducesIdenticalOutput(t *testing.T) {
	config := Config{Vehicles: 128, Seed: 987, Shards: 8, Start: time.Date(2026, time.March, 2, 6, 30, 0, 0, time.UTC)}
	first, err := NewFleet(config)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewFleet(config)
	if err != nil {
		t.Fatal(err)
	}
	for tick := 0; tick < 30; tick++ {
		timestamp := config.Start.Add(time.Duration(tick) * time.Second)
		for shard := 0; shard < config.Shards; shard++ {
			firstEvents := first.StepShard(shard, timestamp, make([]Event, 0, 16))
			secondEvents := second.StepShard(shard, timestamp, make([]Event, 0, 16))
			if !reflect.DeepEqual(firstEvents, secondEvents) {
				t.Fatalf("seeded output differs at tick %d, shard %d", tick, shard)
			}
		}
	}
}

func TestDemoInjectionMutatesTrueCasesAndPreservesDecoys(t *testing.T) {
	start := time.Date(2026, time.January, 5, 6, 30, 0, 0, time.UTC)
	fleet, err := NewFleet(Config{Vehicles: 40, Seed: 3, Shards: 4, Start: start})
	if err != nil {
		t.Fatal(err)
	}
	labels := ScriptedLabels(fleet, start)
	ApplyDemoLabels(fleet, labels)
	for _, label := range labels[:8] {
		index := -1
		for candidate := range fleet.Vehicles {
			if fleet.Vehicles[candidate].VIN == label.VIN {
				index = candidate
				break
			}
		}
		events := fleet.StepShard(index%fleet.Shards, time.UnixMilli(label.StartTS), make([]Event, 0, 16))
		var observed Event
		for _, event := range events {
			if event.Index == index {
				observed = event
			}
		}
		switch label.Kind {
		case "A1_GONE_TO_GROUND":
			if observed.Sample.LatE6 < 14_000_000 {
				t.Fatal("A1 true scenario did not move outside habitual area")
			}
		case "A2_REGION_BREACH":
			if observed.Sample.LatE6 < 15_000_000 {
				t.Fatal("A2 true scenario did not leave permitted region")
			}
		case "A2_BOUNDARY_JITTER":
			if observed.Sample.LatE6 < 10_000_000 || observed.Sample.LatE6 > 16_000_000 {
				t.Fatal("A2 decoy moved far outside the boundary")
			}
		case "A3_ODOMETER_TAMPER":
			if !fleet.Vehicles[index].scenarioFired {
				t.Fatal("A3 true scenario did not apply tamper")
			}
		case "A4_WENT_DARK":
			if !observed.Drop {
				t.Fatal("A4 true scenario did not suppress telemetry")
			}
		case "A4_TUNNEL_LATE_UPLOAD":
			if !observed.Late || observed.Drop {
				t.Fatal("A4 decoy did not reappear as late telemetry")
			}
		}
	}
}

func fleetHash(fleet *Fleet) string {
	hash := sha256.New()
	for _, vehicle := range fleet.Vehicles {
		fmt.Fprintf(hash, "%s:%d:%d:%d:%.7f:%.7f\n", vehicle.VIN, vehicle.TenantID, vehicle.Dialect, vehicle.Persona, vehicle.HomeLat, vehicle.HomeLon)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

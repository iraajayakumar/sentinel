package sim

import (
	"reflect"
	"testing"
	"time"
)

func TestNetworkChaosIsSeededBoundedAndUploadsDropoutLate(t *testing.T) {
	config := ChaosConfig{Seed: 15, DuplicateProbability: 0.1, ReorderProbability: 0.5, DelayProbability: 0.1, DropoutProbability: 0.05, ReorderWindow: 3 * time.Second, MinBurstTicks: 2, MaxBurstTicks: 4, ShiftBurstMultiplier: 1}
	first, err := NewNetworkChaos(config)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewNetworkChaos(config)
	if err != nil {
		t.Fatal(err)
	}
	firstOutput := runChaos(first, 1000)
	secondOutput := runChaos(second, 1000)
	if !reflect.DeepEqual(firstOutput, secondOutput) {
		t.Fatal("same chaos seed produced different delivery order")
	}
	if len(firstOutput) < 1000 || len(firstOutput) > 1300 {
		t.Fatalf("delivery count %d outside expected duplicate tolerance", len(firstOutput))
	}
	late, reordered := 0, false
	previous := uint64(0)
	for _, event := range firstOutput {
		if event.Late {
			late++
		}
		if event.Seq < previous {
			reordered = true
		}
		previous = event.Seq
	}
	if late == 0 || !reordered {
		t.Fatalf("late uploads=%d reordered=%v", late, reordered)
	}
}

func runChaos(chaos *NetworkChaos, count int) []Event {
	output := make([]Event, 0, count*2)
	for index := 0; index < count; index++ {
		event := Event{Seq: uint64(index + 1), Timestamp: time.Unix(int64(index), 0)}
		output = chaos.Deliver(event, output)
	}
	return chaos.Flush(output)
}

func TestScriptedLabelsCoverEveryAnomalyAndDecoy(t *testing.T) {
	fleet, err := NewFleet(Config{Vehicles: 40, Seed: 3, Shards: 4})
	if err != nil {
		t.Fatal(err)
	}
	labels := ScriptedLabels(fleet, time.Unix(0, 0))
	if len(labels) != 40 {
		t.Fatalf("scripted cohort size = %d", len(labels))
	}
	kinds := make(map[string]int)
	decoys := 0
	for _, label := range labels {
		kinds[label.Kind]++
		if label.IsDecoy {
			decoys++
		}
		if label.EndTS <= label.StartTS {
			t.Fatalf("invalid label interval for %s", label.VIN)
		}
	}
	if len(kinds) != 8 || decoys != 20 {
		t.Fatalf("scenario coverage = %d kinds, %d decoys", len(kinds), decoys)
	}
	path := t.TempDir() + "/labels.jsonl"
	if err := WriteLabels(path, labels); err != nil {
		t.Fatal(err)
	}
}

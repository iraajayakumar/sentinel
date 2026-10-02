package edge

import (
	"math"
	"math/rand"
	"reflect"
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/dtc"
)

func testAgent(t *testing.T, flushTicks uint64) *Agent {
	t.Helper()
	agent, err := New(Config{VIN: "SYNTHETICVIN000001", PositionThresholdM: 5, SpeedThresholdKmh: 2, SoCThresholdPct: 1, EpsilonM: 10, FlushTicks: flushTicks, HeartbeatTicks: 60})
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func TestSafetyEventBypassesFilterAndCoversSequence(t *testing.T) {
	agent := testAgent(t, 10)
	for index := int64(0); index < 3; index++ {
		output := agent.Push(Tick{Sample: codec.Sample{TimestampMS: index * 1000, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: index}, Ignition: true})
		if output.Count != 0 {
			t.Fatalf("ordinary tick %d emitted early", index)
		}
	}
	output := agent.Push(Tick{Sample: codec.Sample{TimestampMS: 3000, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: 3}, Event: sentinelv1.EventType_EVENT_TYPE_HARSH_BRAKE})
	if output.Count != 2 || output.Frames[0].SeqStart != 1 || output.Frames[0].SeqEnd != 3 || output.Frames[1].SeqStart != 4 || output.Frames[1].SeqEnd != 4 || output.Frames[1].Kind != sentinelv1.FrameKind_FRAME_KIND_CRITICAL {
		t.Fatalf("unexpected safety output: %#v", output)
	}
}

func TestGammaSafetyFramePacksDTCs(t *testing.T) {
	agent, err := New(Config{VIN: "1M8GDM9AXKP042788", Dialect: 3, SchemaVersion: 1, FlushTicks: 10, HeartbeatTicks: 60})
	if err != nil {
		t.Fatal(err)
	}
	output := agent.Push(Tick{
		Sample: codec.Sample{TimestampMS: 1000, LatE6: 13_000_000, LonE6: 80_000_000},
		DTC:    []string{"P0301", "U1000"}, Event: sentinelv1.EventType_EVENT_TYPE_DTC_SET,
	})
	if output.Count != 1 {
		t.Fatalf("frame count = %d", output.Count)
	}
	frame := output.Frames[0]
	if len(frame.Dtc) != 0 || len(frame.PackedDtc) != 4 {
		t.Fatalf("gamma DTC representation = strings %v packed %v", frame.Dtc, frame.PackedDtc)
	}
	got, err := dtc.Unpack(frame.PackedDtc)
	if err != nil || !reflect.DeepEqual(got, []string{"P0301", "U1000"}) {
		t.Fatalf("unpacked DTCs = %v, %v", got, err)
	}
}

func TestOnlyDeclaredSafetyEventsBypass(t *testing.T) {
	for _, event := range []sentinelv1.EventType{
		sentinelv1.EventType_EVENT_TYPE_HARSH_BRAKE,
		sentinelv1.EventType_EVENT_TYPE_HARSH_ACCEL,
		sentinelv1.EventType_EVENT_TYPE_IGN_ON,
		sentinelv1.EventType_EVENT_TYPE_IGN_OFF,
		sentinelv1.EventType_EVENT_TYPE_DTC_SET,
	} {
		if !isSafetyEvent(event) {
			t.Errorf("safety event %s was not classified", event)
		}
	}
	if isSafetyEvent(sentinelv1.EventType_EVENT_TYPE_NONE) || isSafetyEvent(sentinelv1.EventType_EVENT_TYPE_UNSPECIFIED) {
		t.Fatal("non-safety event bypassed the edge filter")
	}
}

func TestRetainedStateEstimate(t *testing.T) {
	agent := testAgent(t, 10)
	estimated := agent.EstimatedRetainedBytes()
	t.Logf("agent retained-state estimate: %d bytes", estimated)
	if estimated > 1024 {
		t.Fatalf("agent state %d exceeds 1 KiB budget", estimated)
	}
}

func TestSuppressedTicksRemainCovered(t *testing.T) {
	agent := testAgent(t, 4)
	var frame *sentinelv1.Frame
	for index := int64(0); index < 4; index++ {
		output := agent.Push(Tick{Sample: codec.Sample{TimestampMS: index * 1000, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: index}, Ignition: true})
		if output.Count > 0 {
			frame = output.Frames[0]
		}
	}
	if frame.SeqStart != 1 || frame.SeqEnd != 4 {
		t.Fatalf("sequence range = %d..%d", frame.SeqStart, frame.SeqEnd)
	}
	decoded, err := codec.UnpackSamples(frame.Packed)
	if err != nil || len(decoded) != 1 {
		t.Fatalf("packed samples = %#v, %v", decoded, err)
	}
}

func TestMovingWindowsCoverSuppressedTicksAndParkedHeartbeatArrives(t *testing.T) {
	movingAgent := testAgent(t, 3)
	var movingFrame *sentinelv1.Frame
	for index := int64(0); index < 3; index++ {
		output := movingAgent.Push(Tick{Sample: codec.Sample{TimestampMS: index * 1000, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: index}, Ignition: true})
		if output.Count != 0 {
			movingFrame = output.Frames[0]
		}
	}
	if movingFrame.SeqStart != 1 || movingFrame.SeqEnd != 3 {
		t.Fatalf("moving sequence range = %d..%d", movingFrame.SeqStart, movingFrame.SeqEnd)
	}

	parkedAgent := testAgent(t, 10)
	var heartbeat *sentinelv1.Frame
	for index := int64(0); index < 60; index++ {
		output := parkedAgent.Push(Tick{Sample: codec.Sample{TimestampMS: index * 1000, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: index}})
		if output.Count != 0 {
			heartbeat = output.Frames[0]
		}
	}
	if heartbeat.Kind != sentinelv1.FrameKind_FRAME_KIND_HEARTBEAT || heartbeat.SeqStart != 1 || heartbeat.SeqEnd != 60 {
		t.Fatalf("unexpected heartbeat frame: %#v", heartbeat)
	}
}

func TestParkedGPSJitterDoesNotGrowBufferOrDefeatHeartbeat(t *testing.T) {
	agent := testAgent(t, 10)
	random := rand.New(rand.NewSource(78))
	frames := 0
	var heartbeat *sentinelv1.Frame
	for index := int64(0); index < 60; index++ {
		sample := codec.Sample{
			TimestampMS: index * 1000,
			LatE6:       13_000_000 + int32(random.Intn(220)-110),
			LonE6:       80_000_000 + int32(random.Intn(220)-110),
			OdoM:        1_000,
		}
		output := agent.Push(Tick{Sample: sample})
		frames += output.Count
		if output.Count > 0 {
			heartbeat = output.Frames[0]
		}
	}
	if frames != 1 || heartbeat.Kind != sentinelv1.FrameKind_FRAME_KIND_HEARTBEAT || heartbeat.SeqStart != 1 || heartbeat.SeqEnd != 60 {
		t.Fatalf("frames=%d heartbeat=%#v", frames, heartbeat)
	}
	if got := agent.EstimatedRetainedBytes(); got > 1024 {
		t.Fatalf("parked jitter grew retained agent state to %d bytes", got)
	}
}

func TestDouglasPeuckerAgainstBruteReference(t *testing.T) {
	random := rand.New(rand.NewSource(12))
	for length := 3; length < 80; length++ {
		samples := make([]codec.Sample, length)
		lat, lon := int32(13_000_000), int32(80_000_000)
		for index := range samples {
			lat += int32(random.Intn(101) - 50)
			lon += int32(random.Intn(101) - 50)
			samples[index] = codec.Sample{LatE6: lat, LonE6: lon}
		}
		got := simplify(samples, 10)
		want := referenceSimplify(samples, 10)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("length %d: got %d points, want %d", length, len(got), len(want))
		}
	}
}

func TestReconstructInterpolatesAndStaysWithinEpsilon(t *testing.T) {
	agent := testAgent(t, 12)
	source := make([]codec.Sample, 12)
	timestamps := make([]int64, len(source))
	for index := range source {
		source[index] = codec.Sample{TimestampMS: int64(index) * 1000, LatE6: 13_000_000 + int32(index*100), LonE6: 80_000_000 + int32(math.Sin(float64(index))*100), OdoM: int64(index * 3)}
		timestamps[index] = source[index].TimestampMS
	}
	var frame *sentinelv1.Frame
	for _, sample := range source {
		output := agent.Push(Tick{Sample: sample, Ignition: true, SpeedKmh: 10})
		if output.Count > 0 {
			frame = output.Frames[0]
		}
	}
	decoded, err := Reconstruct(frame, timestamps)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != len(source) {
		t.Fatalf("reconstructed %d points, want %d", len(decoded), len(source))
	}
	for index := range source {
		if got := distanceMeters(source[index], decoded[index]); got > 10.1 {
			t.Fatalf("point %d reconstruction error %.3fm exceeds epsilon", index, got)
		}
	}
	if agent.LastMaxPositionErrorM() > 10.1 {
		t.Fatalf("reported error %.3fm exceeds epsilon", agent.LastMaxPositionErrorM())
	}
	if _, err := Reconstruct(frame, []int64{2, 1}); err != ErrInvalidTimeline {
		t.Fatalf("non-monotonic timeline error = %v", err)
	}
}

func referenceSimplify(samples []codec.Sample, epsilon float64) []codec.Sample {
	keep := make([]bool, len(samples))
	keep[0], keep[len(samples)-1] = true, true
	var visit func(int, int)
	visit = func(start, end int) {
		farthest, maximum := -1, epsilon
		for index := start + 1; index < end; index++ {
			if distance := perpendicularDistance(samples[index], samples[start], samples[end]); distance > maximum {
				farthest, maximum = index, distance
			}
		}
		if farthest >= 0 {
			keep[farthest] = true
			visit(start, farthest)
			visit(farthest, end)
		}
	}
	visit(0, len(samples)-1)
	result := make([]codec.Sample, 0, len(samples))
	for index, sample := range samples {
		if keep[index] {
			result = append(result, sample)
		}
	}
	return result
}

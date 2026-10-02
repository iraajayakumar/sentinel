package app

// package app

import (
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"google.golang.org/protobuf/proto"
)

const testVIN = "1M8GDM9AXKP042788"

func testProcessor() *Processor {
	return NewProcessor(adapters.NewRegistry(), TenantMap{testVIN: "northstar"}, 30_000)
}

func TestUnknownDialectIsReplayedAfterHotRegistration(t *testing.T) {
	registry := adapters.NewRegistry()
	processor := NewProcessor(registry, TenantMap{testVIN: "northstar"}, 30_000)
	unknown := frameRange(1, 1, codec.Sample{TimestampMS: 1_750_000_000})
	unknown.Dialect, unknown.SchemaVersion, unknown.SpeedValue = 2, 2, 50
	first := processor.ProcessFrame(unknown, []byte("encoded beta v2"), 4, 22, 1_750_000_001_000)
	if first.DLQ == nil || first.DLQ.Reason != ReasonUnknownDialect {
		t.Fatalf("unknown frame result = %+v", first)
	}
	spec := adapters.Spec{
		Dialect: 2, SchemaVersion: 2,
		FieldMapping:     map[string]string{"timestamp": "ts", "latitude": "lat", "longitude": "lon", "speed": "speed", "odometer": "odo", "ignition": "ignition", "dtc": "dtc"},
		TimestampScaleMS: 1000, SpeedScaleKmh: 1.609344, OdometerScaleM: 160.9344, CoordinateMode: "microdegrees",
	}
	if err := registry.Register(spec); err != nil {
		t.Fatal(err)
	}
	replayed := processor.ReplayUnknown(2)
	if len(replayed) != 1 || len(replayed[0].Events) != 1 || replayed[0].DLQ != nil {
		t.Fatalf("replay results = %+v", replayed)
	}
	if got := replayed[0].Events[0]; got.Dialect != 2 || got.TsMs != 1_750_000_000_000 || got.SpeedKmh != 80.4672 {
		t.Fatalf("replayed event = %+v", got)
	}
}

func frameRange(start, end uint64, samples ...codec.Sample) *sentinelv1.Frame {
	sequences := make([]uint64, len(samples))
	for index := range samples {
		sequences[index] = start
		if len(samples) > 1 {
			sequences[index] = start + uint64(index)*(end-start)/uint64(len(samples)-1)
		}
	}
	return &sentinelv1.Frame{
		Vin: testVIN, Dialect: 1, SchemaVersion: 1, SeqStart: start, SeqEnd: end,
		Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES, SampleSeq: sequences,
		Packed: codec.PackSamples(samples), SpeedValue: 20, Ignition: true,
	}
}

func TestProcessorDeduplicatesAndForwardsOnlyNovelOverlap(t *testing.T) {
	processor := testProcessor()
	first := frameRange(1, 10,
		codec.Sample{TimestampMS: 1_000, LatE6: 13_000_000, LonE6: 80_000_000},
		codec.Sample{TimestampMS: 10_000, LatE6: 13_000_010, LonE6: 80_000_010},
	)
	result := processor.ProcessFrame(first, []byte("first"), 0, 1, 11_000)
	if result.DLQ != nil || len(result.Events) != 2 || result.Events[0].Seq != 1 || result.Events[1].Seq != 10 {
		t.Fatalf("first frame result = %+v", result)
	}
	duplicate := processor.ProcessFrame(first, []byte("duplicate"), 0, 2, 12_000)
	if duplicate.Result != "dup" || len(duplicate.Events) != 0 || duplicate.DLQ != nil {
		t.Fatalf("duplicate result = %+v", duplicate)
	}
	overlap := frameRange(5, 15,
		codec.Sample{TimestampMS: 5_000, LatE6: 13_000_000, LonE6: 80_000_000},
		codec.Sample{TimestampMS: 12_000, LatE6: 13_000_020, LonE6: 80_000_020},
	)
	overlap.SampleSeq = []uint64{5, 12}
	conflict := processor.ProcessFrame(overlap, []byte("overlap"), 1, 9, 13_000)
	if conflict.DLQ == nil || conflict.DLQ.Reason != ReasonConflict || len(conflict.Events) != 1 || conflict.Events[0].Seq != 12 {
		t.Fatalf("partial overlap result = %+v", conflict)
	}
}

func TestProcessorHoldsKnownGapThenReleasesInSequenceOrder(t *testing.T) {
	processor := testProcessor()
	later := frameRange(11, 20, codec.Sample{TimestampMS: 12_000, LatE6: 13_000_000, LonE6: 80_000_000})
	if result := processor.ProcessFrame(later, nil, 0, 1, 12_000); len(result.Events) != 0 {
		t.Fatalf("event crossed a sequence gap: %+v", result.Events)
	}
	earlier := frameRange(1, 10,
		codec.Sample{TimestampMS: 1_000, LatE6: 13_000_000, LonE6: 80_000_000},
		codec.Sample{TimestampMS: 10_000, LatE6: 13_000_010, LonE6: 80_000_010},
	)
	result := processor.ProcessFrame(earlier, nil, 0, 2, 13_000)
	if len(result.Events) != 3 || result.Events[0].Seq != 1 || result.Events[1].Seq != 10 || result.Events[2].Seq != 11 {
		t.Fatalf("ordered events = %+v", result.Events)
	}
}

func TestProcessorTimeoutReleaseMarksLateArrival(t *testing.T) {
	processor := testProcessor()
	later := frameRange(11, 20, codec.Sample{TimestampMS: 12_000, LatE6: 13_000_000, LonE6: 80_000_000})
	processor.ProcessFrame(later, nil, 0, 1, 12_000)
	released := processor.Advance(testVIN, 42_000)
	if len(released) != 1 || released[0].Seq != 11 {
		t.Fatalf("timeout release = %+v", released)
	}
	late := frameRange(1, 10, codec.Sample{TimestampMS: 5_000, LatE6: 13_000_000, LonE6: 80_000_000})
	result := processor.ProcessFrame(late, nil, 0, 2, 43_000)
	if len(result.Events) != 1 || result.Events[0].Seq != 1 || !result.Events[0].Late {
		t.Fatalf("late event = %+v", result.Events)
	}
}

func TestProcessorRoutesInvalidFramesToDLQ(t *testing.T) {
	processor := testProcessor()
	frame := frameRange(1, 1, codec.Sample{TimestampMS: 1000})
	cases := []struct {
		name   string
		mutate func(*sentinelv1.Frame)
		want   string
	}{
		{"bad vin", func(frame *sentinelv1.Frame) { frame.Vin = "invalid" }, ReasonBadVIN},
		{"unknown dialect", func(frame *sentinelv1.Frame) { frame.SchemaVersion = 99 }, ReasonUnknownDialect},
		{"bad dtc", func(frame *sentinelv1.Frame) { frame.Dtc = []string{"X123"} }, ReasonBadDTC},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := proto.Clone(frame).(*sentinelv1.Frame)
			test.mutate(candidate)
			result := processor.ProcessFrame(candidate, []byte("original"), 3, 7, 9000)
			if result.DLQ == nil || result.DLQ.Reason != test.want || result.DLQ.Partition != 3 || result.DLQ.Offset != 7 {
				t.Fatalf("DLQ = %+v, want %s", result.DLQ, test.want)
			}
		})
	}
}

package adapters

import (
	"math"
	"reflect"
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/dtc"
)

func TestBuiltInAdaptersNormalizeDialectUnits(t *testing.T) {
	tests := []struct {
		name      string
		dialect   uint32
		timestamp int64
		latitude  int32
		longitude int32
		odometer  int64
		speed     float32
		baseLat   int32
		baseLon   int32
		wantTs    int64
		wantLat   int32
		wantLon   int32
		wantOdo   int64
		wantSpeed float32
	}{
		{"alpha", 1, 1_750_000_000_000, 13_080_000, 80_270_000, 50_000, 60, 0, 0, 1_750_000_000_000, 13_080_000, 80_270_000, 5_000_000, 60},
		{"beta", 2, 1_750_000_000, 13_080_000, 80_270_000, 31_069, 37.282272, 0, 0, 1_750_000_000_000, 13_080_000, 80_270_000, 5_000_071, 6},
		{"gamma", 3, 1_750_000_000_000, 7, -12, 5_000_000, 6000, 13_080_000, 80_270_000, 1_750_000_000_000, 13_150_000, 80_150_000, 5_000_000, 60},
	}
	registry := NewRegistry()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter, ok := registry.Lookup(test.dialect, 1)
			if !ok {
				t.Fatal("built-in adapter not registered")
			}
			frame := &sentinelv1.Frame{
				Vin: "1M8GDM9AXKP042788", Dialect: test.dialect, SchemaVersion: 1,
				SeqStart: 1, SeqEnd: 3, SampleSeq: []uint64{2},
				Packed:     codec.PackSamples([]codec.Sample{{TimestampMS: test.timestamp, LatE6: test.latitude, LonE6: test.longitude, OdoM: test.odometer}}),
				SpeedValue: test.speed, BaseLatE6: test.baseLat, BaseLonE6: test.baseLon, Ignition: true,
			}
			events, err := adapter.Normalize(frame, "northstar", 123)
			if err != nil || len(events) != 1 {
				t.Fatalf("Normalize = %d events, %v", len(events), err)
			}
			got := events[0]
			if got.TsMs != test.wantTs || got.LatE6 != test.wantLat || got.LonE6 != test.wantLon || got.OdoM != test.wantOdo || got.Seq != 2 || got.TenantId != "northstar" || got.IngestTsMs != 123 {
				t.Fatalf("normalized event = %+v", got)
			}
			if math.Abs(float64(got.SpeedKmh-test.wantSpeed)) > 0.01 {
				t.Fatalf("speed = %.5f, want %.5f", got.SpeedKmh, test.wantSpeed)
			}
		})
	}
}

func TestAdapterRejectsInvalidDTCAndSequence(t *testing.T) {
	adapter, _ := NewRegistry().Lookup(1, 1)
	frame := &sentinelv1.Frame{
		Vin: "1M8GDM9AXKP042788", Dialect: 1, SchemaVersion: 1, SeqStart: 1, SeqEnd: 1,
		SampleSeq: []uint64{2}, Dtc: []string{"X123"}, Packed: codec.PackSamples([]codec.Sample{{TimestampMS: 1}}),
	}
	if _, err := adapter.Normalize(frame, "tenant", 2); err == nil {
		t.Fatal("invalid DTC accepted")
	}
	frame.Dtc = nil
	if _, err := adapter.Normalize(frame, "tenant", 2); err == nil {
		t.Fatal("sample sequence outside frame range accepted")
	}
}

func TestGammaAdapterUnpacksDTCValues(t *testing.T) {
	packed, err := dtc.Pack([]string{"P0301", "U1000"})
	if err != nil {
		t.Fatal(err)
	}
	frame := &sentinelv1.Frame{
		Vin: "1M8GDM9AXKP042788", Dialect: 3, SchemaVersion: 1, SeqStart: 1, SeqEnd: 1,
		SampleSeq: []uint64{1}, PackedDtc: packed, BaseLatE6: 13_000_000, BaseLonE6: 80_000_000,
		Packed: codec.PackSamples([]codec.Sample{{TimestampMS: 1000}}),
	}
	adapter, _ := NewRegistry().Lookup(3, 1)
	events, err := adapter.Normalize(frame, "northstar", 2000)
	if err != nil || len(events) != 1 || !reflect.DeepEqual(events[0].Dtc, []string{"P0301", "U1000"}) {
		t.Fatalf("gamma DTC normalization = %+v, %v", events, err)
	}
}

func TestRegistryHotRegistrationPublishesVersionAtomically(t *testing.T) {
	registry := NewRegistry()
	if _, ok := registry.Lookup(2, 2); ok {
		t.Fatal("unknown version unexpectedly registered")
	}
	spec := Spec{
		Dialect: 2, SchemaVersion: 2, FieldMapping: map[string]string{
			"timestamp": "ts", "latitude": "lat", "longitude": "lon", "speed": "speed",
			"odometer": "odo", "ignition": "ignition", "dtc": "dtc",
		},
		TimestampScaleMS: 1000, SpeedScaleKmh: 1.609344, OdometerScaleM: 160.9344, CoordinateMode: "microdegrees",
	}
	if err := registry.Register(spec); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Lookup(2, 2); !ok {
		t.Fatal("registered adapter not visible")
	}
	if _, ok := registry.Lookup(1, 1); !ok {
		t.Fatal("hot registration removed a built-in adapter")
	}
}

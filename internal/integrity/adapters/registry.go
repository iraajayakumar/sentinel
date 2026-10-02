package adapters

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/dtc"
)

var ErrInvalidAdapter = errors.New("invalid adapter specification")
var ErrInvalidFrame = errors.New("invalid Frame structure")
var ErrInvalidDTC = errors.New("invalid DTC payload")

type Key struct {
	Dialect       uint32
	SchemaVersion uint32
}

type Adapter interface {
	Normalize(*sentinelv1.Frame, string, int64) ([]*sentinelv1.CanonicalEvent, error)
}

type Spec struct {
	Dialect          uint32            `json:"dialect"`
	SchemaVersion    uint32            `json:"schema_version"`
	FieldMapping     map[string]string `json:"field_mapping"`
	TimestampScaleMS float64           `json:"timestamp_scale_ms"`
	SpeedScaleKmh    float64           `json:"speed_scale_kmh"`
	OdometerScaleM   float64           `json:"odometer_scale_m"`
	CoordinateMode   string            `json:"coordinate_mode"`
}

type adapter struct{ spec Spec }

type snapshot struct{ adapters map[Key]Adapter }

type Registry struct {
	mu      sync.Mutex
	current atomic.Pointer[snapshot]
}

func NewRegistry() *Registry {
	registry := &Registry{}
	initial := &snapshot{adapters: make(map[Key]Adapter, 3)}
	initial.adapters[Key{1, 1}] = adapter{Spec{Dialect: 1, SchemaVersion: 1, TimestampScaleMS: 1, SpeedScaleKmh: 1, OdometerScaleM: 100, CoordinateMode: "microdegrees"}}
	initial.adapters[Key{2, 1}] = adapter{Spec{Dialect: 2, SchemaVersion: 1, TimestampScaleMS: 1000, SpeedScaleKmh: 1.609344 / 10, OdometerScaleM: 160.9344, CoordinateMode: "microdegrees"}}
	initial.adapters[Key{3, 1}] = adapter{Spec{Dialect: 3, SchemaVersion: 1, TimestampScaleMS: 1, SpeedScaleKmh: 0.01, OdometerScaleM: 1, CoordinateMode: "offset_centidegrees"}}
	registry.current.Store(initial)
	return registry
}

func (registry *Registry) Lookup(dialect, version uint32) (Adapter, bool) {
	current := registry.current.Load()
	value, ok := current.adapters[Key{Dialect: dialect, SchemaVersion: version}]
	return value, ok
}

// Register publishes an immutable registry snapshot; concurrent readers see
// either the old or new adapter set, with O(1) lookup and O(n) registration space/time.
func (registry *Registry) Register(spec Spec) error {
	if err := validateSpec(spec); err != nil {
		return err
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	previous := registry.current.Load()
	updated := &snapshot{adapters: make(map[Key]Adapter, len(previous.adapters)+1)}
	for key, value := range previous.adapters {
		updated.adapters[key] = value
	}
	updated.adapters[Key{Dialect: spec.Dialect, SchemaVersion: spec.SchemaVersion}] = adapter{spec: spec}
	registry.current.Store(updated)
	return nil
}

func validateSpec(spec Spec) error {
	if spec.Dialect < 1 || spec.Dialect > 3 || spec.SchemaVersion < 1 || !positiveFinite(spec.TimestampScaleMS) || !positiveFinite(spec.SpeedScaleKmh) || !positiveFinite(spec.OdometerScaleM) {
		return ErrInvalidAdapter
	}
	if spec.CoordinateMode != "microdegrees" && spec.CoordinateMode != "offset_centidegrees" {
		return ErrInvalidAdapter
	}
	for _, field := range []string{"timestamp", "latitude", "longitude", "speed", "odometer", "ignition", "dtc"} {
		if spec.FieldMapping[field] == "" {
			return fmt.Errorf("%w: missing field mapping for %s", ErrInvalidAdapter, field)
		}
	}
	return nil
}

func positiveFinite(value float64) bool {
	return value > 0 && !math.IsInf(value, 0) && !math.IsNaN(value)
}

func (current adapter) Normalize(frame *sentinelv1.Frame, tenantID string, ingestTs int64) ([]*sentinelv1.CanonicalEvent, error) {
	if frame == nil || frame.Dialect != current.spec.Dialect || frame.SchemaVersion != current.spec.SchemaVersion {
		return nil, ErrInvalidFrame
	}
	samples, err := codec.UnpackSamples(frame.Packed)
	if err != nil {
		return nil, fmt.Errorf("%w: decode samples: %v", ErrInvalidFrame, err)
	}
	if len(frame.SampleSeq) != len(samples) || len(samples) == 0 || math.IsNaN(float64(frame.SpeedValue)) || math.IsInf(float64(frame.SpeedValue), 0) || frame.SpeedValue < 0 {
		return nil, ErrInvalidFrame
	}
	if len(frame.PackedDtc) > 0 && (frame.Dialect != 3 || len(frame.Dtc) > 0 || len(frame.PackedDtc)%2 != 0) {
		return nil, ErrInvalidDTC
	}
	dtcCodes := frame.Dtc
	if len(frame.PackedDtc) != 0 {
		var unpackErr error
		dtcCodes, unpackErr = dtc.Unpack(frame.PackedDtc)
		if unpackErr != nil {
			return nil, fmt.Errorf("%w: packed payload: %v", ErrInvalidDTC, unpackErr)
		}
	}
	for _, value := range dtcCodes {
		if _, ok := dtc.Parse(value); !ok {
			return nil, fmt.Errorf("%w: %q", ErrInvalidDTC, value)
		}
	}
	events := make([]*sentinelv1.CanonicalEvent, len(samples))
	for index, sample := range samples {
		sequence := frame.SampleSeq[index]
		if sequence < frame.SeqStart || sequence > frame.SeqEnd || index > 0 && sequence <= frame.SampleSeq[index-1] {
			return nil, ErrInvalidFrame
		}
		if sample.TimestampMS <= 0 || index > 0 && sample.TimestampMS <= samples[index-1].TimestampMS {
			return nil, ErrInvalidFrame
		}
		latitude, longitude := sample.LatE6, sample.LonE6
		if current.spec.CoordinateMode == "offset_centidegrees" {
			latitude = frame.BaseLatE6 + latitude*10_000
			longitude = frame.BaseLonE6 + longitude*10_000
		}
		if latitude < -90_000_000 || latitude > 90_000_000 || longitude < -180_000_000 || longitude > 180_000_000 {
			return nil, ErrInvalidFrame
		}
		timestamp := int64(math.Round(float64(sample.TimestampMS) * current.spec.TimestampScaleMS))
		speed := float32(float64(frame.SpeedValue) * current.spec.SpeedScaleKmh)
		odometer := int64(math.Round(float64(sample.OdoM) * current.spec.OdometerScaleM))
		events[index] = &sentinelv1.CanonicalEvent{
			Vin: frame.Vin, TenantId: tenantID, TsMs: timestamp, LatE6: latitude, LonE6: longitude,
			SpeedKmh: speed, OdoM: odometer, Ignition: frame.Ignition, Dtc: append([]string(nil), dtcCodes...),
			Evt: frame.Evt, Seq: sequence, Dialect: frame.Dialect, IngestTsMs: ingestTs,
		}
	}
	return events, nil
}

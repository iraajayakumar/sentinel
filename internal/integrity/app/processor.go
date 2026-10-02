package app

// package app

import (
	"errors"
	"fmt"
	"sort"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
	"github.com/iraajayakumar/sentinel/internal/integrity/domain"
	"github.com/iraajayakumar/sentinel/pkg/dedup"
	"github.com/iraajayakumar/sentinel/pkg/vin"
	"google.golang.org/protobuf/proto"
)

const (
	ReasonBadVIN         = "BAD_VIN"
	ReasonBadSchema      = "BAD_SCHEMA"
	ReasonUnknownDialect = "UNKNOWN_DIALECT"
	ReasonAdapterError   = "ADAPTER_ERROR"
	ReasonBadDTC         = "BAD_DTC"
	ReasonConflict       = "CONFLICT"
)

type TenantResolver interface {
	TenantForVIN(string) (string, bool)
}

type TenantMap map[string]string

func (tenants TenantMap) TenantForVIN(vehicleVIN string) (string, bool) {
	tenant, ok := tenants[vehicleVIN]
	return tenant, ok
}

type ProcessResult struct {
	Events      []*sentinelv1.CanonicalEvent
	DLQ         *sentinelv1.DeadLetter
	Result      string
	HoldSeconds float64
}

type vehicleState struct {
	sequences *dedup.Set
	reorder   *domain.ReorderBuffer
	streamMS  int64
}

type pendingUnknown struct {
	frame     *sentinelv1.Frame
	original  []byte
	partition int32
	offset    int64
	ingestMS  int64
}

// Processor owns its vehicle maps and must be called by one goroutine per
// Kafka partition. Each accepted frame costs O(log k + k + p log p) time, where
// k <= 64 sequence gaps and p is the pending reorder window; memory is O(k+p).
type Processor struct {
	registry *adapters.Registry
	tenants  TenantResolver
	vehicles map[string]*vehicleState
	lateness int64
	unknown  map[uint32][]pendingUnknown
	unknownN int
}

func NewProcessor(registry *adapters.Registry, tenants TenantResolver, allowedLatenessMS int64) *Processor {
	return &Processor{registry: registry, tenants: tenants, vehicles: make(map[string]*vehicleState), lateness: allowedLatenessMS, unknown: make(map[uint32][]pendingUnknown)}
}

func (processor *Processor) ProcessFrame(frame *sentinelv1.Frame, original []byte, partition int32, offset int64, ingestMS int64) ProcessResult {
	if frame == nil || frame.Dialect < 1 || frame.Dialect > 3 || frame.SchemaVersion == 0 || frame.SeqStart == 0 || frame.SeqStart > frame.SeqEnd || frame.Kind < sentinelv1.FrameKind_FRAME_KIND_SAMPLES || frame.Kind > sentinelv1.FrameKind_FRAME_KIND_CRITICAL {
		return processor.deadLetter(ReasonBadSchema, original, partition, offset)
	}
	if !vin.Validate(frame.Vin) {
		return processor.deadLetter(ReasonBadVIN, original, partition, offset)
	}
	tenant, ok := processor.tenants.TenantForVIN(frame.Vin)
	if !ok || tenant == "" {
		return processor.deadLetter(ReasonBadSchema, original, partition, offset)
	}
	adapter, ok := processor.registry.Lookup(frame.Dialect, frame.SchemaVersion)
	if !ok {
		processor.rememberUnknown(frame, original, partition, offset, ingestMS)
		return processor.deadLetter(ReasonUnknownDialect, original, partition, offset)
	}
	events, err := normalizeSafely(adapter, frame, tenant, ingestMS)
	if err != nil {
		if errors.Is(err, adapters.ErrInvalidDTC) {
			return processor.deadLetter(ReasonBadDTC, original, partition, offset)
		}
		if errors.Is(err, adapters.ErrInvalidFrame) {
			return processor.deadLetter(ReasonBadSchema, original, partition, offset)
		}
		return processor.deadLetter(ReasonAdapterError, original, partition, offset)
	}
	state := processor.vehicles[frame.Vin]
	if state == nil {
		state = &vehicleState{sequences: dedup.NewSet(dedup.DefaultMaxGaps), reorder: domain.NewReorderBuffer(processor.lateness)}
		processor.vehicles[frame.Vin] = state
	}
	classification, novel := state.sequences.Insert(frame.SeqStart, frame.SeqEnd)
	if classification == dedup.Duplicate {
		return ProcessResult{Result: "dup"}
	}
	result := ProcessResult{Result: "ok"}
	if classification == dedup.Conflict {
		result.DLQ = &sentinelv1.DeadLetter{Reason: ReasonConflict, Original: append([]byte(nil), original...), Partition: partition, Offset: offset}
	}
	newEvents := make([]*sentinelv1.CanonicalEvent, 0, len(events))
	for _, event := range events {
		if !containsSequence(novel, event.Seq) {
			continue
		}
		if event.TsMs > state.streamMS {
			state.streamMS = event.TsMs
		}
		newEvents = append(newEvents, event)
	}
	result.Events = state.reorder.PushBatch(newEvents, state.sequences.ContiguousUpTo(), state.streamMS)
	result.HoldSeconds = float64(state.reorder.TakeLastHoldMillis()) / 1000
	return result
}

func (processor *Processor) ReplayUnknown(dialect uint32) []ProcessResult {
	pending := processor.unknown[dialect]
	delete(processor.unknown, dialect)
	processor.unknownN -= len(pending)
	sort.Slice(pending, func(left, right int) bool {
		if pending[left].partition != pending[right].partition {
			return pending[left].partition < pending[right].partition
		}
		return pending[left].offset < pending[right].offset
	})
	results := make([]ProcessResult, 0, len(pending))
	for _, current := range pending {
		results = append(results, processor.ProcessFrame(current.frame, current.original, current.partition, current.offset, current.ingestMS))
	}
	return results
}

func (processor *Processor) rememberUnknown(frame *sentinelv1.Frame, original []byte, partition int32, offset, ingestMS int64) {
	const maxPendingUnknown = 1024
	if processor.unknownN >= maxPendingUnknown {
		return
	}
	clone := proto.Clone(frame).(*sentinelv1.Frame)
	processor.unknown[frame.Dialect] = append(processor.unknown[frame.Dialect], pendingUnknown{
		frame: clone, original: append([]byte(nil), original...), partition: partition, offset: offset, ingestMS: ingestMS,
	})
	processor.unknownN++
}

func (processor *Processor) Advance(vehicleVIN string, streamTimeMS int64) []*sentinelv1.CanonicalEvent {
	state := processor.vehicles[vehicleVIN]
	if state == nil {
		return nil
	}
	if streamTimeMS > state.streamMS {
		state.streamMS = streamTimeMS
	}
	return state.reorder.Advance(state.sequences.ContiguousUpTo(), state.streamMS)
}

func (processor *Processor) deadLetter(reason string, original []byte, partition int32, offset int64) ProcessResult {
	return ProcessResult{Result: "dlq", DLQ: &sentinelv1.DeadLetter{Reason: reason, Original: append([]byte(nil), original...), Partition: partition, Offset: offset}}
}

func normalizeSafely(current adapters.Adapter, frame *sentinelv1.Frame, tenant string, ingestMS int64) (events []*sentinelv1.CanonicalEvent, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			events = nil
			err = fmt.Errorf("adapter panic: %v", recovered)
		}
	}()
	return current.Normalize(frame, tenant, ingestMS)
}

func containsSequence(ranges []dedup.Range, sequence uint64) bool {
	for _, current := range ranges {
		if sequence >= current.Start && sequence <= current.End {
			return true
		}
	}
	return false
}

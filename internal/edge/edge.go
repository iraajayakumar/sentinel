package edge

import (
	"errors"
	"math"
	"unsafe"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	dtccode "github.com/iraajayakumar/sentinel/pkg/dtc"
)

var ErrInvalidConfig = errors.New("invalid edge configuration")
var ErrInvalidTimeline = errors.New("reconstruction timestamps must be increasing")

type Config struct {
	PositionThresholdM float64
	SpeedThresholdKmh  float64
	SoCThresholdPct    float64
	EpsilonM           float64
	FlushTicks         uint64
	HeartbeatTicks     uint64
	VIN                string
	Dialect            uint32
	SchemaVersion      uint32
}

type Tick struct {
	Sample   codec.Sample
	SpeedKmh float64
	SoCPct   float64
	Ignition bool
	DTC      []string
	Event    sentinelv1.EventType
}

type Output struct {
	Frames [2]*sentinelv1.Frame
	Count  int
}

type Agent struct {
	config          Config
	sequence        uint64
	windowStart     uint64
	pending         []codec.Sample
	lastTick        Tick
	hasTick         bool
	lastEmitted     Tick
	pendingSeq      []uint64
	pendingSpeed    []float32
	pendingIgnition []bool
	hasEmitted      bool
	lastHeartbeat   uint64
	lastErrorM      float64
	origin          codec.Sample
	hasOrigin       bool
}

func New(config Config) (*Agent, error) {
	if config.VIN == "" || config.PositionThresholdM < 0 || config.SpeedThresholdKmh < 0 || config.SoCThresholdPct < 0 || config.EpsilonM < 0 || config.FlushTicks == 0 || config.HeartbeatTicks == 0 {
		return nil, ErrInvalidConfig
	}
	return &Agent{
		config: config, pending: make([]codec.Sample, 0, config.FlushTicks), pendingSeq: make([]uint64, 0, config.FlushTicks),
		pendingSpeed: make([]float32, 0, config.FlushTicks), pendingIgnition: make([]bool, 0, config.FlushTicks),
	}, nil
}

// pending ordinary window and the current safety event. Normal processing is
// O(n log n) average and O(n^2) worst for n buffered points; storage is O(n).
func (agent *Agent) Push(tick Tick) Output {
	agent.sequence++
	if !agent.hasOrigin {
		agent.origin, agent.hasOrigin = tick.Sample, true
	}
	agent.lastTick, agent.hasTick = tick, true
	if agent.windowStart == 0 {
		agent.windowStart = agent.sequence
	}
	var output Output
	if isSafetyEvent(tick.Event) {
		if frame, ok := agent.flush(agent.sequence - 1); ok {
			output.Frames[output.Count] = frame
			output.Count++
		}
		output.Frames[output.Count] = agent.frame([]codec.Sample{tick.Sample}, []uint64{agent.sequence}, []float32{float32(tick.SpeedKmh)}, []bool{tick.Ignition}, agent.sequence, agent.sequence, sentinelv1.FrameKind_FRAME_KIND_CRITICAL, tick.Event, tick.DTC)
		output.Count++
		agent.remember(tick)
		agent.resetWindow(agent.sequence + 1)
		return output
	}
	windowAge := agent.sequence - agent.windowStart + 1
	unchangedParked := agent.hasEmitted && !tick.Ignition && !agent.lastEmitted.Ignition && math.Abs(tick.SpeedKmh-agent.lastEmitted.SpeedKmh) < agent.config.SpeedThresholdKmh && math.Abs(tick.SoCPct-agent.lastEmitted.SoCPct) < agent.config.SoCThresholdPct && equalStrings(tick.DTC, agent.lastEmitted.DTC)
	if unchangedParked {
		if windowAge >= agent.config.HeartbeatTicks && agent.sequence-agent.lastHeartbeat >= agent.config.HeartbeatTicks {
			frame := agent.frame([]codec.Sample{tick.Sample}, []uint64{agent.sequence}, []float32{float32(tick.SpeedKmh)}, []bool{tick.Ignition}, agent.windowStart, agent.sequence, sentinelv1.FrameKind_FRAME_KIND_HEARTBEAT, sentinelv1.EventType_EVENT_TYPE_UNSPECIFIED, nil)
			output.Frames[output.Count] = frame
			output.Count++
			agent.lastHeartbeat = agent.sequence
			agent.resetWindow(agent.sequence + 1)
		}
		return output
	}

	emit := agent.shouldEmit(tick)
	if emit {
		agent.pending = append(agent.pending, tick.Sample)
		agent.pendingSeq = append(agent.pendingSeq, agent.sequence)
		agent.pendingSpeed = append(agent.pendingSpeed, float32(tick.SpeedKmh))
		agent.pendingIgnition = append(agent.pendingIgnition, tick.Ignition)
		agent.remember(tick)
	}
	if !tick.Ignition && !emit && windowAge >= agent.config.HeartbeatTicks && agent.sequence-agent.lastHeartbeat >= agent.config.HeartbeatTicks {
		frame := agent.frame([]codec.Sample{tick.Sample}, []uint64{agent.sequence}, []float32{float32(tick.SpeedKmh)}, []bool{tick.Ignition}, agent.windowStart, agent.sequence, sentinelv1.FrameKind_FRAME_KIND_HEARTBEAT, sentinelv1.EventType_EVENT_TYPE_UNSPECIFIED, nil)
		output.Frames[output.Count] = frame
		output.Count++
		agent.lastHeartbeat = agent.sequence
		agent.resetWindow(agent.sequence + 1)
		return output
	}
	if tick.Ignition && windowAge >= agent.config.FlushTicks {
		if frame, ok := agent.flush(agent.sequence); ok {
			output.Frames[output.Count] = frame
			output.Count++
		}
		agent.resetWindow(agent.sequence + 1)
	}
	return output
}

func (agent *Agent) shouldEmit(tick Tick) bool {
	if !agent.hasEmitted {
		return true
	}
	distance := distanceMeters(agent.lastEmitted.Sample, tick.Sample)
	if distance >= agent.config.PositionThresholdM || math.Abs(tick.SpeedKmh-agent.lastEmitted.SpeedKmh) >= agent.config.SpeedThresholdKmh || math.Abs(tick.SoCPct-agent.lastEmitted.SoCPct) >= agent.config.SoCThresholdPct || tick.Ignition != agent.lastEmitted.Ignition || !equalStrings(tick.DTC, agent.lastEmitted.DTC) {
		return true
	}
	return false
}

func (agent *Agent) remember(tick Tick) {
	agent.lastEmitted = tick
	agent.hasEmitted = true
}

func (agent *Agent) flush(seqEnd uint64) (*sentinelv1.Frame, bool) {
	if seqEnd < agent.windowStart || !agent.hasTick {
		return nil, false
	}
	if len(agent.pending) == 0 {
		agent.pending = append(agent.pending, agent.lastTick.Sample)
		agent.pendingSeq = append(agent.pendingSeq, seqEnd)
		agent.pendingSpeed = append(agent.pendingSpeed, float32(agent.lastTick.SpeedKmh))
		agent.pendingIgnition = append(agent.pendingIgnition, agent.lastTick.Ignition)
	}
	samples := simplify(agent.pending, agent.config.EpsilonM)
	retained := retainedIndices(agent.pending, samples)
	sampleSeq := selectUint64(agent.pendingSeq, retained)
	sampleSpeed := selectFloat32(agent.pendingSpeed, retained)
	sampleIgnition := selectBool(agent.pendingIgnition, retained)
	agent.lastErrorM = maxReconstructionError(agent.pending, samples)
	frame := agent.frame(samples, sampleSeq, sampleSpeed, sampleIgnition, agent.windowStart, seqEnd, sentinelv1.FrameKind_FRAME_KIND_SAMPLES, sentinelv1.EventType_EVENT_TYPE_UNSPECIFIED, nil)
	agent.pending = agent.pending[:0]
	agent.pendingSeq = agent.pendingSeq[:0]
	agent.pendingSpeed = agent.pendingSpeed[:0]
	agent.pendingIgnition = agent.pendingIgnition[:0]
	return frame, true
}

// LastMaxPositionErrorM reports the source-window error measured by the most
// recent simplification. It is intended for the simulator measurement harness.
func (agent *Agent) LastMaxPositionErrorM() float64 { return agent.lastErrorM }

// EstimatedRetainedBytes counts the agent value and its preallocated sample
// window. It excludes allocator headers and shared configuration strings.
func (agent *Agent) EstimatedRetainedBytes() uint64 {
	return uint64(unsafe.Sizeof(*agent) + uintptr(cap(agent.pending))*unsafe.Sizeof(codec.Sample{}) + uintptr(cap(agent.pendingSeq))*unsafe.Sizeof(uint64(0)) + uintptr(cap(agent.pendingSpeed))*unsafe.Sizeof(float32(0)) + uintptr(cap(agent.pendingIgnition))*unsafe.Sizeof(bool(false)))
}

// Decode reconstructs the retained points from a Frame in O(n) time and space.
func Decode(frame *sentinelv1.Frame) ([]codec.Sample, error) {
	if frame == nil {
		return nil, codec.ErrMalformed
	}
	samples, err := codec.UnpackSamples(frame.Packed)
	if err != nil {
		return nil, err
	}
	return decodeDialect(frame, samples), nil
}

// Reconstruct linearly interpolates retained coordinates and odometer readings
// at requested timestamps in O(n+m) time and O(m) space, where n is the number
// of retained points and m is the number of requested timestamps.
func Reconstruct(frame *sentinelv1.Frame, timestamps []int64) ([]codec.Sample, error) {
	points, err := Decode(frame)
	if err != nil {
		return nil, err
	}
	for index := 1; index < len(timestamps); index++ {
		if timestamps[index] < timestamps[index-1] {
			return nil, ErrInvalidTimeline
		}
	}
	result := make([]codec.Sample, len(timestamps))
	if len(points) == 0 {
		if len(timestamps) != 0 {
			return nil, codec.ErrMalformed
		}
		return result, nil
	}
	segment := 0
	for index, timestamp := range timestamps {
		for segment+1 < len(points)-1 && timestamp > points[segment+1].TimestampMS {
			segment++
		}
		first, second := points[segment], points[min(segment+1, len(points)-1)]
		fraction := float64(0)
		if second.TimestampMS != first.TimestampMS {
			fraction = float64(timestamp-first.TimestampMS) / float64(second.TimestampMS-first.TimestampMS)
			fraction = math.Max(0, math.Min(1, fraction))
		}
		result[index] = codec.Sample{
			TimestampMS: timestamp,
			LatE6:       int32(math.Round(float64(first.LatE6) + fraction*(float64(second.LatE6)-float64(first.LatE6)))),
			LonE6:       int32(math.Round(float64(first.LonE6) + fraction*(float64(second.LonE6)-float64(first.LonE6)))),
			OdoM:        int64(math.Round(float64(first.OdoM) + fraction*(float64(second.OdoM)-float64(first.OdoM)))),
		}
	}
	return result, nil
}

func (agent *Agent) frame(samples []codec.Sample, sampleSeq []uint64, sampleSpeed []float32, sampleIgnition []bool, seqStart, seqEnd uint64, kind sentinelv1.FrameKind, event sentinelv1.EventType, dtc []string) *sentinelv1.Frame {
	wireSamples := make([]codec.Sample, len(samples))
	copy(wireSamples, samples)
	wireSpeeds := append([]float32(nil), sampleSpeed...)
	for index := range wireSamples {
		switch agent.config.Dialect {
		case 2:
			wireSpeeds[index] *= 0.6213712 * 10
		case 3:
			wireSpeeds[index] *= 100
		}
		switch agent.config.Dialect {
		case 2:
			wireSamples[index].TimestampMS /= 1000
			wireSamples[index].OdoM = int64(math.Round(float64(wireSamples[index].OdoM) / 1609.344 * 10))
		case 1:
			wireSamples[index].OdoM = int64(math.Round(float64(wireSamples[index].OdoM) / 100))
		case 3:
			wireSamples[index].LatE6 = int32(math.Round(float64(wireSamples[index].LatE6-agent.origin.LatE6) / 10000))
			wireSamples[index].LonE6 = int32(math.Round(float64(wireSamples[index].LonE6-agent.origin.LonE6) / 10000))
		}
	}
	speedValue := float32(0)
	ignition := false
	if len(wireSpeeds) > 0 {
		speedValue = wireSpeeds[len(wireSpeeds)-1]
		ignition = sampleIgnition[len(sampleIgnition)-1]
	}
	frame := &sentinelv1.Frame{
		Vin: agent.config.VIN, Dialect: agent.config.Dialect, SchemaVersion: agent.config.SchemaVersion,
		SeqStart: seqStart, SeqEnd: seqEnd, Kind: kind, Evt: event,
		Packed: codec.PackSamples(wireSamples), SpeedValue: speedValue, Ignition: ignition, SampleSeq: append([]uint64(nil), sampleSeq...),
		SampleSpeedValue: wireSpeeds, SampleIgnition: append([]bool(nil), sampleIgnition...),
	}
	if agent.config.Dialect == 3 {
		if packedDTC, err := dtccode.Pack(dtc); err == nil {
			frame.PackedDtc = packedDTC
		} else {
			frame.Dtc = append([]string(nil), dtc...)
		}
	} else {
		frame.Dtc = append([]string(nil), dtc...)
	}
	if len(samples) != 0 {
		frame.BaseTsMs, frame.BaseLatE6, frame.BaseLonE6, frame.BaseOdoM = wireSamples[0].TimestampMS, wireSamples[0].LatE6, wireSamples[0].LonE6, wireSamples[0].OdoM
		if agent.config.Dialect == 3 {
			frame.BaseLatE6, frame.BaseLonE6 = agent.origin.LatE6, agent.origin.LonE6
		}
	}
	return frame
}

func decodeDialect(frame *sentinelv1.Frame, samples []codec.Sample) []codec.Sample {
	for index := range samples {
		switch frame.Dialect {
		case 2:
			samples[index].TimestampMS *= 1000
			samples[index].OdoM = int64(math.Round(float64(samples[index].OdoM) / 10 * 1609.344))
		case 1:
			samples[index].OdoM *= 100
		case 3:
			samples[index].LatE6 = frame.BaseLatE6 + samples[index].LatE6*10000
			samples[index].LonE6 = frame.BaseLonE6 + samples[index].LonE6*10000
		}
	}
	return samples
}

func (agent *Agent) resetWindow(next uint64) {
	agent.windowStart = next
	agent.pending = agent.pending[:0]
	agent.pendingSeq = agent.pendingSeq[:0]
	agent.pendingSpeed = agent.pendingSpeed[:0]
	agent.pendingIgnition = agent.pendingIgnition[:0]
	agent.hasTick = false
}

func retainedIndices(source []codec.Sample, retained []codec.Sample) []int {
	result := make([]int, 0, len(retained))
	searchFrom := 0
	for _, sample := range retained {
		for searchFrom < len(source) && source[searchFrom] != sample {
			searchFrom++
		}
		if searchFrom == len(source) {
			return nil
		}
		result = append(result, searchFrom)
		searchFrom++
	}
	return result
}

func selectUint64(source []uint64, indexes []int) []uint64 {
	result := make([]uint64, len(indexes))
	for index, sourceIndex := range indexes {
		result[index] = source[sourceIndex]
	}
	return result
}

func selectFloat32(source []float32, indexes []int) []float32 {
	result := make([]float32, len(indexes))
	for index, sourceIndex := range indexes {
		result[index] = source[sourceIndex]
	}
	return result
}

func selectBool(source []bool, indexes []int) []bool {
	result := make([]bool, len(indexes))
	for index, sourceIndex := range indexes {
		result[index] = source[sourceIndex]
	}
	return result
}

// simplify uses an explicit stack so long tracks cannot exhaust the call stack.
func simplify(samples []codec.Sample, epsilon float64) []codec.Sample {
	if len(samples) < 3 || epsilon <= 0 {
		return samples
	}
	keep := make([]bool, len(samples))
	keep[0], keep[len(samples)-1] = true, true
	stack := make([][2]int, 1, len(samples))
	stack[0] = [2]int{0, len(samples) - 1}
	for len(stack) > 0 {
		last := len(stack) - 1
		span := stack[last]
		stack = stack[:last]
		farthest, maximum := -1, epsilon
		for index := span[0] + 1; index < span[1]; index++ {
			distance := perpendicularDistance(samples[index], samples[span[0]], samples[span[1]])
			if distance > maximum {
				farthest, maximum = index, distance
			}
		}
		if farthest >= 0 {
			keep[farthest] = true
			stack = append(stack, [2]int{span[0], farthest}, [2]int{farthest, span[1]})
		}
	}
	result := make([]codec.Sample, 0, len(samples))
	for index, sample := range samples {
		if keep[index] {
			result = append(result, sample)
		}
	}
	return result
}

func perpendicularDistance(point, start, end codec.Sample) float64 {
	latScale := 111_320.0 / 1_000_000
	lonScale := latScale * math.Cos(float64(start.LatE6)/1_000_000*math.Pi/180)
	px, py := (float64(point.LonE6)-float64(start.LonE6))*lonScale, (float64(point.LatE6)-float64(start.LatE6))*latScale
	ex, ey := (float64(end.LonE6)-float64(start.LonE6))*lonScale, (float64(end.LatE6)-float64(start.LatE6))*latScale
	lengthSquared := ex*ex + ey*ey
	if lengthSquared == 0 {
		return math.Hypot(px, py)
	}
	fraction := math.Max(0, math.Min(1, (px*ex+py*ey)/lengthSquared))
	return math.Hypot(px-fraction*ex, py-fraction*ey)
}

func distanceMeters(first, second codec.Sample) float64 {
	return perpendicularDistance(second, first, first)
}

func maxReconstructionError(source, retained []codec.Sample) float64 {
	if len(retained) < 2 {
		return 0
	}
	maximum, segment := 0.0, 0
	for _, sample := range source {
		for segment+1 < len(retained)-1 && sample.TimestampMS > retained[segment+1].TimestampMS {
			segment++
		}
		distance := perpendicularDistance(sample, retained[segment], retained[segment+1])
		if distance > maximum {
			maximum = distance
		}
	}
	return maximum
}

func isSafetyEvent(event sentinelv1.EventType) bool {
	switch event {
	case sentinelv1.EventType_EVENT_TYPE_HARSH_BRAKE,
		sentinelv1.EventType_EVENT_TYPE_HARSH_ACCEL,
		sentinelv1.EventType_EVENT_TYPE_IGN_ON,
		sentinelv1.EventType_EVENT_TYPE_IGN_OFF,
		sentinelv1.EventType_EVENT_TYPE_DTC_SET:
		return true
	default:
		return false
	}
}

func equalStrings(first, second []string) bool {
	if len(first) != len(second) {
		return false
	}
	for index := range first {
		if first[index] != second[index] {
			return false
		}
	}
	return true
}

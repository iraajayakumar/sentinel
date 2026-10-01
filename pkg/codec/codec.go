// Package codec implements allocation-conscious zigzag/varint and delta codecs.
package codec

import (
	"errors"
	"math"
)

var ErrMalformed = errors.New("malformed varint payload")

// Sample is one losslessly packed telemetry point.
type Sample struct {
	TimestampMS int64
	LatE6       int32
	LonE6       int32
	OdoM        int64
}

// AppendVarint appends signed zigzag-encoded value to dst in O(1) time and O(1) space.
func AppendVarint(dst []byte, value int64) []byte {
	encoded := uint64(value<<1) ^ uint64(value>>63)
	for encoded >= 0x80 {
		dst = append(dst, byte(encoded)|0x80)
		encoded >>= 7
	}
	return append(dst, byte(encoded))
}

// ReadVarint decodes one signed zigzag varint in O(1) time and O(1) space.
func ReadVarint(data []byte) (int64, int, error) {
	var encoded uint64
	for index := 0; index < 10; index++ {
		if index >= len(data) {
			return 0, 0, ErrMalformed
		}
		current := data[index]
		if index == 9 && current > 1 {
			return 0, 0, ErrMalformed
		}
		encoded |= uint64(current&0x7f) << (7 * index)
		if current < 0x80 {
			if index > 0 && current == 0 {
				return 0, 0, ErrMalformed
			}
			decoded := int64(encoded >> 1)
			if encoded&1 != 0 {
				decoded = ^decoded
			}
			return decoded, index + 1, nil
		}
	}
	return 0, 0, ErrMalformed
}

// EncodeDelta encodes an int64 series as deltas from the previous value, O(n) time/space.
func EncodeDelta(values []int64) []byte {
	result := make([]byte, 0, len(values)*2)
	previous := int64(0)
	for _, value := range values {
		result = AppendVarint(result, value-previous)
		previous = value
	}
	return result
}

// DecodeDelta decodes count delta values and rejects malformed or trailing bytes.
// It takes O(n) time and O(n) output space.
func DecodeDelta(data []byte, count int) ([]int64, error) {
	if count < 0 || count > len(data) {
		return nil, ErrMalformed
	}
	result := make([]int64, count)
	previous, offset := int64(0), 0
	for index := range result {
		delta, size, err := ReadVarint(data[offset:])
		if err != nil {
			return nil, err
		}
		offset += size
		previous += delta
		result[index] = previous
	}
	if offset != len(data) {
		return nil, ErrMalformed
	}
	return result, nil
}

// EncodeDeltaOfDelta encodes second-order differences in O(n) time/space.
func EncodeDeltaOfDelta(values []int64) []byte {
	result := make([]byte, 0, len(values)*2)
	previous, previousDelta := int64(0), int64(0)
	for _, value := range values {
		delta := value - previous
		result = AppendVarint(result, delta-previousDelta)
		previous, previousDelta = value, delta
	}
	return result
}

// DecodeDeltaOfDelta restores a second-order delta series in O(n) time/space.
func DecodeDeltaOfDelta(data []byte, count int) ([]int64, error) {
	if count < 0 || count > len(data) {
		return nil, ErrMalformed
	}
	result := make([]int64, count)
	previous, previousDelta, offset := int64(0), int64(0), 0
	for index := range result {
		deltaDelta, size, err := ReadVarint(data[offset:])
		if err != nil {
			return nil, err
		}
		offset += size
		previousDelta += deltaDelta
		previous += previousDelta
		result[index] = previous
	}
	if offset != len(data) {
		return nil, ErrMalformed
	}
	return result, nil
}

// Microdegrees converts decimal degrees to rounded integer microdegrees.
func Microdegrees(degrees float64) int32 { return int32(math.Round(degrees * 1_000_000)) }

// Degrees converts integer microdegrees to decimal degrees.
func Degrees(microdegrees int32) float64 { return float64(microdegrees) / 1_000_000 }

// PackSamples packs timestamp delta-of-deltas and coordinate/odometer deltas in O(n) time/space.
func PackSamples(samples []Sample) []byte {
	result := AppendUnsigned(nil, uint64(len(samples)))
	previousTimestamp, previousTimestampDelta := int64(0), int64(0)
	previousLat, previousLon, previousOdo := int64(0), int64(0), int64(0)
	for _, sample := range samples {
		timestampDelta := sample.TimestampMS - previousTimestamp
		result = AppendVarint(result, timestampDelta-previousTimestampDelta)
		result = AppendVarint(result, int64(sample.LatE6)-previousLat)
		result = AppendVarint(result, int64(sample.LonE6)-previousLon)
		result = AppendVarint(result, sample.OdoM-previousOdo)
		previousTimestamp, previousTimestampDelta = sample.TimestampMS, timestampDelta
		previousLat, previousLon, previousOdo = int64(sample.LatE6), int64(sample.LonE6), sample.OdoM
	}
	return result
}

// UnpackSamples restores a packed sample slice and rejects malformed/trailing payloads.
func UnpackSamples(data []byte) ([]Sample, error) {
	count, offset, err := ReadUnsigned(data)
	if err != nil || count > uint64((len(data)-offset)/4) {
		return nil, ErrMalformed
	}
	result := make([]Sample, int(count))
	previousTimestamp, previousTimestampDelta := int64(0), int64(0)
	previousLat, previousLon, previousOdo := int64(0), int64(0), int64(0)
	for index := range result {
		timestampDeltaDelta, size, readErr := ReadVarint(data[offset:])
		if readErr != nil {
			return nil, readErr
		}
		offset += size
		latDelta, size, readErr := ReadVarint(data[offset:])
		if readErr != nil {
			return nil, readErr
		}
		offset += size
		lonDelta, size, readErr := ReadVarint(data[offset:])
		if readErr != nil {
			return nil, readErr
		}
		offset += size
		odoDelta, size, readErr := ReadVarint(data[offset:])
		if readErr != nil {
			return nil, readErr
		}
		offset += size
		previousTimestampDelta += timestampDeltaDelta
		previousTimestamp += previousTimestampDelta
		previousLat += latDelta
		previousLon += lonDelta
		previousOdo += odoDelta
		if previousLat < math.MinInt32 || previousLat > math.MaxInt32 || previousLon < math.MinInt32 || previousLon > math.MaxInt32 {
			return nil, ErrMalformed
		}
		result[index] = Sample{TimestampMS: previousTimestamp, LatE6: int32(previousLat), LonE6: int32(previousLon), OdoM: previousOdo}
	}
	if offset != len(data) {
		return nil, ErrMalformed
	}
	return result, nil
}

// AppendUnsigned appends an unsigned base-128 varint to dst.
func AppendUnsigned(dst []byte, value uint64) []byte {
	for value >= 0x80 {
		dst = append(dst, byte(value)|0x80)
		value >>= 7
	}
	return append(dst, byte(value))
}

// ReadUnsigned decodes one unsigned base-128 varint.
func ReadUnsigned(data []byte) (uint64, int, error) {
	var value uint64
	for index := 0; index < 10; index++ {
		if index >= len(data) {
			return 0, 0, ErrMalformed
		}
		current := data[index]
		if index == 9 && current > 1 {
			return 0, 0, ErrMalformed
		}
		value |= uint64(current&0x7f) << (7 * index)
		if current < 0x80 {
			if index > 0 && current == 0 {
				return 0, 0, ErrMalformed
			}
			return value, index + 1, nil
		}
	}
	return 0, 0, ErrMalformed
}

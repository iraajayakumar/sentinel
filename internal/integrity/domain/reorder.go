package domain

import (
	"sort"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
)

// ReorderBuffer releases canonical events covered by a contiguous received
// range immediately, and holds only known gaps until lateness expires. Push is
// O(p log p) for p pending events; storage is O(p), bounded by caller back-pressure.
type ReorderBuffer struct {
	allowedLatenessMS int64
	gapSinceMS        int64
	releasedThrough   uint64
	pending           []*sentinelv1.CanonicalEvent
	heldSince         map[uint64]int64
	lastHoldMS        int64
}

func NewReorderBuffer(allowedLatenessMS int64) *ReorderBuffer {
	if allowedLatenessMS < 0 {
		allowedLatenessMS = 0
	}
	return &ReorderBuffer{allowedLatenessMS: allowedLatenessMS, heldSince: make(map[uint64]int64)}
}

func (buffer *ReorderBuffer) Push(event *sentinelv1.CanonicalEvent, contiguousUpTo uint64, streamTimeMS int64) []*sentinelv1.CanonicalEvent {
	return buffer.PushBatch([]*sentinelv1.CanonicalEvent{event}, contiguousUpTo, streamTimeMS)
}

func (buffer *ReorderBuffer) PushBatch(events []*sentinelv1.CanonicalEvent, contiguousUpTo uint64, streamTimeMS int64) []*sentinelv1.CanonicalEvent {
	ready := make([]*sentinelv1.CanonicalEvent, 0, len(events))
	for _, event := range events {
		if event.Seq <= buffer.releasedThrough {
			event.Late = true
			ready = append(ready, event)
			continue
		}
		buffer.pending = append(buffer.pending, event)
		buffer.heldSince[event.Seq] = streamTimeMS
	}
	ready = append(ready, buffer.release(contiguousUpTo, streamTimeMS)...)
	sort.Slice(ready, func(left, right int) bool { return ready[left].Seq < ready[right].Seq })
	return ready
}

func (buffer *ReorderBuffer) Advance(contiguousUpTo uint64, streamTimeMS int64) []*sentinelv1.CanonicalEvent {
	return buffer.release(contiguousUpTo, streamTimeMS)
}

func (buffer *ReorderBuffer) release(contiguousUpTo uint64, streamTimeMS int64) []*sentinelv1.CanonicalEvent {
	sort.Slice(buffer.pending, func(left, right int) bool { return buffer.pending[left].Seq < buffer.pending[right].Seq })
	if len(buffer.pending) == 0 {
		buffer.gapSinceMS = 0
		return nil
	}
	if buffer.gapSinceMS == 0 {
		buffer.gapSinceMS = streamTimeMS
	}
	expired := buffer.allowedLatenessMS == 0 || streamTimeMS-buffer.gapSinceMS >= buffer.allowedLatenessMS
	releaseCount := 0
	for releaseCount < len(buffer.pending) && buffer.pending[releaseCount].Seq <= contiguousUpTo {
		releaseCount++
	}
	if expired {
		releaseCount = len(buffer.pending)
	}
	if releaseCount == 0 {
		return nil
	}
	result := append([]*sentinelv1.CanonicalEvent(nil), buffer.pending[:releaseCount]...)
	buffer.pending = buffer.pending[releaseCount:]
	for _, event := range result {
		if since, ok := buffer.heldSince[event.Seq]; ok {
			if held := streamTimeMS - since; held > buffer.lastHoldMS {
				buffer.lastHoldMS = held
			}
			delete(buffer.heldSince, event.Seq)
		}
		if event.Seq > buffer.releasedThrough {
			buffer.releasedThrough = event.Seq
		}
	}
	if len(buffer.pending) == 0 {
		buffer.gapSinceMS = 0
	} else {
		buffer.gapSinceMS = streamTimeMS
	}
	return result
}

func (buffer *ReorderBuffer) ReleasedThrough() uint64 { return buffer.releasedThrough }

func (buffer *ReorderBuffer) TakeLastHoldMillis() int64 {
	result := buffer.lastHoldMS
	buffer.lastHoldMS = 0
	return result
}

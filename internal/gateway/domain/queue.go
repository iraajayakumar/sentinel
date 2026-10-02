package domain

import (
	"errors"
	"sync"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
)

var ErrQueueFull = errors.New("gateway queue is full")

type queuedFrame struct {
	frame *sentinelv1.Frame
}

// Queue bounds pending frames and reserves critical traffic from normal-lane
// saturation. Enqueue and Dequeue are amortized O(1) time and O(capacity) space.
type Queue struct {
	mu           sync.Mutex
	critical     []queuedFrame
	normal       []queuedFrame
	capacity     int
	normalLimit  int
	criticalHead int
	normalHead   int
	shedNormal   uint64
}

func NewQueue(capacity, normalLimit int) *Queue {
	if capacity < 1 {
		capacity = 1
	}
	if normalLimit < 1 {
		normalLimit = 1
	}
	if normalLimit > capacity {
		normalLimit = capacity
	}
	return &Queue{
		critical:    make([]queuedFrame, 0, capacity),
		normal:      make([]queuedFrame, 0, normalLimit),
		capacity:    capacity,
		normalLimit: normalLimit,
	}
}

// Enqueue inserts critical frames ahead of normal frames. When the combined
// queue is full, critical traffic evicts the oldest normal frame if available.
func (queue *Queue) Enqueue(frame *sentinelv1.Frame) error {
	return queue.EnqueueBatch([]*sentinelv1.Frame{frame})
}

func (queue *Queue) EnqueueBatch(frames []*sentinelv1.Frame) error {
	for _, frame := range frames {
		if frame == nil {
			return errors.New("cannot enqueue a nil frame")
		}
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	depth := queue.depthLocked()
	normalCount := len(queue.normal) - queue.normalHead
	for _, frame := range frames {
		if frame.Kind == sentinelv1.FrameKind_FRAME_KIND_CRITICAL {
			if depth == queue.capacity {
				if normalCount == 0 {
					return ErrQueueFull
				}
				depth--
				normalCount--
			}
			depth++
			continue
		}
		if depth == queue.capacity || normalCount == queue.normalLimit {
			return ErrQueueFull
		}
		depth++
		normalCount++
	}
	for _, frame := range frames {
		queue.enqueueLocked(frame)
	}
	return nil
}

func (queue *Queue) enqueueLocked(frame *sentinelv1.Frame) {
	if frame.Kind == sentinelv1.FrameKind_FRAME_KIND_CRITICAL {
		if queue.depthLocked() >= queue.capacity {
			queue.normal[queue.normalHead] = queuedFrame{}
			queue.normalHead++
			queue.shedNormal++
			queue.compactLocked()
		}
		queue.critical = append(queue.critical, queuedFrame{frame: frame})
		return
	}
	queue.normal = append(queue.normal, queuedFrame{frame: frame})
}

func (queue *Queue) Dequeue() (*sentinelv1.Frame, bool) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.criticalHead < len(queue.critical) {
		frame := queue.critical[queue.criticalHead].frame
		queue.critical[queue.criticalHead] = queuedFrame{}
		queue.criticalHead++
		queue.compactLocked()
		return frame, true
	}
	if queue.normalHead < len(queue.normal) {
		frame := queue.normal[queue.normalHead].frame
		queue.normal[queue.normalHead] = queuedFrame{}
		queue.normalHead++
		queue.compactLocked()
		return frame, true
	}
	return nil, false
}

func (queue *Queue) Depth() int {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	return queue.depthLocked()
}

func (queue *Queue) ShedNormal() uint64 {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	return queue.shedNormal
}

func (queue *Queue) depthLocked() int {
	return len(queue.critical) - queue.criticalHead + len(queue.normal) - queue.normalHead
}

func (queue *Queue) compactLocked() {
	if queue.criticalHead > 0 && queue.criticalHead == len(queue.critical) {
		queue.critical = queue.critical[:0]
		queue.criticalHead = 0
	} else if queue.criticalHead > 0 && queue.criticalHead*2 >= len(queue.critical) {
		remaining := copy(queue.critical, queue.critical[queue.criticalHead:])
		queue.critical = queue.critical[:remaining]
		queue.criticalHead = 0
	}
	if queue.normalHead > 0 && queue.normalHead == len(queue.normal) {
		queue.normal = queue.normal[:0]
		queue.normalHead = 0
	} else if queue.normalHead > 0 && queue.normalHead*2 >= len(queue.normal) {
		remaining := copy(queue.normal, queue.normal[queue.normalHead:])
		queue.normal = queue.normal[:remaining]
		queue.normalHead = 0
	}
}

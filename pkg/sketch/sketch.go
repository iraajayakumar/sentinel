// Package sketch estimates frequency and tracks a bounded set of heavy hitters.
package sketch

import (
	"container/heap"
	"hash/fnv"
	"sort"
)

// CountMinSketch estimates event counts in fixed memory. Update/Estimate take
// O(d*len(key)) time and O(w*d) space, where w is width and d is depth.
type CountMinSketch struct {
	width uint32
	depth uint32
	cells []uint64
	seeds []uint64
}

// NewCountMin creates a conservative-update sketch with width counters per row.
func NewCountMin(width, depth uint32) *CountMinSketch {
	if width == 0 {
		width = 1
	}
	if depth == 0 {
		depth = 1
	}
	sketch := &CountMinSketch{width: width, depth: depth, cells: make([]uint64, width*depth), seeds: make([]uint64, depth)}
	for row := range sketch.seeds {
		sketch.seeds[row] = 0x9e3779b97f4a7c15 * uint64(row+1)
	}
	return sketch
}

// Update adds increment using conservative update: only minimum-valued counters advance.
func (sketch *CountMinSketch) Update(key string, increment uint64) {
	if increment == 0 {
		return
	}
	indices := make([]uint32, sketch.depth)
	minimum := ^uint64(0)
	for row := uint32(0); row < sketch.depth; row++ {
		indices[row] = sketch.index(key, row)
		value := sketch.cells[uint64(row)*uint64(sketch.width)+uint64(indices[row])]
		if value < minimum {
			minimum = value
		}
	}
	for row, index := range indices {
		position := uint64(row)*uint64(sketch.width) + uint64(index)
		if sketch.cells[position] == minimum {
			sketch.cells[position] += increment
		}
	}
}

// Estimate returns the minimum counter among the key's hash locations.
func (sketch *CountMinSketch) Estimate(key string) uint64 {
	minimum := ^uint64(0)
	for row := uint32(0); row < sketch.depth; row++ {
		value := sketch.cells[uint64(row)*uint64(sketch.width)+uint64(sketch.index(key, row))]
		if value < minimum {
			minimum = value
		}
	}
	return minimum
}

func (sketch *CountMinSketch) index(key string, row uint32) uint32 {
	hasher := fnv.New64a()
	var seed [8]byte
	for index := range seed {
		seed[index] = byte(sketch.seeds[row] >> (8 * index))
	}
	_, _ = hasher.Write(seed[:])
	_, _ = hasher.Write([]byte(key))
	return uint32(hasher.Sum64() % uint64(sketch.width))
}

// Candidate is one key and its current sketch-estimated score.
type Candidate struct {
	Key   string
	Score uint64
}

type minHeap []Candidate

func (items minHeap) Len() int { return len(items) }
func (items minHeap) Less(first, second int) bool {
	if items[first].Score == items[second].Score {
		return items[first].Key > items[second].Key
	}
	return items[first].Score < items[second].Score
}
func (items minHeap) Swap(first, second int) {
	items[first], items[second] = items[second], items[first]
}
func (items *minHeap) Push(value any) { *items = append(*items, value.(Candidate)) }
func (items *minHeap) Pop() any {
	old := *items
	last := old[len(old)-1]
	*items = old[:len(old)-1]
	return last
}

// TopK combines a sketch with a fixed-size candidate heap. Update is O(d*len(key) +
// K*(d*len(key)+log K)) worst case and storage is O(w*d + K).
type TopK struct {
	sketch    *CountMinSketch
	capacity  int
	items     minHeap
	positions map[string]int
}

// NewTopK creates a sketch-backed candidate tracker.
func NewTopK(width, depth uint32, capacity int) *TopK {
	if capacity < 1 {
		capacity = 1
	}
	return &TopK{sketch: NewCountMin(width, depth), capacity: capacity, items: make(minHeap, 0, capacity), positions: make(map[string]int, capacity)}
}

// Update increments key and keeps the strongest estimated candidates.
func (top *TopK) Update(key string, increment uint64) {
	if increment == 0 {
		return
	}
	top.sketch.Update(key, increment)
	for position := range top.items {
		top.items[position].Score = top.sketch.Estimate(top.items[position].Key)
	}
	heap.Init(&top.items)
	top.reindex()
	score := top.sketch.Estimate(key)
	if position, exists := top.positions[key]; exists {
		top.items[position].Score = score
		heap.Fix(&top.items, position)
		top.reindex()
		return
	}
	candidate := Candidate{Key: key, Score: score}
	if len(top.items) < top.capacity {
		heap.Push(&top.items, candidate)
		top.reindex()
		return
	}
	if score > top.items[0].Score {
		removed := heap.Pop(&top.items).(Candidate)
		delete(top.positions, removed.Key)
		heap.Push(&top.items, candidate)
		top.reindex()
	}
}

// Estimate returns the sketch's frequency estimate for key.
func (top *TopK) Estimate(key string) uint64 { return top.sketch.Estimate(key) }

// Candidates returns a descending score-ordered snapshot in O(K log K) time and O(K) space.
func (top *TopK) Candidates() []Candidate {
	result := append([]Candidate(nil), top.items...)
	sort.Slice(result, func(first, second int) bool {
		if result[first].Score == result[second].Score {
			return result[first].Key < result[second].Key
		}
		return result[first].Score > result[second].Score
	})
	return result
}

func (top *TopK) reindex() {
	for position, candidate := range top.items {
		top.positions[candidate.Key] = position
	}
}

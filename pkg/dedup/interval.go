// Package dedup tracks received sequence ranges exactly with bounded interval state.
package dedup

import "sort"

const DefaultMaxGaps = 64

// Range is an inclusive sequence interval.
type Range struct {
	Start uint64
	End   uint64
}

// Result classifies insertion of a sequence interval.
type Result uint8

const (
	New Result = iota
	Duplicate
	Conflict
)

// Set stores a contiguous prefix plus sorted, disjoint intervals above it.
type Set struct {
	contiguous uint64
	ranges     []Range
	maxGaps    int
}

// NewSet creates an interval set with at most maxGaps out-of-order intervals.
func NewSet(maxGaps int) *Set {
	if maxGaps < 1 {
		maxGaps = DefaultMaxGaps
	}
	return &Set{maxGaps: maxGaps, ranges: make([]Range, 0, maxGaps)}
}

// ContiguousUpTo returns the highest sequence covered without a gap.
func (set *Set) ContiguousUpTo() uint64 { return set.contiguous }

// Ranges returns a copy of the intervals above the contiguous prefix.
func (set *Set) Ranges() []Range { return append([]Range(nil), set.ranges...) }

// Insert merges [start,end], returning its classification and novel subranges.
// It uses O(log k + k) time for sorted-slice insertion (k <= maxGaps) and O(k) space.
func (set *Set) Insert(start, end uint64) (Result, []Range) {
	if start > end {
		return Duplicate, nil
	}
	originalStart, originalEnd := start, end
	if end <= set.contiguous {
		return Duplicate, nil
	}
	if start <= set.contiguous {
		start = set.contiguous + 1
	}
	novel := make([]Range, 0, 2)
	cursor := start
	for _, existing := range set.ranges {
		if existing.End < cursor {
			continue
		}
		if existing.Start > end {
			break
		}
		if existing.Start > cursor {
			novel = append(novel, Range{Start: cursor, End: existing.Start - 1})
		}
		if existing.End >= end {
			cursor = end
			if cursor != ^uint64(0) {
				cursor++
			} else {
				cursor = end
			}
			break
		}
		if existing.End == ^uint64(0) {
			cursor = existing.End
			break
		}
		cursor = existing.End + 1
	}
	if cursor <= end {
		coveredAtEnd := false
		for _, existing := range set.ranges {
			if existing.Start <= end && existing.End >= end {
				coveredAtEnd = true
				break
			}
		}
		if !coveredAtEnd {
			novel = append(novel, Range{Start: cursor, End: end})
		}
	}
	if len(novel) == 0 {
		return Duplicate, nil
	}
	set.merge(novel)
	set.compact()
	if len(set.ranges) > set.maxGaps {
		set.contiguous = set.ranges[0].End
		set.ranges = set.ranges[1:]
		set.compact()
	}
	result := New
	if originalStart <= originalEnd && (len(novel) != 1 || novel[0].Start != originalStart || novel[0].End != originalEnd) {
		result = Conflict
	}
	return result, novel
}

// Gaps returns missing intervals between the prefix and highest known sequence in O(k) time and O(k) space.
// The largest next sequence is capped to prevent uint64 range overflow.
func (set *Set) Gaps() []Range {
	if len(set.ranges) == 0 || set.contiguous == ^uint64(0) {
		return nil
	}
	gaps := make([]Range, 0, len(set.ranges))
	cursor := set.contiguous + 1
	for _, current := range set.ranges {
		if current.Start > cursor {
			gaps = append(gaps, Range{Start: cursor, End: current.Start - 1})
		}
		if current.End == ^uint64(0) {
			return gaps
		}
		cursor = current.End + 1
	}
	return gaps
}

func (set *Set) merge(additions []Range) {
	all := make([]Range, 0, len(set.ranges)+len(additions))
	all = append(all, set.ranges...)
	all = append(all, additions...)
	sort.Slice(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	merged := all[:0]
	for _, current := range all {
		if len(merged) == 0 {
			merged = append(merged, current)
			continue
		}
		last := &merged[len(merged)-1]
		adjacent := last.End != ^uint64(0) && current.Start == last.End+1
		if current.Start <= last.End || adjacent {
			if current.End > last.End {
				last.End = current.End
			}
		} else {
			merged = append(merged, current)
		}
	}
	set.ranges = append(set.ranges[:0], merged...)
}

func (set *Set) compact() {
	for len(set.ranges) > 0 && set.contiguous != ^uint64(0) && set.ranges[0].Start <= set.contiguous+1 {
		if set.ranges[0].End > set.contiguous {
			set.contiguous = set.ranges[0].End
		}
		set.ranges = set.ranges[1:]
	}
}

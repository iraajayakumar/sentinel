package dedup

import (
	"math/rand"
	"testing"
)

func TestInsertDuplicateConflictAndGaps(t *testing.T) {
	set := NewSet(64)
	if result, novel := set.Insert(1, 3); result != New || len(novel) != 1 || set.ContiguousUpTo() != 3 {
		t.Fatalf("initial insert = %v, %v, prefix=%d", result, novel, set.ContiguousUpTo())
	}
	if result, novel := set.Insert(7, 8); result != New || len(novel) != 1 {
		t.Fatalf("out-of-order insert = %v, %v", result, novel)
	}
	if gaps := set.Gaps(); len(gaps) != 1 || gaps[0] != (Range{4, 6}) {
		t.Fatalf("gaps = %v", gaps)
	}
	if result, novel := set.Insert(2, 7); result != Conflict || len(novel) != 1 || novel[0] != (Range{4, 6}) {
		t.Fatalf("partial overlap = %v, %v", result, novel)
	}
	if set.ContiguousUpTo() != 8 || len(set.Gaps()) != 0 {
		t.Fatalf("prefix did not compact: %d, %v", set.ContiguousUpTo(), set.Gaps())
	}
	if result, _ := set.Insert(1, 8); result != Duplicate {
		t.Fatalf("covered range result = %v", result)
	}
}

func TestMaxGapsAdvancesOldestGap(t *testing.T) {
	set := NewSet(2)
	set.Insert(1, 1)
	set.Insert(3, 3)
	set.Insert(5, 5)
	set.Insert(7, 7)
	if len(set.Ranges()) > 2 || set.ContiguousUpTo() != 3 {
		t.Fatalf("bounded set prefix=%d ranges=%v", set.ContiguousUpTo(), set.Ranges())
	}
}

func TestReferenceModelMillionOperations(t *testing.T) {
	const operations = 1_000_000
	const sequenceLimit = 10000
	set := NewSet(DefaultMaxGaps)
	seen := make(map[uint64]bool, sequenceLimit)
	random := rand.New(rand.NewSource(20261002))
	modelPrefix := uint64(0)
	for operation := 0; operation < operations; operation++ {
		for sequence := modelPrefix + 1; sequence <= set.ContiguousUpTo(); sequence++ {
			seen[sequence] = true
		}
		modelPrefix = set.ContiguousUpTo()
		start := uint64(random.Intn(sequenceLimit) + 1)
		end := start + uint64(random.Intn(5))
		if end > sequenceLimit {
			end = sequenceLimit
		}
		result, novel := set.Insert(start, end)
		newCount := 0
		for sequence := start; sequence <= end; sequence++ {
			if !seen[sequence] {
				newCount++
				seen[sequence] = true
			}
		}
		if newCount == 0 && result != Duplicate || newCount > 0 && result == Duplicate {
			t.Fatalf("operation %d classification %v for [%d,%d], new=%d", operation, result, start, end, newCount)
		}
		novelCount := 0
		for _, interval := range novel {
			novelCount += int(interval.End - interval.Start + 1)
		}
		if novelCount != newCount {
			t.Fatalf("operation %d novel count %d, reference %d", operation, novelCount, newCount)
		}
		for sequence := modelPrefix + 1; sequence <= set.ContiguousUpTo(); sequence++ {
			seen[sequence] = true
		}
		modelPrefix = set.ContiguousUpTo()
		if operation%1000 == 0 {
			for sequence, exists := range seen {
				if exists && sequence > set.ContiguousUpTo() && !covered(set.Ranges(), sequence) {
					t.Fatalf("sequence %d lost from intervals", sequence)
				}
			}
		}
	}
}

func covered(ranges []Range, sequence uint64) bool {
	for _, interval := range ranges {
		if sequence >= interval.Start && sequence <= interval.End {
			return true
		}
	}
	return false
}

func BenchmarkInsert(b *testing.B) {
	for index := 0; index < b.N; index++ {
		set := NewSet(DefaultMaxGaps)
		for sequence := uint64(1); sequence <= 64; sequence += 2 {
			set.Insert(sequence, sequence)
		}
	}
}

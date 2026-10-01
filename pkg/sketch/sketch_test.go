package sketch

import (
	"math/rand"
	"testing"
)

func TestCountMinZipfError(t *testing.T) {
	const width, depth = 1 << 14, 4
	sketch := NewCountMin(width, depth)
	exact := make(map[string]uint64)
	random := rand.New(rand.NewSource(42))
	distribution := rand.NewZipf(random, 1.2, 1, 999)
	for index := 0; index < 200000; index++ {
		key := "vehicle-" + itoa(distribution.Uint64())
		sketch.Update(key, 1)
		exact[key]++
	}
	var maximumRelativeError float64
	var totalError, checked float64
	for key, actual := range exact {
		estimate := sketch.Estimate(key)
		if estimate < actual {
			t.Fatalf("count-min under-estimated %s: %d < %d", key, estimate, actual)
		}
		relativeError := float64(estimate-actual) / float64(actual)
		if relativeError > maximumRelativeError {
			maximumRelativeError = relativeError
		}
		totalError += relativeError
		checked++
	}
	meanError := totalError / checked
	t.Logf("Zipf CMS error: mean relative %.4f, maximum relative %.4f across %.0f keys", meanError, maximumRelativeError, checked)
	if meanError > 0.05 {
		t.Fatalf("mean relative error %.4f exceeded 5%%", meanError)
	}
}

func TestTopKMatchesExactCounts(t *testing.T) {
	top := NewTopK(1<<14, 4, 5)
	exact := map[string]uint64{}
	for vehicle := uint64(1); vehicle <= 20; vehicle++ {
		key := "vehicle-" + itoa(vehicle)
		for count := uint64(0); count < vehicle; count++ {
			top.Update(key, 1)
			exact[key]++
		}
	}
	candidates := top.Candidates()
	if len(candidates) != 5 {
		t.Fatalf("top candidates = %v", candidates)
	}
	for index, candidate := range candidates {
		want := uint64(20 - index)
		if candidate.Key != "vehicle-"+itoa(want) || exact[candidate.Key] != want || candidate.Score != want {
			t.Fatalf("top candidate %d = %#v, exact count %d, want count %d", index, candidate, exact[candidate.Key], want)
		}
	}
}

func TestTopKReplacementAndDefaults(t *testing.T) {
	defaultSketch := NewCountMin(0, 0)
	defaultSketch.Update("zero", 1)
	if defaultSketch.Estimate("zero") != 1 {
		t.Fatal("zero dimensions did not default to a usable sketch")
	}
	top := NewTopK(1024, 4, 0)
	top.Update("ignored", 0)
	if candidates := top.Candidates(); len(candidates) != 0 {
		t.Fatalf("zero increment added candidate: %v", candidates)
	}
	top.Update("initial", 1)
	top.Update("leader", 1)
	top.Update("leader", 1)
	candidates := top.Candidates()
	if len(candidates) != 1 || candidates[0].Key != "leader" || top.Estimate("leader") != 2 {
		t.Fatalf("candidate replacement = %v", candidates)
	}
}

func TestTopKRefreshesCandidatesAfterCollisions(t *testing.T) {
	top := NewTopK(1, 1, 2)
	top.Update("one", 1)
	top.Update("two", 1)
	top.Update("two", 1)
	for _, candidate := range top.Candidates() {
		if candidate.Score != top.Estimate(candidate.Key) {
			t.Fatalf("stale candidate score: %#v, current estimate %d", candidate, top.Estimate(candidate.Key))
		}
	}
}

func itoa(value uint64) string {
	if value == 0 {
		return "0"
	}
	var buffer [20]byte
	position := len(buffer)
	for value > 0 {
		position--
		buffer[position] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[position:])
}

func BenchmarkCountMinUpdate(b *testing.B) {
	sketch := NewCountMin(1<<14, 4)
	for index := 0; index < b.N; index++ {
		sketch.Update("vehicle-00000042", 1)
	}
}

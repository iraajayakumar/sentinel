package edge

import (
	"math"
	"testing"

	"github.com/iraajayakumar/sentinel/pkg/codec"
)

func BenchmarkSimplify(b *testing.B) {
	samples := make([]codec.Sample, 120)
	for index := range samples {
		samples[index] = codec.Sample{LatE6: 13_000_000 + int32(index*80), LonE6: 80_000_000 + int32(math.Sin(float64(index)/8)*500)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		simplify(samples, 10)
	}
}

package geo

import (
	"math"
	"testing"
)

func TestHaversineMeters(t *testing.T) {
	if got := HaversineMeters(Point{Lat: 0, Lon: 0}, Point{Lat: 0, Lon: 1}); math.Abs(got-111195) > 100 {
		t.Fatalf("one degree at equator = %.1f m", got)
	}
	if got := HaversineMeters(Point{}, Point{}); got != 0 {
		t.Fatalf("identical points distance = %v", got)
	}
	if got := HaversineMeters(Point{Lat: 0, Lon: 0}, Point{Lat: 0, Lon: 180}); math.IsNaN(got) {
		t.Fatal("antipodal distance returned NaN")
	}
}

func TestPointInPolygon(t *testing.T) {
	polygon := []Point{{0, 0}, {0, 2}, {2, 2}, {2, 0}}
	for _, test := range []struct {
		point Point
		want  bool
	}{{Point{1, 1}, true}, {Point{3, 1}, false}, {Point{0, 1}, true}} {
		if got := PointInPolygon(test.point, polygon); got != test.want {
			t.Fatalf("PointInPolygon(%+v) = %v, want %v", test.point, got, test.want)
		}
	}
}

func BenchmarkHaversineMeters(b *testing.B) {
	first, second := Point{Lat: 13.08, Lon: 80.27}, Point{Lat: 12.97, Lon: 77.59}
	for index := 0; index < b.N; index++ {
		HaversineMeters(first, second)
	}
}

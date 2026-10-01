package geohash

import (
	"math"
	"testing"
)

func TestEncodeReferenceAndRoundTrip(t *testing.T) {
	got, err := Encode(57.64911, 10.40744, 11)
	if err != nil || got != "u4pruydqqvj" {
		t.Fatalf("known vector = %q, %v", got, err)
	}
	for precision := 1; precision <= 9; precision++ {
		hash, err := Encode(13.0827, 80.2707, precision)
		if err != nil {
			t.Fatal(err)
		}
		box, err := Decode(hash)
		if err != nil || 13.0827 < box.South || 13.0827 > box.North || 80.2707 < box.West || 80.2707 > box.East {
			t.Fatalf("precision %d hash %q has invalid bounds %+v, %v", precision, hash, box, err)
		}
	}
}

func TestEncodeToNoAllocation(t *testing.T) {
	var buffer [9]byte
	allocations := testing.AllocsPerRun(100, func() {
		if _, err := EncodeTo(buffer[:], 13.08, 80.27, 9); err != nil {
			t.Fatal(err)
		}
	})
	if allocations != 0 {
		t.Fatalf("EncodeTo allocated %v times", allocations)
	}
}

func TestNeighborsAndCover(t *testing.T) {
	hash, _ := Encode(13.08, 80.27, 6)
	neighbors, err := Neighbors(hash)
	if err != nil || len(neighbors) != 8 {
		t.Fatalf("Neighbors = %v, %v", neighbors, err)
	}
	covered, err := CoverBBox(Bounds{South: 13.07, West: 80.26, North: 13.09, East: 80.28}, 5)
	if err != nil || len(covered) == 0 {
		t.Fatalf("CoverBBox = %v, %v", covered, err)
	}
}

func TestEncodeRejectsInvalidInputs(t *testing.T) {
	for _, test := range []struct {
		lat, lon float64
		prec     int
	}{{91, 0, 5}, {0, 181, 5}, {math.NaN(), 0, 5}, {0, 0, 0}} {
		if _, err := Encode(test.lat, test.lon, test.prec); err == nil {
			t.Fatalf("Encode(%v, %v, %d) unexpectedly succeeded", test.lat, test.lon, test.prec)
		}
	}
}

func BenchmarkEncodeTo(b *testing.B) {
	var buffer [9]byte
	for index := 0; index < b.N; index++ {
		EncodeTo(buffer[:], 13.08, 80.27, 9)
	}
}

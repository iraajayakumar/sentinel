package codec

import (
	"bytes"
	"math"
	"reflect"
	"testing"
	"testing/quick"
)

func TestVarintRoundTrip(t *testing.T) {
	for _, value := range []int64{math.MinInt64, -1000000, -1, 0, 1, 1000000, math.MaxInt64} {
		encoded := AppendVarint(nil, value)
		got, consumed, err := ReadVarint(encoded)
		if err != nil || got != value || consumed != len(encoded) {
			t.Fatalf("round trip %d = %d, %d, %v", value, got, consumed, err)
		}
	}
}

func TestDeltaProperties(t *testing.T) {
	property := func(values []int64) bool {
		decoded, err := DecodeDelta(EncodeDelta(values), len(values))
		return err == nil && reflect.DeepEqual(decoded, values)
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 1000}); err != nil {
		t.Fatal(err)
	}
	secondOrder := func(values []int64) bool {
		decoded, err := DecodeDeltaOfDelta(EncodeDeltaOfDelta(values), len(values))
		return err == nil && reflect.DeepEqual(decoded, values)
	}
	if err := quick.Check(secondOrder, &quick.Config{MaxCount: 1000}); err != nil {
		t.Fatal(err)
	}
}

func TestPackSamplesRoundTrip(t *testing.T) {
	samples := []Sample{{TimestampMS: 100, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: 500}, {TimestampMS: 101, LatE6: 13_000_010, LonE6: 79_999_990, OdoM: 501}}
	decoded, err := UnpackSamples(PackSamples(samples))
	if err != nil || !reflect.DeepEqual(decoded, samples) {
		t.Fatalf("decoded = %#v, %v", decoded, err)
	}
	if got := Microdegrees(13.0827); got != 13_082_700 || Degrees(got) != 13.0827 {
		t.Fatalf("microdegree conversion = %d / %v", got, Degrees(got))
	}
}

func TestMalformedPayloadsReturnErrors(t *testing.T) {
	for _, payload := range [][]byte{{0x80}, {0x80, 0}, bytes.Repeat([]byte{0xff}, 10)} {
		if _, _, err := ReadVarint(payload); err == nil {
			t.Fatalf("ReadVarint(%x) unexpectedly succeeded", payload)
		}
		if _, err := UnpackSamples(payload); err == nil {
			t.Fatalf("UnpackSamples(%x) unexpectedly succeeded", payload)
		}
	}
	if _, err := DecodeDelta([]byte{0}, 0); err == nil {
		t.Fatal("trailing delta payload was accepted")
	}
}

func FuzzUnpackSamples(f *testing.F) {
	f.Add(PackSamples([]Sample{{TimestampMS: 1, LatE6: 2, LonE6: 3, OdoM: 4}}))
	f.Add([]byte{0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = UnpackSamples(data)
		_, _, _ = ReadVarint(data)
		_, _, _ = ReadUnsigned(data)
	})
}

func BenchmarkPackSamples(b *testing.B) {
	samples := []Sample{{TimestampMS: 1700000000000, LatE6: 13_000_000, LonE6: 80_000_000, OdoM: 500000}, {TimestampMS: 1700000001000, LatE6: 13_000_010, LonE6: 80_000_010, OdoM: 500010}}
	for index := 0; index < b.N; index++ {
		PackSamples(samples)
	}
}

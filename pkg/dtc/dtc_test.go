package dtc

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		value        string
		system       string
		manufacturer bool
		valid        bool
	}{
		{"P0301", "powertrain", false, true},
		{"C1A2F", "chassis", true, true},
		{"B3FFF", "body", true, true},
		{"U2000", "network", false, true},
		{"X0000", "", false, false},
		{"P4000", "", false, false},
		{"P00G0", "", false, false},
		{"p0301", "", false, false},
	}
	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			got, ok := Parse(test.value)
			if ok != test.valid || ok && (got.System != test.system || got.ManufacturerSpecific != test.manufacturer) {
				t.Fatalf("Parse(%q) = %#v, %v", test.value, got, ok)
			}
		})
	}
}

func TestPackUnpack(t *testing.T) {
	want := []string{"P0301", "C1A2F", "B3FFF", "U2000"}
	packed, err := Pack(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != len(want)*2 {
		t.Fatalf("packed length = %d", len(packed))
	}
	got, err := Unpack(packed)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Unpack = %v, %v; want %v", got, err, want)
	}
}

func TestPackRejectsInvalidAndUnpackRejectsOddLength(t *testing.T) {
	if _, err := Pack([]string{"X1234"}); err == nil {
		t.Fatal("invalid code packed")
	}
	if _, err := Unpack([]byte{0x01}); err != ErrMalformedPacked {
		t.Fatalf("odd packed payload error = %v", err)
	}
}

func FuzzParse(f *testing.F) {
	for _, value := range []string{"P0301", "C1A2F", "", "P00G0", "U3000"} {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value string) {
		parsed, valid := Parse(value)
		if valid && (len(parsed.Value) != 5 || parsed.Value != value) {
			t.Fatalf("accepted malformed DTC: %#v", parsed)
		}
	})
}

func BenchmarkParse(b *testing.B) {
	for index := 0; index < b.N; index++ {
		Parse("P0301")
	}
}

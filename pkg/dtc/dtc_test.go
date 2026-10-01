package dtc

import "testing"

func TestParse(t *testing.T) {
	tests := []struct {
		value string
		sys   string
		maker bool
		valid bool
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
			if ok != test.valid || (ok && (got.System != test.sys || got.ManufacturerSpecific != test.maker)) {
				t.Fatalf("Parse(%q) = %#v, %v", test.value, got, ok)
			}
		})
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

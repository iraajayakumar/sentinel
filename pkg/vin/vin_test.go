package vin

import (
	"testing"
	"testing/quick"
)

func TestValidateKnownAndInvalid(t *testing.T) {
	tests := []struct {
		name string
		vin  string
		want bool
	}{
		{"known ISO example", "1M8GDM9AXKP042788", true},
		{"bad length", "1M8GDM9AXKP04278", false},
		{"forbidden letter", "1M8GDM9OXKP04278", false},
		{"bad check digit", "1M8GDM9AXKP042789", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Validate(test.vin); got != test.want {
				t.Fatalf("Validate(%q) = %v, want %v", test.vin, got, test.want)
			}
		})
	}
}

func TestGenerateAlwaysValid(t *testing.T) {
	property := func(seed uint64) bool { return Validate(Generate(seed)) }
	if err := quick.Check(property, &quick.Config{MaxCount: 10000}); err != nil {
		t.Fatal(err)
	}
}

func TestSingleCharacterFlipDetectionRate(t *testing.T) {
	const samples = 10000
	detected := 0
	for seed := uint64(0); seed < samples; seed++ {
		original := []byte(Generate(seed))
		position := int(seed % 17)
		choices := alphabet
		if position == 8 {
			choices = "0123456789X"
		}
		for _, candidate := range choices {
			if byte(candidate) == original[position] {
				continue
			}
			if position == 8 {
				original[position] = byte(candidate)
				break
			}
			currentValue, _ := transliterate(original[position])
			candidateValue, valid := transliterate(byte(candidate))
			if valid && candidateValue != currentValue {
				original[position] = byte(candidate)
				break
			}
		}
		if Validate(string(original)) == false {
			detected++
		}
	}
	rate := float64(detected) / samples
	t.Logf("single-character-flip detection: %d/%d (%.2f%%)", detected, samples, rate*100)
	if rate < 0.90 {
		t.Fatalf("detection rate %.2f%% below expected floor", rate*100)
	}
}

func BenchmarkValidate(b *testing.B) {
	value := Generate(42)
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		Validate(value)
	}
}

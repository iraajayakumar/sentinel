package clock

import (
	"testing"
	"time"
)

func TestSimulatedClock(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	simulated := NewSimulated(start)
	if !simulated.Now().Equal(start) {
		t.Fatal("simulated clock did not retain its start")
	}
	simulated.Advance(2 * time.Minute)
	if want := start.Add(2 * time.Minute); !simulated.Now().Equal(want) {
		t.Fatalf("Now() = %v, want %v", simulated.Now(), want)
	}
	simulated.Set(start)
	if !simulated.Now().Equal(start) {
		t.Fatal("Set did not replace simulated time")
	}
}

func TestRealClock(t *testing.T) {
	before := time.Now()
	if got := (Real{}).Now(); got.Before(before) {
		t.Fatalf("real clock returned past time %v", got)
	}
}

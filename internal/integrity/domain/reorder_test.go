package domain

import (
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
)

func TestReorderBufferReleasesContiguousRangesImmediately(t *testing.T) {
	buffer := NewReorderBuffer(30_000)
	if got := buffer.Push(&sentinelv1.CanonicalEvent{Seq: 2}, 1, 1000); len(got) != 0 {
		t.Fatalf("released event across a known gap: %+v", got)
	}
	got := buffer.Push(&sentinelv1.CanonicalEvent{Seq: 1}, 2, 2000)
	if len(got) != 2 || got[0].Seq != 1 || got[1].Seq != 2 || got[0].Late || got[1].Late {
		t.Fatalf("contiguous release = %+v", got)
	}
	if buffer.ReleasedThrough() != 2 {
		t.Fatalf("released-through = %d", buffer.ReleasedThrough())
	}
}

func TestReorderBufferExpiresGapAndMarksLaterArrivalLate(t *testing.T) {
	buffer := NewReorderBuffer(30_000)
	if got := buffer.Push(&sentinelv1.CanonicalEvent{Seq: 3}, 0, 1000); len(got) != 0 {
		t.Fatalf("premature release: %+v", got)
	}
	if got := buffer.Advance(0, 31_000); len(got) != 1 || got[0].Seq != 3 {
		t.Fatalf("expired release = %+v", got)
	}
	if held := buffer.TakeLastHoldMillis(); held != 30_000 {
		t.Fatalf("held duration = %dms, want 30000ms", held)
	}
	got := buffer.Push(&sentinelv1.CanonicalEvent{Seq: 2}, 3, 32_000)
	if len(got) != 1 || got[0].Seq != 2 || !got[0].Late {
		t.Fatalf("late arrival = %+v", got)
	}
}

func TestReorderBufferDoesNotDelayWhenThereIsNoGap(t *testing.T) {
	buffer := NewReorderBuffer(30_000)
	got := buffer.Push(&sentinelv1.CanonicalEvent{Seq: 5}, 5, 1000)
	if len(got) != 1 || got[0].Seq != 5 {
		t.Fatalf("immediate release = %+v", got)
	}
}

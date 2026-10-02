package domain

import (
	"errors"
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
)

func TestQueuePrioritizesCriticalAndShedsNormal(t *testing.T) {
	queue := NewQueue(3, 2)
	normalOne := &sentinelv1.Frame{Vin: "normal-1", Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES}
	normalTwo := &sentinelv1.Frame{Vin: "normal-2", Kind: sentinelv1.FrameKind_FRAME_KIND_HEARTBEAT}
	critical := &sentinelv1.Frame{Vin: "critical", Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}
	if err := queue.Enqueue(normalOne); err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(normalTwo); err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(critical); err != nil {
		t.Fatalf("critical enqueue: %v", err)
	}
	criticalTwo := &sentinelv1.Frame{Vin: "critical-2", Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}
	if err := queue.Enqueue(criticalTwo); err != nil {
		t.Fatalf("critical enqueue at saturation: %v", err)
	}
	if queue.ShedNormal() != 1 || queue.Depth() != 3 {
		t.Fatalf("shed=%d depth=%d", queue.ShedNormal(), queue.Depth())
	}
	got, ok := queue.Dequeue()
	if !ok || got != critical {
		t.Fatalf("first dequeue = %v, %v", got, ok)
	}
	got, ok = queue.Dequeue()
	if !ok || got != criticalTwo {
		t.Fatalf("second dequeue = %v, %v", got, ok)
	}
	got, ok = queue.Dequeue()
	if !ok || got != normalTwo {
		t.Fatalf("third dequeue = %v, %v", got, ok)
	}
}

func TestQueueRejectsWhenNoNormalFrameCanBeShed(t *testing.T) {
	queue := NewQueue(2, 1)
	critical := &sentinelv1.Frame{Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}
	if err := queue.Enqueue(critical); err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(&sentinelv1.Frame{Vin: "normal", Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES}); err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(&sentinelv1.Frame{Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}); err != nil {
		t.Fatalf("critical enqueue after shedding normal frame: %v", err)
	}
	if err := queue.Enqueue(&sentinelv1.Frame{Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("critical enqueue without a normal frame to shed = %v", err)
	}
	if queue.ShedNormal() != 1 {
		t.Fatalf("shed normal count = %d", queue.ShedNormal())
	}
}

func TestQueueCompactsConsumedPrefixesUnderSustainedLoad(t *testing.T) {
	queue := NewQueue(4, 3)
	for index := 0; index < 3; index++ {
		if err := queue.Enqueue(&sentinelv1.Frame{Vin: "normal", Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES}); err != nil {
			t.Fatal(err)
		}
	}
	queue.Dequeue()
	for index := 0; index < 10_000; index++ {
		if err := queue.Enqueue(&sentinelv1.Frame{Vin: "normal", Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES}); err != nil {
			t.Fatal(err)
		}
		if err := queue.Enqueue(&sentinelv1.Frame{Vin: "critical", Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}); err != nil {
			t.Fatal(err)
		}
		queue.Dequeue()
		queue.Dequeue()
	}
	if len(queue.normal) > 2*queue.normalLimit || len(queue.critical) > 2*queue.capacity {
		t.Fatalf("queue storage grew beyond bounded compaction: normal=%d critical=%d", len(queue.normal), len(queue.critical))
	}
}

func TestQueueBatchAdmissionIsAtomic(t *testing.T) {
	queue := NewQueue(2, 2)
	critical := &sentinelv1.Frame{Vin: "critical", Kind: sentinelv1.FrameKind_FRAME_KIND_CRITICAL}
	if err := queue.Enqueue(critical); err != nil {
		t.Fatal(err)
	}
	batch := []*sentinelv1.Frame{
		{Vin: "normal-1", Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES},
		{Vin: "normal-2", Kind: sentinelv1.FrameKind_FRAME_KIND_SAMPLES},
	}
	if err := queue.EnqueueBatch(batch); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("oversized batch error = %v", err)
	}
	if queue.Depth() != 1 {
		t.Fatalf("rejected batch partially changed queue depth to %d", queue.Depth())
	}
	got, ok := queue.Dequeue()
	if !ok || got != critical {
		t.Fatalf("original queue item = %v, %v", got, ok)
	}
}

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
	"github.com/iraajayakumar/sentinel/internal/integrity/app"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
)

func replayPersistentDLQ(ctx context.Context, brokers []string, dialect uint32, registry *adapters.Registry, workers []*partitionWorker) error {
	reader, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(fmt.Sprintf("integrity-dlq-replay-%d-%d", dialect, time.Now().UnixNano())),
		kgo.ConsumeTopics("events.dlq"),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		return fmt.Errorf("create DLQ replay reader: %w", err)
	}
	defer reader.Close()
	idlePolls := 0
	for {
		pollContext, cancel := context.WithTimeout(ctx, time.Second)
		fetches := reader.PollFetches(pollContext)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if fetches.NumRecords() == 0 {
			idlePolls++
			if idlePolls >= 2 {
				return nil
			}
			continue
		}
		idlePolls = 0
		var replayErr error
		fetches.EachRecord(func(record *kgo.Record) {
			if replayErr != nil {
				return
			}
			deadLetter := new(sentinelv1.DeadLetter)
			if err := proto.Unmarshal(record.Value, deadLetter); err != nil || deadLetter.Reason != app.ReasonUnknownDialect {
				return
			}
			frame := new(sentinelv1.Frame)
			if err := proto.Unmarshal(deadLetter.Original, frame); err != nil || frame.Dialect != dialect {
				return
			}
			if _, ok := registry.Lookup(frame.Dialect, frame.SchemaVersion); !ok {
				return
			}
			if deadLetter.Partition < 0 || int(deadLetter.Partition) >= len(workers) {
				replayErr = fmt.Errorf("DLQ record refers to unconfigured source partition %d", deadLetter.Partition)
				return
			}
			request := replayRequest{
				frame: frame, original: append([]byte(nil), deadLetter.Original...),
				partition: deadLetter.Partition, offset: deadLetter.Offset,
				ingestMS: time.Now().UnixMilli(), done: make(chan error, 1),
			}
			worker := workers[deadLetter.Partition]
			select {
			case worker.replays <- request:
			case <-ctx.Done():
				replayErr = ctx.Err()
				return
			}
			select {
			case replayErr = <-request.done:
			case <-ctx.Done():
				replayErr = ctx.Err()
			}
		})
		if replayErr != nil {
			return replayErr
		}
	}
}

package main

// package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
	kafkaadapter "github.com/iraajayakumar/sentinel/internal/integrity/adapters/kafka"
	"github.com/iraajayakumar/sentinel/internal/integrity/app"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
)

type replayRequest struct {
	dialect   uint32
	frame     *sentinelv1.Frame
	original  []byte
	partition int32
	offset    int64
	ingestMS  int64
	done      chan error
}

type partitionWorker struct {
	partition int32
	records   chan *kgo.Record
	replays   chan replayRequest
	processor *app.Processor
}

type outputProducer interface {
	PublishEvent(context.Context, *sentinelv1.CanonicalEvent) error
	PublishDeadLetter(context.Context, *sentinelv1.DeadLetter, string) error
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("integrity stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	manifestPath := env("SIM_FLEET_MANIFEST", "data/fleet.jsonl")
	manifest, err := os.Open(manifestPath)
	if err != nil {
		return fmt.Errorf("open fleet manifest %q (run the simulator first): %w", manifestPath, err)
	}
	tenants, loadErr := app.LoadTenants(manifest)
	_ = manifest.Close()
	if loadErr != nil {
		return loadErr
	}
	brokers := strings.Split(env("KAFKA_BROKERS", "localhost:19092"), ",")
	producer, err := kafkaadapter.NewProducer(brokers)
	if err != nil {
		return err
	}
	defer producer.Close()
	partitions, err := strconv.Atoi(env("KAFKA_PARTITIONS", "12"))
	if err != nil || partitions < 1 {
		return errors.New("KAFKA_PARTITIONS must be a positive integer")
	}
	capacity, err := strconv.Atoi(env("INTEGRITY_QUEUE_CAPACITY", "256"))
	if err != nil || capacity < 2 {
		return errors.New("INTEGRITY_QUEUE_CAPACITY must be at least 2")
	}
	lateness, err := strconv.ParseInt(env("INTEGRITY_LATENESS_MS", "30000"), 10, 64)
	if err != nil || lateness < 0 {
		return errors.New("INTEGRITY_LATENESS_MS must be non-negative")
	}
	registry := adapters.NewRegistry()
	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...), kgo.ConsumerGroup(env("INTEGRITY_GROUP_ID", "integrity-v1")),
		kgo.ConsumeTopics("frames.raw"), kgo.DisableAutoCommit(),
	)
	if err != nil {
		return fmt.Errorf("create Integrity consumer: %w", err)
	}
	defer consumer.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workers := make([]*partitionWorker, partitions)
	for partition := range workers {
		worker := &partitionWorker{
			partition: int32(partition), records: make(chan *kgo.Record, capacity), replays: make(chan replayRequest),
			processor: app.NewProcessor(registry, tenants, lateness),
		}
		workers[partition] = worker
		go worker.run(ctx, consumer, producer)
	}
	replay := func(dialect uint32) error {
		for _, worker := range workers {
			request := replayRequest{dialect: dialect, done: make(chan error, 1)}
			select {
			case worker.replays <- request:
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case err := <-request.done:
				if err != nil {
					return err
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return replayPersistentDLQ(ctx, brokers, dialect, registry, workers)
	}
	admin := &http.Server{Addr: env("INTEGRITY_METRICS_ADDR", ":9102"), Handler: app.AdminHandler(registry, os.Getenv("INTEGRITY_ADMIN_TOKEN"), replay), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := admin.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Integrity admin listener failed", "error", err)
			stop()
		}
	}()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = admin.Shutdown(shutdown)
	}()
	for {
		fetches := consumer.PollFetches(ctx)
		for _, fetchErr := range fetches.Errors() {
			if ctx.Err() == nil {
				slog.Error("Kafka fetch failed", "topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
			}
		}
		fetches.EachRecord(func(record *kgo.Record) {
			if record.Partition < 0 || int(record.Partition) >= len(workers) {
				slog.Error("record partition exceeds configured workers", "partition", record.Partition)
				return
			}
			worker := workers[record.Partition]
			if len(worker.records) >= cap(worker.records)-1 {
				consumer.PauseFetchPartitions(map[string][]int32{"frames.raw": {record.Partition}})
			}
			select {
			case worker.records <- record:
				app.SetQueueDepth(totalQueueDepth(workers))
			case <-ctx.Done():
			}
		})
		if ctx.Err() != nil {
			return nil
		}
	}
}

func (worker *partitionWorker) run(ctx context.Context, consumer *kgo.Client, producer outputProducer) {
	for {
		select {
		case <-ctx.Done():
			return
		case request := <-worker.replays:
			request.done <- worker.replay(ctx, producer, request)
		case record := <-worker.records:
			worker.process(ctx, consumer, producer, record)
			if len(worker.records) < cap(worker.records)/4 {
				consumer.ResumeFetchPartitions(map[string][]int32{"frames.raw": {worker.partition}})
			}
			app.SetQueueDepth(len(worker.records))
		}
	}
}

func (worker *partitionWorker) process(ctx context.Context, consumer *kgo.Client, producer outputProducer, record *kgo.Record) {
	frame := new(sentinelv1.Frame)
	var result app.ProcessResult
	if err := proto.Unmarshal(record.Value, frame); err != nil {
		result = app.ProcessResult{Result: "dlq", DLQ: &sentinelv1.DeadLetter{Reason: app.ReasonBadSchema, Original: append([]byte(nil), record.Value...), Partition: record.Partition, Offset: record.Offset}}
	} else {
		result = worker.processor.ProcessFrame(frame, record.Value, record.Partition, record.Offset, time.Now().UnixMilli())
	}
	if err := publishResult(ctx, producer, result, record.Key); err != nil {
		slog.Error("failed publishing Integrity result; offset left uncommitted", "partition", record.Partition, "offset", record.Offset, "error", err)
		return
	}
	if result.Result == "dup" {
		app.RecordOutcome("dup", "")
	} else if len(result.Events) == 0 && result.DLQ != nil {
		app.RecordOutcome("dlq", result.DLQ.Reason)
	} else {
		for _, event := range result.Events {
			if event.Late {
				app.RecordOutcome("late", "")
			} else {
				app.RecordOutcome("ok", "")
			}
		}
		if result.DLQ != nil {
			app.RecordOutcome("dlq", result.DLQ.Reason)
		}
	}
	app.ObserveReorderHold(result.HoldSeconds)
	if err := retry(ctx, func() error { return consumer.CommitRecords(ctx, record) }); err != nil {
		slog.Error("failed committing Integrity offset", "partition", record.Partition, "offset", record.Offset, "error", err)
	}
}

func (worker *partitionWorker) replay(ctx context.Context, producer outputProducer, request replayRequest) error {
	if request.frame != nil {
		result := worker.processor.ProcessFrame(request.frame, request.original, request.partition, request.offset, request.ingestMS)
		return publishResult(ctx, producer, result, []byte(request.frame.Vin))
	}
	for _, result := range worker.processor.ReplayUnknown(request.dialect) {
		if err := publishResult(ctx, producer, result, nil); err != nil {
			return err
		}
	}
	return nil
}

func publishResult(ctx context.Context, producer outputProducer, result app.ProcessResult, key []byte) error {
	for _, event := range result.Events {
		if err := retry(ctx, func() error { return producer.PublishEvent(ctx, event) }); err != nil {
			return err
		}
	}
	if result.DLQ != nil {
		if err := retry(ctx, func() error { return producer.PublishDeadLetter(ctx, result.DLQ, string(key)) }); err != nil {
			return err
		}
	}
	return nil
}

func retry(ctx context.Context, operation func() error) error {
	for attempt := 0; ; attempt++ {
		if err := operation(); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		delay := time.Duration(min(attempt, 8)+1) * 100 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func totalQueueDepth(workers []*partitionWorker) int {
	total := 0
	for _, worker := range workers {
		total += len(worker.records)
	}
	return total
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

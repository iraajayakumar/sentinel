package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/brain"
	"github.com/iraajayakumar/sentinel/internal/edge"
	"github.com/iraajayakumar/sentinel/internal/evaluator"
	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
	integrity "github.com/iraajayakumar/sentinel/internal/integrity/app"
	"github.com/iraajayakumar/sentinel/internal/sim"
	"google.golang.org/protobuf/proto"
)

const (
	defaultShards      = 12
	frameQueueCapacity = 2048
	eventQueueCapacity = 4096
	demoDuration       = 3 * time.Hour
	allowedLatenessMS  = 30_000
)

type options struct {
	vehicles int
	speedup  int
	scenario bool
	addr     string
	labels   string
	report   bool
	seed     int64
}

type counters struct {
	frames     atomic.Uint64
	events     atomic.Uint64
	dups       atomic.Uint64
	dlq        atomic.Uint64
	late       atomic.Uint64
	frameBytes atomic.Uint64
	alerts     atomic.Uint64
	rawBytes   atomic.Uint64
}

type framePacket struct {
	frame *sentinelv1.Frame
	late  bool
}

type tickRequest struct {
	timestamp time.Time
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func run(arguments []string, stdout, stderr io.Writer) error {
	config := options{vehicles: 3000, speedup: 120, scenario: true, addr: ":8080", labels: "labels.jsonl", seed: 42}
	flags := flag.NewFlagSet("demo", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.IntVar(&config.vehicles, "vehicles", config.vehicles, "simulated vehicle count")
	flags.IntVar(&config.speedup, "speedup", config.speedup, "simulation speedup")
	flags.BoolVar(&config.scenario, "scenario", config.scenario, "enable scripted anomalies and decoys")
	flags.StringVar(&config.addr, "addr", config.addr, "HTTP listen address")
	flags.StringVar(&config.labels, "labels", config.labels, "ground-truth JSONL path")
	flags.BoolVar(&config.report, "report", false, "write detector evaluation after the run")
	flags.Int64Var(&config.seed, "seed", config.seed, "deterministic simulator seed")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if config.vehicles < 1 || config.speedup < 1 {
		return errors.New("vehicles and speedup must be positive")
	}
	if config.addr == "" {
		return errors.New("addr must not be empty")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return execute(ctx, config, stdout)
}

func execute(ctx context.Context, config options, stdout io.Writer) error {
	start := time.Date(2026, time.January, 5, 15, 30, 0, 0, time.UTC)
	fleet, err := sim.NewFleet(sim.Config{Vehicles: config.vehicles, Seed: config.seed, Shards: defaultShards, Start: start})
	if err != nil {
		return err
	}
	var labels []sim.Label
	if config.scenario {
		labels = sim.ScriptedLabels(fleet, fleet.Start.Add(time.Hour))
		sim.ApplyDemoLabels(fleet, labels)
		if err := sim.WriteLabels(config.labels, labels); err != nil {
			return err
		}
	}

	tenants := make(integrity.TenantMap, len(fleet.Vehicles))
	for _, vehicle := range fleet.Vehicles {
		tenants[vehicle.VIN] = tenantName(vehicle.TenantID)
	}
	processor := integrity.NewProcessor(adapters.NewRegistry(), tenants, allowedLatenessMS)
	frames := make(chan framePacket, frameQueueCapacity)
	events := make(chan *sentinelv1.CanonicalEvent, eventQueueCapacity)
	stats := &counters{}
	pipelineDone := make(chan struct{})
	go processFrames(ctx, processor, fleet, frames, events, stats, pipelineDone)
	store := brain.NewStore()
	staticStore := brain.NewStore()
	serverStarted := time.Now()
	server, serverErrors, err := startDashboard(config.addr, store, stats, serverStarted)
	if err != nil {
		return err
	}
	brainDone := make(chan struct{})
	go runBrain(events, store, staticStore, stats, brainDone)

	agents := make([]edge.Agent, len(fleet.Vehicles))
	for index, vehicle := range fleet.Vehicles {
		agent, err := edge.New(edge.Config{
			VIN: vehicle.VIN, Dialect: uint32(vehicle.Dialect), SchemaVersion: 1,
			PositionThresholdM: 5, SpeedThresholdKmh: 2, SoCThresholdPct: 1,
			EpsilonM: 10, FlushTicks: 10, HeartbeatTicks: 60,
		})
		if err != nil {
			return err
		}
		agents[index] = *agent
	}

	requests := make([]chan tickRequest, fleet.Shards)
	finished := make(chan struct{}, fleet.Shards)
	var workers sync.WaitGroup
	for shard := 0; shard < fleet.Shards; shard++ {
		requests[shard] = make(chan tickRequest)
		chaos, err := sim.NewNetworkChaos(sim.ChaosConfig{
			Seed: config.seed + int64(shard), DuplicateProbability: 0.02,
			ReorderProbability: 0.15, DelayProbability: 0.05, DropoutProbability: 0.01,
			ReorderWindow: 20 * time.Second, MinBurstTicks: 2, MaxBurstTicks: 20,
			ShiftBurstMultiplier: 3,
		})
		if err != nil {
			return err
		}
		workers.Add(1)
		go runShard(ctx, shard, fleet, agents, requests[shard], chaos, frames, finished, stats, &workers)
	}

	wallInterval := time.Second
	started := time.Now()
	ticks := int(demoDuration / time.Second)
	for tick := 0; tick < ticks; tick++ {
		if err := ctx.Err(); err != nil {
			break
		}
		timestamp := fleet.Start.Add(time.Duration(tick) * time.Second)
		for _, request := range requests {
			request <- tickRequest{timestamp: timestamp}
		}
		for range requests {
			select {
			case <-finished:
			case <-ctx.Done():
				break
			}
		}
		if (tick+1)%config.speedup == 0 {
			timer := time.NewTimer(wallInterval)
			select {
			case <-timer.C:
			case <-ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
			}
		}
	}
	for _, request := range requests {
		close(request)
	}
	workers.Wait()
	close(frames)
	<-pipelineDone
	close(events)
	<-brainDone

	fmt.Fprintf(stdout, "simulated %d vehicles for %s in %s; frames=%d canonical_events=%d duplicates=%d dlq=%d late=%d alerts=%d reduced_bytes=%d labels=%d\n",
		config.vehicles, demoDuration, time.Since(started).Round(time.Millisecond), stats.frames.Load(), stats.events.Load(), stats.dups.Load(), stats.dlq.Load(), stats.late.Load(), stats.alerts.Load(), stats.frameBytes.Load(), len(labels))
	if config.report {
		report := evaluator.Evaluate(labels, collectAlerts(store), collectAlerts(staticStore))
		if err := os.MkdirAll("evidence", 0o755); err != nil {
			return err
		}
		if err := evaluator.WriteMarkdown("evidence/detector-eval.md", report); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "evaluation: adaptive F1=%.4f static F1=%.4f (evidence/detector-eval.md)\n", report.Adaptive.F1, report.Static.F1)
	}
	if ctx.Err() == nil {
		address := config.addr
		if len(address) > 0 && address[0] == ':' {
			address = "localhost" + address
		}
		fmt.Fprintf(stdout, "serving demo UI at http://%s (Ctrl+C to stop)\n", address)
		select {
		case <-ctx.Done():
		case err := <-serverErrors:
			if err != nil {
				return fmt.Errorf("demo HTTP server: %w", err)
			}
		}
	}
	stopDashboard(context.Background(), server)
	return nil
}

func runShard(ctx context.Context, shard int, fleet *sim.Fleet, agents []edge.Agent, requests <-chan tickRequest, chaos *sim.NetworkChaos, frames chan<- framePacket, finished chan<- struct{}, stats *counters, workers *sync.WaitGroup) {
	defer workers.Done()
	events := make([]sim.Event, 0, len(fleet.Vehicles)/fleet.Shards+1)
	packets := make([]sim.Event, 0, 64)
	rawBuffer := make([]byte, 0, 320)
	darkSeen := make(map[int]bool)
	for request := range requests {
		if ctx.Err() != nil {
			finished <- struct{}{}
			continue
		}
		events = fleet.StepShard(shard, request.timestamp, events[:0])
		for _, event := range events {
			rawBuffer = appendRawJSON(rawBuffer[:0], event)
			stats.rawBytes.Add(uint64(len(rawBuffer)))
			if event.Drop {
				if darkSeen[event.Index] {
					continue
				}
				darkSeen[event.Index] = true
				event.EventType = "IGN_ON"
				event.Ignition = true
			} else {
				delete(darkSeen, event.Index)
			}
			output := agents[event.Index].Push(edge.Tick{
				Sample: event.Sample, SpeedKmh: float64(event.SpeedKmh), SoCPct: float64(event.SoCPct),
				Ignition: event.Ignition, Event: eventCode(event.EventType),
			})
			for frameIndex := 0; frameIndex < output.Count; frameIndex++ {
				frameEvent := sim.Event{Frame: output.Frames[frameIndex], Timestamp: event.Timestamp, Seq: output.Frames[frameIndex].SeqStart, Ignition: event.Ignition, Late: event.Late}
				packets = chaos.Deliver(frameEvent, packets[:0])
				for _, packet := range packets {
					select {
					case frames <- framePacket{frame: packet.Frame, late: packet.Late}:
					case <-ctx.Done():
					}
				}
			}
		}
		finished <- struct{}{}
	}
	packets = chaos.Flush(packets[:0])
	for _, packet := range packets {
		frames <- framePacket{frame: packet.Frame, late: packet.Late}
	}
}

func processFrames(ctx context.Context, processor *integrity.Processor, fleet *sim.Fleet, frames <-chan framePacket, events chan<- *sentinelv1.CanonicalEvent, stats *counters, done chan<- struct{}) {
	defer close(done)
	for packet := range frames {
		encoded, err := proto.Marshal(packet.frame)
		if err != nil {
			stats.dlq.Add(1)
			continue
		}
		result := processor.ProcessFrame(packet.frame, encoded, 0, int64(stats.frames.Load()), packet.frame.BaseTsMs)
		stats.frames.Add(1)
		stats.frameBytes.Add(uint64(len(encoded)))
		if result.Result == "dup" {
			stats.dups.Add(1)
		}
		if result.DLQ != nil {
			stats.dlq.Add(1)
		}
		for _, event := range result.Events {
			if packet.late {
				event.Late = true
			}
			if event.Late {
				stats.late.Add(1)
			}
			select {
			case events <- event:
			case <-ctx.Done():
			}
		}
	}
	finalStreamTime := fleet.Start.Add(demoDuration).Add(time.Duration(allowedLatenessMS) * time.Millisecond).UnixMilli()
	for _, vehicle := range fleet.Vehicles {
		for _, event := range processor.Advance(vehicle.VIN, finalStreamTime) {
			select {
			case events <- event:
			case <-ctx.Done():
			}
		}
	}
}

func runBrain(events <-chan *sentinelv1.CanonicalEvent, store, staticStore *brain.Store, stats *counters, done chan<- struct{}) {
	defer close(done)
	queues := make([]chan *sentinelv1.CanonicalEvent, defaultShards)
	var workers sync.WaitGroup
	for shard := range queues {
		queues[shard] = make(chan *sentinelv1.CanonicalEvent, 1024)
		workers.Add(1)
		go func(queue <-chan *sentinelv1.CanonicalEvent) {
			defer workers.Done()
			engine := brain.NewEngine(store)
			staticDetector := evaluator.NewStaticDetector()
			var watermark int64
			for event := range queue {
				stats.events.Add(1)
				if event.TsMs > watermark {
					watermark = event.TsMs
				}
				stats.alerts.Add(uint64(len(engine.Advance(watermark))))
				stats.alerts.Add(uint64(len(engine.Handle(event))))
				for _, alert := range staticDetector.Handle(event) {
					if alert.ID != "" {
						staticStore.UpsertAlert(alert)
					}
				}
				for _, alert := range staticDetector.Advance(watermark) {
					if alert.ID != "" {
						staticStore.UpsertAlert(alert)
					}
				}
			}
			for _, alert := range staticDetector.Advance(watermark) {
				if alert.ID != "" {
					staticStore.UpsertAlert(alert)
				}
			}
		}(queues[shard])
	}
	for event := range events {
		hasher := fnv.New32a()
		_, _ = hasher.Write([]byte(event.Vin))
		queues[hasher.Sum32()%uint32(len(queues))] <- event
	}
	for _, queue := range queues {
		close(queue)
	}
	workers.Wait()
}

func collectAlerts(store *brain.Store) []brain.Alert {
	result := make([]brain.Alert, 0)
	for _, tenant := range []string{"northstar", "metro", "cityride"} {
		result = append(result, store.Alerts(tenant)...)
	}
	return result
}

func eventCode(value string) sentinelv1.EventType {
	switch value {
	case "HARSH_BRAKE":
		return sentinelv1.EventType_EVENT_TYPE_HARSH_BRAKE
	case "HARSH_ACCEL":
		return sentinelv1.EventType_EVENT_TYPE_HARSH_ACCEL
	case "IGN_ON":
		return sentinelv1.EventType_EVENT_TYPE_IGN_ON
	case "IGN_OFF":
		return sentinelv1.EventType_EVENT_TYPE_IGN_OFF
	case "DTC_SET":
		return sentinelv1.EventType_EVENT_TYPE_DTC_SET
	default:
		return sentinelv1.EventType_EVENT_TYPE_UNSPECIFIED
	}
}

func tenantName(id uint8) string {
	switch id {
	case 0:
		return "northstar"
	case 1:
		return "metro"
	default:
		return "cityride"
	}
}

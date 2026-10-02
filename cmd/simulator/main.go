package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/clock"
	"github.com/iraajayakumar/sentinel/internal/edge"
	"github.com/iraajayakumar/sentinel/internal/sim"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"google.golang.org/protobuf/proto"
)

var (
	simEventsMetric = promauto.NewCounterVec(prometheus.CounterOpts{Name: "sim_events_total", Help: "Synthetic telemetry events generated."}, []string{"mode"})
	simBytesMetric  = promauto.NewCounterVec(prometheus.CounterOpts{Name: "sim_bytes_total", Help: "Synthetic telemetry bytes emitted to configured sinks."}, []string{"mode"})
)

type options struct {
	vehicles           int
	mode               string
	output             string
	sink               string
	speedup            int
	seed               int64
	labels             string
	minutes            int
	path               string
	target             string
	clientCert         string
	clientKey          string
	clientCA           string
	manifest           string
	shards             int
	chaos              bool
	duplicateRate      float64
	reorderRate        float64
	delayRate          float64
	dropoutRate        float64
	reorderWindow      int
	burstMin           int
	burstMax           int
	chaosConfigured    bool
	vehiclesConfigured bool
	speedupConfigured  bool
}

type totals struct {
	events        atomic.Uint64
	rawJSON       atomic.Uint64
	rawProto      atomic.Uint64
	reduced       atomic.Uint64
	frames        atomic.Uint64
	parkedEvents  atomic.Uint64
	parkedRaw     atomic.Uint64
	parkedProto   atomic.Uint64
	parkedReduced atomic.Uint64
	movingEvents  atomic.Uint64
	movingRaw     atomic.Uint64
	movingProto   atomic.Uint64
	movingReduced atomic.Uint64
	safety        atomic.Uint64
	safetySent    atomic.Uint64
	maxErrorM     atomic.Uint64
}

type sinks struct {
	frames  io.Writer
	raw     io.Writer
	network *frameWriter
	flush   func() error
	close   func()
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "simulator:", err)
		os.Exit(1)
	}
}

func loadEnvironment(config *options) error {
	for name, target := range map[string]*int{
		"SIM_VEHICLES": &config.vehicles, "SIM_SPEEDUP": &config.speedup,
		"SIM_BENCH_MINUTES": &config.minutes, "SIM_SHARDS": &config.shards,
		"SIM_REORDER_WINDOW": &config.reorderWindow, "SIM_DROPOUT_MIN": &config.burstMin,
		"SIM_DROPOUT_MAX": &config.burstMax,
	} {
		if value := os.Getenv(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("parse %s: %w", name, err)
			}
			*target = parsed
		}
	}
	if value := os.Getenv("SIM_SEED"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return fmt.Errorf("parse SIM_SEED: %w", err)
		}
		config.seed = parsed
	}
	config.vehiclesConfigured = os.Getenv("SIM_VEHICLES") != ""
	config.speedupConfigured = os.Getenv("SIM_SPEEDUP") != ""
	for name, target := range map[string]*float64{
		"SIM_DUPLICATE_RATE": &config.duplicateRate, "SIM_REORDER_RATE": &config.reorderRate,
		"SIM_DELAY_RATE": &config.delayRate, "SIM_DROPOUT_RATE": &config.dropoutRate,
	} {
		if value := os.Getenv(name); value != "" {
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return fmt.Errorf("parse %s: %w", name, err)
			}
			*target = parsed
		}
	}
	for name, target := range map[string]*string{
		"SIM_MODE": &config.mode, "SIM_OUTPUT": &config.output,
		"SIM_SINK": &config.sink, "SIM_LABELS": &config.labels,
		"SIM_TARGET": &config.target, "SIM_CLIENT_CERT": &config.clientCert,
		"SIM_CLIENT_KEY": &config.clientKey, "SIM_CLIENT_CA": &config.clientCA,
		"SIM_FLEET_MANIFEST": &config.manifest,
	} {
		if value := os.Getenv(name); value != "" {
			*target = value
		}
	}
	if value := os.Getenv("SIM_CHAOS"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("parse SIM_CHAOS: %w", err)
		}
		config.chaos = parsed
		config.chaosConfigured = true
	}
	return nil
}

func run(arguments []string, stdout, stderr io.Writer) error {
	if len(arguments) == 0 {
		return errors.New("expected subcommand: seed, live, or bench")
	}
	command := arguments[0]
	if command != "seed" && command != "live" && command != "bench" {
		return fmt.Errorf("unknown subcommand %q", command)
	}
	options := options{vehicles: 100_000, mode: "load", output: "reduced", sink: "discard", speedup: 1, minutes: 1, path: "simulator.frames", target: "https://localhost:8443/v1/frames", clientCert: "infra/secrets/oem-alpha.crt", clientKey: "infra/secrets/oem-alpha.key", clientCA: "infra/secrets/ca.crt", manifest: "data/fleet.jsonl", shards: 16, reorderWindow: 20, burstMin: 2, burstMax: 20, duplicateRate: 0.02, reorderRate: 0.15, delayRate: 0.05, dropoutRate: 0.01}
	if err := loadEnvironment(&options); err != nil {
		return err
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.IntVar(&options.vehicles, "vehicles", options.vehicles, "fleet size")
	flags.StringVar(&options.mode, "mode", options.mode, "load or demo")
	flags.StringVar(&options.output, "output", options.output, "raw, reduced, or both")
	flags.StringVar(&options.sink, "sink", options.sink, "discard or file")
	flags.IntVar(&options.speedup, "speedup", options.speedup, "simulation speedup")
	flags.Int64Var(&options.seed, "seed", options.seed, "deterministic seed (or SIM_SEED)")
	flags.StringVar(&options.labels, "labels", "", "ground-truth JSONL path")
	flags.IntVar(&options.minutes, "minutes", options.minutes, "simulated minutes for bench")
	flags.StringVar(&options.path, "file", options.path, "frame output path for file sink")
	flags.StringVar(&options.target, "target", options.target, "gateway HTTPS URL for HTTP sink")
	flags.StringVar(&options.clientCert, "client-cert", options.clientCert, "OEM client certificate path")
	flags.StringVar(&options.clientKey, "client-key", options.clientKey, "OEM client key path")
	flags.StringVar(&options.clientCA, "client-ca", options.clientCA, "gateway CA certificate path")
	flags.StringVar(&options.manifest, "manifest", options.manifest, "fleet VIN-to-tenant JSONL manifest path")
	flags.IntVar(&options.shards, "shards", options.shards, "simulator shard count")
	flags.BoolVar(&options.chaos, "chaos", false, "impair reduced-frame delivery (default on in demo)")
	flags.Float64Var(&options.duplicateRate, "duplicate-rate", 0.02, "frame duplication probability")
	flags.Float64Var(&options.reorderRate, "reorder-rate", 0.15, "frame reordering probability")
	flags.Float64Var(&options.delayRate, "delay-rate", 0.05, "frame delay probability")
	flags.Float64Var(&options.dropoutRate, "dropout-rate", 0.01, "buffered dropout burst probability")
	flags.IntVar(&options.reorderWindow, "reorder-window", 20, "maximum reorder window in seconds")
	flags.IntVar(&options.burstMin, "dropout-min", 2, "minimum buffered dropout length in ticks")
	flags.IntVar(&options.burstMax, "dropout-max", 20, "maximum buffered dropout length in ticks")
	if err := flags.Parse(arguments[1:]); err != nil {
		return err
	}
	if command == "live" && options.mode == "demo" {
		vehiclesExplicit := false
		flags.Visit(func(value *flag.Flag) {
			if value.Name == "vehicles" {
				vehiclesExplicit = true
			}
			if value.Name == "chaos" {
				options.chaosConfigured = true
			}
			if value.Name == "speedup" {
				options.speedupConfigured = true
			}
		})
		if !vehiclesExplicit && !options.vehiclesConfigured {
			options.vehicles = 5000
		}
		if options.labels == "" {
			options.labels = "labels.jsonl"
		}
		if !options.chaosConfigured {
			options.chaos = true
		}
		if !options.speedupConfigured {
			options.speedup = 60
		}
	}
	if options.vehicles < 1 || options.speedup < 1 || options.minutes < 1 || options.shards < 1 {
		return errors.New("vehicles, speedup, minutes, and shards must be positive")
	}
	if options.mode != "load" && options.mode != "demo" {
		return errors.New("mode must be load or demo")
	}
	if options.output != "raw" && options.output != "reduced" && options.output != "both" {
		return errors.New("output must be raw, reduced, or both")
	}
	if options.sink != "discard" && options.sink != "file" {
		if options.sink != "http" && options.sink != "kafka" {
			return errors.New("sink must be discard, file, http, or kafka")
		}
	}
	if command == "bench" || command == "seed" {
		return benchmark(options, stdout)
	}
	return live(options, stdout)
}

func benchmark(options options, output io.Writer) error {
	fleet, agents, err := setup(options)
	if err != nil {
		return err
	}
	if err := writeFleetManifest(options.manifest, fleet); err != nil {
		return err
	}
	chaoses, err := newChaos(options, fleet.Shards)
	if err != nil {
		return err
	}
	writer, err := openSink(options)
	if err != nil {
		return err
	}
	defer writer.close()
	clockState := clock.NewSimulated(fleet.Start)
	result := &totals{}
	started := time.Now()
	var sinkMu sync.Mutex
	var workers sync.WaitGroup
	for shard := 0; shard < fleet.Shards; shard++ {
		workers.Add(1)
		go func(shard int) {
			defer workers.Done()
			events := make([]sim.Event, 0, options.vehicles/fleet.Shards+1)
			rawBuffer := make([]byte, 0, 512)
			packetBuffer := make([]sim.Event, 0, 64)
			for tick := 0; tick < options.minutes*60; tick++ {
				timestamp := fleet.Start.Add(time.Duration(tick) * time.Second)
				events = fleet.StepShard(shard, timestamp, events[:0])
				for _, event := range events {
					rawBuffer, packetBuffer = processEvent(event, &agents[event.Index], result, writer, options, &sinkMu, rawBuffer, chaoses[shard], packetBuffer)
				}
				if shard == 0 {
					clockState.Set(timestamp)
				}
			}
			if chaoses[shard] != nil {
				packetBuffer = chaoses[shard].Flush(packetBuffer[:0])
				for _, packet := range packetBuffer {
					writeFrame(packet.Frame, packet.Ignition, result, writer, options, &sinkMu)
				}
			}
		}(shard)
	}
	workers.Wait()
	if err := writer.flush(); err != nil {
		return err
	}
	peakRSS, rssErr := peakRSSBytes()
	printStats(output, result, options, time.Since(started), peakRSS, rssErr, estimatedStateBytes(fleet, agents))
	return nil
}

func live(options options, output io.Writer) error {
	fleet, agents, err := setup(options)
	if err != nil {
		return err
	}
	if err := writeFleetManifest(options.manifest, fleet); err != nil {
		return err
	}
	metricsServer := startMetricsServer()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = metricsServer.Shutdown(ctx)
	}()
	chaoses, err := newChaos(options, fleet.Shards)
	if err != nil {
		return err
	}
	writer, err := openSink(options)
	if err != nil {
		return err
	}
	defer writer.close()
	clockState := clock.NewSimulated(fleet.Start)
	result := &totals{}
	requests := make([]chan time.Time, fleet.Shards)
	finished := make(chan struct{}, fleet.Shards)
	var sinkMu sync.Mutex
	var workers sync.WaitGroup
	for shard := range requests {
		requests[shard] = make(chan time.Time)
		workers.Add(1)
		go func(shard int) {
			defer workers.Done()
			events := make([]sim.Event, 0, options.vehicles/fleet.Shards+1)
			rawBuffer := make([]byte, 0, 512)
			packetBuffer := make([]sim.Event, 0, 64)
			for timestamp := range requests[shard] {
				events = fleet.StepShard(shard, timestamp, events[:0])
				for _, event := range events {
					if event.Drop {
						result.events.Add(1)
						continue
					}
					rawBuffer, packetBuffer = processEvent(event, &agents[event.Index], result, writer, options, &sinkMu, rawBuffer, chaoses[shard], packetBuffer)
				}
				finished <- struct{}{}
			}
			if chaos := chaoses[shard]; chaos != nil {
				packetBuffer = chaos.Flush(packetBuffer[:0])
				for _, packet := range packetBuffer {
					writeFrame(packet.Frame, packet.Ignition, result, writer, options, &sinkMu)
				}
			}
		}(shard)
	}
	started := time.Now()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	steps := 180 * 60
liveLoop:
	for tick := 0; options.mode != "demo" || tick < steps; tick++ {
		timestamp := clockState.Now()
		for _, request := range requests {
			request <- timestamp
		}
		for range requests {
			<-finished
		}
		clockState.Advance(time.Second)
		if options.mode == "demo" && (tick+1)%options.speedup != 0 {
			continue
		}
		select {
		case <-ticker.C:
		case <-stop:
			if options.mode == "demo" {
				tick = steps
			} else {
				break liveLoop
			}
		}
	}
	for _, request := range requests {
		close(request)
	}
	workers.Wait()
	if err := writer.flush(); err != nil {
		return err
	}
	peakRSS, rssErr := peakRSSBytes()
	printStats(output, result, options, time.Since(started), peakRSS, rssErr, estimatedStateBytes(fleet, agents))
	return nil
}

func setup(options options) (*sim.Fleet, []edge.Agent, error) {
	fleet, err := sim.NewFleet(sim.Config{Vehicles: options.vehicles, Seed: options.seed, Shards: options.shards})
	if err != nil {
		return nil, nil, err
	}
	if options.mode == "demo" && options.labels != "" {
		labels := sim.ScriptedLabels(fleet, fleet.Start)
		sim.ApplyDemoLabels(fleet, labels)
		if err := sim.WriteLabels(options.labels, labels); err != nil {
			return nil, nil, err
		}
	}
	agents := make([]edge.Agent, options.vehicles)
	for index, vehicle := range fleet.Vehicles {
		agent, agentErr := edge.New(edge.Config{VIN: vehicle.VIN, Dialect: uint32(vehicle.Dialect), SchemaVersion: 1, PositionThresholdM: 5, SpeedThresholdKmh: 2, SoCThresholdPct: 1, EpsilonM: 10, FlushTicks: 10, HeartbeatTicks: 60})
		if agentErr != nil {
			return nil, nil, agentErr
		}
		agents[index] = *agent
	}
	return fleet, agents, nil
}

func processEvent(event sim.Event, agent *edge.Agent, result *totals, writer *sinks, options options, sinkMu *sync.Mutex, rawBuffer []byte, chaos *sim.NetworkChaos, packetBuffer []sim.Event) ([]byte, []sim.Event) {
	result.events.Add(1)
	simEventsMetric.WithLabelValues(options.mode).Inc()
	rawBytes := appendRawJSON(rawBuffer[:0], event)
	result.rawJSON.Add(uint64(len(rawBytes)))
	rawEvent := sentinelv1.CanonicalEvent{Vin: event.VIN, TenantId: event.TenantID, TsMs: event.Sample.TimestampMS, LatE6: event.Sample.LatE6, LonE6: event.Sample.LonE6, SpeedKmh: event.SpeedKmh, OdoM: event.Sample.OdoM, Ignition: event.Ignition, Evt: eventCode(event.EventType), Seq: event.Seq, Dialect: uint32(event.Dialect)}
	if event.DTC != "" {
		rawEvent.Dtc = []string{event.DTC}
	}
	result.rawProto.Add(uint64(proto.Size(&rawEvent)))
	if isSafetyEvent(event.EventType) {
		result.safety.Add(1)
	}
	if event.Ignition {
		result.movingEvents.Add(1)
		result.movingRaw.Add(uint64(len(rawBytes)))
		result.movingProto.Add(uint64(proto.Size(&rawEvent)))
	} else {
		result.parkedEvents.Add(1)
		result.parkedRaw.Add(uint64(len(rawBytes)))
		result.parkedProto.Add(uint64(proto.Size(&rawEvent)))
	}
	if options.output != "reduced" && writer.raw != io.Discard {
		simBytesMetric.WithLabelValues(options.mode).Add(float64(len(rawBytes) + 1))
		if sinkMu != nil {
			sinkMu.Lock()
		}
		_, _ = writer.raw.Write(rawBytes)
		_, _ = writer.raw.Write([]byte{'\n'})
		if sinkMu != nil {
			sinkMu.Unlock()
		}
	}
	var dtcs []string
	if event.DTC != "" {
		dtcs = []string{event.DTC}
	}
	output := agent.Push(edge.Tick{Sample: event.Sample, SpeedKmh: float64(event.SpeedKmh), SoCPct: float64(event.SoCPct), Ignition: event.Ignition, DTC: dtcs, Event: eventCode(event.EventType)})
	updateMax(&result.maxErrorM, agent.LastMaxPositionErrorM())
	for index := 0; index < output.Count; index++ {
		current := output.Frames[index]
		if chaos == nil {
			writeFrame(current, event.Ignition, result, writer, options, sinkMu)
			continue
		}
		packet := sim.Event{Frame: current, Timestamp: event.Timestamp, Seq: current.SeqStart, Ignition: event.Ignition}
		packetBuffer = chaos.Deliver(packet, packetBuffer[:0])
		for _, delivered := range packetBuffer {
			writeFrame(delivered.Frame, delivered.Ignition, result, writer, options, sinkMu)
		}
	}
	return rawBytes[:0], packetBuffer
}

func writeFrame(frame *sentinelv1.Frame, moving bool, result *totals, writer *sinks, options options, sinkMu *sync.Mutex) {
	if frame == nil {
		return
	}
	size := proto.Size(frame)
	var prefix [binary.MaxVarintLen32]byte
	length := binary.PutUvarint(prefix[:], uint64(size))
	wireSize := uint64(size + length)
	result.reduced.Add(wireSize)
	result.frames.Add(1)
	if moving {
		result.movingReduced.Add(wireSize)
	} else {
		result.parkedReduced.Add(wireSize)
	}
	if frame.Kind == sentinelv1.FrameKind_FRAME_KIND_CRITICAL {
		result.safetySent.Add(1)
	}
	if options.output == "raw" || writer.frames == io.Discard && writer.network == nil {
		return
	}
	encoded, err := proto.Marshal(frame)
	if err != nil {
		return
	}
	if writer.network != nil {
		byteCount := wireSize
		if options.sink == "kafka" {
			byteCount = uint64(len(encoded))
		}
		simBytesMetric.WithLabelValues(options.mode).Add(float64(byteCount))
		_ = writer.network.Publish(frame, encoded)
		return
	}
	if sinkMu != nil {
		sinkMu.Lock()
	}
	simBytesMetric.WithLabelValues(options.mode).Add(float64(wireSize))
	_, _ = writer.frames.Write(prefix[:length])
	_, _ = writer.frames.Write(encoded)
	if sinkMu != nil {
		sinkMu.Unlock()
	}
}

func newChaos(options options, shards int) ([]*sim.NetworkChaos, error) {
	result := make([]*sim.NetworkChaos, shards)
	if !options.chaos {
		return result, nil
	}
	for shard := range result {
		chaos, err := sim.NewNetworkChaos(sim.ChaosConfig{
			Seed: options.seed + int64(shard), DuplicateProbability: options.duplicateRate,
			ReorderProbability: options.reorderRate, DelayProbability: options.delayRate,
			DropoutProbability: options.dropoutRate, ReorderWindow: time.Duration(options.reorderWindow) * time.Second,
			MinBurstTicks: options.burstMin, MaxBurstTicks: options.burstMax, ShiftBurstMultiplier: 3,
		})
		if err != nil {
			return nil, err
		}
		result[shard] = chaos
	}
	return result, nil
}

func appendRawJSON(buffer []byte, event sim.Event) []byte {
	buffer = append(buffer, `{"vin":"`...)
	buffer = append(buffer, event.VIN...)
	buffer = append(buffer, `","ts":`...)
	buffer = strconv.AppendInt(buffer, event.Sample.TimestampMS, 10)
	buffer = append(buffer, `,"lat":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.Sample.LatE6)/1e6, 'f', 6, 64)
	buffer = append(buffer, `,"lon":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.Sample.LonE6)/1e6, 'f', 6, 64)
	buffer = append(buffer, `,"speed_kmh":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.SpeedKmh), 'f', 2, 32)
	buffer = append(buffer, `,"heading":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.Heading), 'f', 2, 32)
	buffer = append(buffer, `,"soc_pct":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.SoCPct), 'f', 2, 32)
	buffer = append(buffer, `,"fuel_pct":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.FuelPct), 'f', 2, 32)
	buffer = append(buffer, `,"odo_m":`...)
	buffer = strconv.AppendInt(buffer, event.Sample.OdoM, 10)
	buffer = append(buffer, `,"dialect":`...)
	buffer = strconv.AppendUint(buffer, uint64(event.Dialect), 10)
	buffer = append(buffer, `,"ignition":`...)
	if event.Ignition {
		buffer = append(buffer, "true"...)
	} else {
		buffer = append(buffer, "false"...)
	}
	buffer = append(buffer, `,"evt":"`...)
	buffer = append(buffer, event.EventType...)
	buffer = append(buffer, `","seq":`...)
	buffer = strconv.AppendUint(buffer, event.Seq, 10)
	buffer = append(buffer, `,"dtc":[`...)
	if event.DTC != "" {
		buffer = append(buffer, `"`...)
		buffer = append(buffer, event.DTC...)
		buffer = append(buffer, `"`...)
	}
	buffer = append(buffer, ']')
	return append(buffer, '}')
}

func openSink(options options) (*sinks, error) {
	if options.sink == "discard" {
		return &sinks{frames: io.Discard, raw: io.Discard, flush: func() error { return nil }, close: func() {}}, nil
	}
	if options.sink == "http" {
		writer, err := newHTTPFrameWriter(options)
		if err != nil {
			return nil, err
		}
		return &sinks{frames: io.Discard, raw: io.Discard, network: writer, flush: writer.Flush, close: writer.Close}, nil
	}
	if options.sink == "kafka" {
		writer, err := newKafkaFrameWriter(os.Getenv("KAFKA_BROKERS"))
		if err != nil {
			return nil, err
		}
		return &sinks{frames: io.Discard, raw: io.Discard, network: writer, flush: writer.Flush, close: writer.Close}, nil
	}
	result := &sinks{frames: io.Discard, raw: io.Discard}
	var buffers []*bufio.Writer
	var files []*os.File
	create := func(path string) (io.Writer, error) {
		file, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		buffer := bufio.NewWriterSize(file, 1<<20)
		files = append(files, file)
		buffers = append(buffers, buffer)
		return buffer, nil
	}
	if options.output != "raw" {
		writer, err := create(options.path)
		if err != nil {
			return nil, err
		}
		result.frames = writer
	}
	if options.output != "reduced" {
		path := options.path
		if options.output == "both" {
			path += ".raw.jsonl"
		}
		writer, err := create(path)
		if err != nil {
			for _, file := range files {
				_ = file.Close()
			}
			return nil, err
		}
		result.raw = writer
	}
	result.flush = func() error {
		for _, buffer := range buffers {
			if err := buffer.Flush(); err != nil {
				return err
			}
		}
		return nil
	}
	result.close = func() {
		_ = result.flush()
		for _, file := range files {
			_ = file.Close()
		}
	}
	return result, nil
}

func printStats(output io.Writer, result *totals, options options, elapsed time.Duration, peakRSS uint64, rssErr error, stateBytes uint64) {
	events := result.events.Load()
	seconds := elapsed.Seconds()
	if seconds == 0 {
		seconds = 1
	}
	raw, reduced := result.rawJSON.Load(), result.reduced.Load()
	parkedJSONRatio := ratio(result.parkedRaw.Load(), result.parkedReduced.Load())
	movingJSONRatio := ratio(result.movingRaw.Load(), result.movingReduced.Load())
	parkedProtoRatio := ratio(result.parkedProto.Load(), result.parkedReduced.Load())
	movingProtoRatio := ratio(result.movingProto.Load(), result.movingReduced.Load())
	fmt.Fprintln(output, "metric\tvalue")
	fmt.Fprintf(output, "vehicles\t%d\n", options.vehicles)
	fmt.Fprintf(output, "events\t%d\n", events)
	fmt.Fprintf(output, "raw JSON bytes (actual encoding)\t%d\n", raw)
	fmt.Fprintf(output, "raw Protobuf bytes\t%d\n", result.rawProto.Load())
	fmt.Fprintf(output, "reduced frame bytes (Protobuf + length prefix)\t%d\n", reduced)
	fmt.Fprintf(output, "reduction ratio vs raw JSON\t%.2f%%\n", percent(raw, reduced))
	fmt.Fprintf(output, "reduction ratio vs raw Protobuf\t%.2f%%\n", percent(result.rawProto.Load(), reduced))
	fmt.Fprintf(output, "parked reduction ratio vs JSON / Protobuf\t%.2f%% / %.2f%%\n", parkedJSONRatio, parkedProtoRatio)
	fmt.Fprintf(output, "moving reduction ratio vs JSON / Protobuf\t%.2f%% / %.2f%%\n", movingJSONRatio, movingProtoRatio)
	fmt.Fprintf(output, "safety events generated/delivered\t%d/%d\n", result.safety.Load(), result.safetySent.Load())
	fmt.Fprintf(output, "generation throughput events/sec\t%.0f\n", float64(events)/seconds)
	fmt.Fprintf(output, "generation wall seconds\t%.3f\n", elapsed.Seconds())
	fmt.Fprintf(output, "Go runtime / CPUs\t%s/%s / %d\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	fmt.Fprintf(output, "estimated retained fleet + edge state bytes\t%d\n", stateBytes)
	if rssErr != nil {
		fmt.Fprintln(output, "peak RSS bytes\tunavailable:", rssErr)
	} else {
		fmt.Fprintf(output, "peak RSS bytes\t%d\n", peakRSS)
	}
	fmt.Fprintf(output, "reconstruction max position error (m)\t%.3f\n", math.Float64frombits(result.maxErrorM.Load()))
}

func estimatedStateBytes(fleet *sim.Fleet, agents []edge.Agent) uint64 {
	if fleet == nil || len(fleet.Vehicles) == 0 {
		return 0
	}
	total := uint64(len(fleet.Vehicles)) * uint64(unsafe.Sizeof(fleet.Vehicles[0]))
	for index := range agents {
		total += agents[index].EstimatedRetainedBytes()
	}
	return total
}

func ratio(original, reduced uint64) float64 {
	if original == 0 {
		return 0
	}
	return 100 * (1 - float64(reduced)/float64(original))
}

func percent(original, reduced uint64) float64 { return ratio(original, reduced) }

func eventCode(event string) sentinelv1.EventType {
	switch event {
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

func isSafetyEvent(event string) bool { return event != "" && event != "NONE" }

func updateMax(target *atomic.Uint64, value float64) {
	encoded := math.Float64bits(value)
	for {
		current := target.Load()
		if math.Float64frombits(current) >= value || target.CompareAndSwap(current, encoded) {
			return
		}
	}
}

func peakRSSBytes() (uint64, error) {
	if runtime.GOOS == "windows" {
		command := exec.Command("powershell", "-NoProfile", "-Command", fmt.Sprintf("(Get-Process -Id %d).PeakWorkingSet64", os.Getpid()))
		output, err := command.Output()
		if err != nil {
			return 0, err
		}
		return strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	}
	if runtime.GOOS == "linux" {
		status, err := os.ReadFile("/proc/self/status")
		if err != nil {
			return 0, err
		}
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "VmHWM:") {
				fields := strings.Fields(line)
				if len(fields) < 2 {
					return 0, errors.New("malformed VmHWM value")
				}
				kibibytes, parseErr := strconv.ParseUint(fields[1], 10, 64)
				return kibibytes * 1024, parseErr
			}
		}
		return 0, errors.New("VmHWM not found")
	}
	return 0, fmt.Errorf("peak RSS query unsupported on %s", runtime.GOOS)
}

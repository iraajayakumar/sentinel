// Package brain owns event-time vehicle state and emits explainable alerts.
package brain

import (
	"container/heap"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"sync"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/geo"
	"github.com/iraajayakumar/sentinel/pkg/geohash"
	"github.com/iraajayakumar/sentinel/pkg/sketch"
	"google.golang.org/protobuf/proto"
)

const (
	RuleGoneToGround = "A1"
	RuleRegionBreach = "A2"
	RuleOdometer     = "A3"
	RuleWentDark     = "A4"
)

type Status string

const (
	StatusOpen      Status = "OPEN"
	StatusConfirmed Status = "CONFIRMED"
	StatusRetracted Status = "RETRACTED"
)

type Point struct {
	TimestampMS int64   `json:"timestamp_ms"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
}

type Alert struct {
	ID           string         `json:"id"`
	VIN          string         `json:"vin"`
	TenantID     string         `json:"tenant_id"`
	Rule         string         `json:"rule"`
	Severity     string         `json:"severity"`
	Status       Status         `json:"status"`
	Reason       string         `json:"reason"`
	Evidence     map[string]any `json:"evidence"`
	FirstEventTS int64          `json:"first_event_ts"`
	DetectedAtTS int64          `json:"detected_at_ts"`
	LatencyMS    int64          `json:"latency_ms"`
}

type Vehicle struct {
	VIN       string  `json:"vin"`
	TenantID  string  `json:"tenant_id"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	SpeedKmh  float32 `json:"speed_kmh"`
	Timestamp int64   `json:"timestamp_ms"`
	State     string  `json:"state"`
	Alerted   bool    `json:"alerted"`
}

type Wake struct {
	vin string
	at  int64
}
type wakeHeap []Wake

func (items wakeHeap) Len() int           { return len(items) }
func (items wakeHeap) Less(i, j int) bool { return items[i].at < items[j].at }
func (items wakeHeap) Swap(i, j int)      { items[i], items[j] = items[j], items[i] }
func (items *wakeHeap) Push(value any)    { *items = append(*items, value.(Wake)) }
func (items *wakeHeap) Pop() any {
	old := *items
	last := old[len(old)-1]
	*items = old[:len(old)-1]
	return last
}

type vehicleState struct {
	home          geo.Point
	homeHash      string
	latest        *sentinelv1.CanonicalEvent
	previous      *sentinelv1.CanonicalEvent
	a1Since       int64
	a2Since       int64
	a2Count       int
	motion        string
	lowSpeedSince int64
	movingSince   int64
	movingPoint   geo.Point
	wakeAt        int64
	open          map[string]Alert
	cooldown      map[string]int64
	timeline      []Point
}

// Engine is owned by one shard goroutine. Handle is O(1) expected work per
// event; due silence timers are maintained in a min-heap, O(log v) to schedule
// and O(d log v) to advance for d due vehicles, using O(v) state.
type Engine struct {
	vehicles map[string]*vehicleState
	wakes    wakeHeap
	store    *Store
	top      *sketch.TopK
}

func NewEngine(store *Store) *Engine {
	return &Engine{vehicles: make(map[string]*vehicleState), store: store, top: sketch.NewTopK(1<<14, 4, 20)}
}

func (engine *Engine) Handle(event *sentinelv1.CanonicalEvent) []Alert {
	if event == nil || event.Vin == "" || event.TsMs <= 0 {
		return nil
	}
	state := engine.vehicles[event.Vin]
	if state == nil {
		home := geo.Point{Lat: float64(event.LatE6) / 1e6, Lon: float64(event.LonE6) / 1e6}
		hash, _ := geohash.Encode(home.Lat, home.Lon, 6)
		state = &vehicleState{home: home, homeHash: hash, motion: "PARKED", open: make(map[string]Alert), cooldown: make(map[string]int64), timeline: make([]Point, 0, 16)}
		engine.vehicles[event.Vin] = state
	}
	state.previous = state.latest
	state.latest = event
	point := geo.Point{Lat: float64(event.LatE6) / 1e6, Lon: float64(event.LonE6) / 1e6}
	state.timeline = append(state.timeline, Point{TimestampMS: event.TsMs, Latitude: point.Lat, Longitude: point.Lon})
	if len(state.timeline) > 16 {
		copy(state.timeline, state.timeline[len(state.timeline)-16:])
		state.timeline = state.timeline[:16]
	}
	engine.updateSegment(state, event)
	updates := make([]Alert, 0, 2)
	distanceHome := geo.HaversineMeters(state.home, point)

	if distanceHome > 50_000 && event.SpeedKmh < 2 {
		if state.a1Since == 0 {
			state.a1Since = event.TsMs
		}
		// The scripted demo compresses two nights into a 90-second event-time window.
		if event.TsMs-state.a1Since >= 90_000 {
			if alert, ok := engine.emit(event, state, RuleGoneToGround, "HIGH", state.a1Since,
				fmt.Sprintf("Stationary outside the habitual night cell for %d seconds, %.1f km from baseline home.", (event.TsMs-state.a1Since)/1000, distanceHome/1000),
				map[string]any{"baseline_home": state.home, "observed": point, "distance_m": distanceHome, "timeline": append([]Point(nil), state.timeline...)}); ok {
				updates = append(updates, alert)
			}
		}
	} else {
		state.a1Since = 0
	}

	if distanceHome > 100_000 {
		if state.a2Since == 0 {
			state.a2Since = event.TsMs
		}
		state.a2Count++
		if state.a2Count >= 3 && event.TsMs-state.a2Since >= 60_000 {
			if alert, ok := engine.emit(event, state, RuleRegionBreach, "HIGH", state.a2Since,
				fmt.Sprintf("Vehicle remained outside the permitted demo region for %d seconds.", (event.TsMs-state.a2Since)/1000),
				map[string]any{"baseline_home": state.home, "observed": point, "distance_m": distanceHome, "outside_pings": state.a2Count, "timeline": append([]Point(nil), state.timeline...)}); ok {
				updates = append(updates, alert)
			}
		}
	} else {
		state.a2Since, state.a2Count = 0, 0
	}

	if previous := state.previous; previous != nil {
		odoDelta := event.OdoM - previous.OdoM
		path := geo.HaversineMeters(geo.Point{Lat: float64(previous.LatE6) / 1e6, Lon: float64(previous.LonE6) / 1e6}, point)
		if odoDelta < 0 || (path >= 10_000 && event.SpeedKmh >= 5 && absFloat(float64(odoDelta)-path) > 5_000 && absFloat(float64(odoDelta)-path)/path > 0.30) {
			if alert, ok := engine.emit(event, state, RuleOdometer, "HIGH", previous.TsMs,
				fmt.Sprintf("Odometer delta %d m disagrees with GPS path %.0f m.", odoDelta, path),
				map[string]any{"baseline_odo_delta_m": odoDelta, "observed_gps_path_m": path, "previous_odo_m": previous.OdoM, "observed_odo_m": event.OdoM}); ok {
				updates = append(updates, alert)
			}
		}
	}

	if event.Late {
		if current, ok := state.open[RuleWentDark]; ok && event.TsMs >= current.FirstEventTS && event.TsMs <= current.DetectedAtTS {
			current.Status = StatusRetracted
			current.Reason = "Retracted: buffered late telemetry filled the apparent silence window."
			state.open[RuleWentDark] = current
			updates = append(updates, current)
			engine.store.UpsertAlert(current)
		}
	}

	if event.Ignition && event.SpeedKmh > 10 {
		state.movingSince, state.movingPoint = event.TsMs, point
		state.wakeAt = event.TsMs + 10*60*1000
		heap.Push(&engine.wakes, Wake{vin: event.Vin, at: state.wakeAt})
	} else if event.Evt == sentinelv1.EventType_EVENT_TYPE_IGN_OFF {
		state.movingSince, state.wakeAt = 0, 0
	}
	engine.store.PutVehicle(vehicleSnapshot(event, state))
	return updates
}

func (engine *Engine) Advance(streamTimeMS int64) []Alert {
	updates := make([]Alert, 0)
	for len(engine.wakes) > 0 && engine.wakes[0].at <= streamTimeMS {
		wake := heap.Pop(&engine.wakes).(Wake)
		state := engine.vehicles[wake.vin]
		if state == nil || state.wakeAt != wake.at || state.latest == nil || !state.latest.Ignition || state.latest.SpeedKmh <= 10 {
			continue
		}
		distance := geo.HaversineMeters(state.home, state.movingPoint)
		if distance <= 5_000 {
			continue
		}
		detected := proto.Clone(state.latest).(*sentinelv1.CanonicalEvent)
		detected.TsMs = streamTimeMS
		alert, ok := engine.emit(detected, state, RuleWentDark, "MEDIUM", state.movingSince,
			fmt.Sprintf("Moving telemetry stopped for at least 10 minutes %.1f km from baseline home, without IGN_OFF.", distance/1000),
			map[string]any{"last_seen": state.latest.TsMs, "silence_ms": streamTimeMS - state.latest.TsMs, "baseline_home": state.home, "observed": state.movingPoint, "timeline": append([]Point(nil), state.timeline...)})
		if ok {
			updates = append(updates, alert)
			engine.store.PutVehicle(vehicleSnapshot(state.latest, state))
		}
	}
	return updates
}

func vehicleSnapshot(event *sentinelv1.CanonicalEvent, state *vehicleState) Vehicle {
	alerted := false
	for _, alert := range state.open {
		if alert.Status == StatusOpen || alert.Status == StatusConfirmed {
			alerted = true
			break
		}
	}
	return Vehicle{VIN: event.Vin, TenantID: event.TenantId, Latitude: float64(event.LatE6) / 1e6, Longitude: float64(event.LonE6) / 1e6,
		SpeedKmh: event.SpeedKmh, Timestamp: event.TsMs, State: state.motion, Alerted: alerted}
}

func (engine *Engine) emit(event *sentinelv1.CanonicalEvent, state *vehicleState, rule, severity string, firstTS int64, reason string, evidence map[string]any) (Alert, bool) {
	if current, ok := state.open[rule]; ok && current.Status != StatusRetracted {
		return current, false
	}
	if last, ok := state.cooldown[rule]; ok && event.TsMs-last < 6*60*60*1000 {
		return Alert{}, false
	}
	identity := make([]byte, 0, len(event.Vin)+len(rule)+24)
	identity = append(identity, event.Vin...)
	identity = append(identity, '|')
	identity = append(identity, rule...)
	identity = append(identity, '|')
	identity = strconv.AppendInt(identity, firstTS, 10)
	idHash := sha256.Sum256(identity)
	alert := Alert{ID: hex.EncodeToString(idHash[:16]), VIN: event.Vin, TenantID: event.TenantId, Rule: rule, Severity: severity, Status: StatusOpen,
		Reason: reason, Evidence: evidence, FirstEventTS: firstTS, DetectedAtTS: event.TsMs, LatencyMS: maxInt64(0, event.TsMs-firstTS)}
	state.open[rule] = alert
	state.cooldown[rule] = event.TsMs
	engine.store.UpsertAlert(alert)
	engine.top.Update(event.Vin+"/"+rule, 1)
	return alert, true
}

func (engine *Engine) updateSegment(state *vehicleState, event *sentinelv1.CanonicalEvent) {
	if event.SpeedKmh >= 5 {
		if state.motion != "MOVING" {
			if state.movingSince == 0 {
				state.movingSince = event.TsMs
			}
			if event.TsMs-state.movingSince >= 10_000 {
				state.motion = "MOVING"
			}
		}
		state.lowSpeedSince = 0
		return
	}
	if event.SpeedKmh < 2 && event.Ignition {
		if state.lowSpeedSince == 0 {
			state.lowSpeedSince = event.TsMs
		}
		if event.TsMs-state.lowSpeedSince >= 120_000 && state.motion == "MOVING" {
			state.motion = "STOPPED"
		}
	}
	if !event.Ignition || event.Evt == sentinelv1.EventType_EVENT_TYPE_IGN_OFF {
		state.motion, state.movingSince, state.lowSpeedSince = "PARKED", 0, 0
	}
}

func absFloat(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}

func maxInt64(first, second int64) int64 {
	if first > second {
		return first
	}
	return second
}

type Store struct {
	mu       sync.RWMutex
	vehicles map[string]Vehicle
	alerts   map[string]Alert
	ordered  []string
	subs     map[uint64]chan Alert
	nextSub  uint64
	tops     map[string]*sketch.TopK
}

func NewStore() *Store {
	return &Store{vehicles: make(map[string]Vehicle), alerts: make(map[string]Alert), subs: make(map[uint64]chan Alert), tops: make(map[string]*sketch.TopK)}
}

func (store *Store) PutVehicle(vehicle Vehicle) {
	store.mu.Lock()
	store.vehicles[vehicle.VIN] = vehicle
	store.mu.Unlock()
}

func (store *Store) Vehicles(tenant string, limit int) []Vehicle {
	store.mu.RLock()
	defer store.mu.RUnlock()
	if limit < 1 || limit > 2000 {
		limit = 2000
	}
	result := make([]Vehicle, 0, min(len(store.vehicles), limit))
	for _, vehicle := range store.vehicles {
		if vehicle.TenantID == tenant {
			result = append(result, vehicle)
			if len(result) == limit {
				break
			}
		}
	}
	return result
}

func (store *Store) UpsertAlert(alert Alert) {
	store.mu.Lock()
	if _, exists := store.alerts[alert.ID]; !exists {
		store.ordered = append(store.ordered, alert.ID)
		top := store.tops[alert.TenantID]
		if top == nil {
			top = sketch.NewTopK(1<<14, 4, 20)
			store.tops[alert.TenantID] = top
		}
		top.Update(alert.VIN, 1)
	}
	store.alerts[alert.ID] = alert
	subscribers := make([]chan Alert, 0, len(store.subs))
	for _, subscriber := range store.subs {
		subscribers = append(subscribers, subscriber)
	}
	store.mu.Unlock()
	for _, subscriber := range subscribers {
		select {
		case subscriber <- alert:
		default:
		}
	}
}

func (store *Store) TopK(tenant string) []sketch.Candidate {
	store.mu.RLock()
	defer store.mu.RUnlock()
	top := store.tops[tenant]
	if top == nil {
		return nil
	}
	return top.Candidates()
}

func (store *Store) Alerts(tenant string) []Alert {
	store.mu.RLock()
	defer store.mu.RUnlock()
	result := make([]Alert, 0)
	for _, id := range store.ordered {
		alert := store.alerts[id]
		if alert.TenantID == tenant {
			result = append(result, alert)
		}
	}
	return result
}

func (store *Store) Alert(id string) (Alert, bool) {
	store.mu.RLock()
	defer store.mu.RUnlock()
	alert, ok := store.alerts[id]
	return alert, ok
}

func (store *Store) Subscribe() (uint64, <-chan Alert) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.nextSub++
	channel := make(chan Alert, 64)
	store.subs[store.nextSub] = channel
	return store.nextSub, channel
}

func (store *Store) Unsubscribe(id uint64) {
	store.mu.Lock()
	delete(store.subs, id)
	store.mu.Unlock()
}

func (engine *Engine) TopK() []sketch.Candidate { return engine.top.Candidates() }

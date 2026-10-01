// Package sim generates deterministic synthetic fleet telemetry.
package sim

import (
	"errors"
	"math"
	"math/rand"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/vin"
)

var ErrInvalidConfig = errors.New("invalid simulator configuration")

type Persona uint8

const (
	Commuter Persona = iota
	Homebody
	Gig
	FieldTraveller
	DeliveryVan
	Rental
)

func (persona Persona) String() string {
	return [...]string{"commuter", "homebody", "gig", "field", "delivery", "rental"}[persona]
}

type Config struct {
	Vehicles int
	Seed     int64
	Shards   int
	Start    time.Time
}

type Vehicle struct {
	VIN           string
	TenantID      uint8
	Dialect       uint8
	Persona       Persona
	City          uint8
	HomeLat       float64
	HomeLon       float64
	WorkLat       float64
	WorkLon       float64
	Style         float64
	OdometerM     int64
	FuelPct       float32
	SoCPct        float32
	Ignition      bool
	state         uint64
	lastLat       float64
	lastLon       float64
	scenario      uint8
	scenarioStart int64
	scenarioEnd   int64
	scenarioDecoy bool
	scenarioFired bool
}

type Event struct {
	Index     int
	VIN       string
	TenantID  string
	Dialect   uint8
	Persona   Persona
	Timestamp time.Time
	Sample    codec.Sample
	SpeedKmh  float32
	Heading   float32
	SoCPct    float32
	FuelPct   float32
	Ignition  bool
	EventType string
	DTC       string
	Late      bool
	Drop      bool
	Frame     *sentinelv1.Frame
	Seq       uint64
}

type Fleet struct {
	Vehicles []Vehicle
	Shards   int
	Seed     int64
	Start    time.Time
}

var cities = [...]struct {
	lat, lon, radius float64
}{
	{13.08, 80.27, 25}, {12.97, 77.59, 25}, {19.08, 72.88, 25},
	{21.17, 72.83, 15}, {28.61, 77.21, 30},
}

var tenantNames = [...]string{"northstar", "metro", "cityride"}

// NewFleet creates a deterministic compact fleet in O(n) time and space.
func NewFleet(config Config) (*Fleet, error) {
	if config.Vehicles < 1 || config.Shards < 1 {
		return nil, ErrInvalidConfig
	}
	if config.Start.IsZero() {
		config.Start = time.Date(2026, time.January, 5, 6, 30, 0, 0, time.UTC)
	}
	vehicles := make([]Vehicle, config.Vehicles)
	random := rand.New(rand.NewSource(config.Seed))
	counts := tenantCounts(config.Vehicles)
	index := 0
	for tenant, count := range counts {
		for within := 0; within < count; within++ {
			vehicle := &vehicles[index]
			vehicle.TenantID = uint8(tenant)
			vehicle.Dialect = dialectFor(tenant, within, count)
			vehicle.Persona = personaFor(tenant, random)
			vehicle.City = uint8((index + int(config.Seed)) % len(cities))
			vehicle.VIN = vin.Generate(uint64(config.Seed)*0x9e3779b97f4a7c15 + uint64(index+1))
			vehicle.HomeLat, vehicle.HomeLon = place(random, vehicle.City)
			vehicle.WorkLat, vehicle.WorkLon = place(random, vehicle.City)
			vehicle.Style = 0.8 + random.Float64()*0.4
			vehicle.FuelPct = float32(40 + random.Float64()*60)
			vehicle.SoCPct = float32(25 + random.Float64()*75)
			vehicle.OdometerM = int64(5_000_000 + random.Intn(200_000_000))
			vehicle.state = mix(uint64(config.Seed) ^ uint64(index+1))
			vehicle.lastLat, vehicle.lastLon = vehicle.HomeLat, vehicle.HomeLon
			index++
		}
	}
	return &Fleet{Vehicles: vehicles, Shards: config.Shards, Seed: config.Seed, Start: config.Start}, nil
}

func tenantCounts(vehicles int) [3]int {
	northstar := vehicles * 60 / 100
	metro := vehicles * 30 / 100
	return [3]int{northstar, metro, vehicles - northstar - metro}
}

func dialectFor(tenant, index, count int) uint8 {
	switch tenant {
	case 0:
		if index < count*50/100 {
			return 1
		}
		if index < count*80/100 {
			return 2
		}
		return 3
	case 1:
		if index < count*40/100 {
			return 1
		}
		return 2
	default:
		return 3
	}
}

func personaFor(tenant int, random *rand.Rand) Persona {
	switch tenant {
	case 1:
		return DeliveryVan
	case 2:
		return Rental
	default:
		value := random.Intn(70)
		switch {
		case value < 40:
			return Commuter
		case value < 55:
			return Homebody
		case value < 65:
			return Gig
		default:
			return FieldTraveller
		}
	}
}

func place(random *rand.Rand, city uint8) (float64, float64) {
	centre := cities[city]
	latOffset := random.NormFloat64() * centre.radius / 2 / 111.32
	lonOffset := random.NormFloat64() * centre.radius / 2 / (111.32 * math.Cos(centre.lat*math.Pi/180))
	return centre.lat + latOffset, centre.lon + lonOffset
}

// StepShard advances one shard at the supplied simulated second. Callers reuse
// dst to keep allocations out of the per-event path. Each shard owns disjoint
// vehicle indices, so calls may execute concurrently without locks.
func (fleet *Fleet) StepShard(shard int, timestamp time.Time, dst []Event) []Event {
	if shard < 0 || shard >= fleet.Shards {
		return dst
	}
	for index := shard; index < len(fleet.Vehicles); index += fleet.Shards {
		vehicle := &fleet.Vehicles[index]
		event := advance(vehicle, timestamp, uint64(timestamp.Sub(fleet.Start)/time.Second)+1, index)
		dst = append(dst, event)
	}
	return dst
}

func advance(vehicle *Vehicle, timestamp time.Time, sequence uint64, index int) Event {
	local := timestamp.In(time.FixedZone("IST", 5*60*60+30*60))
	weekday := local.Weekday() != time.Saturday && local.Weekday() != time.Sunday
	hour := float64(local.Hour()) + float64(local.Minute())/60
	start, end := 8.0, 9.0
	if vehicle.Persona == DeliveryVan {
		start, end = 6, 14
		if vehicle.Style >= 1.0 {
			start, end = 14, 22
		}
	}
	moving := weekday && hour >= start && hour < end && vehicle.Persona != Homebody && vehicle.Persona != Rental
	if vehicle.Persona == Commuter || vehicle.Persona == FieldTraveller {
		moving = weekday && ((hour >= 8 && hour < 9) || (hour >= 17.5 && hour < 18.5))
	}
	if vehicle.Persona == Gig {
		gigStart := 9 + vehicle.Style
		moving = hour >= gigStart && hour < gigStart+9 && vehicle.Style < 1.0
	}
	if vehicle.Persona == Rental {
		moving = hour >= 9 && hour < 20 && vehicle.Style < 0.9
	}
	lat, lon := vehicle.HomeLat, vehicle.HomeLon
	if (vehicle.Persona == Commuter || vehicle.Persona == FieldTraveller) && hour >= 9 && hour < 17.5 {
		lat, lon = vehicle.WorkLat, vehicle.WorkLon
	}
	speed := float64(0)
	ignition := false
	if moving {
		ignition = true
		if vehicle.Persona == Commuter || vehicle.Persona == FieldTraveller {
			tripStart, tripEnd := 8.0, 9.0
			originLat, originLon, destinationLat, destinationLon := vehicle.HomeLat, vehicle.HomeLon, vehicle.WorkLat, vehicle.WorkLon
			if hour >= 17.5 {
				tripStart, tripEnd = 17.5, 18.5
				originLat, originLon, destinationLat, destinationLon = vehicle.WorkLat, vehicle.WorkLon, vehicle.HomeLat, vehicle.HomeLon
			}
			fraction := math.Max(0, math.Min(1, (hour-tripStart)/(tripEnd-tripStart)))
			lat = originLat + (destinationLat-originLat)*fraction
			lon = originLon + (destinationLon-originLon)*fraction
			speed = (25 + 55*vehicle.Style) * math.Max(0.2, math.Sin(fraction*math.Pi))
		} else {
			tripStart, tripEnd := start, end
			fraction := (hour - tripStart) / math.Max(tripEnd-tripStart, 0.01)
			if fraction < 0.5 {
				fraction *= 2
				lat = vehicle.HomeLat + (vehicle.WorkLat-vehicle.HomeLat)*fraction
				lon = vehicle.HomeLon + (vehicle.WorkLon-vehicle.HomeLon)*fraction
			} else {
				fraction = (fraction - 0.5) * 2
				lat = vehicle.WorkLat + (vehicle.HomeLat-vehicle.WorkLat)*fraction
				lon = vehicle.WorkLon + (vehicle.HomeLon-vehicle.WorkLon)*fraction
			}
			speed = (25 + 55*vehicle.Style) * math.Max(0.2, math.Sin(fraction*math.Pi))
		}
	}
	noise := 4.0
	if timestamp.Hour()%3 == 0 {
		noise = 12
		if next(vehicle)%100 < 2 {
			noise *= 5
		}
	}
	lat += nextNormal(vehicle) * noise / 111_320
	lon += nextNormal(vehicle) * noise / (111_320 * math.Cos(lat*math.Pi/180))
	previousLat, previousLon := vehicle.lastLat, vehicle.lastLon
	distance := math.Hypot((lat-previousLat)*111_320, (lon-previousLon)*111_320*math.Cos(lat*math.Pi/180))
	if moving {
		vehicle.OdometerM += int64(distance * 1.002)
		vehicle.FuelPct = max32(0, vehicle.FuelPct-0.00002)
		vehicle.SoCPct = max32(0, vehicle.SoCPct-0.00003)
	}
	vehicle.lastLat, vehicle.lastLon = lat, lon
	eventType := "NONE"
	dtc := ""
	if ignition != vehicle.Ignition {
		if ignition {
			eventType = "IGN_ON"
		} else {
			eventType = "IGN_OFF"
		}
	} else if moving && next(vehicle)%10_000_000 == 0 {
		eventType = "HARSH_BRAKE"
	} else if next(vehicle)%120_960 == 0 {
		eventType, dtc = "DTC_SET", "P0300"
	}
	vehicle.Ignition = ignition
	heading := math.Mod(math.Atan2((lon-previousLon)*math.Cos(lat*math.Pi/180), lat-previousLat)*180/math.Pi+360, 360)
	event := Event{
		Index: index, VIN: vehicle.VIN, TenantID: tenantNames[vehicle.TenantID], Dialect: vehicle.Dialect, Persona: vehicle.Persona,
		Timestamp: timestamp, Sample: codec.Sample{TimestampMS: timestamp.UnixMilli(), LatE6: codec.Microdegrees(lat), LonE6: codec.Microdegrees(lon), OdoM: vehicle.OdometerM},
		SpeedKmh: float32(speed), Heading: float32(heading), SoCPct: vehicle.SoCPct, FuelPct: vehicle.FuelPct,
		Ignition: ignition, EventType: eventType, DTC: dtc, Seq: sequence,
	}
	injectScenario(vehicle, &event)
	return event
}

// ApplyDemoLabels binds evaluator-only timeline labels to synthetic vehicles.
// The event generator consumes the vehicle schedule, never the label records.
func ApplyDemoLabels(fleet *Fleet, labels []Label) {
	indices := make(map[string]int, len(fleet.Vehicles))
	for index := range fleet.Vehicles {
		indices[fleet.Vehicles[index].VIN] = index
	}
	for _, label := range labels {
		index, found := indices[label.VIN]
		if !found {
			continue
		}
		vehicle := &fleet.Vehicles[index]
		vehicle.scenario = scenarioID(label.Kind)
		vehicle.scenarioStart, vehicle.scenarioEnd = label.StartTS, label.EndTS
		vehicle.scenarioDecoy = label.IsDecoy
	}
}

func scenarioID(kind string) uint8 {
	switch kind {
	case "A1_GONE_TO_GROUND", "A1_FIELD_HOTEL":
		return 1
	case "A2_REGION_BREACH", "A2_BOUNDARY_JITTER":
		return 2
	case "A3_ODOMETER_TAMPER", "A3_SLOW_TRAFFIC":
		return 3
	case "A4_WENT_DARK", "A4_TUNNEL_LATE_UPLOAD":
		return 4
	default:
		return 0
	}
}

func injectScenario(vehicle *Vehicle, event *Event) {
	if vehicle.scenario == 0 || event.Sample.TimestampMS < vehicle.scenarioStart || event.Sample.TimestampMS >= vehicle.scenarioEnd {
		return
	}
	switch vehicle.scenario {
	case 1:
		if vehicle.scenarioDecoy && event.Sample.TimestampMS >= vehicle.scenarioStart+60_000 {
			return
		}
		event.Sample.LatE6 += 1_000_000
		event.Sample.LonE6 += 1_000_000
		event.SpeedKmh, event.Ignition = 0, false
	case 2:
		if vehicle.scenarioDecoy {
			if event.Seq%2 == 0 {
				event.Sample.LatE6 += 100
			} else {
				event.Sample.LatE6 -= 100
			}
		} else {
			event.Sample.LatE6 += 2_000_000
		}
	case 3:
		if vehicle.scenarioDecoy {
			event.SpeedKmh = 3
		} else if !vehicle.scenarioFired {
			event.Sample.OdoM -= 6_000
			vehicle.OdometerM = event.Sample.OdoM
			vehicle.scenarioFired = true
		}
	case 4:
		if vehicle.scenarioDecoy {
			event.Late = true
		} else {
			event.Drop = true
			event.Ignition, event.SpeedKmh = true, 30
		}
	}
}

func next(vehicle *Vehicle) uint64 {
	vehicle.state ^= vehicle.state >> 12
	vehicle.state ^= vehicle.state << 25
	vehicle.state ^= vehicle.state >> 27
	return vehicle.state * 0x2545f4914f6cdd1d
}

func nextNormal(vehicle *Vehicle) float64 {
	a := float64(next(vehicle)>>11) / (1 << 53)
	b := float64(next(vehicle)>>11) / (1 << 53)
	if a < 1e-12 {
		a = 1e-12
	}
	return math.Sqrt(-2*math.Log(a)) * math.Cos(2*math.Pi*b)
}

func mix(value uint64) uint64 {
	if value == 0 {
		return 0x9e3779b97f4a7c15
	}
	return value
}

func max32(first, second float32) float32 {
	if first > second {
		return first
	}
	return second
}

package brain

import (
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
)

func TestGoneToGroundAndHotelDecoy(t *testing.T) {
	cases := []struct {
		name      string
		stayMS    int64
		wantAlert bool
	}{
		{name: "two-night compressed anomaly", stayMS: 90_001, wantAlert: true},
		{name: "one-night hotel decoy", stayMS: 60_000, wantAlert: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := NewStore()
			engine := NewEngine(store)
			engine.Handle(canonical(1_000_000, 13_080_000, 80_270_000, 0, 100_000, false))
			engine.Handle(canonical(1_001_000, 14_080_000, 81_270_000, 0, 100_000, false))
			alerts := engine.Handle(canonical(1_001_000+test.stayMS, 14_080_000, 81_270_000, 0, 100_000, false))
			if got := hasRule(alerts, RuleGoneToGround); got != test.wantAlert {
				t.Fatalf("A1 alert=%v, want %v; alerts=%+v", got, test.wantAlert, alerts)
			}
		})
	}
}

func TestRegionBreachAndBoundaryJitterDecoy(t *testing.T) {
	cases := []struct {
		name      string
		latitude  int32
		longitude int32
		wantAlert bool
	}{
		{name: "sustained breach", latitude: 15_080_000, longitude: 82_270_000, wantAlert: true},
		{name: "border jitter", latitude: 13_080_100, longitude: 80_270_100, wantAlert: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			engine := NewEngine(NewStore())
			engine.Handle(canonical(1_000_000, 13_080_000, 80_270_000, 0, 100_000, false))
			var alerts []Alert
			for index, ts := range []int64{1_001_000, 31_001_000, 61_001_000} {
				alerts = append(alerts, engine.Handle(canonical(ts, test.latitude, test.longitude, 0, 100_000, false))...)
				_ = index
			}
			if got := hasRule(alerts, RuleRegionBreach); got != test.wantAlert {
				t.Fatalf("A2 alert=%v, want %v; alerts=%+v", got, test.wantAlert, alerts)
			}
		})
	}
}

func TestOdometerTamperAndSlowCrawlDecoy(t *testing.T) {
	cases := []struct {
		name      string
		second    *sentinelv1.CanonicalEvent
		wantAlert bool
	}{
		{name: "decreasing odometer", second: canonical(1_001_000, 13_080_010, 80_270_010, 20, 94_000, true), wantAlert: true},
		{name: "speed-gated crawl", second: canonical(1_001_000, 13_090_000, 80_270_000, 3, 120_000, true), wantAlert: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			engine := NewEngine(NewStore())
			engine.Handle(canonical(1_000_000, 13_080_000, 80_270_000, 0, 100_000, false))
			alerts := engine.Handle(test.second)
			if got := hasRule(alerts, RuleOdometer); got != test.wantAlert {
				t.Fatalf("A3 alert=%v, want %v; alerts=%+v", got, test.wantAlert, alerts)
			}
		})
	}
}

func TestWentDarkRetractionOnLateBufferedEvent(t *testing.T) {
	store := NewStore()
	engine := NewEngine(store)
	engine.Handle(canonical(1_000_000, 13_080_000, 80_270_000, 0, 100_000, false))
	engine.Handle(canonical(1_001_000, 13_200_000, 80_270_000, 30, 113_300, true))
	alerts := engine.Advance(1_601_000)
	if len(alerts) != 1 || alerts[0].Rule != RuleWentDark || alerts[0].Status != StatusOpen {
		t.Fatalf("A4 open alert = %+v", alerts)
	}
	late := canonical(1_001_000, 13_200_000, 80_270_000, 30, 113_300, true)
	late.Late = true
	updates := engine.Handle(late)
	if len(updates) != 1 || updates[0].Status != StatusRetracted {
		t.Fatalf("A4 retraction = %+v", updates)
	}
	stored, ok := store.Alert(alerts[0].ID)
	if !ok || stored.Status != StatusRetracted {
		t.Fatalf("stored alert = %+v, found=%v", stored, ok)
	}
	vehicles := store.Vehicles("northstar", 10)
	if len(vehicles) != 1 || vehicles[0].Alerted {
		t.Fatalf("retracted vehicle state = %+v", vehicles)
	}
}

func canonical(timestamp int64, latE6, lonE6 int32, speed float32, odo int64, ignition bool) *sentinelv1.CanonicalEvent {
	return &sentinelv1.CanonicalEvent{Vin: "1M8GDM9AXKP042788", TenantId: "northstar", TsMs: timestamp, LatE6: latE6, LonE6: lonE6, SpeedKmh: speed, OdoM: odo, Ignition: ignition}
}

func hasRule(alerts []Alert, rule string) bool {
	for _, alert := range alerts {
		if alert.Rule == rule && alert.Status == StatusOpen {
			return true
		}
	}
	return false
}

package brain

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTenantIsolationAndCrossTenantAlertNotFound(t *testing.T) {
	store := NewStore()
	store.PutVehicle(Vehicle{VIN: "metro-vin", TenantID: "metro"})
	store.PutVehicle(Vehicle{VIN: "north-vin", TenantID: "northstar"})
	store.UpsertAlert(Alert{ID: "north-alert", VIN: "north-vin", TenantID: "northstar", Rule: "A1", Status: StatusOpen})
	store.UpsertAlert(Alert{ID: "metro-alert", VIN: "metro-vin", TenantID: "metro", Rule: "A2", Status: StatusOpen})
	api, err := NewAPI(store, []byte("test secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := api.sign(Claims{Tenant: "metro", Role: "analyst", Expiry: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/alerts", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	api.Handler(nil).ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "north-alert") || !strings.Contains(response.Body.String(), "metro-alert") {
		t.Fatalf("Metro alert list status=%d body=%s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/alerts/north-alert", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	api.Handler(nil).ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant alert status=%d, want 404", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/vehicles", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	api.Handler(nil).ServeHTTP(response, request)
	if strings.Contains(response.Body.String(), "north-vin") || !strings.Contains(response.Body.String(), "metro-vin") {
		t.Fatalf("Metro vehicle list leaked tenant data: %s", response.Body.String())
	}
}

func TestPerTokenRateLimitAndAdminAudit(t *testing.T) {
	api, err := NewAPI(NewStore(), []byte("test secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	api.limit = 1
	token, _ := api.sign(Claims{Tenant: "northstar", Role: "admin", Expiry: time.Now().Add(time.Hour).Unix()})
	serve := func(path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		api.Handler(nil).ServeHTTP(response, request)
		return response
	}
	if got := serve("/api/vehicles").Code; got != http.StatusOK {
		t.Fatalf("first request status=%d", got)
	}
	if got := serve("/api/alerts").Code; got != http.StatusTooManyRequests {
		t.Fatalf("second request status=%d, want 429", got)
	}
	api.limit = 100
	if got := serve("/api/audit"); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "vehicles") {
		t.Fatalf("admin audit response status=%d body=%s", got.Code, got.Body.String())
	}
}

func TestStatsAndAuditStayTenantScoped(t *testing.T) {
	store := NewStore()
	store.UpsertAlert(Alert{ID: "metro-a1", VIN: "metro-vin", TenantID: "metro", Rule: "A1", Status: StatusOpen})
	store.UpsertAlert(Alert{ID: "north-a2", VIN: "north-vin", TenantID: "northstar", Rule: "A2", Status: StatusOpen})
	api, err := NewAPI(store, []byte("test secret"), func() map[string]any {
		return map[string]any{"alerts_by_rule": map[string]int{"GLOBAL": 99}}
	})
	if err != nil {
		t.Fatal(err)
	}
	serve := func(path string, role string) *httptest.ResponseRecorder {
		token, _ := api.sign(Claims{Tenant: "metro", Role: role, Expiry: time.Now().Add(time.Hour).Unix()})
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		api.Handler(nil).ServeHTTP(response, request)
		return response
	}
	stats := serve("/api/stats", "analyst")
	if stats.Code != http.StatusOK || strings.Contains(stats.Body.String(), "GLOBAL") || strings.Contains(stats.Body.String(), "north-a2") || !strings.Contains(stats.Body.String(), `"A1":1`) {
		t.Fatalf("tenant stats status=%d body=%s", stats.Code, stats.Body.String())
	}
	api.record(Claims{Tenant: "northstar"}, "read", "vehicle:north-vin")
	audit := serve("/api/audit", "admin")
	if audit.Code != http.StatusOK || strings.Contains(audit.Body.String(), "north-vin") || !strings.Contains(audit.Body.String(), "metro") {
		t.Fatalf("tenant audit status=%d body=%s", audit.Code, audit.Body.String())
	}
}

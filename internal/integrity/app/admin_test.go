package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
)

func TestAdminHandlerRequiresTokenAndReplaysAfterRegistration(t *testing.T) {
	registry := adapters.NewRegistry()
	replayed := uint32(0)
	handler := AdminHandler(registry, "secret", func(dialect uint32) error { replayed = dialect; return nil })
	body := `{"dialect":2,"schema_version":2,"field_mapping":{"timestamp":"ts","latitude":"lat","longitude":"lon","speed":"speed","odometer":"odo","ignition":"ign","dtc":"dtc"},"timestamp_scale_ms":1000,"speed_scale_kmh":1.609344,"odometer_scale_m":160.9344,"coordinate_mode":"microdegrees"}`
	unauthorized := httptest.NewRequest(http.MethodPost, "/admin/adapters", strings.NewReader(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, unauthorized)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/admin/adapters", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || replayed != 2 {
		t.Fatalf("registration status=%d replayed=%d body=%s", response.Code, replayed, response.Body.String())
	}
	if _, ok := registry.Lookup(2, 2); !ok {
		t.Fatal("admin endpoint did not publish adapter")
	}
}

package brain

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Claims struct {
	Tenant string `json:"tenant"`
	Role   string `json:"role"`
	Expiry int64  `json:"exp"`
}

type AuditEntry struct {
	At       time.Time `json:"at"`
	Tenant   string    `json:"tenant"`
	Action   string    `json:"action"`
	Resource string    `json:"resource"`
}

type apiOptions struct {
	stats func() map[string]any
}

type API struct {
	store   *Store
	secret  []byte
	stats   func() map[string]any
	mu      sync.Mutex
	buckets map[string]rateBucket
	audit   []AuditEntry
	limit   int
}

type rateBucket struct {
	started time.Time
	count   int
}

func NewAPI(store *Store, secret []byte, stats func() map[string]any) (*API, error) {
	if store == nil {
		return nil, errors.New("brain API requires a store")
	}
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("generate demo token key: %w", err)
		}
	}
	return &API{store: store, secret: append([]byte(nil), secret...), stats: stats, buckets: make(map[string]rateBucket), limit: 100}, nil
}

func (api *API) Handler(static http.Handler) http.Handler {
	mux := http.NewServeMux()
	if static != nil {
		mux.Handle("GET /", static)
	}
	mux.HandleFunc("POST /api/login", api.login)
	mux.HandleFunc("GET /api/vehicles", api.auth(api.vehicles))
	mux.HandleFunc("GET /api/alerts", api.auth(api.alerts))
	mux.HandleFunc("GET /api/alerts/stream", api.auth(api.stream))
	mux.HandleFunc("GET /api/alerts/{id}", api.auth(api.alert))
	mux.HandleFunc("GET /api/stats", api.auth(api.statsHandler))
	mux.HandleFunc("GET /api/audit", api.auth(api.auditHandler))
	mux.HandleFunc("GET /metrics", api.metrics)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux
}

func (api *API) login(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Tenant string `json:"tenant"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 1024)).Decode(&input); err != nil {
		http.Error(writer, "invalid login body", http.StatusBadRequest)
		return
	}
	if input.Tenant != "northstar" && input.Tenant != "metro" && input.Tenant != "cityride" {
		http.Error(writer, "unknown demo tenant", http.StatusUnauthorized)
		return
	}
	role := "analyst"
	if input.Tenant == "northstar" {
		role = "admin"
	}
	token, err := api.sign(Claims{Tenant: input.Tenant, Role: role, Expiry: time.Now().Add(12 * time.Hour).Unix()})
	if err != nil {
		http.Error(writer, "could not issue token", http.StatusInternalServerError)
		return
	}
	writeJSON(writer, map[string]string{"token": token, "tenant": input.Tenant, "role": role})
}

func (api *API) auth(next func(http.ResponseWriter, *http.Request, Claims)) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		header := request.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		token := strings.TrimPrefix(header, "Bearer ")
		claims, err := api.verify(token)
		if err != nil {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !api.allow(token) {
			writer.Header().Set("Retry-After", "60")
			http.Error(writer, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next(writer, request, claims)
	}
}

func (api *API) vehicles(writer http.ResponseWriter, request *http.Request, claims Claims) {
	api.record(claims, "read", "vehicles")
	vehicles := api.store.Vehicles(claims.Tenant, 2000)
	if bbox := request.URL.Query().Get("bbox"); bbox != "" {
		parts := strings.Split(bbox, ",")
		if len(parts) != 4 {
			http.Error(writer, "bbox must be south,west,north,east", http.StatusBadRequest)
			return
		}
		values := make([]float64, 4)
		for index, part := range parts {
			value, err := strconv.ParseFloat(part, 64)
			if err != nil {
				http.Error(writer, "invalid bbox", http.StatusBadRequest)
				return
			}
			values[index] = value
		}
		filtered := vehicles[:0]
		for _, vehicle := range vehicles {
			if vehicle.Latitude >= values[0] && vehicle.Latitude <= values[2] && vehicle.Longitude >= values[1] && vehicle.Longitude <= values[3] {
				filtered = append(filtered, vehicle)
			}
		}
		vehicles = filtered
	}
	writeJSON(writer, vehicles)
}

func (api *API) alerts(writer http.ResponseWriter, _ *http.Request, claims Claims) {
	api.record(claims, "read", "alerts")
	writeJSON(writer, api.store.Alerts(claims.Tenant))
}

func (api *API) alert(writer http.ResponseWriter, request *http.Request, claims Claims) {
	id := request.PathValue("id")
	api.record(claims, "read", "alert:"+id)
	alert, ok := api.store.Alert(id)
	if !ok || alert.TenantID != claims.Tenant {
		http.NotFound(writer, request)
		return
	}
	writeJSON(writer, alert)
}

func (api *API) stream(writer http.ResponseWriter, request *http.Request, claims Claims) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	api.record(claims, "read", "alerts:stream")
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	id, updates := api.store.Subscribe()
	defer api.store.Unsubscribe(id)
	for {
		select {
		case <-request.Context().Done():
			return
		case alert := <-updates:
			if alert.TenantID != claims.Tenant {
				continue
			}
			encoded, err := json.Marshal(alert)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(writer, "data: %s\n\n", encoded)
			flusher.Flush()
		}
	}
}

func (api *API) statsHandler(writer http.ResponseWriter, _ *http.Request, claims Claims) {
	api.record(claims, "read", "stats")
	alerts := api.store.Alerts(claims.Tenant)
	rules := make(map[string]int)
	for _, alert := range alerts {
		rules[alert.Rule]++
	}
	stats := map[string]any{"vehicles": len(api.store.Vehicles(claims.Tenant, 2000)), "alerts": len(alerts)}
	if api.stats != nil {
		for key, value := range api.stats() {
			stats[key] = value
		}
	}
	stats["alerts_by_rule"] = rules
	stats["top_k"] = api.store.TopK(claims.Tenant)
	writeJSON(writer, stats)
}

func (api *API) auditHandler(writer http.ResponseWriter, request *http.Request, claims Claims) {
	if claims.Role != "admin" {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	api.record(claims, "read", "audit")
	api.mu.Lock()
	entries := make([]AuditEntry, 0, len(api.audit))
	for _, entry := range api.audit {
		if entry.Tenant == claims.Tenant {
			entries = append(entries, entry)
		}
	}
	api.mu.Unlock()
	writeJSON(writer, entries)
}

func (api *API) metrics(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = fmt.Fprintln(writer, "# HELP sentinel_demo_up Demo process health.")
	_, _ = fmt.Fprintln(writer, "# TYPE sentinel_demo_up gauge")
	_, _ = fmt.Fprintln(writer, "sentinel_demo_up 1")
	if api.stats == nil {
		return
	}
	for key, value := range api.stats() {
		switch value.(type) {
		case float64, float32, int, int64, uint64:
			_, _ = fmt.Fprintf(writer, "sentinel_demo_%s %v\n", key, value)
		}
	}
}

func (api *API) record(claims Claims, action, resource string) {
	api.mu.Lock()
	api.audit = append(api.audit, AuditEntry{At: time.Now().UTC(), Tenant: claims.Tenant, Action: action, Resource: resource})
	api.mu.Unlock()
}

func (api *API) allow(token string) bool {
	api.mu.Lock()
	defer api.mu.Unlock()
	now := time.Now()
	bucket := api.buckets[token]
	if bucket.started.IsZero() || now.Sub(bucket.started) >= time.Minute {
		bucket = rateBucket{started: now}
	}
	if bucket.count >= api.limit {
		api.buckets[token] = bucket
		return false
	}
	bucket.count++
	api.buckets[token] = bucket
	return true
}

func (api *API) sign(claims Claims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, api.secret)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (api *API) verify(token string) (Claims, error) {
	var claims Claims
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return claims, errors.New("malformed token")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return claims, err
	}
	mac := hmac.New(sha256.New, api.secret)
	_, _ = mac.Write([]byte(parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return claims, errors.New("invalid token signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return claims, err
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Tenant == "" || claims.Expiry <= time.Now().Unix() {
		return Claims{}, errors.New("invalid or expired token")
	}
	return claims, nil
}

func writeJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(value)
}

package app

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/iraajayakumar/sentinel/internal/integrity/adapters"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type ReplayFunc func(uint32) error

func AdminHandler(registry *adapters.Registry, token string, replay ReplayFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("POST /admin/adapters", func(writer http.ResponseWriter, request *http.Request) {
		if token == "" {
			http.Error(writer, "adapter administration is disabled", http.StatusServiceUnavailable)
			return
		}
		if request.Header.Get("Authorization") != "Bearer "+token {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, 64<<10)
		decoder := json.NewDecoder(request.Body)
		decoder.DisallowUnknownFields()
		var spec adapters.Spec
		if err := decoder.Decode(&spec); err != nil {
			http.Error(writer, "invalid adapter specification", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			http.Error(writer, "adapter request must contain one JSON object", http.StatusBadRequest)
			return
		}
		if err := registry.Register(spec); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		if replay != nil {
			if err := replay(spec.Dialect); err != nil {
				http.Error(writer, "adapter registered but DLQ replay failed", http.StatusServiceUnavailable)
				return
			}
		}
		writer.WriteHeader(http.StatusNoContent)
	})
	return mux
}

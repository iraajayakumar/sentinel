package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/iraajayakumar/sentinel/internal/gateway/adapters/kafka"
	"github.com/iraajayakumar/sentinel/internal/gateway/app"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	brokers := strings.Split(env("KAFKA_BROKERS", "localhost:19092"), ",")
	caPath := env("TLS_CA_PATH", "infra/secrets/ca.crt")
	certPath := env("TLS_SERVER_CERT", "infra/secrets/gateway.crt")
	keyPath := env("TLS_SERVER_KEY", "infra/secrets/gateway.key")
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		return fmt.Errorf("read client CA: %w", err)
	}
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(caPEM) {
		return errors.New("client CA contains no certificates")
	}
	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return fmt.Errorf("load gateway certificate: %w", err)
	}
	publisher, err := kafka.NewPublisher(brokers)
	if err != nil {
		return err
	}
	defer publisher.Close()
	service := app.NewService(publisher, 4096, 3072)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		if err := service.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("gateway publisher worker failed", "error", err)
			stop()
		}
	}()
	metricsMux := http.NewServeMux()
	metricsMux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	metricsMux.HandleFunc("GET /readyz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	metricsMux.Handle("GET /metrics", service.Handler())
	metrics := &http.Server{Addr: env("GATEWAY_METRICS_ADDR", ":9101"), Handler: metricsMux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := metrics.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("gateway metrics listener failed", "error", err)
			stop()
		}
	}()
	listener, err := net.Listen("tcp", env("GATEWAY_ADDR", ":8443"))
	if err != nil {
		return fmt.Errorf("listen for gateway traffic: %w", err)
	}
	server := &http.Server{
		Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientCAs, Certificates: []tls.Certificate{certificate}, NextProtos: []string{"h2", "http/1.1"}},
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
		_ = metrics.Shutdown(shutdown)
	}()
	if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve gateway: %w", err)
	}
	return nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

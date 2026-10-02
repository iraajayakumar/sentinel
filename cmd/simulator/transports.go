package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/sim"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
)

const maxSinkFrameBytes = 1 << 20

type frameWriter struct {
	mu      sync.Mutex
	buffer  []byte
	publish func([]byte, *sentinelv1.Frame) error
	err     error
	close   func()
}

func (writer *frameWriter) Publish(frame *sentinelv1.Frame, encoded []byte) error {
	var prefix [binary.MaxVarintLen64]byte
	prefixSize := binary.PutUvarint(prefix[:], uint64(len(encoded)))
	packet := make([]byte, 0, prefixSize+len(encoded))
	packet = append(packet, prefix[:prefixSize]...)
	packet = append(packet, encoded...)
	if writer.publish == nil {
		return errors.New("network Frame publisher is not configured")
	}
	if err := writer.publish(packet, frame); err != nil {
		writer.mu.Lock()
		if writer.err == nil {
			writer.err = err
		}
		writer.mu.Unlock()
		return err
	}
	return nil
}

func (writer *frameWriter) Write(value []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.err != nil {
		return len(value), nil
	}
	writer.buffer = append(writer.buffer, value...)
	for len(writer.buffer) > 0 {
		length, prefixSize := binary.Uvarint(writer.buffer)
		if prefixSize == 0 {
			break
		}
		if prefixSize < 0 || length == 0 || length > maxSinkFrameBytes {
			writer.err = errors.New("invalid length-prefixed Frame from edge encoder")
			return len(value), nil
		}
		if uint64(len(writer.buffer)-prefixSize) < length {
			break
		}
		packetSize := prefixSize + int(length)
		packet := append([]byte(nil), writer.buffer[:packetSize]...)
		frame := new(sentinelv1.Frame)
		if err := proto.Unmarshal(packet[prefixSize:], frame); err != nil {
			writer.err = fmt.Errorf("decode simulator Frame: %w", err)
			return len(value), nil
		}
		if err := writer.publish(packet, frame); err != nil {
			writer.err = err
			return len(value), nil
		}
		writer.buffer = writer.buffer[packetSize:]
	}
	return len(value), nil
}

func (writer *frameWriter) Flush() error {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.err != nil {
		return writer.err
	}
	if len(writer.buffer) != 0 {
		return errors.New("incomplete length-prefixed Frame at sink flush")
	}
	return nil
}

func startMetricsServer() *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.Handle("GET /metrics", promhttp.Handler())
	address := os.Getenv("SIM_METRICS_ADDR")
	if address == "" {
		address = ":9105"
	}
	server := &http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("simulator metrics listener failed", "error", err)
		}
	}()
	return server
}

func (writer *frameWriter) Close() {
	if writer.close != nil {
		writer.close()
	}
}

func newHTTPFrameWriter(options options) (*frameWriter, error) {
	parsed, err := url.Parse(options.target)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, fmt.Errorf("HTTP sink target must be an https URL")
	}
	caPEM, err := os.ReadFile(options.clientCA)
	if err != nil {
		return nil, fmt.Errorf("read gateway CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("gateway CA contains no certificates")
	}
	clients := make(map[uint32]*http.Client, 3)
	transports := make([]*http.Transport, 0, 3)
	for dialect, name := range map[uint32]string{1: "oem-alpha", 2: "oem-beta", 3: "oem-gamma"} {
		certPath, keyPath := filepath.Join(filepath.Dir(options.clientCert), name+".crt"), filepath.Join(filepath.Dir(options.clientKey), name+".key")
		if strings.Contains(filepath.Base(options.clientCert), name) {
			certPath, keyPath = options.clientCert, options.clientKey
		}
		certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return nil, fmt.Errorf("load %s client certificate: %w", name, err)
		}
		transport := &http.Transport{
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{certificate}, NextProtos: []string{"h2", "http/1.1"}},
			ForceAttemptHTTP2: true, MaxIdleConns: 32, MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second,
		}
		transports = append(transports, transport)
		clients[dialect] = &http.Client{Transport: transport, Timeout: 8 * time.Second}
	}
	writer := &frameWriter{}
	writer.publish = func(packet []byte, frame *sentinelv1.Frame) error {
		client := clients[frame.Dialect]
		if client == nil {
			return fmt.Errorf("no HTTP client for OEM dialect %d", frame.Dialect)
		}
		return postWithRetry(client, options.target, packet)
	}
	writer.close = func() {
		for _, transport := range transports {
			transport.CloseIdleConnections()
		}
	}
	return writer, nil
}

func postWithRetry(client *http.Client, target string, packet []byte) error {
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		request, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(packet))
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/x-protobuf")
		response, err := client.Do(request)
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				return nil
			}
			lastErr = fmt.Errorf("gateway returned HTTP %d", response.StatusCode)
			if response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {
				return lastErr
			}
		} else {
			lastErr = err
		}
		delay := time.Duration(attempt+1) * 100 * time.Millisecond
		if response != nil && response.Header.Get("Retry-After") != "" {
			if seconds, parseErr := time.ParseDuration(response.Header.Get("Retry-After") + "s"); parseErr == nil {
				delay = seconds
			}
		}
		time.Sleep(delay)
	}
	return fmt.Errorf("gateway retries exhausted: %w", lastErr)
}

func newKafkaFrameWriter(brokerList string) (*frameWriter, error) {
	if brokerList == "" {
		brokerList = "localhost:19092"
	}
	brokers := strings.Split(brokerList, ",")
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()), kgo.ProducerLinger(5*time.Millisecond), kgo.RecordRetries(5))
	if err != nil {
		return nil, fmt.Errorf("create direct Kafka producer: %w", err)
	}
	writer := &frameWriter{close: client.Close}
	writer.publish = func(_ []byte, frame *sentinelv1.Frame) error {
		encoded, err := proto.Marshal(frame)
		if err != nil {
			return err
		}
		result := client.ProduceSync(context.Background(), &kgo.Record{Topic: "frames.raw", Key: []byte(frame.Vin), Value: encoded})
		if err := result.FirstErr(); err != nil {
			return fmt.Errorf("publish direct Kafka Frame: %w", err)
		}
		return nil
	}
	return writer, nil
}

func writeFleetManifest(path string, fleet *sim.Fleet) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create fleet manifest directory: %w", err)
	}
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create fleet manifest: %w", err)
	}
	defer file.Close()
	writer := bufio.NewWriterSize(file, 1<<20)
	encoder := json.NewEncoder(writer)
	tenantIDs := [...]string{"northstar", "metro", "cityride"}
	for _, vehicle := range fleet.Vehicles {
		entry := struct {
			VIN      string `json:"vin"`
			TenantID string `json:"tenant_id"`
		}{VIN: vehicle.VIN, TenantID: tenantIDs[vehicle.TenantID]}
		if err := encoder.Encode(entry); err != nil {
			return fmt.Errorf("write fleet manifest: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("flush fleet manifest: %w", err)
	}
	return nil
}

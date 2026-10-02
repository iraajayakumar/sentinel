package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/sim"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/vin"
	"google.golang.org/protobuf/proto"
)

func TestFrameWriterAssemblesAndPublishesLengthPrefixedFrame(t *testing.T) {
	frame := &sentinelv1.Frame{
		Vin: vin.Generate(42), Dialect: 1, SchemaVersion: 1, SeqStart: 1, SeqEnd: 1,
		SampleSeq: []uint64{1}, Packed: codec.PackSamples([]codec.Sample{{TimestampMS: 1000}}),
	}
	encoded, err := proto.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	var prefix [binary.MaxVarintLen64]byte
	prefixSize := binary.PutUvarint(prefix[:], uint64(len(encoded)))
	packet := append(append([]byte(nil), prefix[:prefixSize]...), encoded...)
	var published int
	writer := &frameWriter{publish: func(got []byte, decoded *sentinelv1.Frame) error {
		published++
		if !bytes.Equal(got, packet) || decoded.Vin != frame.Vin {
			t.Fatalf("published packet/frame mismatch")
		}
		return nil
	}}
	if _, err := writer.Write(prefix[:prefixSize]); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(encoded); err != nil {
		t.Fatal(err)
	}
	if err := writer.Flush(); err != nil || published != 1 {
		t.Fatalf("Flush error=%v published=%d", err, published)
	}
}

func TestHTTPSinkRetriesRateLimitResponse(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			writer.Header().Set("Retry-After", "0")
			writer.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writer.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	if err := postWithRetry(server.Client(), server.URL, []byte("frame")); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("request count = %d", calls.Load())
	}
}

func TestWriteFleetManifestContainsSyntheticTenantMappings(t *testing.T) {
	fleet, err := sim.NewFleet(sim.Config{Vehicles: 10, Seed: 123, Shards: 2})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "data", "fleet.jsonl")
	if err := writeFleetManifest(path, fleet); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	count := 0
	for scanner.Scan() {
		var row struct {
			VIN      string `json:"vin"`
			TenantID string `json:"tenant_id"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil || row.VIN == "" || row.TenantID == "" {
			t.Fatalf("bad manifest row %q: %v", scanner.Text(), err)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if count != len(fleet.Vehicles) {
		t.Fatalf("manifest rows=%d vehicles=%d", count, len(fleet.Vehicles))
	}
}

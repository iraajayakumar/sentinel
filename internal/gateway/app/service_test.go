package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/vin"
	"google.golang.org/protobuf/proto"
)

type discardPublisher struct{}

func (discardPublisher) Publish(_ context.Context, _ *sentinelv1.Frame) error { return nil }

func validFrame(dialect uint32) *sentinelv1.Frame {
	return &sentinelv1.Frame{
		Vin: vin.Generate(10), Dialect: dialect, SchemaVersion: 1, SeqStart: 1, SeqEnd: 1,
		Kind:      sentinelv1.FrameKind_FRAME_KIND_SAMPLES,
		SampleSeq: []uint64{1},
		Packed:    codec.PackSamples([]codec.Sample{{TimestampMS: 1000, LatE6: 13080000, LonE6: 80270000, OdoM: 5000}}),
	}
}

func encodeBatch(t *testing.T, frames ...*sentinelv1.Frame) []byte {
	t.Helper()
	var batch bytes.Buffer
	for _, frame := range frames {
		encoded, err := proto.Marshal(frame)
		if err != nil {
			t.Fatal(err)
		}
		var prefix [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(prefix[:], uint64(len(encoded)))
		batch.Write(prefix[:n])
		batch.Write(encoded)
	}
	return batch.Bytes()
}

func TestDecodeBatchAndValidateFrame(t *testing.T) {
	frames, err := DecodeBatch(bytes.NewReader(encodeBatch(t, validFrame(2))))
	if err != nil || len(frames) != 1 {
		t.Fatalf("DecodeBatch = %d frames, %v", len(frames), err)
	}
	if err := ValidateFrame(frames[0]); err != nil {
		t.Fatalf("ValidateFrame: %v", err)
	}
	if _, err := DecodeBatch(bytes.NewReader([]byte{0x80})); err == nil {
		t.Fatal("malformed length prefix accepted")
	}
	frames[0].SampleSeq = nil
	if err := ValidateFrame(frames[0]); err == nil {
		t.Fatal("frame with missing sample sequence metadata accepted")
	}
}

func TestFrameHandlerChecksCertificateDialectAndBackPressure(t *testing.T) {
	service := NewService(discardPublisher{}, 1, 1)
	handler := service.Handler()
	request := func(frame *sentinelv1.Frame) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/frames", bytes.NewReader(encodeBatch(t, frame)))
		req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Subject: pkix.Name{CommonName: "oem-alpha"}}}}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	if response := request(validFrame(2)); response.Code != http.StatusBadRequest {
		t.Fatalf("dialect mismatch status = %d", response.Code)
	}
	if response := request(validFrame(1)); response.Code != http.StatusAccepted {
		t.Fatalf("first frame status = %d", response.Code)
	}
	if response := request(validFrame(1)); response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") != "1" {
		t.Fatalf("saturated queue response = %d, Retry-After=%q", response.Code, response.Header().Get("Retry-After"))
	}
}

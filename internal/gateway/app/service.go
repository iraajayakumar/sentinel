package app

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/iraajayakumar/sentinel/internal/gateway/domain"
	"github.com/iraajayakumar/sentinel/pkg/codec"
	"github.com/iraajayakumar/sentinel/pkg/vin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/protobuf/proto"
)

const maxBatchBytes = 4 << 20
const maxFrameBytes = 1 << 20

var (
	framesTotal = promauto.NewCounterVec(prometheus.CounterOpts{Name: "gateway_frames_total", Help: "Frames accepted or rejected by the gateway."}, []string{"result"})
	queueDepth  = promauto.NewGauge(prometheus.GaugeOpts{Name: "gateway_queue_depth", Help: "Frames waiting for Kafka publication."})
	shedTotal   = promauto.NewCounterVec(prometheus.CounterOpts{Name: "gateway_shed_total", Help: "Frames shed by gateway queue lane."}, []string{"lane"})
)

type Publisher interface {
	Publish(context.Context, *sentinelv1.Frame) error
}

type Service struct {
	queue     *domain.Queue
	publisher Publisher
	wake      chan struct{}
	lastShed  atomic.Uint64
}

func NewService(publisher Publisher, capacity, normalLimit int) *Service {
	return &Service{queue: domain.NewQueue(capacity, normalLimit), publisher: publisher, wake: make(chan struct{}, 1)}
}

func (service *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/frames", service.handleFrames)
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(writer http.ResponseWriter, _ *http.Request) {
		if service.publisher == nil {
			http.Error(writer, "publisher unavailable", http.StatusServiceUnavailable)
			return
		}
		writer.WriteHeader(http.StatusOK)
	})
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}

func (service *Service) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-service.wake:
		}
		for {
			frame, ok := service.queue.Dequeue()
			queueDepth.Set(float64(service.queue.Depth()))
			if !ok {
				break
			}
			for attempt := 0; ; attempt++ {
				if err := service.publisher.Publish(ctx, frame); err == nil {
					framesTotal.WithLabelValues("published").Inc()
					break
				} else if ctx.Err() != nil {
					return ctx.Err()
				}
				delay := time.Duration(min(attempt, 6)+1) * 100 * time.Millisecond
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
	}
}

func (service *Service) handleFrames(writer http.ResponseWriter, request *http.Request) {
	dialect, ok := clientDialect(request)
	if !ok {
		framesTotal.WithLabelValues("rejected").Inc()
		http.Error(writer, "client certificate is not an allowed OEM", http.StatusUnauthorized)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maxBatchBytes)
	frames, err := DecodeBatch(request.Body)
	if err != nil {
		framesTotal.WithLabelValues("rejected").Inc()
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	for _, frame := range frames {
		if err := ValidateFrame(frame); err != nil || frame.Dialect != dialect {
			framesTotal.WithLabelValues("rejected").Inc()
			http.Error(writer, "invalid frame or OEM dialect mismatch", http.StatusBadRequest)
			return
		}
	}
	if err := service.queue.EnqueueBatch(frames); err != nil {
		framesTotal.WithLabelValues("rejected").Inc()
		queueDepth.Set(float64(service.queue.Depth()))
		writer.Header().Set("Retry-After", "1")
		http.Error(writer, "gateway queue is full", http.StatusTooManyRequests)
		return
	}
	service.recordShed()
	for range frames {
		framesTotal.WithLabelValues("accepted").Inc()
	}
	queueDepth.Set(float64(service.queue.Depth()))
	select {
	case service.wake <- struct{}{}:
	default:
	}
	writer.WriteHeader(http.StatusAccepted)
}

func (service *Service) recordShed() {
	shedNow := service.queue.ShedNormal()
	for {
		previous := service.lastShed.Load()
		if shedNow <= previous {
			return
		}
		if service.lastShed.CompareAndSwap(previous, shedNow) {
			shedTotal.WithLabelValues("normal").Add(float64(shedNow - previous))
			return
		}
	}
}

func DecodeBatch(reader io.Reader) ([]*sentinelv1.Frame, error) {
	limited := io.LimitReader(reader, maxBatchBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read frame batch: %w", err)
	}
	if len(data) == 0 || len(data) > maxBatchBytes {
		return nil, errors.New("empty or oversized frame batch")
	}
	frames := make([]*sentinelv1.Frame, 0, 16)
	for offset := 0; offset < len(data); {
		length, size := binary.Uvarint(data[offset:])
		if size <= 0 || length == 0 || length > maxFrameBytes {
			return nil, errors.New("invalid frame length prefix")
		}
		offset += size
		if length > uint64(len(data)-offset) {
			return nil, errors.New("truncated frame batch")
		}
		frame := new(sentinelv1.Frame)
		if err := proto.Unmarshal(data[offset:offset+int(length)], frame); err != nil {
			return nil, fmt.Errorf("decode frame: %w", err)
		}
		frames = append(frames, frame)
		offset += int(length)
	}
	return frames, nil
}

func ValidateFrame(frame *sentinelv1.Frame) error {
	if frame == nil || !vin.Validate(frame.Vin) || frame.Dialect < 1 || frame.Dialect > 3 || frame.SchemaVersion == 0 || frame.SeqStart == 0 || frame.SeqStart > frame.SeqEnd {
		return errors.New("invalid frame identity or sequence range")
	}
	if frame.Kind < sentinelv1.FrameKind_FRAME_KIND_SAMPLES || frame.Kind > sentinelv1.FrameKind_FRAME_KIND_CRITICAL {
		return errors.New("invalid frame kind")
	}
	samples, err := codec.UnpackSamples(frame.Packed)
	if err != nil {
		return fmt.Errorf("invalid packed samples: %w", err)
	}
	if len(samples) == 0 || len(frame.SampleSeq) != len(samples) || math.IsNaN(float64(frame.SpeedValue)) || math.IsInf(float64(frame.SpeedValue), 0) || frame.SpeedValue < 0 {
		return errors.New("invalid sample metadata")
	}
	for index, sequence := range frame.SampleSeq {
		if sequence < frame.SeqStart || sequence > frame.SeqEnd || index > 0 && sequence <= frame.SampleSeq[index-1] {
			return errors.New("invalid retained sample sequences")
		}
	}
	return nil
}

func clientDialect(request *http.Request) (uint32, bool) {
	if request.TLS == nil || len(request.TLS.PeerCertificates) == 0 {
		return 0, false
	}
	switch request.TLS.PeerCertificates[0].Subject.CommonName {
	case "oem-alpha":
		return 1, true
	case "oem-beta":
		return 2, true
	case "oem-gamma":
		return 3, true
	default:
		return 0, false
	}
}

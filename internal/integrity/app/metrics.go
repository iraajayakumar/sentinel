package app

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	integrityEvents     = promauto.NewCounterVec(prometheus.CounterOpts{Name: "integrity_events_total", Help: "Integrity events by outcome."}, []string{"result"})
	integrityDLQ        = promauto.NewCounterVec(prometheus.CounterOpts{Name: "integrity_dlq_total", Help: "Dead-lettered integrity records by reason."}, []string{"reason"})
	reorderHold         = promauto.NewHistogram(prometheus.HistogramOpts{Name: "integrity_reorder_hold_seconds", Help: "Event-time held duration before releasing reordered events."})
	integrityQueueDepth = promauto.NewGauge(prometheus.GaugeOpts{Name: "integrity_queue_depth", Help: "Records pending in bounded partition queues."})
)

func RecordOutcome(result string, dlqReason string) {
	integrityEvents.WithLabelValues(result).Inc()
	if dlqReason != "" {
		integrityDLQ.WithLabelValues(dlqReason).Inc()
	}
}

func ObserveReorderHold(seconds float64) { reorderHold.Observe(seconds) }

func SetQueueDepth(depth int) { integrityQueueDepth.Set(float64(depth)) }

package sim

import (
	"errors"
	"math/rand"
	"time"
)

var ErrInvalidChaosConfig = errors.New("invalid network chaos configuration")

type ChaosConfig struct {
	Seed                 int64
	DuplicateProbability float64
	ReorderProbability   float64
	DelayProbability     float64
	DropoutProbability   float64
	ReorderWindow        time.Duration
	MinBurstTicks        int
	MaxBurstTicks        int
	ShiftBurstMultiplier int
}

type NetworkChaos struct {
	config       ChaosConfig
	random       *rand.Rand
	reorder      []Event
	buffered     []Event
	dropoutTicks int
}

// NewNetworkChaos creates a seeded, bounded network impairment simulator.
func NewNetworkChaos(config ChaosConfig) (*NetworkChaos, error) {
	if config.DuplicateProbability < 0 || config.DuplicateProbability > 1 || config.ReorderProbability < 0 || config.ReorderProbability > 1 || config.DelayProbability < 0 || config.DelayProbability > 1 || config.DropoutProbability < 0 || config.DropoutProbability > 1 || config.ReorderWindow < 0 || config.MinBurstTicks < 0 || config.MaxBurstTicks < config.MinBurstTicks || config.ShiftBurstMultiplier < 1 {
		return nil, ErrInvalidChaosConfig
	}
	window := int(config.ReorderWindow/time.Second) + 1
	return &NetworkChaos{config: config, random: rand.New(rand.NewSource(config.Seed)), reorder: make([]Event, 0, window), buffered: make([]Event, 0, config.MaxBurstTicks)}, nil
}

// Deliver applies bounded duplication, reordering, delayed uploads and dropout
// buffering to one event. Runtime and retained memory are O(w+b), with w the
// configured reorder window and b the maximum dropout burst length.
func (chaos *NetworkChaos) Deliver(event Event, dst []Event) []Event {
	dst = chaos.releaseExpired(event.Timestamp, dst)
	if chaos.dropoutTicks > 0 || (chaos.config.MaxBurstTicks > 0 && chaos.random.Float64() < chaos.config.DropoutProbability) {
		if chaos.dropoutTicks == 0 {
			chaos.dropoutTicks = chaos.config.MinBurstTicks
			if chaos.config.MaxBurstTicks > chaos.config.MinBurstTicks {
				chaos.dropoutTicks += chaos.random.Intn(chaos.config.MaxBurstTicks - chaos.config.MinBurstTicks + 1)
			}
		}
		chaos.buffered = append(chaos.buffered, event)
		chaos.dropoutTicks--
		if chaos.dropoutTicks <= 0 {
			dst = chaos.upload(dst)
		}
		return dst
	}
	if chaos.config.DelayProbability > 0 && chaos.random.Float64() < chaos.config.DelayProbability && len(chaos.reorder) < cap(chaos.reorder) {
		chaos.reorder = append(chaos.reorder, event)
		return dst
	}
	dst = chaos.reorderEvents(event, dst)
	if chaos.config.ShiftBurstMultiplier > 1 && event.Timestamp.Minute() == 0 && event.Timestamp.Second() == 0 && (event.Timestamp.Hour() == 6 || event.Timestamp.Hour() == 14) {
		for range chaos.config.ShiftBurstMultiplier - 1 {
			dst = append(dst, event)
		}
	} else if chaos.config.DuplicateProbability > 0 && chaos.random.Float64() < chaos.config.DuplicateProbability {
		copies := 1 + chaos.random.Intn(3)
		for range copies {
			dst = append(dst, event)
		}
	}
	return dst
}

func (chaos *NetworkChaos) releaseExpired(now time.Time, dst []Event) []Event {
	window := chaos.config.ReorderWindow
	count := 0
	for count < len(chaos.reorder) && now.Sub(chaos.reorder[count].Timestamp) >= window {
		dst = append(dst, chaos.reorder[count])
		count++
	}
	if count > 0 {
		copy(chaos.reorder, chaos.reorder[count:])
		chaos.reorder = chaos.reorder[:len(chaos.reorder)-count]
	}
	return dst
}

func (chaos *NetworkChaos) reorderEvents(event Event, dst []Event) []Event {
	if len(chaos.reorder) == 0 {
		return append(dst, event)
	}
	if chaos.config.ReorderProbability > 0 && chaos.random.Float64() < chaos.config.ReorderProbability {
		index := chaos.random.Intn(len(chaos.reorder))
		dst = append(dst, chaos.reorder[index], event)
		copy(chaos.reorder[index:], chaos.reorder[index+1:])
		chaos.reorder = chaos.reorder[:len(chaos.reorder)-1]
		return dst
	}
	dst = append(dst, chaos.reorder[0], event)
	copy(chaos.reorder, chaos.reorder[1:])
	chaos.reorder = chaos.reorder[:len(chaos.reorder)-1]
	return dst
}

func (chaos *NetworkChaos) upload(dst []Event) []Event {
	for _, event := range chaos.buffered {
		event.Late = true
		dst = append(dst, event)
	}
	chaos.buffered = chaos.buffered[:0]
	return dst
}

// Flush delivers all held events. Dropout-buffered events are marked late.
func (chaos *NetworkChaos) Flush(dst []Event) []Event {
	for _, event := range chaos.buffered {
		event.Late = true
		dst = append(dst, event)
	}
	chaos.buffered = chaos.buffered[:0]
	dst = append(dst, chaos.reorder...)
	chaos.reorder = chaos.reorder[:0]
	return dst
}

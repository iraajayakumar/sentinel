package kafka

import (
	"context"
	"fmt"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
)

type Producer struct{ client *kgo.Client }

func NewProducer(brokers []string) (*Producer, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()))
	if err != nil {
		return nil, fmt.Errorf("create Integrity Kafka producer: %w", err)
	}
	return &Producer{client: client}, nil
}

func (producer *Producer) PublishEvent(ctx context.Context, event *sentinelv1.CanonicalEvent) error {
	encoded, err := proto.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal CanonicalEvent: %w", err)
	}
	return producer.publish(ctx, "events.canonical", event.Vin, encoded)
}

func (producer *Producer) PublishDeadLetter(ctx context.Context, deadLetter *sentinelv1.DeadLetter, key string) error {
	encoded, err := proto.Marshal(deadLetter)
	if err != nil {
		return fmt.Errorf("marshal DeadLetter: %w", err)
	}
	return producer.publish(ctx, "events.dlq", key, encoded)
}

func (producer *Producer) publish(ctx context.Context, topic, key string, value []byte) error {
	result := producer.client.ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte(key), Value: value})
	if err := result.FirstErr(); err != nil {
		return fmt.Errorf("produce %s: %w", topic, err)
	}
	return nil
}

func (producer *Producer) Close() { producer.client.Close() }

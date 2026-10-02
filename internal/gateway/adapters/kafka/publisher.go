package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/iraajayakumar/sentinel/gen/sentinelv1"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
)

type Publisher struct {
	client *kgo.Client
}

func NewPublisher(brokers []string) (*Publisher, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerLinger(5*time.Millisecond),
		kgo.RecordRetries(5),
	)
	if err != nil {
		return nil, fmt.Errorf("create Kafka producer: %w", err)
	}
	return &Publisher{client: client}, nil
}

func (publisher *Publisher) Publish(ctx context.Context, frame *sentinelv1.Frame) error {
	encoded, err := proto.Marshal(frame)
	if err != nil {
		return fmt.Errorf("marshal Frame: %w", err)
	}
	result := publisher.client.ProduceSync(ctx, &kgo.Record{Topic: "frames.raw", Key: []byte(frame.Vin), Value: encoded})
	if err := result.FirstErr(); err != nil {
		return fmt.Errorf("publish frame: %w", err)
	}
	return nil
}

func (publisher *Publisher) Close() { publisher.client.Close() }

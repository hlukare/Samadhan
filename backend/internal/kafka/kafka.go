// Package kafka is the thin SAMADHAN wrapper around segmentio/kafka-go.
//
// Why a wrapper:
//   - One place enforces JSON serialisation of our Envelope.
//   - Producers carry their own service name + trace context.
//   - Tests can swap the underlying Writer for a fake.
package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"

	"samadhan/backend/internal/contracts/events"
)

// Config is read from env via FromEnv().
type Config struct {
	Brokers []string
}

// FromEnv reads KAFKA_BROKERS (comma-separated) and returns a Config.
// Returns an error if the env var is empty.
func FromEnv() (Config, error) {
	raw := os.Getenv("KAFKA_BROKERS")
	if raw == "" {
		return Config{}, fmt.Errorf("KAFKA_BROKERS env var is required")
	}
	return Config{Brokers: strings.Split(raw, ",")}, nil
}

// Producer is a JSON-serialising async-batched Kafka producer.
type Producer struct {
	w *kafka.Writer
}

// NewProducer returns a Producer with sensible defaults
// (LeastBytes balancer, RequireAll for durability).
func NewProducer(cfg Config) *Producer {
	return &Producer{
		w: &kafka.Writer{
			Addr:         kafka.TCP(cfg.Brokers...),
			Balancer:     &kafka.LeastBytes{},
			RequiredAcks: kafka.RequireAll,
			Async:        false,
			WriteTimeout: 10 * time.Second,
			BatchTimeout: 100 * time.Millisecond,
		},
	}
}

// Close flushes pending writes and shuts the underlying writer.
func (p *Producer) Close() error {
	return p.w.Close()
}

// Publish marshals envelope as JSON and writes it to topic.
// The key is envelope.CorrelationID (so events for the same logical session
// land on the same partition — preserving in-order processing).
func (p *Producer) Publish(ctx context.Context, topic string, envelope *events.Envelope) error {
	body, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}
	msg := kafka.Message{
		Topic: topic,
		Key:   []byte(envelope.CorrelationID),
		Value: body,
		Time:  envelope.ProducedAt,
	}
	if err := p.w.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("write %s: %w", topic, err)
	}
	return nil
}

// PublishBytes writes a pre-marshalled envelope to topic. Use this when
// the event payload is dynamic enough that the typed Envelope shape is
// awkward — e.g. the M11 cluster-detector synthesises incidents.detected
// payloads from SQL aggregates.
func (p *Producer) PublishBytes(ctx context.Context, topic, key string, body []byte) error {
	msg := kafka.Message{
		Topic: topic,
		Key:   []byte(key),
		Value: body,
		Time:  time.Now().UTC(),
	}
	if err := p.w.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("write %s: %w", topic, err)
	}
	return nil
}

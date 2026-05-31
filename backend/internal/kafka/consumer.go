package kafka

import (
	"context"
	"errors"
	"fmt"

	"github.com/segmentio/kafka-go"

	"samadhan/backend/internal/log"
)

// HandlerFunc processes one consumed message.
// Returning a non-nil error logs the failure and skips the message;
// production should retry with backoff then route to a DLQ topic.
type HandlerFunc func(ctx context.Context, value []byte) error

// ConsumerConfig collects the knobs callers need.
type ConsumerConfig struct {
	Brokers []string
	GroupID string
	Topic   string
}

// Consumer wraps kafka-go's Reader with our handler contract.
type Consumer struct {
	r       *kafka.Reader
	handler HandlerFunc
	topic   string
}

// NewConsumer constructs a Consumer with sensible read defaults.
func NewConsumer(cfg ConsumerConfig, h HandlerFunc) *Consumer {
	return &Consumer{
		r: kafka.NewReader(kafka.ReaderConfig{
			Brokers:        cfg.Brokers,
			GroupID:        cfg.GroupID,
			Topic:          cfg.Topic,
			MinBytes:       1,
			MaxBytes:       10 << 20,
			CommitInterval: 0, // commit explicitly per message
		}),
		handler: h,
		topic:   cfg.Topic,
	}
}

// Run blocks until ctx is cancelled. Each fetched message is passed to the
// handler; offsets are committed after the handler returns (success or
// logged-and-skipped).
func (c *Consumer) Run(ctx context.Context) error {
	logger := log.FromContext(ctx)
	for {
		msg, err := c.r.FetchMessage(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil
			}
			return fmt.Errorf("fetch %s: %w", c.topic, err)
		}

		if err := c.handler(ctx, msg.Value); err != nil {
			logger.Error().
				Err(err).
				Str("topic", c.topic).
				Int64("offset", msg.Offset).
				Msg("handler failed; skipping message")
			// TODO production: retry + DLQ before committing
		}

		if err := c.r.CommitMessages(ctx, msg); err != nil {
			return fmt.Errorf("commit %s: %w", c.topic, err)
		}
	}
}

// Close shuts the underlying reader.
func (c *Consumer) Close() error {
	return c.r.Close()
}

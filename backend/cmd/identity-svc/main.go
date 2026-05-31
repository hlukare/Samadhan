// identity-svc: resolves complaints.raw senders to customers.
//
// Consumes  complaints.raw.v1
// Publishes complaints.identified.v1
//
// Per-message flow:
//   1. Look up sender.phone in identities (other identifiers added later).
//   2. If match → reuse customer_id, flag is_stub from customers row.
//   3. If miss → create a stub customer + identity row (transactional).
//   4. Emit complaints.identified.v1 with causation_id = raw event_id.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"samadhan/backend/internal/db"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("identity-svc")

	pool, err := db.NewPool(ctx)
	if err != nil {
		logger.Fatal().Err(err).Msg("postgres pool")
	}
	defer pool.Close()

	kcfg, err := kafka.FromEnv()
	if err != nil {
		logger.Fatal().Err(err).Msg("kafka config")
	}
	producer := kafka.NewProducer(kcfg)
	defer func() {
		if err := producer.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka producer close")
		}
	}()

	h := newHandler(pool, producer, &logger)

	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "identity-svc",
		Topic:   "complaints.raw.v1",
	}, h)
	defer func() {
		if err := consumer.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka consumer close")
		}
	}()

	logger.Info().Msg("consuming complaints.raw.v1")
	if err := consumer.Run(log.WithLogger(ctx, logger)); err != nil {
		logger.Error().Err(err).Msg("consumer stopped")
		os.Exit(1)
	}
}


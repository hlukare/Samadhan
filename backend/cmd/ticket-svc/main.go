// ticket-svc: creates the canonical ticket from an identified complaint,
// applies AI triage, and closes downstream class-B ops actions.
//
// Consumes  complaints.identified.v1 → creates ticket  → publishes complaints.unified.v1
// Consumes  complaints.triaged.v1    → applies triage  → publishes ops.action.requested.v1 (class B)
// Consumes  ops.action.completed.v1  → updates ops_actions row
//
// Three consumers in one process keeps the tickets / triage / ops_actions
// tables single-writer. Each consumer group has independent offsets;
// goroutines run concurrently and any one crashing exits the service.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/db"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ticket-svc")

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

	createH := newHandler(pool, producer, &logger)
	createCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "ticket-svc",
		Topic:   "complaints.identified.v1",
	}, createH)
	defer func() {
		if err := createCons.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka create-consumer close")
		}
	}()

	triageH := newTriageHandler(pool, producer, &logger)
	triageCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "ticket-svc-triage",
		Topic:   "complaints.triaged.v1",
	}, triageH)
	defer func() {
		if err := triageCons.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka triage-consumer close")
		}
	}()

	opsCompH := newOpsCompletedHandler(pool, &logger)
	opsCompCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "ticket-svc-ops-completed",
		Topic:   events.TopicOpsActionCompleted,
	}, opsCompH)
	defer func() {
		if err := opsCompCons.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka ops-completed-consumer close")
		}
	}()

	logger.Info().Msg("consuming complaints.identified.v1 + complaints.triaged.v1 + ops.action.completed.v1")

	consumerCtx := log.WithLogger(ctx, logger)
	var wg sync.WaitGroup
	errs := make(chan error, 3)

	runConsumer := func(c *kafka.Consumer) {
		defer wg.Done()
		if err := c.Run(consumerCtx); err != nil && !errors.Is(err, context.Canceled) {
			errs <- err
		}
	}
	wg.Add(3)
	go runConsumer(createCons)
	go runConsumer(triageCons)
	go runConsumer(opsCompCons)

	wg.Wait()
	close(errs)
	for err := range errs {
		logger.Error().Err(err).Msg("consumer stopped")
		os.Exit(1)
	}
}

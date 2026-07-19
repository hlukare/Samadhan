// ticket-svc: materialises the canonical ticket from a classified complaint
// (pipeline reorder, design §3.5) and closes downstream class-B ops actions.
//
// Consumes  complaints.classified.v1 → materialise (new/append/reopen) + triage
//                                       + route → publishes complaints.triaged.v1
//                                       (real ticket_id), ops.action.requested.v1
//                                       (class B), replies.ready (numbered ack)
// Consumes  ops.action.completed.v1   → updates ops_actions row
//
// Two consumers in one process keeps the tickets / triage / ops_actions tables
// single-writer. Each consumer group has independent offsets; goroutines run
// concurrently and any one crashing exits the service.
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

	classifiedH := newClassifiedHandler(pool, producer, &logger)
	classifiedCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "ticket-svc",
		Topic:   events.TopicComplaintsClassified,
	}, classifiedH)
	defer func() {
		if err := classifiedCons.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka classified-consumer close")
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

	// agent.completed → low-AI-confidence escalation on the real (agent-loop)
	// signal, per Ops Spec §8.
	agentCompH := newAgentCompletedHandler(pool, &logger)
	agentCompCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "ticket-svc-agent-completed",
		Topic:   topicAgentCompleted,
	}, agentCompH)
	defer func() {
		if err := agentCompCons.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka agent-completed-consumer close")
		}
	}()

	logger.Info().Msg("consuming complaints.classified.v1 + ops.action.completed.v1 + agent.completed.v1")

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
	go runConsumer(classifiedCons)
	go runConsumer(opsCompCons)
	go runConsumer(agentCompCons)

	wg.Wait()
	close(errs)
	for err := range errs {
		logger.Error().Err(err).Msg("consumer stopped")
		os.Exit(1)
	}
}

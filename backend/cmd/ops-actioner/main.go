// ops-actioner: mock downstream-action processor.
//
// Consumes  ops.action.requested.v1
// Publishes ops.action.completed.v1
//
// For each incoming request, sleeps `OPS_ACTIONER_DELAY_SECONDS` (default
// 3s) to simulate real work, then publishes a synthetic completion with
// a kind-specific result_payload (refund eta, reference numbers, etc.).
//
// This is a mock — it does NOT touch Postgres. ticket-svc owns the
// ops_actions table and applies the completion in M2.5. In production
// this loop is replaced by the real downstream connector to Finacle /
// NPCI / etc.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ops-actioner")

	delaySeconds := envInt("OPS_ACTIONER_DELAY_SECONDS", 3)
	failureRate := envFloat("OPS_ACTIONER_FAILURE_RATE", 0.0) // 0.0–1.0
	logger.Info().
		Int("delay_seconds", delaySeconds).
		Float64("failure_rate", failureRate).
		Msg("ops-actioner starting")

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

	h := newHandler(producer, &logger, time.Duration(delaySeconds)*time.Second, failureRate)
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: kcfg.Brokers,
		GroupID: "ops-actioner",
		Topic:   events.TopicOpsActionRequested,
	}, h)
	defer func() {
		if err := consumer.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka consumer close")
		}
	}()

	logger.Info().Msg("consuming ops.action.requested.v1")
	if err := consumer.Run(log.WithLogger(ctx, logger)); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error().Err(err).Msg("consumer stopped")
		os.Exit(1)
	}
}

// ----- handler ---------------------------------------------------------------

type handler struct {
	producer    *kafka.Producer
	logger      *zerolog.Logger
	delay       time.Duration
	failureRate float64
}

func newHandler(p *kafka.Producer, l *zerolog.Logger, delay time.Duration, failureRate float64) kafka.HandlerFunc {
	h := &handler{producer: p, logger: l, delay: delay, failureRate: failureRate}
	return h.handle
}

func (h *handler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var req events.OpsActionRequestedPayload
	if err := json.Unmarshal(rawPayload, &req); err != nil {
		return fmt.Errorf("unmarshal requested payload: %w", err)
	}

	h.logger.Info().
		Str("action_id", req.ActionID).
		Str("ticket_no", req.TicketNo).
		Str("kind", req.Kind).
		Dur("delay", h.delay).
		Msg("processing ops action")

	started := time.Now()

	// Simulate work; respect ctx cancellation.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(h.delay):
	}

	outcome := events.OpsOutcomeCompleted
	var failedReason *string
	var result map[string]any
	if h.failureRate > 0 && rand.Float64() < h.failureRate {
		outcome = events.OpsOutcomeFailed
		reason := "downstream simulated failure (configured failure_rate)"
		failedReason = &reason
	} else {
		result = syntheticResult(req.Kind)
	}

	duration := time.Since(started).Milliseconds()
	now := time.Now().UTC()
	causation := env.EventID
	completed := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "ops.action.completed",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "ops-actioner",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload: events.OpsActionCompletedPayload{
			ActionID:      req.ActionID,
			TicketID:      req.TicketID,
			TicketNo:      req.TicketNo,
			Kind:          req.Kind,
			Outcome:       outcome,
			ResultPayload: result,
			FailedReason:  failedReason,
			ProcessedBy:   "ops-actioner-mock",
			DurationMs:    &duration,
		},
	}
	if err := h.producer.Publish(ctx, events.TopicOpsActionCompleted, completed); err != nil {
		return fmt.Errorf("publish ops.action.completed: %w", err)
	}

	h.logger.Info().
		Str("action_id", req.ActionID).
		Str("ticket_no", req.TicketNo).
		Str("kind", req.Kind).
		Str("outcome", outcome).
		Int64("duration_ms", duration).
		Msg("ops action completed")
	return nil
}

// ----- synthetic result per kind --------------------------------------------

func syntheticResult(kind string) map[string]any {
	switch kind {
	case events.OpsActionChargeback:
		return map[string]any{
			"reference_no":      "CHB-" + uuid.NewString()[:8],
			"refund_eta_hours":  48,
			"settlement_window": "T+2",
		}
	case events.OpsActionCardBlock:
		return map[string]any{
			"blocked_at":               time.Now().UTC().Format(time.RFC3339),
			"replacement_card_eta_days": 7,
		}
	case events.OpsActionNEFTTrace:
		return map[string]any{
			"trace_status":       "found",
			"beneficiary_status": "credited",
			"reference_no":       "NTR-" + uuid.NewString()[:8],
		}
	case events.OpsActionLoanReview:
		return map[string]any{
			"assigned_team":            "loan-cell",
			"expected_response_hours":  24,
		}
	case events.OpsActionDepositReview:
		return map[string]any{
			"assigned_team":           "deposit-cell",
			"expected_response_hours": 24,
		}
	case events.OpsActionTechInvestigation:
		return map[string]any{
			"assigned_team":           "tech-ops",
			"expected_response_hours": 12,
			"incident_link":           "INC-" + uuid.NewString()[:8],
		}
	case events.OpsActionBranchFollowup:
		return map[string]any{
			"branch_contacted":        true,
			"expected_callback_hours": 4,
		}
	}
	return map[string]any{"note": "no synthetic result for kind=" + kind}
}

// ----- env helpers ----------------------------------------------------------

func envInt(name string, def int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return def
	}
	return n
}

func envFloat(name string, def float64) float64 {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || f > 1 {
		return def
	}
	return f
}

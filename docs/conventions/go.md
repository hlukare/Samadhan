# Go Service Patterns

> Load this when writing or reviewing Go code. Pairs with `docs/CONVENTIONS.md` (repo-wide rules) — read that first if you haven't.

Modules live under `backend/`. Single `go.mod` (`module samadhan/backend`). Each service is a subfolder under `cmd/`. Shared code under `internal/`.

---

## 1. Service Layout

```
backend/
├── go.mod
├── cmd/
│   └── ingestion-whatsapp/
│       ├── main.go         # wiring only; no business logic
│       └── handler.go      # HTTP handlers for this service
├── internal/
│   ├── contracts/          # generated; events.gen.go
│   ├── db/                 # generated; sqlc.gen/
│   ├── kafka/              # producer + consumer helpers
│   ├── audit/              # hash-chain append
│   ├── auth/               # JWT middleware
│   ├── log/                # zerolog wrapper
│   ├── httpx/              # request_id, recovery, CORS middleware
│   └── shutdown/           # graceful shutdown helper
└── migrations/             # SQL migrations (golang-migrate)
```

---

## 2. `main.go` Skeleton

```go
package main

import (
    "context"
    "os"

    "samadhan/backend/internal/httpx"
    "samadhan/backend/internal/kafka"
    "samadhan/backend/internal/log"
    "samadhan/backend/internal/shutdown"
)

func main() {
    ctx, cancel := shutdown.OnSignal(context.Background())
    defer cancel()

    logger := log.New("ingestion-whatsapp")

    producer, err := kafka.NewProducer(ctx, kafka.ConfigFromEnv())
    if err != nil {
        logger.Fatal().Err(err).Msg("kafka producer init")
    }
    defer producer.Close()

    srv := httpx.NewServer(":8080",
        httpx.WithMiddleware(httpx.RequestID, httpx.Recovery, httpx.AccessLog(logger)),
        httpx.WithRoute("POST", "/webhook/whatsapp", newWebhookHandler(producer, logger)),
        httpx.WithHealth("/health", "/ready"),
    )

    if err := srv.Run(ctx); err != nil {
        logger.Fatal().Err(err).Msg("server")
        os.Exit(1)
    }
}
```

**Rules:**

- `main.go` does wiring only. No business logic.
- All blocking calls take a `context.Context`.
- One `logger` per service; pass it down or use `log.FromContext(ctx)`.

---

## 3. Errors

```go
if err := db.GetCustomer(ctx, id); err != nil {
    return fmt.Errorf("ingest whatsapp: lookup customer %s: %w", id, err)
}
```

- Always wrap with context (`%w`).
- Sentinel errors via `errors.New`; check with `errors.Is`.
- Return errors up; **never** `log.Fatal` outside `main.go`.

---

## 4. Logging

```go
logger.Info().
    Str("ticket_id", ticketID).
    Str("channel", "whatsapp").
    Int("body_len", len(body)).
    Msg("complaint received")
```

- `Str`, `Int`, `Dur` — typed; never `Msgf` with format strings.
- For errors: `logger.Error().Err(err).Str("op", "publish").Msg("kafka publish failed")`.

---

## 5. Kafka Producer

```go
err := producer.Publish(ctx, "complaints.raw.v1", &events.ComplaintsRaw{
    EventID:       uuid.NewString(),
    EventType:     "complaints.raw",
    SchemaVersion: "1.0",
    OccurredAt:    time.Now().UTC(),
    ProducedAt:    time.Now().UTC(),
    ProducedBy:    "ingestion-whatsapp",
    TraceID:       httpx.TraceIDFromContext(ctx),
    CorrelationID: sessionID,
    TenantID:      "ubi",
    Payload:       payload,
})
```

The `kafka.Producer` wrapper handles serialisation, retries (3x exponential backoff), and idempotent send. **Never** call the raw client directly.

---

## 6. Kafka Consumer

```go
consumer := kafka.NewConsumer(kafka.ConsumerConfig{
    GroupID: "identity-svc",
    Topics:  []string{"complaints.raw.v1"},
    Handler: func(ctx context.Context, msg kafka.Message) error {
        var evt events.ComplaintsRaw
        if err := json.Unmarshal(msg.Value, &evt); err != nil {
            return fmt.Errorf("unmarshal: %w", err)
        }
        return identityService.Handle(ctx, &evt)
    },
})
return consumer.Run(ctx)
```

- Handlers receive `ctx` (cancelled on shutdown) and return errors.
- Returning non-nil error → message is **not** committed; consumer retries with backoff. After max retries, message routes to `<topic>.dlq`.
- Handlers must be idempotent (use `event_id` for dedup).

---

## 7. DB Access (via sqlc)

```go
queries := db.New(pool)
ticket, err := queries.GetTicketByID(ctx, ticketID)
```

- Hand-written SQL lives in `backend/internal/db/queries/*.sql`.
- `sqlc generate` produces typed Go methods. **Never** edit generated files.
- Use the pool from `db.NewPool(ctx, cfg)` — connection pool size from env.

---

## 8. HTTP Handler Skeleton

```go
func newWebhookHandler(p kafka.Producer, log zerolog.Logger) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        ctx := r.Context()

        if !verifySignature(r.Header.Get("X-Hub-Signature-256"), r.Body) {
            httpx.WriteError(w, http.StatusUnauthorized, "invalid_signature", "")
            return
        }

        var body whatsappWebhookBody
        if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
            httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
            return
        }

        if err := publishRaw(ctx, p, body); err != nil {
            log.Error().Err(err).Msg("publish")
            httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
            return
        }
        w.WriteHeader(http.StatusNoContent)
    }
}
```

- Always validate auth/signature first.
- Always return structured errors (`httpx.WriteError`).
- Never leak internal error messages to the response.

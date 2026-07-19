package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
)

type handler struct {
	pool     *pgxpool.Pool
	producer *kafka.Producer
	logger   *zerolog.Logger
}

func newHandler(pool *pgxpool.Pool, p *kafka.Producer, l *zerolog.Logger) kafka.HandlerFunc {
	h := &handler{pool: pool, producer: p, logger: l}
	return h.handle
}

func (h *handler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}

	// Re-marshal payload then unmarshal into the typed struct (since
	// Envelope.Payload is `any`).
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var payload events.ComplaintsRawPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return fmt.Errorf("unmarshal payload: %w", err)
	}

	resolved, err := h.resolve(ctx, &payload)
	if err != nil {
		return fmt.Errorf("resolve identity: %w", err)
	}

	h.logger.Info().
		Str("raw_event_id", env.EventID).
		Str("customer_id", resolved.customerID.String()).
		Bool("is_stub", resolved.isStub).
		Bool("is_new_customer", resolved.isNewCustomer).
		Strs("matched_via", resolved.matchedVia).
		Msg("identity resolved")

	causation := env.EventID
	now := time.Now().UTC()
	out := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "complaints.identified",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "identity-svc",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload: events.ComplaintsIdentifiedPayload{
			RawEventID:     env.EventID,
			CustomerID:     resolved.customerID.String(),
			IsNewCustomer:  resolved.isNewCustomer,
			IsStub:         resolved.isStub,
			MatchedVia:     resolved.matchedVia,
			RawSender:      senderToMap(&payload.Sender),
			RawContentText: payload.Content.Text,
			Channel:        payload.Channel,
			// M12: forward channel-specific metadata (currently used to
			// surface rbi_cms_complaint_id to ticket-svc on RBI CMS intakes).
			RawMetadata: payload.RawMetadata,
			// M19: Ops Spec §3 Rule 2 — channel-thread handle.
			ExternalThreadID: payload.ExternalThreadID,
			// P1b: forward attachments through the pipeline; ticket-svc
			// persists them on channel_touches.attachments at insert time.
			Attachments: payload.Content.Attachments,
		},
	}
	return h.producer.Publish(ctx, events.TopicComplaintsIdentified, out)
}

type resolution struct {
	customerID    uuid.UUID
	isStub        bool
	isNewCustomer bool
	matchedVia    []string
}

// resolve looks up the sender in `identities`; if no match, creates a stub.
// Matches in priority order — phone (whatsapp/sms/cms with phone) then email
// (email/cms with email). VPA / account_number follow the same pattern and
// land alongside the channels that emit them.
func (h *handler) resolve(ctx context.Context, p *events.ComplaintsRawPayload) (*resolution, error) {
	if p.Sender.Phone != nil {
		match, err := h.matchByIdentity(ctx, "phone", *p.Sender.Phone)
		if err != nil {
			return nil, err
		}
		if match != nil {
			return &resolution{
				customerID:    match.customerID,
				isStub:        match.isStub,
				isNewCustomer: false,
				matchedVia:    []string{"phone"},
			}, nil
		}
	}
	if p.Sender.Email != nil {
		match, err := h.matchByIdentity(ctx, "email", *p.Sender.Email)
		if err != nil {
			return nil, err
		}
		if match != nil {
			return &resolution{
				customerID:    match.customerID,
				isStub:        match.isStub,
				isNewCustomer: false,
				matchedVia:    []string{"email"},
			}, nil
		}
	}
	if p.Sender.TelegramID != nil {
		match, err := h.matchByIdentity(ctx, "telegram", *p.Sender.TelegramID)
		if err != nil {
			return nil, err
		}
		if match != nil {
			return &resolution{
				customerID:    match.customerID,
				isStub:        match.isStub,
				isNewCustomer: false,
				matchedVia:    []string{"telegram"},
			}, nil
		}
	}
	return h.createStub(ctx, p)
}

type matchedIdentity struct {
	customerID uuid.UUID
	isStub     bool
}

func (h *handler) matchByIdentity(ctx context.Context, identityType, value string) (*matchedIdentity, error) {
	var m matchedIdentity
	err := h.pool.QueryRow(ctx, `
		SELECT i.customer_id, c.is_stub
		  FROM identities i
		  JOIN customers c ON c.id = i.customer_id
		 WHERE i.type = $1
		   AND i.value_bidx = hmac($2, current_setting('app.enc_key'), 'sha256')
		   AND c.deleted_at IS NULL
		 -- Slice 3b: a handle may front several customers now. Resolve the ticket
		 -- to one deterministically (real customer over stub, then oldest); the
		 -- auth handler considers all CIFs behind the handle for balance look-ups.
		 ORDER BY c.is_stub ASC, i.created_at ASC
		 LIMIT 1`,
		identityType, value,
	).Scan(&m.customerID, &m.isStub)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup %s: %w", identityType, err)
	}
	return &m, nil
}

func (h *handler) createStub(ctx context.Context, p *events.ComplaintsRawPayload) (*resolution, error) {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Assign a home_branch_id via round-robin on existing customer load
	// (Ops Spec section 7 — Class B branch routing source). The subquery
	// picks the branch with the fewest customers so far, tie-broken by code.
	// home_branch_id stays NULL if no branches are seeded; the routing
	// engine then falls back to the central overflow queue.
	//
	// M11: copy the branch's city + state into home_city / home_state so
	// the cluster-detector can group complaints by geo without us having
	// to JOIN through branches at query time.
	var customerID uuid.UUID
	err = tx.QueryRow(ctx, `
		WITH picked AS (
		    SELECT b.id, b.city, b.state
		      FROM branches b
		     WHERE b.type = 'branch'
		     ORDER BY (
		         SELECT count(*) FROM customers c WHERE c.home_branch_id = b.id
		     ) ASC, b.code ASC
		     LIMIT 1
		)
		INSERT INTO customers (
		    is_stub, created_via, preferred_language,
		    home_branch_id, home_city, home_state
		)
		VALUES (
		    true,
		    $1,
		    'en-IN',
		    (SELECT id    FROM picked),
		    (SELECT city  FROM picked),
		    (SELECT state FROM picked)
		)
		RETURNING id`,
		p.Channel,
	).Scan(&customerID)
	if err != nil {
		return nil, fmt.Errorf("insert stub customer: %w", err)
	}

	if p.Sender.Phone != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
			VALUES ($1, 'phone',
			        pgp_sym_encrypt($2, current_setting('app.enc_key')),
			        hmac($2, current_setting('app.enc_key'), 'sha256'),
			        $3, NOW())
			ON CONFLICT (customer_id, type, value_bidx) DO NOTHING`,
			customerID, *p.Sender.Phone, p.Channel,
		); err != nil {
			return nil, fmt.Errorf("insert phone identity: %w", err)
		}
	}
	if p.Sender.Email != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
			VALUES ($1, 'email',
			        pgp_sym_encrypt($2, current_setting('app.enc_key')),
			        hmac($2, current_setting('app.enc_key'), 'sha256'),
			        $3, NOW())
			ON CONFLICT (customer_id, type, value_bidx) DO NOTHING`,
			customerID, *p.Sender.Email, p.Channel,
		); err != nil {
			return nil, fmt.Errorf("insert email identity: %w", err)
		}
	}
	// Telegram chat_id stored as an identity so the dispatcher resolves the
	// reply destination (sendMessage) exactly like phone/email.
	if p.Sender.TelegramID != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
			VALUES ($1, 'telegram',
			        pgp_sym_encrypt($2, current_setting('app.enc_key')),
			        hmac($2, current_setting('app.enc_key'), 'sha256'),
			        $3, NOW())
			ON CONFLICT (customer_id, type, value_bidx) DO NOTHING`,
			customerID, *p.Sender.TelegramID, p.Channel,
		); err != nil {
			return nil, fmt.Errorf("insert telegram identity: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &resolution{
		customerID:    customerID,
		isStub:        true,
		isNewCustomer: true,
		matchedVia:    []string{"stub_created"},
	}, nil
}

func senderToMap(s *events.Sender) map[string]any {
	m := map[string]any{}
	if s.Phone != nil {
		m["phone"] = *s.Phone
	}
	if s.Email != nil {
		m["email"] = *s.Email
	}
	if s.VPA != nil {
		m["vpa"] = *s.VPA
	}
	if s.AccountNumber != nil {
		m["account_number"] = *s.AccountNumber
	}
	if s.TwitterHandle != nil {
		m["twitter_handle"] = *s.TwitterHandle
	}
	if s.TelegramID != nil {
		m["telegram_id"] = *s.TelegramID
	}
	if s.RawDisplayName != nil {
		m["raw_display_name"] = *s.RawDisplayName
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

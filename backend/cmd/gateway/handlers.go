package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// effectiveRole returns the most-permissive role held by the caller; "" when
// unauthenticated. Used as the input to pii.MaskPhoneForRole et al.
func effectiveRole(r *http.Request) string {
	user := auth.FromContext(r.Context())
	if user == nil {
		return ""
	}
	return pii.HighestRole(user.Roles)
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func handleReady(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func handleMe(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
		return
	}
	// /v1/me is self-introspection — the staff member sees their own
	// identity unmasked. The §11.1 PII matrix is about CUSTOMER data and
	// applies on the tickets endpoints below.
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"subject":        user.Subject,
		"username":       user.Username,
		"email":          user.Email,
		"roles":          user.Roles,
		"effective_role": pii.HighestRole(user.Roles),
	})
}

// ----- /v1/tickets ---------------------------------------------------------

type ticketRow struct {
	ID              string    `json:"id"`
	TicketNo        string    `json:"ticket_no"`
	Status          string    `json:"status"`
	Kind            string    `json:"kind"` // design §4: complaint | request
	Category        *string   `json:"category"`
	CategoryLabel   *string   `json:"category_label"`
	ResolutionClass *string   `json:"resolution_class"`
	Product         *string   `json:"product"`
	Severity        *string   `json:"severity"`
	Sentiment       *string   `json:"sentiment"`
	RBIReportable   bool      `json:"rbi_reportable"`
	OpenedAt        time.Time `json:"opened_at"`
	CustomerID      *string   `json:"customer_id"`
	CustomerPhone   *string   `json:"customer_phone"`
	CustomerTier    *string   `json:"customer_tier"`
	QueueName       *string   `json:"queue_name"`
	QueueScope      *string   `json:"queue_scope"`
	BranchCode      *string   `json:"branch_code"`
	IncidentID      *string   `json:"incident_id"`
}

// channelTouchRow surfaces a single ingress/egress message on the
// conversation timeline. M15 — surfaced on ticket detail so the Conversation
// tab can render an inbox-style thread without a second round trip.
type channelTouchRow struct {
	ID                string           `json:"id"`
	Channel           string           `json:"channel"`
	Direction         string           `json:"direction"` // in / out
	ExternalMessageID *string          `json:"external_message_id"`
	RawContent        string           `json:"raw_content"`
	Language          *string          `json:"language"`
	AssuranceTier     *string          `json:"assurance_tier"`
	DeliveryStatus    *string          `json:"delivery_status"`
	Attachments       *json.RawMessage `json:"attachments,omitempty"`
	ReceivedAt        time.Time        `json:"received_at"`
	// SourceTicketNo is set only when this touch belongs to a merged child
	// ticket rather than the ticket being viewed, so the UI can label it
	// (e.g. "via SAM-2026-000011"). Nil for the ticket's own touches.
	SourceTicketNo *string `json:"source_ticket_no,omitempty"`
}

// internalNoteRow surfaces an agent-only private note on a ticket.
type internalNoteRow struct {
	ID         string    `json:"id"`
	Body       string    `json:"body"`
	AuthorRole *string   `json:"author_role"`
	CreatedAt  time.Time `json:"created_at"`
}

// auditEventRow surfaces a single hash-chained audit_events entry for the
// Audit tab on ticket detail. M15. Reads the chain in chronological order so
// the timeline reads top-to-bottom; the link from prev_hash to this_hash is
// preserved verbatim for the visual tamper-evidence check.
type auditEventRow struct {
	ID         string           `json:"id"`
	At         time.Time        `json:"at"`
	Scope      string           `json:"scope"`
	Action     string           `json:"action"`
	ActorType  string           `json:"actor_type"`
	ActorID    *string          `json:"actor_id"`
	Reason     *string          `json:"reason"`
	BeforeJSON *json.RawMessage `json:"before_state,omitempty"`
	AfterJSON  *json.RawMessage `json:"after_state,omitempty"`
	PrevHash   string           `json:"prev_hash"`
	ThisHash   string           `json:"this_hash"`
}

// ticketSortColumns whitelists the sort keys the queue UI exposes → safe SQL
// expressions. Anything not in the map falls back to opened_at, so no caller
// input ever reaches the ORDER BY clause verbatim.
var ticketSortColumns = map[string]string{
	"opened_at":        "t.opened_at",
	"ticket_no":        "t.ticket_no",
	"severity":         "t.severity", // P0..P4 sort lexically the same as by rank
	"status":           "t.status",
	"category":         "COALESCE(cc.display_name, t.category)",
	"resolution_class": "cc.resolution_class",
}

const defaultTicketPageSize = 25

func handleListTickets(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := r.URL.Query()
		role := effectiveRole(r)

		// Filter pushdown — same WHERE feeds both the count and the page query
		// so the total stays consistent with what's filtered. Hide merged +
		// child tickets; the parent rolls them up.
		where := []string{
			"t.deleted_at IS NULL",
			"t.parent_ticket_id IS NULL",
			"t.status <> 'merged'",
		}
		args := []any{}
		add := func(clause string, val any) {
			args = append(args, val)
			where = append(where, fmt.Sprintf(clause, len(args)))
		}
		if v := q.Get("status"); v != "" {
			add("t.status = $%d", v)
		}
		if v := strings.TrimSpace(q.Get("customer_id")); v != "" {
			add("t.customer_id = $%d::uuid", v)
		}
		if v := q.Get("class"); v != "" {
			add("cc.resolution_class = $%d", v)
		}
		if v := q.Get("severity"); v != "" {
			add("t.severity = $%d", v)
		}
		if v := q.Get("queue_scope"); v != "" {
			add("q.scope = $%d", v)
		}
		if q.Get("rbi") == "true" {
			where = append(where, "t.rbi_reportable = true")
		}
		if q.Get("incident") == "true" {
			where = append(where, "t.incident_id IS NOT NULL")
		}
		if v := strings.TrimSpace(q.Get("search")); v != "" {
			// Non-PII fields are always searchable. Name + phone are gated on
			// the role being allowed to SEE them — otherwise the search box is
			// an oracle for confirming masked values the caller can't read
			// (e.g. an agent typing a full phone to verify it exists). §11.1.
			ors := []string{
				"t.ticket_no ILIKE $%[1]d",
				"cc.display_name ILIKE $%[1]d",
				"t.category ILIKE $%[1]d",
			}
			if pii.CanSeeUnmaskedCustomerName(role) {
				ors = append(ors, "cust.name ILIKE $%[1]d")
			}
			if pii.CanSeeUnmaskedPhone(role) {
				ors = append(ors, "EXISTS(SELECT 1 FROM identities i2 WHERE "+
					"i2.customer_id = t.customer_id AND i2.type = 'phone' "+
					"AND i2.value ILIKE $%[1]d)")
			}
			add("("+strings.Join(ors, " OR ")+")", "%"+v+"%")
		}
		whereSQL := strings.Join(where, "\n   AND ")

		from := `
		  FROM tickets t
		  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
		  LEFT JOIN customers cust          ON cust.id = t.customer_id
		  LEFT JOIN agent_queues q          ON q.id = t.assigned_queue_id
		  LEFT JOIN branches b              ON b.id = q.branch_id
		 WHERE ` + whereSQL

		var total int
		if err := pool.QueryRow(ctx, "SELECT count(*)"+from, args...).Scan(&total); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("count tickets")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// Sort + paginate. Sort key/dir come off a whitelist; page/size are
		// clamped so a hostile or stale query can't ask for a huge offset.
		sortCol, ok := ticketSortColumns[q.Get("sort")]
		if !ok {
			sortCol = "t.opened_at"
		}
		dir := "DESC"
		if q.Get("dir") == "asc" {
			dir = "ASC"
		}
		pageSize := defaultTicketPageSize
		if n, err := strconv.Atoi(q.Get("page_size")); err == nil && n > 0 && n <= 100 {
			pageSize = n
		}
		page := 1
		if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 1 {
			page = n
		}
		pageCount := (total + pageSize - 1) / pageSize
		if pageCount > 0 && page > pageCount {
			page = pageCount
		}
		offset := (page - 1) * pageSize

		dataSQL := fmt.Sprintf(`
			SELECT t.id::text, t.ticket_no, t.status, t.kind, t.category,
			       cc.display_name AS category_label,
			       cc.resolution_class AS resolution_class,
			       t.product, t.severity, t.sentiment, t.rbi_reportable, t.opened_at,
			       t.customer_id::text AS customer_id,
			       (SELECT pgp_sym_decrypt(i.value_enc, current_setting('app.enc_key')) FROM identities i
			         WHERE i.customer_id = t.customer_id AND i.type = 'phone'
			         LIMIT 1) AS customer_phone,
			       cust.tier AS customer_tier,
			       q.name AS queue_name, q.scope AS queue_scope,
			       b.code AS branch_code, t.incident_id::text AS incident_id
			%s
			 ORDER BY %s %s NULLS LAST, t.opened_at DESC
			 LIMIT $%d OFFSET $%d`,
			from, sortCol, dir, len(args)+1, len(args)+2)

		rows, err := pool.Query(ctx, dataSQL, append(args, pageSize, offset)...)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query tickets")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()

		tickets := make([]ticketRow, 0, pageSize)
		for rows.Next() {
			var t ticketRow
			if err := rows.Scan(&t.ID, &t.TicketNo, &t.Status, &t.Kind,
				&t.Category, &t.CategoryLabel, &t.ResolutionClass,
				&t.Product, &t.Severity, &t.Sentiment, &t.RBIReportable,
				&t.OpenedAt, &t.CustomerID, &t.CustomerPhone,
				&t.CustomerTier, &t.QueueName, &t.QueueScope, &t.BranchCode,
				&t.IncidentID); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("scan ticket")
				continue
			}
			// §11.1 PII matrix: non-compliance roles see masked phone.
			if t.CustomerPhone != nil {
				masked := pii.MaskPhoneForRole(role, *t.CustomerPhone)
				t.CustomerPhone = &masked
			}
			tickets = append(tickets, t)
		}
		if err := rows.Err(); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("rows iteration")
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"tickets":   tickets,
			"count":     len(tickets),
			"total":     total,
			"page":      page,
			"page_size": pageSize,
		})
	}
}

// ----- /v1/tickets/{id} ----------------------------------------------------

type ticketDetail struct {
	ticketRow
	CustomerName        *string           `json:"customer_name"`
	CustomerCIF         *string           `json:"customer_cif"`
	SubCategory         *string           `json:"sub_category"`
	PrimaryLanguage     *string           `json:"primary_language"`
	ParentTicketID      *string           `json:"parent_ticket_id"`
	RelatedTicketID     *string           `json:"related_ticket_id"`
	SecondaryIntents    *json.RawMessage  `json:"secondary_intents,omitempty"`
	AmbiguousIdentity   bool              `json:"ambiguous_identity"`
	AssuranceTier       string            `json:"assurance_tier"`
	Classification      *json.RawMessage  `json:"classification,omitempty"`
	KeyIssues           *json.RawMessage  `json:"key_issues,omitempty"`
	Confidence          *float64          `json:"confidence,omitempty"`
	Rationale           *string           `json:"rationale,omitempty"`
	RootCauseHypothesis *string           `json:"root_cause_hypothesis,omitempty"`
	DetectedLanguage    *string           `json:"detected_language,omitempty"`
	ModelName           *string           `json:"model_name,omitempty"`
	ModelVersion        *string           `json:"model_version,omitempty"`
	PromptVersion       *string           `json:"prompt_version,omitempty"`
	Provider            *string           `json:"provider,omitempty"`
	OpsActions          []opsActionRow    `json:"ops_actions"`
	Children            []ticketLink      `json:"children"`
	// Tickets that point at this one via related_ticket_id (cross-category
	// partial-overlap links, Ops Spec §3 rule 5 / rule 6 re-contact). Reverse
	// of the ticket's own related_ticket_id.
	RelatedTickets      []ticketLink      `json:"related_tickets"`
	Escalations         []escalationRow   `json:"escalations"`
	IOReviews           []ioReviewRow     `json:"io_reviews"`
	ChannelTouches      []channelTouchRow `json:"channel_touches"`
	Notes               []internalNoteRow `json:"notes"`
	AuditEvents         []auditEventRow   `json:"audit_events"`
	AssignedToName      *string           `json:"assigned_to_name,omitempty"`
	AssignedToUsername  *string           `json:"assigned_to_username,omitempty"`
	SLAResolutionAt     *time.Time        `json:"sla_resolution_deadline,omitempty"`
	SLAResponseAt       *time.Time        `json:"sla_response_deadline,omitempty"`
	SLAPausedAt         *time.Time        `json:"sla_paused_at,omitempty"`
	SLABreachCount      int               `json:"sla_breach_count"`
	ResolvedAt          *time.Time        `json:"resolved_at,omitempty"`
	LatestAgentRun      *agentRunRow      `json:"latest_agent_run,omitempty"`
	LatestDraft         *draftRow         `json:"latest_draft,omitempty"`
	LatestAnnexure      *annexureRow      `json:"latest_annexure_a,omitempty"`
	Incident            *incidentRow      `json:"incident,omitempty"`
	// Maker-checker (Ops Spec §8): set when an unresolved co-sign request
	// exists. The workspace disables resolve / mark-final while true.
	FourEyesPending       bool    `json:"four_eyes_pending"`
	FourEyesPendingAction *string `json:"four_eyes_pending_action,omitempty"`
	// Resolution playbook: the data-driven next-steps checklist for this
	// ticket's category, each step auto-completed from ticket state.
	Playbook *playbookView `json:"playbook,omitempty"`
}

type ticketLink struct {
	ID       string  `json:"id"`
	TicketNo string  `json:"ticket_no"`
	Status   string  `json:"status"`
	Category *string `json:"category"`
	Severity *string `json:"severity"`
}

type escalationRow struct {
	ID               string    `json:"id"`
	Reason           string    `json:"reason"`
	EscalationToRole *string   `json:"escalation_to_role"`
	EscalationLevel  int       `json:"escalation_level"`
	ReasonDetail     *string   `json:"reason_detail"`
	At               time.Time `json:"at"`
}

type ioReviewRow struct {
	ID                 string     `json:"id"`
	Decision           *string    `json:"decision"`
	Rationale          *string    `json:"rationale"`
	RequestedAt        time.Time  `json:"requested_at"`
	DecidedAt          *time.Time `json:"decided_at"`
	CustomerNotifiedAt *time.Time `json:"customer_notified_at"`
}

// agentRunRow surfaces the latest LangGraph agent run for a ticket (M8).
// Detail-only — list view doesn't carry it.
type agentRunRow struct {
	ID           string           `json:"id"`
	Status       string           `json:"status"`
	StartedAt    time.Time        `json:"started_at"`
	CompletedAt  *time.Time       `json:"completed_at"`
	ToolCalls    int              `json:"tool_calls"`
	TokensInput  int              `json:"tokens_input"`
	TokensOutput int              `json:"tokens_output"`
	Confidence   *float64         `json:"confidence"`
	Rationale    *string          `json:"rationale"`
	ErrorMessage *string          `json:"error"`
	TriggeredBy  string           `json:"triggered_by"`
	Findings     *json.RawMessage `json:"findings,omitempty"`
	Trace        *json.RawMessage `json:"trace,omitempty"`
}

// citationRow projects a draft_replies citation joined with its chunk +
// circular metadata. M9. Surfaced inline on draftRow so the dashboard
// can render the citation list without a second round-trip.
type citationRow struct {
	ID           string   `json:"id"`
	CircularID   *string  `json:"circular_id"`
	SOPID        *string  `json:"sop_id"`
	Passage      string   `json:"passage"`
	ParagraphRef *string  `json:"paragraph_ref"`
	Relevance    *float64 `json:"relevance"`
	SourceTitle  *string  `json:"source_title"`
}

// incidentRow surfaces the parent incident this ticket is linked to (M11).
type incidentRow struct {
	ID                    string    `json:"id"`
	Severity              string    `json:"severity"`
	Status                string    `json:"status"`
	AffectedProduct       *string   `json:"affected_product"`
	AffectedCategory      *string   `json:"affected_category"`
	AffectedTicketCount   int       `json:"affected_ticket_count"`
	AffectedCustomerCount int       `json:"affected_customer_count"`
	GeoCity               *string   `json:"geo_city"`
	GeoState              *string   `json:"geo_state"`
	DetectionMethod       *string   `json:"detection_method"`
	DetectedAt            time.Time `json:"detected_at"`
	RootCauseHypothesis   *string   `json:"root_cause_hypothesis"`
}

// annexureRow surfaces the latest Annexure-A PDF report for a ticket (M10).
// Body bytes live in MinIO — the dashboard downloads them via the ai-service
// `/v1/annexure-a/{id}/download` endpoint.
type annexureRow struct {
	ID                   string     `json:"id"`
	FilePath             string     `json:"file_path"`
	FileHash             string     `json:"file_hash"`
	GeneratedAt          time.Time  `json:"generated_at"`
	SubmittedToRBI       bool       `json:"submitted_to_rbi"`
	SubmittedAt          *time.Time `json:"submitted_at"`
	RBIAcknowledgementNo *string    `json:"rbi_acknowledgement_no"`
}

// draftRow surfaces the latest reply draft + its citations (M9).
type draftRow struct {
	ID                string           `json:"id"`
	Body              string           `json:"body"`
	Subject           *string          `json:"subject"`
	Language          string           `json:"language"`
	Channel           string           `json:"channel"`
	Confidence        float64          `json:"confidence"`
	AutoSend          bool             `json:"auto_send"`
	AutoSendThreshold *float64         `json:"auto_send_threshold"`
	Sent              bool             `json:"sent"`
	SentAt            *time.Time       `json:"sent_at"`
	CreatedAt         time.Time        `json:"created_at"`
	ModelName         *string          `json:"model_name"`
	ModelVersion      *string          `json:"model_version"`
	PromptVersion     *string          `json:"prompt_version"`
	Provider          *string          `json:"provider"`
	Review            *json.RawMessage `json:"review,omitempty"`
	Citations         []citationRow    `json:"citations"`
}

type opsActionRow struct {
	ID             string           `json:"id"`
	Kind           string           `json:"kind"`
	Status         string           `json:"status"`
	RequestedAt    time.Time        `json:"requested_at"`
	CompletedAt    *time.Time       `json:"completed_at"`
	FailedReason   *string          `json:"failed_reason"`
	RequestPayload *json.RawMessage `json:"request_payload,omitempty"`
	ResultPayload  *json.RawMessage `json:"result_payload,omitempty"`
}

// ----- POST /v1/tickets/{id}/reject-resolution ------------------------------
// Customer-side rejection of the bank's final response. Ops Spec section 8:
// auto-invokes the Internal Ombudsman pass.
//
// Creates two rows in a transaction:
//  1. escalations  (reason=customer_rejection, role=internal_ombudsman, level=7)
//  2. internal_ombudsman_reviews (decision=pending)
//
// Idempotent on (ticket_id, decision=pending): repeated calls return the
// existing pending review instead of stacking duplicates.
func handleRejectResolution(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("id")
		if id == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_id", "")
			return
		}
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		// Opening a level-7 Internal-Ombudsman escalation is a privileged action;
		// gate it like every sibling ticket mutation (was previously any-staff).
		if !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("begin tx")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var ticketExists bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM tickets WHERE id = $1 AND deleted_at IS NULL)`,
			id,
		).Scan(&ticketExists); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("ticket exists check")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if !ticketExists {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "")
			return
		}

		// Return existing pending review if any (idempotency).
		var reviewID string
		err = tx.QueryRow(ctx, `
			SELECT id::text FROM internal_ombudsman_reviews
			 WHERE ticket_id = $1 AND (decision IS NULL OR decision = 'pending')
			 ORDER BY requested_at DESC LIMIT 1`,
			id,
		).Scan(&reviewID)
		alreadyOpen := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			log.FromContext(ctx).Error().Err(err).Msg("pending review lookup")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		if !alreadyOpen {
			if _, err := tx.Exec(ctx, `
				INSERT INTO escalations (
				    ticket_id, from_user_id, to_user_id,
				    escalation_to_role, reason, reason_detail, escalation_level
				) VALUES ($1, NULL, NULL, 'internal_ombudsman',
				          'customer_rejection',
				          'customer rejected bank-side final resolution; IO review opened',
				          7)`,
				id,
			); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("insert escalation")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}

			// A rejected resolution is not resolved. Re-open a resolved/closed
			// ticket back into the active pool so the IO review has a live
			// ticket to act on (no-op if it was never resolved).
			if _, err := tx.Exec(ctx, `
				UPDATE tickets SET status = 'triaged', resolved_at = NULL,
				    closed_at = NULL, updated_at = NOW()
				 WHERE id = $1 AND status IN ('resolved','closed')`,
				id,
			); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("reopen on rejection")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}

			if err := tx.QueryRow(ctx, `
				INSERT INTO internal_ombudsman_reviews (ticket_id, decision)
				VALUES ($1, 'pending') RETURNING id::text`,
				id,
			).Scan(&reviewID); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("insert io review")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}

			// Audit-chain the IO review open. Inside the same tx so the audit
			// row and the review row commit atomically.
			tID, _ := uuid.Parse(id)
			user := auth.FromContext(r.Context())
			actorID := ""
			if user != nil {
				actorID = user.Subject
			}
			auditAfter, _ := json.Marshal(map[string]any{
				"review_id":          reviewID,
				"escalation_to_role": "internal_ombudsman",
				"escalation_level":   7,
			})
			if _, err := audit.AppendInTx(ctx, tx, audit.Event{
				Scope:      "ticket",
				TicketID:   &tID,
				ActorType:  "customer",
				ActorID:    actorID,
				Action:     "io_review_opened",
				AfterState: auditAfter,
				Reason:     "customer rejected bank-side final resolution",
			}); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("audit io_review_opened")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
		}

		if err := tx.Commit(ctx); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("commit")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		status := http.StatusCreated
		if alreadyOpen {
			status = http.StatusOK
		}
		log.FromContext(ctx).Info().
			Str("ticket_id", id).
			Str("review_id", reviewID).
			Bool("already_open", alreadyOpen).
			Str("by", user.Username).
			Msg("internal ombudsman review opened")
		httpx.WriteJSON(w, status, map[string]any{
			"review_id":    reviewID,
			"already_open": alreadyOpen,
		})
	}
}

func handleGetTicket(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("id")
		if id == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_id", "")
			return
		}

		var t ticketDetail
		err := pool.QueryRow(ctx, `
			SELECT t.id::text, t.ticket_no, t.status, t.kind,
			       t.category, cc.display_name, cc.resolution_class,
			       t.product, t.severity, t.sentiment, t.rbi_reportable,
			       t.opened_at,
			       (SELECT pgp_sym_decrypt(i.value_enc, current_setting('app.enc_key')) FROM identities i
			         WHERE i.customer_id = t.customer_id AND i.type='phone' LIMIT 1),
			       cust.tier, q.name, q.scope, b.code, t.incident_id::text,
			       cust.name, cust.cif,
			       t.sub_category, t.primary_language,
			       t.parent_ticket_id::text, t.related_ticket_id::text,
			       t.secondary_intents, t.ambiguous_identity, t.assurance_tier,
			       tr.classification, tr.classification->'key_issues',
			       tr.confidence, tr.rationale,
			       tr.root_cause_hypothesis, tr.detected_language,
			       tr.model_name, tr.model_version, tr.prompt_version, tr.provider,
			       au.display_name, au.username,
			       t.sla_resolution_deadline, t.sla_response_deadline,
			       t.sla_paused_at, t.sla_breach_count, t.resolved_at
			  FROM tickets t
			  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
			  LEFT JOIN customers cust          ON cust.id = t.customer_id
			  LEFT JOIN agent_queues q          ON q.id = t.assigned_queue_id
			  LEFT JOIN branches b              ON b.id = q.branch_id
			  LEFT JOIN users au                ON au.id = t.assigned_to
			  LEFT JOIN triage tr               ON tr.ticket_id = t.id
			 WHERE t.id = $1 AND t.deleted_at IS NULL`,
			id,
		).Scan(
			&t.ID, &t.TicketNo, &t.Status, &t.Kind,
			&t.Category, &t.CategoryLabel, &t.ResolutionClass,
			&t.Product, &t.Severity, &t.Sentiment, &t.RBIReportable,
			&t.OpenedAt, &t.CustomerPhone,
			&t.CustomerTier, &t.QueueName, &t.QueueScope, &t.BranchCode, &t.IncidentID,
			&t.CustomerName, &t.CustomerCIF,
			&t.SubCategory, &t.PrimaryLanguage,
			&t.ParentTicketID, &t.RelatedTicketID,
			&t.SecondaryIntents, &t.AmbiguousIdentity, &t.AssuranceTier,
			&t.Classification, &t.KeyIssues, &t.Confidence, &t.Rationale,
			&t.RootCauseHypothesis, &t.DetectedLanguage,
			&t.ModelName, &t.ModelVersion, &t.PromptVersion, &t.Provider,
			&t.AssignedToName, &t.AssignedToUsername,
			&t.SLAResolutionAt, &t.SLAResponseAt, &t.SLAPausedAt, &t.SLABreachCount, &t.ResolvedAt,
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "not_found", "")
				return
			}
			log.FromContext(ctx).Error().Err(err).Msg("query ticket detail")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// §11.1 PII matrix on the detail payload.
		if t.CustomerPhone != nil {
			masked := pii.MaskPhoneForRole(effectiveRole(r), *t.CustomerPhone)
			t.CustomerPhone = &masked
		}

		t.OpsActions = make([]opsActionRow, 0)
		opsRows, err := pool.Query(ctx, `
			SELECT id::text, kind, status, requested_at, completed_at,
			       failed_reason, request_payload, result_payload
			  FROM ops_actions
			 WHERE ticket_id = $1
			 ORDER BY requested_at DESC`,
			t.ID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query ops_actions")
		} else {
			defer opsRows.Close()
			for opsRows.Next() {
				var a opsActionRow
				if err := opsRows.Scan(&a.ID, &a.Kind, &a.Status, &a.RequestedAt,
					&a.CompletedAt, &a.FailedReason, &a.RequestPayload, &a.ResultPayload); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan ops_action")
					continue
				}
				t.OpsActions = append(t.OpsActions, a)
			}
		}

		t.Children = make([]ticketLink, 0)
		childRows, err := pool.Query(ctx, `
			SELECT id::text, ticket_no, status, category, severity
			  FROM tickets
			 WHERE parent_ticket_id = $1 AND deleted_at IS NULL
			 ORDER BY opened_at ASC`,
			t.ID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query children")
		} else {
			defer childRows.Close()
			for childRows.Next() {
				var c ticketLink
				if err := childRows.Scan(&c.ID, &c.TicketNo, &c.Status, &c.Category, &c.Severity); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan child")
					continue
				}
				t.Children = append(t.Children, c)
			}
		}

		// Reverse related lookup: tickets whose related_ticket_id points here,
		// PLUS this ticket's own forward related_ticket_id — so the association
		// shows on both ends. related_ticket_id has no reverse FK index but the
		// row count per ticket is tiny.
		t.RelatedTickets = make([]ticketLink, 0)
		relRows, err := pool.Query(ctx, `
			SELECT id::text, ticket_no, status, category, severity
			  FROM tickets
			 WHERE deleted_at IS NULL
			   AND (related_ticket_id = $1 OR id = $2::uuid)
			 ORDER BY opened_at ASC`,
			t.ID, t.RelatedTicketID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query related tickets")
		} else {
			defer relRows.Close()
			for relRows.Next() {
				var c ticketLink
				if err := relRows.Scan(&c.ID, &c.TicketNo, &c.Status, &c.Category, &c.Severity); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan related ticket")
					continue
				}
				t.RelatedTickets = append(t.RelatedTickets, c)
			}
		}

		t.Escalations = make([]escalationRow, 0)
		escRows, err := pool.Query(ctx, `
			SELECT id::text, reason, escalation_to_role, escalation_level, reason_detail, at
			  FROM escalations
			 WHERE ticket_id = $1
			 ORDER BY at ASC`,
			t.ID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query escalations")
		} else {
			defer escRows.Close()
			for escRows.Next() {
				var e escalationRow
				if err := escRows.Scan(&e.ID, &e.Reason, &e.EscalationToRole,
					&e.EscalationLevel, &e.ReasonDetail, &e.At); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan escalation")
					continue
				}
				t.Escalations = append(t.Escalations, e)
			}
		}

		t.IOReviews = make([]ioReviewRow, 0)
		ioRows, err := pool.Query(ctx, `
			SELECT id::text, decision, rationale, requested_at, decided_at, customer_notified_at
			  FROM internal_ombudsman_reviews
			 WHERE ticket_id = $1
			 ORDER BY requested_at DESC`,
			t.ID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query io_reviews")
		} else {
			defer ioRows.Close()
			for ioRows.Next() {
				var r ioReviewRow
				if err := ioRows.Scan(&r.ID, &r.Decision, &r.Rationale,
					&r.RequestedAt, &r.DecidedAt, &r.CustomerNotifiedAt); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan io_review")
					continue
				}
				t.IOReviews = append(t.IOReviews, r)
			}
		}

		// M8: latest agent run for this ticket — succeeded preferred, then any.
		var ar agentRunRow
		arErr := pool.QueryRow(ctx, `
			SELECT id::text, status, started_at, completed_at, tool_calls,
			       tokens_input, tokens_output, confidence, rationale, error,
			       triggered_by, findings, trace
			  FROM agent_runs
			 WHERE ticket_id = $1
			 ORDER BY (status = 'succeeded') DESC, started_at DESC
			 LIMIT 1`,
			t.ID,
		).Scan(
			&ar.ID, &ar.Status, &ar.StartedAt, &ar.CompletedAt, &ar.ToolCalls,
			&ar.TokensInput, &ar.TokensOutput, &ar.Confidence, &ar.Rationale, &ar.ErrorMessage,
			&ar.TriggeredBy, &ar.Findings, &ar.Trace,
		)
		if arErr == nil {
			t.LatestAgentRun = &ar
		} else if !errors.Is(arErr, pgx.ErrNoRows) {
			log.FromContext(ctx).Error().Err(arErr).Msg("query agent_runs")
		}

		// M9: latest reply draft + its citations.
		var dr draftRow
		drErr := pool.QueryRow(ctx, `
			SELECT id::text, body, subject, language, channel,
			       confidence, auto_send, auto_send_threshold, sent, sent_at, created_at,
			       model_name, model_version, prompt_version, provider, review
			  FROM draft_replies
			 WHERE ticket_id = $1
			 ORDER BY created_at DESC
			 LIMIT 1`,
			t.ID,
		).Scan(
			&dr.ID, &dr.Body, &dr.Subject, &dr.Language, &dr.Channel,
			&dr.Confidence, &dr.AutoSend, &dr.AutoSendThreshold, &dr.Sent, &dr.SentAt, &dr.CreatedAt,
			&dr.ModelName, &dr.ModelVersion, &dr.PromptVersion, &dr.Provider, &dr.Review,
		)
		if drErr == nil {
			dr.Citations = make([]citationRow, 0)
			citRows, citErr := pool.Query(ctx, `
				SELECT c.id::text, c.circular_id::text, c.sop_id::text,
				       c.passage, c.paragraph_ref, c.relevance,
				       COALESCE(rc.title, isp.title) AS source_title
				  FROM citations c
				  LEFT JOIN rbi_circulars rc ON rc.id = c.circular_id
				  LEFT JOIN internal_sops isp ON isp.id = c.sop_id
				 WHERE c.draft_id = $1::uuid
				 ORDER BY c.relevance DESC NULLS LAST, c.created_at`,
				dr.ID,
			)
			if citErr != nil {
				log.FromContext(ctx).Error().Err(citErr).Msg("query citations")
			} else {
				defer citRows.Close()
				for citRows.Next() {
					var c citationRow
					if err := citRows.Scan(&c.ID, &c.CircularID, &c.SOPID,
						&c.Passage, &c.ParagraphRef, &c.Relevance, &c.SourceTitle); err != nil {
						log.FromContext(ctx).Error().Err(err).Msg("scan citation")
						continue
					}
					dr.Citations = append(dr.Citations, c)
				}
			}
			t.LatestDraft = &dr
		} else if !errors.Is(drErr, pgx.ErrNoRows) {
			log.FromContext(ctx).Error().Err(drErr).Msg("query draft_replies")
		}

		// M11: parent incident (if this ticket is part of a surge cluster).
		var inc incidentRow
		incErr := pool.QueryRow(ctx, `
			SELECT i.id::text, i.severity, i.status,
			       i.affected_product, i.affected_category,
			       i.affected_ticket_count, i.affected_customer_count,
			       i.geo_city, i.geo_state, i.detection_method,
			       i.detected_at, i.root_cause_hypothesis
			  FROM incidents i
			  JOIN tickets   t ON t.incident_id = i.id
			 WHERE t.id = $1`,
			t.ID,
		).Scan(
			&inc.ID, &inc.Severity, &inc.Status,
			&inc.AffectedProduct, &inc.AffectedCategory,
			&inc.AffectedTicketCount, &inc.AffectedCustomerCount,
			&inc.GeoCity, &inc.GeoState, &inc.DetectionMethod,
			&inc.DetectedAt, &inc.RootCauseHypothesis,
		)
		if incErr == nil {
			t.Incident = &inc
		} else if !errors.Is(incErr, pgx.ErrNoRows) {
			log.FromContext(ctx).Error().Err(incErr).Msg("query incident")
		}

		// M15: channel_touches timeline (Conversation tab). Aggregates this
		// ticket's own touches plus those of any tickets merged into it
		// (dedup merge_into keeps each message on its original ticket; this
		// rolls them up so a unified complaint reads as one thread). Each
		// row carries its source ticket_no so touches that arrived on a
		// merged child can be labelled. Ordered oldest -> newest.
		t.ChannelTouches = make([]channelTouchRow, 0)
		ctRows, ctErr := pool.Query(ctx, `
			SELECT ct.id::text, ct.channel, ct.direction, ct.external_message_id,
			       ct.raw_content, ct.language, ct.assurance_tier, ct.delivery_status,
			       ct.attachments, ct.received_at, src.ticket_no
			  FROM channel_touches ct
			  JOIN tickets src ON src.id = ct.ticket_id
			 WHERE ct.ticket_id = $1
			    OR ct.ticket_id IN (
			         SELECT id FROM tickets
			          WHERE parent_ticket_id = $1
			            AND status = 'merged'
			            AND deleted_at IS NULL
			       )
			 ORDER BY ct.received_at ASC
			 LIMIT 100`,
			t.ID)
		if ctErr != nil {
			log.FromContext(ctx).Error().Err(ctErr).Msg("query channel_touches")
		} else {
			defer ctRows.Close()
			for ctRows.Next() {
				var c channelTouchRow
				var srcTicketNo string
				if err := ctRows.Scan(&c.ID, &c.Channel, &c.Direction,
					&c.ExternalMessageID, &c.RawContent, &c.Language,
					&c.AssuranceTier, &c.DeliveryStatus, &c.Attachments,
					&c.ReceivedAt, &srcTicketNo); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan channel_touch")
					continue
				}
				// Only tag touches that came from a merged child, so the
				// ticket's own messages stay unlabelled.
				if srcTicketNo != t.TicketNo {
					sn := srcTicketNo
					c.SourceTicketNo = &sn
				}
				t.ChannelTouches = append(t.ChannelTouches, c)
			}
		}

		// Internal notes (agent-only) for the manual workspace.
		t.Notes = make([]internalNoteRow, 0)
		nRows, nErr := pool.Query(ctx, `
			SELECT id::text, body, author_role, created_at
			  FROM internal_notes
			 WHERE ticket_id = $1
			 ORDER BY created_at ASC
			 LIMIT 200`,
			t.ID)
		if nErr != nil {
			log.FromContext(ctx).Error().Err(nErr).Msg("query internal_notes")
		} else {
			defer nRows.Close()
			for nRows.Next() {
				var n internalNoteRow
				if err := nRows.Scan(&n.ID, &n.Body, &n.AuthorRole, &n.CreatedAt); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan note")
					continue
				}
				t.Notes = append(t.Notes, n)
			}
		}

		// M15: audit_events for the Audit tab (hash-chained timeline). Returns
		// the full chain for this ticket plus any system events that touched
		// the same customer; ordered oldest -> newest so prev_hash chains read
		// linearly down the page.
		t.AuditEvents = make([]auditEventRow, 0)
		aeRows, aeErr := pool.Query(ctx, `
			SELECT id::text, at, scope, action, actor_type, actor_id, reason,
			       before_state, after_state, prev_hash, this_hash
			  FROM audit_events
			 WHERE ticket_id = $1
			 ORDER BY at ASC
			 LIMIT 200`,
			t.ID)
		if aeErr != nil {
			log.FromContext(ctx).Error().Err(aeErr).Msg("query audit_events")
		} else {
			defer aeRows.Close()
			for aeRows.Next() {
				var e auditEventRow
				if err := aeRows.Scan(&e.ID, &e.At, &e.Scope, &e.Action,
					&e.ActorType, &e.ActorID, &e.Reason,
					&e.BeforeJSON, &e.AfterJSON, &e.PrevHash, &e.ThisHash); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan audit_event")
					continue
				}
				t.AuditEvents = append(t.AuditEvents, e)
			}
		}

		// M10: latest Annexure-A report for this ticket.
		var ax annexureRow
		axErr := pool.QueryRow(ctx, `
			SELECT id::text, file_path, file_hash, generated_at,
			       submitted_to_rbi, submitted_at, rbi_acknowledgement_no
			  FROM annexure_a_reports
			 WHERE ticket_id = $1
			 ORDER BY generated_at DESC
			 LIMIT 1`,
			t.ID,
		).Scan(
			&ax.ID, &ax.FilePath, &ax.FileHash, &ax.GeneratedAt,
			&ax.SubmittedToRBI, &ax.SubmittedAt, &ax.RBIAcknowledgementNo,
		)
		if axErr == nil {
			t.LatestAnnexure = &ax
		} else if !errors.Is(axErr, pgx.ErrNoRows) {
			log.FromContext(ctx).Error().Err(axErr).Msg("query annexure_a_reports")
		}

		// Pending 4-eyes co-sign (Ops Spec §8) — blocks resolve/mark-final.
		var pendingAction string
		if err := pool.QueryRow(ctx, `
			SELECT action_type FROM four_eyes_requests
			 WHERE ticket_id = $1 AND status = 'pending'
			 ORDER BY requested_at DESC LIMIT 1`, t.ID).Scan(&pendingAction); err == nil {
			t.FourEyesPending = true
			t.FourEyesPendingAction = &pendingAction
		}

		// Resolution playbook (next-best actions) — computed from the fully
		// populated detail so step signals see ops actions, replies, etc.
		attachTicketPlaybook(ctx, pool, &t)

		httpx.WriteJSON(w, http.StatusOK, t)
	}
}

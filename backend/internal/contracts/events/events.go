// Package events defines the Go types corresponding to the Kafka event
// schemas in contracts/kafka/. Hand-written for now: the `allOf + $ref`
// pattern in our schemas does not round-trip cleanly through go-jsonschema.
//
// Discipline: every change here MUST be paired with the matching change in
// contracts/kafka/*.schema.json, and `make validate` must pass.
package events

import "time"

// Envelope is the shared envelope for every Kafka event.
// Mirrors contracts/kafka/_common.schema.json.
type Envelope struct {
	EventID       string         `json:"event_id"`
	EventType     string         `json:"event_type"`
	SchemaVersion string         `json:"schema_version"`
	OccurredAt    time.Time      `json:"occurred_at"`
	ProducedAt    time.Time      `json:"produced_at"`
	ProducedBy    string         `json:"produced_by"`
	TraceID       string         `json:"trace_id"`
	CorrelationID string         `json:"correlation_id"`
	CausationID   *string        `json:"causation_id,omitempty"`
	TenantID      string         `json:"tenant_id"`
	Payload       any            `json:"payload"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

// ---------------------------------------------------------------------------
// complaints.raw.v1
// ---------------------------------------------------------------------------

const TopicComplaintsRaw = "complaints.raw.v1"

// ComplaintsRawPayload mirrors contracts/kafka/complaints.raw.v1.schema.json.
type ComplaintsRawPayload struct {
	Channel          string         `json:"channel"`
	ChannelMessageID string         `json:"channel_message_id"`
	ReceivedAt       time.Time      `json:"received_at"`
	Sender           Sender         `json:"sender"`
	Content          Content        `json:"content"`
	RawMetadata      map[string]any `json:"raw_metadata,omitempty"`
	// ExternalThreadID is the channel-native conversation handle (Ops Spec §3
	// Rule 2). WhatsApp: wa_id. Email: In-Reply-To Message-Id. RBI CMS:
	// cms_complaint_id. Empty when the channel offers no thread continuity.
	ExternalThreadID string `json:"external_thread_id,omitempty"`
}

type Sender struct {
	Phone          *string `json:"phone,omitempty"`
	Email          *string `json:"email,omitempty"`
	VPA            *string `json:"vpa,omitempty"`
	AccountNumber  *string `json:"account_number,omitempty"`
	TwitterHandle  *string `json:"twitter_handle,omitempty"`
	TelegramID     *string `json:"telegram_id,omitempty"`
	BranchWalkInID *string `json:"branch_walk_in_id,omitempty"`
	RawDisplayName *string `json:"raw_display_name,omitempty"`
}

type Content struct {
	Text         string       `json:"text"`
	LanguageHint *string      `json:"language_hint,omitempty"`
	Attachments  []Attachment `json:"attachments,omitempty"`
	Subject      *string      `json:"subject,omitempty"`
}

// Attachment is the wire shape for a P1b-gated attachment. Only items that
// passed size + MIME-whitelist + clamd appear on the event; rejected items
// live in complaints_shadow.payload.dropped_attachments. SHA256 is the
// idempotency anchor against MinIO (identical bytes overwrite the same key).
type Attachment struct {
	URI         string `json:"uri"`
	ContentType string `json:"content_type"`
	SizeBytes   *int   `json:"size_bytes,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Filename    string `json:"filename,omitempty"`
}

// Documented inbound-channel values. Mirrors the JSON Schema enum.
const (
	ChannelWhatsApp        = "whatsapp"
	ChannelEmail           = "email"
	ChannelIVR             = "ivr"
	ChannelRBICMS          = "rbi_cms"
	ChannelTwitter         = "twitter"
	ChannelBranch          = "branch"
	ChannelLetter          = "letter"
	ChannelInternetBanking = "internet_banking"
	ChannelMobileApp       = "mobile_app"
	ChannelATM             = "atm"
	ChannelTelegram        = "telegram"
)

// ---------------------------------------------------------------------------
// complaints.identified.v1
// ---------------------------------------------------------------------------

const TopicComplaintsIdentified = "complaints.identified.v1"

// ComplaintsIdentifiedPayload mirrors
// contracts/kafka/complaints.identified.v1.schema.json.
type ComplaintsIdentifiedPayload struct {
	RawEventID      string         `json:"raw_event_id"`
	CustomerID      string         `json:"customer_id"`
	IsNewCustomer   bool           `json:"is_new_customer,omitempty"`
	IsStub          bool           `json:"is_stub"`
	MatchedVia      []string       `json:"matched_via"`
	MatchConfidence float64        `json:"match_confidence,omitempty"`
	RawSender       map[string]any `json:"raw_sender,omitempty"`
	RawContentText  string         `json:"raw_content_text,omitempty"`
	Channel         string         `json:"channel,omitempty"`
	// RawMetadata forwards channel-specific fields from the raw event so
	// downstream consumers (ticket-svc, triage) don't have to re-fetch.
	// In M12 we use this to propagate `rbi_cms_complaint_id` so ticket-svc
	// can stamp it on tickets.rbi_cms_complaint_id at creation time.
	RawMetadata map[string]any `json:"raw_metadata,omitempty"`
	// ExternalThreadID is echoed from complaints.raw (Ops Spec §3 Rule 2).
	ExternalThreadID string `json:"external_thread_id,omitempty"`
	// Attachments echoes complaints.raw payload.content.attachments through
	// the pipeline (P1b). Empty when the inbound had none or all were dropped.
	Attachments []Attachment `json:"attachments,omitempty"`
}

// ---------------------------------------------------------------------------
// complaints.unified.v1
// ---------------------------------------------------------------------------

const TopicComplaintsUnified = "complaints.unified.v1"

// ComplaintsUnifiedPayload mirrors
// contracts/kafka/complaints.unified.v1.schema.json.
type ComplaintsUnifiedPayload struct {
	TicketID              string       `json:"ticket_id"`
	TicketNo              string       `json:"ticket_no"`
	CustomerID            string       `json:"customer_id"`
	ChannelTouchID        string       `json:"channel_touch_id"`
	IsNewTicket           bool         `json:"is_new_ticket"`
	MergedWithExistingVia *string      `json:"merged_with_existing_via,omitempty"`
	MergeSimilarityScore  *float64     `json:"merge_similarity_score,omitempty"`
	Channel               string       `json:"channel"`
	ContentText           string       `json:"content_text"`
	ReceivedAt            time.Time    `json:"received_at"`
	LanguageHint          *string      `json:"language_hint,omitempty"`
	Attachments           []Attachment `json:"attachments,omitempty"`
	// ExternalThreadID is echoed from complaints.identified (Ops Spec §3
	// Rule 2). Lets triage query Rules 1-2 without re-reading the ticket.
	ExternalThreadID string `json:"external_thread_id,omitempty"`
}

// ---------------------------------------------------------------------------
// complaints.triaged.v1
// ---------------------------------------------------------------------------

const TopicComplaintsTriaged = "complaints.triaged.v1"

// ComplaintsTriagedPayload mirrors
// contracts/kafka/complaints.triaged.v1.schema.json. Carries the Ops Spec §4
// multi-label intent fields, the §5 resolution_class, and an optional §3
// merge_decision so ticket-svc can absorb / link without a re-embed call.
type ComplaintsTriagedPayload struct {
	TicketID            string               `json:"ticket_id"`
	TriageID            string               `json:"triage_id"`
	Classification      TriageClassification `json:"classification"`
	RBIReportable       bool                 `json:"rbi_reportable"`
	RBIReportingReason  *string              `json:"rbi_reporting_reason,omitempty"`
	RootCauseHypothesis *string              `json:"root_cause_hypothesis,omitempty"`
	Confidence          float64              `json:"confidence"`
	Rationale           *string              `json:"rationale,omitempty"`
	DetectedLanguage    string               `json:"detected_language"`
	ModelFingerprint    ModelFingerprint     `json:"model_fingerprint"`
	MergeDecision       *MergeDecision       `json:"merge_decision,omitempty"`
	// CustomerID + IntentVector + IsNewTicket are set by ticket-svc when it
	// re-emits this event post-materialise (carry-through for the ai-service
	// indexer; absent on the ai-service-produced complaints.classified).
	CustomerID   string    `json:"customer_id,omitempty"`
	IntentVector []float64 `json:"intent_vector,omitempty"`
	IsNewTicket  bool      `json:"is_new_ticket,omitempty"`
}

// MergeDecision mirrors complaints.triaged.v1 payload.merge_decision.
// One of: none | merge_into | child_of (Ops Spec §3 rules 3–5).
type MergeDecision struct {
	Action         string   `json:"action"`
	ParentTicketID *string  `json:"parent_ticket_id,omitempty"`
	CosineScore    *float64 `json:"cosine_score,omitempty"`
	Rationale      *string  `json:"rationale,omitempty"`
}

const (
	MergeActionNone      = "none"
	MergeActionMergeInto = "merge_into"
	MergeActionChildOf   = "child_of"
	MergeActionReopen    = "reopen"  // re-contact on resolved/closed ticket ≤30d
	MergeActionRelated   = "related" // re-contact >30d → new ticket, linked
)

// TriageClassification mirrors the classification object on the event.
// `Category` is the legacy single-label denorm; `PrimaryIntent` +
// `SecondaryIntents` are the Ops Spec §4 multi-label fields;
// `ResolutionClass` is looked up from complaint_categories at triage time.
type TriageClassification struct {
	Category         string         `json:"category"`
	PrimaryIntent    string         `json:"primary_intent,omitempty"`
	SecondaryIntents []string       `json:"secondary_intents,omitempty"`
	ResolutionClass  string         `json:"resolution_class,omitempty"` // "A" | "B" | "C"
	SubCategory      *string        `json:"sub_category,omitempty"`
	Product          string         `json:"product"`
	Severity         string         `json:"severity"` // P0..P4
	Sentiment        string         `json:"sentiment"`
	UrgencyScore     *float64       `json:"urgency_score,omitempty"`
	KeyIssues        []string       `json:"key_issues,omitempty"`
	Entities         map[string]any `json:"entities,omitempty"`
}

// ModelFingerprint mirrors the per-call provenance block carried by every
// LLM-produced event. Same shape across Kafka schemas and the OpenAPI.
type ModelFingerprint struct {
	ModelName     string `json:"model_name"`
	ModelVersion  string `json:"model_version"`
	PromptVersion string `json:"prompt_version"`
	Provider      string `json:"provider"`
}

// Resolution class constants used by routing / auto-send code paths.
const (
	ResolutionClassA = "A" // Auto-resolvable
	ResolutionClassB = "B" // Auto-ack + ops action
	ResolutionClassC = "C" // Always HITL
)

// ---------------------------------------------------------------------------
// complaints.classified.v1
// ---------------------------------------------------------------------------

const TopicComplaintsClassified = "complaints.classified.v1"

// ComplaintsClassifiedPayload mirrors
// contracts/kafka/complaints.classified.v1.schema.json. Emitted by ai-service
// BEFORE a ticket exists (pipeline reorder): it carries the full classification
// plus the dedup/identity MergeDecision so ticket-svc materialises the right
// ticket in one step — new, append, or reopen — with no transient row. A nil /
// "none" MergeDecision means "create a new ticket".
type ComplaintsClassifiedPayload struct {
	RawEventID          string               `json:"raw_event_id"`
	CustomerID          string               `json:"customer_id"`
	Channel             string               `json:"channel"`
	ContentText         string               `json:"content_text,omitempty"`
	ExternalThreadID    string               `json:"external_thread_id,omitempty"`
	ReceivedAt          time.Time            `json:"received_at"`
	LanguageHint        *string              `json:"language_hint,omitempty"`
	RawMetadata         map[string]any       `json:"raw_metadata,omitempty"`
	Attachments         []Attachment         `json:"attachments,omitempty"`
	Classification      TriageClassification `json:"classification"`
	// Kind = "complaint" | "request" (design §4). Empty from older producers →
	// ticket-svc treats absent as "complaint" (bias-to-complaint default).
	Kind                string               `json:"kind,omitempty"`
	RBIReportable       bool                 `json:"rbi_reportable"`
	RBIReportingReason  *string              `json:"rbi_reporting_reason,omitempty"`
	RootCauseHypothesis *string              `json:"root_cause_hypothesis,omitempty"`
	Confidence          float64              `json:"confidence"`
	Rationale           *string              `json:"rationale,omitempty"`
	DetectedLanguage    string               `json:"detected_language"`
	ModelFingerprint    ModelFingerprint     `json:"model_fingerprint"`
	MergeDecision       *MergeDecision       `json:"merge_decision,omitempty"`
	// IntentVector carries the ai-service embedding through to ticket-svc's
	// post-materialise re-emit; ticket-svc passes it on the triaged event for
	// the indexer (Ops Spec §3 Rule 3). Not consumed by ticket-svc itself.
	IntentVector []float64 `json:"intent_vector,omitempty"`
}

// Ticket kind (design §4). Empty/absent → KindComplaint (bias to complaint).
const (
	KindComplaint = "complaint"
	KindRequest   = "request"
	KindChitchat  = "chitchat"
)

// ---------------------------------------------------------------------------
// ops.action.requested.v1 / ops.action.completed.v1
// ---------------------------------------------------------------------------

const (
	TopicOpsActionRequested = "ops.action.requested.v1"
	TopicOpsActionCompleted = "ops.action.completed.v1"
)

// Action kinds (Ops Spec §5 class-B downstream actions).
const (
	OpsActionChargeback         = "chargeback"
	OpsActionCardBlock          = "card_block"
	OpsActionNEFTTrace          = "neft_trace"
	OpsActionLoanReview         = "loan_review"
	OpsActionDepositReview      = "deposit_review"
	OpsActionTechInvestigation  = "tech_investigation"
	OpsActionBranchFollowup     = "branch_followup"
)

// OpsActionRequestedPayload mirrors ops.action.requested.v1.
type OpsActionRequestedPayload struct {
	ActionID       string         `json:"action_id"`
	TicketID       string         `json:"ticket_id"`
	TicketNo       string         `json:"ticket_no"`
	CustomerID     *string        `json:"customer_id,omitempty"`
	Kind           string         `json:"kind"`
	RequestPayload map[string]any `json:"request_payload,omitempty"`
	RequestedBy    string         `json:"requested_by"`
	Priority       *string        `json:"priority,omitempty"`
}

// OpsActionCompletedPayload mirrors ops.action.completed.v1.
type OpsActionCompletedPayload struct {
	ActionID      string         `json:"action_id"`
	TicketID      string         `json:"ticket_id"`
	TicketNo      string         `json:"ticket_no,omitempty"`
	Kind          string         `json:"kind"`
	Outcome       string         `json:"outcome"` // completed | failed | cancelled
	ResultPayload map[string]any `json:"result_payload,omitempty"`
	FailedReason  *string        `json:"failed_reason,omitempty"`
	ProcessedBy   string         `json:"processed_by"`
	DurationMs    *int64         `json:"duration_ms,omitempty"`
}

// Action outcomes used by ops-actioner and consumers.
const (
	OpsOutcomeCompleted = "completed"
	OpsOutcomeFailed    = "failed"
	OpsOutcomeCancelled = "cancelled"
)

// ---------------------------------------------------------------------------
// replies.ready.v1  (consumed by notification-dispatcher)
// ---------------------------------------------------------------------------

const TopicRepliesReady = "replies.ready.v1"

// RepliesReadyPayload mirrors contracts/kafka/replies.ready.v1.schema.json.
// The dispatcher only reads the fields it needs to send + persist; the rest
// (citations, agent_trace, tokens_used) are produced by ai-service and already
// persisted at draft time, so they're elided here.
type RepliesReadyPayload struct {
	TicketID              string             `json:"ticket_id"`
	DraftID               string             `json:"draft_id"`
	Channel               string             `json:"channel"`
	Recipient             RepliesRecipient   `json:"recipient"`
	Language              string             `json:"language"`
	Subject               *string            `json:"subject,omitempty"`
	Body                  string             `json:"body"`
	Confidence            float64            `json:"confidence"`
	AutoSend              bool               `json:"auto_send"`
	AutoSendThresholdUsed *float64           `json:"auto_send_threshold_used,omitempty"`
	ModelFingerprint      ModelFingerprint   `json:"model_fingerprint"`
}

// RepliesRecipient lists every destination identifier the contract may carry.
// At least one MUST be set matching the channel, but the dispatcher tolerates
// an empty recipient (e.g. when the drafter omits it) by looking it up from
// the customer's identities table.
type RepliesRecipient struct {
	Phone             *string `json:"phone,omitempty"`
	Email             *string `json:"email,omitempty"`
	WhatsAppNumber    *string `json:"whatsapp_number,omitempty"`
	TwitterHandle     *string `json:"twitter_handle,omitempty"`
	RBICMSComplaintID *string `json:"rbi_cms_complaint_id,omitempty"`
	PostalAddress     *string `json:"postal_address,omitempty"`
	TelegramChatID    *string `json:"telegram_chat_id,omitempty"`
}

// ---------------------------------------------------------------------------
// conversation.reply.ready.v1  (produced by ticket-svc — ticketless replies)
// ---------------------------------------------------------------------------

const TopicConversationReplyReady = "conversation.reply.ready.v1"

// ConversationReplyReadyPayload mirrors
// contracts/kafka/conversation.reply.ready.v1.schema.json. A ticketless reply
// (chit-chat ack, request deflect, OTP prompt, balance) on a conversation: the
// dispatcher resolves the recipient from the customer's identities and records
// the outbound channel_touch on the conversation (no ticket, no draft row).
type ConversationReplyReadyPayload struct {
	ConversationID   string  `json:"conversation_id"`
	CustomerID       string  `json:"customer_id"`
	Channel          string  `json:"channel"`
	ExternalThreadID *string `json:"external_thread_id,omitempty"`
	Subject          *string `json:"subject,omitempty"`
	Body             string  `json:"body"`
	Language         string  `json:"language"`
	Tag              string  `json:"tag"`
}

// ---------------------------------------------------------------------------
// replies.sent.v1  (produced by notification-dispatcher)
// ---------------------------------------------------------------------------

const TopicRepliesSent = "replies.sent.v1"

// RepliesSentPayload mirrors contracts/kafka/replies.sent.v1.schema.json.
type RepliesSentPayload struct {
	TicketID          string  `json:"ticket_id"`
	DraftID           string  `json:"draft_id"`
	OutboundMessageID string  `json:"outbound_message_id"`
	Channel           string  `json:"channel"`
	ExternalMessageID *string `json:"external_message_id,omitempty"`
	IdempotencyKey    string  `json:"idempotency_key"`
	SentBy            string  `json:"sent_by"`     // user_id UUID or "system"
	AutoSent          bool    `json:"auto_sent"`
	DeliveryStatus    string  `json:"delivery_status"` // queued | sent | delivered | read | failed
	ErrorCode         *string `json:"error_code,omitempty"`
	ErrorMessage      *string `json:"error_message,omitempty"`
}

// Delivery statuses used by replies.sent.v1 producers.
const (
	DeliveryStatusQueued    = "queued"
	DeliveryStatusSent      = "sent"
	DeliveryStatusDelivered = "delivered"
	DeliveryStatusRead      = "read"
	DeliveryStatusFailed    = "failed"
)

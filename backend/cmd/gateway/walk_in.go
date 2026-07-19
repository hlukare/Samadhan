package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
	"samadhan/backend/internal/storage"
)

// walkInRequestIn is the body the dashboard sends. The recorded_by field
// is INJECTED server-side from the JWT subject — clients cannot impersonate
// another agent.
type walkInRequestIn struct {
	Customer struct {
		Phone         string `json:"phone,omitempty"`
		Email         string `json:"email,omitempty"`
		AccountNumber string `json:"account_number,omitempty"`
		Name          string `json:"name,omitempty"`
	} `json:"customer"`
	ComplaintText string                       `json:"complaint_text"`
	Language      string                       `json:"language,omitempty"`
	BranchCode    string                       `json:"branch_code,omitempty"`
	Attachments   []walkInAttachmentRefRequest `json:"attachments,omitempty"`
}

// walkInAttachmentRefRequest is the dashboard's reference to a pre-staged
// blob. The gateway forwards it verbatim to ingestion-branch where the
// promotion + policy gate runs.
type walkInAttachmentRefRequest struct {
	AttachmentRef string `json:"attachment_ref"`
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type"`
}

// handleWalkInIntake fronts the ingestion-branch service. Auth: agent /
// supervisor / compliance (any staff). We strip and re-inject `recorded_by`
// so the audit trail can't be forged.
func handleWalkInIntake(pool *pgxpool.Pool, branchURL string) http.HandlerFunc {
	httpClient := &http.Client{Timeout: 10 * time.Second}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}

		// 64KB is fine for the JSON body — attachments arrive via the
		// dedicated multipart route below, not this JSON.
		raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		var body walkInRequestIn
		if err := json.Unmarshal(raw, &body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if strings.TrimSpace(body.ComplaintText) == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_complaint_text", "")
			return
		}
		if body.Customer.Phone == "" && body.Customer.Email == "" && body.Customer.AccountNumber == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_customer_identity", "")
			return
		}

		// Forward to ingestion-branch with recorded_by stamped from the JWT.
		forward := map[string]any{
			"customer":       body.Customer,
			"complaint_text": body.ComplaintText,
			"language":       body.Language,
			"branch_code":    body.BranchCode,
			"recorded_by":    resolveActorUserID(ctx, pool, user),
			"attachments":    body.Attachments,
		}
		payload, err := json.Marshal(forward)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("marshal walk-in")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, branchURL, bytes.NewReader(payload))
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("build branch request")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		hreq.Header.Set("Content-Type", "application/json")
		if tid := httpx.TraceIDFromContext(ctx); tid != "" {
			hreq.Header.Set("X-Request-Id", tid)
		}

		hres, err := httpClient.Do(hreq)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("branch adapter unreachable")
			httpx.WriteError(w, http.StatusBadGateway, "branch_unreachable", "")
			return
		}
		defer hres.Body.Close()
		respBody, _ := io.ReadAll(hres.Body)

		log.FromContext(ctx).Info().
			Int("status", hres.StatusCode).
			Str("recorded_by", user.Username).
			Msg("walk-in proxied")

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(hres.StatusCode)
		_, _ = w.Write(respBody)
	}
}

// handleWalkInAttachment accepts a single multipart file upload from the
// dashboard, streams it into MinIO under attachments/_staging/<uuid>, and
// returns an opaque attachment_ref the caller passes back on the intake
// JSON. The 24h MinIO lifecycle rule reaps any ref that never gets promoted.
//
// Why upload-then-commit instead of inline base64 in the intake JSON: file
// streams via the browser scale to the P1c (audio) and P1d (scanned PDF)
// sizes (~30-50 MB) without bumping JSON body caps. Auth is the same
// staff-role gate as /v1/walk-in/intake.
func handleWalkInAttachment(pool *pgxpool.Pool, store *storage.Client, maxBytes int64) http.HandlerFunc {
	if maxBytes <= 0 {
		maxBytes = 10 << 20 // 10 MB matches ATTACHMENT_MAX_BYTES default
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		if store == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "storage_unavailable", "")
			return
		}

		// MaxBytesReader trips when the *body* exceeds the cap. The
		// multipart parser reads through it so the per-file cap is enforced
		// at the wire even though we only accept one file part.
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1<<10)
		if err := r.ParseMultipartForm(maxBytes); err != nil {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "")
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "missing_file_part", "")
			return
		}
		defer file.Close()
		if header.Size > maxBytes {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "")
			return
		}
		// Trust the multipart Content-Type when the client sets it; the
		// branch ingestion service will MIME-sniff before final acceptance.
		contentType := strings.TrimSpace(header.Header.Get("Content-Type"))
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		ref := uuid.NewString()
		key := "attachments/_staging/" + ref
		if err := store.Put(ctx, key, file, header.Size, storage.PutOptions{
			ContentType:  contentType,
			UserMetadata: map[string]string{"Channel": "branch", "Uploader": resolveActorUserID(ctx, pool, user)},
		}); err != nil {
			log.FromContext(ctx).Error().Err(err).Str("key", key).Msg("staging put failed")
			httpx.WriteError(w, http.StatusBadGateway, "storage_write_failed", "")
			return
		}

		log.FromContext(ctx).Info().
			Str("attachment_ref", ref).
			Str("content_type", contentType).
			Int64("size_bytes", header.Size).
			Str("uploader", user.Username).
			Msg("walk-in attachment staged")

		httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
			"attachment_ref": ref,
			"filename":       sanitiseUploadFilename(header.Filename),
			"content_type":   contentType,
			"size_bytes":     header.Size,
		})
	}
}

// sanitiseUploadFilename strips any path prefix and caps the length so a
// malicious filename can't smuggle path separators into downstream logs.
func sanitiseUploadFilename(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

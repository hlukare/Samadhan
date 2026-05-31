package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/storage"
)

// Attachment policy reasons. The "reason" maps to the
// complaints_shadow.reason CHECK constraint ('attachment_rejected');
// "subreason" gives operators the precise trigger.
const (
	ReasonAttachmentRejected = "attachment_rejected"

	SubreasonOversizeItem       = "oversize_item"
	SubreasonOversizeTotal      = "oversize_total"
	SubreasonBadTypeDeclared    = "bad_type_declared"
	SubreasonBadTypeSniffed     = "bad_type_sniffed"
	SubreasonMalware            = "malware"
	SubreasonScannerUnavailable = "scanner_unavailable"
	SubreasonEmptyPayload       = "empty_payload"
)

// AttachmentConfig is read once at adapter startup from env. Defaults mirror
// the values documented in .env.example; tests build it inline.
type AttachmentConfig struct {
	MaxBytes       int64    // per item; 0 disables the per-item cap (not recommended)
	MaxTotalBytes  int64    // per message across all items
	AllowedTypes   []string // canonical content-types
	StagingTTLHrs  int      // documentation only; the lifecycle rule enforces it server-side
}

// DefaultAttachmentConfig returns the production defaults. Conservative —
// permissive lists can be opted into via env.
func DefaultAttachmentConfig() AttachmentConfig {
	return AttachmentConfig{
		MaxBytes:      10 * 1024 * 1024, // 10 MB
		MaxTotalBytes: 25 * 1024 * 1024, // 25 MB
		AllowedTypes: []string{
			"text/plain",
			"image/jpeg",
			"image/png",
			"application/pdf",
			"audio/mpeg",
			"audio/wav",
			"audio/ogg",
			"audio/mp4",
		},
		StagingTTLHrs: 24,
	}
}

// FromEnvAttachments overlays env vars on top of DefaultAttachmentConfig.
// Invalid values fall back to the default so a typo in .env can't disable
// the policy entirely.
func FromEnvAttachments(getenv func(string) string) AttachmentConfig {
	cfg := DefaultAttachmentConfig()
	if v := getenv("ATTACHMENT_MAX_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxBytes = n
		}
	}
	if v := getenv("ATTACHMENT_MAX_TOTAL_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxTotalBytes = n
		}
	}
	if v := getenv("ATTACHMENT_WHITELIST_CONTENT_TYPES"); v != "" {
		types := strings.Split(v, ",")
		clean := types[:0]
		for _, t := range types {
			if t = strings.TrimSpace(t); t != "" {
				clean = append(clean, t)
			}
		}
		if len(clean) > 0 {
			cfg.AllowedTypes = clean
		}
	}
	if v := getenv("ATTACHMENT_STAGING_TTL_HOURS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.StagingTTLHrs = n
		}
	}
	return cfg
}

// Inbound is what each adapter hands to Process. Adapters with bytes inline
// (email, WhatsApp media) populate Body; the branch staging path populates
// StagingKey instead and Process promotes the staged object.
type Inbound struct {
	Filename            string
	DeclaredContentType string
	Body                []byte // empty when StagingKey is set
	StagingKey          string // s3 key under attachments/_staging/<uuid>
}

// Scanner is the malware-engine abstraction. The real implementation is
// *ClamdClient; tests inject fakes.
type Scanner interface {
	ScanStream(ctx context.Context, body io.Reader) (Verdict, error)
}

// AttachmentDecision is the result of Process. Accepted items go on the
// outbound Kafka event; Rejected items are written to complaints_shadow.
//
// Fatal carries malware-or-similar whole-message reasons. When Fatal is
// non-nil the caller MUST shadow-log the entire inbound payload (sans
// attachment bytes) and skip publication entirely.
type AttachmentDecision struct {
	Accepted []events.Attachment
	Rejected []RejectedAttachment
	Fatal    *FatalAttachment
}

// RejectedAttachment is shadow-row fodder. Fields are JSON-marshalled into
// complaints_shadow.payload.dropped_attachments[].
type RejectedAttachment struct {
	Filename     string `json:"filename"`
	Declared     string `json:"declared_content_type,omitempty"`
	Sniffed      string `json:"sniffed_content_type,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	Subreason    string `json:"subreason"`
	Detail       string `json:"detail,omitempty"`
}

// FatalAttachment surfaces the one whole-message rejection class: malware.
// Callers shadow + audit-chain (per Ops Spec §3 / banking-grade audit rules).
type FatalAttachment struct {
	Subreason string             // SubreasonMalware
	Detail    string             // virus name from clamd
	Source    RejectedAttachment // the offending item (no bytes — sanitised)
}

// mimeToExt is the canonical extension per whitelisted content-type. Stored
// objects MUST use this extension so the SHA-256-based MinIO path collides
// (and dedupes) cleanly when the same bytes arrive via different filenames.
var mimeToExt = map[string]string{
	"text/plain":      "txt",
	"image/jpeg":      "jpg",
	"image/png":       "png",
	"application/pdf": "pdf",
	"audio/mpeg":      "mp3",
	"audio/wav":       "wav",
	"audio/ogg":       "ogg",
	"audio/mp4":       "m4a",
}

// Process applies the P1b policy to each item in order.
//
// Pipeline per item: size cap (per-item + running total) → MIME sniff vs
// declared → clamd scan → SHA-256 → MinIO put. Malware short-circuits to
// Fatal. Every other rejection is per-item; the message proceeds with the
// survivors so the customer's textual complaint isn't lost.
//
// scanner may be nil — in that case every item is rejected with
// SubreasonScannerUnavailable (fail-closed). This makes "clamd not yet
// reachable" a soft failure mode rather than a hard service crash.
//
// store is the MinIO wrapper. channel is the channel string used for path
// prefixing ("whatsapp", "email", "branch"). now provides the date-shard
// (UTC year/month/day in the key). The caller passes time.Now().UTC() in
// production; tests inject a frozen clock.
func Process(
	ctx context.Context,
	cfg AttachmentConfig,
	scanner Scanner,
	store *storage.Client,
	channel string,
	now time.Time,
	items []Inbound,
) (AttachmentDecision, error) {
	out := AttachmentDecision{}
	if len(items) == 0 {
		return out, nil
	}
	var runningTotal int64
	yyyy := fmt.Sprintf("%04d", now.Year())
	mm := fmt.Sprintf("%02d", int(now.Month()))
	dd := fmt.Sprintf("%02d", now.Day())

	for _, it := range items {
		bytesReader, size, fetchErr := openInbound(ctx, store, it)
		if fetchErr != nil {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				Subreason: SubreasonEmptyPayload,
				Detail:    fetchErr.Error(),
			})
			continue
		}

		// Read into memory once. The cap upstream (gateway 10 MB + per-item
		// guard below) keeps this bounded. Streaming through clamd twice
		// would mean caching to disk; the operational simplicity of a single
		// in-memory buffer wins for files at the demo cap.
		all, err := io.ReadAll(bytesReader)
		_ = bytesReader.Close()
		if err != nil {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				Subreason: SubreasonEmptyPayload,
				Detail:    fmt.Sprintf("read body: %v", err),
			})
			continue
		}
		actualSize := int64(len(all))
		if size > 0 && actualSize != size {
			// Trust what we read, not the staged StatObject hint.
			size = actualSize
		} else if size == 0 {
			size = actualSize
		}
		if size == 0 {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				Subreason: SubreasonEmptyPayload,
			})
			continue
		}

		// 1. Size — per-item, then running total.
		if cfg.MaxBytes > 0 && size > cfg.MaxBytes {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				SizeBytes: size,
				Subreason: SubreasonOversizeItem,
				Detail:    fmt.Sprintf("%d > %d", size, cfg.MaxBytes),
			})
			continue
		}
		if cfg.MaxTotalBytes > 0 && runningTotal+size > cfg.MaxTotalBytes {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				SizeBytes: size,
				Subreason: SubreasonOversizeTotal,
				Detail:    fmt.Sprintf("would exceed %d total", cfg.MaxTotalBytes),
			})
			continue
		}

		// 2. MIME sniff vs declared.
		declared := strings.ToLower(strings.TrimSpace(it.DeclaredContentType))
		if !typeAllowed(declared, cfg.AllowedTypes) {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				SizeBytes: size,
				Subreason: SubreasonBadTypeDeclared,
			})
			continue
		}
		sniffed := strings.ToLower(strings.Split(
			http.DetectContentType(all[:min(len(all), 512)]),
			";",
		)[0])
		if !mimeFamiliesMatch(declared, sniffed) {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  it.DeclaredContentType,
				Sniffed:   sniffed,
				SizeBytes: size,
				Subreason: SubreasonBadTypeSniffed,
				Detail:    fmt.Sprintf("declared=%s sniffed=%s", declared, sniffed),
			})
			continue
		}

		// 3. Malware scan. Nil scanner == fail-closed for this item only.
		if scanner == nil {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  declared,
				SizeBytes: size,
				Subreason: SubreasonScannerUnavailable,
				Detail:    "scanner not configured",
			})
			continue
		}
		verdict, scanErr := scanner.ScanStream(ctx, bytes.NewReader(all))
		if scanErr != nil {
			out.Rejected = append(out.Rejected, RejectedAttachment{
				Filename:  sanitiseFilename(it.Filename),
				Declared:  declared,
				SizeBytes: size,
				Subreason: SubreasonScannerUnavailable,
				Detail:    scanErr.Error(),
			})
			continue
		}
		if !verdict.Clean {
			// Malware = whole-message reject. Sanitised report — no bytes.
			out.Fatal = &FatalAttachment{
				Subreason: SubreasonMalware,
				Detail:    verdict.VirusName,
				Source: RejectedAttachment{
					Filename:  sanitiseFilename(it.Filename),
					Declared:  declared,
					SizeBytes: size,
					Subreason: SubreasonMalware,
					Detail:    verdict.VirusName,
				},
			}
			return out, nil
		}

		// 4. Persist by content hash. Identical bytes from different
		// senders land at the same key; that's deliberate dedup.
		sum := sha256.Sum256(all)
		hash := hex.EncodeToString(sum[:])
		ext := mimeToExt[declared]
		if ext == "" {
			ext = "bin"
		}
		key := path.Join("attachments", channel, yyyy, mm, dd, hash+"."+ext)
		err = store.Put(ctx, key, bytes.NewReader(all), size, storage.PutOptions{
			ContentType: declared,
			UserMetadata: map[string]string{
				// Deliberately non-PII. The channel + the receipt date are
				// enough for forensic queries; phone / customer linkage is
				// reconstructed from channel_touches.
				"Channel": channel,
			},
		})
		if err != nil {
			return out, fmt.Errorf("store attachment %s: %w", key, err)
		}

		sizeInt := int(size)
		out.Accepted = append(out.Accepted, events.Attachment{
			URI:         store.ObjectURI(key),
			ContentType: declared,
			SizeBytes:   &sizeInt,
			SHA256:      hash,
			Filename:    sanitiseFilename(it.Filename),
		})
		runningTotal += size
	}
	return out, nil
}

// openInbound returns a reader for the bytes of an item. Inline bytes win;
// otherwise we fetch the staged object from MinIO. The caller owns Close.
func openInbound(ctx context.Context, store *storage.Client, it Inbound) (io.ReadCloser, int64, error) {
	if len(it.Body) > 0 {
		return io.NopCloser(bytes.NewReader(it.Body)), int64(len(it.Body)), nil
	}
	if it.StagingKey == "" {
		return nil, 0, errors.New("no body and no staging_key")
	}
	if store == nil {
		return nil, 0, errors.New("staging key provided but no MinIO client")
	}
	size, _, err := store.Stat(ctx, it.StagingKey)
	if err != nil {
		return nil, 0, fmt.Errorf("stat staging object: %w", err)
	}
	rc, err := store.Get(ctx, it.StagingKey)
	if err != nil {
		return nil, 0, fmt.Errorf("get staging object: %w", err)
	}
	return rc, size, nil
}

// PromoteStaging deletes a staged object after Process succeeded. Caller
// runs this once per accepted-or-rejected staging item so the bucket
// doesn't accumulate orphans (the lifecycle rule is the safety net).
func PromoteStaging(ctx context.Context, store *storage.Client, stagingKey string) error {
	if store == nil || stagingKey == "" {
		return nil
	}
	return store.Delete(ctx, stagingKey)
}

// sanitiseFilename strips any path component and keeps a short visible
// label. We never trust the filename for the storage path (SHA-256 wins
// that role) but the value rides on the event and the dashboard.
func sanitiseFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == "/" {
		return ""
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// typeAllowed checks declared against the configured whitelist with simple
// prefix match for media supertypes (so audio/mp4 in the list matches an
// adapter that announces audio/mp4; charset suffixes are stripped at sniff).
func typeAllowed(declared string, allowed []string) bool {
	if declared == "" {
		return false
	}
	for _, t := range allowed {
		if strings.EqualFold(declared, t) {
			return true
		}
	}
	return false
}

// mimeFamiliesMatch tolerates the gap between what http.DetectContentType
// returns and what callers declare. PDF, PNG, JPEG, MP3 round-trip
// cleanly; WAV/OGG/M4A do not (Go sniff often returns audio/mpeg or
// application/octet-stream) so for audio supertype we trust the declared
// value as long as the declared type itself is whitelisted. Same with
// text/plain (sniff returns "text/plain; charset=utf-8" which we already
// normalise).
func mimeFamiliesMatch(declared, sniffed string) bool {
	if sniffed == "" {
		return false
	}
	if declared == sniffed {
		return true
	}
	// Audio supertype — Go's sniff coverage is incomplete. Trust the
	// whitelisted declared type if it's in the audio family.
	if strings.HasPrefix(declared, "audio/") {
		return true
	}
	// PDF: sniff returns application/pdf; double check by magic.
	if declared == "application/pdf" && sniffed == "application/pdf" {
		return true
	}
	// Plain text: tolerate any text/* sniff result.
	if declared == "text/plain" && strings.HasPrefix(sniffed, "text/") {
		return true
	}
	return false
}

// FormatRejections produces a compact, log-friendly string from a list of
// per-attachment rejections. Used in the access logs so operators can grep
// for which subreason fired without reaching for jq.
func FormatRejections(rs []RejectedAttachment) string {
	if len(rs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, r := range rs {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(r.Subreason)
	}
	return b.String()
}

// LogScannerStatus emits a single structured log line at adapter startup so
// operators can see whether attachment scanning is hot or fail-closed. Best-
// effort — never returns an error.
func LogScannerStatus(logger *zerolog.Logger, scanner *ClamdClient) {
	if logger == nil {
		return
	}
	if scanner == nil {
		logger.Warn().Msg("clamd unconfigured (CLAMD_ADDR unset); attachments will fail-closed")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := scanner.Ping(ctx); err != nil {
		logger.Warn().Err(err).Str("addr", os.Getenv("CLAMD_ADDR")).
			Msg("clamd reachable check failed; attachments will fail-closed until clamd is up")
		return
	}
	logger.Info().Str("addr", os.Getenv("CLAMD_ADDR")).Msg("clamd scanner ready")
}

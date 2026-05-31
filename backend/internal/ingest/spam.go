package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Spam-policy decision categories. These map onto the
// complaints_shadow.reason CHECK constraint ('rate_capped','auto_reply')
// plus a free-form `subreason` we stash in the shadow payload so operators
// can tell "header signalled OOO" from "body matched auto-reply regex".
const (
	ReasonAllowed       = ""
	ReasonRateCapped    = "rate_capped"
	ReasonAutoReply     = "auto_reply"
	SubreasonHeader     = "auto_reply_header"
	SubreasonRegex      = "auto_reply_regex"
	SubreasonBurst      = "burst_window"
	SubreasonSustained  = "sustained_window"
)

// SpamConfig is read from env in FromEnvSpam. Sensible defaults match Ops
// Spec §11.2 backpressure: 5/minute burst, 100/hour sustained.
type SpamConfig struct {
	BurstLimit         int           // messages allowed in BurstWindow
	BurstWindow        time.Duration // e.g. 60s
	SustainedLimit     int           // messages allowed in SustainedWindow
	SustainedWindow    time.Duration // e.g. 1h
	AutoReplyHeaderOn  bool          // RFC 3834 header check (email)
	AutoReplyRegexOn   bool          // body regex pack (email + twitter_dm)
}

// DefaultSpamConfig returns the production defaults.
func DefaultSpamConfig() SpamConfig {
	return SpamConfig{
		BurstLimit:        5,
		BurstWindow:       60 * time.Second,
		SustainedLimit:    100,
		SustainedWindow:   1 * time.Hour,
		AutoReplyHeaderOn: true,
		AutoReplyRegexOn:  true,
	}
}

// FromEnvSpam overlays env vars on top of DefaultSpamConfig. Unset / invalid
// values fall back to the default.
func FromEnvSpam(getenv func(string) string) SpamConfig {
	cfg := DefaultSpamConfig()
	if v := getenv("SPAM_BURST_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.BurstLimit = n
		}
	}
	if v := getenv("SPAM_BURST_WINDOW_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.BurstWindow = time.Duration(n) * time.Second
		}
	}
	if v := getenv("SPAM_SUSTAINED_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.SustainedLimit = n
		}
	}
	if v := getenv("SPAM_SUSTAINED_WINDOW_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.SustainedWindow = time.Duration(n) * time.Second
		}
	}
	return cfg
}

// NewRedisClient parses REDIS_URL and returns a connected client. Caller
// closes via defer. Returns nil + error if the URL is missing or invalid;
// adapters fall back to "spam check disabled" on nil (fail-open).
func NewRedisClient(url string) (*redis.Client, error) {
	if url == "" {
		return nil, errors.New("REDIS_URL not set")
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	return redis.NewClient(opt), nil
}

// SpamInput carries the per-message inputs to CheckSpamPolicy.
type SpamInput struct {
	Channel   string // "whatsapp" / "email" / "twitter_dm" / ...
	SenderKey string // wa_id, normalised email, twitter user_id, ...
	Body      string // raw text we'll regex-match for auto-reply
	// Email-only: typed header (RFC 3834 Auto-Submitted, Precedence, etc).
	// Adapters that don't have one pass "".
	AutoSubmittedHeader string
}

// Decision is the result of CheckSpamPolicy. When Allow is false, Reason
// matches a complaints_shadow.reason value and Subreason gives the precise
// trigger for operator triage.
type Decision struct {
	Allow     bool
	Reason    string // "" if allowed; else "rate_capped" | "auto_reply"
	Subreason string // free-form refinement, e.g. "burst_window"
	Detail    string // human-readable; logged + stashed in shadow payload
}

// allowedDecision is the singleton "go ahead" result.
var allowedDecision = Decision{Allow: true}

// Trusted channels skip the spam check entirely. Branch is staff-driven;
// RBI CMS is the regulator's pipe.
var trustedChannels = map[string]struct{}{
	"branch":  {},
	"rbi_cms": {},
}

// CheckSpamPolicy enforces:
//
//  1. Trusted-channel skip — always allow for branch / rbi_cms.
//  2. Auto-reply detection (email + twitter_dm only). Header signal first
//     (deterministic per RFC 3834), then regex on body. Skipped for
//     channels where auto-reply isn't a real concept.
//  3. Rate-cap via Redis token buckets at burst + sustained windows.
//
// A nil rds disables the rate-cap path entirely (auto-reply still runs).
// The function fail-opens on Redis errors so a flaky Redis can't take
// the ingest path down.
func CheckSpamPolicy(
	ctx context.Context,
	rds *redis.Client,
	cfg SpamConfig,
	in SpamInput,
) Decision {
	if _, trusted := trustedChannels[in.Channel]; trusted {
		return allowedDecision
	}

	// 2. Auto-reply gate (email + twitter_dm).
	if in.Channel == "email" || in.Channel == "twitter_dm" {
		if d := autoReplyCheck(cfg, in); !d.Allow {
			return d
		}
	}

	// 3. Rate cap. Fail-open if Redis is unconfigured / unreachable.
	if rds == nil || in.SenderKey == "" {
		return allowedDecision
	}
	return rateLimitCheck(ctx, rds, cfg, in)
}

// autoReplyCheck implements the header-first / regex-second precedence.
// Returns an allowedDecision when both signals are clear.
func autoReplyCheck(cfg SpamConfig, in SpamInput) Decision {
	if cfg.AutoReplyHeaderOn {
		if v := strings.ToLower(strings.TrimSpace(in.AutoSubmittedHeader)); v != "" && v != "no" {
			// RFC 3834: any value other than "no" indicates auto-reply.
			return Decision{
				Allow:     false,
				Reason:    ReasonAutoReply,
				Subreason: SubreasonHeader,
				Detail:    "Auto-Submitted=" + v,
			}
		}
	}
	if cfg.AutoReplyRegexOn {
		if match := matchAutoReplyRegex(in.Body); match != "" {
			return Decision{
				Allow:     false,
				Reason:    ReasonAutoReply,
				Subreason: SubreasonRegex,
				Detail:    "matched=" + match,
			}
		}
	}
	return allowedDecision
}

// rateLimitCheck enforces the two-tier Redis token bucket. Each window
// uses INCR + EXPIRE on a counter keyed by (channel, senderKey, windowID).
// Bucket IDs are time-truncated so all writers in the same second / hour
// land on the same key — no per-process drift.
func rateLimitCheck(
	ctx context.Context,
	rds *redis.Client,
	cfg SpamConfig,
	in SpamInput,
) Decision {
	now := time.Now().UTC()

	burstKey := fmt.Sprintf(
		"spam:%s:%s:burst:%d",
		in.Channel, in.SenderKey,
		now.Truncate(cfg.BurstWindow).Unix(),
	)
	if over, err := bumpAndCheck(ctx, rds, burstKey, cfg.BurstWindow, cfg.BurstLimit); err == nil && over {
		return Decision{
			Allow:     false,
			Reason:    ReasonRateCapped,
			Subreason: SubreasonBurst,
			Detail: fmt.Sprintf(
				"%d msgs in %s window",
				cfg.BurstLimit, cfg.BurstWindow,
			),
		}
	}

	sustainedKey := fmt.Sprintf(
		"spam:%s:%s:sustained:%d",
		in.Channel, in.SenderKey,
		now.Truncate(cfg.SustainedWindow).Unix(),
	)
	if over, err := bumpAndCheck(ctx, rds, sustainedKey, cfg.SustainedWindow, cfg.SustainedLimit); err == nil && over {
		return Decision{
			Allow:     false,
			Reason:    ReasonRateCapped,
			Subreason: SubreasonSustained,
			Detail: fmt.Sprintf(
				"%d msgs in %s window",
				cfg.SustainedLimit, cfg.SustainedWindow,
			),
		}
	}
	return allowedDecision
}

// bumpAndCheck INCRs the counter, sets EXPIRE on first increment, and
// returns true when the bucket is now over capacity. On Redis error it
// returns false + the error so the caller fail-opens.
func bumpAndCheck(
	ctx context.Context,
	rds *redis.Client,
	key string,
	window time.Duration,
	limit int,
) (bool, error) {
	n, err := rds.Incr(ctx, key).Result()
	if err != nil {
		return false, err
	}
	if n == 1 {
		// First write in this window — set the TTL. Best-effort; if it
		// fails the key still expires through Redis's maxmemory policy.
		_ = rds.Expire(ctx, key, window).Err()
	}
	return n > int64(limit), nil
}

// autoReplyPatterns is a tiny pack — every match is high-confidence so we
// stay conservative about false positives. Patterns are pre-compiled and
// matched case-insensitively against the body.
var autoReplyPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bout\s+of\s+office\b`),
	regexp.MustCompile(`(?i)\bauto[-\s]?reply\b`),
	regexp.MustCompile(`(?i)\bautomatic\s+reply\b`),
	regexp.MustCompile(`(?i)\bcurrently\s+away\b`),
	regexp.MustCompile(`(?i)\bvacation\s+(?:auto-?reply|response|message)\b`),
	regexp.MustCompile(`(?i)\bdo\s+not\s+reply\s+to\s+this\b`),
}

func matchAutoReplyRegex(body string) string {
	for _, re := range autoReplyPatterns {
		if loc := re.FindStringIndex(body); loc != nil {
			return strings.ToLower(body[loc[0]:loc[1]])
		}
	}
	return ""
}

// NormaliseEmailSender lowercases the address portion of a From header
// (handling "Alice <alice@example.com>" forms) so the rate bucket keys
// don't drift on capitalisation. Returns the raw input if parsing fails.
func NormaliseEmailSender(from string) string {
	addr, err := mail.ParseAddress(strings.TrimSpace(from))
	if err != nil || addr.Address == "" {
		return strings.ToLower(strings.TrimSpace(from))
	}
	return strings.ToLower(addr.Address)
}

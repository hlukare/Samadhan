package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Slice 3 (design §5): the OTP/knowledge challenge state machine for
// authenticated balance-fetch. Pure DB + hashing — no LLM. The handler drives
// it; this file owns issue / verify / advance / bind and the mock_accounts read.

const (
	maxOTPAttempts = 3
	otpTTL         = 5 * time.Minute  // code validity
	verifiedTTL    = 15 * time.Minute // VERIFIED reuse window (tickets.verified_until)
)

// hashOTP — we store a hash, never the plaintext code (design §6).
func hashOTP(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// genOTP returns a fresh 6-digit code (crypto/rand).
func genOTP() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "000000" // crypto/rand failing is fatal-rare; fail to a fixed code over panicking
	}
	return fmt.Sprintf("%06d", n.Int64())
}

type acct struct {
	cif          string
	account      string
	balancePaise int64
	atype        string
	status       string
}

// masked renders the account as …1234 for customer-facing copy (design §6).
func (a acct) masked() string {
	if len(a.account) <= 4 {
		return a.account
	}
	return "…" + a.account[len(a.account)-4:]
}

type authChallenge struct {
	id             uuid.UUID
	conversationID uuid.UUID
	channel        string
	candidateCIFs  []string
	stage          string
	attempts       int
	purpose        string     // 'balance' (default) | 'status'
	ticketID       *uuid.UUID // status flow: the specific ticket the customer quoted, else nil = all active
}

// issueChallenge inserts a pending OTP challenge (one live per conversation,
// enforced by the partial unique index). Returns the challenge id. purpose is
// 'balance' or 'status'; ticketID is set only for a status check scoped to one
// quoted ticket (nil = list all the customer's active tickets on verify).
func issueChallenge(ctx context.Context, pool *pgxpool.Pool, conversationID uuid.UUID, channel string, cifs []string, code string, expiresAt time.Time, purpose string, ticketID *uuid.UUID) (uuid.UUID, error) {
	cifsJSON, err := json.Marshal(cifs)
	if err != nil {
		return uuid.Nil, fmt.Errorf("marshal cifs: %w", err)
	}
	var id uuid.UUID
	err = pool.QueryRow(ctx, `
		INSERT INTO auth_challenges (conversation_id, channel, otp_hash, candidate_cifs, expires_at, purpose, ticket_id)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)
		RETURNING id`,
		conversationID, channel, hashOTP(code), string(cifsJSON), expiresAt, purpose, ticketID,
	).Scan(&id)
	return id, err
}

// loadLiveChallenge returns the pending, unexpired challenge for a conversation,
// or nil. Used by the intake pre-check so an OTP reply is caught before it's
// treated as a new complaint.
func loadLiveChallenge(ctx context.Context, pool *pgxpool.Pool, conversationID uuid.UUID) (*authChallenge, error) {
	var ch authChallenge
	var cifsJSON []byte
	err := pool.QueryRow(ctx, `
		SELECT id, conversation_id, channel, candidate_cifs, stage, attempts, purpose, ticket_id
		  FROM auth_challenges
		 WHERE conversation_id = $1 AND status = 'pending' AND expires_at > NOW()`,
		conversationID,
	).Scan(&ch.id, &ch.conversationID, &ch.channel, &cifsJSON, &ch.stage, &ch.attempts, &ch.purpose, &ch.ticketID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cifsJSON, &ch.candidateCIFs)
	return &ch, nil
}

// candidateCIFsForCustomer returns every CIF reachable from the resolved
// customer's phone — i.e. all customers sharing that number (the multi-CIF case,
// once identities uniqueness is relaxed in 3b). Falls back to the customer's own
// CIF when there's no phone identity. Empty ⇒ not auth-eligible (stub/no CIF).
func candidateCIFsForCustomer(ctx context.Context, pool *pgxpool.Pool, customerID string) ([]string, error) {
	rows, err := pool.Query(ctx, `
		SELECT DISTINCT c.cif
		  FROM customers c
		  JOIN identities i ON i.customer_id = c.id
		 WHERE c.cif IS NOT NULL
		   AND i.type = 'phone'
		   AND i.value_bidx = (SELECT value_bidx FROM identities WHERE customer_id = $1::uuid AND type = 'phone' LIMIT 1)`,
		customerID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cifs []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cifs = append(cifs, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cifs) == 0 {
		var c *string
		if err := pool.QueryRow(ctx, `SELECT cif FROM customers WHERE id=$1::uuid`, customerID).Scan(&c); err == nil && c != nil && *c != "" {
			cifs = append(cifs, *c)
		}
	}
	return cifs, nil
}

// loadLiveChallengeByThread finds the pending, unexpired challenge for a
// channel + conversation handle — the intake pre-check's lookup (the inbound
// carries channel + external_thread_id, not a ticket id).
func loadLiveChallengeByThread(ctx context.Context, pool *pgxpool.Pool, channel, externalThreadID string) (*authChallenge, error) {
	if externalThreadID == "" {
		return nil, nil
	}
	var ch authChallenge
	var cifsJSON []byte
	err := pool.QueryRow(ctx, `
		SELECT a.id, a.conversation_id, a.channel, a.candidate_cifs, a.stage, a.attempts, a.purpose, a.ticket_id
		  FROM auth_challenges a
		  JOIN conversations c ON c.id = a.conversation_id
		 WHERE a.status = 'pending' AND a.expires_at > NOW()
		   AND a.channel = $1 AND c.external_thread_id = $2
		 ORDER BY a.created_at DESC
		 LIMIT 1`,
		channel, externalThreadID,
	).Scan(&ch.id, &ch.conversationID, &ch.channel, &cifsJSON, &ch.stage, &ch.attempts, &ch.purpose, &ch.ticketID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cifsJSON, &ch.candidateCIFs)
	return &ch, nil
}

// candidateAccounts lists the active accounts behind the candidate CIFs.
func candidateAccounts(ctx context.Context, pool *pgxpool.Pool, cifs []string) ([]acct, error) {
	if len(cifs) == 0 {
		return nil, nil
	}
	rows, err := pool.Query(ctx, `
		SELECT cif, account_number, balance_paise, account_type, status
		  FROM mock_accounts
		 WHERE cif = ANY($1) AND status = 'active'
		 ORDER BY account_number`,
		cifs,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []acct
	for rows.Next() {
		var a acct
		if err := rows.Scan(&a.cif, &a.account, &a.balancePaise, &a.atype, &a.status); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// submitOTP processes a code against the live challenge. Returns:
//
//	"verified" (+bound account) — correct code, exactly one candidate account
//	"advance"                   — correct code, >1 account → knowledge stage (last-4)
//	"retry"                     — wrong code, attempts remain
//	"failed"                    — wrong code (lockout) or no accounts to disclose
func submitOTP(ctx context.Context, pool *pgxpool.Pool, ch *authChallenge, code string) (string, *acct, error) {
	var storedHash string
	if err := pool.QueryRow(ctx, `SELECT otp_hash FROM auth_challenges WHERE id=$1`, ch.id).Scan(&storedHash); err != nil {
		return "", nil, fmt.Errorf("load otp_hash: %w", err)
	}
	if hashOTP(code) != storedHash {
		locked, err := recordMiss(ctx, pool, ch)
		if err != nil {
			return "", nil, err
		}
		if locked {
			return "failed", nil, nil
		}
		return "retry", nil, nil
	}

	accts, err := candidateAccounts(ctx, pool, ch.candidateCIFs)
	if err != nil {
		return "", nil, err
	}
	switch len(accts) {
	case 0:
		// Correct code but nothing to disclose — fail closed, no leakage.
		_, err = pool.Exec(ctx, `UPDATE auth_challenges SET status='failed', updated_at=NOW() WHERE id=$1`, ch.id)
		return "failed", nil, err
	case 1:
		a := accts[0]
		if err := markVerified(ctx, pool, ch.id, a); err != nil {
			return "", nil, err
		}
		return "verified", &a, nil
	default:
		_, err = pool.Exec(ctx, `UPDATE auth_challenges SET stage='knowledge', updated_at=NOW() WHERE id=$1`, ch.id)
		return "advance", nil, err
	}
}

// submitKnowledge matches the last-4 against the candidate accounts and binds
// to exactly one on success (design §3 multi-CIF/account). Returns ok=false on
// no match (attempt counted; locks out at the ceiling).
func submitKnowledge(ctx context.Context, pool *pgxpool.Pool, ch *authChallenge, last4 string) (acct, bool, error) {
	accts, err := candidateAccounts(ctx, pool, ch.candidateCIFs)
	if err != nil {
		return acct{}, false, err
	}
	for _, a := range accts {
		if len(a.account) >= 4 && a.account[len(a.account)-4:] == last4 {
			if err := markVerified(ctx, pool, ch.id, a); err != nil {
				return acct{}, false, err
			}
			return a, true, nil
		}
	}
	if _, err := recordMiss(ctx, pool, ch); err != nil {
		return acct{}, false, err
	}
	return acct{}, false, nil
}

// recordMiss increments the attempt count and fails the challenge at the
// ceiling. Returns whether it locked out.
func recordMiss(ctx context.Context, pool *pgxpool.Pool, ch *authChallenge) (bool, error) {
	ch.attempts++
	locked := ch.attempts >= maxOTPAttempts
	status := "pending"
	if locked {
		status = "failed"
	}
	_, err := pool.Exec(ctx,
		`UPDATE auth_challenges SET attempts=$2, status=$3, updated_at=NOW() WHERE id=$1`,
		ch.id, ch.attempts, status)
	return locked, err
}

func markVerified(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, a acct) error {
	_, err := pool.Exec(ctx, `
		UPDATE auth_challenges
		   SET stage='done', status='verified', verified_cif=$2,
		       verified_account_enc=pgp_sym_encrypt($3, current_setting('app.enc_key')),
		       updated_at=NOW()
		 WHERE id=$1`,
		id, a.cif, a.account)
	return err
}

// verifyOTPForStatus checks the code for a 'status' challenge. Unlike submitOTP
// it does no account binding (status discloses no account, so an empty
// mock_accounts must not fail-close the customer). Returns "verified", "retry",
// or "failed" (lockout).
func verifyOTPForStatus(ctx context.Context, pool *pgxpool.Pool, ch *authChallenge, code string) (string, error) {
	var storedHash string
	if err := pool.QueryRow(ctx, `SELECT otp_hash FROM auth_challenges WHERE id=$1`, ch.id).Scan(&storedHash); err != nil {
		return "", fmt.Errorf("load otp_hash: %w", err)
	}
	if hashOTP(code) != storedHash {
		locked, err := recordMiss(ctx, pool, ch)
		if err != nil {
			return "", err
		}
		if locked {
			return "failed", nil
		}
		return "retry", nil
	}
	var verifiedCIF *string
	if len(ch.candidateCIFs) > 0 {
		verifiedCIF = &ch.candidateCIFs[0]
	}
	if _, err := pool.Exec(ctx, `
		UPDATE auth_challenges SET stage='done', status='verified', verified_cif=$2, updated_at=NOW() WHERE id=$1`,
		ch.id, verifiedCIF); err != nil {
		return "", err
	}
	return "verified", nil
}

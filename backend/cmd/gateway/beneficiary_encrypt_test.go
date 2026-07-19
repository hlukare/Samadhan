package main

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/enc"
)

// encGatewayPool connects to TEST_PG_DSN (skips otherwise) with app.enc_key
// installed, so beneficiary encryption runs as in production.
func encGatewayPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	t.Setenv(enc.EnvVar, "test-enc-key-0123456789abcdef")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	enc.InstallKey(cfg)
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func insertTxn(t *testing.T, pool *pgxpool.Pool, rrn, acct string) {
	t.Helper()
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
		INSERT INTO mock_transactions
		    (rrn, txn_type, amount_paise, status, beneficiary_ifsc,
		     beneficiary_account_enc, beneficiary_account_bidx, initiated_at)
		VALUES ($1,'neft',10000,'failed_at_beneficiary','HDFC0001234',
		        pgp_sym_encrypt($2, current_setting('app.enc_key')),
		        hmac($2, current_setting('app.enc_key'),'sha256'), NOW())`,
		rrn, acct)
	if err != nil {
		t.Fatalf("insert txn: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM mock_transactions WHERE rrn=$1", rrn) })
}

func TestBeneficiaryAccountEncryptedAtRest(t *testing.T) {
	pool := encGatewayPool(t)
	ctx := context.Background()
	rrn := "ENCTEST-" + uuid.NewString()[:8]
	acct := "50100098765432"
	insertTxn(t, pool, rrn, acct)

	var stored []byte
	if err := pool.QueryRow(ctx,
		`SELECT beneficiary_account_enc FROM mock_transactions WHERE rrn=$1`, rrn,
	).Scan(&stored); err != nil {
		t.Fatalf("read enc: %v", err)
	}
	if bytes.Contains(stored, []byte(acct)) {
		t.Fatal("plaintext account leaked into beneficiary_account_enc")
	}

	var dec string
	if err := pool.QueryRow(ctx,
		`SELECT pgp_sym_decrypt(beneficiary_account_enc, current_setting('app.enc_key'))
		   FROM mock_transactions WHERE rrn=$1`, rrn,
	).Scan(&dec); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if dec != acct {
		t.Fatalf("decrypt = %q, want %q", dec, acct)
	}
}

// The fraud-cluster query (clusterSharedBeneficiary) GROUPs by beneficiary to
// find mule accounts. Two transactions to the same account must collapse to one
// group on the blind index, and decrypt back to the account for the label.
func TestBeneficiaryBlindIndexGroups(t *testing.T) {
	pool := encGatewayPool(t)
	ctx := context.Background()
	acct := "50100098765432"
	r1 := "ENCTEST-" + uuid.NewString()[:8]
	r2 := "ENCTEST-" + uuid.NewString()[:8]
	insertTxn(t, pool, r1, acct)
	insertTxn(t, pool, r2, acct)

	var groups int
	var dec string
	if err := pool.QueryRow(ctx, `
		SELECT count(*) OVER (), g.acct FROM (
		    SELECT min(pgp_sym_decrypt(beneficiary_account_enc, current_setting('app.enc_key'))) AS acct
		      FROM mock_transactions
		     WHERE rrn IN ($1,$2)
		     GROUP BY beneficiary_account_bidx
		) g LIMIT 1`, r1, r2,
	).Scan(&groups, &dec); err != nil {
		t.Fatalf("group query: %v", err)
	}
	if groups != 1 {
		t.Fatalf("expected 1 beneficiary group, got %d", groups)
	}
	if dec != acct {
		t.Fatalf("group decrypt = %q, want %q", dec, acct)
	}
}

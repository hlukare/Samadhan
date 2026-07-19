package main

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/enc"
)

// encTestPool connects to TEST_PG_DSN (skips otherwise) with the app.enc_key
// GUC installed, so identity encryption runs exactly as in production.
func encTestPool(t *testing.T) *pgxpool.Pool {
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

func newTestHandler(pool *pgxpool.Pool) *handler {
	l := zerolog.Nop()
	return &handler{pool: pool, logger: &l}
}

func mkStubPhone(t *testing.T, h *handler) (string, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	phone := "+9199" + uuid.NewString()[:8]
	res, err := h.createStub(ctx, &events.ComplaintsRawPayload{
		Channel: "whatsapp",
		Sender:  events.Sender{Phone: &phone},
	})
	if err != nil {
		t.Fatalf("createStub: %v", err)
	}
	t.Cleanup(func() { _, _ = h.pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", res.customerID) })
	return phone, res.customerID
}

func TestPhoneIdentityEncryptedAtRest(t *testing.T) {
	pool := encTestPool(t)
	ctx := context.Background()
	h := newTestHandler(pool)
	phone, customerID := mkStubPhone(t, h)

	var stored []byte
	if err := pool.QueryRow(ctx,
		`SELECT value_enc FROM identities WHERE customer_id=$1 AND type='phone'`,
		customerID,
	).Scan(&stored); err != nil {
		t.Fatalf("read value_enc: %v", err)
	}
	if bytes.Contains(stored, []byte(phone)) {
		t.Fatal("plaintext phone leaked into value_enc")
	}

	var dec string
	if err := pool.QueryRow(ctx,
		`SELECT pgp_sym_decrypt(value_enc, current_setting('app.enc_key'))
		   FROM identities WHERE customer_id=$1 AND type='phone'`,
		customerID,
	).Scan(&dec); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if dec != phone {
		t.Fatalf("decrypt = %q, want %q", dec, phone)
	}
}

func TestMatchByEncryptedIdentity(t *testing.T) {
	pool := encTestPool(t)
	ctx := context.Background()
	h := newTestHandler(pool)
	phone, customerID := mkStubPhone(t, h)

	m, err := h.matchByIdentity(ctx, "phone", phone)
	if err != nil {
		t.Fatalf("matchByIdentity: %v", err)
	}
	if m == nil || m.customerID != customerID {
		t.Fatalf("did not resolve encrypted identity (got %v)", m)
	}
}

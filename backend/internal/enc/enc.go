// Package enc wires the symmetric key used by pgcrypto column encryption into
// every Postgres connection as the `app.enc_key` session GUC, so SQL can call
// pgp_sym_encrypt / pgp_sym_decrypt / hmac with current_setting('app.enc_key')
// without threading the key through every query.
//
// ponytail: one shared key for both the encrypted payload and the HMAC blind
// index. Split into two keys if a future key-rotation policy distinguishes
// "data key" from "index key" (the bank's HSM layer would).
package enc

import (
	"context"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EnvVar holds the symmetric key. Required by services that read/write
// encrypted columns (identities, mock_transactions); empty disables encryption
// and decrypts then fail loudly rather than silently returning ciphertext.
const EnvVar = "DB_ENC_KEY"

// InstallKey makes every connection in the pool load DB_ENC_KEY into the
// app.enc_key session GUC on connect. Always sets the GUC (to "" when unset)
// so current_setting('app.enc_key') resolves rather than erroring on an
// unknown parameter. Chains any AfterConnect already on the config.
func InstallKey(cfg *pgxpool.Config) {
	key := os.Getenv(EnvVar)
	prev := cfg.AfterConnect
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		if prev != nil {
			if err := prev(ctx, c); err != nil {
				return err
			}
		}
		_, err := c.Exec(ctx, "SELECT set_config('app.enc_key', $1, false)", key)
		return err
	}
}

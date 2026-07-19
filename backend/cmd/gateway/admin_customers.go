package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// Admin "demo customer" management. Lets an operator enter the real people a
// live demo will run on (named, non-stub customers wired to their actual
// phone/email) directly from the dashboard instead of hand-editing seed SQL.
// All rows are tagged created_via='admin_ui' / identities.source='admin_ui',
// which is how the list query, the delete guard, and `make export-customers`
// find exactly these records without touching the 5 000 generated demo
// customers, the pipeline-created stubs, or demo_real_channels.sql.
//
// Admin-gated. These identities are operator-authored synthetic demo fixtures
// shown back verbatim (not masked per the §11.1 PII matrix) precisely so the
// operator can verify the exact handle a live channel round-trip must match.

const adminUISource = "admin_ui"

var validTiers = map[string]bool{"STANDARD": true, "WEALTH": true, "VIP": true}

type identityInput struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// accountInput is an operator-entered demo account (Slice 3 → mock_accounts).
// Balance is entered in rupees; stored as paise.
type accountInput struct {
	AccountNumber string  `json:"account_number"`
	AccountType   string  `json:"account_type"`
	BalanceRupees float64 `json:"balance_rupees"`
}

type demoCustomerRequest struct {
	CIF        string          `json:"cif"` // optional — auto-generated when blank
	Name       string          `json:"name"`
	Tier       string          `json:"tier"`
	BranchCode string          `json:"home_branch_code"`
	Identities []identityInput `json:"identities"`
	Accounts   []accountInput  `json:"accounts"`
}

// allowedAccountType maps to the mock_accounts CHECK; unknown → 'savings'.
var allowedAccountType = map[string]bool{"savings": true, "current": true, "loan": true, "deposit": true}

type idPair struct{ typ, val string }

// expandPhones normalises a phone to digits-only and, for Indian mobiles, emits
// both the country-code (91XXXXXXXXXX) and bare (XXXXXXXXXX) forms so a live
// round-trip resolves whether the channel shares one or the other (Telegram
// contact-share sends the country-code form; some adapters send the bare ten).
// Anything that isn't a recognisable Indian mobile is kept as its digits-only
// form, unchanged.
func expandPhones(raw string) []string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	switch {
	case digits == "":
		return nil
	case len(digits) == 12 && strings.HasPrefix(digits, "91"):
		return []string{digits, digits[2:]}
	case len(digits) == 10:
		return []string{digits, "91" + digits}
	default:
		return []string{digits}
	}
}

// normalizeIdentities validates and expands the submitted identity list into the
// concrete (type, value) rows to store, deduped and order-preserving. Returns a
// non-empty error code (suitable for httpx.WriteError) when the input is
// invalid; "" on success.
func normalizeIdentities(ins []identityInput) ([]idPair, string) {
	seen := map[idPair]bool{}
	out := make([]idPair, 0, len(ins))
	add := func(p idPair) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, in := range ins {
		typ := strings.ToLower(strings.TrimSpace(in.Type))
		val := strings.TrimSpace(in.Value)
		if val == "" {
			continue
		}
		switch typ {
		case "phone":
			for _, p := range expandPhones(val) {
				add(idPair{"phone", p})
			}
		case "email":
			if !strings.Contains(val, "@") {
				return nil, "invalid_email"
			}
			add(idPair{"email", strings.ToLower(val)})
		default:
			return nil, "invalid_identity_type"
		}
	}
	if len(out) == 0 {
		return nil, "no_identities"
	}
	return out, ""
}

// genCIF mints a stable, unique-enough CIF for an operator-entered demo
// customer when none is supplied. crypto/rand keeps it collision-free in
// practice; the cif uniqueness constraint is the real backstop.
func genCIF() string {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return "CIF-UI-" + strings.ToUpper(hex.EncodeToString(buf[:]))
}

// replaceAccounts rewrites the admin_ui mock_accounts for a CIF (Slice 3): clears
// this CIF's operator-entered accounts, then inserts the submitted set. Balance
// is rupees → paise. Runs inside the create/update transaction.
func replaceAccounts(ctx context.Context, tx pgx.Tx, cif string, accts []accountInput) error {
	if _, err := tx.Exec(ctx, `DELETE FROM mock_accounts WHERE cif=$1 AND source=$2`, cif, adminUISource); err != nil {
		return err
	}
	for _, a := range accts {
		acc := strings.TrimSpace(a.AccountNumber)
		if acc == "" {
			continue
		}
		atype := strings.ToLower(strings.TrimSpace(a.AccountType))
		if !allowedAccountType[atype] {
			atype = "savings"
		}
		paise := int64(math.Round(a.BalanceRupees * 100))
		if _, err := tx.Exec(ctx, `
			INSERT INTO mock_accounts (cif, account_number, account_type, balance_paise, source)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (account_number) DO UPDATE SET
			    cif = EXCLUDED.cif, account_type = EXCLUDED.account_type,
			    balance_paise = EXCLUDED.balance_paise, source = EXCLUDED.source`,
			cif, acc, atype, paise, adminUISource); err != nil {
			return err
		}
	}
	return nil
}

// ----- GET /v1/admin/branches ----------------------------------------------

type branchRow struct {
	ID    string `json:"id"`
	Code  string `json:"code"`
	Name  string `json:"name"`
	City  string `json:"city"`
	State string `json:"state"`
}

// handleListBranches feeds the home-branch dropdown on the demo-customer form.
func handleListBranches(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rows, err := pool.Query(ctx,
			`SELECT id::text, code, name, city, state
			   FROM branches WHERE type = 'branch' ORDER BY code`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list branches")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		branches := make([]branchRow, 0)
		for rows.Next() {
			var b branchRow
			if err := rows.Scan(&b.ID, &b.Code, &b.Name, &b.City, &b.State); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			branches = append(branches, b)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"branches": branches})
	}
}

// ----- GET /v1/admin/customers ---------------------------------------------

type demoCustomerRow struct {
	ID         string          `json:"id"`
	CIF        string          `json:"cif"`
	Name       string          `json:"name"`
	Tier       string          `json:"tier"`
	BranchCode *string         `json:"home_branch_code"`
	BranchName *string         `json:"home_branch_name"`
	City       *string         `json:"home_city"`
	Identities []identityInput `json:"identities"`
	Accounts   []accountOutput `json:"accounts"`
}

// accountOutput is the list/prefill view of a demo account (balance in rupees).
type accountOutput struct {
	AccountNumber string  `json:"account_number"`
	AccountType   string  `json:"account_type"`
	BalanceRupees float64 `json:"balance_rupees"`
}

// handleListDemoCustomers returns the operator-entered demo customers (newest
// first) with their identities, for the management list + edit prefill.
func handleListDemoCustomers(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rows, err := pool.Query(ctx, `
			SELECT c.id::text, COALESCE(c.cif, ''), COALESCE(c.name, ''), c.tier,
			       b.code, b.name, c.home_city,
			       COALESCE(
			         (SELECT json_agg(json_build_object('type', i.type,
			                            'value', pgp_sym_decrypt(i.value_enc, current_setting('app.enc_key')))
			                          ORDER BY i.type, pgp_sym_decrypt(i.value_enc, current_setting('app.enc_key')))
			            FROM identities i WHERE i.customer_id = c.id),
			         '[]'::json) AS identities,
			       COALESCE(
			         (SELECT json_agg(json_build_object(
			                            'account_number', m.account_number,
			                            'account_type', m.account_type,
			                            'balance_rupees', m.balance_paise / 100.0)
			                          ORDER BY m.account_number)
			            FROM mock_accounts m WHERE m.cif = c.cif AND m.source = $1),
			         '[]'::json) AS accounts
			  FROM customers c
			  LEFT JOIN branches b ON b.id = c.home_branch_id
			 WHERE c.created_via = $1 AND c.deleted_at IS NULL
			 ORDER BY c.created_at DESC`, adminUISource)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list demo customers")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		customers := make([]demoCustomerRow, 0)
		for rows.Next() {
			var c demoCustomerRow
			var idsJSON, acctsJSON []byte
			if err := rows.Scan(&c.ID, &c.CIF, &c.Name, &c.Tier,
				&c.BranchCode, &c.BranchName, &c.City, &idsJSON, &acctsJSON); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			if err := json.Unmarshal(idsJSON, &c.Identities); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			if err := json.Unmarshal(acctsJSON, &c.Accounts); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			customers = append(customers, c)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"customers": customers})
	}
}

// ----- POST /v1/admin/customers --------------------------------------------

// handleCreateDemoCustomer inserts a named, non-stub customer plus its
// identities in one transaction. CIF is optional (auto-generated when blank);
// re-using an existing admin_ui CIF upserts that customer, while a CIF already
// owned by a non-demo customer is rejected (409) rather than clobbered.
func handleCreateDemoCustomer(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var body demoCustomerRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		name := strings.TrimSpace(body.Name)
		if name == "" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_name", "name is required")
			return
		}
		tier := strings.ToUpper(strings.TrimSpace(body.Tier))
		if tier == "" {
			tier = "STANDARD"
		}
		if !validTiers[tier] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_tier", "tier must be STANDARD, WEALTH or VIP")
			return
		}
		branchCode := strings.TrimSpace(body.BranchCode)
		if branchCode == "" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_branch", "home_branch_code is required")
			return
		}
		ids, code := normalizeIdentities(body.Identities)
		if code != "" {
			httpx.WriteError(w, http.StatusBadRequest, code, "at least one valid phone/email identity is required")
			return
		}
		cif := strings.TrimSpace(body.CIF)
		if cif == "" {
			cif = genCIF()
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var branchID, city, state string
		if err := tx.QueryRow(ctx,
			`SELECT id::text, city, state FROM branches WHERE code = $1`, branchCode).
			Scan(&branchID, &city, &state); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_branch", "unknown branch code")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// ON CONFLICT guarded to admin_ui rows so re-using a CIF that belongs to
		// a generated/pipeline customer can never silently overwrite it.
		var customerID string
		err = tx.QueryRow(ctx, `
			INSERT INTO customers (cif, name, tier, is_stub, created_via,
			                       home_branch_id, home_city, home_state)
			VALUES ($1, $2, $3, false, $4, $5, $6, $7)
			ON CONFLICT (cif) DO UPDATE
			   SET name = EXCLUDED.name, tier = EXCLUDED.tier,
			       home_branch_id = EXCLUDED.home_branch_id,
			       home_city = EXCLUDED.home_city, home_state = EXCLUDED.home_state,
			       updated_at = NOW()
			 WHERE customers.created_via = $4
			RETURNING id::text`,
			cif, name, tier, adminUISource, branchID, city, state).Scan(&customerID)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusConflict, "cif_taken", "CIF already belongs to another customer")
			return
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert demo customer")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		if err := replaceIdentities(ctx, tx, customerID, ids); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert demo identities")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := replaceAccounts(ctx, tx, cif, body.Accounts); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert demo accounts")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": customerID, "cif": cif})
	}
}

// ----- PUT /v1/admin/customers/{id} ----------------------------------------

// handleUpdateDemoCustomer edits an existing demo customer in place and fully
// replaces its identity set. Guarded to created_via='admin_ui' so only
// operator-entered customers are mutable here; the CIF is immutable.
func handleUpdateDemoCustomer(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("id")
		if _, err := parseUUID(id); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "")
			return
		}
		var body demoCustomerRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		name := strings.TrimSpace(body.Name)
		if name == "" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_name", "name is required")
			return
		}
		tier := strings.ToUpper(strings.TrimSpace(body.Tier))
		if tier == "" {
			tier = "STANDARD"
		}
		if !validTiers[tier] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_tier", "tier must be STANDARD, WEALTH or VIP")
			return
		}
		branchCode := strings.TrimSpace(body.BranchCode)
		if branchCode == "" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_branch", "home_branch_code is required")
			return
		}
		ids, code := normalizeIdentities(body.Identities)
		if code != "" {
			httpx.WriteError(w, http.StatusBadRequest, code, "at least one valid phone/email identity is required")
			return
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var branchID, city, state string
		if err := tx.QueryRow(ctx,
			`SELECT id::text, city, state FROM branches WHERE code = $1`, branchCode).
			Scan(&branchID, &city, &state); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_branch", "unknown branch code")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		var customerID, cif string
		err = tx.QueryRow(ctx, `
			UPDATE customers
			   SET name = $2, tier = $3, home_branch_id = $4,
			       home_city = $5, home_state = $6, updated_at = NOW()
			 WHERE id = $1 AND created_via = $7 AND deleted_at IS NULL
			RETURNING id::text, COALESCE(cif, '')`,
			id, name, tier, branchID, city, state, adminUISource).Scan(&customerID, &cif)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "no editable demo customer with that id")
			return
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("update demo customer")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		if err := replaceIdentities(ctx, tx, customerID, ids); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("replace demo identities")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := replaceAccounts(ctx, tx, cif, body.Accounts); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("replace demo accounts")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": customerID})
	}
}

// ----- DELETE /v1/admin/customers/{id} -------------------------------------

// handleDeleteDemoCustomer hard-deletes a demo customer (identities cascade),
// guarded to created_via='admin_ui'. Hard delete — not soft — so the freed
// phone/email can be re-entered without colliding on identities (type, value).
func handleDeleteDemoCustomer(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("id")
		if _, err := parseUUID(id); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "")
			return
		}
		tag, err := pool.Exec(ctx,
			`DELETE FROM customers WHERE id = $1 AND created_via = $2`, id, adminUISource)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("delete demo customer")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if tag.RowsAffected() == 0 {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "no demo customer with that id")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
	}
}

// replaceIdentities clears the customer's identities and inserts the given set.
// Slice 3b: a handle is claimed from any pipeline-created STUB (stubs are
// transient), but SHARED freely among named customers — so two named demo
// customers can sit on one phone (multi-CIF). Per-customer conflict means no
// stealing between named customers.
func replaceIdentities(ctx context.Context, tx pgx.Tx, customerID string, ids []idPair) error {
	if _, err := tx.Exec(ctx, `DELETE FROM identities WHERE customer_id = $1`, customerID); err != nil {
		return err
	}
	for _, p := range ids {
		// Claim from stubs only (not from other named customers).
		if _, err := tx.Exec(ctx, `
			DELETE FROM identities i USING customers c
			 WHERE i.customer_id = c.id AND c.is_stub
			   AND i.type = $1
			   AND i.value_bidx = hmac($2, current_setting('app.enc_key'), 'sha256')`,
			p.typ, p.val); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO identities (customer_id, type, value_enc, value_bidx, source, verified_at)
			VALUES ($1, $2,
			        pgp_sym_encrypt($3, current_setting('app.enc_key')),
			        hmac($3, current_setting('app.enc_key'), 'sha256'),
			        $4, NOW())
			ON CONFLICT (customer_id, type, value_bidx) DO UPDATE
			   SET source = EXCLUDED.source,
			       verified_at = NOW()`,
			customerID, p.typ, p.val, adminUISource); err != nil {
			return err
		}
	}
	return nil
}

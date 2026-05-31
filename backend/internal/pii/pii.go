// Package pii implements the role-keyed masking rules from Ops Spec §11.1.
//
// The matrix:
//
//	role          phone   email   account_no   pan/aadhaar   audit_log
//	agent         masked  masked  full on own  masked        no
//	supervisor    masked  masked  full         masked        team scope
//	compliance    full    full    full         full*         full
//	admin         masked  masked  none         none          no
//
// * compliance unmasking of PAN/Aadhaar is gated by 4-eyes co-sign in
// production; for the demo, compliance sees unmasked values directly.
//
// All masking is one-way and deterministic: the same input always produces
// the same masked output. No mask leaks the unmasked value (so masked output
// is safe to log).
package pii

import "strings"

// Role names must match the values in roles.name (see contracts/schema.sql).
const (
	RoleAgent      = "agent"
	RoleSupervisor = "supervisor"
	RoleCompliance = "compliance"
	RoleAdmin      = "admin"
	RoleOps        = "ops"
)

// MaskPhone keeps the last 4 digits: "+919876543210" -> "+91XXXXXX3210".
// For values < 4 chars, returns "****".
func MaskPhone(v string) string {
	if v == "" {
		return ""
	}
	digits := stripNonDigits(v)
	if len(digits) <= 4 {
		return "****"
	}
	keep := digits[len(digits)-4:]
	return strings.Repeat("X", len(digits)-4) + keep
}

// MaskEmail masks the local part except for the first character:
// "alice.example@bank.co" -> "a***@bank.co". A value without "@" is fully
// masked.
func MaskEmail(v string) string {
	if v == "" {
		return ""
	}
	at := strings.LastIndex(v, "@")
	if at <= 0 {
		return strings.Repeat("*", len(v))
	}
	return v[:1] + strings.Repeat("*", at-1) + v[at:]
}

// MaskAccountNo keeps the last 4 digits. Anything shorter than 5 chars is
// fully masked.
func MaskAccountNo(v string) string {
	if len(v) < 5 {
		return strings.Repeat("X", len(v))
	}
	return strings.Repeat("X", len(v)-4) + v[len(v)-4:]
}

// MaskPAN follows the RBI convention: keep digits, mask letters.
// "ABCDE1234F" -> "XXXXX1234X".
func MaskPAN(v string) string {
	if len(v) != 10 {
		return strings.Repeat("X", len(v))
	}
	b := []byte(v)
	for i := range 5 {
		b[i] = 'X'
	}
	b[9] = 'X'
	return string(b)
}

// MaskAadhaar keeps only the last 4 digits of a 12-digit Aadhaar.
func MaskAadhaar(v string) string {
	digits := stripNonDigits(v)
	if len(digits) != 12 {
		return strings.Repeat("X", len(v))
	}
	return "XXXX-XXXX-" + digits[8:]
}

// CanSeeUnmaskedPhone reports whether the role may see the unmasked value
// of a customer phone number. compliance is the only role granted this
// (Ops Spec §11.1). Other PII helpers below follow the same pattern.
func CanSeeUnmaskedPhone(role string) bool      { return role == RoleCompliance }
func CanSeeUnmaskedEmail(role string) bool      { return role == RoleCompliance }
func CanSeeUnmaskedAccountNo(role string) bool  { return role == RoleCompliance || role == RoleSupervisor }
func CanSeeUnmaskedPAN(role string) bool        { return role == RoleCompliance }
func CanSeeUnmaskedAadhaar(role string) bool    { return role == RoleCompliance }
func CanSeeUnmaskedCustomerName(role string) bool { return role != RoleAdmin }

// MaskPhoneForRole is the single decision point used by handlers: pass the
// caller's effective role and the raw value, get back what the wire should
// carry. Returns "" unchanged so JSON null vs empty stays meaningful.
func MaskPhoneForRole(role, v string) string {
	if v == "" || CanSeeUnmaskedPhone(role) {
		return v
	}
	return MaskPhone(v)
}

func MaskEmailForRole(role, v string) string {
	if v == "" || CanSeeUnmaskedEmail(role) {
		return v
	}
	return MaskEmail(v)
}

func MaskAccountNoForRole(role, v string) string {
	if v == "" || CanSeeUnmaskedAccountNo(role) {
		return v
	}
	return MaskAccountNo(v)
}

// HighestRole returns the most-privileged role in the list, in the order
// admin (lowest PII access by default) < ops < agent < supervisor < compliance.
// When a user has multiple roles, the most permissive wins for PII visibility.
func HighestRole(roles []string) string {
	rank := map[string]int{
		RoleAdmin:      1,
		RoleOps:        2,
		RoleAgent:      3,
		RoleSupervisor: 4,
		RoleCompliance: 5,
	}
	best := ""
	bestRank := 0
	for _, r := range roles {
		if rank[r] > bestRank {
			best = r
			bestRank = rank[r]
		}
	}
	return best
}

func stripNonDigits(v string) string {
	b := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		if v[i] >= '0' && v[i] <= '9' {
			b = append(b, v[i])
		}
	}
	return string(b)
}

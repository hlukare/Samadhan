package pii

import "testing"

func TestMaskPhone(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"919876543210", "XXXXXXXX3210"},
		{"+91 98765 43210", "XXXXXXXX3210"},
		{"1234", "****"},
		{"123", "****"},
	}
	for _, tc := range tests {
		if got := MaskPhone(tc.in); got != tc.want {
			t.Errorf("MaskPhone(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMaskEmail(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"a@b.co", "a@b.co"},
		{"alice@bank.co", "a****@bank.co"},
		{"no-at-sign", "**********"},
	}
	for _, tc := range tests {
		if got := MaskEmail(tc.in); got != tc.want {
			t.Errorf("MaskEmail(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMaskPAN(t *testing.T) {
	if got := MaskPAN("ABCDE1234F"); got != "XXXXX1234X" {
		t.Errorf("MaskPAN ABCDE1234F = %q, want XXXXX1234X", got)
	}
	if got := MaskPAN("short"); got != "XXXXX" {
		t.Errorf("MaskPAN short = %q, want XXXXX", got)
	}
}

func TestMaskAadhaar(t *testing.T) {
	if got := MaskAadhaar("1234 5678 9012"); got != "XXXX-XXXX-9012" {
		t.Errorf("MaskAadhaar = %q, want XXXX-XXXX-9012", got)
	}
}

func TestRoleVisibility(t *testing.T) {
	cases := []struct {
		role string
		want string
	}{
		{RoleAgent, "XXXXXXXX3210"},
		{RoleSupervisor, "XXXXXXXX3210"},
		{RoleCompliance, "919876543210"},
		{RoleAdmin, "XXXXXXXX3210"},
		{"", "XXXXXXXX3210"},
	}
	for _, tc := range cases {
		if got := MaskPhoneForRole(tc.role, "919876543210"); got != tc.want {
			t.Errorf("role=%q MaskPhoneForRole = %q, want %q", tc.role, got, tc.want)
		}
	}
}

func TestHighestRole(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"agent", "supervisor"}, "supervisor"},
		{[]string{"compliance", "agent"}, "compliance"},
		{[]string{"admin"}, "admin"},
		{[]string{}, ""},
		{[]string{"unknown"}, ""},
	}
	for _, tc := range cases {
		if got := HighestRole(tc.in); got != tc.want {
			t.Errorf("HighestRole(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

package api

import (
	"testing"
)

func TestValidEmail(t *testing.T) {
	valid := []string{
		"alice@example.com",
		"bob.smith@sub.domain.co.uk",
		"first.last+tag@company.org",
		"user@123.123.123.123",
		"u@xn--e1afmkfd.xn--p1ai", // punycode domain is a valid shape
		"user.name@ex-ample.com",
	}
	for _, e := range valid {
		if !validEmail(e) {
			t.Errorf("validEmail(%q) = false, want true", e)
		}
	}

	invalid := []string{
		"",
		"plaintext",
		"missing@dot",
		"noTld@domain",
		"@nodomain.com",
		"user@",
		"user@@domain.com",
		"user@.domain.com",
		"user@domain..com",
		".user@domain.com",
		"user.@domain.com",
		"us er@domain.com",
		"user@dom ain.com",
		"user@.com",
	}
	for _, e := range invalid {
		if validEmail(e) {
			t.Errorf("validEmail(%q) = true, want false", e)
		}
	}
}

func TestValidEmailTrimsWhitespace(t *testing.T) {
	if !validEmail("  alice@example.com  ") {
		t.Error("validEmail should trim surrounding whitespace")
	}
}

func TestPermissionSubset(t *testing.T) {
	// Super admin holder ("*") may grant anything, including wildcard.
	if !permissionSubset([]string{"codes:manage", "*"}, []string{"*"}) {
		t.Error("super admin holder should grant anything")
	}
	// Operator cannot grant a permission they do not hold.
	operator := []string{"codes:read", "codes:generate", "codes:manage"}
	if permissionSubset([]string{"users:manage"}, operator) {
		t.Error("operator should not grant users:manage")
	}
	// Subset is allowed.
	if !permissionSubset([]string{"codes:read"}, operator) {
		t.Error("granting a held permission should be allowed")
	}
	// Granting the wildcard is only allowed when the holder already has it.
	if permissionSubset([]string{"*"}, operator) {
		t.Error("non-super holder must not grant the wildcard")
	}
	// Exact match.
	if !permissionSubset([]string{"codes:read", "codes:manage"}, operator) {
		t.Error("exact subset should be allowed")
	}
}

func TestSMTPTargetHost(t *testing.T) {
	cases := []struct {
		host string
		want string
	}{
		{"smtp.example.com", "smtp.example.com"},
		{"smtp.example.com:587", "smtp.example.com"},
		{"[2001:db8::1]", "[2001:db8::1]"},
		{"[2001:db8::1]:465", "[2001:db8::1]"},
		{"2001:db8::1", "[2001:db8::1]"},
		{"localhost", "localhost"},
	}
	for _, c := range cases {
		cl := &smtpClient{host: c.host}
		if got := cl.targetHost(); got != c.want {
			t.Errorf("targetHost(%q) = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestNewSMTPClientDefaults(t *testing.T) {
	c, err := newSMTPClient("smtp.example.com", 0, "u", "p", "", false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.port != 587 {
		t.Errorf("default STARTTLS port = %d, want 587", c.port)
	}
	if c.from != "no-reply@sn-verify.io" {
		t.Errorf("default from = %q", c.from)
	}
	c2, err := newSMTPClient("smtp.example.com", 0, "", "", "", false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c2.port != 465 {
		t.Errorf("default SMTPS port = %d, want 465", c2.port)
	}
	if _, err := newSMTPClient("", 587, "", "", "", false, false); err == nil {
		t.Error("expected error for empty host")
	}
	if _, err := newSMTPClient("h", 99999, "", "", "", false, false); err == nil {
		t.Error("expected error for out-of-range port")
	}
}

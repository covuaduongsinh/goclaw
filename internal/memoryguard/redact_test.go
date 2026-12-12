package memoryguard

import (
	"strings"
	"testing"
)

// Credentials that MUST be redacted from anything written to agent memory.
func TestRedactCredentials_Redacts(t *testing.T) {
	secrets := map[string]string{
		"openai key":      "sk-abcdefghijklmnopqrstuvwxyz123456",
		"aws access key":  "AKIAIOSFODNN7EXAMPLE",
		"github pat":      "ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"slack bot token": "xo" + "xb-123456789012-abcdefABCDEF1234",
		"jwt":             "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r",
		"pg url":          "postgres://admin:s3cretPass@db.internal:5432/app",
	}
	for name, secret := range secrets {
		t.Run(name, func(t *testing.T) {
			in := "ghi chú: dùng " + secret + " cho hệ thống"
			out, st := RedactCredentials(in)
			if strings.Contains(out, secret) {
				t.Fatalf("secret leaked: %q", out)
			}
			if !strings.Contains(out, "ghi chú") || !strings.Contains(out, "cho hệ thống") {
				t.Fatalf("surrounding text damaged: %q", out)
			}
			if st.Count < 1 {
				t.Fatalf("Count = %d, want >= 1", st.Count)
			}
		})
	}
}

func TestRedactCredentials_Passwords(t *testing.T) {
	cases := []struct{ in, secret string }{
		{"password: hunter2hunter2", "hunter2hunter2"},
		{"password: abc123", "abc123"}, // short passwords too
		{"mật khẩu: Matkhau@2026", "Matkhau@2026"},
		{"Mật khẩu wifi là 12345678", "12345678"},
		{"mat khau admin: Abc12345", "Abc12345"},
		{"api_key=zzzzzzzz9999", "zzzzzzzz9999"},
	}
	for _, c := range cases {
		out, st := RedactCredentials(c.in)
		if strings.Contains(out, c.secret) {
			t.Errorf("%q leaked secret: %q", c.in, out)
		}
		if st.Count < 1 {
			t.Errorf("%q: Count = %d", c.in, st.Count)
		}
	}
}

func TestRedactCredentials_PrivateKey(t *testing.T) {
	pem := "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA1234567890abcdef\nZZZZzzzz0000\n-----END RSA PRIVATE KEY-----"
	out, st := RedactCredentials("khóa:\n" + pem + "\nhết")
	if strings.Contains(out, "MIIEow") || strings.Contains(out, "BEGIN RSA PRIVATE KEY") {
		t.Fatalf("private key leaked: %q", out)
	}
	if !strings.Contains(out, "hết") || st.Count < 1 {
		t.Fatalf("out=%q count=%d", out, st.Count)
	}
	// Truncated key (no END marker) must still be redacted.
	out, _ = RedactCredentials("-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0B")
	if strings.Contains(out, "MIIEvQ") {
		t.Fatalf("truncated private key leaked: %q", out)
	}
}

// Business data the company needs to remember. Project owner decision: ONLY credentials are
// secrets. None of these may be touched.
func TestRedactCredentials_KeepsBusinessData(t *testing.T) {
	keep := []string{
		"SĐT phụ huynh: 0912 345 678",
		"Liên hệ: +84 912 345 678",
		"Email: phuhuynh.nguyen@gmail.com",
		"Phụ huynh bé: Nguyễn Văn An, học viên Trần Thị Bình",
		"CCCD: 079123456789",
		"Số tài khoản: 0123456789012 Vietcombank",
		"Học phí tháng 12: 1.500.000đ, đã đóng ngày 05/12",
		"Lớp cờ vua nâng cao T3-T5, 18:00",
		"Thẻ ngân hàng 9704 1234 5678 9012", // not a login credential
	}
	for _, in := range keep {
		out, st := RedactCredentials(in)
		if out != in || st.Count != 0 {
			t.Errorf("business data altered:\n in: %q\nout: %q (count %d)", in, out, st.Count)
		}
	}
}

func TestRedactCredentials_Idempotent(t *testing.T) {
	in := "password: hunter2hunter2 và mật khẩu: Matkhau@2026 và sk-abcdefghijklmnopqrstuvwxyz123456"
	once, _ := RedactCredentials(in)
	twice, st := RedactCredentials(once)
	if once != twice {
		t.Fatalf("not idempotent:\n1: %q\n2: %q", once, twice)
	}
	if st.Count != 0 {
		t.Fatalf("second pass Count = %d, want 0", st.Count)
	}
}

func TestRedactCredentials_StatsTypesNeverContainValues(t *testing.T) {
	_, st := RedactCredentials("password: hunter2hunter2 sk-abcdefghijklmnopqrstuvwxyz123456")
	for _, ty := range st.Types {
		if strings.Contains(ty, "hunter2") || strings.Contains(ty, "sk-") {
			t.Fatalf("type label leaks value: %q", ty)
		}
	}
	if len(st.Types) == 0 {
		t.Fatal("expected type labels")
	}
}

func TestRedactCredentials_EmptyAndPlain(t *testing.T) {
	if out, st := RedactCredentials(""); out != "" || st.Count != 0 {
		t.Fatalf("empty: %q %d", out, st.Count)
	}
	in := "Hôm nay họp phụ huynh lúc 9h."
	if out, _ := RedactCredentials(in); out != in {
		t.Fatalf("plain text changed: %q", out)
	}
}

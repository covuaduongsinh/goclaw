package memoryguard

import (
	"strings"
	"testing"
)

// Credential shapes found missing in review: they appear bare, with no "key:" label.
func TestRedactCredentials_BareProviderTokens(t *testing.T) {
	secrets := map[string]string{
		"openai project key": "sk-proj-AbCdEfGhIjKlMnOpQrStUvWx_abc-ghi123",
		"stripe live":        "sk_" + "live_51HxYzAbCdEfGhIjKlMnOpQr",
		"google api key":     "AIzaSyA1B2C3D4E5F6G7H8I9J0K1L2M3N4O5P6Q",
		"github fine pat":    "github_pat_11ABCDEFG0abcdefghijkl_mnopqrstuvwxyz",
		"gitlab pat":         "glpat-AbCdEfGhIjKlMnOpQrSt",
		"telegram bot":       "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw9",
		"bearer header":      "Authorization: Bearer ya29.a0AfH6SMBx1234567890abcdef",
		"url userinfo":       "https://admin:S3cretPass@host.example.com/path",
		"pgp key":            "-----BEGIN PGP PRIVATE KEY BLOCK-----\nlQOYBF123456\n-----END PGP PRIVATE KEY BLOCK-----",
	}
	for name, in := range secrets {
		out, st := RedactCredentials("ghi chú " + in + " hết")
		if st.Count == 0 {
			t.Errorf("%s: not redacted: %q", name, out)
		}
		for _, frag := range []string{"AbCdEfGhIjKlMnOpQrStUvWx", "51HxYzAbCd", "AIzaSyA1B2", "11ABCDEFG0", "glpat-AbCd", "AAHdqTcv", "ya29.a0Af", "S3cretPass", "lQOYBF"} {
			if strings.Contains(out, frag) {
				t.Errorf("%s: leaked %q in %q", name, frag, out)
			}
		}
	}
}

func TestRedactCredentials_VietnameseAbbreviations(t *testing.T) {
	for _, in := range []string{"tk: admin mk: 12345678", "pass wifi: Abc@12345", "user admin pass: Abc@12345"} {
		out, st := RedactCredentials(in)
		if st.Count == 0 || strings.Contains(out, "12345678") || strings.Contains(out, "Abc@12345") {
			t.Errorf("%q -> %q (count %d)", in, out, st.Count)
		}
	}
}

// The label survives and each credential is counted exactly once.
func TestRedactCredentials_LabelKeptAndCountedOnce(t *testing.T) {
	out, st := RedactCredentials("password: hunter2hunter2")
	if out != "password: [REDACTED]" {
		t.Fatalf("out = %q", out)
	}
	if st.Count != 1 {
		t.Fatalf("Count = %d, want 1", st.Count)
	}
}

// Prose that merely mentions passwords must not be mangled.
func TestRedactCredentials_KeepsPasswordProse(t *testing.T) {
	for _, in := range []string{
		"Mật khẩu học viên là ngày sinh của bé",
		"The password policy is strict",
		"Nhớ đổi mật khẩu định kỳ",
		"redis://localhost:6379 dùng cho cache",
	} {
		if out, st := RedactCredentials(in); out != in || st.Count != 0 {
			t.Errorf("prose altered: %q -> %q (count %d)", in, out, st.Count)
		}
	}
}

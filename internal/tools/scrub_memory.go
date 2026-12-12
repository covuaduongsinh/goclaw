package tools

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Scope is deliberately credentials only: phone numbers, emails, names, national IDs and bank
// accounts are business data the company needs agents to remember.
//
// memoryExtraPatterns cover credential shapes that credentialPatterns (tool-output scrubbing)
// does not. They are used for agent *memory* writes only, so tool-output scrubbing is unchanged.
// Each one is a plain replacement; the password phrase has its own handler below.
var memoryExtraPatterns = []struct {
	name string
	re   *regexp.Regexp
	repl string
}{
	// PEM / PGP private key; an unterminated block (truncated paste) is redacted to end of text.
	{"private_key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|$)`), redactedPlaceholder},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), redactedPlaceholder},
	{"slack_token", regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`), redactedPlaceholder},
	// Provider keys that show up bare, with no "key:" label in front of them.
	{"api_key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`), redactedPlaceholder}, // OpenAI incl. sk-proj-…
	{"api_key", regexp.MustCompile(`\bsk_(?:live|test)_[A-Za-z0-9]{16,}`), redactedPlaceholder},
	{"api_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`), redactedPlaceholder},
	{"api_key", regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`), redactedPlaceholder},
	{"api_key", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{16,}`), redactedPlaceholder},
	{"bot_token", regexp.MustCompile(`\b\d{8,10}:[A-Za-z0-9_-]{35}\b`), redactedPlaceholder}, // Telegram
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`), "Bearer " + redactedPlaceholder},
	// user:password@ in any URL; keeps scheme and user so the note stays readable.
	{"url_password", regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^/\s:@]+:)[^@\s/\[]+(@)`), "${1}" + redactedPlaceholder + "${2}"},
}

// passwordPhraseRe matches "password: x", "mật khẩu wifi là x", "mk: x", "pass wifi: x".
// Groups: 1 = label (kept), 2 = separator, 3 = value.
var passwordPhraseRe = regexp.MustCompile(`(?i)(\b(?:password|passwd|pwd|pass|mk|mật\s*khẩu|mat\s*khau)(?:\s+[^\s:=]+){0,2})(\s*[:=]\s*|\s+(?:là|la|is)\s+)([^\s\[]\S{2,})`)

var dbSchemeRe = regexp.MustCompile(`(?i)^(postgres|postgresql|mysql|mongodb|redis|amqp)://`)

// RedactMemorySecrets removes login credentials from text destined for agent memory.
// It returns the redacted text, the number of redactions and the pattern type labels that
// fired (labels never contain secret values). It is idempotent.
func RedactMemorySecrets(text string) (string, int, []string) {
	if text == "" {
		return text, 0, nil
	}
	count := 0
	var types []string
	hit := func(name string) {
		count++
		if !slices.Contains(types, name) {
			types = append(types, name)
		}
	}

	for _, p := range memoryExtraPatterns {
		text = p.re.ReplaceAllStringFunc(text, func(m string) string {
			if strings.Contains(m, redactedPlaceholder) { // already redacted
				return m
			}
			hit(p.name)
			return p.re.ReplaceAllString(m, p.repl)
		})
	}

	text = passwordPhraseRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := passwordPhraseRe.FindStringSubmatch(m)
		label, sep, value := sub[1], sub[2], sub[3]
		if strings.Contains(value, redactedPlaceholder) {
			return m
		}
		// "mật khẩu là ngày sinh" is prose; a spoken separator needs a token-looking value.
		if !strings.ContainsAny(sep, ":=") && !slices.ContainsFunc([]rune(value), func(r rune) bool { return !unicode.IsLetter(r) }) {
			return m
		}
		hit("password")
		return label + sep + redactedPlaceholder
	})

	for _, pat := range credentialPatterns {
		text = pat.ReplaceAllStringFunc(text, func(m string) string {
			if strings.Contains(m, redactedPlaceholder) { // keep the label we already preserved
				return m
			}
			if dbSchemeRe.MatchString(m) && !strings.Contains(m, "@") { // no credentials in it
				return m
			}
			hit("credential")
			return redactedPlaceholder
		})
	}
	return text, count, types
}

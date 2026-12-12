// Package memoryguard protects agent memory writes: credentials are redacted before storage and
// MEMORY.md is kept within budget by archiving old entries instead of silently truncating.
//
// It is a decorator over store.MemoryStore / store.EpisodicStore so every write path
// (tool, memory flush, dreaming, HTTP, MCP, import) goes through one choke point.
package memoryguard

import (
	"log/slog"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Stats reports what a redaction pass did. Types never contain secret values.
type Stats struct {
	Count int
	Types []string
}

// RedactCredentials removes login credentials (API keys, tokens, passwords, private keys,
// connection strings) from s. PII such as phones, emails, names and bank accounts is kept on
// purpose: the business needs agents to remember it.
func RedactCredentials(s string) (string, Stats) {
	out, n, types := tools.RedactMemorySecrets(s)
	return out, Stats{Count: n, Types: types}
}

// logRedaction emits the security log. It never includes values.
func logRedaction(tenant, agent, path string, st Stats) {
	if st.Count == 0 {
		return
	}
	slog.Warn("security.memory_redacted", "tenant", tenant, "agent", agent, "path", path,
		"count", st.Count, "types", st.Types)
}

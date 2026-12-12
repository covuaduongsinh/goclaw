package agent

import (
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

// recallPlacementUser reports whether this run puts the recalled memory block on the user message
// (memory.recall_placement = "user"). Claude CLI and ACP manage their own prompt, so the flag is
// ignored for them and the historical system-prompt placement is kept.
func (l *Loop) recallPlacementUser(req *RunRequest) bool {
	if !l.memoryCfg.RecallPlacementUser() {
		return false
	}
	p := l.provider
	if req != nil && req.ProviderOverride != nil {
		p = req.ProviderOverride
	}
	return !selfManagedPrompt(p)
}

func selfManagedPrompt(p providers.Provider) bool {
	switch p.(type) {
	case *providers.ClaudeCLIProvider, *providers.ACPProvider:
		return true
	}
	if w, ok := p.(interface{ PrimaryProvider() providers.Provider }); ok {
		switch w.PrimaryProvider().(type) {
		case *providers.ClaudeCLIProvider, *providers.ACPProvider:
			return true
		}
	}
	return false
}

// stripMemoryContextBlock removes a leading <memory_context>…</memory_context> block (added to the
// user message by recall_placement=user) so heuristics read what the user actually typed.
func stripMemoryContextBlock(s string) string {
	const open, closeTag = "<memory_context>", "</memory_context>"
	t := strings.TrimLeft(s, " \t\r\n")
	if !strings.HasPrefix(t, open) {
		return s
	}
	if i := strings.Index(t, closeTag); i >= 0 {
		return strings.TrimLeft(t[i+len(closeTag):], " \t\r\n")
	}
	return s
}

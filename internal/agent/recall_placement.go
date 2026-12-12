package agent

import "github.com/nextlevelbuilder/goclaw/internal/providers"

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

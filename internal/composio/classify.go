package composio

import (
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

var readOnlyPrefixes = []string{
	"list_", "get_", "search_", "find_", "fetch_", "read_",
}

// ClassifyAction returns EffectRead for known read-only Composio actions and
// EffectOutward for everything else (so side-effecting actions go through GĐ4 approvals).
func ClassifyAction(actionName string, explicitReadOnly []string) tools.EffectClass {
	lower := strings.ToLower(strings.TrimSpace(actionName))
	for _, ro := range explicitReadOnly {
		if strings.ToLower(strings.TrimSpace(ro)) == lower {
			return tools.EffectRead
		}
	}
	// Strip toolkit prefix if formatted as "<toolkit>_<verb>_..."
	if idx := strings.IndexByte(lower, '_'); idx > 0 {
		rest := lower[idx+1:]
		for _, p := range readOnlyPrefixes {
			if strings.HasPrefix(lower, p) || strings.HasPrefix(rest, p) {
				return tools.EffectRead
			}
		}
	}
	for _, p := range readOnlyPrefixes {
		if strings.HasPrefix(lower, p) {
			return tools.EffectRead
		}
	}
	return tools.EffectOutward
}

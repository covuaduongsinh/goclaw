package composio

import (
	"path"
	"strings"
)

// MatchSelector evaluates agent-level Composio tool selectors of the form
// "mcp:composio:<toolkit>_<action>" (supporting '*' wildcards).
// Exclude always wins over allow. If allow is non-empty and nothing matches
// (e.g. a non-existent tool name), returns false (never falls back to "all").
func MatchSelector(allow, deny []string, toolName string) bool {
	norm := normalizeSelector(toolName)
	for _, d := range deny {
		if matchPattern(normalizeSelector(d), norm) {
			return false
		}
	}
	if len(allow) == 0 {
		return false
	}
	for _, a := range allow {
		if matchPattern(normalizeSelector(a), norm) {
			return true
		}
	}
	return false
}

func normalizeSelector(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "mcp:composio:")
	s = strings.TrimPrefix(s, "mcp_composio__")
	s = strings.TrimPrefix(s, "mcp_composio_")
	return s
}

func matchPattern(pattern, name string) bool {
	if pattern == "" || name == "" {
		return false
	}
	ok, err := path.Match(pattern, name)
	if err != nil {
		return pattern == name
	}
	return ok
}

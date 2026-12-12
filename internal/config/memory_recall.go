package config

import "strings"

// RecallPlacementUser reports whether the auto-recalled memory block should ride on the current
// user message instead of the system prompt. nil receiver / unset / unknown value = "system"
// (the historical behaviour).
func (m *MemoryConfig) RecallPlacementUser() bool {
	return m != nil && strings.EqualFold(strings.TrimSpace(m.RecallPlacement), "user")
}

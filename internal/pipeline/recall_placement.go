package pipeline

import (
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

// withRecallBlock returns msgs with the memory block prepended to the current user message when
// memory.recall_placement = "user". msgs is the buffer's own slice, so the target message is
// copied: the stored history must never contain the block. "Current user message" is the last
// user message of the history (BuildMessages appends the incoming turn there); pending messages
// are this run's own assistant/tool/hint turns and are never targeted.
func (s *ThinkStage) withRecallBlock(state *RunState, msgs []providers.Message) []providers.Message {
	if !s.deps.RecallPlacementUser {
		return msgs
	}
	section := strings.TrimSpace(state.Context.MemorySection)
	if section == "" {
		return msgs
	}
	hist := state.Messages.History()
	idx := -1
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].Role == "user" {
			idx = i
			break
		}
	}
	if idx < 0 {
		return msgs
	}
	out := make([]providers.Message, len(msgs))
	copy(out, msgs)
	target := 1 + idx // msgs = [system] + history + pending
	if target >= len(out) {
		return msgs
	}
	out[target].Content = "<memory_context>\n" + section + "\n</memory_context>\n\n" + out[target].Content
	return out
}

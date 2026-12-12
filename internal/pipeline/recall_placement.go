package pipeline

import (
	"log/slog"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

// recallBlock renders the memory block for "user" placement ("" when there is nothing to inject
// or the placement is "system").
func recallBlock(state *RunState, placementUser bool) string {
	if !placementUser {
		return ""
	}
	section := strings.TrimSpace(state.Context.MemorySection)
	if section == "" {
		return ""
	}
	return "<memory_context>\n" + section + "\n</memory_context>\n\n"
}

// lastUserContent returns the content of the last user message in msgs ("" if none).
func lastUserContent(msgs []providers.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return msgs[i].Content
		}
	}
	return ""
}

// withRecallBlock returns msgs with the memory block prepended to the current user message when
// memory.recall_placement = "user". msgs is the buffer's own slice, so the target message is
// copied: the stored history must never contain the block.
//
// The target is the history user message whose content matches RecallAnchor (the incoming turn,
// recorded when the section was injected), searching from the end so a later identical message
// does not win. If it cannot be found (history was compacted/rewritten) it falls back to the last
// non-transient user message of the history; pending messages (this run's own hints) are never
// targeted.
func (s *ThinkStage) withRecallBlock(state *RunState, msgs []providers.Message) []providers.Message {
	block := recallBlock(state, s.deps.RecallPlacementUser)
	if block == "" {
		return msgs
	}
	hist := state.Messages.History()
	idx := -1
	if anchor := state.Context.RecallAnchor; anchor != "" {
		for i := len(hist) - 1; i >= 0; i-- {
			if hist[i].Role == "user" && hist[i].Content == anchor {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		for i := len(hist) - 1; i >= 0; i-- {
			if hist[i].Role == "user" && !hist[i].Transient {
				idx = i
				break
			}
		}
	}
	target := 1 + idx // msgs = [system] + history + pending
	if idx < 0 || target >= len(msgs) {
		slog.Debug("recall_placement: no user message to carry the memory block", "run_id", state.RunID)
		return msgs
	}
	out := make([]providers.Message, len(msgs))
	copy(out, msgs)
	out[target].Content = block + out[target].Content
	return out
}

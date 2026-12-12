package agent

import (
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

func TestRecallPlacementUser_ConfigAndProvider(t *testing.T) {
	user := &config.MemoryConfig{RecallPlacement: "user"}
	cases := []struct {
		name string
		cfg  *config.MemoryConfig
		prov providers.Provider
		want bool
	}{
		{"default unset", &config.MemoryConfig{}, nil, false},
		{"nil config", nil, nil, false},
		{"unknown value", &config.MemoryConfig{RecallPlacement: "bogus"}, nil, false},
		{"user on regular provider", user, nil, true},
		{"user mixed case", &config.MemoryConfig{RecallPlacement: " User "}, nil, true},
		{"user ignored for claude cli", user, &providers.ClaudeCLIProvider{}, false},
		{"user ignored for acp", user, &providers.ACPProvider{}, false},
	}
	for _, c := range cases {
		l := &Loop{memoryCfg: c.cfg, provider: c.prov}
		if got := l.recallPlacementUser(&RunRequest{}); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

package approval

import (
	"context"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

func TestNeeds(t *testing.T) {
	cases := []struct {
		l    Level
		c    tools.EffectClass
		want bool
	}{
		{LevelFull, tools.EffectOutward, false}, {LevelFull, tools.EffectExec, false},
		{LevelEdits, tools.EffectRead, false}, {LevelEdits, tools.EffectWriteLocal, false},
		{LevelEdits, tools.EffectDispatch, false}, {LevelEdits, tools.EffectOutward, true},
		{LevelEdits, tools.EffectExec, true},
		{LevelAsk, tools.EffectRead, false}, {LevelAsk, tools.EffectWriteLocal, true},
		{LevelAsk, tools.EffectDispatch, true}, {LevelAsk, tools.EffectOutward, true},
		{LevelAsk, tools.EffectExec, true},
		{"", tools.EffectOutward, false},      // unset = full (default keeps today's behaviour)
		{"bogus", tools.EffectOutward, false}, // unknown never locks an agent out
	}
	for _, c := range cases {
		if got := Needs(c.l, c.c); got != c.want {
			t.Errorf("Needs(%q,%q)=%v want %v", c.l, c.c, got, c.want)
		}
	}
}

func TestMinAndInherit(t *testing.T) {
	if Min(LevelFull, LevelAsk) != LevelAsk || Min(LevelEdits, LevelFull) != LevelEdits || Min("", "") != LevelFull {
		t.Fatal("Min must return the stricter level")
	}
	parent := WithLevel(context.Background(), LevelAsk)
	if got := LevelFromContext(Inherit(parent, LevelFull)); got != LevelAsk {
		t.Fatalf("child with full under an ask parent = %q, want ask", got)
	}
	if got := LevelFromContext(Inherit(context.Background(), LevelEdits)); got != LevelEdits {
		t.Fatalf("no parent: child keeps own level, got %q", got)
	}
}

func TestPolicyFromOtherConfig(t *testing.T) {
	p := PolicyFromOtherConfig([]byte(`{"approval":{"level":"edits","approvers":["u1","u2"]},"x":1}`))
	if p.Level != LevelEdits || len(p.Approvers) != 2 {
		t.Fatalf("got %+v", p)
	}
	for _, raw := range []string{``, `{}`, `not json`, `{"approval":{"level":"nonsense"}}`} {
		if got := PolicyFromOtherConfig([]byte(raw)).Level; got != LevelFull {
			t.Errorf("%q => %q, want full", raw, got)
		}
	}
}

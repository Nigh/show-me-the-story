package agent

import (
	"showmethestory/internal/config"
	"showmethestory/internal/story"
	"strings"
	"testing"
)

func TestAgentProjectStateFollowsToolPrefix(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		ctx := &AgentContext{Config: config.DefaultConfigForLang(lang), State: &story.Progress{Title: "fixture-a"}, ContextPage: "writing"}
		tools := buildToolDescriptions(getBuiltinTools())
		before := buildAgentSystemPrompt(ctx, tools)
		prefix, _, found := strings.Cut(before, "fixture-a")
		ctx.State.Title = "fixture-b"
		ctx.ContextPage = "outline"
		after := buildAgentSystemPrompt(ctx, tools)
		if !found || !strings.Contains(prefix, tools) || !strings.HasPrefix(after, prefix+"fixture-b") || after != buildAgentSystemPrompt(ctx, tools) {
			t.Fatalf("%s: unstable tool prefix", lang)
		}
		t.Logf("%s stable prefix: %d runes", lang, len([]rune(prefix)))
	}
}

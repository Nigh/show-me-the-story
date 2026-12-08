package config

import (
	"strings"
	"testing"
)

func TestChapterWritingTemplatePrefixAndOverrides(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			template := DefaultConfigForLang(lang).Prompts.ChapterWriting
			data := map[string]string{
				"Title": "station", "ChapterNum": "1", "CorePrompt": "core-rules",
				"StorySynopsis": "batch-synopsis", "HistorySummary": "old-recap",
				"PreviousEnding": "previous-ending", "ChapterTitle": "first-title",
				"ChapterOutline": "first-outline", "WritingStyle": "author-style",
				"WritingPOV": "first-person", "CharacterContext": "cast-reference",
				"WorldviewContext": "world-reference", "TargetWords": "160",
				"TargetWordsMin": "120", "TargetWordsMax": "200", "Foreshadows": "clues",
				"Memory": "facts", "OutlineConstraints": "planned-ending",
			}
			first := RenderPrompt(template, data)
			for _, value := range data {
				if !strings.Contains(first, value) {
					t.Errorf("missing input %q", value)
				}
			}
			prefix, _, ok := strings.Cut(first, "old-recap")
			data["HistorySummary"], data["ChapterNum"], data["ChapterOutline"] = "new-recap", "2", "second-outline"
			second := RenderPrompt(template, data)
			if !ok || !strings.Contains(prefix, "core-rules") || !strings.HasPrefix(second, prefix+"new-recap") ||
				!strings.Contains(second, "second-outline") || strings.Contains(second, "{{.") {
				t.Fatal("expected stable instructions followed by the current chapter data")
			}
			saved := PromptsConfig{ChapterWriting: "Custom {{.ChapterOutline}}"}
			saved.ApplyDefaults(lang)
			if saved.ChapterWriting != "Custom {{.ChapterOutline}}" {
				t.Fatal("default replaced the saved template")
			}
		})
	}
}

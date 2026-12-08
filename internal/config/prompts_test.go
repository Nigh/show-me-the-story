package config

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func TestLoadConfigUpgradesLegacyBuiltInChapterTemplate(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			legacy, err := os.ReadFile(filepath.Join("testdata", "chapter-writing-legacy-"+lang+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			legacy = []byte(strings.ReplaceAll(string(legacy), "\r\n", "\n"))
			path := filepath.Join(t.TempDir(), "config.json")
			data, err := json.Marshal(&Config{Language: lang, Prompts: PromptsConfig{ChapterWriting: string(legacy)}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}

			cfg, err := LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Prompts.ChapterWriting != DefaultPromptsForLang(lang).ChapterWriting {
				t.Fatal("legacy built-in template was not upgraded")
			}
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var persisted Config
			if err := json.Unmarshal(saved, &persisted); err != nil {
				t.Fatal(err)
			}
			if persisted.Prompts.ChapterWriting != cfg.Prompts.ChapterWriting {
				t.Fatal("upgraded template was not persisted")
			}

			custom := string(legacy) + "\nAuthor addition"
			customPath := filepath.Join(t.TempDir(), "config.json")
			customData, err := json.Marshal(&Config{Language: lang, Prompts: PromptsConfig{ChapterWriting: custom}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(customPath, customData, 0600); err != nil {
				t.Fatal(err)
			}
			customConfig, err := LoadConfig(customPath)
			if err != nil {
				t.Fatal(err)
			}
			if customConfig.Prompts.ChapterWriting != custom {
				t.Fatal("custom template was overwritten")
			}
		})
	}
}

package story

import (
	"context"
	"encoding/json"
	"fmt"
	"showmethestory/internal/config"
	"showmethestory/internal/i18n"
	"showmethestory/internal/llm"
	"showmethestory/internal/sse"
	"strings"
	"unicode/utf8"
)

func batchSettings(settings *ProjectSettings, query string) *ProjectSettings {
	if settings == nil || len(settings.Characters)+len(settings.Worldview)+len(settings.Organizations)+len(settings.Relations) == 0 {
		return nil
	}
	data, _ := json.Marshal(settingsEntities(settings))
	if utf8.RuneCount(data) <= settingsContextRunes {
		return settings
	}
	selected, _ := retrieveSettings(settings, query, settingsContextRunes)
	return selected
}

func batchSettingsPrompt(settings *ProjectSettings, lang string) string {
	if settings == nil {
		return ""
	}
	data, _ := json.Marshal(settingsEntities(settings))
	instruction := "已保存的故事资料约束本批大纲，优先于梗概中与其冲突的要求。可以补充未定义内容。若人物或关系随剧情演变，请明确交代起因和过程。"
	if i18n.NormalizeLanguage(lang) == i18n.LangEN {
		instruction = "Saved story data constrains this batch and takes precedence over conflicting synopsis requests. You may develop unspecified details. Show what causes any change in a character or relationship and how it happens."
	}
	return "\n\n" + instruction + "\n" + string(data)
}

type batchSettingConflict struct {
	Chapter      int    `json:"chapter"`
	SettingID    string `json:"setting_id"`
	Field        string `json:"field"`
	OutlineQuote string `json:"outline_quote"`
	SettingQuote string `json:"setting_quote"`
}

func checkBatchSettings(ctx context.Context, api *config.APIConfig, lang string, settings *ProjectSettings, query string, chapters []OutlineChapter, logger *sse.LogBroadcaster) (string, error) {
	if settings == nil {
		return "", nil
	}
	for _, ch := range chapters {
		query += "\n" + chapterKnowledgeQuery(chapterStateFromOutline(ch, StatusPending))
	}
	selected := batchSettings(settings, query)
	entities := settingsEntities(selected)
	if len(entities["characters"])+len(entities["worldview"])+len(entities["organizations"])+len(entities["relations"]) == 0 {
		return "", nil
	}
	prompt := `只报告新章纲与所给已保存资料之间的明确矛盾。未定义的细节、推测和章纲明确交代的合理演变不算冲突。每项必须引用章纲正文和指定资料文本字段中的精确连续原文。返回 JSON {"conflicts":[{"chapter":1,"setting_id":"现有 ID","field":"字段名","outline_quote":"章纲原文","setting_quote":"字段原文"}]}。无冲突返回 {"conflicts":[]}。`
	failed := "大纲设定核查失败，请重试"
	detail := "\n第 %d 章与「%s」冲突。章纲：%q。已保存资料：%q。"
	if i18n.NormalizeLanguage(lang) == i18n.LangEN {
		prompt = `Report only direct contradictions between the new chapter outlines and the supplied saved story data. Unspecified details, speculation, and plausible developments explicitly shown in the outline are allowed. Quote exact contiguous source text from the chapter outline and the named text field of the saved entry. Return JSON {"conflicts":[{"chapter":1,"setting_id":"existing ID","field":"field name","outline_quote":"outline excerpt","setting_quote":"field excerpt"}]}. Return {"conflicts":[]} if there are no conflicts.`
		failed = "Outline setting check failed. Please retry"
		detail = "\nChapter %d conflicts with %s. Outline: %q. Saved setting: %q."
	}
	outline, _ := json.Marshal(chapters)
	raw := llm.CallAPIWithRetryLog(ctx, api, prompt, string(outline)+batchSettingsPrompt(selected, lang), logger)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var response struct {
		Conflicts []batchSettingConflict `json:"conflicts"`
	}
	if json.Unmarshal([]byte(cleanJSONResponse(raw)), &response) != nil || response.Conflicts == nil {
		return "", fmt.Errorf("%s", failed)
	}
	var conflicts strings.Builder
	for _, conflict := range response.Conflicts {
		index := conflict.Chapter - chapters[0].Num
		if index < 0 || index >= len(chapters) || strings.TrimSpace(conflict.OutlineQuote) == "" ||
			!strings.Contains(chapters[index].Outline, conflict.OutlineQuote) || strings.TrimSpace(conflict.SettingQuote) == "" {
			return "", fmt.Errorf("%s", failed)
		}
		var name string
		for _, entries := range entities {
			for _, entry := range entries {
				value, _ := entry[conflict.Field].(string)
				if entry["id"] == conflict.SettingID && conflict.Field != "id" && strings.Contains(value, conflict.SettingQuote) {
					name, _ = entry["name"].(string)
					if name == "" {
						name, _ = entry["label"].(string)
					}
					if name == "" {
						name = conflict.SettingID
					}
				}
			}
		}
		if name == "" {
			return "", fmt.Errorf("%s", failed)
		}
		fmt.Fprintf(&conflicts, detail, conflict.Chapter, name, conflict.OutlineQuote, conflict.SettingQuote)
	}
	return conflicts.String(), nil
}

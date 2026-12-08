package story

import (
	"context"
	"encoding/json"
	"fmt"
	"showmethestory/internal/config"
	"showmethestory/internal/fsutil"
	"showmethestory/internal/i18n"
	"showmethestory/internal/sse"
	"strings"
)

// OutlineBatch binds an author's synopsis to exactly one range of chapters.
type OutlineBatch struct {
	ID                 int    `json:"id"`
	Revision           int    `json:"revision"`
	StartCh            int    `json:"start_ch"`
	EndCh              int    `json:"end_ch"`
	Synopsis           string `json:"synopsis"`
	EndingIntent       string `json:"ending_intent,omitempty"`
	EndingStyle        string `json:"ending_style,omitempty"`
	EndingRequirements string `json:"ending_requirements,omitempty"`
	PlannedFinal       bool   `json:"planned_final,omitempty"`
}

type OutlineBatchRequest struct {
	ChapterCount       int    `json:"chapter_count"`
	Synopsis           string `json:"outline_synopsis"`
	LongTermDirection  string `json:"long_term_direction"`
	Mode               string `json:"mode"`
	BatchID            int    `json:"batch_id"`
	EndingIntent       string `json:"ending_intent"`
	EndingStyle        string `json:"ending_style"`
	EndingRequirements string `json:"ending_requirements"`
	ConfirmContinue    bool   `json:"confirm_continue"`
}

// ValidateOutlineBatch never mutates the project. Call again inside the task.
func ValidateOutlineBatch(state *Progress, req OutlineBatchRequest, lang string) error {
	if err := validateEnding(state, req, lang); err != nil {
		return err
	}
	key := ""
	switch {
	case strings.TrimSpace(req.Synopsis) == "":
		key = "batch_synopsis_required"
	case req.ChapterCount < 1 || req.ChapterCount > 36:
		key = "batch_count_invalid"
	case req.Mode != "" && req.Mode != "append" && req.Mode != "replace_last":
		key = "batch_mode_invalid"
	case state.BookStatus == BookStatusCompleted:
		key = "batch_book_completed"
	}
	if key != "" {
		return fmt.Errorf("%s", i18n.T(lang, key))
	}
	for _, ch := range state.Chapters {
		if ch.Status == StatusWriting || ch.Status == StatusReview {
			return fmt.Errorf("%s", i18n.T(lang, "batch_chapter_busy"))
		}
	}
	if req.Mode == "replace_last" {
		if len(state.OutlineBatches) == 0 {
			return fmt.Errorf("%s", i18n.T(lang, "batch_replace_invalid"))
		}
		b := state.OutlineBatches[len(state.OutlineBatches)-1]
		count := 0
		for _, ch := range state.Chapters {
			if ch.Num > b.EndCh {
				return fmt.Errorf("%s", i18n.T(lang, "batch_replace_invalid"))
			}
			if ch.Num >= b.StartCh && ch.Num <= b.EndCh {
				count++
				if ch.Status != StatusPending || ch.Content != "" {
					return fmt.Errorf("%s", i18n.T(lang, "batch_replace_invalid"))
				}
			}
		}
		if b.ID != req.BatchID || count != b.EndCh-b.StartCh+1 {
			return fmt.Errorf("%s", i18n.T(lang, "batch_replace_invalid"))
		}
	}
	return nil
}

func GenerateOutlineBatch(ctx context.Context, apiCfg *config.APIConfig, cfg *config.Config, state *Progress, settings *ProjectSettings, req OutlineBatchRequest, path string, logger *sse.LogBroadcaster) error {
	if err := ValidateOutlineBatch(state, req, cfg.Language); err != nil {
		return err
	}
	if err := EnsureNarrativeCheckpoints(ctx, apiCfg, cfg, state, path, logger); err != nil {
		return err
	}
	next := *state
	next.Chapters = append([]ChapterState(nil), state.Chapters...)
	next.OutlineBatches = append([]OutlineBatch(nil), state.OutlineBatches...)
	id := 1
	revision := 1
	for _, b := range next.OutlineBatches {
		if b.ID >= id {
			id = b.ID + 1
		}
	}
	if req.Mode == "replace_last" {
		b := next.OutlineBatches[len(next.OutlineBatches)-1]
		id = b.ID
		revision = b.Revision + 1
		next.OutlineBatches = next.OutlineBatches[:len(next.OutlineBatches)-1]
		kept := make([]ChapterState, 0, len(next.Chapters))
		for _, ch := range next.Chapters {
			if ch.Num < b.StartCh {
				kept = append(kept, ch)
			}
		}
		next.Chapters = kept
	}
	start := 1
	for _, ch := range next.Chapters {
		if ch.Num >= start {
			start = ch.Num + 1
		}
	}
	synopsis := strings.TrimSpace(req.Synopsis)
	previous := BuildPlanningHistory(&next, synopsis+"\n"+req.LongTermDirection, cfg.Language)
	query := synopsis + "\n" + req.LongTermDirection
	selectedSettings := batchSettings(settings, query)
	template := cfg.Prompts.ContinuationOutlineGeneration
	// Always add the explicit scope, including for previously saved custom templates.
	template += batchScopeTemplate(cfg.Language)
	template += endingPrompt(OutlineBatch{EndCh: start + req.ChapterCount - 1, EndingIntent: req.EndingIntent, EndingStyle: req.EndingStyle, EndingRequirements: req.EndingRequirements, PlannedFinal: req.EndingIntent == "final" || req.EndingIntent == "sequel"}, 0, cfg.Language)
	data := map[string]string{
		"Title": preferUserValue(cfg.Story.Title, state.Title), "StoryType": cfg.Story.Type,
		"CorePrompt": state.CorePrompt, "StorySynopsis": synopsis, "OutlineSynopsis": synopsis,
		"WritingStyle": cfg.Story.WritingStyle, "WritingPOV": cfg.Story.WritingPOV,
		"ExistingOutline": previous, "NewChapterCount": fmt.Sprint(req.ChapterCount),
		"StartNum": fmt.Sprint(start), "EndNum": fmt.Sprint(start + req.ChapterCount - 1),
		"UserRequirements": synopsis, "LongTermDirection": strings.TrimSpace(req.LongTermDirection),
	}
	settingsPrompt := batchSettingsPrompt(selectedSettings, cfg.Language)
	var correctionPrompt string
	needsTitle := start == 1 && preferUserValue(cfg.Story.Title, state.Title) == ""
	var chapters []OutlineChapter
	var generatedTitle string
	for correction := 0; ; correction++ {
		for attempt := 0; attempt < 3; attempt++ {
			resp, err := generateOutlineChaptersOnly(ctx, apiCfg, cfg, selectedSettings, template, data, settingsPrompt+correctionPrompt, logger)
			if err != nil {
				return err
			}
			chapters = resp.Chapters
			generatedTitle = strings.TrimSpace(resp.Title)
			valid := len(chapters) == req.ChapterCount && (!needsTitle || generatedTitle != "")
			for i, ch := range chapters {
				if ch.Num != start+i {
					valid = false
				}
			}
			if valid {
				break
			}
			if attempt == 2 {
				return fmt.Errorf("%s", i18n.T(cfg.Language, "batch_response_invalid"))
			}
		}
		if selectedSettings == nil {
			break
		}
		conflicts, err := checkBatchSettings(ctx, apiCfg, cfg.Language, settings, query, chapters, logger)
		if err != nil {
			return err
		}
		if conflicts == "" {
			break
		}
		if correction == 1 {
			return fmt.Errorf("%s", strings.TrimSpace(conflicts))
		}
		instruction := "\n请纠正以下设定冲突，重新返回完整批次的 JSON。"
		if i18n.NormalizeLanguage(cfg.Language) == i18n.LangEN {
			instruction = "\nCorrect the following setting conflicts and return the complete batch JSON."
		}
		draft, _ := json.Marshal(OutlineResponse{Title: generatedTitle, Chapters: chapters})
		correctionPrompt = instruction + conflicts + "\n" + string(draft)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, ch := range chapters {
		next.Chapters = append(next.Chapters, chapterStateFromOutline(ch, StatusPending))
	}
	for i := range next.OutlineBatches {
		next.OutlineBatches[i].PlannedFinal = false
	}
	next.OutlineBatches = append(next.OutlineBatches, OutlineBatch{ID: id, Revision: revision, StartCh: start, EndCh: start + req.ChapterCount - 1, Synopsis: synopsis, EndingIntent: req.EndingIntent, EndingStyle: req.EndingStyle, EndingRequirements: strings.TrimSpace(req.EndingRequirements), PlannedFinal: req.EndingIntent == "final" || req.EndingIntent == "sequel"})
	next.Title = preferUserValue(cfg.Story.Title, state.Title)
	if start == 1 && next.Title == "" {
		next.Title = generatedTitle
	}
	next.LongTermDirection = strings.TrimSpace(req.LongTermDirection)
	next.LastOutlineCharacterReport = nil
	keptSuggestions := next.OutlineEntitySuggestions[:0]
	for _, suggestion := range next.OutlineEntitySuggestions {
		if suggestion.BatchID != id {
			keptSuggestions = append(keptSuggestions, suggestion)
		}
	}
	next.OutlineEntitySuggestions = keptSuggestions
	next.OutlineEntityBatchStatuses = make(map[int]string, len(state.OutlineEntityBatchStatuses)+1)
	for batchID, status := range state.OutlineEntityBatchStatuses {
		next.OutlineEntityBatchStatuses[batchID] = status
	}
	next.OutlineEntityBatchStatuses[id] = "preparing"
	next.OutlineEntityBatchID = id
	next.OutlineEntityStatus = "preparing"
	next.OutlineEntityErrorKey = ""
	next.Phase = "writing"
	next.BookStatus = BookStatusActive
	if err := SaveProgress(path, &next); err != nil {
		return err
	}
	*state = next
	runOutlinePostProcessChecks(ctx, apiCfg, cfg, state, path, logger)
	if err := RunOutlineEntitySuggestionCheck(ctx, apiCfg, cfg, state, settings, id, path, logger); err != nil {
		if _, ok := fsutil.AsSaveError(err); ok {
			return err
		}
	}
	return nil
}

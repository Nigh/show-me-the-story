package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"showmethestory/internal/fsutil"
	"showmethestory/internal/story"
	"strconv"
)

func (h *Handlers) GetStoryHistory(w http.ResponseWriter, r *http.Request) {
	if !h.ensureProject(w, r) {
		return
	}
	chapterText := r.URL.Query().Get("chapter")
	chapter := 0
	if chapterText != "" {
		parsed, err := strconv.Atoi(chapterText)
		if err != nil || parsed < 1 {
			h.writeErrorReq(w, r, http.StatusBadRequest, "invalid_json", "chapter must be a positive number")
			return
		}
		chapter = parsed
	}
	type historyItem struct {
		story.SettingChange
		SourceStale bool `json:"source_stale"`
	}
	items := make([]historyItem, 0, len(h.settings.StoryChanges))
	for _, change := range h.settings.StoryChanges {
		if chapter > 0 && change.Source.Chapter != chapter {
			continue
		}
		if change.SourceKind == "" {
			change.SourceKind = "body"
		}
		if change.SourceRevision == "" {
			change.SourceRevision = change.Source.ContentRev
		}
		idx := story.FindChapterIdx(h.state, change.Source.Chapter)
		stale := idx < 0
		if !stale && change.SourceKind == "outline" {
			stale = story.OutlineChapterRevision(h.state.Chapters[idx]) != change.SourceRevision
		}
		if !stale && change.SourceKind == "body" {
			stale = !story.ReferenceLive(h.state, change.Source)
		}
		quote := []rune(change.Source.Quote)
		if len(quote) > 240 {
			change.Source.Quote = string(quote[:240]) + "…"
		}
		items = append(items, historyItem{SettingChange: change, SourceStale: stale})
	}
	h.writeJSON(w, http.StatusOK, items)
}

func (h *Handlers) PostOutlineEntitiesConfirm(w http.ResponseWriter, r *http.Request) {
	if !h.ensureProject(w, r) {
		return
	}
	if !h.tryStartTask() {
		h.writeErrorReq(w, r, http.StatusConflict, "task_running_wait")
		return
	}
	defer h.endTask()
	var body struct {
		Decisions []story.OutlineEntityDecision `json:"decisions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		h.writeErrorReq(w, r, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := story.ConfirmOutlineEntitySuggestions(h.settings, h.state, body.Decisions, story.OutlineEntitySettingsPath(h.progressPath), h.progressPath); err != nil {
		if err.Error() == "outline_revision_conflict" || err.Error() == "story_data_conflict" {
			h.writeErrorReq(w, r, http.StatusConflict, "content_version_conflict")
			return
		}
		if _, ok := fsutil.AsSaveError(err); ok {
			h.writeErrorReq(w, r, http.StatusInternalServerError, "save_failed", err)
			return
		}
		h.writeErrorReq(w, r, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	h.logger.SettingsUpdated()
	report := story.OutlineEntitySuggestionReport{BatchID: h.state.OutlineEntityBatchID, Status: h.state.OutlineEntityStatus, Suggestions: h.state.OutlineEntitySuggestions}
	h.logger.StoryEntitySuggestions(report)
	h.writeJSON(w, http.StatusOK, story.ProgressView(h.state))
}

func (h *Handlers) PostOutlineEntitiesRetry(w http.ResponseWriter, r *http.Request) {
	if !h.ensureProject(w, r) {
		return
	}
	var body struct {
		BatchID int `json:"batch_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		h.writeErrorReq(w, r, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if !h.tryStartTask() {
		h.writeErrorReq(w, r, http.StatusConflict, "task_running_wait")
		return
	}
	batchID := body.BatchID
	if batchID == 0 {
		batchID = h.state.OutlineEntityBatchID
	}
	if batchID == 0 && len(h.state.OutlineBatches) > 0 {
		batchID = h.state.OutlineBatches[len(h.state.OutlineBatches)-1].ID
	}
	batchExists := false
	for _, batch := range h.state.OutlineBatches {
		if batch.ID == batchID {
			batchExists = true
			break
		}
	}
	failed := h.state.OutlineEntityBatchStatuses[batchID] == "failed" || (h.state.OutlineEntityStatus == "failed" && h.state.OutlineEntityBatchID == batchID)
	if batchID <= 0 || !batchExists || !failed {
		h.endTask()
		h.writeErrorReq(w, r, http.StatusBadRequest, "outline_entity_retry_unavailable")
		return
	}
	go func() {
		defer h.endTask()
		task := "outline_entity_suggestions"
		h.logger.TaskStart(task)
		ctx := h.activateSkills(h.taskCtx, story.SkillScopeOutlineGenerate, true)
		err := story.RunOutlineEntitySuggestionCheck(ctx, h.apiCfg, h.cfg, h.state, h.settings, batchID, h.progressPath, h.logger)
		h.logger.TaskEnd(task, err == nil)
		h.broadcastProgress()
	}()
	h.writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

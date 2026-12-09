package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"showmethestory/internal/config"
	"showmethestory/internal/sse"
	"showmethestory/internal/story"
	"strings"
	"testing"
)

func TestGetStoryHistoryFiltersAndReturnsOnlyShortEvidence(t *testing.T) {
	h := NewHandlers(&config.APIConfig{}, "", sse.NewLogBroadcaster(), t.TempDir(), "test")
	defer h.logger.Close()
	h.projectName = "story"
	ch := story.ChapterState{Num: 1, Title: "星港来客", Outline: "PRIVATE_FULL_OUTLINE", Content: "PRIVATE_FULL_CHAPTER", Status: story.StatusAccepted}
	h.state.Chapters = []story.ChapterState{ch}
	revision := story.OutlineChapterRevision(ch)
	h.settings.StoryChanges = []story.SettingChange{
		{ID: 1, Kind: "characters", EntityID: "c_1", SourceKind: "outline", SourceRevision: revision, Source: story.MemoryReference{Chapter: 1, Quote: strings.Repeat("证", 300)}, Status: "applied"},
		{ID: 2, Kind: "worldview", EntityID: "w_1", SourceKind: "body", Source: story.MemoryReference{Chapter: 2, Quote: "old evidence"}, Status: "pending"},
	}
	res := httptest.NewRecorder()
	h.GetStoryHistory(res, httptest.NewRequest("GET", "/api/settings/story-history?chapter=1", nil))
	var items []struct {
		SourceStale bool                  `json:"source_stale"`
		Source      story.MemoryReference `json:"source"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if res.Code != 200 || len(items) != 1 || items[0].SourceStale || len([]rune(items[0].Source.Quote)) != 241 {
		t.Fatalf("unexpected filtered history: %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "PRIVATE_") {
		t.Fatal("story history returned full chapter content")
	}
	filtered := httptest.NewRecorder()
	h.GetStoryHistory(filtered, httptest.NewRequest("GET", "/api/settings/story-history?chapter=3", nil))
	if strings.TrimSpace(filtered.Body.String()) != "[]" {
		t.Fatalf("chapter filter ignored: %s", filtered.Body.String())
	}
}

func TestConfirmOutlineEntityRejectsStaleRevisionWithConflict(t *testing.T) {
	h := NewHandlers(&config.APIConfig{}, "", sse.NewLogBroadcaster(), t.TempDir(), "test")
	defer h.logger.Close()
	h.projectName = "story"
	h.progressPath = filepath.Join(t.TempDir(), "progress.json")
	h.settings = &story.ProjectSettings{}
	ch := story.ChapterState{Num: 1, Title: "旧标题", Outline: "旧大纲", Status: story.StatusPending}
	batch := story.OutlineBatch{ID: 1, StartCh: 1, EndCh: 1}
	h.state.Chapters = []story.ChapterState{ch}
	h.state.OutlineBatches = []story.OutlineBatch{batch}
	h.state.OutlineEntityBatchID = 1
	h.state.OutlineEntityStatus = "ready"
	h.state.OutlineEntitySuggestions = []story.OutlineEntitySuggestion{{ID: "b1-person-1", BatchID: 1, LocalID: "b1:person", Kind: "characters", Fields: map[string]any{"name": "林越"}, SourceChapter: 1, SourceRevision: story.OutlineChapterRevision(ch), Evidence: "林越", Status: "pending"}}
	h.state.Chapters[0].Outline = "已修改的大纲"
	res := httptest.NewRecorder()
	h.PostOutlineEntitiesConfirm(res, httptest.NewRequest("POST", "/api/outline/entities/confirm", strings.NewReader(`{"decisions":[{"id":"b1-person-1","decision":"accepted"}]}`)))
	if res.Code != 409 || !strings.Contains(res.Body.String(), "正文已变更") || len(h.settings.Characters) != 0 {
		t.Fatalf("stale candidate was not rejected: %d %s", res.Code, res.Body.String())
	}
}

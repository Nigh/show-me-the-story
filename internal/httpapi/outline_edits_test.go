package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"showmethestory/internal/config"
	"showmethestory/internal/sse"
	"showmethestory/internal/story"
)

func TestOutlineEditsSaveOnlyAfterReview(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "Alice has no key") {
			t.Error("review omitted unedited chapter")
		}
		result := `{"conflicts":[]}`
		if strings.Contains(string(body), "Alice uses her key") {
			result = `{"conflicts":[{"chapter":1,"other_chapter":3,"quote":"Alice uses her key","other_quote":"Alice has no key","reason":"key conflict"}]}`
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", result)
	}))
	defer server.Close()
	logger := sse.NewLogBroadcaster()
	defer logger.Close()
	h := NewHandlers(&config.APIConfig{BaseURL: server.URL}, "", logger, t.TempDir(), "test")
	h.projectName = "test"
	h.progressPath = filepath.Join(h.progDir, "progress.json")
	h.state.Chapters = []story.ChapterState{
		{Num: 1, Title: "one", Outline: "Alice walks", Status: story.StatusPending},
		{Num: 2, Title: "two", Outline: "Alice waits", Status: story.StatusPending},
		{Num: 3, Title: "three", Outline: "Alice has no key", Status: story.StatusAccepted},
	}
	revision := story.OutlineEditRevision(h.state)
	submit := func(outline string) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"revision": revision, "edits": []story.ChapterOutlineEdit{
			{Num: 1, Title: "One edited", Outline: outline}, {Num: 2, Title: "Two edited", Outline: "Alice finds an exit"},
		}})
		res := httptest.NewRecorder()
		h.PutChapterOutline(res, httptest.NewRequest("PUT", "/api/outline/edits", bytes.NewReader(body)))
		return res
	}
	if res := submit("Alice uses her key"); res.Code != 200 || !strings.Contains(res.Body.String(), `"saved":false`) || h.state.Chapters[1].Title != "two" {
		t.Fatalf("conflicted draft changed state: %d %s", res.Code, res.Body)
	}
	if res := submit("Alice knocks"); res.Code != 200 || h.state.Chapters[0].Outline != "Alice knocks" || h.state.Chapters[1].Title != "Two edited" {
		t.Fatalf("valid batch did not save: %d %s", res.Code, res.Body)
	}
	if res := submit("Alice knocks again"); res.Code != 409 || h.state.Chapters[0].Outline != "Alice knocks" {
		t.Fatalf("stale batch changed state: %d %s", res.Code, res.Body)
	}
}

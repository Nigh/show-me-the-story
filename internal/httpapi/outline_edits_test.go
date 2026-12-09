package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestStopCancelsOutlineReviewThroughRequestGate(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	logger := sse.NewLogBroadcaster()
	defer logger.Close()
	h := NewHandlers(&config.APIConfig{BaseURL: server.URL}, "", logger, t.TempDir(), "test")
	h.projectName = "test"
	h.progressPath = filepath.Join(h.progDir, "progress.json")
	h.state.Chapters = []story.ChapterState{{Num: 1, Title: "Old", Outline: "Original", Status: story.StatusPending}}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/outline/{num}", h.PutChapterOutline)
	mux.HandleFunc("POST /api/task/stop", h.PostTaskStop)
	handler := projectWriteMiddleware(mux)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	edit := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(edit, httptest.NewRequest("PUT", "/api/outline/1", strings.NewReader(`{"title":"New","outline":"New plot"}`)).WithContext(ctx))
		close(done)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("review did not start")
	}
	stop := httptest.NewRecorder()
	handler.ServeHTTP(stop, httptest.NewRequest("POST", "/api/task/stop", nil))
	<-done
	if stop.Code != http.StatusOK || edit.Code != http.StatusBadGateway || h.isTaskRunning() || h.state.Chapters[0].Title != "Old" {
		t.Fatalf("stop=%d edit=%d title=%q", stop.Code, edit.Code, h.state.Chapters[0].Title)
	}
}

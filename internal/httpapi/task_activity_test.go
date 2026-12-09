package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"showmethestory/internal/config"
	"showmethestory/internal/sse"
	"strings"
	"testing"
)

func TestStatusReturnsCurrentTaskActivitySnapshot(t *testing.T) {
	logger := sse.NewLogBroadcaster()
	defer logger.Close()
	h := NewHandlers(&config.APIConfig{}, "", logger, t.TempDir(), "test")
	if !h.tryStartTask() {
		t.Fatal("could not reserve test task")
	}
	logger.TaskStart("chapter_generation")
	logger.SetTaskPhase("waiting_model", 0)
	res := httptest.NewRecorder()
	h.GetStatus(res, httptest.NewRequest("GET", "/api/status", nil))
	var status struct {
		Running  bool                      `json:"is_task_running"`
		Activity *sse.TaskActivitySnapshot `json:"task_activity"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Running || status.Activity == nil || status.Activity.Task != "chapter_generation" || status.Activity.Phase != "waiting_model" {
		t.Fatalf("wrong hydrated task state: %s", res.Body.String())
	}
	if strings.Contains(res.Body.String(), "PRIVATE") {
		t.Fatal("task status leaked model or story content")
	}
	logger.TaskEnd("chapter_generation", true)
	h.endTask()
}

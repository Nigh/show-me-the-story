package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"showmethestory/internal/config"
	"showmethestory/internal/sse"
)

func TestAPIConfigReadOnly(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "api.json")
	original := `{"model":"saved"}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	h := NewHandlers(&config.APIConfig{Model: "saved"}, path, nil, root, "test")
	h.apiConfigEditable = false
	w := httptest.NewRecorder()
	h.PutAPIConfig(w, httptest.NewRequest(http.MethodPut, "/api/config/api", strings.NewReader(`{"model":"other"}`)))
	if w.Code != http.StatusForbidden {
		t.Fatalf("PUT returned %d: %s", w.Code, w.Body)
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != original || h.apiCfg.Model != "saved" {
		t.Fatalf("read-only request changed saved or active configuration: %v", err)
	}
	w = httptest.NewRecorder()
	h.GetAPIConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/api", nil))
	var result struct {
		Model    string
		Editable *bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Model != "saved" || result.Editable == nil || *result.Editable {
		t.Fatalf("unexpected GET response: %s (%v)", w.Body, err)
	}
}

func TestProjectsUseDeploymentRootAndNewSkillDefaults(t *testing.T) {
	root := t.TempDir()
	t.Setenv("STORY_PROJECT_DIR", "external")
	t.Setenv("STORY_DEFAULT_ENABLED_SKILLS", " custom, , second, custom ")
	logger := sse.NewLogBroadcaster()
	defer logger.Close()
	h := NewHandlers(config.DefaultAPIConfig(), "", logger, root, "test")
	w := httptest.NewRecorder()
	h.PostProject(w, httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(`{"name":"novel","language":"en"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("project creation failed: %s", w.Body)
	}
	projectDir := filepath.Join(root, "external", "novel")
	if _, err := os.Stat(filepath.Join(projectDir, "config.json")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STORY_DEFAULT_ENABLED_SKILLS", "different")
	if err := h.switchProject("novel"); err != nil {
		t.Fatal(err)
	}
	enabled := h.cfg.SkillConfig.EnabledSkills
	if h.projectDir() != projectDir || len(enabled) != 2 || !enabled["custom"] || !enabled["second"] {
		t.Fatalf("got project %q with skills %v", h.projectDir(), enabled)
	}
}

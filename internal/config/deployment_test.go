package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPIConfigEnvironmentOnlyInitializesNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.json")
	for key, value := range map[string]string{
		"STORY_API_KEY": "test-key", "STORY_API_BASE_URL": "https://example.test",
		"STORY_API_MODEL": "test-model", "STORY_API_URL_STRICT": "true",
		"STORY_API_HTTP_TIMEOUT_SECONDS": "90", "STORY_API_CONTEXT_BUDGET_TOKENS": "64000",
		"STORY_API_MAX_TOKENS": "10000", "STORY_API_MANUAL_CONTEXT": "",
		"STORY_API_MANUAL_OUTPUT": "false",
	} {
		t.Setenv(key, value)
	}
	want := APIConfig{
		APIKey: "test-key", BaseURL: "https://example.test", Model: "test-model",
		URLStrict: true, HTTPTimeoutSeconds: 90, ContextBudgetTokens: 64000,
		MaxTokens: 10000, ManualContext: true,
	}
	cfg, err := LoadAPIConfig(path)
	if err != nil || cfg == nil || *cfg != want {
		t.Fatalf("initialized configuration did not match: err=%v", err)
	}
	t.Setenv("STORY_API_KEY", "different-key")
	t.Setenv("STORY_API_HTTP_TIMEOUT_SECONDS", "invalid")
	cfg, err = LoadAPIConfig(path)
	if err != nil || cfg == nil || *cfg != want {
		t.Fatalf("saved configuration did not retain precedence: err=%v", err)
	}
}

func TestAPIConfigInvalidEnvironmentDoesNotCreateFile(t *testing.T) {
	for _, key := range []string{"STORY_API_MAX_TOKENS", "STORY_API_URL_STRICT"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "invalid")
			path := filepath.Join(t.TempDir(), "api.json")
			if _, err := LoadAPIConfig(path); err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "invalid") {
				t.Fatalf("expected error naming only the variable, got %v", err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("expected no api.json, stat error = %v", err)
			}
		})
	}
}

func TestAPIConfigEditable(t *testing.T) {
	for _, tc := range []struct {
		value   string
		want    bool
		wantErr bool
	}{{"", true, false}, {"false", false, false}, {"invalid", false, true}} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("STORY_API_CONFIG_EDITABLE", tc.value)
			got, err := APIConfigEditable()
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("got (%t, %v)", got, err)
			}
		})
	}
}

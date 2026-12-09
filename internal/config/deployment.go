package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DataPath resolves a deployment directory relative to the program data directory.
func DataPath(progDir, variable, fallback string) string {
	path := os.Getenv(variable)
	if path == "" {
		path = fallback
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(progDir, path)
}

func APIConfigEditable() (bool, error) {
	return envBool("STORY_API_CONFIG_EDITABLE", true)
}

func envBool(name string, fallback bool) (bool, error) {
	if value := os.Getenv(name); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return false, fmt.Errorf("%s must be a boolean", name)
		}
		return parsed, nil
	}
	return fallback, nil
}

func initialAPIConfig() (*APIConfig, error) {
	cfg := DefaultAPIConfig()
	cfg.APIKey = os.Getenv("STORY_API_KEY")
	cfg.BaseURL = os.Getenv("STORY_API_BASE_URL")
	cfg.Model = os.Getenv("STORY_API_MODEL")

	for _, field := range []struct {
		name   string
		dest   *int
		manual *bool
	}{
		{"STORY_API_HTTP_TIMEOUT_SECONDS", &cfg.HTTPTimeoutSeconds, nil},
		{"STORY_API_CONTEXT_BUDGET_TOKENS", &cfg.ContextBudgetTokens, &cfg.ManualContext},
		{"STORY_API_MAX_TOKENS", &cfg.MaxTokens, &cfg.ManualOutput},
	} {
		if value := os.Getenv(field.name); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%s must be a positive integer", field.name)
			}
			*field.dest = n
			if field.manual != nil {
				*field.manual = true
			}
		}
	}
	for _, field := range []struct {
		name string
		dest *bool
	}{
		{"STORY_API_URL_STRICT", &cfg.URLStrict},
		{"STORY_API_MANUAL_CONTEXT", &cfg.ManualContext},
		{"STORY_API_MANUAL_OUTPUT", &cfg.ManualOutput},
	} {
		value, err := envBool(field.name, *field.dest)
		if err != nil {
			return nil, err
		}
		*field.dest = value
	}
	return cfg, nil
}

func DefaultEnabledSkills() map[string]bool {
	enabled := make(map[string]bool)
	for _, id := range strings.Split(os.Getenv("STORY_DEFAULT_ENABLED_SKILLS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			enabled[id] = true
		}
	}
	return enabled
}

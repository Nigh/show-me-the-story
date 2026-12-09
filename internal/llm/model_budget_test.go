package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"showmethestory/internal/config"
)

func TestResolveModelBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models/example":
			fmt.Fprint(w, `{"context_window":24576}`)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"example","max_output_tokens":9000}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := &config.APIConfig{BaseURL: server.URL, Model: "example"}
	if err := ResolveModelBudget(context.Background(), cfg); err != nil || cfg.MaxTokens != 9000 || cfg.ContextBudgetTokens != 24576 {
		t.Fatalf("metadata did not set budget: %+v, %v", cfg, err)
	}

	cfg.ManualOutput = true
	cfg.MaxTokens = 8192
	if err := ResolveModelBudget(context.Background(), cfg); err != nil || cfg.MaxTokens != 8192 {
		t.Fatalf("valid manual output was not retained: %+v, %v", cfg, err)
	}
	cfg.MaxTokens = 9001
	if err := ResolveModelBudget(context.Background(), cfg); err != ErrModelBudget || !cfg.BudgetInvalid {
		t.Fatalf("output beyond provider limit was allowed: %+v, %v", cfg, err)
	}
}

func TestModelBudgetMinimum(t *testing.T) {
	for _, tt := range []struct {
		name string
		info ModelInfo
		want int
	}{
		{"unreported", ModelInfo{}, 32768},
		{"minimum window", ModelInfo{ContextWindow: 20480}, 8192},
		{"too small", ModelInfo{ContextWindow: 20479}, 0},
		{"output too small", ModelInfo{MaxOutputTokens: 8191}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var cfg config.APIConfig
			err := applyModelBudget(&cfg, tt.info)
			if tt.want == 0 {
				if err != ErrModelBudget || validateContextBudget(&cfg, nil) != ErrModelBudget {
					t.Fatal("invalid budget did not block requests")
				}
			} else if err != nil || cfg.MaxTokens != tt.want || PromptInputBudget(&cfg) < MinModelTokens {
				t.Fatalf("unexpected budget: %+v, %v", cfg, err)
			}
		})
	}
}

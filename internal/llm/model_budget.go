package llm

import (
	"context"
	"errors"
	"strings"

	"showmethestory/internal/config"
)

const MinModelTokens = 8192

var ErrModelBudget = errors.New("model token budget is invalid; see API settings")

func contextMargin(window int) int {
	return max(4096, window/20)
}

// ResolveModelBudget recomputes automatic values using the current endpoint.
func ResolveModelBudget(ctx context.Context, cfg *config.APIConfig) error {
	info := fetchModelBudget(ctx, cfg)
	if (info.ContextWindow <= 0 || info.MaxOutputTokens <= 0) && strings.TrimSpace(cfg.Model) != "" && ctx.Err() == nil {
		if models, err := FetchModels(ctx, cfg); err == nil {
			for _, model := range models {
				if model.ID == cfg.Model {
					if info.ContextWindow <= 0 {
						info.ContextWindow = model.ContextWindow
					}
					if info.MaxOutputTokens <= 0 {
						info.MaxOutputTokens = model.MaxOutputTokens
					}
					break
				}
			}
		}
	}
	return applyModelBudget(cfg, info)
}

func applyModelBudget(cfg *config.APIConfig, info ModelInfo) error {
	cfg.ProviderContext, cfg.ProviderOutput = info.ContextWindow, info.MaxOutputTokens
	if !cfg.ManualContext {
		cfg.ContextBudgetTokens = config.DefaultContextBudgetTokens
		if info.ContextWindow > 0 {
			cfg.ContextBudgetTokens = info.ContextWindow
		}
	}
	window := cfg.ContextBudgetTokens
	outputCap := 0
	if window > 0 {
		outputCap = max(0, window-contextMargin(window)-MinModelTokens)
	}
	if info.MaxOutputTokens > 0 {
		outputCap = min(outputCap, info.MaxOutputTokens)
	}
	if !cfg.ManualOutput {
		cfg.MaxTokens = min(config.DefaultMaxTokens, outputCap)
	}
	cfg.BudgetInvalid = cfg.MaxTokens < MinModelTokens || cfg.MaxTokens > outputCap ||
		(info.ContextWindow > 0 && window > info.ContextWindow)
	if cfg.BudgetInvalid {
		return ErrModelBudget
	}
	return nil
}

package story

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"showmethestory/internal/config"
)

func TestOutlineEditReviewLongStoryChecksCrossSectionEvidence(t *testing.T) {
	cfg := config.DefaultConfigForLang("en")
	state := &Progress{}
	for i := 1; i <= 30; i++ {
		var outline strings.Builder
		for j := 0; j < 45; j++ {
			fmt.Fprintf(&outline, "Scene %d in town %d has event %d. ", j, i, i*j)
		}
		if i == 1 {
			outline.WriteString("The lighthouse is permanently demolished.")
		}
		if i == 30 {
			outline.WriteString("The original lighthouse still stands.")
		}
		state.Chapters = append(state.Chapters, ChapterState{Num: i, Title: fmt.Sprintf("Chapter %d", i), Outline: outline.String()})
	}
	summaries, reviews := 0, 0
	api := batchAPI(t, func(prompt string) string {
		if strings.Contains(prompt, "Planning summaries") {
			reviews++
			if strings.Contains(prompt, "permanently demolished") && strings.Contains(prompt, "still stands") {
				return `{"conflicts":[{"chapter":1,"other_chapter":30,"quote":"permanently demolished","other_quote":"still stands","reason":"same lighthouse"}]}`
			}
			return `{"conflicts":[]}`
		}
		summaries++
		return "Lighthouse chronology matters."
	})
	api.ContextBudgetTokens = 50000
	api.MaxTokens = 8192
	conflicts, err := CheckOutlineEdits(context.Background(), api, cfg, state)
	if err != nil || len(conflicts) != 1 || summaries < 3 || reviews == 0 {
		t.Fatalf("cross section conflict missing: conflicts=%+v summaries=%d reviews=%d err=%v", conflicts, summaries, reviews, err)
	}
}

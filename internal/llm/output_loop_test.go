package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"showmethestory/internal/config"
)

func TestOutputLoopRetry(t *testing.T) {
	for _, repeatAgain := range []bool{false, true} {
		t.Run(fmt.Sprint(repeatAgain), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				content := "正常的短段落。"
				if call == 1 || repeatAgain {
					content = strings.Repeat("重复情节。", 120)
				}
				for _, ch := range content {
					encoded, _ := json.Marshal(string(ch))
					fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", encoded)
				}
				fmt.Fprintln(w, "data: [DONE]")
			}))
			defer server.Close()

			var preview string
			resets := 0
			result, err := CallAPIStreamMessages(context.Background(), &config.APIConfig{BaseURL: server.URL}, nil, func(chunk string) {
				if chunk == "" {
					preview = ""
					resets++
				} else {
					preview += chunk
				}
			})
			if calls.Load() != 2 {
				t.Fatalf("got %d requests, want 2", calls.Load())
			}
			if repeatAgain {
				if !errors.Is(err, errOutputLoop) || !IsFatalAPIError(err) || result.Content != "" || preview != "" || resets != 2 {
					t.Fatalf("repeated response survived: result=%+v err=%v resets=%d", result, err, resets)
				}
			} else if err != nil || result.Content != "正常的短段落。" || result.Content != preview || resets != 1 {
				t.Fatalf("retry preview mismatch: result=%+v err=%v resets=%d", result, err, resets)
			}
		})
	}
}

func TestOutputLoopIgnoresWhitespaceAndBriefRepetition(t *testing.T) {
	if new(outputLoopDetector).append(strings.Repeat(" ", 8000) + strings.Repeat("敲门。", 10)) {
		t.Fatal("ordinary repetition detected as an output loop")
	}
}

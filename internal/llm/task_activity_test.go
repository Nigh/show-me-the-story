package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"showmethestory/internal/config"
	"showmethestory/internal/sse"
	"testing"
	"time"
)

func TestStreamingRequestReportsHTTPPhases(t *testing.T) {
	requestReceived := make(chan struct{})
	firstChunkSent := make(chan struct{})
	metadataSent := make(chan struct{})
	sendContent := make(chan struct{})
	startResponse := make(chan struct{})
	finishResponse := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		close(requestReceived)
		<-startResponse
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		fmt.Fprint(w, `data: {"choices":[{"delta":{"role":"assistant"}}]}`+"\n\n")
		flusher.Flush()
		close(metadataSent)
		<-sendContent
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hello"}}]}`+"\n\n")
		flusher.Flush()
		close(firstChunkSent)
		<-finishResponse
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	logger := sse.NewLogBroadcaster()
	defer logger.Close()
	events := logger.Subscribe()
	defer logger.Unsubscribe(events)
	logger.TaskStart("chapter_generation")
	ctx, _ := WithTaskTokens(context.Background(), logger)
	api := &config.APIConfig{BaseURL: server.URL, Model: "test", MaxTokens: 100, ContextBudgetTokens: 10000, HTTPTimeoutSeconds: 10}
	result := make(chan error, 1)
	go func() {
		_, err := CallAPIStreamMessages(ctx, api, []Message{{Role: "user", Content: "hello"}}, nil)
		result <- err
	}()
	defer func() {
		select {
		case <-startResponse:
		default:
			close(startResponse)
		}
		select {
		case <-sendContent:
		default:
			close(sendContent)
		}
		select {
		case <-finishResponse:
		default:
			close(finishResponse)
		}
	}()

	select {
	case <-requestReceived:
	case <-time.After(5 * time.Second):
		t.Fatal("request was not sent")
	}
	waitForPhase(t, logger, "waiting_model")
	close(startResponse)
	select {
	case <-metadataSent:
	case <-time.After(5 * time.Second):
		t.Fatal("response metadata was not sent")
	}
	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
waiting:
	for {
		select {
		case event := <-events:
			if activity, ok := event.Data.(*sse.TaskActivitySnapshot); ok && activity.Phase == "receiving" {
				t.Fatal("response metadata was reported as model output")
			}
		case <-timer.C:
			break waiting
		}
	}
	close(sendContent)
	select {
	case <-firstChunkSent:
	case <-time.After(5 * time.Second):
		t.Fatal("model response did not start")
	}
	waitForPhase(t, logger, "receiving")
	close(finishResponse)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not finish")
	}
	waitForPhase(t, logger, "post_processing")
	seen := map[string]bool{}
	tokenEvents := 0
	for len(events) > 0 {
		event := <-events
		if event.Event == "token_usage" {
			tokenEvents++
		}
		if event.Event == "task_activity" {
			if activity, ok := event.Data.(*sse.TaskActivitySnapshot); ok {
				seen[activity.Phase] = true
			}
		}
	}
	if tokenEvents < 2 {
		t.Fatal("expected immediate first-output usage and final usage")
	}
	for _, phase := range []string{"receiving", "post_processing"} {
		if !seen[phase] {
			t.Fatalf("missing %s activity phase in %v", phase, seen)
		}
	}
}

func waitForPhase(t *testing.T, logger *sse.LogBroadcaster, phase string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if activity := logger.CurrentTaskActivity(); activity != nil && activity.Phase == phase {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("phase %s was not reported: %+v", phase, logger.CurrentTaskActivity())
}

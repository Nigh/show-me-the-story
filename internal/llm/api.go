package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"showmethestory/internal/config"
	"showmethestory/internal/devlog"
	"showmethestory/internal/sse"
	"strings"
	"time"
)

type ChatRequest struct {
	Model         string         `json:"model"`
	Messages      []Message      `json:"messages"`
	Stream        bool           `json:"stream,omitempty"`
	StreamOptions *streamOptions `json:"stream_options,omitempty"`
	MaxTokens     int            `json:"max_tokens,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type tokenUsage struct {
	PromptDetails struct {
		Cached *int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CacheHit         *int `json:"prompt_cache_hit_tokens"`
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	TotalTokens      int  `json:"total_tokens"`
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatResponse struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage *tokenUsage `json:"usage,omitempty"`
}

// CompletionResult is the normalized result of a chat completion call.
type CompletionResult struct {
	Content      string
	FinishReason string // e.g. "stop", "length"
}

// A server-side output limit will not recover by retrying the same request.
type outputLimitError struct{ maxTokens int }

type contextBudgetError struct{ prompt, budget int }

func (e *contextBudgetError) Error() string {
	return fmt.Sprintf("estimated prompt size %d tokens exceeds context input budget %d; reduce project context or increase the configured context window", e.prompt, e.budget)
}

func (e *outputLimitError) Error() string {
	return fmt.Sprintf("API output truncated (finish_reason=length, requested max_tokens=%d); check provider output/reasoning limits or reduce the requested batch size", e.maxTokens)
}

func completionText(result CompletionResult, err error, maxTokens int) (string, error) {
	if err == nil && result.FinishReason == "length" {
		err = &outputLimitError{maxTokens: maxTokens}
	}
	return result.Content, err
}

func hasAPIVersionSegment(u string) bool {
	for _, seg := range strings.Split(u, "/") {
		if len(seg) >= 2 && seg[0] == 'v' && seg[1] >= '0' && seg[1] <= '9' {
			return true
		}
	}
	return false
}

// resolveChatCompletionsURL builds the POST endpoint from base_url and url_strict.
// Must stay in sync with frontend/src/lib/apiUrl.js.
func resolveChatCompletionsURL(base string, strict bool) string {
	base = strings.TrimSpace(base)
	base = strings.TrimSuffix(base, "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strict {
		return base + "/chat/completions"
	}
	if hasAPIVersionSegment(base) {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

func resolveAPIBase(base string, strict bool) string {
	u := resolveChatCompletionsURL(base, strict)
	return strings.TrimSuffix(u, "/chat/completions")
}

func normalizeURL(apiCfg *config.APIConfig) string {
	if apiCfg == nil {
		return ""
	}
	return resolveChatCompletionsURL(apiCfg.BaseURL, apiCfg.URLStrict)
}

// EnsureContextBudget fills an unset budget and clamps configured values to a
// smaller model-reported window. A deliberate smaller user limit is retained.
func EnsureContextBudget(apiCfg *config.APIConfig) {
	if apiCfg == nil {
		return
	}
	if window := FetchModelContextWindow(apiCfg); window > 0 {
		if apiCfg.ContextBudgetTokens <= 0 || apiCfg.ContextBudgetTokens > window {
			apiCfg.ContextBudgetTokens = window
		}
	} else if apiCfg.ContextBudgetTokens <= 0 {
		apiCfg.ContextBudgetTokens = config.DefaultContextBudgetTokens
	}
}

// FetchModelContextWindow 从 API 的 /models 端点获取指定模型的上下文窗口大小。
// 成功返回 context_window > 0，失败返回 0（调用方应使用默认值）。
func FetchModelContextWindow(apiCfg *config.APIConfig) int {
	return fetchModelBudget(context.Background(), apiCfg).ContextWindow
}

func fetchModelBudget(ctx context.Context, apiCfg *config.APIConfig) ModelInfo {
	if apiCfg == nil || strings.TrimSpace(apiCfg.BaseURL) == "" || strings.TrimSpace(apiCfg.Model) == "" {
		return ModelInfo{}
	}
	modelsURL := resolveAPIBase(apiCfg.BaseURL, apiCfg.URLStrict) + "/models/" + apiCfg.Model

	devlog.RegisterSecret(apiCfg.APIKey)
	diagnostic := beginRequest(ctx, "GET", modelsURL, apiCfg.Model, false, "operation", "model_context")
	var requestErr error
	defer func() { diagnostic.finish(requestErr) }()
	req, err := http.NewRequestWithContext(ctx, "GET", modelsURL, nil)
	if err != nil {
		requestErr = safeFailure("invalid model endpoint", err)
		return ModelInfo{}
	}
	if apiCfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiCfg.APIKey)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		requestErr = safeFailure("model context request", err)
		return ModelInfo{}
	}
	defer resp.Body.Close()
	diagnostic.status = resp.StatusCode
	if resp.StatusCode != 200 {
		requestErr = readAPIStatusError(resp.StatusCode, resp.Body)
		return ModelInfo{}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		requestErr = safeFailure("read model context", err)
		return ModelInfo{}
	}

	var result struct {
		ModelInfo
		ContextLength int `json:"context_length"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		requestErr = errors.New("invalid model context response")
		return ModelInfo{}
	}
	if result.ContextWindow <= 0 {
		result.ContextWindow = max(0, result.ContextLength)
	}
	result.MaxOutputTokens = max(0, result.MaxOutputTokens)
	return result.ModelInfo
}

func ValidateConfig(apiCfg *config.APIConfig) error {
	if strings.TrimSpace(apiCfg.BaseURL) == "" {
		return fmt.Errorf("API Base URL 未配置")
	}
	if strings.TrimSpace(apiCfg.Model) == "" {
		return fmt.Errorf("Model 未配置")
	}
	return nil
}

func IsFatalAPIError(err error) bool {
	if err == nil {
		return false
	}
	var limit *outputLimitError
	if errors.As(err, &limit) {
		return true
	}
	var budget *contextBudgetError
	if errors.As(err, &budget) {
		return true
	}
	var status *apiStatusError
	if errors.As(err, &status) {
		return status.status == 401 || status.status == 403 || status.status == 404
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, errOutputLoop) || errors.Is(err, ErrModelBudget) {
		return true
	}
	if kind := safeErrorKind(err); kind == "connection refused" || kind == "no such host" {
		return true
	}
	msg := err.Error()
	// 注意：不要把所有 "dial tcp" 都当作致命错误——
	// "dial tcp ... i/o timeout" 等临时网络故障应当重试。
	if strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "no such host") {
		return true
	}
	if strings.Contains(msg, "状态码: 401") ||
		strings.Contains(msg, "状态码: 403") ||
		strings.Contains(msg, "状态码: 404") {
		return true
	}
	if strings.Contains(msg, "context canceled") {
		return true
	}
	return false
}

// PromptInputBudget reserves output capacity and a small provider/tokenizer
// margin. Estimates deliberately use the project's conservative rune ratio.
func PromptInputBudget(apiCfg *config.APIConfig) int {
	window := config.DefaultContextBudgetTokens
	output := config.DefaultMaxTokens
	if apiCfg != nil {
		if apiCfg.ContextBudgetTokens > 0 {
			window = apiCfg.ContextBudgetTokens
		}
		if apiCfg.MaxTokens > 0 {
			output = apiCfg.MaxTokens
		}
	}
	margin := contextMargin(window)
	return max(0, window-output-margin)
}

func validateContextBudget(apiCfg *config.APIConfig, messages []Message) error {
	if apiCfg != nil && apiCfg.BudgetInvalid {
		return ErrModelBudget
	}
	prompt := EstimateTokensFromRunes(countMessageRunes(messages))
	budget := PromptInputBudget(apiCfg)
	if prompt > budget {
		return &contextBudgetError{prompt: prompt, budget: budget}
	}
	return nil
}

func CallAPI(ctx context.Context, apiCfg *config.APIConfig, system, user string) (string, error) {
	return CallAPIMessages(ctx, apiCfg, []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	})
}

// CallAPIMessages 以完整的多轮消息数组调用 API。
// 内部优先走流式并缓冲全文，使 token 计数在等待期间也能更新；流式不可用时回退同步请求。
func CallAPIMessages(ctx context.Context, apiCfg *config.APIConfig, messages []Message) (string, error) {
	messages = applyPromptAddon(ctx, messages)
	result, err := CallAPIStreamMessages(ctx, apiCfg, messages, nil)
	if err == nil && result.Content != "" {
		return completionText(result, nil, apiCfg.MaxTokens)
	}
	if ctx.Err() != nil {
		if result.Content != "" {
			return result.Content, ctx.Err()
		}
		return "", ctx.Err()
	}
	if result.Content != "" {
		return result.Content, err
	}
	if err != nil && IsFatalAPIError(err) {
		return "", err
	}
	// Fall back only before any stream content has been received.
	syncResult, syncErr := CallAPIMessagesSync(ctx, apiCfg, messages)
	return completionText(syncResult, syncErr, apiCfg.MaxTokens)
}

// CallAPIMessagesSync 同步 HTTP 调用（仅作流式失败时的回退）。
func CallAPIMessagesSync(ctx context.Context, apiCfg *config.APIConfig, messages []Message) (CompletionResult, error) {
	result, err := callAPIMessagesSync(ctx, apiCfg, messages)
	if errors.Is(err, errOutputLoop) && ctx.Err() == nil {
		return callAPIMessagesSync(ctx, apiCfg, messages)
	}
	return result, err
}

func callAPIMessagesSync(ctx context.Context, apiCfg *config.APIConfig, messages []Message) (result CompletionResult, err error) {
	if err := validateContextBudget(apiCfg, messages); err != nil {
		return CompletionResult{}, err
	}
	fullURL := normalizeURL(apiCfg)
	devlog.RegisterSecret(apiCfg.APIKey)
	diagnostic := beginRequest(ctx, "POST", fullURL, apiCfg.Model, false,
		"operation", "chat", "input_budget", PromptInputBudget(apiCfg),
		"input_messages", len(messages), "max_tokens", apiCfg.MaxTokens)
	defer func() { diagnostic.complete(result, err) }()
	tracker := TaskTokensFromContext(ctx)
	tracker.beginCall(messages)
	defer tracker.SetPhase("post_processing", 0)

	reqBody := ChatRequest{
		Model:     apiCfg.Model,
		Messages:  messages,
		MaxTokens: apiCfg.MaxTokens,
	}

	bts, err := json.Marshal(reqBody)
	if err != nil {
		return CompletionResult{}, safeFailure("encode API request", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", fullURL, bytes.NewBuffer(bts))
	if err != nil {
		return CompletionResult{}, safeFailure("invalid API endpoint", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if apiCfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiCfg.APIKey)
	}

	timeout := time.Duration(apiCfg.HTTPTimeoutSeconds) * time.Second
	client := &http.Client{Timeout: timeout}
	if tracker != nil {
		tracker.SetPhase("sending", 0)
	}
	trace := &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) {
			if tracker != nil {
				tracker.SetPhase("waiting_model", 0)
			}
		},
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	resp, err := client.Do(req)
	if err != nil {
		return CompletionResult{}, safeFailure("API request", err)
	}
	defer resp.Body.Close()
	diagnostic.status = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		return CompletionResult{}, readAPIStatusError(resp.StatusCode, resp.Body)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return CompletionResult{}, safeFailure("read API response", err)
	}

	var chatResp ChatResponse
	if err := json.Unmarshal(bodyBytes, &chatResp); err != nil {
		return CompletionResult{}, safeFailure("invalid API JSON response", err)
	}

	diagnostic.usage = chatResp.Usage
	if len(chatResp.Choices) > 0 {
		content := chatResp.Choices[0].Message.Content
		if tracker != nil {
			if chatResp.Usage != nil {
				tracker.finishCall(chatResp.Usage.PromptTokens, chatResp.Usage.CompletionTokens, true, messages, content)
			} else {
				tracker.finishCall(0, 0, false, messages, content)
			}
		}
		if new(outputLoopDetector).append(content) {
			return CompletionResult{}, errOutputLoop
		}
		return CompletionResult{Content: content, FinishReason: chatResp.Choices[0].FinishReason}, nil
	}
	return CompletionResult{}, fmt.Errorf("接口未响应有效 Choices 文本")
}

func CallAPIWithRetry(ctx context.Context, apiCfg *config.APIConfig, system, user string) string {
	retryCount := 0
	for {
		if ctx.Err() != nil {
			return ""
		}
		result, err := CallAPI(ctx, apiCfg, system, user)
		if err == nil && result != "" {
			return result
		}
		if IsFatalAPIError(err) {
			fmt.Printf(" ❌ [致命错误] %v，不再重试\n", err)
			return ""
		}

		retryCount++
		waitTime := RetryWaitTime(retryCount)
		if tracker := TaskTokensFromContext(ctx); tracker != nil {
			tracker.SetPhase("retry_wait", waitTime)
		}
		fmt.Printf(" ⚠️ [错误] API调用失败: %v。第 %d 次重试，等待 %ds 后重试...\n", err, retryCount, waitTime)
		select {
		case <-time.After(time.Duration(waitTime) * time.Second):
		case <-ctx.Done():
			return ""
		}
	}
}

func CallAPIWithRetryLog(ctx context.Context, apiCfg *config.APIConfig, system, user string, logger *sse.LogBroadcaster) string {
	retryCount := 0
	for {
		if ctx.Err() != nil {
			return ""
		}
		result, err := CallAPI(ctx, apiCfg, system, user)
		if err == nil && result != "" {
			return result
		}
		if IsFatalAPIError(err) {
			logger.ErrorKey("log.fatal_no_retry", err)
			return ""
		}

		retryCount++
		waitTime := RetryWaitTime(retryCount)
		if tracker := TaskTokensFromContext(ctx); tracker != nil {
			tracker.SetPhase("retry_wait", waitTime)
		}
		logger.WarnKey("log.api_retry", err, retryCount, waitTime)
		select {
		case <-time.After(time.Duration(waitTime) * time.Second):
		case <-ctx.Done():
			return ""
		}
	}
}

func RetryWaitTime(retry int) int {
	if retry > 6 {
		return 30
	}
	return retry * 5
}

type streamDelta struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *tokenUsage `json:"usage,omitempty"`
}

func CallAPIStream(ctx context.Context, apiCfg *config.APIConfig, system, user string, onChunk func(string)) (string, error) {
	result, err := CallAPIStreamMessages(ctx, apiCfg, []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}, onChunk)
	return completionText(result, err, apiCfg.MaxTokens)
}

// CallAPIStreamMessages 以完整的多轮消息数组调用 API（流式）。
// An empty chunk tells the consumer to discard the current preview.
func CallAPIStreamMessages(ctx context.Context, apiCfg *config.APIConfig, messages []Message, onChunk func(string)) (CompletionResult, error) {
	result, err := callAPIStreamMessages(ctx, apiCfg, messages, onChunk)
	if errors.Is(err, errOutputLoop) && ctx.Err() == nil {
		if onChunk != nil {
			onChunk("")
		}
		result, err = callAPIStreamMessages(ctx, apiCfg, messages, onChunk)
		if errors.Is(err, errOutputLoop) && onChunk != nil {
			onChunk("")
		}
	}
	return result, err
}

func callAPIStreamMessages(ctx context.Context, apiCfg *config.APIConfig, messages []Message, onChunk func(string)) (result CompletionResult, err error) {
	if err := validateContextBudget(apiCfg, messages); err != nil {
		return CompletionResult{}, err
	}
	fullURL := normalizeURL(apiCfg)
	devlog.RegisterSecret(apiCfg.APIKey)
	diagnostic := beginRequest(ctx, "POST", fullURL, apiCfg.Model, true,
		"operation", "chat", "input_budget", PromptInputBudget(apiCfg),
		"input_messages", len(messages), "max_tokens", apiCfg.MaxTokens)
	defer func() { diagnostic.complete(result, err) }()
	tracker := TaskTokensFromContext(ctx)
	tracker.beginCall(messages)
	defer tracker.SetPhase("post_processing", 0)

	reqBody := ChatRequest{
		Model:         apiCfg.Model,
		Messages:      messages,
		Stream:        true,
		StreamOptions: &streamOptions{IncludeUsage: true},
		MaxTokens:     apiCfg.MaxTokens,
	}

	bts, err := json.Marshal(reqBody)
	if err != nil {
		return CompletionResult{}, safeFailure("encode API request", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", fullURL, bytes.NewBuffer(bts))
	if err != nil {
		return CompletionResult{}, safeFailure("invalid API endpoint", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if apiCfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiCfg.APIKey)
	}

	timeout := time.Duration(apiCfg.HTTPTimeoutSeconds) * time.Second
	client := &http.Client{Timeout: timeout}
	if tracker != nil {
		tracker.SetPhase("sending", 0)
	}
	trace := &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) {
			if tracker != nil {
				tracker.SetPhase("waiting_model", 0)
			}
		},
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	resp, err := client.Do(req)
	if err != nil {
		return CompletionResult{}, safeFailure("API request", err)
	}
	defer resp.Body.Close()
	diagnostic.status = resp.StatusCode

	if resp.StatusCode != http.StatusOK {
		return CompletionResult{}, readAPIStatusError(resp.StatusCode, resp.Body)
	}

	var fullContent strings.Builder
	var loop outputLoopDetector
	loopDetected := false
	reader := bufio.NewReader(resp.Body)
	var streamUsage *tokenUsage
	var finishReason string
	var readErr error
	done := false

	for readErr == nil {
		if ctx.Err() != nil {
			return CompletionResult{Content: fullContent.String(), FinishReason: finishReason}, ctx.Err()
		}
		var line string
		line, readErr = reader.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			done = true
			break
		}

		var delta streamDelta
		if err := json.Unmarshal([]byte(data), &delta); err != nil {
			readErr = safeFailure("invalid SSE JSON", err)
			break
		}
		if delta.Usage != nil {
			streamUsage = delta.Usage
			diagnostic.usage = streamUsage
		}
		if len(delta.Choices) > 0 {
			if delta.Choices[0].FinishReason != "" {
				finishReason = delta.Choices[0].FinishReason
			}
			if delta.Choices[0].Delta.Content != "" {
				chunk := delta.Choices[0].Delta.Content
				first := fullContent.Len() == 0
				if first {
					diagnostic.attrs = append(diagnostic.attrs, "first_chunk_ms", time.Since(diagnostic.started).Milliseconds())
				}
				fullContent.WriteString(chunk)
				if tracker != nil {
					tracker.updateStreamContent(fullContent.String(), first)
					if first {
						tracker.SetPhase("receiving", 0)
					}
				}
				if loopDetected = loop.append(chunk); loopDetected {
					break
				}
				if onChunk != nil {
					onChunk(chunk)
				}
			}
		}
	}

	content := fullContent.String()
	if tracker != nil {
		if streamUsage != nil {
			tracker.finishCall(streamUsage.PromptTokens, streamUsage.CompletionTokens, true, messages, content)
		} else {
			tracker.finishCall(0, 0, false, messages, content)
		}
	}
	if loopDetected {
		return CompletionResult{}, errOutputLoop
	}
	completion := CompletionResult{Content: content, FinishReason: finishReason}
	if ctx.Err() != nil {
		return completion, ctx.Err()
	}
	if readErr != nil && readErr != io.EOF {
		return completion, fmt.Errorf("stream interrupted after %d bytes: %w", len(content), safeFailure("read stream", readErr))
	}
	if !done && finishReason == "" {
		return completion, fmt.Errorf("stream ended without finish_reason or [DONE] after %d bytes: %w", len(content), io.ErrUnexpectedEOF)
	}
	if content == "" {
		return completion, fmt.Errorf("流式响应为空")
	}
	return completion, nil
}

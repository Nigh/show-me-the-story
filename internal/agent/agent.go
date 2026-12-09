package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"showmethestory/internal/config"
	"showmethestory/internal/fsutil"
	"showmethestory/internal/i18n"
	"showmethestory/internal/llm"
	"showmethestory/internal/sse"
	"showmethestory/internal/story"
	"strings"
	"unicode/utf8"
)

type Tool struct {
	Name        string
	Description string
	Parameters  string
	Execute     func(args json.RawMessage, ctx *AgentContext) (string, error)
}

type AgentContext struct {
	APICfg       *config.APIConfig
	Settings     *story.ProjectSettings
	SettingsPath string
	State        *story.Progress
	Config       *config.Config
	Skills       []story.Skill
	Logger       *sse.LogBroadcaster
	ContextPage  string
	ProgressPath string
	CfgPath      string
	SessionsDir  string
	ProjectDir   string
	StartAsync   func(taskName string, fn func(goCtx context.Context) error)
	toolMsgKey   string
	toolMsgArgs  []string
}

type AgentStep struct {
	Role           string
	Content        string
	ToolCall       *ToolCall
	ToolResult     string
	ToolResultKey  string
	ToolResultArgs []string
}

// ToolCall lives in story because persisted chat messages embed it.
type ToolCall = story.ToolCall

func RunAgentLoop(goCtx context.Context, ctx *AgentContext, userMessage string, history []AgentStep, maxSteps int) (string, []AgentStep, error) {
	tools := getBuiltinTools()
	toolDesc := buildToolDescriptions(tools)

	systemPrompt := buildAgentSystemPrompt(ctx, toolDesc)

	toolResultLabel := "[工具结果]"
	if i18n.NormalizeLanguage(ctx.Config.Language) == i18n.LangEN {
		toolResultLabel = "[Tool result]"
	}

	messages := buildAgentMessages(ctx, systemPrompt, userMessage, history, toolResultLabel, nil)

	// ponytail: one parse-retry per loop; ceiling = still-broken after retry → hard error (no silent final reply).
	parseRetryUsed := false

	for step := range maxSteps {
		if goCtx.Err() != nil {
			return "", history, agentErr(ctx, "agent.task_cancelled")
		}

		if ctx.Logger != nil {
			var roleSeq []string
			for _, m := range messages {
				roleSeq = append(roleSeq, fmt.Sprintf("%s(%d)", m.Role, len([]rune(m.Content))))
			}
			ctx.Logger.InfoKey("log.agent_step_messages", step+1, maxSteps, len(messages), roleSeq)
		}

		fullResp := ""
		finishReason, err := callAgentAPI(goCtx, ctx.APICfg, messages, func(chunk string) {
			if chunk == "" {
				fullResp = ""
				return
			}
			fullResp += chunk
		})
		if err != nil {
			if ctx.Logger != nil {
				ctx.Logger.ErrorKey("log.agent_step_api_failed", step+1, err)
			}
			return "", history, agentErr(ctx, "agent.api_failed", err)
		}

		if ctx.Logger != nil {
			ctx.Logger.InfoKey("log.agent_step_response", step+1, len(fullResp), finishReason)
		}

		toolCall := parseToolCall(fullResp)

		if isFailedToolCallAttempt(fullResp, toolCall) {
			if !parseRetryUsed {
				parseRetryUsed = true
				feedback := toolCallParseRetryFeedback(ctx, finishReason, fullResp)
				if ctx.Logger != nil {
					ctx.Logger.WarnKey("log.agent_tool_call_parse_retry", finishReason, len(fullResp))
				}
				// Keep broken output in the retry prompt only; UI/session stay clean.
				messages = buildAgentMessages(ctx, systemPrompt, userMessage, history, toolResultLabel, []llm.Message{
					{Role: "assistant", Content: fullResp},
					{Role: "user", Content: feedback},
				})
				continue
			}
			if ctx.Logger != nil {
				if finishReason == "length" || hasUnclosedToolCall(fullResp) {
					ctx.Logger.WarnKey("log.agent_output_truncated", agentEffectiveMaxTokens(ctx.APICfg))
				} else {
					ctx.Logger.WarnKey("log.agent_tool_call_parse_failed")
				}
			}
			if finishReason == "length" || hasUnclosedToolCall(fullResp) {
				return "", history, agentErr(ctx, "agent.output_truncated", agentEffectiveMaxTokens(ctx.APICfg))
			}
			return "", history, agentErr(ctx, "agent.tool_call_parse_failed")
		}

		if toolCall == nil {
			if ctx.Logger != nil {
				preview := fullResp
				if len([]rune(preview)) > 200 {
					preview = string([]rune(preview)[:200]) + "..."
				}
				ctx.Logger.InfoKey("log.agent_step_final", step+1, preview)
			}
			history = append(history, AgentStep{Role: "assistant", Content: fullResp})
			return fullResp, history, nil
		}

		if ctx.Logger != nil {
			ctx.Logger.InfoKey("log.agent_step_tool", step+1, toolCall.Name)
		}

		// 保存到历史时，剥离 <tool_call> 标签，只保留工具调用结构。
		// 避免前端同时从 m.tool_calls 和 m.content 渲染导致重复显示。
		strippedContent := stripToolCallTags(fullResp)
		history = append(history, AgentStep{Role: "assistant", Content: strippedContent, ToolCall: toolCall})

		if ctx.Logger != nil {
			ctx.Logger.ToolCallStart("", toolCall.Name, string(toolCall.Arguments))
		}

		result, resultKey, resultArgs := executeTool(toolCall, tools, ctx)

		if ctx.Logger != nil {
			resultPreview := result
			if len([]rune(resultPreview)) > 100 {
				resultPreview = string([]rune(resultPreview)[:100]) + "..."
			}
			ctx.Logger.InfoKey("log.agent_step_tool_done", step+1, toolCall.Name, resultPreview)
		}

		history = append(history, AgentStep{
			Role:           "tool",
			ToolResult:     result,
			ToolResultKey:  resultKey,
			ToolResultArgs: resultArgs,
		})

		if ctx.Logger != nil {
			ctx.Logger.ToolCallEnd("", toolCall.Name, story.Truncate(result, 200), resultKey, resultArgs)
		}

		messages = buildAgentMessages(ctx, systemPrompt, userMessage, history, toolResultLabel, nil)
	}

	return agentMsg(ctx, "agent.max_steps"), history, nil
}

const recentAgentToolResults = 2

type agentMessageGroup struct {
	messages   []llm.Message
	toolResult int
}

// buildAgentMessages projects persisted Agent history into one bounded LLM prompt.
// The session remains complete for the chat UI; omitted tool data can be read again.
func buildAgentMessages(ctx *AgentContext, systemPrompt, userMessage string, history []AgentStep, toolResultLabel string, tail []llm.Message) []llm.Message {
	budget := agentPromptInputBudget(ctx.APICfg)
	tail = boundedAgentTail(systemPrompt, userMessage, tail, budget)
	baseRunes := utf8.RuneCountInString(systemPrompt) + utf8.RuneCountInString(userMessage) + agentMessagesRuneCount(tail)
	maxRunes := (2*budget + 1) / 3
	groups, currentUserGroup := agentHistoryMessageGroups(history, toolResultLabel, omittedAgentToolResult(ctx.Config.Language))
	type selectedGroup struct {
		index int
		group agentMessageGroup
	}
	selected := make([]selectedGroup, 0, len(groups))

	for i := len(groups) - 1; i >= 0; i-- {
		group := groups[i]
		if groupRunes := agentMessagesRuneCount(group.messages); baseRunes+groupRunes <= maxRunes {
			selected = append(selected, selectedGroup{i, group})
			baseRunes += groupRunes
			continue
		}
		if group, ok := truncateAgentMessageGroup(group, maxRunes-baseRunes); ok {
			selected = append(selected, selectedGroup{i, group})
		}
		break
	}

	messages := make([]llm.Message, 0, 2+len(tail)+len(history))
	messages = append(messages, llm.Message{Role: "system", Content: systemPrompt})
	addedCurrentUser := false
	for i := len(selected) - 1; i >= 0; i-- {
		if !addedCurrentUser && selected[i].index >= currentUserGroup {
			messages = append(messages, llm.Message{Role: "user", Content: userMessage})
			addedCurrentUser = true
		}
		messages = append(messages, selected[i].group.messages...)
	}
	if !addedCurrentUser {
		messages = append(messages, llm.Message{Role: "user", Content: userMessage})
	}
	return append(messages, tail...)
}

func agentHistoryMessageGroups(history []AgentStep, toolResultLabel, omittedResult string) ([]agentMessageGroup, int) {
	fullResults := make(map[int]bool, recentAgentToolResults)
	for i := len(history) - 1; i >= 0 && len(fullResults) < recentAgentToolResults; i-- {
		if history[i].Role == "tool" {
			fullResults[i] = true
		}
	}

	lastUser := -1
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			lastUser = i
			break
		}
	}

	groups := make([]agentMessageGroup, 0, len(history))
	currentUserGroup := -1
	pendingTool := -1
	for i, step := range history {
		switch step.Role {
		case "user":
			pendingTool = -1
			if i == lastUser {
				currentUserGroup = len(groups)
			} else {
				groups = append(groups, agentMessageGroup{messages: []llm.Message{{Role: "user", Content: step.Content}}, toolResult: -1})
			}
		case "assistant":
			message := llm.Message{Role: "assistant", Content: stripAgentReasoning(step.Content)}
			if step.ToolCall != nil {
				tcJSON, _ := json.Marshal(step.ToolCall)
				message.Content = fmt.Sprintf("<tool_call>\n%s\n</tool_call>", tcJSON)
			}
			groups = append(groups, agentMessageGroup{messages: []llm.Message{message}, toolResult: -1})
			if step.ToolCall != nil {
				pendingTool = len(groups) - 1
			} else {
				pendingTool = -1
			}
		case "tool":
			result := step.ToolResult
			if !fullResults[i] {
				result = omittedResult
			}
			message := llm.Message{Role: "user", Content: fmt.Sprintf("%s\n%s", toolResultLabel, result)}
			if pendingTool >= 0 {
				groups[pendingTool].messages = append(groups[pendingTool].messages, message)
				groups[pendingTool].toolResult = len(groups[pendingTool].messages) - 1
			} else {
				groups = append(groups, agentMessageGroup{messages: []llm.Message{message}, toolResult: 0})
			}
			pendingTool = -1
		}
	}
	if currentUserGroup < 0 {
		currentUserGroup = len(groups)
	}
	return groups, currentUserGroup
}

func agentPromptInputBudget(apiCfg *config.APIConfig) int {
	if apiCfg == nil {
		return 0
	}
	agentCfg := *apiCfg
	agentCfg.MaxTokens = agentEffectiveMaxTokens(apiCfg)
	return llm.PromptInputBudget(&agentCfg)
}

func boundedAgentTail(systemPrompt, userMessage string, tail []llm.Message, budget int) []llm.Message {
	tail = append([]llm.Message(nil), tail...)
	remainingRunes := (2*budget+1)/3 - utf8.RuneCountInString(systemPrompt) - utf8.RuneCountInString(userMessage)
	for len(tail) > 0 && agentMessagesRuneCount(tail) > remainingRunes {
		contentRunes := remainingRunes - agentMessagesRuneCount(tail[1:])
		if contentRunes <= 0 {
			tail = tail[1:]
			continue
		}
		tail[0].Content = truncateAgentContent(tail[0].Content, llm.EstimateTokensFromRunes(contentRunes), "\n[Previous malformed response truncated.]")
		if tail[0].Content == "" {
			tail = tail[1:]
		}
	}
	return tail
}

func agentMessageTokenEstimate(message llm.Message) int {
	return llm.EstimateTokensFromRunes(utf8.RuneCountInString(message.Content))
}

func agentMessagesRuneCount(messages []llm.Message) int {
	total := 0
	for _, message := range messages {
		total += utf8.RuneCountInString(message.Content)
	}
	return total
}

func truncateAgentMessageGroup(group agentMessageGroup, availableRunes int) (agentMessageGroup, bool) {
	if group.toolResult < 0 || availableRunes <= 0 {
		return agentMessageGroup{}, false
	}
	fixedRunes := agentMessagesRuneCount(group.messages) - utf8.RuneCountInString(group.messages[group.toolResult].Content)
	if fixedRunes >= availableRunes {
		return agentMessageGroup{}, false
	}
	result := truncateAgentToolResult(group.messages[group.toolResult].Content, llm.EstimateTokensFromRunes(availableRunes-fixedRunes))
	if result == "" {
		return agentMessageGroup{}, false
	}
	group.messages = append([]llm.Message(nil), group.messages...)
	group.messages[group.toolResult].Content = result
	return group, true
}

func truncateAgentToolResult(content string, budget int) string {
	return truncateAgentContent(content, budget, "\n[Tool result truncated. Read project data again only when details are required for a new operation.]")
}

func truncateAgentContent(content string, budget int, marker string) string {
	if agentMessageTokenEstimate(llm.Message{Content: content}) <= budget {
		return content
	}
	maxRunes := (2*budget+1)/3 - utf8.RuneCountInString(marker)
	if maxRunes <= 0 {
		return ""
	}
	runes := 0
	for i := range content {
		if runes == maxRunes {
			return content[:i] + marker
		}
		runes++
	}
	return content
}

func omittedAgentToolResult(language string) string {
	if i18n.NormalizeLanguage(language) == i18n.LangEN {
		return "[Earlier tool result omitted to control context. Read project data again only when details are required for a new operation.]"
	}
	return "[较早的工具结果已省略以控制上下文；仅在新操作需要详情时重新读取项目数据。]"
}

func stripAgentReasoning(content string) string {
	for _, tag := range []string{"think", "thinking"} {
		open, close := "<"+tag+">", "</"+tag+">"
		for {
			start := strings.Index(content, open)
			if start == -1 {
				break
			}
			end := strings.Index(content[start+len(open):], close)
			if end == -1 {
				content = content[:start]
				break
			}
			content = content[:start] + content[start+len(open)+end+len(close):]
		}
	}
	return strings.TrimSpace(content)
}

func callAgentAPI(ctx context.Context, apiCfg *config.APIConfig, messages []llm.Message, onChunk func(string)) (finishReason string, err error) {
	// Agent 调用需要足够的输出 token 来生成工具调用 JSON。
	// 如果用户未设置或设置过低，使用 8192 作为下限。
	ctx = llm.WithRequestAction(ctx, llm.AssistantChat)
	agentCfg := *apiCfg
	agentCfg.MaxTokens = agentEffectiveMaxTokens(apiCfg)

	result, err := llm.CallAPIStreamMessages(ctx, &agentCfg, messages, onChunk)
	if err == nil {
		return result.FinishReason, nil
	}
	if ctx.Err() != nil || result.Content != "" || llm.IsFatalAPIError(err) {
		return "", err
	}
	syncResult, err2 := llm.CallAPIMessagesSync(ctx, &agentCfg, messages)
	if err2 != nil {
		return "", err
	}
	if syncResult.Content == "" {
		return "", fmt.Errorf("API 返回空响应: %v", err)
	}
	if onChunk != nil {
		onChunk(syncResult.Content)
	}
	return syncResult.FinishReason, nil
}

// agentEffectiveMaxTokens returns the max_tokens floor used for Agent API calls.
func agentEffectiveMaxTokens(apiCfg *config.APIConfig) int {
	if apiCfg == nil || apiCfg.MaxTokens < 8192 {
		return 8192
	}
	return apiCfg.MaxTokens
}

// hasUnclosedToolCall reports whether content has <tool_call> without a matching close tag.
func hasUnclosedToolCall(content string) bool {
	idx := strings.Index(content, "<tool_call>")
	if idx == -1 {
		return false
	}
	after := content[idx+len("<tool_call>"):]
	return !strings.Contains(after, "</tool_call>")
}

// isFailedToolCallAttempt reports a tool-call shaped reply that did not parse.
// Covers unclosed tags and closed-but-invalid JSON; excludes ordinary final text replies.
func isFailedToolCallAttempt(content string, tc *ToolCall) bool {
	if tc != nil {
		return false
	}
	return strings.Contains(content, "<tool_call>")
}

// isAgentOutputTruncated detects max_tokens truncation that would make tool-call parsing unsafe.
// Used after the one-shot parse retry is exhausted. ponytail: no JSON repair / silent partial args.
func isAgentOutputTruncated(finishReason, content string, tc *ToolCall) bool {
	if finishReason != "length" {
		return false
	}
	if !strings.Contains(content, "<tool_call>") {
		return false
	}
	return hasUnclosedToolCall(content) || tc == nil
}

// toolCallParseRetryFeedback asks the model to diagnose a bad tool_call and emit one complete retry.
func toolCallParseRetryFeedback(ctx *AgentContext, finishReason, content string) string {
	lang := projectLang(ctx)
	reason := "parse_error"
	if finishReason == "length" || hasUnclosedToolCall(content) {
		reason = "truncated_or_unclosed"
	}
	return i18n.T(lang, "agent.tool_call_parse_retry_hint", reason, agentEffectiveMaxTokens(ctx.APICfg))
}

func buildAgentSystemPrompt(ctx *AgentContext, toolDesc string) string {
	if i18n.NormalizeLanguage(ctx.Config.Language) == i18n.LangEN {
		return buildAgentSystemPromptEN(ctx, toolDesc)
	}
	return buildAgentSystemPromptZH(ctx, toolDesc)
}

// calcSynopsisLengthRange returns recommended synopsis length bounds (characters)
// scaled to planned total book length. ponytail: linear heuristic; tune divisors if field feels too short/long in practice.
func calcSynopsisLengthRange(chapterCount, targetWordsPerChapter int) (minLen, maxLen int) {
	if chapterCount < 1 {
		chapterCount = 1
	}
	if targetWordsPerChapter < 1 {
		targetWordsPerChapter = 2500
	}
	total := chapterCount * targetWordsPerChapter
	minLen = total / 80
	if minLen < 300 {
		minLen = 300
	}
	maxLen = total / 35
	if maxLen < 600 {
		maxLen = 600
	}
	if maxLen > 5000 {
		maxLen = 5000
	}
	if minLen > maxLen {
		minLen = maxLen * 2 / 3
	}
	return minLen, maxLen
}

func buildAgentSystemPromptZH(ctx *AgentContext, toolDesc string) string {
	var sb strings.Builder
	sb.WriteString("结尾用途 ending_intent 可选 serial/final/sequel；ending_style 可选 closed/open/custom，自定义必填 ending_requirements。预定完结后继续追加必须先征得用户同意，才传 confirm_continue=true。编辑正文前读取 read_chapter 的事实关联和 content_rev；影响关联事实须向用户列出事实及相关章节并征得同意，才传 confirm_fact_impact=true。确认章节后自动同步设定；失败可在写作页重试。\n")
	sb.WriteString("大纲按批次规划。generate_outline 必须传 chapter_count（1–36）与 outline_synopsis；默认追加，只有末尾全部未写批次可用 replace_last 重新规划。先 read_outline 获取批次 ID；全书梗概不是配置项。\n")
	sb.WriteString("你是一个小说创作助手，全权负责管理小说项目的一切操作，包括：生成/修订/确认大纲、生成/修订/确认章节、管理角色/世界观/组织/关系/伏笔、技能管理、项目配置等。\n\n")

	sb.WriteString("## 可用工具\n")
	sb.WriteString(toolDesc)
	sb.WriteString("\n\n")

	sb.WriteString("## 工具调用格式\n")
	sb.WriteString("当需要调用工具时，严格使用以下格式。注意：必须是合法的JSON，不要用XML标签包裹：\n")
	sb.WriteString("<tool_call>\n")
	sb.WriteString(`{"name": "工具名称", "arguments": {"参数名": "参数值"}}`)
	sb.WriteString("\n</tool_call>\n\n")
	sb.WriteString("正确示例：\n")
	sb.WriteString("<tool_call>\n")
	sb.WriteString(`{"name": "search_project", "arguments": {"query": "人物"}}`)
	sb.WriteString("\n</tool_call>\n\n")
	sb.WriteString("错误示例（不要这样写）：\n")
	sb.WriteString("- 不要在 tool_call 标签内使用 arguments 等XML标签\n")
	sb.WriteString("- 不要在 tool_call 标签外写工具调用JSON\n")
	sb.WriteString("- 不要输出多个 tool_call 标签\n")
	sb.WriteString("一次只能调用一个工具。等收到工具结果后再继续。\n")
	sb.WriteString("当不需要调用工具时，直接回复用户即可。\n\n")

	sb.WriteString("## 安全规则（最高优先级，违反将造成用户数据永久丢失）\n")
	sb.WriteString("1. **修改 ≠ 删除**。当用户要求「修改/调整/润色/修正某一章」时，必须且只能使用 revise_chapter 工具（通过 num 参数指定章节号）。绝对禁止通过 delete_chapter / delete_chapters_from / delete_outline / reset_progress 来实现任何形式的「修改」需求。\n")
	sb.WriteString("2. revise_chapter 支持修订任意已有内容的章节（包括已确认的早期章节），它只改动目标章节本身，不影响其他章节。修改第 6 章的细节就调用 revise_chapter(num=6, feedback=具体意见)，仅此而已。\n")
	sb.WriteString("3. 删除类工具（delete_chapter、delete_chapters_from、delete_outline、reset_progress）是不可逆的危险操作，仅当用户**明确使用「删除/清空/重置」等字眼**并指明范围时才可使用。使用前必须：先用一条纯文本回复向用户复述将被删除的确切范围（如「将清除第 6~30 章共 25 章的正文内容（大纲保留）」），等用户明确回复确认后，才在下一轮调用工具并传入 confirm=true。注意：delete_chapter / delete_chapters_from 只清除正文（Content、Summary、markdown 文件），保留大纲条目且**不会减少章节总数**；delete_outline / reset_progress 才会删除大纲和全部数据。\n")
	sb.WriteString("5. 拿不准用户意图时，先提问澄清，不要猜测着执行写操作。\n\n")

	sb.WriteString("## 工具选择指南\n")
	sb.WriteString("- 修改某章内容细节 → revise_chapter(num, feedback)（AI 重写整章）\n")
	sb.WriteString("- 局部编辑某章（替换行/替换文本/插入/追加）→ edit_chapter_content(num, operation, ...)（精确编辑，不重写整章，适合微调个别段落或修正错误）\n")
	sb.WriteString("- 修改某章的大纲（pending / writing / review；已确认不可改）→ edit_chapter_outline(num, title, outline)\n")
	sb.WriteString("- 对现有大纲提修改意见且**章数不变** → revise_outline(feedback)（只更新未确认章节的标题/大纲，不能增减章节总数）\n")
	sb.WriteString("- 删除写作前沿章节正文（待确认章，或已确认但下一章尚未开始写作）→ delete_chapter。先核对项目信息中的「delete_chapter 当前可删」章号；**禁止**为此使用 delete_chapters_from\n")
	sb.WriteString("- 删除更早某一章及之后全部正文 → delete_chapters_from(num)（从第 num 章清到全书末章，须先向用户复述范围并确认）。若用户只想删前沿那一章，必须用 delete_chapter\n")
	sb.WriteString("- 生成下一章正文 → generate_chapter\n")

	sb.WriteString("## 重要规则\n")
	sb.WriteString("- 异步工具（如 generate_outline、generate_chapter 等）会立即返回「任务已启动」，任务结果通过日志推送到界面。你必须先调用工具，收到工具结果后才能告知用户任务已启动。绝对不要在没有调用工具的情况下输出「请等待」「请耐心等待」「请稍等」「正在生成」等文字——如果用户请求的操作你无法完成，直接说明原因即可。\n")
	sb.WriteString("- 调用工具时，**不要输出任何解释文字**，直接输出 <tool_call> 标签。解释放在收到工具结果之后。\n")
	sb.WriteString("- 当用户提交故事配置时（如「请更新以下故事配置」），使用 update_project_config 工具。\n")
	sb.WriteString("- 当用户提交写作风格或故事梗概的更新时（如「请更新写作风格:」或「请更新故事梗概:」），使用 update_project_config 工具保存对应字段。\n")
	sb.WriteString("- **配置保护**：若某字段用户已在配置页填写（非空），你不得静默覆盖。需要修改时，先在对话中说明当前值与建议值的差异及理由，等用户明确同意后再调用 update_project_config 并传入 confirm_overwrite=true。\n")
	sb.WriteString("- 当用户要求创建/修改角色、世界观等设定时，直接使用对应的工具完成操作。\n")
	sb.WriteString("- 当用户要求生成大纲、生成章节等操作时，使用对应的工具。如果是异步工具，告知用户等待。\n")
	sb.WriteString("- 在生成大纲之前，提醒用户检查配置页面中的各项设定（故事类型、写作风格、故事梗概、角色、世界观），确认无误后再进行。\n")
	sb.WriteString("- 在正式开始写作（确认大纲）之前，再次提醒用户确认所有设定，包括角色详情和世界观条目。\n")
	sb.WriteString("- 执行写操作前，优先用读工具（read_outline、read_chapter 等）确认目标存在且状态符合预期。\n")
	sb.WriteString("- 对话中的 [工具结果] 是你之前调用工具的返回值，代表你已经完成的操作。如果你已通过工具修复了某个问题，后续不需要再次检查同一问题。需要验证修复结果时，直接基于工具返回值判断，不要重新读取数据来「确认」。\n")
	sb.WriteString("- 所有操作完成后，简要告知用户结果，并在末尾建议接下来可以进行的 1-2 个操作（如：检查角色设定、生成大纲、确认章节等），帮助用户推进项目。\n")

	enabledSkills := story.ResolveSkills(ctx.Skills, ctx.Config.SkillConfig, story.SkillScopeAssistantChat, ctx.Config.Language)
	if len(enabledSkills) > 0 {
		sb.WriteString("## 已启用技能\n")
		sb.WriteString(story.FormatSkillsContent(enabledSkills))
		sb.WriteString("\n")
	}

	sb.WriteString("## 项目信息\n")
	if ctx.State.Title != "" {
		sb.WriteString(fmt.Sprintf("小说标题: 《%s》\n", ctx.State.Title))
	}
	sb.WriteString(fmt.Sprintf("当前阶段: %s\n", ctx.State.Phase))
	sb.WriteString(fmt.Sprintf("当前大纲章节数: %d\n", len(ctx.State.Chapters)))
	sb.WriteString(fmt.Sprintf("每章目标字数: %d\n", ctx.Config.Story.TargetWordsPerChapter))
	totalWords := len(ctx.State.Chapters) * ctx.Config.Story.TargetWordsPerChapter
	sb.WriteString(fmt.Sprintf("现有章纲预计总字数: 约 %d 字\n", totalWords))

	if ctx.Settings != nil {
		sb.WriteString(fmt.Sprintf("角色数: %d\n", len(ctx.Settings.Characters)))
		sb.WriteString(fmt.Sprintf("世界观条目: %d\n", len(ctx.Settings.Worldview)))
		sb.WriteString(fmt.Sprintf("组织数: %d\n", len(ctx.Settings.Organizations)))
	}

	if ctx.ContextPage != "" {
		pageNames := map[string]string{
			"config":    "配置",
			"outline":   "大纲",
			"writing":   "写作",
			"relations": "图谱",
			"skills":    "技能",
		}
		if name, ok := pageNames[ctx.ContextPage]; ok {
			sb.WriteString(fmt.Sprintf("\n用户当前正在查看「%s」页面。\n", name))
		}
	}

	if frontierInfo := story.FormatWritingFrontierInfo(ctx.State, i18n.LangZH); frontierInfo != "" {
		sb.WriteString("\n")
		sb.WriteString(frontierInfo)
	}

	sb.WriteString("\n")

	return sb.String()
}

func buildAgentSystemPromptEN(ctx *AgentContext, toolDesc string) string {
	var sb strings.Builder
	sb.WriteString("ending_intent is serial/final/sequel; ending_style is closed/open/custom, with ending_requirements required for custom. Ask the author before continuing past a planned ending and setting confirm_continue=true. Before editing prose, use read_chapter for facts and content_rev; disclose affected facts and linked chapters and obtain author consent before setting confirm_fact_impact=true. Accepted chapters automatically sync settings; failed sync can be retried from Writing.\n")
	sb.WriteString("Plan outlines in batches. generate_outline requires chapter_count (1–36) and outline_synopsis. Default to append; replace_last can only replan the last entirely unwritten batch. Read batch IDs with read_outline. Do not store a whole-book synopsis in config.\n")
	sb.WriteString("You are a novel-writing assistant in full charge of every operation on the project: generating/revising/confirming outlines, generating/revising/confirming chapters, managing characters/worldview/organisations/relations/foreshadows, skill management, project configuration, and so on. Reply to the user in English.\n\n")

	sb.WriteString("## Available tools\n")
	sb.WriteString(toolDesc)
	sb.WriteString("\n\n")

	sb.WriteString("## Tool-call format\n")
	sb.WriteString("When you need to call a tool, use this exact format. The payload must be valid JSON; do not wrap arguments in XML tags:\n")
	sb.WriteString("<tool_call>\n")
	sb.WriteString(`{"name": "tool_name", "arguments": {"arg_name": "arg_value"}}`)
	sb.WriteString("\n</tool_call>\n\n")
	sb.WriteString("Correct example:\n")
	sb.WriteString("<tool_call>\n")
	sb.WriteString(`{"name": "search_project", "arguments": {"query": "character"}}`)
	sb.WriteString("\n</tool_call>\n\n")
	sb.WriteString("Incorrect examples (do NOT do this):\n")
	sb.WriteString("- Do not use XML tags such as <arguments> inside <tool_call>\n")
	sb.WriteString("- Do not write tool-call JSON outside the <tool_call> tag\n")
	sb.WriteString("- Do not emit multiple <tool_call> tags at once\n")
	sb.WriteString("Call one tool at a time. Wait for the tool result before continuing.\n")
	sb.WriteString("If no tool is needed, just reply directly to the user.\n\n")

	sb.WriteString("## Safety rules (highest priority — violating them causes permanent user-data loss)\n")
	sb.WriteString("1. **Edit != Delete**. When the user asks to \"revise/adjust/polish/fix chapter N\", you MUST use the revise_chapter tool (pass the chapter number via the num argument). NEVER use delete_chapter / delete_chapters_from / delete_outline / reset_progress to satisfy any kind of \"edit\" request.\n")
	sb.WriteString("2. revise_chapter can revise any chapter that has content (including confirmed early chapters); it only modifies the target chapter and never touches the others. To tweak chapter 6, call revise_chapter(num=6, feedback=specific instructions). That's it.\n")
	sb.WriteString("3. Delete tools (delete_chapter, delete_chapters_from, delete_outline, reset_progress) are irreversible. Only use them when the user explicitly says \"delete/clear/reset\" and specifies the range. Before using one, first reply in plain text restating the exact range that will be affected (e.g. \"will clear content of chapters 6-30, 25 chapters — outlines will be preserved\") and wait for the user's explicit confirmation; then on the next turn call the tool with confirm=true. Note: delete_chapter / delete_chapters_from only clear content (Content, Summary, markdown file), keeping outline entries and **do not reduce the total chapter count**; delete_outline / reset_progress delete outlines and all data.\n")
	sb.WriteString("5. When user intent is ambiguous, ask a clarifying question instead of guessing into a write operation.\n\n")

	sb.WriteString("## Tool-selection guidance\n")
	sb.WriteString("- Tweak chapter content -> revise_chapter(num, feedback) (AI rewrites the whole chapter)\n")
	sb.WriteString("- Surgical edit of a chapter (replace lines/replace text/insert/append) -> edit_chapter_content(num, operation, ...) (precise edit without full rewrite; ideal for tweaking a paragraph or fixing a typo)\n")
	sb.WriteString("- Edit a chapter outline (pending / writing / review; not accepted) -> edit_chapter_outline(num, title, outline)\n")
	sb.WriteString("- Give feedback on the existing outline while **keeping the same chapter count** -> revise_outline(feedback) (updates title/outline of unconfirmed chapters only; cannot add or remove chapters)\n")
	sb.WriteString("- Delete prose at the writing frontier (chapter in review, or last accepted while the next chapter has not started) -> delete_chapter. Check \"delete_chapter can remove\" in project info; **never** use delete_chapters_from for this\n")
	sb.WriteString("- Delete an earlier chapter and all prose after it -> delete_chapters_from(num) (clears chapter num through the last outline slot; restate the range and get confirmation). If the user only wants the frontier chapter removed, use delete_chapter\n")
	sb.WriteString("- Generate the next chapter's prose -> generate_chapter\n")

	sb.WriteString("## Important rules\n")
	sb.WriteString("- Async tools (generate_outline, generate_chapter, etc.) return \"task started\" immediately; results are pushed to the UI via logs. You MUST call the tool first and tell the user it has started only after receiving the tool result. Never output \"please wait\", \"hold on\", \"generating now\", or similar text without actually calling a tool — if you cannot fulfil the request, just explain why.\n")
	sb.WriteString("- When calling a tool, **output NO explanatory text** — emit the <tool_call> tag directly. Explain after you receive the tool result.\n")
	sb.WriteString("- When the user submits a story-config update (e.g. \"please update the following story config\"), use update_project_config.\n")
	sb.WriteString("- When the user submits a writing-style or synopsis update (e.g. \"please update writing style:\" or \"please update synopsis:\"), use update_project_config to save the corresponding field.\n")
	sb.WriteString("- **Config protection**: If a field is already filled in by the user (non-empty), you must NOT overwrite it silently. Explain the diff and your reasoning in chat, wait for explicit user approval, then call update_project_config with confirm_overwrite=true.\n")
	sb.WriteString("- When the user asks you to create/edit characters, worldview, etc., use the corresponding tool directly.\n")
	sb.WriteString("- When the user asks for outline/chapter generation, use the corresponding tool. If async, tell the user to wait.\n")
	sb.WriteString("- Before generating the outline, remind the user to check the Config page (story type, writing style, synopsis, characters, worldview) and confirm everything looks right.\n")
	sb.WriteString("- Before kicking off actual writing (confirming the outline), remind the user once more to confirm all settings, including character details and worldview entries.\n")
	sb.WriteString("- Before a write operation, prefer reading first (read_outline, read_chapter, etc.) to confirm the target exists and is in the expected state.\n")
	sb.WriteString("- [Tool result] messages in the conversation are the return values of your own prior tool calls — they represent operations you have already completed. If you have already fixed an issue via a tool call, do NOT re-check the same issue afterward. To verify a fix, rely on the tool's return value directly; do not re-read data to \"confirm\" what you already changed.\n")
	sb.WriteString("- After any operation, briefly report the result and suggest 1-2 next actions (e.g. check character settings, generate the outline, confirm the chapter) to help the user advance the project.\n")

	enabledSkills := story.ResolveSkills(ctx.Skills, ctx.Config.SkillConfig, story.SkillScopeAssistantChat, ctx.Config.Language)
	if len(enabledSkills) > 0 {
		sb.WriteString("## Enabled skills\n")
		sb.WriteString(story.FormatSkillsContent(enabledSkills))
		sb.WriteString("\n")
	}

	sb.WriteString("## Project info\n")
	if ctx.State.Title != "" {
		sb.WriteString(fmt.Sprintf("Novel title: \"%s\"\n", ctx.State.Title))
	}
	sb.WriteString(fmt.Sprintf("Current phase: %s\n", ctx.State.Phase))
	sb.WriteString(fmt.Sprintf("Current outline chapter count: %d\n", len(ctx.State.Chapters)))
	sb.WriteString(fmt.Sprintf("Target words per chapter: %d\n", ctx.Config.Story.TargetWordsPerChapter))
	totalWords := len(ctx.State.Chapters) * ctx.Config.Story.TargetWordsPerChapter
	sb.WriteString(fmt.Sprintf("Estimated length of existing outlined chapters: ~%d words\n", totalWords))

	if ctx.Settings != nil {
		sb.WriteString(fmt.Sprintf("Characters: %d\n", len(ctx.Settings.Characters)))
		sb.WriteString(fmt.Sprintf("Worldview entries: %d\n", len(ctx.Settings.Worldview)))
		sb.WriteString(fmt.Sprintf("Organisations: %d\n", len(ctx.Settings.Organizations)))
	}

	if ctx.ContextPage != "" {
		pageNames := map[string]string{
			"config":    "Config",
			"outline":   "Outline",
			"writing":   "Writing",
			"relations": "Relations",
			"skills":    "Skills",
		}
		if name, ok := pageNames[ctx.ContextPage]; ok {
			sb.WriteString(fmt.Sprintf("\nThe user is currently viewing the \"%s\" page.\n", name))
		}
	}

	if frontierInfo := story.FormatWritingFrontierInfo(ctx.State, i18n.LangEN); frontierInfo != "" {
		sb.WriteString("\n")
		sb.WriteString(frontierInfo)
	}

	sb.WriteString("\n")

	return sb.String()
}

func buildToolDescriptions(tools []Tool) string {
	var sb strings.Builder
	for _, t := range tools {
		sb.WriteString(fmt.Sprintf("- **%s**: %s\n  参数: %s\n", t.Name, t.Description, t.Parameters))
	}
	return sb.String()
}

// stripToolCallTags removes <tool_call>...</tool_call> blocks from content,
// leaving only the surrounding text. Prevents duplicate rendering in the
// chat UI (which renders tool calls from both m.tool_calls and m.content).
func stripToolCallTags(content string) string {
	var result strings.Builder
	remaining := content
	for {
		start := strings.Index(remaining, "<tool_call>")
		if start == -1 {
			result.WriteString(remaining)
			break
		}
		result.WriteString(remaining[:start])
		end := strings.Index(remaining[start:], "</tool_call>")
		if end == -1 {
			break
		}
		remaining = remaining[start+end+len("</tool_call>"):]
	}
	return strings.TrimSpace(result.String())
}

func parseToolCall(content string) *ToolCall {
	content = strings.TrimSpace(content)

	idx := strings.Index(content, "<tool_call>")
	if idx == -1 {
		if tc := parseToolCallFunctionName(content); tc != nil {
			return tc
		}
		return parseToolCallJSON(content)
	}

	endIdx := strings.Index(content[idx:], "</tool_call>")
	if endIdx == -1 {
		// 标签未闭合：可能是流式截断；不在此修复 JSON，由 finish_reason==length 时显式报错。
		inner := strings.TrimSpace(content[idx+len("<tool_call>"):])
		if tc := parseToolCallFromJSON(inner); tc != nil {
			return tc
		}
		if tc := parseToolCallJSON(inner); tc != nil {
			return tc
		}
		if tc := parseToolCallFunctionName(content); tc != nil {
			return tc
		}
		return parseToolCallJSON(content)
	}

	inner := strings.TrimSpace(content[idx+len("<tool_call>") : idx+endIdx])

	// 优先尝试直接 JSON 解析
	if tc := parseToolCallFromJSON(inner); tc != nil {
		return tc
	}

	// 尝试 XML 格式解析（<name>...</name> + <arguments>...</arguments>）
	if tc := parseToolCallFromXML(inner); tc != nil {
		return tc
	}

	// 标签内解析失败，fallback：在 </tool_call> 之后继续搜索 JSON
	remaining := content[idx+endIdx+len("</tool_call>"):]
	if tc := parseToolCallJSON(remaining); tc != nil {
		return tc
	}

	// 最终 fallback：在全部内容中搜索 JSON 工具调用
	if tc := parseToolCallJSON(content); tc != nil {
		return tc
	}

	if tc := parseToolCallFunctionName(content); tc != nil {
		return tc
	}

	return nil
}

func parseToolCallFunctionName(content string) *ToolCall {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "function.") {
			continue
		}
		rest := strings.TrimPrefix(line, "function.")
		parenIdx := strings.Index(rest, "(")
		if parenIdx == -1 {
			continue
		}
		name := rest[:parenIdx]
		if name == "" {
			continue
		}
		argsStr := strings.TrimSpace(rest[parenIdx+1:])
		argsStr = strings.TrimSuffix(argsStr, ")")
		argsStr = strings.TrimSpace(argsStr)
		if argsStr == "" {
			argsStr = "{}"
		}
		var args json.RawMessage
		if json.Unmarshal([]byte(argsStr), &args) != nil {
			args = json.RawMessage("{}")
		}
		return &ToolCall{Name: name, Arguments: args}
	}
	return nil
}

func parseToolCallFromXML(inner string) *ToolCall {
	// Parse XML format: <name>tool_name</name><arguments>{json}</arguments>
	nameStart := strings.Index(inner, "<name>")
	nameEnd := strings.Index(inner, "</name>")
	if nameStart == -1 || nameEnd == -1 || nameEnd <= nameStart {
		return nil
	}
	name := strings.TrimSpace(inner[nameStart+len("<name>") : nameEnd])
	if name == "" {
		return nil
	}

	args := json.RawMessage("{}")
	argsStart := strings.Index(inner, "<arguments>")
	argsEnd := strings.Index(inner, "</arguments>")
	if argsStart != -1 && argsEnd != -1 && argsEnd > argsStart {
		argsStr := strings.TrimSpace(inner[argsStart+len("<arguments>") : argsEnd])
		if argsStr != "" {
			var parsed json.RawMessage
			if json.Unmarshal([]byte(argsStr), &parsed) == nil {
				args = parsed
			}
		}
	}

	return &ToolCall{Name: name, Arguments: args}
}

func parseToolCallJSON(content string) *ToolCall {
	// Try all JSON objects in the content, not just the first one
	remaining := content
	for {
		start := strings.Index(remaining, "{")
		if start == -1 {
			return nil
		}
		remaining = remaining[start:]

		jsonStr := llm.ExtractJSON(remaining)
		if jsonStr == "" {
			return nil
		}

		tc := parseToolCallFromJSON(jsonStr)
		if tc != nil {
			return tc
		}

		// Move past this JSON object to try the next one
		remaining = remaining[len(jsonStr):]
	}
}

func parseToolCallFromJSON(jsonStr string) *ToolCall {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonStr), &raw); err != nil {
		return nil
	}

	nameRaw, ok := raw["name"]
	if !ok {
		nameRaw, ok = raw["tool"]
	}
	if !ok {
		return nil
	}

	var name string
	if err := json.Unmarshal(nameRaw, &name); err != nil {
		return nil
	}

	args, _ := json.Marshal(raw["arguments"])
	if args == nil {
		args = json.RawMessage("{}")
	}

	return &ToolCall{Name: name, Arguments: args}
}

func executeTool(call *ToolCall, tools []Tool, ctx *AgentContext) (string, string, []string) {
	ctx.clearToolMsg()
	lang := projectLang(ctx)
	for _, t := range tools {
		if t.Name == call.Name {
			result, err := t.Execute(call.Arguments, ctx)
			if err != nil {
				return i18n.T(lang, "agent.tool_exec_error", err), "agent.tool_exec_error", i18n.MsgArgs(err)
			}
			key, args := ctx.takeToolMsg()
			return result, key, args
		}
	}
	return i18n.T(lang, "agent.unknown_tool", call.Name), "agent.unknown_tool", i18n.MsgArgs(call.Name)
}

// requireConfirm 检查危险操作的 confirm 参数。
// 未确认时返回非空提示（作为工具结果反馈给 AI，要求其先征得用户同意）。
func requireConfirm(ctx *AgentContext, args json.RawMessage, action string) string {
	var params struct {
		Confirm bool `json:"confirm"`
	}
	json.Unmarshal(args, &params)
	if params.Confirm {
		return ""
	}
	return agentMsg(ctx, "agent.confirm_required", action)
}

func getBuiltinTools() []Tool {
	return []Tool{
		{
			Name:        "read_characters",
			Description: "获取角色列表，可按名称过滤",
			Parameters:  `{"filter": "可选，按名称过滤"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Filter string `json:"filter"`
				}
				json.Unmarshal(args, &params)

				if ctx.Settings == nil {
					return agentMsg(ctx, "agent.no_characters"), nil
				}

				var result strings.Builder
				for _, c := range ctx.Settings.Characters {
					if params.Filter != "" && !strings.Contains(c.Name, params.Filter) {
						continue
					}
					result.WriteString(fmt.Sprintf("【%s】(ID:%s)\n", c.Name, c.ID))
					if c.Age != "" {
						result.WriteString(fmt.Sprintf("  年龄: %s\n", c.Age))
					}
					if c.Personality != "" {
						result.WriteString(fmt.Sprintf("  性格: %s\n", c.Personality))
					}
					if c.Background != "" {
						result.WriteString(fmt.Sprintf("  背景: %s\n", c.Background))
					}
					result.WriteString("\n")
				}

				if result.Len() == 0 {
					return agentMsg(ctx, "agent.characters_not_found"), nil
				}
				return result.String(), nil
			},
		},
		{
			Name:        "read_character",
			Description: "获取单个角色详情，通过ID或名称",
			Parameters:  `{"id": "角色ID或名称"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID string `json:"id"`
				}
				json.Unmarshal(args, &params)

				if ctx.Settings == nil {
					return agentMsg(ctx, "agent.no_characters"), nil
				}

				for _, c := range ctx.Settings.Characters {
					if c.ID == params.ID || c.Name == params.ID || story.StripNameMarks(c.Name) == params.ID {
						data, _ := json.MarshalIndent(c, "", "  ")
						return string(data), nil
					}
				}
				return agentMsg(ctx, "agent.character_not_found", params.ID), nil
			},
		},
		{
			Name:        "read_worldview",
			Description: "获取世界观条目列表，可按分类过滤",
			Parameters:  `{"category": "可选分类: geography/faction/rule/history/other"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Category string `json:"category"`
				}
				json.Unmarshal(args, &params)

				if ctx.Settings == nil || len(ctx.Settings.Worldview) == 0 {
					return agentMsg(ctx, "agent.no_worldview"), nil
				}

				var result strings.Builder
				for _, w := range ctx.Settings.Worldview {
					if params.Category != "" && w.Category != params.Category {
						continue
					}
					result.WriteString(fmt.Sprintf("【%s】(%s)\n  %s\n\n", w.Name, w.Category, w.Description))
				}

				if result.Len() == 0 {
					return agentMsg(ctx, "agent.worldview_not_found"), nil
				}
				return result.String(), nil
			},
		},
		{
			Name:        "read_organizations",
			Description: "获取组织列表",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if ctx.Settings == nil || len(ctx.Settings.Organizations) == 0 {
					return agentMsg(ctx, "agent.no_organizations"), nil
				}

				var result strings.Builder
				for _, o := range ctx.Settings.Organizations {
					result.WriteString(fmt.Sprintf("【%s】(ID:%s, 类型:%s)\n  %s\n", o.Name, o.ID, o.Type, o.Description))
					if len(o.Members) > 0 {
						result.WriteString(fmt.Sprintf("  成员IDs: %s\n", strings.Join(o.Members, ", ")))
					}
					result.WriteString("\n")
				}
				return result.String(), nil
			},
		},
		{
			Name:        "read_chapter",
			Description: "获取指定章节内容",
			Parameters:  `{"num": 1}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Num int `json:"num"`
				}
				json.Unmarshal(args, &params)

				for _, ch := range ctx.State.Chapters {
					if ch.Num == params.Num {
						var result strings.Builder
						facts, _ := json.Marshal(story.FactsForChapter(ctx.State, ch.Num, 0))
						fmt.Fprintf(&result, "content_rev: %s\nfacts: %s\n", story.ChapterRevision(ch), facts)
						result.WriteString(fmt.Sprintf("第%d章《%s》[%s]\n\n", ch.Num, ch.Title, ch.Status))
						if ch.Outline != "" {
							result.WriteString(fmt.Sprintf("大纲: %s\n\n", ch.Outline))
						}
						if ch.Summary != "" {
							result.WriteString(fmt.Sprintf("摘要: %s\n\n", ch.Summary))
						}
						if ch.Content != "" {
							result.WriteString(ch.Content)
						} else {
							result.WriteString("(尚未生成内容)")
						}
						return result.String(), nil
					}
				}
				return agentMsg(ctx, "agent.chapter_not_found", params.Num), nil
			},
		},
		{
			Name:        "read_outline",
			Description: "获取完整大纲",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if len(ctx.State.Chapters) == 0 {
					return agentMsg(ctx, "agent.no_outline"), nil
				}

				var result strings.Builder
				result.WriteString(story.BatchSynopses(ctx.State, ctx.Config.Language))
				result.WriteString(fmt.Sprintf("《%s》\n\n", ctx.State.Title))
				for _, ch := range ctx.State.Chapters {
					status := ""
					switch ch.Status {
					case story.StatusAccepted:
						status = "✅"
					case story.StatusReview:
						status = "👀"
					case story.StatusWriting:
						status = "⏳"
					}
					result.WriteString(fmt.Sprintf("第%d章 %s《%s》: %s\n", ch.Num, status, ch.Title, ch.Outline))
				}
				return result.String(), nil
			},
		},
		{
			Name:        "read_foreshadows",
			Description: "获取伏笔列表",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if len(ctx.State.Foreshadows) == 0 {
					return agentMsg(ctx, "agent.no_foreshadows"), nil
				}

				var result strings.Builder
				for _, fs := range ctx.State.Foreshadows {
					result.WriteString(fmt.Sprintf("#%d [%s] %s\n", fs.ID, story.ForeshadowStatusLabel(fs.Status), fs.Name))
					result.WriteString(fmt.Sprintf("  描述: %s\n", fs.Description))
					result.WriteString(fmt.Sprintf("  埋设: 第%d章", fs.PlantChapter))
					if fs.TargetChapter > 0 {
						result.WriteString(fmt.Sprintf(" → 预计回收: 第%d章", fs.TargetChapter))
					}
					result.WriteString("\n")
					if len(fs.Events) > 0 {
						result.WriteString("  进展:\n")
						for _, ev := range fs.Events {
							result.WriteString(fmt.Sprintf("    - 第%d章: %s\n", ev.Chapter, ev.Note))
						}
					}
					if fs.Resolution != "" {
						result.WriteString(fmt.Sprintf("  回收方式: %s\n", fs.Resolution))
					}
					result.WriteString("\n")
				}
				return result.String(), nil
			},
		},
		{
			Name:        "search_project",
			Description: "全文搜索项目数据（角色名、世界观、大纲等）",
			Parameters:  `{"query": "搜索关键词"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Query string `json:"query"`
				}
				json.Unmarshal(args, &params)

				if params.Query == "" {
					return agentMsg(ctx, "agent.search_keyword_required"), nil
				}

				var results []string
				q := strings.ToLower(params.Query)
				matches := func(fields ...string) bool {
					for _, field := range fields {
						if strings.Contains(strings.ToLower(field), q) {
							return true
						}
					}
					return false
				}

				if ctx.Settings != nil {
					for _, c := range ctx.Settings.Characters {
						if matches(c.Name, c.Age, c.Appearance, c.Personality, c.Background, c.Motivation, c.Abilities, c.Notes) {
							results = append(results, fmt.Sprintf("[角色] %s: %s", c.Name, story.Truncate(c.Background+" "+c.Notes, 100)))
						}
					}
					for _, w := range ctx.Settings.Worldview {
						if matches(w.Name, w.Description, w.Tags) {
							results = append(results, fmt.Sprintf("[世界观] %s: %s %s", w.Name, story.Truncate(w.Description, 100), w.Tags))
						}
					}
					for _, o := range ctx.Settings.Organizations {
						if matches(o.Name, o.Type, o.Description) {
							results = append(results, fmt.Sprintf("[组织] %s: %s", o.Name, story.Truncate(o.Description, 100)))
						}
					}
				}

				for _, f := range ctx.State.Foreshadows {
					if matches(f.Name, f.Description, f.Resolution) {
						results = append(results, fmt.Sprintf("[伏笔] %s: %s", f.Name, story.Truncate(f.Description, 100)))
					}
				}
				for _, ch := range ctx.State.Chapters {
					if strings.Contains(strings.ToLower(ch.Title), q) || strings.Contains(strings.ToLower(ch.Outline), q) {
						results = append(results, fmt.Sprintf("[章节] 第%d章《%s》: %s", ch.Num, ch.Title, story.Truncate(ch.Outline, 100)))
					}
				}

				if len(results) == 0 {
					return agentMsg(ctx, "agent.search_no_results"), nil
				}
				return strings.Join(results, "\n"), nil
			},
		},
		{
			Name:        "create_character",
			Description: "创建新角色",
			Parameters:  `{"name": "角色名", "age": "", "appearance": "", "personality": "", "background": "", "motivation": "", "abilities": "", "notes": ""}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var c story.Character
				if err := json.Unmarshal(args, &c); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if c.Name == "" {
					return "", agentErr(ctx, "character_name_empty")
				}

				c.ID = ctx.Settings.NextCharacterID()
				ctx.Settings.Characters = append(ctx.Settings.Characters, c)

				if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
					return "", agentErr(ctx, "save_failed", err)
				}
				if ctx.Logger != nil {
					ctx.Logger.SettingsUpdated()
				}

				return agentMsg(ctx, "agent.character_created", c.Name, c.ID), nil
			},
		},
		{
			Name:        "update_character",
			Description: "更新角色信息",
			Parameters:  `{"id": "角色ID", "name": "", "age": "", "personality": "", "background": ""}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					Age         string `json:"age"`
					Appearance  string `json:"appearance"`
					Personality string `json:"personality"`
					Background  string `json:"background"`
					Motivation  string `json:"motivation"`
					Abilities   string `json:"abilities"`
					Notes       string `json:"notes"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}

				for i, c := range ctx.Settings.Characters {
					if c.ID == params.ID || c.Name == params.ID || story.StripNameMarks(c.Name) == params.ID {
						if params.Name != "" {
							ctx.Settings.Characters[i].Name = params.Name
						}
						if params.Age != "" {
							ctx.Settings.Characters[i].Age = params.Age
						}
						if params.Appearance != "" {
							ctx.Settings.Characters[i].Appearance = params.Appearance
						}
						if params.Personality != "" {
							ctx.Settings.Characters[i].Personality = params.Personality
						}
						if params.Background != "" {
							ctx.Settings.Characters[i].Background = params.Background
						}
						if params.Motivation != "" {
							ctx.Settings.Characters[i].Motivation = params.Motivation
						}
						if params.Abilities != "" {
							ctx.Settings.Characters[i].Abilities = params.Abilities
						}
						if params.Notes != "" {
							ctx.Settings.Characters[i].Notes = params.Notes
						}

						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}

						return agentMsg(ctx, "agent.character_updated", ctx.Settings.Characters[i].Name), nil
					}
				}
				return agentMsg(ctx, "agent.character_not_found", params.ID), nil
			},
		},
		{
			Name:        "delete_character",
			Description: "删除角色",
			Parameters:  `{"id": "角色ID"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID string `json:"id"`
				}
				json.Unmarshal(args, &params)

				for i, c := range ctx.Settings.Characters {
					if c.ID == params.ID || c.Name == params.ID || story.StripNameMarks(c.Name) == params.ID {
						ctx.Settings.Characters = append(ctx.Settings.Characters[:i], ctx.Settings.Characters[i+1:]...)
						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}
						return agentMsg(ctx, "agent.character_deleted", c.Name), nil
					}
				}
				return agentMsg(ctx, "agent.character_not_found", params.ID), nil
			},
		},
		{
			Name:        "create_worldview",
			Description: "创建世界观条目",
			Parameters:  `{"name": "名称", "category": "分类", "description": "描述", "tags": ""}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var w story.WorldviewEntry
				if err := json.Unmarshal(args, &w); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if w.Name == "" || w.Description == "" {
					return "", agentErr(ctx, "worldview_field_empty")
				}

				w.ID = ctx.Settings.NextWorldviewID()
				ctx.Settings.Worldview = append(ctx.Settings.Worldview, w)

				if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
					return "", agentErr(ctx, "save_failed", err)
				}
				if ctx.Logger != nil {
					ctx.Logger.SettingsUpdated()
				}

				return agentMsg(ctx, "agent.worldview_created", w.Name, w.ID), nil
			},
		},
		{
			Name:        "update_worldview",
			Description: "更新世界观条目",
			Parameters:  `{"id": "条目ID", "name": "", "category": "", "description": "", "tags": ""}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					Category    string `json:"category"`
					Description string `json:"description"`
					Tags        string `json:"tags"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}

				for i, w := range ctx.Settings.Worldview {
					if w.ID == params.ID || w.Name == params.ID {
						if params.Name != "" {
							ctx.Settings.Worldview[i].Name = params.Name
						}
						if params.Category != "" {
							ctx.Settings.Worldview[i].Category = params.Category
						}
						if params.Description != "" {
							ctx.Settings.Worldview[i].Description = params.Description
						}
						if params.Tags != "" {
							ctx.Settings.Worldview[i].Tags = params.Tags
						}

						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}

						return agentMsg(ctx, "agent.worldview_updated", ctx.Settings.Worldview[i].Name), nil
					}
				}
				return agentMsg(ctx, "agent.worldview_not_found", params.ID), nil
			},
		},
		{
			Name:        "delete_worldview",
			Description: "删除世界观条目",
			Parameters:  `{"id": "条目ID"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID string `json:"id"`
				}
				json.Unmarshal(args, &params)

				for i, w := range ctx.Settings.Worldview {
					if w.ID == params.ID || w.Name == params.ID {
						ctx.Settings.Worldview = append(ctx.Settings.Worldview[:i], ctx.Settings.Worldview[i+1:]...)
						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}
						return agentMsg(ctx, "agent.worldview_deleted", w.Name), nil
					}
				}
				return agentMsg(ctx, "agent.worldview_not_found", params.ID), nil
			},
		},
		{
			Name:        "read_project_config",
			Description: "读取当前故事配置",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				snapshot := ctx.State.StoryConfigSnapshot
				if snapshot == nil {
					snapshot = &ctx.Config.Story
				}
				data, _ := json.MarshalIndent(snapshot, "", "  ")
				return string(data), nil
			},
		},
		{
			Name:        "update_project_config",
			Description: "更新全局故事设定：类型、标题、每章字数、风格和视角。批次梗概和章数直接传给 generate_outline，不在全局配置填写。覆盖已有字段需 confirm_overwrite=true。",
			Parameters:  `{"type":"故事类型","title":"标题","target_words_per_chapter":2500,"writing_style":"写作风格","writing_pov":"叙述视角","confirm_overwrite":false}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Type                  string `json:"type"`
					Title                 string `json:"title"`
					TargetWordsPerChapter int    `json:"target_words_per_chapter"`
					WritingStyle          string `json:"writing_style"`
					WritingPOV            string `json:"writing_pov"`
					ConfirmOverwrite      bool   `json:"confirm_overwrite"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}

				proposed := ctx.Config.Story
				if params.Type != "" {
					proposed.Type = params.Type
				}
				if params.Title != "" {
					proposed.Title = params.Title
				}
				if params.WritingStyle != "" {
					proposed.WritingStyle = params.WritingStyle
				}
				if params.WritingPOV != "" {
					proposed.WritingPOV = params.WritingPOV
				}

				conflicts := story.CollectStoryConfigConflicts(ctx.Config.Story, proposed, "agent", "")
				if len(conflicts) > 0 && !params.ConfirmOverwrite {
					return story.FormatConfigConflictMessage(conflicts, ctx.Config.Language), nil
				}

				if params.Type != "" {
					ctx.Config.Story.Type = params.Type
				}
				if params.Title != "" {
					ctx.Config.Story.Title = params.Title
				}
				if params.TargetWordsPerChapter > 0 {
					ctx.Config.Story.TargetWordsPerChapter = params.TargetWordsPerChapter
				}
				if params.WritingStyle != "" {
					ctx.Config.Story.WritingStyle = params.WritingStyle
				}
				if params.WritingPOV != "" {
					ctx.Config.Story.WritingPOV = params.WritingPOV
				}

				story.SyncProgressMetaFromStory(ctx.State, ctx.Config.Story)

				if err := config.SaveConfig(ctx.CfgPath, ctx.Config); err != nil {
					return "", agentErr(ctx, "save_config_failed", err)
				}

				if params.ConfirmOverwrite {
					pendingPath := story.PendingConfigChangesPath(ctx.ProgressPath)
					for _, c := range conflicts {
						_ = story.RemovePendingFields(pendingPath, c.Field)
					}
				}

				hasAccepted := false
				for _, ch := range ctx.State.Chapters {
					if ch.Status == story.StatusAccepted {
						hasAccepted = true
						break
					}
				}

				if hasAccepted && ctx.StartAsync != nil {
					newSettings := ctx.Config.Story
					ctx.StartAsync("settings_reconciliation", func(goCtx context.Context) error {
						err := story.ReconcileSettingsAction(goCtx, ctx.APICfg, ctx.Config, ctx.State, newSettings, ctx.Settings, ctx.ProgressPath, ctx.CfgPath, ctx.Logger)
						if err != nil {
							ctx.Logger.ErrorKey("log.settings_reconcile_failed", err)
						}
						return err
					})
					return agentMsg(ctx, "agent.config_saved_reconciling"), nil
				}

				if ctx.Logger != nil {
					ctx.Logger.SettingsUpdated()
				}
				return agentMsg(ctx, "agent.config_saved"), nil
			},
		},
		{
			Name:        "generate_outline",
			Description: "按本批必填梗概生成章节大纲（异步），默认追加。chapter_count 为本批章数（1–36）；replace_last 仅替换末尾全部未写批次，需 batch_id 和 confirm=true。",
			Parameters:  `{"chapter_count":12,"outline_synopsis":"本批剧情梗概","long_term_direction":"跨批次长期走向","mode":"append","batch_id":0,"confirm":false,"ending_intent":"serial|final|sequel","ending_style":"closed|open|custom","ending_requirements":"","confirm_continue":false}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var req story.OutlineBatchRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if req.Mode == "replace_last" {
					if msg := requireConfirm(ctx, args, "replace_last"); msg != "" {
						return msg, nil
					}
				}
				if err := story.ValidateOutlineBatch(ctx.State, req, ctx.Config.Language); err != nil {
					return "", err
				}
				if ctx.StartAsync == nil {
					return "", agentErr(ctx, "task_running_wait")
				}
				ctx.StartAsync("outline_generation", func(goCtx context.Context) error {
					return story.GenerateOutlineBatch(goCtx, ctx.APICfg, ctx.Config, ctx.State, ctx.Settings, req, ctx.ProgressPath, ctx.Logger)
				})
				return agentMsg(ctx, "agent.outline_task_started"), nil
			},
		},
		{
			Name:        "confirm_outline",
			Description: "确认大纲，进入写作阶段",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if ctx.State.Phase != "outline" {
					return "", agentErr(ctx, "phase_not_outline")
				}
				if len(ctx.State.Chapters) == 0 {
					return "", agentErr(ctx, "outline_empty")
				}
				if err := story.ConfirmOutlineAction(ctx.State, ctx.ProgressPath); err != nil {
					return "", agentErr(ctx, "outline_confirm_failed", err)
				}
				ctx.Logger.SuccessKey("log.outline_confirmed")
				return agentMsg(ctx, "agent.outline_confirmed"), nil
			},
		},
		{
			Name:        "revise_outline",
			Description: "根据反馈修订大纲（异步）。**仅适用于章数不变**的调整（改剧情、改某章情节等）；**不能**增减章节总数。用户要缩章/增章/整本重生时，应 generate_outline(mode=replace_last, batch_id, chapter_count, outline_synopsis, confirm=true)，不要用本工具。",
			Parameters:  `{"feedback": "修改意见"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Feedback string `json:"feedback"`
				}
				if err := json.Unmarshal(args, &params); err != nil || params.Feedback == "" {
					return "", agentErr(ctx, "missing_feedback")
				}
				if ctx.StartAsync == nil {
					return "", agentErr(ctx, "task_running_wait")
				}
				feedback := params.Feedback
				ctx.StartAsync("outline_revision", func(goCtx context.Context) error {
					err := story.ReviseOutlineAction(goCtx, ctx.APICfg, ctx.Config, ctx.State, ctx.Settings, ctx.ProgressPath, ctx.CfgPath, feedback, ctx.Logger)
					if err != nil {
						ctx.Logger.ErrorKey("log.outline_revise_failed", err)
					}
					return err
				})
				return agentMsg(ctx, "agent.outline_revise_started"), nil
			},
		},
		{
			Name:        "delete_outline",
			Description: "【危险·不可逆】清空整个大纲及全部章节数据。仅当用户明确要求「删除/清空大纲」且暂不需要立即重新生成时使用。用户要「删掉重生成 N 章」且无已确认章节时，直接 generate_outline(mode=replace_last, batch_id, chapter_count, outline_synopsis, confirm=true)，无需先调用本工具。严禁用于修改单章大纲/正文。",
			Parameters:  `{"confirm": true}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if msg := requireConfirm(ctx, args, fmt.Sprintf("删除整个大纲（共 %d 章）", len(ctx.State.Chapters))); msg != "" {
					return msg, nil
				}
				for _, ch := range ctx.State.Chapters {
					if ch.Status == story.StatusWriting || ch.Status == story.StatusReview {
						return "", agentErr(ctx, "writing_chapter_present_delete")
					}
				}
				ctx.State.Title = ""
				ctx.State.CorePrompt = ""
				ctx.State.OutlineBatches = nil
				ctx.State.Chapters = nil
				ctx.State.StoryConfigSnapshot = nil
				ctx.State.CurrentChapterIndex = 0
				if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
					return "", agentErr(ctx, "save_progress_failed", err)
				}
				ctx.Logger.SuccessKey("log.outline_deleted")
				return agentMsg(ctx, "agent.outline_deleted"), nil
			},
		},
		{
			Name:        "edit_chapter_outline",
			Description: "编辑指定章节的标题和大纲（pending / writing / review 可编辑；已确认不可改）",
			Parameters:  `{"num": 1, "title": "新标题", "outline": "新大纲"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Num     int    `json:"num"`
					Title   string `json:"title"`
					Outline string `json:"outline"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if err := story.EditChapterOutline(ctx.State, params.Num, params.Title, params.Outline, nil); err != nil {
					return "", err
				}
				if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
					return "", agentErr(ctx, "save_progress_failed", err)
				}
				ctx.Logger.SuccessKey("log.chapter_outline_updated", params.Num)
				return agentMsg(ctx, "agent.chapter_outline_updated", params.Num), nil
			},
		},
		{
			Name:        "generate_chapter",
			Description: "生成当前章节内容（异步）",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if ctx.State.Phase != "writing" {
					return "", agentErr(ctx, "phase_not_writing")
				}
				if ctx.StartAsync == nil {
					return "", agentErr(ctx, "task_running_wait")
				}
				chIdx := ctx.State.CurrentChapterIndex
				ctx.StartAsync("chapter_generation", func(goCtx context.Context) error {
					err := story.GenerateChapterAction(goCtx, ctx.APICfg, ctx.Config, ctx.State, ctx.ProgressPath, ctx.Settings, ctx.Skills, ctx.Logger)
					if err != nil {
						ctx.Logger.ErrorKey("log.chapter_write_failed", err)
					}
					return err
				})
				return agentMsg(ctx, "agent.chapter_task_started", chIdx+1), nil
			},
		},
		{
			Name:        "confirm_chapter",
			Description: "确认当前章节",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if ctx.State.Phase != "writing" {
					return "", agentErr(ctx, "phase_not_writing")
				}
				if err := story.ConfirmChapterAction(ctx.State, ctx.ProgressPath); err != nil {
					if err == story.ErrEmptyChapter {
						return "", agentErr(ctx, "chapter_confirm_empty")
					}
					return "", err
				}
				ch := ctx.State.Chapters[ctx.State.CurrentChapterIndex-1]
				ctx.Logger.SuccessKey("log.chapter_confirmed", ch.Num)
				return agentMsg(ctx, "agent.chapter_confirmed", ch.Num, ch.Title), nil
			},
		},
		{
			Name:        "edit_chapter_content",
			Description: "对章节正文进行局部编辑（同步），无需重写整章。支持 4 种操作：replace_lines（替换行范围）、replace_text（查找替换文本片段）、insert_after_line（在指定行后插入）、append（末尾追加）。适合微调个别段落、修正错误、追加场景等。",
			Parameters:  `{"num": 1, "operation": "replace_lines|replace_text|insert_after_line|append", "start_line": 1, "end_line": 5, "old_text": "要查找的原文", "line": 10, "new_text": "新内容", "content_rev":"read_chapter 返回的版本", "confirm_fact_impact":false}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var req story.EditChapterContentRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if req.Operation == "" {
					return "", agentErr(ctx, "chapter_edit_op_required")
				}
				if req.NewText == "" && req.Operation != story.EditOpReplaceText {
					return "", agentErr(ctx, "chapter_edit_text_required")
				}

				totalLines, err := story.EditChapterContent(ctx.State, req)
				if err != nil {
					return "", agentErr(ctx, "chapter_edit_failed", err)
				}

				if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
					return "", agentErr(ctx, "save_progress_failed", err)
				}

				story.SaveChapterMarkdown(ctx.ProjectDir, story.ChapterState{
					Num:     req.ChapterNum,
					Title:   ctx.State.Chapters[story.FindChapterIdx(ctx.State, req.ChapterNum)].Title,
					Content: ctx.State.Chapters[story.FindChapterIdx(ctx.State, req.ChapterNum)].Content,
				}, "")

				return agentMsg(ctx, "agent.chapter_content_edited", req.ChapterNum, string(req.Operation), totalLines), nil
			},
		},
		{
			Name:        "revise_chapter",
			Description: "根据反馈修订章节正文（异步）。通过 num 指定要修订的章节号（可以是任意已有内容的章节，包括已确认章节）；省略 num 则修订当前写作中的章节。这是修改章节内容的唯一正确方式：只改动目标章节本身，不影响其他章节和大纲。",
			Parameters:  `{"num": 6, "feedback": "具体修改意见"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Num      int    `json:"num"`
					Feedback string `json:"feedback"`
				}
				if err := json.Unmarshal(args, &params); err != nil || strings.TrimSpace(params.Feedback) == "" {
					return "", agentErr(ctx, "missing_feedback")
				}
				if ctx.StartAsync == nil {
					return "", agentErr(ctx, "task_running_wait")
				}
				feedback := params.Feedback
				num := params.Num

				// 未指定章节号 → 修订当前章节（写作流程内）
				if num <= 0 {
					if ctx.State.Phase != "writing" || ctx.State.CurrentChapterIndex >= len(ctx.State.Chapters) {
						return "", agentErr(ctx, "chapter_not_found")
					}
					num = ctx.State.Chapters[ctx.State.CurrentChapterIndex].Num
				}

				// 校验目标章节
				var target *story.ChapterState
				for i := range ctx.State.Chapters {
					if ctx.State.Chapters[i].Num == num {
						target = &ctx.State.Chapters[i]
						break
					}
				}
				if target == nil {
					return "", agentErr(ctx, "chapter_n_not_found", num)
				}
				if target.Content == "" {
					return "", agentErr(ctx, "chapter_content_empty")
				}

				// 当前审核中的章节走完整修订流程（含后续大纲联动），
				// 其他章节走定向最小化修订（零副作用）。
				isCurrent := ctx.State.Phase == "writing" &&
					ctx.State.CurrentChapterIndex < len(ctx.State.Chapters) &&
					ctx.State.Chapters[ctx.State.CurrentChapterIndex].Num == num &&
					(target.Status == story.StatusReview || target.Status == story.StatusWriting)

				chNum := num
				ctx.StartAsync("chapter_revision", func(goCtx context.Context) error {
					var err error
					if isCurrent {
						err = story.ReviseChapterAction(goCtx, ctx.APICfg, ctx.Config, ctx.State, ctx.ProgressPath, feedback, ctx.Settings, ctx.Logger)
					} else {
						err = story.ReviseSpecificChapterAction(goCtx, ctx.APICfg, ctx.Config, ctx.State, ctx.ProgressPath, chNum, feedback, ctx.Settings, ctx.Logger)
					}
					if err != nil {
						ctx.Logger.ErrorKey("log.chapter_revise_failed", err)
					}
					return err
				})
				return agentMsg(ctx, "agent.chapter_revise_started", num), nil
			},
		},
		{
			Name:        "delete_chapter",
			Description: "【危险·不可逆】清除写作前沿章节的正文（保留大纲）。前沿=CurrentChapterIndex 处 review 章，或下一章 pending 时前一 accepted 章，或全书已确认时的最后一章。仅删这一章；删更早章节须用 delete_chapters_from。须先向用户确认。",
			Parameters:  `{"confirm": true}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if len(ctx.State.Chapters) == 0 {
					return "", agentErr(ctx, "no_chapters_to_delete")
				}
				idx, resolveErr := story.ResolveDeleteChapterTarget(ctx.State)
				if resolveErr != nil {
					switch resolveErr {
					case story.ErrWritingChapterCannotDelete:
						return "", agentErr(ctx, "writing_chapter_cannot_delete")
					case story.ErrDeleteFrontierUnavailable:
						return "", agentErr(ctx, "delete_frontier_unavailable")
					default:
						return "", agentErr(ctx, "no_chapters_to_delete")
					}
				}
				targetNum := ctx.State.Chapters[idx].Num
				if msg := requireConfirm(ctx, args, fmt.Sprintf("清除第 %d 章正文（写作前沿）", targetNum)); msg != "" {
					return msg, nil
				}
				num, err := story.DeleteFrontierChapter(ctx.State, ctx.ProgressPath)
				if err != nil {
					switch err {
					case story.ErrWritingChapterCannotDelete:
						return "", agentErr(ctx, "writing_chapter_cannot_delete")
					case story.ErrDeleteFrontierUnavailable:
						return "", agentErr(ctx, "delete_frontier_unavailable")
					default:
						return "", fmt.Errorf("%s: %w", agentMsg(ctx, "save_progress_failed", err), err)
					}
				}
				ctx.Logger.SuccessKey("log.chapter_deleted", num)
				return agentMsg(ctx, "agent.chapter_deleted", num), nil
			},
		},
		{
			Name:        "delete_chapters_from",
			Description: "【危险·不可逆】从指定章节到末尾清除正文内容（保留大纲条目，**不减少章节总数**）。仅当用户明确要求批量删除已写正文时使用。不能用于缩章、不能用于重新生成大纲——缩章/重生请用 generate_outline(mode=replace_last, batch_id, chapter_count, outline_synopsis, confirm=true)。修改某章请用 revise_chapter。",
			Parameters:  `{"num": 6, "confirm": true}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					Num     int  `json:"num"`
					Confirm bool `json:"confirm"`
				}
				json.Unmarshal(args, &params)

				if !params.Confirm {
					affected := 0
					for _, ch := range ctx.State.Chapters {
						if ch.Num >= params.Num {
							affected++
						}
					}
					return agentMsg(ctx, "agent.chapters_bulk_delete_confirm", params.Num, affected), nil
				}

				startIdx := -1
				for i, ch := range ctx.State.Chapters {
					if ch.Num == params.Num {
						startIdx = i
						break
					}
				}
				if startIdx == -1 {
					return "", agentErr(ctx, "chapter_n_not_found", params.Num)
				}
				for i := startIdx; i < len(ctx.State.Chapters); i++ {
					if ctx.State.Chapters[i].Status == story.StatusWriting {
						return "", agentErr(ctx, "writing_range_has_writing")
					}
				}
				deletedCount := len(ctx.State.Chapters) - startIdx
				for i := startIdx; i < len(ctx.State.Chapters); i++ {
					ch := &ctx.State.Chapters[i]
					fsutil.Delete(story.ChapterMarkdownPath(ctx.ProjectDir, ch.Num))
					ch.Content = ""
					ch.Summary = ""
					ch.Status = story.StatusPending
				}
				if ctx.State.CurrentChapterIndex >= startIdx {
					ctx.State.CurrentChapterIndex = startIdx
				}
				if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
					return "", agentErr(ctx, "save_progress_failed", err)
				}
				ctx.Logger.SuccessKey("log.chapters_deleted_from", params.Num, deletedCount)
				return agentMsg(ctx, "agent.chapters_deleted_from", params.Num, deletedCount), nil
			},
		},
		{
			Name:        "create_organization",
			Description: "创建组织",
			Parameters:  `{"name": "组织名", "type": "类型", "description": "描述", "members": ["成员ID"]}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var o story.Organization
				if err := json.Unmarshal(args, &o); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if o.Name == "" {
					return "", agentErr(ctx, "organization_name_empty")
				}
				o.ID = ctx.Settings.NextOrganizationID()
				ctx.Settings.Organizations = append(ctx.Settings.Organizations, o)
				if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
					return "", agentErr(ctx, "save_failed", err)
				}
				if ctx.Logger != nil {
					ctx.Logger.SettingsUpdated()
				}
				return agentMsg(ctx, "agent.organization_created", o.Name, o.ID), nil
			},
		},
		{
			Name:        "update_organization",
			Description: "更新组织信息",
			Parameters:  `{"id": "组织ID", "name": "", "type": "", "description": "", "members": []}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID          string   `json:"id"`
					Name        string   `json:"name"`
					Type        string   `json:"type"`
					Description string   `json:"description"`
					Members     []string `json:"members"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				for i, o := range ctx.Settings.Organizations {
					if o.ID == params.ID || o.Name == params.ID {
						if params.Name != "" {
							ctx.Settings.Organizations[i].Name = params.Name
						}
						if params.Type != "" {
							ctx.Settings.Organizations[i].Type = params.Type
						}
						if params.Description != "" {
							ctx.Settings.Organizations[i].Description = params.Description
						}
						if params.Members != nil {
							ctx.Settings.Organizations[i].Members = params.Members
						}
						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}
						return agentMsg(ctx, "agent.organization_updated", ctx.Settings.Organizations[i].Name), nil
					}
				}
				return agentMsg(ctx, "agent.organization_not_found", params.ID), nil
			},
		},
		{
			Name:        "delete_organization",
			Description: "删除组织",
			Parameters:  `{"id": "组织ID"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID string `json:"id"`
				}
				json.Unmarshal(args, &params)
				for i, o := range ctx.Settings.Organizations {
					if o.ID == params.ID || o.Name == params.ID {
						ctx.Settings.Organizations = append(ctx.Settings.Organizations[:i], ctx.Settings.Organizations[i+1:]...)
						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}
						return agentMsg(ctx, "agent.organization_deleted", o.Name), nil
					}
				}
				return agentMsg(ctx, "agent.organization_not_found", params.ID), nil
			},
		},
		{
			Name:        "create_relation",
			Description: "创建关系",
			Parameters:  `{"source_id": "源ID", "source_type": "源类型", "target_id": "目标ID", "target_type": "目标类型", "label": "关系标签"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var rel story.Relation
				if err := json.Unmarshal(args, &rel); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if rel.SourceID == "" || rel.TargetID == "" {
					return "", agentErr(ctx, "relation_endpoints_empty")
				}
				rel.ID = ctx.Settings.NextRelationID()
				ctx.Settings.Relations = append(ctx.Settings.Relations, rel)
				if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
					return "", agentErr(ctx, "save_failed", err)
				}
				if ctx.Logger != nil {
					ctx.Logger.SettingsUpdated()
				}
				return agentMsg(ctx, "agent.relation_created", rel.ID), nil
			},
		},
		{
			Name:        "update_relation",
			Description: "更新关系",
			Parameters:  `{"id": "关系ID", "source_id": "", "source_type": "", "target_id": "", "target_type": "", "label": ""}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID         string `json:"id"`
					SourceID   string `json:"source_id"`
					SourceType string `json:"source_type"`
					TargetID   string `json:"target_id"`
					TargetType string `json:"target_type"`
					Label      string `json:"label"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				for i, rel := range ctx.Settings.Relations {
					if rel.ID == params.ID {
						if params.SourceID != "" {
							ctx.Settings.Relations[i].SourceID = params.SourceID
						}
						if params.SourceType != "" {
							ctx.Settings.Relations[i].SourceType = params.SourceType
						}
						if params.TargetID != "" {
							ctx.Settings.Relations[i].TargetID = params.TargetID
						}
						if params.TargetType != "" {
							ctx.Settings.Relations[i].TargetType = params.TargetType
						}
						if params.Label != "" {
							ctx.Settings.Relations[i].Label = params.Label
						}
						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}
						return agentMsg(ctx, "agent.relation_updated", ctx.Settings.Relations[i].ID), nil
					}
				}
				return agentMsg(ctx, "agent.relation_not_found", params.ID), nil
			},
		},
		{
			Name:        "delete_relation",
			Description: "删除关系",
			Parameters:  `{"id": "关系ID"}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID string `json:"id"`
				}
				json.Unmarshal(args, &params)
				for i, rel := range ctx.Settings.Relations {
					if rel.ID == params.ID {
						ctx.Settings.Relations = append(ctx.Settings.Relations[:i], ctx.Settings.Relations[i+1:]...)
						if err := story.SaveProjectSettings(ctx.SettingsPath, ctx.Settings); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						if ctx.Logger != nil {
							ctx.Logger.SettingsUpdated()
						}
						return agentMsg(ctx, "agent.relation_deleted"), nil
					}
				}
				return agentMsg(ctx, "agent.relation_not_found", params.ID), nil
			},
		},
		{
			Name:        "suggest_foreshadows",
			Description: "AI 建议伏笔方案（异步）",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if len(ctx.State.Chapters) == 0 {
					return "", agentErr(ctx, "need_generate_outline_first")
				}
				if ctx.StartAsync == nil {
					return "", agentErr(ctx, "task_running_wait")
				}
				ctx.StartAsync("foreshadow_suggest", func(goCtx context.Context) error {
					suggestions, err := story.SuggestForeshadows(goCtx, ctx.APICfg, ctx.Config, ctx.State, ctx.Logger)
					if err != nil {
						ctx.Logger.ErrorKey("log.foreshadow_suggest_failed", err)
						return err
					}
					ctx.Logger.SuccessKey("log.foreshadow_suggest_done", len(suggestions))
					ctx.Logger.ForeshadowSuggestions(suggestions)
					return nil
				})
				return agentMsg(ctx, "agent.foreshadow_suggest_started"), nil
			},
		},
		{
			Name:        "create_foreshadow",
			Description: "创建伏笔",
			Parameters:  `{"name": "伏笔名", "description": "描述", "plant_chapter": 1, "target_chapter": 5}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var req struct {
					Name          string `json:"name"`
					Description   string `json:"description"`
					PlantChapter  int    `json:"plant_chapter"`
					TargetChapter int    `json:"target_chapter"`
				}
				if err := json.Unmarshal(args, &req); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				if req.Name == "" || req.Description == "" {
					return "", agentErr(ctx, "worldview_field_empty")
				}
				fs := story.Foreshadow{
					ID:            story.NextForeshadowID(ctx.State.Foreshadows),
					Name:          req.Name,
					Description:   req.Description,
					PlantChapter:  req.PlantChapter,
					TargetChapter: req.TargetChapter,
					Status:        story.ForeshadowPlanted,
					Events:        []story.ForeshadowEvent{},
				}
				ctx.State.Foreshadows = append(ctx.State.Foreshadows, fs)
				if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
					return "", agentErr(ctx, "save_failed", err)
				}
				_ = story.SaveForeshadowRoadmap(filepath.Dir(ctx.ProgressPath), ctx.State)
				return agentMsg(ctx, "agent.foreshadow_created", fs.Name, fs.ID), nil
			},
		},
		{
			Name:        "update_foreshadow",
			Description: "更新伏笔",
			Parameters:  `{"id": 1, "name": "", "description": "", "plant_chapter": 0, "target_chapter": 0, "status": "", "resolution": ""}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var req struct {
					ID            int    `json:"id"`
					Name          string `json:"name"`
					Description   string `json:"description"`
					PlantChapter  int    `json:"plant_chapter"`
					TargetChapter int    `json:"target_chapter"`
					Status        string `json:"status"`
					Resolution    string `json:"resolution"`
				}
				if err := json.Unmarshal(args, &req); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				idx := -1
				for i, fs := range ctx.State.Foreshadows {
					if fs.ID == req.ID {
						idx = i
						break
					}
				}
				if idx == -1 {
					return "", agentErr(ctx, "foreshadow_not_found")
				}
				fs := &ctx.State.Foreshadows[idx]
				if req.Name != "" {
					fs.Name = req.Name
				}
				if req.Description != "" {
					fs.Description = req.Description
				}
				if req.PlantChapter > 0 {
					fs.PlantChapter = req.PlantChapter
				}
				if req.TargetChapter > 0 {
					fs.TargetChapter = req.TargetChapter
				}
				if req.Status != "" {
					fs.Status = story.ForeshadowStatus(req.Status)
				}
				if req.Resolution != "" {
					fs.Resolution = req.Resolution
				}
				if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
					return "", agentErr(ctx, "save_failed", err)
				}
				_ = story.SaveForeshadowRoadmap(filepath.Dir(ctx.ProgressPath), ctx.State)
				return agentMsg(ctx, "agent.foreshadow_updated", fs.Name), nil
			},
		},
		{
			Name:        "delete_foreshadow",
			Description: "删除伏笔",
			Parameters:  `{"id": 1}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID int `json:"id"`
				}
				json.Unmarshal(args, &params)
				for i, fs := range ctx.State.Foreshadows {
					if fs.ID == params.ID {
						ctx.State.Foreshadows = append(ctx.State.Foreshadows[:i], ctx.State.Foreshadows[i+1:]...)
						if err := story.SaveProgress(ctx.ProgressPath, ctx.State); err != nil {
							return "", agentErr(ctx, "save_failed", err)
						}
						_ = story.SaveForeshadowRoadmap(filepath.Dir(ctx.ProgressPath), ctx.State)
						return agentMsg(ctx, "agent.foreshadow_deleted", fs.Name), nil
					}
				}
				return agentMsg(ctx, "agent.foreshadow_not_found", params.ID), nil
			},
		},
		{
			Name:        "read_skills",
			Description: "获取所有技能及启用状态",
			Parameters:  `{}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var result strings.Builder
				for _, s := range ctx.Skills {
					enabled := false
					if ctx.Config.SkillConfig != nil && ctx.Config.SkillConfig.EnabledSkills != nil {
						enabled = ctx.Config.SkillConfig.EnabledSkills[s.ID]
					}
					status := "❌"
					if enabled {
						status = "✅"
					}
					result.WriteString(fmt.Sprintf("%s [%s] %s (%s)\n  %s\n\n", status, s.Category, s.Name, s.ID, s.Description))
				}
				return result.String(), nil
			},
		},
		{
			Name:        "toggle_skill",
			Description: "启用或禁用技能",
			Parameters:  `{"id": "技能ID", "enabled": true}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				var params struct {
					ID      string `json:"id"`
					Enabled bool   `json:"enabled"`
				}
				if err := json.Unmarshal(args, &params); err != nil {
					return "", agentErr(ctx, "invalid_json", err)
				}
				found := false
				for _, s := range ctx.Skills {
					if s.ID == params.ID {
						found = true
						break
					}
				}
				if !found {
					return "", agentErr(ctx, "skill_not_found")
				}
				if ctx.Config.SkillConfig == nil {
					ctx.Config.SkillConfig = &config.SkillConfig{EnabledSkills: make(map[string]bool)}
				}
				if ctx.Config.SkillConfig.EnabledSkills == nil {
					ctx.Config.SkillConfig.EnabledSkills = make(map[string]bool)
				}
				ctx.Config.SkillConfig.EnabledSkills[params.ID] = params.Enabled
				if err := config.SaveConfig(ctx.CfgPath, ctx.Config); err != nil {
					return "", agentErr(ctx, "save_config_failed", err)
				}
				status := "禁用"
				if params.Enabled {
					status = "启用"
				}
				return agentMsg(ctx, "agent.skill_toggled", params.ID, status), nil
			},
		},
		{
			Name:        "reset_progress",
			Description: "【危险·不可逆】重置所有进度，清除全部章节、大纲和伏笔。仅当用户明确要求重置/清空整个项目进度时使用，且必须先向用户确认。",
			Parameters:  `{"confirm": true}`,
			Execute: func(args json.RawMessage, ctx *AgentContext) (string, error) {
				if msg := requireConfirm(ctx, args, fmt.Sprintf("重置全部进度（共 %d 章及所有伏笔）", len(ctx.State.Chapters))); msg != "" {
					return msg, nil
				}
				if err := story.ResetProgressFiles(ctx.ProgressPath); err != nil {
					return "", agentErr(ctx, "delete_progress_failed", err)
				}
				// 原地清空，保证 Handlers 持有的同一指针也被重置
				*ctx.State = story.Progress{Phase: "outline"}
				ctx.Logger.SuccessKey("agent.progress_reset")
				return agentMsg(ctx, "agent.progress_reset"), nil
			},
		},
	}
}

// ponytail: per-tool-call scratch fields on AgentContext; single-threaded agent loop only.
func (ctx *AgentContext) clearToolMsg() {
	ctx.toolMsgKey = ""
	ctx.toolMsgArgs = nil
}

func (ctx *AgentContext) setToolMsg(key string, args ...any) {
	ctx.toolMsgKey = key
	ctx.toolMsgArgs = i18n.MsgArgs(args...)
}

func (ctx *AgentContext) takeToolMsg() (string, []string) {
	k, a := ctx.toolMsgKey, ctx.toolMsgArgs
	ctx.clearToolMsg()
	return k, a
}

func projectLang(ctx *AgentContext) string {
	if ctx == nil || ctx.Config == nil {
		return i18n.LangZH
	}
	return i18n.NormalizeLanguage(ctx.Config.Language)
}

func agentMsg(ctx *AgentContext, key string, args ...any) string {
	ctx.setToolMsg(key, args...)
	return i18n.T(projectLang(ctx), key, args...)
}

func agentErr(ctx *AgentContext, key string, args ...any) error {
	return fmt.Errorf("%s", i18n.T(projectLang(ctx), key, args...))
}

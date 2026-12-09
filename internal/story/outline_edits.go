package story

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"showmethestory/internal/config"
	"showmethestory/internal/i18n"
	"showmethestory/internal/llm"
)

type ChapterOutlineEdit struct {
	Num        int                        `json:"num"`
	Title      string                     `json:"title"`
	Outline    string                     `json:"outline"`
	Characters *[]OutlineChapterCharacter `json:"characters"`
}

type OutlineEditConflict struct {
	Chapter      int    `json:"chapter"`
	OtherChapter int    `json:"other_chapter"`
	Quote        string `json:"quote"`
	OtherQuote   string `json:"other_quote"`
	Reason       string `json:"reason"`
}

func OutlineEditRevision(state *Progress) string {
	hash := sha256.New()
	for _, ch := range state.Chapters {
		fmt.Fprintf(hash, "%s:%s:%t:%t\n", OutlineChapterRevision(ch), ch.Status, ch.Content != "", ch.Inherited)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func PrepareOutlineEdits(state *Progress, edits []ChapterOutlineEdit) (*Progress, error) {
	if len(edits) == 0 {
		return nil, fmt.Errorf("no chapter outline edits")
	}
	next := *state
	next.Chapters = append([]ChapterState(nil), state.Chapters...)
	seen := make(map[int]bool, len(edits))
	for _, edit := range edits {
		index := FindChapterIdx(state, edit.Num)
		if index < 0 || seen[edit.Num] {
			return nil, fmt.Errorf("unknown or repeated chapter %d", edit.Num)
		}
		ch := state.Chapters[index]
		if ch.Status != StatusPending || ch.Content != "" || ch.Inherited {
			return nil, fmt.Errorf("chapter %d has started writing", edit.Num)
		}
		title, outline := strings.TrimSpace(edit.Title), strings.TrimSpace(edit.Outline)
		if title == "" || outline == "" {
			return nil, fmt.Errorf("chapter %d requires a title and outline", edit.Num)
		}
		if err := EditChapterOutline(&next, edit.Num, title, outline, edit.Characters); err != nil {
			return nil, err
		}
		seen[edit.Num] = true
	}
	return &next, nil
}

func CheckOutlineEdits(ctx context.Context, api *config.APIConfig, cfg *config.Config, state *Progress) ([]OutlineEditConflict, error) {
	system := `Check the supplied chapter outlines for clear contradictions in chronology, facts, characters, and plot. Do not flag mysteries, intentional developments, or stylistic differences. Compare within and across the supplied groups. Return JSON only: {"conflicts":[{"chapter":1,"other_chapter":2,"quote":"exact original text","other_quote":"exact original text","reason":"explanation"}]}. Use only supplied chapter numbers and exact quotes from their titles or outlines. Return {"conflicts":[]} when clear.`
	if i18n.NormalizeLanguage(cfg.Language) == i18n.LangZH {
		system = `核查提供的章纲，找出时间线、事实、人物或情节的明确矛盾。不要把悬念、情节演变或文风差异当成冲突。检查组内及不同组之间的冲突。只返回 JSON：{"conflicts":[{"chapter":1,"other_chapter":2,"quote":"原文","other_quote":"原文","reason":"说明"}]}。章号须出自输入，引文须逐字匹配章名或章纲。没有冲突时返回 {"conflicts":[]}。`
	}
	for _, batch := range state.OutlineBatches {
		if batch.PlannedFinal {
			if i18n.NormalizeLanguage(cfg.Language) == i18n.LangZH {
				system += fmt.Sprintf("\n第 %d 章的作者结尾意图：%s，风格：%s，要求：%s。按结尾意图核查，不强加续写钩子。", batch.EndCh, batch.EndingIntent, batch.EndingStyle, batch.EndingRequirements)
			} else {
				system += fmt.Sprintf("\nAuthor's ending at chapter %d: intent %s, style %s, requirements %s. Respect the ending; do not require a cliffhanger.", batch.EndCh, batch.EndingIntent, batch.EndingStyle, batch.EndingRequirements)
			}
		}
	}
	budget := llm.PromptInputBudget(api)*2/3 - utf8.RuneCountInString(system) - 128
	if budget <= 0 {
		return nil, fmt.Errorf("insufficient input budget for outline review")
	}
	type section struct {
		text        string
		first, last int
	}
	var sections []section
	var current section
	var total, currentSize int
	original := make([]knowledgeDocument, 0, len(state.Chapters))
	for i, ch := range state.Chapters {
		cast, _ := json.Marshal(ch.Characters)
		line := fmt.Sprintf("[%d] %s\n%s\n%s\n\n", ch.Num, ch.Title, ch.Outline, cast)
		size := utf8.RuneCountInString(line)
		if size > budget {
			return nil, fmt.Errorf("chapter %d exceeds outline review budget", ch.Num)
		}
		if currentSize > 0 && currentSize+size > budget*2/3 {
			sections = append(sections, current)
			current = section{first: i}
			currentSize = 0
		}
		current.text += line
		current.last = i + 1
		original = append(original, knowledgeDocument{name: ch.Title, text: line})
		currentSize += size
		total += size
	}
	sections = append(sections, current)
	check := func(text string, evidence map[int]bool) ([]OutlineEditConflict, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := llm.CallAPI(ctx, api, system, text)
		if err != nil {
			return nil, err
		}
		var reply struct {
			Conflicts []OutlineEditConflict `json:"conflicts"`
		}
		if err := json.Unmarshal([]byte(llm.ExtractJSON(raw)), &reply); err != nil || reply.Conflicts == nil {
			return nil, fmt.Errorf("invalid outline review response")
		}
		hasQuote := func(num int, quote string) bool {
			if strings.TrimSpace(quote) == "" {
				return false
			}
			i := FindChapterIdx(state, num)
			if i < 0 || (evidence != nil && !evidence[i]) {
				return false
			}
			ch := state.Chapters[i]
			return strings.Contains(ch.Title, quote) || strings.Contains(ch.Outline, quote)
		}
		for _, c := range reply.Conflicts {
			if strings.TrimSpace(c.Reason) == "" || !hasQuote(c.Chapter, c.Quote) || !hasQuote(c.OtherChapter, c.OtherQuote) {
				return nil, fmt.Errorf("invalid outline conflict evidence")
			}
		}
		return reply.Conflicts, nil
	}
	if total <= budget {
		var whole strings.Builder
		for _, s := range sections {
			whole.WriteString(s.text)
		}
		return check(whole.String(), nil)
	}
	summaryPrompt := "Summarize these outlines or summaries in at most 400 characters. Preserve character identities, timeline, location, relationships, facts, and event prerequisites. Include chapter numbers. Do not invent details. Return summary text only."
	contextLabel := "\nPlanning summaries (navigation only) and relevant outlines:\n"
	if i18n.NormalizeLanguage(cfg.Language) == i18n.LangZH {
		summaryPrompt = "用不超过400字概述所给章纲或摘要，保留人物身份、时间线、地点、关系、事实和事件前提，标明章号，不得虚构。只返回摘要正文。"
		contextLabel = "\n规划摘要（仅供索引）及相关章纲原文：\n"
	}
	summarize := func(text string) (string, error) {
		summary, err := llm.CallAPI(ctx, api, summaryPrompt, text)
		if err != nil {
			return "", err
		}
		summary = strings.TrimSpace(summary)
		if summary == "" || utf8.RuneCountInString(summary) > 500 {
			return "", fmt.Errorf("invalid outline review summary")
		}
		return summary, nil
	}

	// Summarize all sections, then build progressively broader summaries in groups.
	var summaries []knowledgeDocument
	var level []string
	for _, s := range sections {
		summary, err := summarize(s.text)
		if err != nil {
			return nil, err
		}
		level = append(level, summary)
		summaries = append(summaries, knowledgeDocument{text: summary})
	}
	for len(level) > 1 && budget >= 8*501 {
		var parents []string
		for i := 0; i < len(level); i += 8 {
			group := level[i:min(i+8, len(level))]
			parent := group[0]
			if len(group) > 1 {
				var err error
				parent, err = summarize(strings.Join(group, "\n"))
				if err != nil {
					return nil, err
				}
				summaries = append(summaries, knowledgeDocument{text: parent})
			}
			parents = append(parents, parent)
		}
		level = parents
	}
	for _, a := range sections {
		var prompt, navigation strings.Builder
		prompt.WriteString(a.text)
		remaining := budget - utf8.RuneCountInString(a.text+contextLabel)
		if remaining > 0 {
			prompt.WriteString(contextLabel)
		}
		for _, i := range packKnowledge(summaries, rankKnowledge(summaries, a.text), remaining/3) {
			navigation.WriteString(summaries[i].text + "\n")
		}
		prompt.WriteString(navigation.String())
		remaining -= utf8.RuneCountInString(navigation.String())
		evidence := make(map[int]bool)
		for i := a.first; i < a.last; i++ {
			evidence[i] = true
		}
		order := append(rankKnowledge(original, navigation.String()), rankKnowledge(original, a.text)...)
		for _, i := range order {
			if evidence[i] {
				continue
			}
			line := original[i].text
			size := utf8.RuneCountInString(line)
			if size <= remaining {
				prompt.WriteString(line)
				remaining -= size
				evidence[i] = true
			}
		}
		conflicts, err := check(prompt.String(), evidence)
		if err != nil || len(conflicts) > 0 {
			return conflicts, err
		}
	}
	return nil, nil
}

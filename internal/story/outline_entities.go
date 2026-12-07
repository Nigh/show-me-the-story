package story

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"showmethestory/internal/config"
	"showmethestory/internal/i18n"
	"showmethestory/internal/llm"
	"showmethestory/internal/sse"
	"strings"
)

type OutlineEntitySuggestion struct {
	ID             string         `json:"id"`
	BatchID        int            `json:"batch_id"`
	LocalID        string         `json:"local_id"`
	Kind           string         `json:"kind"`
	EntityID       string         `json:"entity_id,omitempty"`
	Fields         map[string]any `json:"fields"`
	SourceChapter  int            `json:"source_chapter"`
	SourceRevision string         `json:"source_revision"`
	Evidence       string         `json:"evidence"`
	Before         map[string]any `json:"before,omitempty"`
	Status         string         `json:"status"`
}

type OutlineEntityDecision struct {
	ID       string `json:"id"`
	Decision string `json:"decision"`
}

type OutlineEntitySuggestionReport struct {
	BatchID     int                       `json:"batch_id"`
	Status      string                    `json:"status"`
	ErrorKey    string                    `json:"error_key,omitempty"`
	Suggestions []OutlineEntitySuggestion `json:"suggestions"`
}

type outlineEntityProposal struct {
	CandidateID string         `json:"candidate_id"`
	Kind        string         `json:"kind"`
	EntityID    string         `json:"entity_id,omitempty"`
	Fields      map[string]any `json:"fields"`
	Chapter     int            `json:"chapter"`
	Evidence    string         `json:"evidence"`
}

var outlineCandidateID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func OutlineChapterRevision(ch ChapterState) string {
	data, _ := json.Marshal(struct {
		Num        int                       `json:"num"`
		Title      string                    `json:"title"`
		Outline    string                    `json:"outline"`
		Characters []OutlineChapterCharacter `json:"characters,omitempty"`
	}{ch.Num, ch.Title, ch.Outline, ch.Characters})
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func outlineEvidenceExists(ch ChapterState, evidence string) bool {
	if strings.Contains(ch.Title, evidence) || strings.Contains(ch.Outline, evidence) {
		return true
	}
	for _, c := range ch.Characters {
		if strings.Contains(c.Name, evidence) || strings.Contains(c.Note, evidence) {
			return true
		}
	}
	return false
}

func outlineEntityPrompt(lang string, batch OutlineBatch, chapters []ChapterState, settings *ProjectSettings) string {
	outline, _ := json.Marshal(chapters)
	entities := map[string]any{"characters": []Character{}, "worldview": []WorldviewEntry{}, "organizations": []Organization{}, "relations": []Relation{}}
	if settings != nil {
		entities = map[string]any{"characters": settings.Characters, "worldview": settings.Worldview, "organizations": settings.Organizations, "relations": settings.Relations}
	}
	registered, _ := json.Marshal(entities)
	if i18n.NormalizeLanguage(lang) == i18n.LangEN {
		return fmt.Sprintf("Review only outline batch %d (%d–%d). Propose explicit additions or changes for characters, worldview entries, organizations, and relationships. Use only facts supported by the supplied outline; omit unknown fields and do not infer. Return {\"suggestions\":[{\"candidate_id\":\"new1\",\"kind\":\"characters|worldview|organizations|relations\",\"entity_id\":\"existing ID when updating\",\"fields\":{},\"chapter\":1,\"evidence\":\"exact contiguous source text\"}]}. Candidate IDs must be unique short identifiers. For relationships, endpoint IDs may be existing IDs or \"candidate:<candidate_id>\" references to a proposed character, worldview entry, or organization in this response. Include source_type/target_type. Use only these fields: characters(name,age,appearance,personality,background,motivation,abilities,notes); worldview(category,name,description,tags); organizations(name,type,description,members); relations(source_id,source_type,target_id,target_type,label). Use existing IDs only from the registered data. Evidence must be an exact substring of the cited chapter title, outline, or structured character list. Leave suggestions empty when no explicit information exists.\nBatch outline: %s\nRegistered story data: %s", batch.ID, batch.StartCh, batch.EndCh, outline, registered)
	}
	return fmt.Sprintf("只审阅第 %d 批大纲（第 %d–%d 章），为角色、世界观条目、组织和关系提出有原文依据的新增或修改建议。只使用所给大纲明确写出的信息；未知字段省略，不得推测。返回 {\"suggestions\":[{\"candidate_id\":\"new1\",\"kind\":\"characters|worldview|organizations|relations\",\"entity_id\":\"修改现有资料时填写已有 ID\",\"fields\":{},\"chapter\":1,\"evidence\":\"与来源完全一致的连续原文\"}]}。candidate_id 必须唯一且简短。关系端点 ID 可用现有 ID，或写成 \"candidate:<candidate_id>\" 引用本次建议中的角色、世界观条目或组织；必须提供 source_type/target_type。仅可使用字段：characters(name,age,appearance,personality,background,motivation,abilities,notes)；worldview(category,name,description,tags)；organizations(name,type,description,members)；relations(source_id,source_type,target_id,target_type,label)。仅可复用已提供的现有 ID。证据必须是被引用章节标题、大纲或结构化角色列表中的精确连续文本。没有明确资料时返回空 suggestions。\n本批大纲：%s\n已登记故事资料：%s", batch.ID, batch.StartCh, batch.EndCh, outline, registered)
}

func outlineEntityFieldsValid(p outlineEntityProposal) error {
	allowed := map[string]string{
		"characters":    " name age appearance personality background motivation abilities notes ",
		"worldview":     " category name description tags ",
		"organizations": " name type description members ",
		"relations":     " source_id source_type target_id target_type label ",
	}[p.Kind]
	if allowed == "" || len(p.Fields) == 0 {
		return fmt.Errorf("invalid candidate kind or fields")
	}
	for key, value := range p.Fields {
		if !strings.Contains(allowed, " "+key+" ") {
			return fmt.Errorf("invalid candidate field")
		}
		if key == "members" {
			members, ok := value.([]any)
			if !ok {
				return fmt.Errorf("invalid candidate members")
			}
			for _, member := range members {
				if _, ok := member.(string); !ok {
					return fmt.Errorf("invalid candidate members")
				}
			}
		} else if text, ok := value.(string); !ok || strings.TrimSpace(text) == "" {
			return fmt.Errorf("invalid candidate value")
		}
	}
	if p.EntityID == "" {
		required := map[string][]string{
			"characters": {"name"}, "worldview": {"category", "name", "description"},
			"organizations": {"name"}, "relations": {"source_id", "source_type", "target_id", "target_type", "label"},
		}[p.Kind]
		for _, key := range required {
			if strings.TrimSpace(fmt.Sprint(p.Fields[key])) == "" || p.Fields[key] == nil {
				return fmt.Errorf("missing candidate field")
			}
		}
	}
	return nil
}

func ValidateOutlineEntityProposals(state *Progress, settings *ProjectSettings, batch OutlineBatch, proposals []outlineEntityProposal) ([]OutlineEntitySuggestion, error) {
	chapters := map[int]ChapterState{}
	for _, ch := range state.Chapters {
		if ch.Num >= batch.StartCh && ch.Num <= batch.EndCh {
			chapters[ch.Num] = ch
		}
	}
	if len(chapters) != batch.EndCh-batch.StartCh+1 {
		return nil, fmt.Errorf("outline batch changed")
	}
	localKinds := map[string]string{}
	existingTargets := map[string]bool{}
	for _, p := range proposals {
		if !outlineCandidateID.MatchString(p.CandidateID) || localKinds[p.CandidateID] != "" {
			return nil, fmt.Errorf("invalid candidate ID")
		}
		if err := outlineEntityFieldsValid(p); err != nil {
			return nil, err
		}
		ch, ok := chapters[p.Chapter]
		if !ok || strings.TrimSpace(p.Evidence) == "" || !outlineEvidenceExists(ch, p.Evidence) {
			return nil, fmt.Errorf("invalid candidate evidence")
		}
		if p.EntityID != "" && (settings == nil || entityAt(settings, p.Kind, p.EntityID) == nil) {
			return nil, fmt.Errorf("unknown candidate entity")
		}
		if p.EntityID != "" {
			target := p.Kind + ":" + p.EntityID
			if existingTargets[target] {
				return nil, fmt.Errorf("duplicate candidate entity")
			}
			existingTargets[target] = true
		}
		localKinds[p.CandidateID] = p.Kind
	}
	for _, p := range proposals {
		if p.Kind != "relations" {
			if p.Kind == "organizations" {
				members, _ := p.Fields["members"].([]any)
				for _, member := range members {
					id, _ := member.(string)
					if strings.HasPrefix(id, "candidate:") {
						if localKinds[strings.TrimPrefix(id, "candidate:")] != "characters" {
							return nil, fmt.Errorf("invalid candidate organization member")
						}
					} else if settings == nil || entityAt(settings, "characters", id) == nil {
						return nil, fmt.Errorf("invalid candidate organization member")
					}
				}
			}
			continue
		}
		for _, endpoint := range []string{"source", "target"} {
			id := fmt.Sprint(p.Fields[endpoint+"_id"])
			typ := fmt.Sprint(p.Fields[endpoint+"_type"])
			if strings.HasPrefix(id, "candidate:") {
				kind := localKinds[strings.TrimPrefix(id, "candidate:")]
				if kind == "" || kind == "relations" || map[string]string{"characters": "character", "worldview": "worldview", "organizations": "organization"}[kind] != typ {
					return nil, fmt.Errorf("invalid candidate relation endpoint")
				}
			} else if settings == nil || entityKindForID(settings, id) != typ {
				return nil, fmt.Errorf("invalid candidate relation endpoint")
			}
		}
	}
	out := make([]OutlineEntitySuggestion, 0, len(proposals))
	for i, p := range proposals {
		ch := chapters[p.Chapter]
		id := fmt.Sprintf("b%d-%s-%d", batch.ID, p.CandidateID, i+1)
		localID := fmt.Sprintf("b%d:%s", batch.ID, p.CandidateID)
		fields := make(map[string]any, len(p.Fields))
		for key, value := range p.Fields {
			fields[key] = value
		}
		for _, key := range []string{"source_id", "target_id"} {
			if ref, ok := fields[key].(string); ok && strings.HasPrefix(ref, "candidate:") {
				fields[key] = "candidate:b" + fmt.Sprint(batch.ID) + ":" + strings.TrimPrefix(ref, "candidate:")
			}
		}
		if members, ok := fields["members"].([]any); ok {
			for j, value := range members {
				if ref, ok := value.(string); ok && strings.HasPrefix(ref, "candidate:") {
					members[j] = "candidate:b" + fmt.Sprint(batch.ID) + ":" + strings.TrimPrefix(ref, "candidate:")
				}
			}
		}
		var before map[string]any
		if settings != nil && p.EntityID != "" {
			before = entityAt(settings, p.Kind, p.EntityID)
		}
		out = append(out, OutlineEntitySuggestion{ID: id, BatchID: batch.ID, LocalID: localID, Kind: p.Kind, EntityID: p.EntityID, Fields: fields, SourceChapter: p.Chapter, SourceRevision: OutlineChapterRevision(ch), Evidence: p.Evidence, Before: before, Status: "pending"})
	}
	return out, nil
}

func entityKindForID(s *ProjectSettings, id string) string {
	for _, kind := range []string{"characters", "worldview", "organizations"} {
		if entityAt(s, kind, id) != nil {
			return map[string]string{"characters": "character", "worldview": "worldview", "organizations": "organization"}[kind]
		}
	}
	return ""
}

func GenerateOutlineEntitySuggestions(ctx context.Context, apiCfg *config.APIConfig, cfg *config.Config, state *Progress, settings *ProjectSettings, batch OutlineBatch, logger *sse.LogBroadcaster) ([]OutlineEntitySuggestion, error) {
	chapters := make([]ChapterState, 0, batch.EndCh-batch.StartCh+1)
	for _, ch := range state.Chapters {
		if ch.Num >= batch.StartCh && ch.Num <= batch.EndCh {
			chapters = append(chapters, ChapterState{Num: ch.Num, Title: ch.Title, Outline: ch.Outline, Characters: ch.Characters})
		}
	}
	if len(chapters) != batch.EndCh-batch.StartCh+1 {
		return nil, fmt.Errorf("outline batch changed")
	}
	prompt := outlineEntityPrompt(cfg.Language, batch, chapters, settings)
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw := llm.CallAPIWithRetryLog(ctx, apiCfg, i18n.SystemPromptFor(cfg.Language, "outline_entity_suggestions_json"), prompt, logger)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var response struct {
			Suggestions []outlineEntityProposal `json:"suggestions"`
		}
		parsed := llm.ExtractJSON(cleanJSONResponse(raw))
		var err error
		if parsed == "" || json.Unmarshal([]byte(parsed), &response) != nil || response.Suggestions == nil {
			err = fmt.Errorf("invalid suggestion JSON")
		} else {
			var suggestions []OutlineEntitySuggestion
			suggestions, err = ValidateOutlineEntityProposals(state, settings, batch, response.Suggestions)
			if err == nil {
				return suggestions, nil
			}
		}
		if attempt == 0 {
			prompt += outlineEntityCorrection(cfg.Language, err)
		}
	}
	return nil, fmt.Errorf("invalid suggestions")
}

func outlineEntityCorrection(lang string, err error) string {
	if i18n.NormalizeLanguage(lang) == i18n.LangEN {
		return "\nThe previous JSON failed validation (" + err.Error() + "). Return the complete corrected JSON. Keep exact evidence, valid IDs, and valid relationship endpoints; do not guess.\n"
	}
	return "\n上次 JSON 校验失败（" + err.Error() + "）。请返回完整修正后的 JSON。证据必须准确，ID 和关系端点必须有效，不得猜测。\n"
}

func RunOutlineEntitySuggestionCheck(ctx context.Context, apiCfg *config.APIConfig, cfg *config.Config, state *Progress, settings *ProjectSettings, batchID int, progressPath string, logger *sse.LogBroadcaster) error {
	var batch OutlineBatch
	for _, item := range state.OutlineBatches {
		if item.ID == batchID {
			batch = item
			break
		}
	}
	if batch.ID == 0 {
		return fmt.Errorf("outline batch not found")
	}
	if settings != nil {
		nextSettings := cloneSettings(settings)
		invalidateSettingSources(nextSettings, state)
		if !reflect.DeepEqual(nextSettings, settings) {
			if err := SaveProjectSettings(OutlineEntitySettingsPath(progressPath), nextSettings); err != nil {
				return err
			}
			*settings = *nextSettings
			logger.SettingsUpdated()
		}
	}
	suggestions, err := GenerateOutlineEntitySuggestions(ctx, apiCfg, cfg, state, settings, batch, logger)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	report := OutlineEntitySuggestionReport{BatchID: batch.ID, Suggestions: suggestions}
	if state.OutlineEntityBatchStatuses == nil {
		state.OutlineEntityBatchStatuses = map[int]string{}
	}
	other := make([]OutlineEntitySuggestion, 0, len(state.OutlineEntitySuggestions)+len(suggestions))
	for _, item := range state.OutlineEntitySuggestions {
		if item.BatchID != batch.ID {
			other = append(other, item)
		}
	}
	if err != nil {
		state.OutlineEntitySuggestions = other
		state.OutlineEntityBatchStatuses[batch.ID] = "failed"
		state.OutlineEntityStatus = "failed"
		state.OutlineEntityErrorKey = "outline.entities.retryFailed"
		report.Status, report.ErrorKey = "failed", state.OutlineEntityErrorKey
		logger.WarnKey("log.outline_entity_suggestions_failed")
	} else {
		state.OutlineEntityBatchID = batch.ID
		state.OutlineEntityBatchStatuses[batch.ID] = "ready"
		state.OutlineEntitySuggestions = append(other, suggestions...)
		state.OutlineEntityStatus = "ready"
		if len(suggestions) == 0 {
			state.OutlineEntityStatus = "complete"
			state.OutlineEntityBatchStatuses[batch.ID] = "complete"
		}
		state.OutlineEntityErrorKey = ""
		report.Status = "ready"
	}
	if saveErr := SaveProgress(progressPath, state); saveErr != nil {
		logger.WarnKey("log.outline_entity_suggestions_save_failed", saveErr)
		return saveErr
	}
	logger.StoryEntitySuggestions(report)
	return err
}

func reserveOutlineEntityID(s *ProjectSettings, kind string) string {
	id := newEntityID(s, kind)
	switch kind {
	case "characters":
		s.Characters = append(s.Characters, Character{ID: id})
	case "worldview":
		s.Worldview = append(s.Worldview, WorldviewEntry{ID: id})
	case "organizations":
		s.Organizations = append(s.Organizations, Organization{ID: id})
	}
	return id
}

func rewriteCandidateRefs(fields map[string]any, selected map[string]OutlineEntitySuggestion, ids map[string]string) error {
	for _, key := range []string{"source_id", "target_id"} {
		id, ok := fields[key].(string)
		if !ok || !strings.HasPrefix(id, "candidate:") {
			continue
		}
		local := strings.TrimPrefix(id, "candidate:")
		suggestion, exists := selected[local]
		if !exists || suggestion.Kind == "relations" || ids[local] == "" {
			return fmt.Errorf("invalid candidate relation endpoint")
		}
		wantType := map[string]string{"characters": "character", "worldview": "worldview", "organizations": "organization"}[suggestion.Kind]
		if fields[strings.TrimSuffix(key, "_id")+"_type"] != wantType {
			return fmt.Errorf("invalid candidate relation endpoint")
		}
		fields[key] = ids[local]
	}
	if members, ok := fields["members"].([]any); ok {
		for i, value := range members {
			if id, ok := value.(string); ok && strings.HasPrefix(id, "candidate:") {
				local := strings.TrimPrefix(id, "candidate:")
				suggestion, exists := selected[local]
				if !exists || suggestion.Kind != "characters" || ids[local] == "" {
					return fmt.Errorf("invalid candidate organization member")
				}
				members[i] = ids[local]
			}
		}
	}
	return nil
}

func ConfirmOutlineEntitySuggestions(settings *ProjectSettings, state *Progress, decisions []OutlineEntityDecision, settingsPath, progressPath string) error {
	if settings == nil || state == nil || len(decisions) == 0 {
		return fmt.Errorf("invalid suggestions")
	}
	nextSettings := cloneSettings(settings)
	nextState := *state
	nextState.OutlineEntitySuggestions = append([]OutlineEntitySuggestion(nil), state.OutlineEntitySuggestions...)
	nextState.OutlineEntityBatchStatuses = make(map[int]string, len(state.OutlineEntityBatchStatuses))
	for batchID, status := range state.OutlineEntityBatchStatuses {
		nextState.OutlineEntityBatchStatuses[batchID] = status
	}
	selected := map[string]OutlineEntitySuggestion{}
	acceptedRefs := map[string]OutlineEntitySuggestion{}
	decisionByID := map[string]string{}
	indexByID := map[string]int{}
	ids := map[string]string{}
	for _, candidate := range nextState.OutlineEntitySuggestions {
		if candidate.Status == "accepted" && candidate.EntityID != "" {
			acceptedRefs[candidate.LocalID] = candidate
			ids[candidate.LocalID] = candidate.EntityID
			continue
		}
		if candidate.Status != "pending" {
			continue
		}
		for _, change := range nextSettings.StoryChanges {
			if change.SourceCandidateID == candidate.ID && change.Status == "applied" {
				acceptedRefs[candidate.LocalID] = candidate
				ids[candidate.LocalID] = change.EntityID
				break
			}
		}
	}
	for _, d := range decisions {
		if d.Decision != "accepted" && d.Decision != "ignored" || decisionByID[d.ID] != "" {
			return fmt.Errorf("invalid decision")
		}
		found := false
		for i, candidate := range nextState.OutlineEntitySuggestions {
			if candidate.ID == d.ID && candidate.Status == "pending" {
				indexByID[d.ID] = i
				selected[candidate.LocalID] = candidate
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown suggestion")
		}
		decisionByID[d.ID] = d.Decision
	}
	for _, candidate := range selected {
		idx := FindChapterIdx(state, candidate.SourceChapter)
		if idx < 0 || OutlineChapterRevision(state.Chapters[idx]) != candidate.SourceRevision {
			return fmt.Errorf("outline_revision_conflict")
		}
		if candidate.EntityID != "" && !reflect.DeepEqual(entityAt(settings, candidate.Kind, candidate.EntityID), candidate.Before) {
			return fmt.Errorf("story_data_conflict")
		}
	}
	for local, candidate := range selected {
		if decisionByID[candidate.ID] != "accepted" || candidate.Kind == "relations" {
			continue
		}
		if ids[local] != "" {
			continue
		}
		if candidate.EntityID != "" {
			ids[local] = candidate.EntityID
		} else {
			ids[local] = reserveOutlineEntityID(nextSettings, candidate.Kind)
		}
	}
	accepted := make([]OutlineEntitySuggestion, 0, len(selected))
	for _, candidate := range selected {
		if decisionByID[candidate.ID] == "accepted" {
			accepted = append(accepted, candidate)
		}
	}
	rank := func(kind string) int {
		switch kind {
		case "characters", "worldview":
			return 0
		case "organizations":
			return 1
		default:
			return 2
		}
	}
	for i := 0; i < len(accepted); i++ {
		for j := i + 1; j < len(accepted); j++ {
			if rank(accepted[j].Kind) < rank(accepted[i].Kind) {
				accepted[i], accepted[j] = accepted[j], accepted[i]
			}
		}
	}
	for _, candidate := range accepted {
		alreadyApplied := false
		for _, change := range nextSettings.StoryChanges {
			if change.SourceCandidateID == candidate.ID && change.Status == "applied" {
				alreadyApplied = true
				ids[candidate.LocalID] = change.EntityID
				break
			}
		}
		if alreadyApplied {
			nextState.OutlineEntitySuggestions[indexByID[candidate.ID]].EntityID = ids[candidate.LocalID]
			continue
		}
		before := entityAt(nextSettings, candidate.Kind, candidate.EntityID)
		if candidate.EntityID != "" && !reflect.DeepEqual(before, candidate.Before) {
			return fmt.Errorf("story_data_conflict")
		}
		fields := make(map[string]any, len(candidate.Fields))
		for k, v := range candidate.Fields {
			fields[k] = v
		}
		candidateRefs := make(map[string]OutlineEntitySuggestion, len(acceptedRefs)+len(selected))
		for local, item := range acceptedRefs {
			candidateRefs[local] = item
		}
		for local, item := range selected {
			candidateRefs[local] = item
		}
		if err := rewriteCandidateRefs(fields, candidateRefs, ids); err != nil {
			return err
		}
		id := candidate.EntityID
		if id == "" {
			id = ids[candidate.LocalID]
		}
		if id == "" && candidate.Kind == "relations" {
			id = newEntityID(nextSettings, "relations")
		}
		if id == "" {
			return fmt.Errorf("invalid suggestion")
		}
		after := map[string]any{}
		for k, v := range before {
			after[k] = v
		}
		for k, v := range fields {
			after[k] = v
		}
		after["id"] = id
		if err := validateEntity(nextSettings, candidate.Kind, after); err != nil {
			return err
		}
		if reflect.DeepEqual(before, after) {
			continue
		}
		if err := putEntity(nextSettings, candidate.Kind, id, after); err != nil {
			return err
		}
		ids[candidate.LocalID] = id
		ref := MemoryReference{Chapter: candidate.SourceChapter, Quote: candidate.Evidence}
		nextSettings.StoryChanges = append(nextSettings.StoryChanges, SettingChange{ID: len(nextSettings.StoryChanges) + 1, Kind: candidate.Kind, EntityID: id, Before: before, After: after, SourceKind: "outline", SourceRevision: candidate.SourceRevision, SourceCandidateID: candidate.ID, Source: ref, Status: "applied"})
	}
	for _, d := range decisions {
		idx := indexByID[d.ID]
		nextState.OutlineEntitySuggestions[idx].Status = d.Decision
		if d.Decision == "accepted" && nextState.OutlineEntitySuggestions[idx].EntityID == "" {
			nextState.OutlineEntitySuggestions[idx].EntityID = ids[nextState.OutlineEntitySuggestions[idx].LocalID]
		}
	}
	affectedBatches := map[int]bool{}
	for _, candidate := range selected {
		affectedBatches[candidate.BatchID] = true
	}
	for batchID := range affectedBatches {
		pending := false
		for _, item := range nextState.OutlineEntitySuggestions {
			if item.BatchID == batchID && item.Status == "pending" {
				pending = true
				break
			}
		}
		if !pending {
			nextState.OutlineEntityBatchStatuses[batchID] = "complete"
			if batchID == nextState.OutlineEntityBatchID {
				nextState.OutlineEntityStatus = "complete"
			}
		}
	}
	settingsChanged := !reflect.DeepEqual(nextSettings, settings)
	if settingsChanged {
		if err := SaveProjectSettings(settingsPath, nextSettings); err != nil {
			return err
		}
		*settings = *nextSettings
	}
	if err := SaveProgress(progressPath, &nextState); err != nil {
		return err
	}
	*state = nextState
	return nil
}

func OutlineEntitySettingsPath(progressPath string) string {
	return filepath.Join(filepath.Dir(progressPath), "settings.json")
}

package story

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"showmethestory/internal/config"
	"showmethestory/internal/devlog"
	"showmethestory/internal/sse"
	"strings"
	"testing"
)

func outlineEntityFixture() (*Progress, *ProjectSettings, OutlineBatch) {
	ch := ChapterState{Num: 1, Title: "星港来客", Outline: "林越救下受伤的机械鸟，随后加入白塔会。", Characters: []OutlineChapterCharacter{{Name: "林越", Note: "白塔会的向导"}}, Status: StatusPending}
	batch := OutlineBatch{ID: 1, StartCh: 1, EndCh: 1}
	return &Progress{Chapters: []ChapterState{ch}, OutlineBatches: []OutlineBatch{batch}}, &ProjectSettings{}, batch
}

func outlineEntityProposals() []outlineEntityProposal {
	return []outlineEntityProposal{
		{CandidateID: "hero", Kind: "characters", Fields: map[string]any{"name": "林越", "background": "白塔会的向导"}, Chapter: 1, Evidence: "林越"},
		{CandidateID: "guild", Kind: "organizations", Fields: map[string]any{"name": "白塔会", "type": "守望组织", "members": []any{"candidate:hero"}}, Chapter: 1, Evidence: "加入白塔会"},
		{CandidateID: "link", Kind: "relations", Fields: map[string]any{"source_id": "candidate:hero", "source_type": "character", "target_id": "candidate:guild", "target_type": "organization", "label": "加入"}, Chapter: 1, Evidence: "加入白塔会"},
	}
}

func TestOutlineChapterRevisionStableAndTracksAllOutlineFields(t *testing.T) {
	ch := ChapterState{Num: 3, Title: "原题", Outline: "原大纲", Characters: []OutlineChapterCharacter{{Name: "林越", Note: "向导"}}}
	want := OutlineChapterRevision(ch)
	data, err := json.Marshal(ch)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip ChapterState
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if got := OutlineChapterRevision(roundTrip); got != want {
		t.Fatalf("revision changed after JSON round trip: %s != %s", got, want)
	}
	for name, changed := range map[string]ChapterState{
		"title":      {Num: ch.Num, Title: "新题", Outline: ch.Outline, Characters: ch.Characters},
		"outline":    {Num: ch.Num, Title: ch.Title, Outline: "新大纲", Characters: ch.Characters},
		"characters": {Num: ch.Num, Title: ch.Title, Outline: ch.Outline, Characters: []OutlineChapterCharacter{{Name: "林越", Note: "新身份"}}},
	} {
		if OutlineChapterRevision(changed) == want {
			t.Fatalf("%s did not affect revision", name)
		}
	}
}

func TestValidateOutlineEntityProposalsChecksEvidenceAndSameBatchReferences(t *testing.T) {
	state, settings, batch := outlineEntityFixture()
	suggestions, err := ValidateOutlineEntityProposals(state, settings, batch, outlineEntityProposals())
	if err != nil || len(suggestions) != 3 {
		t.Fatalf("valid proposals rejected: %v", err)
	}
	if suggestions[1].Fields["members"].([]any)[0] != "candidate:b1:hero" || suggestions[2].Fields["source_id"] != "candidate:b1:hero" {
		t.Fatal("same-batch references were not namespaced")
	}
	for name, mutate := range map[string]func([]outlineEntityProposal){
		"cross-field evidence": func(p []outlineEntityProposal) { p[0].Evidence = "星港来客林越" },
		"missing endpoint":     func(p []outlineEntityProposal) { p[2].Fields["source_id"] = "candidate:missing" },
		"endpoint type":        func(p []outlineEntityProposal) { p[2].Fields["source_type"] = "organization" },
		"invalid member":       func(p []outlineEntityProposal) { p[1].Fields["members"] = []any{"candidate:link"} },
		"duplicate target": func(p []outlineEntityProposal) {
			p[0].EntityID = "c_1"
			p[1].EntityID = "c_1"
			p[1].Kind = "characters"
			p[1].Fields = map[string]any{"name": "林越"}
			p[1].Evidence = "林越"
		},
	} {
		t.Run(name, func(t *testing.T) {
			proposals := outlineEntityProposals()
			mutate(proposals)
			validationSettings := settings
			if name == "duplicate target" {
				validationSettings = &ProjectSettings{Characters: []Character{{ID: "c_1", Name: "林越"}}}
			}
			if _, err := ValidateOutlineEntityProposals(state, validationSettings, batch, proposals); err == nil {
				t.Fatal("invalid proposal accepted")
			}
		})
	}
}

func TestGenerateOutlineEntitySuggestionsRetriesValidationOnce(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			state, settings, batch := outlineEntityFixture()
			calls := 0
			api := batchAPI(t, func(prompt string) string {
				calls++
				if calls == 1 {
					return `{"suggestions":[{"candidate_id":"hero","kind":"characters","fields":{"name":"林越"},"chapter":1,"evidence":"不存在的证据"}]}`
				}
				correction := "The previous JSON failed validation"
				if lang == "zh" {
					correction = "上次 JSON 校验失败"
				}
				if !strings.Contains(prompt, correction) {
					t.Errorf("retry prompt missing correction for %s", lang)
				}
				return `{"suggestions":[{"candidate_id":"hero","kind":"characters","fields":{"name":"林越"},"chapter":1,"evidence":"林越"}]}`
			})
			cfg := config.DefaultConfigForLang(lang)
			got, err := GenerateOutlineEntitySuggestions(context.Background(), api, cfg, state, settings, batch, sse.NewLogBroadcaster())
			if err != nil || calls != 2 || len(got) != 1 {
				t.Fatalf("calls=%d suggestions=%d err=%v", calls, len(got), err)
			}
		})
	}
}

func TestOutlineEntityRetryAddressesDuplicateUpdatesAndRelationshipEndpoints(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			state, settings, batch := outlineEntityFixture()
			settings.Characters = []Character{{ID: "c_1", Name: "林越"}}
			calls := 0
			api := batchAPI(t, func(prompt string) string {
				calls++
				for _, rule := range []string{"(kind, entity_id)", "source_type", "target_type", "organization", "candidate:<candidate_id>"} {
					if !strings.Contains(prompt, rule) {
						t.Errorf("missing extraction rule %q", rule)
					}
				}
				proposals := outlineEntityProposals()
				proposals[0].EntityID = "c_1"
				proposals[2].Fields["source_id"] = "c_1"
				if calls == 1 {
					duplicate := proposals[0]
					duplicate.CandidateID = "hero-update"
					proposals = append(proposals, duplicate)
					proposals[2].Fields["source_type"] = "characters"
					proposals[2].Fields["target_id"] = "candidate:missing"
				} else {
					for _, reason := range []string{
						"duplicate candidate entity at suggestions 1 and 4",
						"suggestion 3: relationship source_type must be character",
						"suggestion 3: unresolved relationship target ID",
					} {
						if !strings.Contains(prompt, reason) {
							t.Errorf("retry prompt missing %q", reason)
						}
					}
				}
				data, _ := json.Marshal(map[string]any{"suggestions": proposals})
				return string(data)
			})
			suggestions, err := GenerateOutlineEntitySuggestions(context.Background(), api, config.DefaultConfigForLang(lang), state, settings, batch, sse.NewLogBroadcaster())
			if err != nil || calls != 2 || len(suggestions) != 3 {
				t.Fatalf("calls=%d suggestions=%d err=%v", calls, len(suggestions), err)
			}
		})
	}
}

func TestOutlineEntityRejectionDiagnostics(t *testing.T) {
	dir := t.TempDir()
	devlog.Init(dir, "test")
	defer devlog.Close()
	state, settings, batch := outlineEntityFixture()
	calls := 0
	api := batchAPI(t, func(string) string {
		calls++
		if calls == 1 {
			return `{"unexpected":"private-output-marker"}`
		}
		return `{"suggestions":[{"candidate_id":"hero","kind":"characters","fields":{"name":"林越"},"chapter":1,"evidence":"private-output-marker"}]}`
	})
	ctx := devlog.WithTask(context.Background(), "42")
	_, err := GenerateOutlineEntitySuggestions(ctx, api, config.DefaultConfig(), state, settings, batch, sse.NewLogBroadcaster())
	if err == nil {
		t.Fatal("invalid suggestions passed validation")
	}
	log, err := os.ReadFile(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "private-output-marker") {
		t.Fatal("diagnostic contains private model output")
	}
	var stages []string
	var reasons []string
	for _, line := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		var event struct {
			Event   string `json:"event"`
			TaskID  string `json:"task_id"`
			Attempt int    `json:"attempt"`
			Stage   string `json:"stage"`
			Reason  string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Event != "outline_entity_extraction_rejected" {
			continue
		}
		if event.TaskID != "42" || event.Attempt != len(stages)+1 {
			t.Fatalf("incorrect attempt context: %+v", event)
		}
		stages = append(stages, event.Stage)
		reasons = append(reasons, event.Reason)
	}
	if !reflect.DeepEqual(stages, []string{"decode", "validate"}) ||
		!reflect.DeepEqual(reasons, []string{"missing or null suggestions array", "invalid candidate evidence"}) {
		t.Fatalf("got stages %v and reasons %v", stages, reasons)
	}
}

func TestConfirmOutlineEntitySuggestionsValidatesAllBeforeCommitAndIsRetrySafe(t *testing.T) {
	t.Run("stale revision and invalid later candidate commit nothing", func(t *testing.T) {
		state, settings, batch := outlineEntityFixture()
		suggestions, err := ValidateOutlineEntityProposals(state, settings, batch, outlineEntityProposals())
		if err != nil {
			t.Fatal(err)
		}
		state.OutlineEntitySuggestions = suggestions
		state.OutlineEntityBatchID = batch.ID
		state.OutlineEntityStatus = "ready"
		beforeSettings, beforeState := cloneSettings(settings), *state
		root := t.TempDir()
		decisions := []OutlineEntityDecision{{ID: suggestions[0].ID, Decision: "accepted"}}
		state.Chapters[0].Outline += "修订"
		if err := ConfirmOutlineEntitySuggestions(settings, state, decisions, filepath.Join(root, "settings.json"), filepath.Join(root, "progress.json")); err == nil || err.Error() != "outline_revision_conflict" {
			t.Fatalf("stale candidate result: %v", err)
		}
		if !reflect.DeepEqual(settings, beforeSettings) || !reflect.DeepEqual(state.OutlineEntitySuggestions, beforeState.OutlineEntitySuggestions) {
			t.Fatal("stale candidate partially changed state")
		}
		state.Chapters[0].Outline = beforeState.Chapters[0].Outline
		suggestions[2].Fields["target_id"] = "c_missing"
		state.OutlineEntitySuggestions = suggestions
		decisions = []OutlineEntityDecision{}
		for _, item := range suggestions {
			decisions = append(decisions, OutlineEntityDecision{ID: item.ID, Decision: "accepted"})
		}
		if err := ConfirmOutlineEntitySuggestions(settings, state, decisions, filepath.Join(root, "settings.json"), filepath.Join(root, "progress.json")); err == nil {
			t.Fatal("invalid final candidate was accepted")
		}
		if !reflect.DeepEqual(settings, beforeSettings) {
			t.Fatal("an earlier candidate was committed before full validation")
		}
		if _, err := os.Stat(filepath.Join(root, "settings.json")); !os.IsNotExist(err) {
			t.Fatalf("failed validation wrote settings: %v", err)
		}
	})

	t.Run("retry after progress save failure does not consume another ID", func(t *testing.T) {
		state, settings, batch := outlineEntityFixture()
		proposals := outlineEntityProposals()[:1]
		suggestions, err := ValidateOutlineEntityProposals(state, settings, batch, proposals)
		if err != nil {
			t.Fatal(err)
		}
		state.OutlineEntitySuggestions = suggestions
		state.OutlineEntityBatchID = batch.ID
		state.OutlineEntityStatus = "ready"
		root := t.TempDir()
		settingsPath := filepath.Join(root, "settings.json")
		badProgressPath := filepath.Join(root, "occupied")
		if err := os.MkdirAll(badProgressPath, 0755); err != nil {
			t.Fatal(err)
		}
		decision := []OutlineEntityDecision{{ID: suggestions[0].ID, Decision: "accepted"}}
		if err := ConfirmOutlineEntitySuggestions(settings, state, decision, settingsPath, badProgressPath); err == nil {
			t.Fatal("expected progress save failure")
		}
		if len(settings.Characters) != 1 || settings.Characters[0].ID != "c_1" {
			t.Fatalf("first commit did not assign one stable ID: %+v", settings.Characters)
		}
		if err := ConfirmOutlineEntitySuggestions(settings, state, decision, settingsPath, filepath.Join(root, "progress.json")); err != nil {
			t.Fatal(err)
		}
		if len(settings.Characters) != 1 || settings.Characters[0].ID != "c_1" || len(settings.StoryChanges) != 1 || state.OutlineEntitySuggestions[0].Status != "accepted" {
			t.Fatalf("retry duplicated or lost accepted entity: settings=%+v status=%s", settings, state.OutlineEntitySuggestions[0].Status)
		}
	})
}

func TestInvalidateOutlineSourcesPreservesBodySourcesAndAuthorEdits(t *testing.T) {
	ch := factChapter(1, "林越踏入星港。")
	ch.Title, ch.Outline = "星港来客", "林越救下机械鸟。"
	state := &Progress{Chapters: []ChapterState{ch}}
	character := Character{ID: "c_1", Name: "林越"}
	worldview := WorldviewEntry{ID: "w_1", Category: "rule", Name: "港口法则", Description: "原规则"}
	settings := &ProjectSettings{
		Characters: []Character{character},
		Worldview:  []WorldviewEntry{worldview},
		StoryChanges: []SettingChange{
			{ID: 1, Kind: "characters", EntityID: character.ID, SourceKind: "body", Source: MemoryReference{Chapter: 1, BlockID: ch.Blocks[0].ID, Quote: ch.Blocks[0].Text}, After: entityAt(&ProjectSettings{Characters: []Character{character}}, "characters", character.ID), Status: "applied"},
			{ID: 2, Kind: "worldview", EntityID: worldview.ID, SourceKind: "outline", SourceRevision: OutlineChapterRevision(ch), Source: MemoryReference{Chapter: 1, Quote: "港口法则"}, After: entityAt(&ProjectSettings{Worldview: []WorldviewEntry{worldview}}, "worldview", worldview.ID), Status: "applied"},
		},
	}
	state.Chapters[0].Content = ""
	state.Chapters[0].Blocks = nil
	invalidateSettingSources(settings, state)
	if entityAt(settings, "characters", character.ID) != nil || entityAt(settings, "worldview", worldview.ID) == nil || settings.StoryChanges[0].Status != "reverted" || settings.StoryChanges[1].Status != "applied" {
		t.Fatal("body clearing did not isolate source rollback")
	}

	settings.Worldview[0].Description = "作者更新的规则"
	state.Chapters[0].Outline = "修改后的大纲。"
	invalidateSettingSources(settings, state)
	if settings.Worldview[0].Description != "作者更新的规则" || settings.StoryChanges[1].Status != "superseded" {
		t.Fatal("outline rollback overwrote an author edit")
	}
	if got := settings.StoryChanges[len(settings.StoryChanges)-1]; got.Status != "pending" || got.Reason != "source_changed" || got.SourceKind != "outline" {
		t.Fatalf("missing outline withdrawal proposal: %+v", got)
	}
}

func TestGenerateOutlineEntitySuggestionsDoesNotWriteSettingsOnFinalFailure(t *testing.T) {
	state, settings, batch := outlineEntityFixture()
	before := cloneSettings(settings)
	calls := 0
	api := batchAPI(t, func(string) string {
		calls++
		return `{"suggestions":[{"candidate_id":"bad","kind":"characters","fields":{"name":"林越"},"chapter":1,"evidence":"伪造"}]}`
	})
	_, err := GenerateOutlineEntitySuggestions(context.Background(), api, config.DefaultConfig(), state, settings, batch, sse.NewLogBroadcaster())
	if err == nil || calls != 2 || !reflect.DeepEqual(settings, before) || len(state.OutlineEntitySuggestions) != 0 {
		t.Fatalf("calls=%d err=%v state/settings changed", calls, err)
	}
}

func TestOutlineEntityBatchFailuresRemainRetryableAfterLaterBatch(t *testing.T) {
	state, settings, first := outlineEntityFixture()
	secondChapter := ChapterState{Num: 2, Title: "新港", Outline: "新的港口规则", Status: StatusPending}
	state.Chapters = append(state.Chapters, secondChapter)
	first.EndCh = 1
	second := OutlineBatch{ID: 2, StartCh: 2, EndCh: 2}
	state.OutlineBatches = []OutlineBatch{first, second}
	calls := 0
	api := batchAPI(t, func(string) string {
		calls++
		if calls <= 2 {
			return `{"suggestions":[{"candidate_id":"bad","kind":"characters","fields":{"name":"林越"},"chapter":1,"evidence":"伪造"}]}`
		}
		return `{"suggestions":[]}`
	})
	root := t.TempDir()
	logger := sse.NewLogBroadcaster()
	defer logger.Close()
	cfg := config.DefaultConfig()
	if err := RunOutlineEntitySuggestionCheck(context.Background(), api, cfg, state, settings, first.ID, filepath.Join(root, "progress.json"), logger); err == nil {
		t.Fatal("expected first batch extraction failure")
	}
	if state.OutlineEntityBatchStatuses[first.ID] != "failed" {
		t.Fatalf("first batch failure was not recorded: %+v", state.OutlineEntityBatchStatuses)
	}
	if err := RunOutlineEntitySuggestionCheck(context.Background(), api, cfg, state, settings, second.ID, filepath.Join(root, "progress.json"), logger); err != nil {
		t.Fatal(err)
	}
	if state.OutlineEntityBatchStatuses[first.ID] != "failed" || state.OutlineEntityBatchStatuses[second.ID] != "complete" {
		t.Fatalf("later batch overwrote earlier status: %+v", state.OutlineEntityBatchStatuses)
	}
	data, err := os.ReadFile(filepath.Join(root, "progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored Progress
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.OutlineEntityBatchStatuses[first.ID] != "failed" || stored.OutlineEntityBatchStatuses[second.ID] != "complete" {
		t.Fatalf("batch statuses were not persisted: %+v", stored.OutlineEntityBatchStatuses)
	}
}

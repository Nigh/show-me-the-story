package i18n

import (
	"fmt"
	"net/http"
	"strings"
)

const (
	LangZH = "zh"
	LangEN = "en"
)

// NormalizeLanguage returns "zh" / "en"; unknown values fall back to "zh".
func NormalizeLanguage(lang string) string {
	switch lang {
	case LangEN, "en-US", "en-GB":
		return LangEN
	default:
		return LangZH
	}
}

// FromRequest extracts the UI locale to use for response messages.
// Priority: X-UI-Locale header > locale query param > Accept-Language > "zh".
func FromRequest(r *http.Request) string {
	if r == nil {
		return LangZH
	}
	if v := strings.TrimSpace(r.Header.Get("X-UI-Locale")); v != "" {
		return NormalizeLanguage(v)
	}
	if v := strings.TrimSpace(r.URL.Query().Get("locale")); v != "" {
		return NormalizeLanguage(v)
	}
	if v := strings.TrimSpace(r.Header.Get("Accept-Language")); v != "" {
		first := strings.SplitN(v, ",", 2)[0]
		return NormalizeLanguage(first)
	}
	return LangZH
}

// errorCatalog maps a stable error key to its zh/en messages.
// Messages may contain %s for args.
var errorCatalog = map[string]map[string]string{
	"backup_failed":            {LangZH: "项目备份失败：%v", LangEN: "Project backup failed: %v"},
	"restore_failed":           {LangZH: "项目恢复失败：%v", LangEN: "Project restore failed: %v"},
	"chapter_load_failed":      {LangZH: "第 %d 章文件无法加载，项目未打开。请保留原文件并检查或从备份恢复：%s（%v）", LangEN: "Chapter %d could not be loaded; the project was not opened. Preserve the original file and check it or restore a backup: %s (%v)"},
	"project_load_failed":      {LangZH: "项目加载或保存恢复失败，项目未打开：%s", LangEN: "Project loading or save recovery failed; the project was not opened: %s"},
	"setting_has_dependents":   {LangZH: "其他关系或组织仍引用该设定，请先核对并处理依赖", LangEN: "Other relationships or organizations still reference this setting; review those dependencies first"},
	"ending_invalid":           {LangZH: "结尾选项无效，自定义结尾必须填写要求", LangEN: "Invalid ending options; a custom ending requires instructions"},
	"ending_continue_confirm":  {LangZH: "继续追加将取消原预定完结标记，请确认继续创作", LangEN: "Confirm continuing: this removes the previous planned final-chapter marker"},
	"fact_impact_confirm":      {LangZH: "此修改影响关联事实，请核对后确认并提交当前正文版本", LangEN: "This edit affects linked facts; review and confirm with the current content revision"},
	"content_version_conflict": {LangZH: "正文已变更，请刷新后重新核对", LangEN: "The chapter changed; refresh and review again"},
	"knowledge_failed":         {LangZH: "事实或设定同步未完成，请重试", LangEN: "Fact or setting synchronization is incomplete; retry"},
	"batch_synopsis_required":  {LangZH: "请填写本批大纲梗概", LangEN: "An outline synopsis is required for this batch"},
	"batch_count_invalid":      {LangZH: "每批章节数必须为 1 到 36", LangEN: "Each batch must contain 1 to 36 chapters"},
	"batch_mode_invalid":       {LangZH: "无效的批次生成模式", LangEN: "Invalid batch generation mode"},
	"batch_book_completed":     {LangZH: "作品已完结，请先恢复连载", LangEN: "Resume the completed book before generating a batch"},
	"batch_chapter_busy":       {LangZH: "请先处理写作中或待审核章节", LangEN: "Finish the chapter being written or reviewed first"},
	"batch_replace_invalid":    {LangZH: "只能重新规划末尾且全部未写的完整批次", LangEN: "Only the last entirely unwritten batch can be replanned"},
	"batch_response_invalid":   {LangZH: "模型返回的章节数量或编号不符合本批要求，请重试", LangEN: "The model returned incorrect chapter numbers or count; please retry"},

	"missing_project_name": {
		LangZH: "缺少项目名称",
		LangEN: "Project name is required",
	},
	"project_name_invalid_chars": {
		LangZH: "项目名称包含非法字符",
		LangEN: "Project name contains invalid characters",
	},
	"project_exists": {
		LangZH: "项目已存在",
		LangEN: "Project already exists",
	},
	"project_incompatible": {
		LangZH: "这不是 v4 项目。请使用与项目版本匹配的旧版程序打开。",
		LangEN: "This is not a v4 project. Open it with the matching older application version.",
	},
	"create_project_dir_failed": {
		LangZH: "创建项目目录失败: %s",
		LangEN: "Failed to create project directory: %s",
	},
	"init_project_config_failed": {
		LangZH: "初始化项目配置失败: %s",
		LangEN: "Failed to initialise project config: %s",
	},
	"select_project_first": {
		LangZH: "请先选择一个项目",
		LangEN: "Please select a project first",
	},
	"task_running_locked": {
		LangZH: "有AI任务正在运行，暂不能修改，请等待任务完成或先停止任务",
		LangEN: "An AI task is running; please wait or stop it before editing",
	},
	"task_running_wait": {
		LangZH: "有任务正在运行，请等待完成",
		LangEN: "A task is running; please wait until it finishes",
	},
	"no_task_running": {
		LangZH: "没有正在运行的任务",
		LangEN: "No task is currently running",
	},
	"invalid_json": {
		LangZH: "无效的JSON: %s",
		LangEN: "Invalid JSON: %s",
	},
	"missing_feedback": {
		LangZH: "缺少 feedback 字段",
		LangEN: "feedback field is required",
	},
	"missing_content": {
		LangZH: "缺少 content 字段",
		LangEN: "content field is required",
	},
	"missing_fields": {
		LangZH: "缺少 fields 字段",
		LangEN: "fields array is required",
	},
	"no_pending_changes": {
		LangZH: "没有待确认的配置变更",
		LangEN: "No pending config changes",
	},
	"load_pending_config_failed": {
		LangZH: "加载待确认配置失败: %s",
		LangEN: "Failed to load pending config changes: %s",
	},
	"save_pending_config_failed": {
		LangZH: "保存待确认配置失败: %s",
		LangEN: "Failed to save pending config changes: %s",
	},
	"delete_pending_config_failed": {
		LangZH: "清除待确认配置失败: %s",
		LangEN: "Failed to clear pending config changes: %s",
	},
	"invalid_chapter_num": {
		LangZH: "无效的章节编号",
		LangEN: "Invalid chapter number",
	},
	"chapter_not_found": {
		LangZH: "章节不存在",
		LangEN: "Chapter not found",
	},
	"chapter_n_not_found": {
		LangZH: "章节 %s 不存在",
		LangEN: "Chapter %s not found",
	},
	"block_not_found": {
		LangZH: "指定的段落 block 不存在",
		LangEN: "The specified block does not exist",
	},
	"block_text_required": {
		LangZH: "block 内容不能为空",
		LangEN: "Block text is required",
	},
	"phase_not_outline": {
		LangZH: "当前不在大纲阶段",
		LangEN: "Not in outline phase",
	},
	"outline_entity_retry_unavailable": {
		LangZH: "此批资料提取没有可重试的失败记录，请刷新页面后重试",
		LangEN: "This batch has no failed extraction to retry. Refresh the page and try again.",
	},
	"phase_not_writing": {
		LangZH: "当前不在写作阶段",
		LangEN: "Not in writing phase",
	},
	"outline_empty": {
		LangZH: "大纲为空，请先生成大纲",
		LangEN: "Outline is empty; generate an outline first",
	},
	"outline_confirm_failed": {
		LangZH: "确认大纲失败: %s",
		LangEN: "Failed to confirm outline: %s",
	},
	"writing_chapter_present": {
		LangZH: "有正在写作/审核中的章节，请先处理后再重新生成大纲",
		LangEN: "There are chapters in writing/review; finish them before regenerating the outline",
	},
	"accepted_chapter_present": {
		LangZH: "存在已确认章节，无法整体重新生成大纲。如需追加章节请使用「生成后续大纲」",
		LangEN: "Confirmed chapters exist; cannot regenerate the full outline. Use \"Generate Continuation Outline\" to append.",
	},
	"writing_chapter_present_delete": {
		LangZH: "有正在写作/审核中的章节，请先处理后再删除大纲",
		LangEN: "There are chapters in writing/review; finish them before deleting the outline",
	},
	"reset_progress_locked": {
		LangZH: "有任务正在运行，无法重置进度",
		LangEN: "A task is running; cannot reset progress",
	},
	"delete_chapter_locked": {
		LangZH: "有任务正在运行，无法删除章节",
		LangEN: "A task is running; cannot delete chapter",
	},
	"delete_outline_locked": {
		LangZH: "有任务正在运行，无法删除大纲",
		LangEN: "A task is running; cannot delete outline",
	},
	"delete_project_locked": {
		LangZH: "有任务正在运行，无法删除项目",
		LangEN: "A task is running; cannot delete project",
	},
	"cannot_delete_current_project": {
		LangZH: "不能删除当前正在使用的项目",
		LangEN: "Cannot delete the currently active project",
	},
	"project_not_found": {
		LangZH: "项目不存在",
		LangEN: "Project not found",
	},
	"delete_project_failed": {
		LangZH: "删除项目失败: %s",
		LangEN: "Failed to delete project: %s",
	},
	"delete_progress_failed": {
		LangZH: "删除进度文件失败: %s",
		LangEN: "Failed to delete progress file: %s",
	},
	"no_chapters_to_delete": {
		LangZH: "没有可删除的章节",
		LangEN: "No chapters to delete",
	},
	"writing_chapter_cannot_delete": {
		LangZH: "正在写作中的章节无法删除",
		LangEN: "Cannot delete a chapter that is being written",
	},
	"delete_frontier_unavailable": {
		LangZH: "当前写作前沿没有可删除的章节正文",
		LangEN: "No chapter content at the writing frontier to delete",
	},
	"writing_range_has_writing": {
		LangZH: "删除范围内有正在写作中的章节，无法删除",
		LangEN: "Delete range contains a chapter being written; cannot delete",
	},
	"save_progress_failed": {
		LangZH: "保存进度失败: %s",
		LangEN: "Failed to save progress: %s",
	},
	"save_failed": {
		LangZH: "保存失败: %s",
		LangEN: "Save failed: %s",
	},
	"save_config_failed": {
		LangZH: "保存配置失败: %s",
		LangEN: "Failed to save config: %s",
	},
	"save_api_config_failed": {
		LangZH: "保存API配置失败: %s",
		LangEN: "Failed to save API config: %s",
	},
	"serialize_config_failed": {
		LangZH: "序列化配置失败: %s",
		LangEN: "Failed to serialise config: %s",
	},
	"serialize_api_config_failed": {
		LangZH: "序列化API配置失败: %s",
		LangEN: "Failed to serialise API config: %s",
	},
	"api_models_failed": {LangZH: "获取模型列表失败，可继续手动输入模型名称：%s", LangEN: "Could not load models; you can still enter a model name manually: %s"},
	"api_test_timeout": {
		LangZH: "连接超时（15秒）",
		LangEN: "Connection timed out (15s)",
	},
	"api_config_read_only": {LangZH: "此部署的 API 配置为只读。", LangEN: "API settings are read-only for this deployment."},
	"api_model_budget_invalid": {
		LangZH: "模型 token 预算无效：输入和输出各至少需要 8192 tokens，另需保留上下文余量。请检查 API 配置。",
		LangEN: "Invalid model budget: input and output each require at least 8192 tokens, plus context headroom. Check API settings.",
	},
	"outline_edit_stale": {
		LangZH: "大纲已更新。请核对当前大纲，再重新编辑。",
		LangEN: "The outline has changed. Review the current outline and start a new edit.",
	},
	"outline_edit_check_failed": {
		LangZH: "大纲校验未完成，草稿未保存：%s",
		LangEN: "Outline review did not complete. Draft not saved: %s",
	},
	"api_test_failed": {
		LangZH: "测试失败: %s",
		LangEN: "Test failed: %s",
	},
	"api_test_success": {
		LangZH: "连接成功",
		LangEN: "Connection succeeded",
	},
	"character_name_empty": {
		LangZH: "角色名不能为空",
		LangEN: "Character name is required",
	},
	"character_not_found": {
		LangZH: "角色不存在",
		LangEN: "Character not found",
	},
	"worldview_field_empty": {
		LangZH: "名称和描述不能为空",
		LangEN: "Name and description are required",
	},
	"worldview_not_found": {
		LangZH: "世界观条目不存在",
		LangEN: "Worldview entry not found",
	},
	"organization_name_empty": {
		LangZH: "组织名不能为空",
		LangEN: "Organization name is required",
	},
	"organization_not_found": {
		LangZH: "组织不存在",
		LangEN: "Organization not found",
	},
	"relation_endpoints_empty": {
		LangZH: "源和目标不能为空",
		LangEN: "Source and target are required",
	},
	"relation_not_found": {
		LangZH: "关系不存在",
		LangEN: "Relation not found",
	},
	"foreshadow_name_required": {
		LangZH: "缺少 name",
		LangEN: "name field is required",
	},
	"foreshadow_desc_required": {
		LangZH: "缺少 description",
		LangEN: "description field is required",
	},
	"foreshadow_not_found": {
		LangZH: "伏笔不存在",
		LangEN: "Foreshadow not found",
	},
	"invalid_foreshadow_id": {
		LangZH: "无效的伏笔ID",
		LangEN: "Invalid foreshadow id",
	},
	"need_generate_outline_first": {
		LangZH: "请先生成大纲",
		LangEN: "Generate an outline first",
	},
	"import_project_not_empty": {
		LangZH: "项目已有章节，只能在空项目中导入",
		LangEN: "Project already has chapters; import only works in an empty project",
	},
	"import_nothing_to_resume": {
		LangZH: "没有待恢复的导入任务",
		LangEN: "No interrupted import to resume",
	},
	"book_not_complete": {
		LangZH: "全书尚未完成（需所有章节已确认）",
		LangEN: "Book is not yet complete (all chapters must be confirmed)",
	},
	"proofread_backup_required": {
		LangZH: "进入完稿校订前请先导出未校订的全文和大纲",
		LangEN: "Export the unproofread manuscript and outlines before final proofreading",
	},
	"proofread_resume_forbidden": {
		LangZH: "该项目的正文已经进入完稿校订；请创建续写项目",
		LangEN: "This manuscript has entered final proofreading; create a continuation project instead",
	},
	"proofread_undo_conflict": {
		LangZH: "无法撤销校订：%s",
		LangEN: "Cannot undo proofreading: %s",
	},
	"proofread_issue_not_found": {
		LangZH: "校订问题不存在",
		LangEN: "Proofreading issue not found",
	},
	"need_polish_skill": {
		LangZH: "没有启用的润色技能，请先在技能管理页启用 polish 类技能",
		LangEN: "No polish skill enabled; enable a polish-type skill on the Skills page first",
	},
	"chapter_confirm_empty": {LangZH: "章节正文为空，请重新生成后再确认", LangEN: "Chapter prose is empty; regenerate before accepting"},
	"chapter_content_empty": {
		LangZH: "章节内容为空，无法润色",
		LangEN: "Chapter content is empty; cannot polish",
	},
	"chapter_edit_op_required": {
		LangZH: "缺少 operation 参数，必须为 replace_lines / replace_text / insert_after_line / append 之一",
		LangEN: "Missing operation parameter; must be one of: replace_lines / replace_text / insert_after_line / append",
	},
	"chapter_edit_text_required": {
		LangZH: "new_text 不能为空",
		LangEN: "new_text must not be empty",
	},
	"chapter_edit_failed": {
		LangZH: "章节编辑失败: %s",
		LangEN: "Chapter edit failed: %s",
	},
	"chapter_in_writing": {
		LangZH: "章节正在写作中，无法润色",
		LangEN: "Chapter is being written; cannot polish",
	},
	"chapter_num_required": {
		LangZH: "请指定章节编号",
		LangEN: "Chapter number is required",
	},
	"no_transitions_to_optimize": {
		LangZH: "没有可优化的章节（需要至少两个相邻的已确认章节）",
		LangEN: "No transitions to optimise (need at least two adjacent confirmed chapters)",
	},
	"missing_diagnosis_or_consistency": {
		LangZH: "缺少诊断或核查报告，请先运行全书诊断",
		LangEN: "Diagnosis or consistency report is missing; run book diagnosis first",
	},
	"no_roadmap_items": {
		LangZH: "没有可执行的优化工单",
		LangEN: "No roadmap items to execute",
	},
	"select_at_least_one_item": {
		LangZH: "请至少勾选一条待执行的工单",
		LangEN: "Select at least one pending roadmap item",
	},
	"clear_postprocess_failed": {
		LangZH: "清空失败: %s",
		LangEN: "Failed to clear: %s",
	},
	"chat_session_not_found": {
		LangZH: "会话不存在",
		LangEN: "Chat session not found",
	},
	"load_session_list_failed": {
		LangZH: "加载会话列表失败: %s",
		LangEN: "Failed to load chat sessions: %s",
	},
	"create_session_failed": {
		LangZH: "创建会话失败: %s",
		LangEN: "Failed to create chat session: %s",
	},
	"save_session_failed": {
		LangZH: "保存会话失败: %s",
		LangEN: "Failed to save chat session: %s",
	},
	"delete_session_failed": {
		LangZH: "删除会话失败: %s",
		LangEN: "Failed to delete chat session: %s",
	},
	"skill_not_found": {
		LangZH: "技能不存在",
		LangEN: "Skill not found",
	},
	"skill_install_failed":  {LangZH: "Skill 安装失败：%s", LangEN: "Failed to install skill: %s"},
	"skill_delete_failed":   {LangZH: "Skill 删除失败：%s", LangEN: "Failed to delete skill: %s"},
	"skill_cannot_enable":   {LangZH: "当前校验状态禁止启用 Skill：%s", LangEN: "Skill cannot be enabled in validation state: %s"},
	"skill_not_optimizable": {LangZH: "该 Skill 当前不可进行 AI 优化", LangEN: "This skill cannot currently be AI-optimized"},
	"invalid_request":       {LangZH: "无效请求：%s", LangEN: "Invalid request: %s"},
	"settings_ai_generate_moved": {
		LangZH: "此功能已移至 LLM 对话中，请通过聊天让 AI 帮你生成设定",
		LangEN: "This action has moved into the LLM chat; ask the assistant to generate settings for you",
	},
	"settings_polish_moved": {
		LangZH: "此功能已移至 LLM 对话中，请通过聊天让 AI 帮你润色",
		LangEN: "This action has moved into the LLM chat; ask the assistant to polish for you",
	},
	"writing_conflict_none": {
		LangZH: "当前没有待处理的写作冲突",
		LangEN: "No pending writing conflict to resolve",
	},
	"missing_action": {
		LangZH: "缺少 action 字段",
		LangEN: "action field is required",
	},
	"invalid_conflict_chapter_idx": {
		LangZH: "冲突章节索引无效",
		LangEN: "Invalid conflict chapter index",
	},
	"unsupported_action": {
		LangZH: "不支持的 action: %s",
		LangEN: "Unsupported action: %s",
	},
	"no_foreshadows_to_check": {
		LangZH: "当前没有伏笔，无需检查",
		LangEN: "No foreshadows to check",
	},
}

// systemPrompts maps a stable AI-system-prompt key to per-language text.
// These appear in api calls (CallAPI(ctx, cfg, systemPrompt, userPrompt)) and must
// be language-aware so an English project doesn't get a Chinese system role.
var systemPrompts = map[string]map[string]string{
	"outline_editor_json": {
		LangZH: "你是一位专业的小说策划编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字或markdown代码块标记。JSON 字符串中的双引号、反斜杠和换行必须正确转义。章节 title 字段只写章名，不含章号、「第 N 章」或「Chapter N」前缀，也不加包裹章名的引号。",
		LangEN: "You are a professional novel-planning editor. Output strict JSON exactly as requested — no extra prose, no markdown code fences. Correctly escape double quotes, backslashes, and newlines inside JSON strings. Chapter title fields must contain only the chapter name, without chapter numbers, a \"Chapter N\" or \"第 N 章\" prefix, or surrounding quotation marks.",
	},
	"outline_editor_locked_json": {
		LangZH: "你是一位小说策划编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字或markdown代码块标记。JSON 字符串中的双引号、反斜杠和换行必须正确转义。章节 title 字段只写章名，不含章号、「第 N 章」或「Chapter N」前缀，也不加包裹章名的引号。已锁定的章节内容不可修改。",
		LangEN: "You are a novel-planning editor. Output strict JSON exactly as requested — no extra prose, no markdown code fences. Correctly escape double quotes, backslashes, and newlines inside JSON strings. Chapter title fields must contain only the chapter name, without chapter numbers, a \"Chapter N\" or \"第 N 章\" prefix, or surrounding quotation marks. Locked chapters may not be modified.",
	},
	"outline_editor_brief_json": {
		LangZH: "你是一位严谨的小说策划编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字。JSON 字符串中的双引号、反斜杠和换行必须正确转义。章节 title 字段只写章名，不含章号、「第 N 章」或「Chapter N」前缀，也不加包裹章名的引号。",
		LangEN: "You are a strict novel-planning editor. Output strict JSON exactly as requested — no extra prose. Correctly escape double quotes, backslashes, and newlines inside JSON strings. Chapter title fields must contain only the chapter name, without chapter numbers, a \"Chapter N\" or \"第 N 章\" prefix, or surrounding quotation marks.",
	},
	"summary_analyst": {
		LangZH: "你是一位精准的小说叙事状态分析师。",
		LangEN: "You are a precise novel narrative-state analyst.",
	},
	"fact_checker_json": {
		LangZH: "你是一位严谨的小说事实核查员。请严格按照要求的JSON格式输出。",
		LangEN: "You are a strict novel fact-checker. Output strict JSON exactly as requested.",
	},
	"narrative_architect_json": {
		LangZH: "你是一位资深的小说叙事架构师。请严格按照要求的JSON格式输出，不要添加任何额外文字或markdown代码块标记。",
		LangEN: "You are a senior narrative architect. Output strict JSON exactly as requested — no extra prose, no markdown code fences.",
	},
	"foreshadow_tracker_json": {
		LangZH: "你是一位严谨的小说伏笔追踪员。请严格按照要求的JSON格式输出，不要添加任何额外文字或markdown代码块标记。",
		LangEN: "You are a strict novel foreshadow tracker. Output strict JSON exactly as requested — no extra prose, no markdown code fences.",
	},
	"foreshadow_outline_checker_json": {
		LangZH: "你是一位严谨的小说叙事一致性编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字。拿不准时视为无冲突。",
		LangEN: "You are a strict narrative-consistency editor. Output strict JSON exactly as requested — no extra prose. When unsure, treat as no conflict.",
	},
	"outline_character_checker_json": {
		LangZH: "你是一位严谨的小说设定编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字。拿不准时视为无未登记人物。",
		LangEN: "You are a strict story-settings editor. Output strict JSON exactly as requested — no extra prose. When unsure, treat as no unregistered characters.",
	},
	"outline_entity_suggestions_json": {
		LangZH: "你是一位谨慎的小说资料编辑。只依据提供的大纲原文提出角色、世界观、组织或关系建议；无证据时不猜测。严格输出 JSON，不要添加额外文字。",
		LangEN: "You are a careful story-reference editor. Suggest characters, worldview entries, organizations, or relationships only from the supplied outline text; do not guess without evidence. Output strict JSON with no extra text.",
	},
	"writing_conflict_analyst_json": {
		LangZH: "你是一位资深小说编辑，擅长诊断大纲、伏笔与前情之间的矛盾。请严格按照要求的JSON格式输出，不要添加任何额外文字。",
		LangEN: "You are a senior novel editor who diagnoses contradictions among outlines, foreshadows, and prior story. Output strict JSON exactly as requested — no extra prose.",
	},
	"consistency_reviewer_json": {
		LangZH: "你是一位专业的小说一致性审查编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字或markdown代码块标记。",
		LangEN: "You are a professional novel-consistency reviewer. Output strict JSON exactly as requested — no extra prose, no markdown code fences.",
	},
	"content_analyst_json": {
		LangZH: "你是一位专业的小说分析编辑。请严格按照要求的JSON格式输出，不要添加任何额外文字或markdown代码块标记。",
		LangEN: "You are a professional novel-analysis editor. Output strict JSON exactly as requested — no extra prose, no markdown code fences.",
	},
	"transition_editor": {
		LangZH: "你是一位资深小说编辑，擅长打磨章节之间的衔接。请严格按要求输出。",
		LangEN: "You are a senior novel editor specialising in chapter-to-chapter transitions. Follow the output instructions strictly.",
	},
	"polish_editor": {
		LangZH: "你是一位专业的中文小说润色编辑。请严格按照规则修改文本，输出修改后的完整章节正文。不要添加章节标题、章节号、「本章完」等任何解释、标记或元信息。",
		LangEN: "You are a professional novel-polish editor. Apply the rules strictly and output the full revised chapter prose. No chapter titles, numbers, meta lines like \"End of chapter\", explanations, or markers.",
	},
	"book_diagnosis": {
		LangZH: "你是一位资深网文总编辑，擅长长篇完稿后的通读审阅。请严格按要求输出诊断报告，不要改写正文。",
		LangEN: "You are a senior editor-in-chief specialising in full-novel post-completion review. Output the diagnostic report strictly per the requested format — do not rewrite the prose.",
	},
	"book_consistency_check": {
		LangZH: "你是一位严谨的小说事实核查员。请输出结构化核查报告，不要改写正文。",
		LangEN: "You are a strict novel fact-checker. Output a structured consistency report — do not rewrite the prose.",
	},
	"book_roadmap": {
		LangZH: "你是一位资深小说编辑。请根据报告生成可执行的修改工单 JSON，不要输出正文改写。",
		LangEN: "You are a senior novel editor. Produce an executable revision-roadmap JSON from the reports — do not output rewritten prose.",
	},
	"author_default": {
		LangZH: "你是一位小说作者。只输出小说正文，不要输出章节标题、章节号、作者说明或「本章完」等元信息。严格保持用户指定的叙述视角统一。",
		LangEN: "You are a novelist. Output story prose only — no chapter titles, numbers, author notes, or meta lines like \"End of chapter\". Keep the specified narrative POV consistent throughout.",
	},
	"chapter_revision_suffix": {
		LangZH: "\n你正在执行章节修订任务：只做修改意见要求的改动，其余原文保持不变，输出修改后的完整正文；不要添加任何元信息或说明性文字。",
		LangEN: "\nYou are performing a chapter revision: make only the changes the feedback requires; leave everything else identical; output the full revised prose with no meta or explanatory text.",
	},
	"segment_revision_default_feedback": {
		LangZH: "用户引用了这段原文但未说明具体修改意见，请对该段做最小化润色（精简措辞、强化感官细节），保留全部情节进展。",
		LangEN: "The user quoted this passage but gave no specific instruction. Apply minimal polish to the passage (tighten wording, sharpen sensory detail) and keep all plot beats intact.",
	},
	"memory_manager": {
		LangZH: "你是一位精准的小说叙事记忆管理员。请严格按照要求的JSON格式输出，不要添加任何额外文字。",
		LangEN: "You are a precise narrative memory manager. Output strict JSON exactly as requested — no extra prose.",
	},
}

// SystemPromptFor returns the AI system-prompt for the given key & language; falls back to zh.
func SystemPromptFor(lang, key string) string {
	lang = NormalizeLanguage(lang)
	entry, ok := systemPrompts[key]
	if !ok {
		return ""
	}
	if v := entry[lang]; v != "" {
		return v
	}
	return entry[LangZH]
}

func lookupCatalog(lang, key string) (string, bool) {
	lang = NormalizeLanguage(lang)
	for _, catalog := range []map[string]map[string]string{messageCatalog, errorCatalog} {
		entry, ok := catalog[key]
		if !ok {
			continue
		}
		tpl := entry[lang]
		if tpl == "" {
			tpl = entry[LangZH]
		}
		if tpl != "" {
			return tpl, true
		}
	}
	return "", false
}

// T returns a localized message for the given key and args; falls back to zh, then key.
func T(lang, key string, args ...any) string {
	tpl, ok := lookupCatalog(lang, key)
	if !ok {
		return key
	}
	if len(args) == 0 {
		return tpl
	}
	return fmt.Sprintf(tpl, args...)
}

func MsgArgs(args ...any) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = fmt.Sprint(a)
	}
	return out
}

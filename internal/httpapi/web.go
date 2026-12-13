package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"showmethestory/internal/config"
	"showmethestory/internal/devlog"
	"showmethestory/internal/i18n"
	"showmethestory/internal/sse"
	"showmethestory/internal/story"
	"sort"
	"strings"
	"time"
)

// StartWebServer wires all routes and blocks serving HTTP. staticFiles must
// be rooted at the built frontend (index.html at its top level).
func StartWebServer(apiCfg *config.APIConfig, apiCfgPath string, logger *sse.LogBroadcaster, addr, progDir, version string, staticFiles fs.FS) {
	h := NewHandlers(apiCfg, apiCfgPath, logger, progDir, version)
	token := authToken()
	requireBootstrap := !isLoopbackAddr(addr)

	mux := http.NewServeMux()

	// Project management endpoints
	mux.HandleFunc("GET /api/projects", h.GetProjects)
	mux.HandleFunc("GET /api/projects/{name}/backup", h.GetProjectBackup)
	mux.HandleFunc("POST /api/projects/restore", h.PostProjectRestore)
	mux.HandleFunc("POST /api/projects", h.PostProject)
	mux.HandleFunc("POST /api/projects/continue", h.PostContinuationProject)
	mux.HandleFunc("GET /api/projects/current", h.GetProjectCurrent)
	mux.HandleFunc("POST /api/projects/select", h.PostProjectSelect)
	mux.HandleFunc("DELETE /api/projects/{name}", h.DeleteProject)

	// Version endpoint (global, always available)
	mux.HandleFunc("GET /api/version", h.GetVersion)

	// API config (global, always available)
	mux.HandleFunc("GET /api/config/api", h.GetAPIConfig)
	mux.HandleFunc("PUT /api/config/api", h.PutAPIConfig)
	mux.HandleFunc("POST /api/config/api/test", h.PostAPITest)
	mux.HandleFunc("POST /api/config/api/models", h.PostAPIModels)

	// Project-scoped endpoints (require project selection)
	mux.HandleFunc("GET /api/config", h.GetConfig)
	mux.HandleFunc("PUT /api/config", h.PutConfig)
	mux.HandleFunc("GET /api/config/pending-changes", h.GetPendingConfigChanges)
	mux.HandleFunc("POST /api/config/apply-changes", h.PostApplyConfigChanges)
	mux.HandleFunc("DELETE /api/config/pending-changes", h.DeletePendingConfigChanges)
	mux.HandleFunc("GET /api/progress", h.GetProgress)
	mux.HandleFunc("GET /api/knowledge", h.GetKnowledge)
	mux.HandleFunc("POST /api/knowledge/sync", h.PostKnowledgeSync)
	mux.HandleFunc("POST /api/settings/story-changes", h.PostSettingChange)
	mux.HandleFunc("GET /api/settings/story-history", h.GetStoryHistory)
	mux.HandleFunc("DELETE /api/progress", h.DeleteProgress)
	mux.HandleFunc("GET /api/status", h.GetStatus)

	mux.HandleFunc("POST /api/outline/revise", h.PostOutlineRevise)
	mux.HandleFunc("POST /api/outline/generate-continuation", h.PostOutlineGenerateContinuation)
	mux.HandleFunc("POST /api/story/complete", h.PostStoryComplete)
	mux.HandleFunc("POST /api/story/review", h.PostPlanningReview)
	mux.HandleFunc("POST /api/story/resume", h.PostStoryResume)
	mux.HandleFunc("POST /api/outline/characters/confirm", h.PostOutlineCharactersConfirm)
	mux.HandleFunc("POST /api/outline/entities/confirm", h.PostOutlineEntitiesConfirm)
	mux.HandleFunc("POST /api/outline/entities/retry", h.PostOutlineEntitiesRetry)
	mux.HandleFunc("PUT /api/outline/{num}", h.PutChapterOutline)

	mux.HandleFunc("GET /api/chapters/{num}", h.GetChapterContent)
	mux.HandleFunc("PUT /api/chapters/{num}/blocks/{id}", h.PutChapterBlock)
	mux.HandleFunc("DELETE /api/chapters/{num}/blocks/{id}", h.DeleteChapterBlock)
	mux.HandleFunc("POST /api/chapters/{num}/blocks", h.PostChapterBlockInsert)
	mux.HandleFunc("POST /api/chapters/{num}/blocks/{id}/revise", h.PostChapterBlockRevise)
	mux.HandleFunc("GET /api/export/txt", h.GetBookExport)
	mux.HandleFunc("GET /api/export/outline", h.GetOutlineExport)
	mux.HandleFunc("POST /api/chapter/generate", h.PostChapterGenerate)
	mux.HandleFunc("GET /api/chapter/conflict", h.GetChapterConflict)
	mux.HandleFunc("POST /api/chapter/conflict-resolve", h.PostChapterConflictResolve)
	mux.HandleFunc("POST /api/foreshadows/outline-check", h.PostForeshadowOutlineCheck)
	mux.HandleFunc("POST /api/chapter/confirm", h.PostChapterConfirm)
	mux.HandleFunc("POST /api/chapter/edit", h.PostChapterEdit)
	mux.HandleFunc("POST /api/chapter/revise", h.PostChapterRevise)
	mux.HandleFunc("POST /api/chapter/revise/{num}", h.PostChapterReviseSpecific)
	mux.HandleFunc("POST /api/chapter/polish", h.PostChapterPolish)
	mux.HandleFunc("POST /api/chapters/smooth-transitions", h.PostChaptersSmoothTransitions)

	mux.HandleFunc("GET /api/proofread", h.GetProofread)
	mux.HandleFunc("DELETE /api/proofread", h.DeleteProofread)
	mux.HandleFunc("POST /api/proofread/backup", h.PostProofreadBackup)
	mux.HandleFunc("POST /api/proofread/analyze", h.PostProofreadAnalyze)
	mux.HandleFunc("POST /api/proofread/apply", h.PostProofreadApply)
	mux.HandleFunc("PUT /api/proofread/issues/{id}", h.PutProofreadIssue)
	mux.HandleFunc("POST /api/proofread/undo/{num}", h.PostProofreadUndo)
	mux.HandleFunc("PUT /api/proofread/chapters/{num}/blocks/{id}", h.PutProofreadBlock)
	mux.HandleFunc("DELETE /api/proofread/chapters/{num}/blocks/{id}", h.DeleteProofreadBlock)
	mux.HandleFunc("POST /api/proofread/chapters/{num}/blocks", h.PostProofreadBlock)
	mux.HandleFunc("GET /api/proofread/export", h.GetProofreadExport)
	mux.HandleFunc("DELETE /api/chapter", h.DeleteChapter)
	mux.HandleFunc("DELETE /api/chapters/from/{num}", h.DeleteChaptersFrom)
	mux.HandleFunc("DELETE /api/outline", h.DeleteOutline)

	mux.HandleFunc("POST /api/task/stop", h.PostTaskStop)

	mux.HandleFunc("GET /api/autoconfirm", h.GetAutoConfirm)
	mux.HandleFunc("PUT /api/autoconfirm", h.PutAutoConfirm)

	mux.HandleFunc("POST /api/settings/reconcile", h.PostSettingsReconcile)
	mux.HandleFunc("GET /api/settings", h.GetSettings)
	mux.HandleFunc("POST /api/settings/ai-generate", h.PostSettingsAIGenerate)
	mux.HandleFunc("POST /api/settings/polish", h.PostSettingsPolish)

	mux.HandleFunc("POST /api/characters", h.PostCharacter)
	mux.HandleFunc("PUT /api/characters/{id}", h.PutCharacter)
	mux.HandleFunc("DELETE /api/characters/{id}", h.DeleteCharacter)

	mux.HandleFunc("POST /api/worldview", h.PostWorldview)
	mux.HandleFunc("PUT /api/worldview/{id}", h.PutWorldview)
	mux.HandleFunc("DELETE /api/worldview/{id}", h.DeleteWorldview)

	mux.HandleFunc("POST /api/organizations", h.PostOrganization)
	mux.HandleFunc("PUT /api/organizations/{id}", h.PutOrganization)
	mux.HandleFunc("DELETE /api/organizations/{id}", h.DeleteOrganization)

	mux.HandleFunc("POST /api/relations", h.PostRelation)
	mux.HandleFunc("PUT /api/relations/{id}", h.PutRelation)
	mux.HandleFunc("DELETE /api/relations/{id}", h.DeleteRelation)

	mux.HandleFunc("GET /api/foreshadows", h.GetForeshadows)
	mux.HandleFunc("GET /api/foreshadows/roadmap", h.GetForeshadowsRoadmap)
	mux.HandleFunc("POST /api/foreshadows/suggest", h.PostForeshadowsSuggest)
	mux.HandleFunc("POST /api/foreshadows/confirm", h.PostForeshadowsConfirm)
	mux.HandleFunc("POST /api/foreshadows", h.PostForeshadow)
	mux.HandleFunc("PUT /api/foreshadows/{id}", h.PutForeshadow)
	mux.HandleFunc("DELETE /api/foreshadows/{id}", h.DeleteForeshadow)

	mux.HandleFunc("POST /api/import/split", h.PostImportSplit)
	mux.HandleFunc("POST /api/import/start", h.PostImportStart)
	mux.HandleFunc("POST /api/import/resume", h.PostImportResume)
	mux.HandleFunc("GET /api/import/status", h.GetImportStatus)

	mux.HandleFunc("GET /api/skills", h.GetSkills)
	mux.HandleFunc("PUT /api/skills/{id}/toggle", h.PutSkillToggle)
	mux.HandleFunc("GET /api/skill-library", h.GetSkillLibrary)
	mux.HandleFunc("POST /api/skill-library/install", h.PostSkillInstall)
	mux.HandleFunc("GET /api/skill-library/{id}", h.GetSkillLibraryItem)
	mux.HandleFunc("DELETE /api/skill-library/{id}", h.DeleteSkillLibraryItem)
	mux.HandleFunc("POST /api/skill-library/{id}/validate", h.PostSkillValidate)
	mux.HandleFunc("POST /api/skill-library/{id}/optimize", h.PostSkillOptimize)

	mux.HandleFunc("GET /api/chat/sessions", h.GetChatSessions)
	mux.HandleFunc("POST /api/chat/sessions", h.PostChatSession)
	mux.HandleFunc("GET /api/chat/sessions/{id}", h.GetChatSession)
	mux.HandleFunc("DELETE /api/chat/sessions/{id}", h.DeleteChatSession)
	mux.HandleFunc("POST /api/chat/sessions/{id}/messages", h.PostChatMessage)

	mux.HandleFunc("GET /api/events", h.SSEHandler)

	fileServer := http.FileServer(http.FS(staticFiles))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)

		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			if q := r.URL.Query().Get("token"); q != "" {
				if subtle.ConstantTimeCompare([]byte(q), []byte(token)) != 1 {
					http.Error(w, "invalid token", http.StatusUnauthorized)
					return
				}
				http.SetCookie(w, sessionCookie(token))
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
			if requireBootstrap && !validToken(r, token) {
				http.Error(w, "open this page with ?token=<STORY_TOKEN>", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, sessionCookie(token))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			data, err := fs.ReadFile(staticFiles, "index.html")
			if err != nil {
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			w.Write(data)
			return
		}
		fileServer.ServeHTTP(w, r)
	})

	handler := recoveryMiddleware(securityHeaders(authMiddleware(token, loggingMiddleware(projectWriteMiddleware(mux)))))

	srv := &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	visitAddr := displayAddr(addr)
	fmt.Printf(" [系统] AI 小说写手 Web UI 启动中...\n")
	fmt.Printf(" [系统] 访问地址: http://%s\n", visitAddr)
	if requireBootstrap {
		fmt.Printf(" [系统] 首次访问: http://%s/?token=%s\n", visitAddr, url.QueryEscape(token))
	}
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "127.0.0.1" && host != "::1" && host != "localhost" {
		fmt.Printf(" [警告] 当前监听 %s（非回环），请仅在可信网络使用\n", addr)
	}
	fmt.Printf(" [系统] 程序目录: %s\n", progDir)
	fmt.Printf(" [系统] 项目目录: %s\n", filepath.Join(progDir, "storys"))

	browseURL := "http://" + visitAddr
	if requireBootstrap {
		browseURL += "/?token=" + url.QueryEscape(token)
	}
	go openBrowser(browseURL)

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, " [错误] 服务器启动失败: %v\n", err)
		os.Exit(1)
	}
}

// Project management handlers

func (h *Handlers) GetProjects(w http.ResponseWriter, r *http.Request) {
	storysDir := h.storysDir()
	entries, err := os.ReadDir(storysDir)
	if err != nil {
		h.writeJSON(w, http.StatusOK, []map[string]string{})
		return
	}

	projects := make([]map[string]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".restore-") {
			continue
		}
		name := entry.Name()
		projectDir := filepath.Join(storysDir, name)
		compatibility, err := detectProjectCompatibility(projectDir)
		if err != nil {
			compatibility = projectCompatibilityUnknown
		}

		// Get progress info if available
		phase := ""
		title := ""
		bookStatus := ""
		progressPath := filepath.Join(projectDir, "progress.json")
		if data, err := os.ReadFile(progressPath); err == nil {
			var p story.Progress
			if json.Unmarshal(data, &p) == nil {
				phase = p.Phase
				title = p.Title
				bookStatus = p.BookStatus
			}
		}

		// Project language comes from config.json; old projects default to zh.
		lang := i18n.LangZH
		if data, err := os.ReadFile(filepath.Join(projectDir, "config.json")); err == nil {
			var probe struct {
				Language string `json:"language"`
				Story    struct {
					Title string `json:"title"`
				} `json:"story"`
			}
			if json.Unmarshal(data, &probe) == nil {
				if probe.Language != "" {
					lang = i18n.NormalizeLanguage(probe.Language)
				}
				if probe.Story.Title != "" {
					title = probe.Story.Title
				}
			}
		}

		formatVersion, appLine, recommended := compatibilityVersions(compatibility)
		info := map[string]string{
			"name":                    name,
			"phase":                   phase,
			"book_status":             bookStatus,
			"title":                   title,
			"language":                lang,
			"compatibility":           compatibility,
			"project_format":          formatVersion,
			"compatible_app_line":     appLine,
			"recommended_app_version": recommended,
		}

		// Get mod time for sorting
		if stat, err := os.Stat(projectDir); err == nil {
			info["updated_at"] = stat.ModTime().Format(time.RFC3339)
		}

		projects = append(projects, info)
	}

	// Sort by updated_at descending
	sort.Slice(projects, func(i, j int) bool {
		return projects[i]["updated_at"] > projects[j]["updated_at"]
	})

	h.writeJSON(w, http.StatusOK, projects)
}

func (h *Handlers) PostProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Language string `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		h.writeErrorReq(w, r, http.StatusBadRequest, "missing_project_name")
		return
	}

	name := strings.TrimSpace(req.Name)
	lang := i18n.NormalizeLanguage(req.Language)

	if !validProjectName(name) {
		h.writeErrorReq(w, r, http.StatusBadRequest, "project_name_invalid_chars")
		return
	}

	projectDir := filepath.Join(h.storysDir(), name)
	if _, err := os.Stat(projectDir); err == nil {
		h.writeErrorReq(w, r, http.StatusConflict, "project_exists")
		return
	}

	if err := os.MkdirAll(projectDir, 0755); err != nil {
		h.writeErrorReq(w, r, http.StatusInternalServerError, "create_project_dir_failed", err.Error())
		return
	}

	sessionsDir := filepath.Join(projectDir, "sessions")
	os.MkdirAll(sessionsDir, 0755)

	cfg := config.DefaultConfigForLang(lang)
	cfg.CreatedWithVersion = h.version
	if err := config.SaveConfig(filepath.Join(projectDir, "config.json"), cfg); err != nil {
		h.writeErrorReq(w, r, http.StatusInternalServerError, "init_project_config_failed", err)
		return
	}

	h.logger.InfoKey("log.project_created", name)
	h.writeJSON(w, http.StatusOK, map[string]string{"name": name, "language": lang})
}

func (h *Handlers) GetProjectCurrent(w http.ResponseWriter, r *http.Request) {
	h.projectMu.RLock()
	defer h.projectMu.RUnlock()
	resp := map[string]string{"name": h.projectName}
	if h.projectName != "" && h.cfg != nil {
		resp["language"] = i18n.NormalizeLanguage(h.cfg.Language)
	}
	h.writeJSON(w, http.StatusOK, resp)
}

func (h *Handlers) PostProjectSelect(w http.ResponseWriter, r *http.Request) {
	if h.isTaskRunning() {
		h.writeErrorReq(w, r, http.StatusConflict, "task_running_wait")
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		h.writeErrorReq(w, r, http.StatusBadRequest, "missing_project_name")
		return
	}

	if err := h.switchProject(req.Name); err != nil {
		if isProjectCompatibilityError(err) {
			h.writeErrorReq(w, r, http.StatusConflict, "project_incompatible")
			return
		}
		var chapterErr *story.ChapterLoadError
		if errors.As(err, &chapterErr) {
			h.writeErrorReq(w, r, http.StatusBadRequest, "chapter_load_failed", chapterErr.Num, chapterErr.Path, chapterErr.Err)
			return
		}
		h.writeErrorReq(w, r, http.StatusBadRequest, "project_load_failed", err)
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]string{"name": h.projectName})
}

func (h *Handlers) DeleteProject(w http.ResponseWriter, r *http.Request) {
	if h.isTaskRunning() {
		h.writeErrorReq(w, r, http.StatusConflict, "delete_project_locked")
		return
	}

	name := r.PathValue("name")
	if !validProjectName(name) {
		h.writeErrorReq(w, r, http.StatusBadRequest, "project_name_invalid_chars")
		return
	}

	h.projectMu.RLock()
	currentProject := h.projectName
	h.projectMu.RUnlock()

	if name == currentProject {
		h.writeErrorReq(w, r, http.StatusConflict, "cannot_delete_current_project")
		return
	}

	projectDir := filepath.Join(h.storysDir(), name)
	if _, err := os.Stat(projectDir); os.IsNotExist(err) {
		h.writeErrorReq(w, r, http.StatusNotFound, "project_not_found")
		return
	}

	if err := os.RemoveAll(projectDir); err != nil {
		h.writeErrorReq(w, r, http.StatusInternalServerError, "delete_project_failed", err.Error())
		return
	}

	h.logger.InfoKey("log.project_deleted", name)
	h.writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func displayAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "0.0.0.0" || host == "::" || host == "127.0.0.1" {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

const authCookieName = "story_token"

func authToken() string {
	if token := strings.TrimSpace(os.Getenv("STORY_TOKEN")); token != "" {
		if len(token) < 16 {
			log.Fatal("STORY_TOKEN must be at least 16 characters")
		}
		return token
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		log.Fatalf("generate session token: %v", err)
	}
	return hex.EncodeToString(buf)
}

func sessionCookie(token string) *http.Cookie {
	return &http.Cookie{
		Name:     authCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
}

// authMiddleware keeps /api available to the local UI. The UI receives the
// per-process token as an HttpOnly cookie from index.html; scripted clients can
// pin STORY_TOKEN and send "Authorization: Bearer <token>".
func authMiddleware(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api") {
			next.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if !allowedOrigin(origin, r.Host) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		// Vite's dev server proxies /api from loopback without the Go index
		// cookie; trust that origin only for local requests.
		if isLoopback(r.RemoteAddr) && isDevOrigin(origin) {
			next.ServeHTTP(w, r)
			return
		}
		if !validToken(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allowedHost blocks DNS-rebinding origins (arbitrary domain names) while
// keeping localhost, IP-literal LAN access, and explicitly configured names.
func allowedHost(host string) bool {
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}
	name = strings.Trim(name, "[]")
	if name == "" {
		return false
	}
	if name == "localhost" || name == "127.0.0.1" || name == "::1" || net.ParseIP(name) != nil {
		return true
	}
	if configured := strings.Trim(strings.TrimSpace(os.Getenv("STORY_HOST")), "[]"); configured != "" && strings.EqualFold(name, configured) {
		return true
	}
	for _, allowed := range strings.Split(os.Getenv("STORY_ALLOWED_HOSTS"), ",") {
		if strings.EqualFold(name, strings.TrimSpace(allowed)) {
			return true
		}
	}
	return false
}

func validToken(r *http.Request, token string) bool {
	if c, err := r.Cookie(authCookieName); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(token)) == 1 {
		return true
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	return strings.HasPrefix(auth, prefix) && subtle.ConstantTimeCompare([]byte(auth[len(prefix):]), []byte(token)) == 1
}

func allowedOrigin(origin, host string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, host) {
		return true
	}
	name := u.Hostname()
	if name == "localhost" || name == "127.0.0.1" || name == "::1" || net.ParseIP(name) != nil {
		return true
	}
	for _, allowed := range strings.Split(os.Getenv("STORY_ALLOWED_HOSTS"), ",") {
		if strings.EqualFold(name, strings.TrimSpace(allowed)) {
			return true
		}
	}
	return false
}

func isDevOrigin(origin string) bool {
	if dev := strings.TrimSpace(os.Getenv("STORY_DEV_ORIGIN")); dev != "" {
		return origin == dev
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return (host == "localhost" || host == "127.0.0.1" || host == "::1") && u.Port() == "5173"
}

func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/events" {
			start := time.Now()
			next.ServeHTTP(w, r)
			log.Printf(" %s %s (%v)", r.Method, r.URL.Path, time.Since(start))
		} else {
			next.ServeHTTP(w, r)
		}
	})
}

func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				devlog.Event("error", "http_panic", "method", r.Method, "route", r.Pattern,
					"panic_type", fmt.Sprintf("%T", err), "stack", string(debug.Stack()))
				log.Printf("[PANIC] %s %s: %v\n%s", r.Method, r.URL.Path, err, debug.Stack())
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func openBrowser(url string) {
	time.Sleep(500 * time.Millisecond)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}

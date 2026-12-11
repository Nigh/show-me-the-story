package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"showmethestory/internal/config"
	"showmethestory/internal/devlog"
	"showmethestory/internal/httpapi"
	"showmethestory/internal/llm"
	"showmethestory/internal/sse"
)

//go:embed frontend/dist
var staticFiles embed.FS

// version is injected by CI via -ldflags "-X main.version=...".
var version = "dev"

const defaultPort = ":48090"

func main() {
	// Determine program directory (progDir)
	// Priority: os.Args[1] if it's a valid existing directory, otherwise use cwd
	progDir := ""

	if len(os.Args) > 1 {
		absDir, err := filepath.Abs(os.Args[1])
		if err == nil {
			if info, err := os.Stat(absDir); err == nil && info.IsDir() {
				progDir = absDir
			}
		}
	}

	if progDir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Printf(" [错误] 无法获取当前目录: %v\n", err)
			os.Exit(1)
		}
		progDir = cwd
	}

	devlog.Init(progDir, version)
	defer devlog.Close()
	if devlog.Enabled() {
		fmt.Printf(" [系统] 本地诊断日志: %s（最多3份，每份5 MiB）\n", devlog.Path())
	} else {
		fmt.Fprintf(os.Stderr, " [警告] 无法写入本地诊断日志 %s，请检查 stderr 中的日志错误\n", devlog.Path())
	}
	if devlog.DiagnosticsEnabled() {
		fmt.Printf(" [警告] 敏感诊断日志: %s；可能包含正文、提示词与聊天，分享前必须检查\n", devlog.DiagnosticsPath())
	}

	// Create storys directory
	storysDir := config.DataPath(progDir, "STORY_PROJECT_DIR", "storys")
	if err := os.MkdirAll(storysDir, 0755); err != nil {
		devlog.Event("warn", "startup_directory_failed", append(devlog.ErrorAttrs(err), "stage", "storys_directory")...)
	}

	apiEditable, err := config.APIConfigEditable()
	if err != nil {
		log.Fatal(err)
	}

	// Load API config (global, shared across projects; always in progDir)
	apiCfgPath := filepath.Join(progDir, "api.json")
	apiCfg, err := config.LoadAPIConfig(apiCfgPath)
	if err != nil {
		devlog.Event("error", "startup_failed", append(devlog.ErrorAttrs(err), "stage", "api_config")...)
		fmt.Printf(" [错误] 加载API配置失败: %v\n", err)
		devlog.Close()
		os.Exit(1)
	}
	_ = llm.ResolveModelBudget(context.Background(), apiCfg)

	if apiCfg.BaseURL == "" || apiCfg.Model == "" {
		fmt.Println(" [系统] 检测到空白API配置，已自动生成 api.json")
		fmt.Println(" [系统] 请通过 Web UI 配置 API 地址和模型后再使用")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	} else {
		port = ":" + port
	}

	logger := sse.NewLogBroadcaster()
	defer logger.Close()

	fmt.Printf(" [系统] 版本: %s\n", version)
	fmt.Printf(" [系统] 程序目录: %s\n", progDir)
	fmt.Printf(" [系统] 项目目录: %s\n", storysDir)

	staticFS, err := fs.Sub(staticFiles, "frontend/dist")
	if err != nil {
		devlog.Event("error", "startup_failed", append(devlog.ErrorAttrs(err), "stage", "static_files")...)
		log.Printf("嵌入静态文件失败: %v", err)
		devlog.Close()
		os.Exit(1)
	}

	httpapi.StartWebServer(apiCfg, apiCfgPath, logger, port, progDir, version, staticFS, apiEditable)
}

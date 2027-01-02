package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type BridgeFileConfig struct {
	Listen        string       `json:"listen"`
	Token         string       `json:"token"`
	Repos         []string     `json:"repos"`
	WorktreeRoot  string       `json:"worktreeRoot"`
	DefaultRunner string       `json:"defaultRunner"`
	CallbackURL   string       `json:"callbackUrl"`
	CallbackToken string       `json:"callbackToken"`
	IDECmd        string       `json:"ideCmd"`
	Runners       RunnerConfig `json:"runners"`
}

func main() {
	var (
		configPath    = flag.String("config", envOrDefault("BRIDGE_CONFIG", ""), "JSON 配置文件路径")
		listenAddr    = flag.String("listen", envOrDefault("BRIDGE_LISTEN", "127.0.0.1:6390"), "HTTP 监听地址")
		authToken     = flag.String("token", os.Getenv("BRIDGE_AUTH_TOKEN"), "Bearer 鉴权密钥")
		reposCSV      = flag.String("repos", os.Getenv("BRIDGE_REPOS"), "允许访问的仓库根目录列表（逗号分隔）")
		worktreeRoot  = flag.String("worktree-root", envOrDefault("BRIDGE_WORKTREE_ROOT", ""), "隔离 git worktree 存放目录")
		defaultRunner = flag.String("default-runner", os.Getenv("BRIDGE_DEFAULT_RUNNER"), "可选默认引擎（留空则强制每次显式点名，绝不自动切换）")
		callbackURL   = flag.String("callback-url", envOrDefault("NISOO_CALLBACK_URL", os.Getenv("ERDAI_CALLBACK_URL")), "Nisoo 事件回调 URL（如 http://127.0.0.1:6282/api/v1/companion/events/publish）")
		callbackToken = flag.String("callback-token", envOrDefault("NISOO_CALLBACK_TOKEN", os.Getenv("ERDAI_CALLBACK_TOKEN")), "Nisoo 事件回调 Token")
		ideCmd        = flag.String("ide-cmd", os.Getenv("BRIDGE_IDE_CMD"), "可选本地 IDE 打开命令（如 code / antigravity）")
		agyBin        = flag.String("agy-bin", os.Getenv("AGY_BIN"), "agy 二进制路径")
		codexBin      = flag.String("codex-bin", os.Getenv("CODEX_BIN"), "codex 二进制路径")
		claudeBin     = flag.String("claude-bin", os.Getenv("CLAUDE_BIN"), "claude 二进制路径")
		opencodeBin   = flag.String("opencode-bin", os.Getenv("OPENCODE_BIN"), "opencode 二进制路径")
		geminiBin     = flag.String("gemini-bin", os.Getenv("GEMINI_BIN"), "gemini 二进制路径")
		enableMock    = flag.Bool("enable-mock", os.Getenv("BRIDGE_ENABLE_MOCK") == "1", "启用离线测试 mock 引擎")
		doctor        = flag.Bool("doctor", false, "输出本机各引擎与仓库白名单自检状态后退出")
	)
	flag.Parse()

	explicitFlags := map[string]bool{}
	flag.Visit(func(f *flag.Flag) {
		explicitFlags[f.Name] = true
	})

	cfg := BridgeFileConfig{
		Listen:        *listenAddr,
		Token:         *authToken,
		WorktreeRoot:  *worktreeRoot,
		DefaultRunner: *defaultRunner,
		CallbackURL:   *callbackURL,
		CallbackToken: *callbackToken,
		IDECmd:        *ideCmd,
		Runners: RunnerConfig{
			AgyBin:      *agyBin,
			CodexBin:    *codexBin,
			ClaudeBin:   *claudeBin,
			OpenCodeBin: *opencodeBin,
			GeminiBin:   *geminiBin,
			EnableMock:  *enableMock,
		},
	}
	if strings.TrimSpace(*reposCSV) != "" {
		cfg.Repos = strings.Split(*reposCSV, ",")
	}

	if strings.TrimSpace(*configPath) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(*configPath))
		if err != nil {
			log.Fatalf("读取配置文件失败: %v", err)
		}
		var fileCfg BridgeFileConfig
		if err := json.Unmarshal(raw, &fileCfg); err != nil {
			log.Fatalf("解析配置文件失败: %v", err)
		}
		listenExplicit := explicitFlags["listen"] || strings.TrimSpace(os.Getenv("BRIDGE_LISTEN")) != ""
		cfg = mergeBridgeFileConfig(cfg, fileCfg, listenExplicit)
	}

	whitelist, err := NewRepoWhitelist(cfg.Repos)
	if err != nil {
		log.Fatalf("初始化仓库白名单失败: %v", err)
	}

	if *doctor {
		out := map[string]any{
			"service":       "erdai-dev-bridge",
			"listen":        cfg.Listen,
			"defaultRunner": cfg.DefaultRunner,
			"repos":         whitelist.Roots(),
			"runners":       DetectRunners(cfg.Runners),
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return
	}

	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.Token == "" {
		log.Fatal("必须配置非空 BRIDGE_AUTH_TOKEN 或配置文件 token，服务未启动")
	}
	if len(whitelist.Roots()) == 0 {
		log.Fatal("必须通过 --repos 或 BRIDGE_REPOS 指定至少一个白名单仓库目录")
	}

	manager := NewBridgeManager(
		whitelist,
		cfg.WorktreeRoot,
		cfg.DefaultRunner,
		cfg.Runners,
		NewEventCallback(cfg.CallbackURL, cfg.CallbackToken),
		cfg.IDECmd,
	)
	srv := &MCPHTTPServer{
		Manager:   manager,
		AuthToken: cfg.Token,
	}
	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("erdai-dev-bridge listening on http://%s/mcp (repos=%v, defaultRunner=%q)", cfg.Listen, whitelist.Roots(), cfg.DefaultRunner)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	manager.Shutdown()
}

func mergeBridgeFileConfig(cfg BridgeFileConfig, fileCfg BridgeFileConfig, listenExplicit bool) BridgeFileConfig {
	if !listenExplicit && strings.TrimSpace(fileCfg.Listen) != "" {
		cfg.Listen = strings.TrimSpace(fileCfg.Listen)
	}
	if len(cfg.Repos) == 0 {
		cfg.Repos = fileCfg.Repos
	}
	if cfg.Token == "" {
		cfg.Token = fileCfg.Token
	}
	if cfg.WorktreeRoot == "" {
		cfg.WorktreeRoot = fileCfg.WorktreeRoot
	}
	if cfg.DefaultRunner == "" {
		cfg.DefaultRunner = fileCfg.DefaultRunner
	}
	if cfg.CallbackURL == "" {
		cfg.CallbackURL = fileCfg.CallbackURL
	}
	if cfg.CallbackToken == "" {
		cfg.CallbackToken = fileCfg.CallbackToken
	}
	if cfg.IDECmd == "" {
		cfg.IDECmd = fileCfg.IDECmd
	}
	if cfg.Runners.AgyBin == "" {
		cfg.Runners.AgyBin = fileCfg.Runners.AgyBin
	}
	if cfg.Runners.CodexBin == "" {
		cfg.Runners.CodexBin = fileCfg.Runners.CodexBin
	}
	if cfg.Runners.ClaudeBin == "" {
		cfg.Runners.ClaudeBin = fileCfg.Runners.ClaudeBin
	}
	if cfg.Runners.OpenCodeBin == "" {
		cfg.Runners.OpenCodeBin = fileCfg.Runners.OpenCodeBin
	}
	if cfg.Runners.GeminiBin == "" {
		cfg.Runners.GeminiBin = fileCfg.Runners.GeminiBin
	}
	if !cfg.Runners.EnableMock {
		cfg.Runners.EnableMock = fileCfg.Runners.EnableMock
	}
	return cfg
}

func envOrDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

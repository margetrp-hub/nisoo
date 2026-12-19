package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	bootCrashSentinelFile = "boot-crash-sentinel.json"
	safeModeOverridesFile = "safe-mode-overrides.json"
)

type bootCrashSentinel struct {
	UnfinishedAttempts int    `json:"unfinishedAttempts"`
	LastBootAt         string `json:"lastBootAt"`
	LastReason         string `json:"lastReason,omitempty"`
}

type safeModeOverrides struct {
	ForceDefaultTheme    bool   `json:"forceDefaultTheme"`
	DisableCustomPacks   bool   `json:"disableCustomPacks"`
	DisableExternalTools bool   `json:"disableExternalTools"`
	DisableAutoDispatch  bool   `json:"disableAutoDispatch"`
	UpdatedAt            string `json:"updatedAt,omitempty"`
}

type safeModeStatus struct {
	SafeMode           bool              `json:"safeMode"`
	TriggerReason      string            `json:"triggerReason,omitempty"`
	UnfinishedAttempts int               `json:"unfinishedAttempts"`
	DBExists           bool              `json:"dbExists"`
	DBSizeBytes        int64             `json:"dbSizeBytes"`
	LastError          string            `json:"lastError,omitempty"`
	Overrides          safeModeOverrides `json:"overrides"`
}

type safeModeBackupResult struct {
	OK          bool   `json:"ok"`
	FileName    string `json:"fileName"`
	SizeBytes   int64  `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
	CreatedAt   string `json:"createdAt"`
	SecretNote  string `json:"secretNote"`
	Error       string `json:"error,omitempty"`
}

func detectSafeModeTrigger(args []string, dataDir string) (bool, string, int) {
	for _, a := range args {
		if strings.TrimSpace(a) == "--safe-mode" {
			return true, "cli_flag", 0
		}
	}
	for _, key := range []string{"NISOO_SAFE_MODE", "ERDAI_SAFE_MODE"} {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if v == "1" || v == "true" || v == "yes" {
			return true, "env_flag", 0
		}
	}
	if isShiftKeyPressedAtBoot() {
		return true, "shift_hotkey", 0
	}
	sentinel := loadBootCrashSentinel(dataDir)
	if sentinel.UnfinishedAttempts >= 2 {
		return true, "repeated_unclean_boot", sentinel.UnfinishedAttempts
	}
	return false, "", sentinel.UnfinishedAttempts
}

func loadBootCrashSentinel(dataDir string) bootCrashSentinel {
	var s bootCrashSentinel
	if strings.TrimSpace(dataDir) == "" {
		return s
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, bootCrashSentinelFile))
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

func recordBootAttempt(dataDir string) bootCrashSentinel {
	s := loadBootCrashSentinel(dataDir)
	s.UnfinishedAttempts++
	s.LastBootAt = time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(dataDir) != "" {
		_ = os.MkdirAll(dataDir, 0o700)
		if raw, err := json.MarshalIndent(s, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(dataDir, bootCrashSentinelFile), raw, 0o600)
		}
	}
	return s
}

func clearBootAttemptSentinel(dataDir string) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	_ = os.Remove(filepath.Join(dataDir, bootCrashSentinelFile))
}

func loadSafeModeOverrides(dataDir string) safeModeOverrides {
	var o safeModeOverrides
	if strings.TrimSpace(dataDir) == "" {
		return o
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, safeModeOverridesFile))
	if err != nil {
		return o
	}
	_ = json.Unmarshal(raw, &o)
	return o
}

func saveSafeModeOverrides(dataDir string, o safeModeOverrides) error {
	if strings.TrimSpace(dataDir) == "" {
		return fmt.Errorf("数据目录为空")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	o.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, safeModeOverridesFile), raw, 0o600)
}

type countingWriter struct {
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// exportSafeModeBackup creates a protected ZIP snapshot of the SQLite database
// (excluding plaintext .env secret files) directly from the desktop shell so
// users can rescue data even when the main React bundle fails to load.
func exportSafeModeBackup(dataDir string) (safeModeBackupResult, error) {
	if strings.TrimSpace(dataDir) == "" {
		return safeModeBackupResult{}, fmt.Errorf("数据目录不可用")
	}
	backupsDir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(backupsDir, 0o700); err != nil {
		return safeModeBackupResult{}, fmt.Errorf("创建备份目录失败: %w", err)
	}
	now := time.Now().UTC()
	fileName := fmt.Sprintf("nisoo-emergency-backup-%s.zip", now.Format("20060102T150405Z"))
	outPath := filepath.Join(backupsDir, fileName)

	tmpPath := outPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return safeModeBackupResult{}, fmt.Errorf("无法写入备份文件: %w", err)
	}
	outHash := sha256.New()
	var outCount countingWriter
	zw := zip.NewWriter(io.MultiWriter(f, outHash, &outCount))

	manifestFiles := map[string]string{}
	addFileIfPresent := func(srcName, zipName string) error {
		srcPath := filepath.Join(dataDir, srcName)
		info, statErr := os.Stat(srcPath)
		if statErr != nil || info.IsDir() {
			return nil
		}
		in, openErr := os.Open(srcPath)
		if openErr != nil {
			return openErr
		}
		defer in.Close()
		w, createErr := zw.Create(zipName)
		if createErr != nil {
			return createErr
		}
		h := sha256.New()
		if _, copyErr := io.Copy(io.MultiWriter(w, h), in); copyErr != nil {
			return copyErr
		}
		manifestFiles[zipName] = hex.EncodeToString(h.Sum(nil))
		return nil
	}

	for _, name := range []string{
		"erdai-agent-core.sqlite3",
		"erdai-agent-core.sqlite3-wal",
		"erdai-agent-core.sqlite3-shm",
		"desktop-mode.json",
		safeModeOverridesFile,
	} {
		if err := addFileIfPresent(name, name); err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return safeModeBackupResult{}, err
		}
	}

	manifestPayload := map[string]any{
		"format":      "nisoo-safe-mode-backup-v1",
		"createdAt":   now.Format(time.RFC3339),
		"files":       manifestFiles,
		"excludedEnv": []string{"lite-secrets.env", "managed-credentials.env"},
	}
	manifestRaw, _ := json.MarshalIndent(manifestPayload, "", "  ")
	if mw, err := zw.Create("manifest.json"); err == nil {
		_, _ = mw.Write(manifestRaw)
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return safeModeBackupResult{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return safeModeBackupResult{}, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return safeModeBackupResult{}, err
	}

	return safeModeBackupResult{
		OK:         true,
		FileName:   fileName,
		SizeBytes:  outCount.n,
		SHA256:     hex.EncodeToString(outHash.Sum(nil)),
		CreatedAt:  now.Format(time.RFC3339),
		SecretNote: "已导出加密数据库与配置快照至 backups/ 目录，并自动排除明文 .env 密钥文件。",
	}, nil
}

func (k *kernelManager) safeModeStatus() safeModeStatus {
	k.mu.RLock()
	dataDir := k.dataDir
	safe := k.safeMode
	reason := k.safeModeReason
	lastErr := ""
	if k.lastErr != nil {
		lastErr = k.lastErr.Error()
	}
	k.mu.RUnlock()

	sentinel := loadBootCrashSentinel(dataDir)
	dbPath := filepath.Join(dataDir, "erdai-agent-core.sqlite3")
	info, err := os.Stat(dbPath)
	return safeModeStatus{
		SafeMode:           safe,
		TriggerReason:      reason,
		UnfinishedAttempts: sentinel.UnfinishedAttempts,
		DBExists:           err == nil && !info.IsDir(),
		DBSizeBytes:        func() int64 { if err == nil { return info.Size() }; return 0 }(),
		LastError:          lastErr,
		Overrides:          loadSafeModeOverrides(dataDir),
	}
}

func (k *kernelManager) handleSafeModeRoutes(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/__desktop/mark-ui-ready":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		clearBootAttemptSentinel(k.dataDir)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return true

	case "/__desktop/safe-mode":
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(safeModeRecoveryHTML))
		return true

	case "/__desktop/safe-mode/status":
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(k.safeModeStatus())
		return true

	case "/__desktop/safe-mode/export-backup":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		res, err := exportSafeModeBackup(k.dataDir)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(safeModeBackupResult{OK: false, Error: err.Error()})
			return true
		}
		_ = json.NewEncoder(w).Encode(res)
		return true

	case "/__desktop/safe-mode/apply":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		var body struct {
			EnableSafeMode       bool `json:"enableSafeMode"`
			ForceDefaultTheme    bool `json:"forceDefaultTheme"`
			DisableCustomPacks   bool `json:"disableCustomPacks"`
			DisableExternalTools bool `json:"disableExternalTools"`
			DisableAutoDispatch  bool `json:"disableAutoDispatch"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "无效请求"})
			return true
		}
		_ = saveSafeModeOverrides(k.dataDir, safeModeOverrides{
			ForceDefaultTheme:    body.ForceDefaultTheme,
			DisableCustomPacks:   body.DisableCustomPacks,
			DisableExternalTools: body.DisableExternalTools,
			DisableAutoDispatch:  body.DisableAutoDispatch,
		})
		clearBootAttemptSentinel(k.dataDir)
		k.mu.Lock()
		k.safeMode = body.EnableSafeMode
		if body.EnableSafeMode {
			k.safeModeReason = "user_recovery"
		} else {
			k.safeModeReason = ""
		}
		k.mu.Unlock()
		go func() {
			k.stop()
			_ = k.start(30 * time.Second)
		}()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "safeMode": body.EnableSafeMode})
		return true
	}
	return false
}

const safeModeRecoveryHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>Nisoo · 安全模式与紧急恢复</title>
  <style>
    * { box-sizing: border-box; }
    body { margin: 0; font-family: "HarmonyOS Sans SC", "Microsoft YaHei UI", system-ui, sans-serif; background: #f8f7f4; color: #18181b; padding: 28px 20px; }
    .card { max-width: 560px; margin: 0 auto; background: #ffffff; border: 1px solid #e4e4e7; border-radius: 16px; padding: 24px; }
    h1 { margin: 0 0 8px; font-size: 19px; }
    p { margin: 0 0 14px; font-size: 13px; color: #52525b; line-height: 1.6; }
    .diag { background: #fafafa; border: 1px solid #e4e4e7; border-radius: 10px; padding: 12px; font-size: 12.5px; margin-bottom: 16px; }
    .opt { display: flex; align-items: center; gap: 8px; margin: 8px 0; font-size: 13px; }
    .actions { display: flex; flex-wrap: wrap; gap: 10px; margin-top: 18px; }
    button { border: 1px solid #d4d4d8; background: #fff; color: #18181b; border-radius: 999px; padding: 8px 16px; font-size: 13px; cursor: pointer; }
    button.primary { background: #18181b; border-color: #18181b; color: #fff; }
    #msg { margin-top: 14px; font-size: 12.5px; color: #0f766e; min-height: 20px; word-break: break-word; }
  </style>
</head>
<body>
  <main class="card">
    <h1>Nisoo 安全模式与紧急恢复</h1>
    <p>此恢复页直接由桌面壳内置提供，不依赖主界面主题或任何自定义扩展。即使主界面白屏或插件故障，也可以立即导出数据库快照并恢复默认纯净启动。</p>
    <div class="diag" id="diag">正在读取本机诊断状态…</div>
    <label class="opt"><input type="checkbox" id="optTheme" checked /> 强制恢复默认浅色纸墨主题</label>
    <label class="opt"><input type="checkbox" id="optPacks" checked /> 跳过自定义角色包与外部主题</label>
    <label class="opt"><input type="checkbox" id="optTools" checked /> 暂停外部 MCP / 平台连接器自动启动</label>
    <label class="opt"><input type="checkbox" id="optAuto" checked /> 暂停后台自动巡检任务</label>
    <div class="actions">
      <button type="button" id="backupBtn">立即导出紧急备份 (.zip)</button>
      <button type="button" class="primary" id="safeEnterBtn">以安全模式进入工作台</button>
      <button type="button" id="normalEnterBtn">重置计数并正常启动</button>
    </div>
    <div id="msg"></div>
  </main>
  <script>
    (function () {
      var diag = document.getElementById('diag');
      var msg = document.getElementById('msg');
      function loadStatus() {
        fetch('/__desktop/safe-mode/status', { cache: 'no-store' }).then(function (r) { return r.json(); }).then(function (d) {
          diag.textContent = '数据库: ' + (d.dbExists ? ('存在 (' + Math.round((d.dbSizeBytes || 0) / 1024) + ' KB)') : '尚未初始化') +
            ' | 触发原因: ' + (d.triggerReason || '手动打开') +
            (d.lastError ? (' | 最近错误: ' + d.lastError) : '');
        }).catch(function () { diag.textContent = '无法读取状态，仍可尝试导出备份或重启。'; });
      }
      document.getElementById('backupBtn').addEventListener('click', function () {
        msg.textContent = '正在导出受保护备份…';
        fetch('/__desktop/safe-mode/export-backup', { method: 'POST' }).then(function (r) { return r.json(); }).then(function (res) {
          if (res.ok) {
            msg.textContent = '备份成功：' + res.fileName + '（' + Math.round(res.sizeBytes / 1024) + ' KB，SHA-256: ' + res.sha256.slice(0, 12) + '…）' + res.secretNote;
          } else {
            msg.textContent = '备份失败：' + (res.error || '未知错误');
          }
        });
      });
      function apply(enableSafe) {
        msg.textContent = '正在重启本地核心…';
        fetch('/__desktop/safe-mode/apply', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            enableSafeMode: enableSafe,
            forceDefaultTheme: document.getElementById('optTheme').checked,
            disableCustomPacks: document.getElementById('optPacks').checked,
            disableExternalTools: document.getElementById('optTools').checked,
            disableAutoDispatch: document.getElementById('optAuto').checked
          })
        }).then(function () {
          setTimeout(function () { window.location.replace(enableSafe ? '/?desktop=1&safeMode=1' : '/?desktop=1'); }, 1200);
        });
      }
      document.getElementById('safeEnterBtn').addEventListener('click', function () { apply(true); });
      document.getElementById('normalEnterBtn').addEventListener('click', function () { apply(false); });
      loadStatus();
    })();
  </script>
</body>
</html>`

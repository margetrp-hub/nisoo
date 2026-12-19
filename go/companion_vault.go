package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const vaultSchemaSQL = `
CREATE TABLE IF NOT EXISTS companion_vault_items (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL DEFAULT 'secret',
  category TEXT NOT NULL DEFAULT 'connector',
  title TEXT NOT NULL,
  env_key TEXT NOT NULL DEFAULT '',
  account_hint TEXT NOT NULL DEFAULT '',
  secret_cipher TEXT NOT NULL DEFAULT '',
  masked_preview TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL DEFAULT '',
  remind_days INTEGER NOT NULL DEFAULT 7 CHECK (remind_days >= 0),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_vault_items_kind
  ON companion_vault_items(kind, category, updated_at DESC);
`

type companionVaultItem struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`     // secret | important
	Category      string `json:"category"` // email | map | calendar | storage | smart_home | document | finance | connector | other
	Title         string `json:"title"`
	EnvKey        string `json:"envKey,omitempty"`
	AccountHint   string `json:"accountHint,omitempty"`
	HasSecret     bool   `json:"hasSecret"`
	MaskedPreview string `json:"maskedPreview,omitempty"`
	Note          string `json:"note,omitempty"`
	ExpiresAt     string `json:"expiresAt,omitempty"` // YYYY-MM-DD
	RemindDays    int    `json:"remindDays"`
	DaysUntilDue  *int   `json:"daysUntilDue,omitempty"`
	ExpiringSoon  bool   `json:"expiringSoon"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

var (
	vaultFallbackSeedOnce sync.Once
	vaultFallbackSeed     string
)

func getVaultFallbackSeed() string {
	vaultFallbackSeedOnce.Do(func() {
		var raw [32]byte
		if _, err := io.ReadFull(rand.Reader, raw[:]); err == nil {
			vaultFallbackSeed = hex.EncodeToString(raw[:])
		} else {
			vaultFallbackSeed = fmt.Sprintf("ephemeral-%d", time.Now().UnixNano())
		}
	})
	return vaultFallbackSeed
}

func vaultCipherKey(adminToken string) []byte {
	seed := nisooEnv("VAULT_KEY")
	if seed == "" {
		seed = strings.TrimSpace(adminToken)
	}
	if seed == "" {
		seed = nisooEnv("ADMIN_TOKEN")
	}
	if seed == "" {
		seed = getVaultFallbackSeed()
	}
	sum := sha256.Sum256([]byte("erdai-vault-aes256:" + seed))
	return sum[:]
}

var blockedVaultEnvExact = map[string]struct{}{
	"HTTP_PROXY":      {},
	"HTTPS_PROXY":     {},
	"ALL_PROXY":       {},
	"NO_PROXY":        {},
	"PATH":            {},
	"PATHEXT":         {},
	"COMSPEC":         {},
	"SYSTEMROOT":      {},
	"WINDIR":          {},
	"HOME":            {},
	"USERPROFILE":     {},
	"SHELL":           {},
	"TERM":            {},
	"TZ":              {},
	"IFS":             {},
	"ENV":             {},
	"BASH_ENV":        {},
	"TMP":             {},
	"TEMP":            {},
	"TMPDIR":          {},
	"SSL_CERT_FILE":   {},
	"SSL_CERT_DIR":    {},
	"NODE_OPTIONS":    {},
	"PYTHONSTARTUP":   {},
	"PYTHONPATH":      {},
	"ERDAI_VAULT_KEY": {},
	"NISOO_VAULT_KEY": {},
}

func isAllowedVaultEnvKey(raw string) bool {
	key := sanitizeVaultEnvKey(raw)
	if key == "" {
		return false
	}
	if key[0] < 'A' || key[0] > 'Z' {
		return false
	}
	if _, blocked := blockedVaultEnvExact[key]; blocked {
		return false
	}
	for _, prefix := range []string{"ERDAI_ADMIN", "NISOO_ADMIN", "LD_", "DYLD_", "GO"} {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	for _, suffix := range []string{"_VAULT_KEY", "_ENCRYPTION_KEY", "_ADMIN_TOKEN"} {
		if strings.HasSuffix(key, suffix) {
			return false
		}
	}
	return true
}

func encryptVaultSecret(plain, adminToken string) (string, error) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", nil
	}
	block, err := aes.NewCipher(vaultCipherKey(adminToken))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return "enc:v1:" + base64.StdEncoding.EncodeToString(sealed), nil
}

func decryptVaultSecret(cipherText, adminToken string) (string, error) {
	cipherText = strings.TrimSpace(cipherText)
	if cipherText == "" {
		return "", nil
	}
	if !strings.HasPrefix(cipherText, "enc:v1:") {
		return "", fmt.Errorf("unsupported vault cipher format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(cipherText, "enc:v1:"))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(vaultCipherKey(adminToken))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("vault ciphertext truncated")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// hydrateVaultEnvOnStartup 在服务端/容器启动时把保险柜中已绑定 env_key 的加密凭据安全解密回填至内存环境变量，
// 避免容器重启后私人 MCP 连接器因环境变量丢失而失效。
func hydrateVaultEnvOnStartup(db *sql.DB, adminToken string) int {
	if db == nil {
		return 0
	}
	rows, err := db.Query(`SELECT env_key, secret_cipher FROM companion_vault_items WHERE length(env_key) > 0 AND length(secret_cipher) > 0`)
	if err != nil {
		return 0
	}
	defer rows.Close()
	loaded := 0
	for rows.Next() {
		var envKey, cipherText string
		if err := rows.Scan(&envKey, &cipherText); err != nil {
			continue
		}
		envKey = sanitizeVaultEnvKey(envKey)
		if !isAllowedVaultEnvKey(envKey) {
			continue
		}
		if strings.TrimSpace(os.Getenv(envKey)) != "" {
			continue
		}
		if plain, decErr := decryptVaultSecret(cipherText, adminToken); decErr == nil && strings.TrimSpace(plain) != "" {
			_ = os.Setenv(envKey, plain)
			loaded++
		}
	}
	return loaded
}

func maskVaultSecret(plain string) string {
	r := []rune(strings.TrimSpace(plain))
	n := len(r)
	if n == 0 {
		return ""
	}
	if n <= 4 {
		return "••••"
	}
	if n <= 10 {
		return string(r[:2]) + "••••" + string(r[n-2:])
	}
	return string(r[:3]) + "••••••" + string(r[n-4:])
}

func normalizeVaultKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "important", "document", "expiry", "memo":
		return "important"
	default:
		return "secret"
	}
}

func normalizeVaultCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "email", "map", "calendar", "storage", "smart_home", "document", "finance", "connector", "other":
		return strings.ToLower(strings.TrimSpace(cat))
	default:
		return "connector"
	}
}

func sanitizeVaultEnvKey(raw string) string {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, ch := range raw {
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			b.WriteRune(ch)
		}
	}
	out := b.String()
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func computeVaultExpiryStatus(expiresAt string, remindDays int, now time.Time) (*int, bool) {
	expiresAt = strings.TrimSpace(expiresAt)
	if expiresAt == "" {
		return nil, false
	}
	parsed, err := time.ParseInLocation("2006-01-02", expiresAt, shanghaiLocation)
	if err != nil {
		return nil, false
	}
	today := now.In(shanghaiLocation)
	todayStart := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, shanghaiLocation)
	days := int(parsed.Sub(todayStart).Hours() / 24)
	if remindDays <= 0 {
		remindDays = 7
	}
	return &days, days <= remindDays
}

func (s *coreConfigStore) listVaultItems(now time.Time) ([]companionVaultItem, error) {
	if s == nil || s.db == nil {
		return []companionVaultItem{}, nil
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, kind, category, title, env_key, account_hint,
		       CASE WHEN length(secret_cipher) > 0 THEN 1 ELSE 0 END,
		       masked_preview, note, expires_at, remind_days, created_at, updated_at
		FROM companion_vault_items
		ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]companionVaultItem, 0, 16)
	for rows.Next() {
		var item companionVaultItem
		var hasSec int
		if err := rows.Scan(
			&item.ID, &item.Kind, &item.Category, &item.Title, &item.EnvKey, &item.AccountHint,
			&hasSec, &item.MaskedPreview, &item.Note, &item.ExpiresAt, &item.RemindDays,
			&item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.HasSecret = hasSec == 1
		item.DaysUntilDue, item.ExpiringSoon = computeVaultExpiryStatus(item.ExpiresAt, item.RemindDays, now)
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ExpiringSoon != out[j].ExpiringSoon {
			return out[i].ExpiringSoon
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

func (a *AgentRuntime) handleCompanionVaultAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/companion/vault" {
		switch r.Method {
		case http.MethodGet:
			items, err := a.configStore.listVaultItems(time.Now())
			if err != nil {
				return err
			}
			expiring := make([]companionVaultItem, 0, 4)
			secretCount := 0
			importantCount := 0
			for _, it := range items {
				if it.Kind == "secret" {
					secretCount++
				} else {
					importantCount++
				}
				if it.ExpiringSoon {
					expiring = append(expiring, it)
				}
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"items":          items,
				"expiringSoon":   expiring,
				"total":          len(items),
				"secretCount":    secretCount,
				"importantCount": importantCount,
				"protectedNote":  "所有敏感凭据均以 AES-256-GCM 加密锁入服务端保险柜，前端不回传明文，绝不注入模型提示词。",
			})
			return nil
		case http.MethodPost:
			var req struct {
				ID          string `json:"id"`
				Kind        string `json:"kind"`
				Category    string `json:"category"`
				Title       string `json:"title"`
				EnvKey      string `json:"envKey"`
				AccountHint string `json:"accountHint"`
				SecretValue string `json:"secretValue"`
				Note        string `json:"note"`
				ExpiresAt   string `json:"expiresAt"`
				RemindDays  int    `json:"remindDays"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
				return coreInvalid("无效的保险柜请求体")
			}
			title := strings.TrimSpace(req.Title)
			if title == "" {
				return coreInvalid("请填写保险柜条目标题")
			}
			now := time.Now().UTC()
			nowISO := now.Format(time.RFC3339)
			id := strings.TrimSpace(req.ID)
			if id == "" {
				id = "vault_" + fmt.Sprintf("%d", now.UnixNano())
			}
			kind := normalizeVaultKind(req.Kind)
			cat := normalizeVaultCategory(req.Category)
			rawEnvKey := strings.TrimSpace(req.EnvKey)
			envKey := sanitizeVaultEnvKey(rawEnvKey)
			if rawEnvKey != "" && !isAllowedVaultEnvKey(envKey) {
				return coreInvalid("不允许通过保险柜覆盖系统或管理环境变量")
			}
			expiresAt := strings.TrimSpace(req.ExpiresAt)
			if expiresAt != "" {
				if _, err := time.Parse("2006-01-02", expiresAt); err != nil {
					return coreInvalid("到期日格式需为 YYYY-MM-DD")
				}
			}
			remindDays := req.RemindDays
			if remindDays <= 0 {
				remindDays = 7
			}

			var existingCipher, existingMasked, existingCreated string
			err := a.configStore.readOrPrimaryDB().QueryRow(
				`SELECT secret_cipher, masked_preview, created_at FROM companion_vault_items WHERE id = ?`, id,
			).Scan(&existingCipher, &existingMasked, &existingCreated)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			createdAt := existingCreated
			if createdAt == "" {
				createdAt = nowISO
			}

			cipherText := existingCipher
			masked := existingMasked
			if plain := strings.TrimSpace(req.SecretValue); plain != "" {
				enc, encErr := encryptVaultSecret(plain, a.adminToken)
				if encErr != nil {
					return fmt.Errorf("encrypt vault secret: %w", encErr)
				}
				cipherText = enc
				masked = maskVaultSecret(plain)
				// 若指定了 envKey，同步加载至进程内存环境变量，让对应 MCP 连接器即时可用（不打印不落明文到提示词）
				if isAllowedVaultEnvKey(envKey) {
					_ = os.Setenv(envKey, plain)
				}
			}

			if _, err := a.configStore.db.Exec(`
				INSERT INTO companion_vault_items
				  (id, kind, category, title, env_key, account_hint, secret_cipher, masked_preview, note, expires_at, remind_days, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
				  kind = excluded.kind,
				  category = excluded.category,
				  title = excluded.title,
				  env_key = excluded.env_key,
				  account_hint = excluded.account_hint,
				  secret_cipher = excluded.secret_cipher,
				  masked_preview = excluded.masked_preview,
				  note = excluded.note,
				  expires_at = excluded.expires_at,
				  remind_days = excluded.remind_days,
				  updated_at = excluded.updated_at
			`, id, kind, cat, title, envKey, strings.TrimSpace(req.AccountHint), cipherText, masked, strings.TrimSpace(req.Note), expiresAt, remindDays, createdAt, nowISO); err != nil {
				return err
			}
			_ = a.configStore.mgmtAudit("vault_item_saved", "vault", id, []string{kind, cat})
			days, soon := computeVaultExpiryStatus(expiresAt, remindDays, now)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"item": companionVaultItem{
					ID:            id,
					Kind:          kind,
					Category:      cat,
					Title:         title,
					EnvKey:        envKey,
					AccountHint:   strings.TrimSpace(req.AccountHint),
					HasSecret:     cipherText != "",
					MaskedPreview: masked,
					Note:          strings.TrimSpace(req.Note),
					ExpiresAt:     expiresAt,
					RemindDays:    remindDays,
					DaysUntilDue:  days,
					ExpiringSoon:  soon,
					CreatedAt:     createdAt,
					UpdatedAt:     nowISO,
				},
			})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	if strings.HasPrefix(path, "/api/v1/companion/vault/") {
		if r.Method != http.MethodDelete {
			return mgmtMethodNotAllowed()
		}
		id, err := mgmtPathID(path, "/api/v1/companion/vault/")
		if err != nil {
			return err
		}
		var deletedEnvKey string
		_ = a.configStore.readOrPrimaryDB().QueryRow(`SELECT env_key FROM companion_vault_items WHERE id = ?`, id).Scan(&deletedEnvKey)
		res, err := a.configStore.db.Exec(`DELETE FROM companion_vault_items WHERE id = ?`, id)
		if err != nil {
			return err
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			return mgmtNotFound("vault item")
		}
		if envKey := sanitizeVaultEnvKey(deletedEnvKey); isAllowedVaultEnvKey(envKey) {
			var remaining int
			if err := a.configStore.readOrPrimaryDB().QueryRow(`SELECT COUNT(*) FROM companion_vault_items WHERE env_key = ?`, envKey).Scan(&remaining); err == nil && remaining == 0 {
				_ = os.Unsetenv(envKey)
			}
		}
		_ = a.configStore.mgmtAudit("vault_item_deleted", "vault", id, nil)
		mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
		return nil
	}
	return mgmtNotFound("route")
}

// -----------------------------------------------------------------------------
// 家园 <-> 对话双向互通：将当前角色的房间装修、亲密阶段与近期互动自然注入提示词
// -----------------------------------------------------------------------------

func (s *coreConfigStore) buildHomesteadPromptBrief(personaID string) string {
	if s == nil || s.db == nil {
		return ""
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return ""
	}
	now := time.Now()
	bond, err := s.getOrCreateHomesteadBond(pid, now)
	if err != nil {
		return ""
	}
	room, err := s.getOrCreateHomesteadRoom(pid, now)
	if err != nil {
		return ""
	}
	lookup := func(id string) string {
		if item, ok := builtinHomesteadCatalogByID[id]; ok {
			return item.Name
		}
		return id
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("【你的专属家园状态】当前房间名为「%s」", room.RoomName))
	if strings.TrimSpace(room.CustomNote) != "" {
		b.WriteString(fmt.Sprintf("，门牌写着「%s」", strings.TrimSpace(room.CustomNote)))
	}
	b.WriteString(fmt.Sprintf("。室内布置：%s + %s + %s + %s + %s，氛围是%s。",
		lookup(room.BackdropID), lookup(room.WindowID), lookup(room.LightingID),
		lookup(room.FurnitureID), lookup(room.DecorID), lookup(room.AmbienceID)))
	b.WriteString(fmt.Sprintf("你们当前的亲密阶段为 Lv.%d「%s」（亲密值 %d", bond.Level, bond.StageTitle, bond.AffinityPoints))
	if bond.CheckedInToday {
		b.WriteString(fmt.Sprintf("，今天对方已来你房间签到，连续签到 %d 天", bond.CheckinStreak))
	}
	if bond.DailyInteractPoints > 0 {
		b.WriteString("，今天对方刚在家园里和你互动过")
	}
	b.WriteString("）。如果对话自然聊到房间、回家、今天来没来过或装扮，可顺嘴带到这些真实细节，切忌生硬背诵参数。")
	return b.String()
}

// -----------------------------------------------------------------------------
// 实时天气雷达（Open-Meteo 免 Key）+ 一键同步家园窗景与氛围
// -----------------------------------------------------------------------------

type companionWeatherSnapshot struct {
	City                string  `json:"city"`
	DisplayName         string  `json:"displayName"`
	TemperatureC        float64 `json:"temperatureC"`
	WeatherCode         int     `json:"weatherCode"`
	ConditionLabel      string  `json:"conditionLabel"`
	IsDay               bool    `json:"isDay"`
	SuggestedWindowID   string  `json:"suggestedWindowId"`
	SuggestedAmbienceID string  `json:"suggestedAmbienceId"`
	SuggestedLightingID string  `json:"suggestedLightingId"`
	FetchedAt           string  `json:"fetchedAt"`
}

const maxWeatherCacheEntries = 256

var (
	weatherCacheMu sync.Mutex
	weatherCache   = map[string]struct {
		snap      companionWeatherSnapshot
		expiresAt time.Time
	}{}
	companionWeatherHTTPClient = &http.Client{Timeout: 8 * time.Second}
)

func classifyWeatherToHomestead(code int, isDay bool, hour int) (label, winID, ambID, lightID string) {
	switch {
	case (code >= 51 && code <= 67) || (code >= 80 && code <= 82) || code >= 95:
		return "下雨", "win_rainy_courtyard", "amb_soft_rain", "light_moon_wash"
	case (code >= 71 && code <= 77) || (code >= 85 && code <= 86):
		return "下雪", "win_aurora_pine", "amb_winter_snow", "light_moon_wash"
	case code == 0 || code == 1:
		if !isDay || hour >= 20 || hour < 6 {
			return "晴朗夜空", "win_city_stars", "amb_stardust", "light_amber_lamp"
		}
		if hour >= 16 {
			return "晴朗晚霞", "win_ocean_sunset", "amb_sakura_petals", "light_sunset_halo"
		}
		return "晴朗", "win_ocean_sunset", "amb_sakura_petals", "light_sunset_halo"
	case code == 2 || code == 3:
		if !isDay || hour >= 20 || hour < 6 {
			return "多云夜色", "win_city_stars", "amb_fireflies", "light_amber_lamp"
		}
		return "多云微风", "win_ocean_sunset", "amb_sakura_petals", "light_amber_lamp"
	case code == 45 || code == 48:
		return "薄雾", "win_rainy_courtyard", "amb_stardust", "light_moon_wash"
	default:
		if !isDay {
			return "微凉夜色", "win_city_stars", "amb_stardust", "light_amber_lamp"
		}
		return "舒爽", "win_ocean_sunset", "amb_sakura_petals", "light_amber_lamp"
	}
}

func fetchCompanionWeather(ctx context.Context, city string) (companionWeatherSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	city = strings.TrimSpace(city)
	if city == "" {
		city = "北京"
	}
	cacheKey := strings.ToLower(city)
	now := time.Now()
	weatherCacheMu.Lock()
	if cached, ok := weatherCache[cacheKey]; ok && now.Before(cached.expiresAt) {
		weatherCacheMu.Unlock()
		return cached.snap, nil
	}
	weatherCacheMu.Unlock()

	geoURL := "https://geocoding-api.open-meteo.com/v1/search?count=1&language=zh&format=json&name=" + url.QueryEscape(city)
	geoReq, err := http.NewRequestWithContext(ctx, http.MethodGet, geoURL, nil)
	if err != nil {
		return companionWeatherSnapshot{}, err
	}
	geoResp, err := companionWeatherHTTPClient.Do(geoReq)
	if err != nil {
		return companionWeatherSnapshot{}, fmt.Errorf("天气定位服务暂时不可达: %w", err)
	}
	defer geoResp.Body.Close()
	var geoPayload struct {
		Results []struct {
			Name      string  `json:"name"`
			Country   string  `json:"country"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(geoResp.Body, 256<<10)).Decode(&geoPayload); err != nil || len(geoPayload.Results) == 0 {
		return companionWeatherSnapshot{}, fmt.Errorf("未找到城市「%s」的天气坐标", city)
	}
	loc := geoPayload.Results[0]
	forecastURL := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m,weather_code,is_day&timezone=auto",
		loc.Latitude, loc.Longitude,
	)
	wReq, err := http.NewRequestWithContext(ctx, http.MethodGet, forecastURL, nil)
	if err != nil {
		return companionWeatherSnapshot{}, err
	}
	wResp, err := companionWeatherHTTPClient.Do(wReq)
	if err != nil {
		return companionWeatherSnapshot{}, fmt.Errorf("获取实时天气失败: %w", err)
	}
	defer wResp.Body.Close()
	var wPayload struct {
		Current struct {
			Temperature2m float64 `json:"temperature_2m"`
			WeatherCode   int     `json:"weather_code"`
			IsDay         int     `json:"is_day"`
		} `json:"current"`
	}
	if err := json.NewDecoder(io.LimitReader(wResp.Body, 256<<10)).Decode(&wPayload); err != nil {
		return companionWeatherSnapshot{}, fmt.Errorf("解析实时天气数据失败: %w", err)
	}
	isDay := wPayload.Current.IsDay == 1
	hour := now.In(shanghaiLocation).Hour()
	label, winID, ambID, lightID := classifyWeatherToHomestead(wPayload.Current.WeatherCode, isDay, hour)
	display := loc.Name
	if loc.Country != "" && loc.Country != loc.Name {
		display = loc.Name + " · " + loc.Country
	}
	snap := companionWeatherSnapshot{
		City:                city,
		DisplayName:         display,
		TemperatureC:        wPayload.Current.Temperature2m,
		WeatherCode:         wPayload.Current.WeatherCode,
		ConditionLabel:      label,
		IsDay:               isDay,
		SuggestedWindowID:   winID,
		SuggestedAmbienceID: ambID,
		SuggestedLightingID: lightID,
		FetchedAt:           now.UTC().Format(time.RFC3339),
	}
	weatherCacheMu.Lock()
	if len(weatherCache) >= maxWeatherCacheEntries {
		for k, v := range weatherCache {
			if !now.Before(v.expiresAt) {
				delete(weatherCache, k)
			}
		}
		if len(weatherCache) >= maxWeatherCacheEntries {
			var oldestKey string
			var oldestExp time.Time
			for k, v := range weatherCache {
				if oldestKey == "" || v.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = v.expiresAt
				}
			}
			if oldestKey != "" {
				delete(weatherCache, oldestKey)
			}
		}
	}
	weatherCache[cacheKey] = struct {
		snap      companionWeatherSnapshot
		expiresAt time.Time
	}{snap: snap, expiresAt: now.Add(15 * time.Minute)}
	weatherCacheMu.Unlock()
	return snap, nil
}

func (a *AgentRuntime) handleCompanionWeatherAPI(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	city := strings.TrimSpace(r.URL.Query().Get("city"))
	applyPersona := ""
	if r.Method == http.MethodPost {
		applyPersona = strings.TrimSpace(r.URL.Query().Get("applyPersonaId"))
		var body struct {
			City           string `json:"city"`
			ApplyPersonaID string `json:"applyPersonaId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err == nil {
			if strings.TrimSpace(body.City) != "" {
				city = strings.TrimSpace(body.City)
			}
			if strings.TrimSpace(body.ApplyPersonaID) != "" {
				applyPersona = strings.TrimSpace(body.ApplyPersonaID)
			}
		}
	}
	snap, err := fetchCompanionWeather(r.Context(), city)
	if err != nil {
		return coreInvalid(err.Error())
	}
	var syncedRoom *homesteadRoomRecord
	if applyPersona != "" && a.configStore != nil && a.configStore.db != nil {
		now := time.Now()
		nowISO := now.UTC().Format(time.RFC3339)
		for _, itemID := range []string{snap.SuggestedWindowID, snap.SuggestedAmbienceID, snap.SuggestedLightingID} {
			_, _ = a.configStore.db.Exec(
				`INSERT OR IGNORE INTO companion_homestead_unlocks (persona_id, item_id, source, unlocked_at) VALUES (?, ?, 'weather_sync', ?)`,
				applyPersona, itemID, nowISO,
			)
		}
		if room, rErr := a.configStore.getOrCreateHomesteadRoom(applyPersona, now); rErr == nil {
			room.WindowID = snap.SuggestedWindowID
			room.AmbienceID = snap.SuggestedAmbienceID
			room.LightingID = snap.SuggestedLightingID
			room.UpdatedAt = nowISO
			_, _ = a.configStore.db.Exec(
				`UPDATE companion_homestead_rooms SET window_id = ?, ambience_id = ?, lighting_id = ?, updated_at = ? WHERE persona_id = ?`,
				room.WindowID, room.AmbienceID, room.LightingID, room.UpdatedAt, applyPersona,
			)
			syncedRoom = &room
		}
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"weather":    snap,
		"syncedRoom": syncedRoom,
	})
	return nil
}

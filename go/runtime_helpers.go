package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func naturalFailureReply(message string, err error) (string, string) {
	if errors.Is(err, errTaskModelCheckpoint) {
		return "原计划已经不能安全接着做了，我先停在这里。请确认要重新处理的内容。", "task_plan_unavailable"
	}
	if errors.Is(err, errTaskPlanPersistence) {
		return "执行记录没能可靠保存或恢复，我先停下，避免重复处理。", "task_persistence_failed"
	}
	if errors.Is(err, errTaskExecutionUncertain) {
		return "上一步的结果还没确认，先不重复生成，避免重复消耗额度。", "task_execution_uncertain"
	}
	lane := inferNativeLane(message, false, false, false)
	// Credential/permission rejections are an operations fault, not a
	// generation hiccup. They get their own class-first phrasing and error
	// code so statistics and alerting can separate them from real failures.
	if classifyProviderFailure(err) == failureClassCredential {
		return "这条线路的钥匙对不上，这次先不硬试了。", "provider_credential_rejected"
	}
	timedOut := errors.Is(err, context.DeadlineExceeded)
	var providerError *providerHTTPError
	rateLimited := errors.As(err, &providerError) && providerError.StatusCode == http.StatusTooManyRequests
	var videoError *videoHTTPError
	videoUnavailable := errors.As(err, &videoError) &&
		(videoError.StatusCode == http.StatusBadGateway ||
			videoError.StatusCode == http.StatusServiceUnavailable ||
			videoError.StatusCode == http.StatusGatewayTimeout)
	switch lane {
	case "image":
		switch {
		case timedOut:
			return "这张图卡住了。晚点我再试。", "image_generation_timeout"
		case rateLimited:
			return "生图被限流了。先欠你一张。", "image_generation_rate_limited"
		case (strings.Contains(strings.ToLower(err.Error()), "disabled") || strings.Contains(strings.ToLower(err.Error()), "not configured")) &&
			!strings.Contains(strings.ToLower(err.Error()), "uncertain") &&
			!strings.Contains(strings.ToLower(err.Error()), "resubmission"):
			return "Grok 生图还没接通。先欠你一张。", "image_generation_unavailable"
		default:
			return "这张没生成出来。刚才那次卡住了。", "image_generation_failed"
		}
	case "video":
		if timedOut {
			return "视频生成超时了。晚点再试。", "video_generation_timeout"
		}
		if rateLimited {
			return "视频被限流了。缓一会再来。", "video_generation_rate_limited"
		}
		if videoUnavailable {
			return "这会儿拍不了，晚点再试。", "video_generation_unavailable"
		}
		return "这段视频没做出来。我再查查。", "video_generation_failed"
	default:
		if errors.Is(err, context.Canceled) {
			return "这一步停下来了。", "generation_cancelled"
		}
		if timedOut {
			return "这一步等超时了。稍后再来。", "generation_timeout"
		}
		switch classifyProviderFailure(err) {
		case failureClassUpstreamDown:
			return "回答线路暂时连不上，这条没能答出来。", "provider_unavailable"
		case failureClassQuota:
			return "回答线路的额度暂时用完了，这条没能答出来。", "provider_quota_exhausted"
		case failureClassRateLimit:
			return "回答线路正忙，这条暂时没能答出来。", "provider_rate_limited"
		}
		if strings.Contains(err.Error(), "no eligible provider endpoint") {
			return "现在没有可用的回答线路，需要管理员检查配置。", "provider_unavailable"
		}
		return "刚才那步没做成。我再看看。", "generation_failed"
	}
}

func (a *AgentRuntime) naturalFailureReplyForRun(ctx context.Context, run runRecord, message string, err error) (string, string) {
	reply, code := naturalFailureReply(message, err)
	if isMediaExcuseScene(code) {
		return a.mediaExcuseReplyForRun(ctx, run, message, code, failureReplyOptions(code, reply)), code
	}
	return a.personaFixedReply(ctx, run, code, failureReplyOptions(code, reply)), code
}

func failureReplyOptions(code, fallback string) []string {
	switch code {
	case "provider_unavailable", "provider_quota_exhausted", "provider_rate_limited", "task_execution_uncertain", "task_plan_unavailable", "task_persistence_failed":
		return []string{fallback}
	case "image_generation_timeout":
		return []string{"刚才光线太差没拍清楚，先欠着晚点再弄给你看~", "这会儿手机突然有点卡顿没拍上，歇会儿再说吧。", "刚才手滑拍歪了被我删掉啦，等会儿再补！"}
	case "image_generation_rate_limited":
		return []string{"今天拍了好多张脸都笑累啦，先缓会儿晚点再说~", "这会儿手头正忙着别的腾不开手呢，改天再补给你看。", "今天先歇会儿不拍啦，明天有空再说呗。"}
	case "image_generation_unavailable":
		return []string{"手机这会儿没在手边正充着电呢，先聊会儿吧~", "刚洗完脸素颜呢不想举手机拍，晚点整理好了再发你！", "这会儿房间灯暗暗的拍不好，先欠着改天补上~"}
	case "image_generation_failed":
		return []string{"刚才那张手滑晃糊了直接删啦，晚点再找找状态拍给你~", "这会儿没找着合适角度，先欠着等会儿再弄吧。", "刚才没拍好看不想要了，先跟你聊会天歇口气！"}
	case "video_generation_timeout":
		return []string{"这会儿举手机举半天没拍出好效果，干脆歇会儿改天再录吧~", "刚才环境有点暗录不清楚，先停一下明天亮堂了再拍！"}
	case "video_generation_rate_limited":
		return []string{"今天录得有点多累着啦，歇会儿先不拍了，改天补给你~", "这会儿有点偷懒不想举着手机拍啦，先聊天吧。"}
	case "video_generation_unavailable":
		return append([]string{fallback}, videoUnavailableReplyOptions()...)
	case "video_generation_failed":
		return []string{"刚才录一半手抖没拿稳全废了，改天精神好了再给你拍一段！", "这会儿屋里背景太乱没法好好拍，先欠着吧~"}
	case "provider_credential_rejected":
		return []string{fallback, "线路钥匙不对，这回先放着。", "上游把我拦在门外了。", "这条通道进不去，回头修好再说。"}
	case "generation_cancelled":
		return []string{fallback, "好，先停在这。", "这一步先收住。", "停下来了，没再往下做。"}
	case "generation_timeout":
		return []string{fallback, "刚才等太久了。", "这一步卡超时了。", "它没在时间里跑完。"}
	default:
		return []string{fallback, "这次没接住。", "刚刚卡住了。", "这回没跑通。", "刚才断了一下。", "这一步没成。"}
	}
}

func (a *AgentRuntime) encrypt(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, a.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return a.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func (a *AgentRuntime) decrypt(ciphertext []byte) ([]byte, error) {
	size := a.aead.NonceSize()
	if len(ciphertext) <= size {
		return nil, errors.New("encrypted input is invalid")
	}
	return a.aead.Open(nil, ciphertext[:size], ciphertext[size:], nil)
}

func randomID(prefix string) (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(value), nil
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func runtimeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": strings.ReplaceAll(code, "_", " ")},
	})
}

func parseDurationSeconds(raw string, fallback int) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || seconds < 1 || seconds > 600 {
		seconds = fallback
	}
	return time.Duration(seconds) * time.Second
}

func (a *AgentRuntime) resolveCredential(reference, defaultRef string) string {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		reference = strings.TrimSpace(defaultRef)
	}
	if !validRuntimeCredentialReference(reference) {
		return ""
	}
	if value := lookupCredentialEnv(reference); value != "" {
		return value
	}
	if strings.HasPrefix(reference, "ERDAI_") || strings.HasPrefix(reference, "NISOO_") {
		if nisooSensitiveEnvBlocked(reference) {
			return ""
		}
	}
	if a == nil {
		return ""
	}
	switch normalizeEnvSuffix(reference) {
	case "MODEL_API_KEY":
		return strings.TrimSpace(a.modelAPIKey)
	case "GROK_API_KEY":
		return strings.TrimSpace(a.grokAPIKey)
	case "IMAGE_API_KEY":
		return strings.TrimSpace(a.imageAPIKey)
	default:
		return ""
	}
}

func (a *AgentRuntime) grokCredential(reference string) string {
	return a.resolveCredential(reference, "ERDAI_GROK_API_KEY")
}

func validRuntimeCredentialReference(reference string) bool {
	reference = strings.TrimSpace(reference)
	if len(reference) < 3 || len(reference) > 96 {
		return false
	}
	if _, blocked := blockedManagedCredentials[reference]; blocked {
		return false
	}
	for index, value := range reference {
		if index == 0 && (value < 'A' || value > 'Z') {
			return false
		}
		if (value < 'A' || value > 'Z') && (value < '0' || value > '9') && value != '_' {
			return false
		}
	}
	for _, prefix := range managedCredentialPrefixes {
		if strings.HasPrefix(reference, prefix) {
			return true
		}
	}
	return false
}

// Run after legacy database import, before starting workers. Moving receipts
// and resetting interrupted work in one transaction prevents old reservations
// from being resurrected on the next restart.

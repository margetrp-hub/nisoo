package main

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

type affiliatePolicy struct {
	Enabled               bool     `json:"enabled"`
	SummaryURL            string   `json:"summaryUrl"`
	RegisterBaseURL       string   `json:"registerBaseUrl"`
	RequestTimeoutSeconds int      `json:"requestTimeoutSeconds"`
	PointsPerPaidInvitee  int64    `json:"pointsPerPaidInvitee"`
	CheckInPoints         int64    `json:"checkInPoints"`
	BindAliases           []string `json:"bindAliases"`
	LinkAliases           []string `json:"linkAliases"`
	PointsAliases         []string `json:"pointsAliases"`
	CheckInAliases        []string `json:"checkInAliases"`
	RedeemAliases         []string `json:"redeemAliases"`
	LotteryURL            string   `json:"lotteryUrl"`
	LotteryAliases        []string `json:"lotteryAliases"`
}

func qqAffiliateTransport(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "qq_official", "qq_official_webhook", "aiocqhttp", "onebot":
		return true
	default:
		return false
	}
}

func normalizeAffiliateCode(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if len(value) < 4 || len(value) > 32 {
		return "", false
	}
	for _, char := range value {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') &&
			(char < '0' || char > '9') && char != '_' && char != '-' {
			return "", false
		}
	}
	return strings.ToUpper(value), true
}

func affiliateRegisterLink(baseURL, code string) (string, error) {
	endpoint, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" {
		return "", errors.New("affiliate register URL is invalid")
	}
	query := endpoint.Query()
	query.Set("aff", code)
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

func (a *AgentRuntime) handleAffiliateCommand(ctx context.Context, run runRecord, command coreDirectCommand) (agentReply, error) {
	if !qqAffiliateTransport(run.Transport) || strings.TrimSpace(run.SenderRef) == "" {
		return agentReply{Text: "积分与活动目前只支持 QQ 用户。"}, nil
	}
	policy := command.AffiliatePolicy
	switch command.Kind {
	case directCommandAccountBind, directCommandAffiliatePoints, directCommandCheckIn, directCommandPointsRedeem:
		return a.centralPointsCommand(ctx, run, command)
	case directCommandAffiliateBind:
		return agentReply{Text: "账号关联已迁至 OH LAO 个人中心。请登录后生成 10 分钟绑定码，并私聊发送：/绑定账号 绑定码"}, nil
	case directCommandAffiliateLink:
		baseURL := strings.TrimSpace(policy.RegisterBaseURL)
		if baseURL == "" {
			if cp := a.currentCentralPoints(); cp != nil {
				baseURL = cp.base + "/register"
			}
		}
		if baseURL == "" {
			return agentReply{Text: "邀请注册入口暂未配置，请联系管理员。"}, nil
		}
		return agentReply{Text: "请在 OH LAO 个人中心查看专属邀请链接：\n" + baseURL}, nil
	case directCommandLottery:
		lotteryURL := strings.TrimSpace(policy.LotteryURL)
		if lotteryURL == "" {
			return agentReply{Text: "抽奖入口暂未配置好，请联系管理员。"}, nil
		}
		endpoint, err := url.Parse(lotteryURL)
		if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.Fragment != "" {
			return agentReply{Text: "抽奖入口暂未配置好，请联系管理员。"}, nil
		}
		return agentReply{Text: "🎰 抽奖活动\n打开抽奖页：\n" + lotteryURL}, nil
	default:
		return agentReply{}, errors.New("affiliate command is invalid")
	}
}

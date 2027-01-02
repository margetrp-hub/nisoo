package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const maxPartnerCollaborationHops = 4

// askPartnerRuntimeTool exposes Codync-inspired bounded partner-to-partner
// collaboration (`list` visible peers or `ask` a named partner/engine for review
// or scoped work) while enforcing credential egress guards and hop-depth brakes.
func askPartnerRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-ask-partner",
		Name:           "ask_partner",
		Description:    "发现本机已有伙伴或引擎（action=list），或向指定伙伴请求协作/交叉复核（action=ask）。每次协作自动创建独立工作线程并在看板展示，各自保持权限边界与跳数上限，严禁传递密钥或凭据。",
		AdapterRef:     "core:ask_partner",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 180,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list", "ask"},
					"description": "list 查看可用伙伴与引擎；ask 向指定伙伴发起协作请求",
				},
				"partner": map[string]any{
					"type":        "string",
					"description": "目标伙伴 ID/名称，或本机引擎名（如 codex/claude/opencode/codync:reviewer）",
				},
				"request": map[string]any{
					"type":        "string",
					"description": "清晰、可独立判定的协作或复核请求（禁止含任何密钥/Token）",
				},
				"projectId": map[string]any{
					"type":        "string",
					"description": "可选绑定的本地项目 ID",
				},
				"hopDepth": map[string]any{
					"type":        "integer",
					"description": "当前协作跳数（上限 4，防循环互踢）",
				},
			},
			"required": []string{"action"},
		},
	}
}

type teamPartnerSummary struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"` // local_partner | bot2api_partner
	Role            string `json:"role,omitempty"`
	PermissionLevel string `json:"permissionLevel,omitempty"`
	Engine          string `json:"engine,omitempty"`
}

func (a *AgentRuntime) listVisibleTeamPartners(ctx context.Context, selfPersonaID string) []teamPartnerSummary {
	out := make([]teamPartnerSummary, 0, 8)
	if a != nil && a.configStore != nil {
		if page, err := a.configStore.listPersonas("default", 100, 0); err == nil {
			for _, p := range page.Items {
				if strings.EqualFold(strings.TrimSpace(p.ID), strings.TrimSpace(selfPersonaID)) {
					continue
				}
				out = append(out, teamPartnerSummary{
					ID:              p.ID,
					Name:            firstNonEmpty(strings.TrimSpace(p.Name), p.ID),
					Kind:            "local_partner",
					Role:            truncateRunes(strings.TrimSpace(p.Description), 80),
					PermissionLevel: firstNonEmpty(strings.TrimSpace(p.PermissionLevel), "approve"),
					Engine:          firstNonEmpty(strings.TrimSpace(p.PreferredEngine), "default"),
				})
			}
		}
	}
	if ext, err := partnerLoadRegistry(); err == nil {
		for _, p := range ext {
			out = append(out, teamPartnerSummary{
				ID:              p.ID,
				Name:            firstNonEmpty(strings.TrimSpace(p.Name), p.ID),
				Kind:            "bot2api_partner",
				Role:            truncateRunes(strings.Join(p.Capabilities, ", "), 80),
				PermissionLevel: "propose",
				Engine:          "bot2api",
			})
		}
	}
	_ = ctx
	return out
}

func (a *AgentRuntime) executeAskPartnerTool(ctx context.Context, run runRecord, arguments map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("ask_partner is restricted to administrators")
	}
	action := strings.ToLower(strings.TrimSpace(stringArgument(arguments, "action")))
	if action == "" {
		action = "list"
	}
	switch action {
	case "list":
		peers := a.listVisibleTeamPartners(ctx, run.PersonaID)
		encoded, _ := json.Marshal(map[string]any{
			"ok":       true,
			"partners": peers,
			"maxHops":  maxPartnerCollaborationHops,
		})
		return toolResult{Content: string(encoded)}, nil

	case "ask":
		target := strings.TrimSpace(stringArgument(arguments, "partner"))
		requestText := strings.TrimSpace(stringArgument(arguments, "request"))
		if target == "" {
			return toolResult{}, errors.New("partner is required when action=ask")
		}
		if requestText == "" {
			return toolResult{}, errors.New("request is required when action=ask")
		}
		hop := intArgument(arguments, "hopDepth", 1)
		if hop > maxPartnerCollaborationHops {
			return toolResult{}, fmt.Errorf("partner collaboration hop brake reached (%d > %d); pause for human decision", hop, maxPartnerCollaborationHops)
		}
		if kind := scanPartnerBrief(requestText); kind != "" || sensitiveWorkText(requestText) {
			return toolResult{}, fmt.Errorf("partner request blocked by credential egress guard (%s)", firstNonEmpty(kind, "sensitive_text"))
		}

		// Resolve local persona name -> its bound engine (or subtask) while keeping mode=propose.
		resolvedTarget := target
		targetPersonaID := run.PersonaID
		if a != nil && a.configStore != nil {
			if page, err := a.configStore.listPersonas("default", 100, 0); err == nil {
				for _, p := range page.Items {
					if strings.EqualFold(p.ID, target) || strings.EqualFold(strings.TrimSpace(p.Name), target) {
						targetPersonaID = p.ID
						if eng := strings.TrimSpace(p.PreferredEngine); eng != "" && eng != "default" {
							resolvedTarget = eng
						} else {
							resolvedTarget = "subtask"
						}
						break
					}
				}
			}
		}

		asyncFalse := false
		res, err := a.dispatchWork(ctx, run, dispatchWorkRequest{
			ParentSessionID: extractCompanionSessionID(run.ConversationRef),
			PersonaID:       targetPersonaID,
			Goal:            requestText,
			Target:          resolvedTarget,
			ProjectID:       strings.TrimSpace(stringArgument(arguments, "projectId")),
			ContextHint:     fmt.Sprintf("来自伙伴 %s 的协作请求（第 %d 跳，只读分析/复核，禁止直接越权写操作）", firstNonEmpty(run.PersonaID, "主伙伴"), hop),
			Mode:            "propose",
			Async:           &asyncFalse,
		})
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":            res.State != "failed" && res.State != "rejected",
			"partner":       target,
			"target":        res.Target,
			"hopDepth":      hop,
			"delegationId":  res.DelegationID,
			"workSessionId": res.WorkSessionID,
			"state":         res.State,
			"summary":       res.Summary,
			"error":         res.Error,
		})
		return toolResult{Content: string(encoded)}, nil

	default:
		return toolResult{}, fmt.Errorf("unsupported ask_partner action %q", action)
	}
}

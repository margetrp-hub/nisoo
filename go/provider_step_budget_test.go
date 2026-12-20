package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestModelStepBudgetStartingTarget(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, model                      string
		timeout, wantAttempt, wantBudget int
	}{
		{"grok45-unchanged", "grok-4.5", 60, 25, 55},
		{"other-model-unchanged", "gpt-6", 60, 25, 55},
		{"alias-is-not-exact", "grok-4.6-latest", 60, 25, 55},
		{"no-explicit-timeout", "grok-4.6", 0, 25, 55},
		{"invalid-timeout", "grok-4.6", -1, 25, 55},
		{"short-explicit-timeout", "grok-4.6", 10, 10, 25},
		{"configured-budget", "grok-4.6", 45, 45, 60},
		{"maximum-budget", "grok-4.6", 60, 60, 75},
		{"cap-excessive-budget", "grok-4.6", 600, 60, 75},
	} {
		t.Run(test.name, func(t *testing.T) {
			targets := []runtimeProviderTarget{
				{Model: test.model, TimeoutSeconds: test.timeout, ProviderRetries: 4},
				{Model: "grok-4.6", TimeoutSeconds: 60, ProviderRetries: 4},
				{Model: "fallback", TimeoutSeconds: 8, ProviderRetries: 4},
				{Model: "excluded", TimeoutSeconds: 120, ProviderRetries: 4},
			}
			before := append([]runtimeProviderTarget(nil), targets...)
			bounded, budget := boundedModelStepTargets("今天忙了一天，陪我聊两句。", false, targets, 0)
			if len(bounded) != 3 || budget != time.Duration(test.wantBudget)*time.Second {
				t.Fatalf("target count=%d budget=%v", len(bounded), budget)
			}
			for index, want := range []int{test.wantAttempt, 25, 8} {
				if bounded[index].TimeoutSeconds != want || bounded[index].ProviderRetries != 0 {
					t.Fatalf("target %d timeout=%d retries=%d", index, bounded[index].TimeoutSeconds, bounded[index].ProviderRetries)
				}
			}
			if !reflect.DeepEqual(before, targets) {
				t.Fatal("source connection targets were changed")
			}
		})
	}
}

func TestModelStepBudgetNonChatAndStartIndex(t *testing.T) {
	t.Parallel()
	targets := []runtimeProviderTarget{{Model: "grok-4.5", TimeoutSeconds: 120, ProviderRetries: 2}, {Model: "grok-4.6", TimeoutSeconds: 45, ProviderRetries: 2}}
	for _, test := range []struct {
		name, message  string
		hasAttachments bool
	}{
		{"search-task", "搜索今天的 AI 新闻", false},
		{"media-task", "帮我生成一段视频", false},
		{"attachment-task", "看看这个", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			bounded, budget := boundedModelStepTargets(test.message, test.hasAttachments, targets, 1)
			if !reflect.DeepEqual(bounded, targets) || budget != 75*time.Second {
				t.Fatal("non-chat target policy or 75-second budget changed")
			}
		})
	}
	bounded, budget := boundedModelStepTargets("在吗", false, targets, 1)
	if budget != 60*time.Second || bounded[0].TimeoutSeconds != 25 || bounded[1].TimeoutSeconds != 45 {
		t.Fatal("budget did not follow the actual starting target")
	}
	_, budget = boundedModelStepTargets("在吗", false, targets, 99)
	if budget != 55*time.Second {
		t.Fatal("invalid starting index did not retain the first target's budget")
	}
}

type modelStepBudgetTransport func(*http.Request) (*http.Response, error)

func (transport modelStepBudgetTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestModelStepBudgetActualLoopAndCancellation(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, primary, fallback      string
		wantAttempts                 []int
		parentDeadline, cancelParent bool
	}{
		{name: "grok46-start", primary: "grok-4.6", wantAttempts: []int{45}},
		{name: "grok45-to-grok46", primary: "grok-4.5", fallback: "grok-4.6", wantAttempts: []int{25, 25}},
		{name: "grok46-to-grok45", primary: "grok-4.6", fallback: "grok-4.5", wantAttempts: []int{45, 25}},
		{name: "shorter-parent-deadline", primary: "grok-4.6", wantAttempts: []int{8}, parentDeadline: true},
		{name: "parent-cancellation", primary: "grok-4.6", fallback: "grok-4.5", wantAttempts: []int{45}, cancelParent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			agent := newDormantRuntime(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if test.parentDeadline {
				var deadlineCancel context.CancelFunc
				ctx, deadlineCancel = context.WithTimeout(ctx, 8*time.Second)
				defer deadlineCancel()
			}
			calls := 0
			var canceledAt time.Time
			agent.client = &http.Client{Transport: modelStepBudgetTransport(func(request *http.Request) (*http.Response, error) {
				index := calls
				calls++
				if index >= len(test.wantAttempts) {
					t.Error("unexpected model retry or rewrite")
					return nil, errors.New("unexpected model call")
				}
				deadline, ok := request.Context().Deadline()
				remaining := time.Until(deadline)
				want := time.Duration(test.wantAttempts[index]) * time.Second
				if test.parentDeadline {
					if !ok || remaining <= 0 || remaining > want {
						t.Errorf("attempt %d remaining=%v want in (0, %v]", index, remaining, want)
					}
				} else if !ok || remaining <= want-time.Second || remaining > want {
					t.Errorf("attempt %d remaining=%v want at most %v", index, remaining, want)
				}
				var payload map[string]any
				if json.NewDecoder(request.Body).Decode(&payload) != nil || payload["reasoning_effort"] != nil {
					t.Error("main chat reasoning payload changed")
				}
				if test.cancelParent {
					canceledAt = time.Now()
					cancel()
					<-request.Context().Done()
					return nil, request.Context().Err()
				}
				status, body := http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"在。"}}]}`
				if test.fallback != "" && index == 0 {
					status, body = http.StatusBadGateway, `{"error":"local test fallback"}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
			})}
			targets := []runtimeProviderTarget{{EndpointID: "primary", Model: test.primary, APIBase: "https://model-budget.invalid", TimeoutSeconds: 45, ProviderRetries: 4}}
			if test.fallback != "" {
				targets = append(targets, runtimeProviderTarget{EndpointID: "fallback", Model: test.fallback, APIBase: "https://model-budget.invalid", TimeoutSeconds: 60, ProviderRetries: 4})
			}
			reply, err := agent.runAgentLoopWithTargets(ctx, runRecord{}, "在吗", "自然接话。", targets,
				runtimeToolPolicy{Authority: "member", MaxAgentSteps: 1}, runtimeMessagePolicy{})
			if test.cancelParent {
				if !errors.Is(err, context.Canceled) || canceledAt.IsZero() || time.Since(canceledAt) > time.Second {
					t.Fatalf("parent cancellation not honored promptly: %v", err)
				}
			} else if err != nil || reply.Text != "在。" {
				t.Fatalf("actual loop failed: %v", err)
			}
			if calls != len(test.wantAttempts) {
				t.Fatalf("model calls=%d want=%d", calls, len(test.wantAttempts))
			}
		})
	}
}

func TestChatCompletionFailoverPrefersAlternateAPIBaseAndReservesBudget(t *testing.T) {
	t.Parallel()
	agent := newDormantRuntime(t)
	var visited []string
	var firstDeadlineRemaining time.Duration
	agent.client = &http.Client{Transport: modelStepBudgetTransport(func(request *http.Request) (*http.Response, error) {
		host := request.URL.Host
		visited = append(visited, host)
		if len(visited) == 1 {
			if deadline, ok := request.Context().Deadline(); ok {
				firstDeadlineRemaining = time.Until(deadline)
			}
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":"primary host overloaded"}`)),
				Request:    request,
			}, nil
		}
		if host == "down.invalid" {
			t.Fatalf("expected failover to skip same degraded host down.invalid and pick alternate host, visited=%v", visited)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"切备用线路秒回了~"}}]}`)),
			Request:    request,
		}, nil
	})}

	targets := []runtimeProviderTarget{
		{EndpointID: "ohlao-light", Model: "gpt-5.6-sol", APIBase: "https://down.invalid/v1", APIKey: "k1", TimeoutSeconds: 15},
		{EndpointID: "ohlao-pro", Model: "gpt-6.1-sol", APIBase: "https://down.invalid/v1", APIKey: "k1", TimeoutSeconds: 15},
		{EndpointID: "smallice-pro", Model: "gpt-6.1-sol", APIBase: "https://healthy.invalid/v1", APIKey: "k2", TimeoutSeconds: 15},
	}
	ctx, cancel := context.WithTimeout(t.Context(), plainChatProviderBudget)
	defer cancel()
	completion, usedIdx, err := agent.chatCompletionWithTargets(ctx, map[string]any{"messages": []map[string]any{}}, targets, 0, nil)
	if err != nil {
		t.Fatalf("expected alternate-host failover to succeed, got err=%v", err)
	}
	if usedIdx != 2 || len(completion.Choices) == 0 || completion.Choices[0].Message.Content != "切备用线路秒回了~" {
		t.Fatalf("unexpected completion result idx=%d completion=%+v", usedIdx, completion)
	}
	if len(visited) != 2 || visited[0] != "down.invalid" || visited[1] != "healthy.invalid" {
		t.Fatalf("expected visited=[down.invalid healthy.invalid], got %v", visited)
	}
	if firstDeadlineRemaining <= 4500*time.Millisecond || firstDeadlineRemaining > 6500*time.Millisecond {
		t.Fatalf("expected first attempt timeout capped ~6s when healthy alternate APIBase exists, got %v", firstDeadlineRemaining)
	}
}

func TestChatCompletionSkipsDegradedPrimaryWhenHealthyAlternateExists(t *testing.T) {
	clearEndpointDegraded("degraded-ohlao")
	clearEndpointDegraded("healthy-smallice")
	markEndpointDegraded("degraded-ohlao", 30*time.Second)
	defer clearEndpointDegraded("degraded-ohlao")

	agent := newDormantRuntime(t)
	var visited []string
	agent.client = &http.Client{Transport: modelStepBudgetTransport(func(request *http.Request) (*http.Response, error) {
		visited = append(visited, request.URL.Host)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"秒走健康备线"}}]}`)),
			Request:    request,
		}, nil
	})}

	targets := []runtimeProviderTarget{
		{EndpointID: "degraded-ohlao", Model: "gpt-5.6-sol", APIBase: "https://slow.invalid/v1", APIKey: "k1", TimeoutSeconds: 15},
		{EndpointID: "healthy-smallice", Model: "gpt-6.2-sol", APIBase: "https://fast.invalid/v1", APIKey: "k2", TimeoutSeconds: 15},
	}
	ctx, cancel := context.WithTimeout(t.Context(), plainChatProviderBudget)
	defer cancel()
	completion, usedIdx, err := agent.chatCompletionWithTargets(ctx, map[string]any{"messages": []map[string]any{}}, targets, 0, nil)
	if err != nil || usedIdx != 1 || completion.Choices[0].Message.Content != "秒走健康备线" {
		t.Fatalf("expected degraded primary skipped immediately, idx=%d err=%v", usedIdx, err)
	}
	if len(visited) != 1 || visited[0] != "fast.invalid" {
		t.Fatalf("expected only healthy host visited, got %v", visited)
	}
}

func TestModelStepBudgetExemptsVisualMediaRoute(t *testing.T) {
	t.Parallel()
	agent := newDormantRuntime(t)
	var observedRemaining time.Duration
	var observedMaxTokens any
	agent.client = &http.Client{Transport: modelStepBudgetTransport(func(request *http.Request) (*http.Response, error) {
		if deadline, ok := request.Context().Deadline(); ok {
			observedRemaining = time.Until(deadline)
		}
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		observedMaxTokens = payload["max_tokens"]
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"好的，这就安排。"}}]}`)),
			Request:    request,
		}, nil
	})}
	ctx := withPatchRouteClassification(t.Context(), patchSidecarClassification{
		Label:      "visual_create_media",
		Confidence: 0.96,
	}, true)
	targets := []runtimeProviderTarget{
		{EndpointID: "ohlao-gpt-6.2-sol", Model: "gpt-6.2-sol", APIBase: "https://model-budget.invalid", TimeoutSeconds: 75},
	}
	reply, err := agent.runAgentLoopWithTargets(ctx, runRecord{}, "穿个黑色连衣裙看看", "自然接话。", targets,
		runtimeToolPolicy{Authority: "member", MaxAgentSteps: 1}, runtimeMessagePolicy{})
	if err != nil || reply.Text != "好的，这就安排。" {
		t.Fatalf("visual_create_media loop failed: reply=%+v err=%v", reply, err)
	}
	if observedRemaining < 65*time.Second {
		t.Fatalf("expected visual_create_media route to receive nonChatModelStepBudget (~75s), got remaining=%v", observedRemaining)
	}
	if observedMaxTokens != nil {
		t.Fatalf("expected visual_create_media route not capped to plain chat max_tokens, got %v", observedMaxTokens)
	}
}

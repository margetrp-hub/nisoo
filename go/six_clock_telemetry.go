package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const sixClockObservabilityPath = "/api/v1/observability/six-clock"

// sixClockRecord captures end-to-end phase timing for a native/desktop turn in JSONL form:
// observation -> transport -> inference -> dispatch -> app/tool response -> feedback.
type sixClockRecord struct {
	Timestamp     string `json:"timestamp"`
	Agent         string `json:"agent"`
	IntentID      string `json:"intentId,omitempty"`
	ContextMode   string `json:"contextMode,omitempty"`
	Outcome       string `json:"outcome"`
	ObservationMs int64  `json:"observationMs"`
	TransportMs   int64  `json:"transportMs"`
	InferenceMs   int64  `json:"inferenceMs"`
	DispatchMs    int64  `json:"dispatchMs"`
	AppResponseMs int64  `json:"appResponseMs"`
	FeedbackMs    int64  `json:"feedbackMs"`
	TotalMs       int64  `json:"totalMs"`
}

type sixClockPercentiles struct {
	P50Ms int64 `json:"p50Ms"`
	P95Ms int64 `json:"p95Ms"`
	MaxMs int64 `json:"maxMs"`
}

type sixClockSummary struct {
	Count       int                 `json:"count"`
	Observation sixClockPercentiles `json:"observation"`
	Transport   sixClockPercentiles `json:"transport"`
	Inference   sixClockPercentiles `json:"inference"`
	Dispatch    sixClockPercentiles `json:"dispatch"`
	AppResponse sixClockPercentiles `json:"appResponse"`
	Feedback    sixClockPercentiles `json:"feedback"`
	Total       sixClockPercentiles `json:"total"`
	Recent      []sixClockRecord    `json:"recent"`
}

var sixClockFileMu sync.Mutex

func (a *AgentRuntime) sixClockLogPath() string {
	if a == nil || a.configStore == nil || strings.TrimSpace(a.configStore.dbPath) == "" {
		return ""
	}
	base := filepath.Dir(a.configStore.dbPath)
	if base == "" || base == "." || strings.HasPrefix(a.configStore.dbPath, ":memory:") {
		return ""
	}
	return filepath.Join(base, "telemetry", "six-clock.jsonl")
}

func appendSixClockRecord(logPath string, rec sixClockRecord) error {
	if strings.TrimSpace(logPath) == "" {
		return nil
	}
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if rec.TotalMs <= 0 {
		rec.TotalMs = rec.ObservationMs + rec.TransportMs + rec.InferenceMs + rec.DispatchMs + rec.AppResponseMs + rec.FeedbackMs
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	sixClockFileMu.Lock()
	defer sixClockFileMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(raw, '\n'))
	return err
}

func computeClockPercentiles(samples []int64) sixClockPercentiles {
	if len(samples) == 0 {
		return sixClockPercentiles{}
	}
	sorted := append([]int64(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	pick := func(pct float64) int64 {
		idx := int(float64(len(sorted)-1) * pct)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		return sorted[idx]
	}
	return sixClockPercentiles{
		P50Ms: pick(0.50),
		P95Ms: pick(0.95),
		MaxMs: sorted[len(sorted)-1],
	}
}

// replaySixClockJSONL reads a six-clock JSONL log and aggregates p50/p95/max latencies
// plus the newest tail records for observability and offline replay benchmarks.
func replaySixClockJSONL(logPath string, recentLimit int) (sixClockSummary, error) {
	if recentLimit <= 0 || recentLimit > 100 {
		recentLimit = 20
	}
	summary := sixClockSummary{Recent: []sixClockRecord{}}
	if strings.TrimSpace(logPath) == "" {
		return summary, nil
	}
	f, err := os.Open(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return summary, nil
		}
		return summary, err
	}
	defer f.Close()

	var obs, tr, inf, disp, app, fb, tot []int64
	all := make([]sixClockRecord, 0, 64)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec sixClockRecord
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		all = append(all, rec)
		obs = append(obs, rec.ObservationMs)
		tr = append(tr, rec.TransportMs)
		inf = append(inf, rec.InferenceMs)
		disp = append(disp, rec.DispatchMs)
		app = append(app, rec.AppResponseMs)
		fb = append(fb, rec.FeedbackMs)
		tot = append(tot, rec.TotalMs)
	}
	if err := scanner.Err(); err != nil {
		return summary, err
	}
	summary.Count = len(all)
	summary.Observation = computeClockPercentiles(obs)
	summary.Transport = computeClockPercentiles(tr)
	summary.Inference = computeClockPercentiles(inf)
	summary.Dispatch = computeClockPercentiles(disp)
	summary.AppResponse = computeClockPercentiles(app)
	summary.Feedback = computeClockPercentiles(fb)
	summary.Total = computeClockPercentiles(tot)
	if len(all) > recentLimit {
		summary.Recent = all[len(all)-recentLimit:]
	} else {
		summary.Recent = all
	}
	return summary, nil
}

func (a *AgentRuntime) handleSixClockObservability(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	summary, err := replaySixClockJSONL(a.sixClockLogPath(), 20)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, summary)
	return nil
}

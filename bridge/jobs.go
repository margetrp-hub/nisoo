package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"nisoo/runner"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type JobStatus string

const (
	JobQueued           JobStatus = "queued"
	JobPlanning         JobStatus = "planning"
	JobAwaitingApproval JobStatus = "awaiting_approval"
	JobRunning          JobStatus = "running"
	JobCompleted        JobStatus = "completed"
	JobFailed           JobStatus = "failed"
	JobCancelled        JobStatus = "cancelled"
)

type DevJob struct {
	ID            string    `json:"jobId"`
	Runner        RunnerID  `json:"runner"`
	RepoRoot      string    `json:"repoRoot"`
	WorkDir       string    `json:"workDir"`
	Branch        string    `json:"branch,omitempty"`
	Mode          string    `json:"mode"` // readonly | plan | edit | pipeline
	Goal          string    `json:"goal"`
	Status        JobStatus `json:"status"`
	PipelineSteps []string  `json:"pipelineSteps,omitempty"`
	PlanText      string    `json:"planText,omitempty"`
	Summary       string    `json:"summary,omitempty"`
	ErrorText     string    `json:"error,omitempty"`
	ChangedFiles  []string  `json:"changedFiles,omitempty"`
	DiffStat      string    `json:"diffStat,omitempty"`
	ApprovalNote  string    `json:"approvalNote,omitempty"`
	CreatedAt     string    `json:"createdAt"`
	UpdatedAt     string    `json:"updatedAt"`

	runnerStatus    RunnerStatus
	cancelFn        context.CancelFunc
	doneCh          chan struct{}
	worktreeUsed    bool
	worktreeCleaned bool
}

const maxRetainedJobs = 200

type BridgeManager struct {
	Repos         *RepoWhitelist
	WorktreeRoot  string
	DefaultRunner string
	RunnerCfg     RunnerConfig
	Callback      *EventCallback
	IDECommand    string
	TaskTimeout   time.Duration

	mu   sync.RWMutex
	jobs map[string]*DevJob
	bgWG sync.WaitGroup
}

func NewBridgeManager(
	repos *RepoWhitelist,
	worktreeRoot string,
	defaultRunner string,
	runnerCfg RunnerConfig,
	callback *EventCallback,
	ideCommand string,
) *BridgeManager {
	if strings.TrimSpace(worktreeRoot) == "" {
		// TECH-DEBT E10: align worktree root naming with Core (.nisoo-worktrees).
		worktreeRoot = filepath.Join(".", ".nisoo-worktrees")
	}
	mgr := &BridgeManager{
		Repos:         repos,
		WorktreeRoot:  worktreeRoot,
		DefaultRunner: defaultRunner,
		RunnerCfg:     runnerCfg,
		Callback:      callback,
		IDECommand:    strings.TrimSpace(ideCommand),
		TaskTimeout:   15 * time.Minute,
		jobs:          map[string]*DevJob{},
	}
	mgr.loadPersistedJobs()
	return mgr
}

func (m *BridgeManager) stateFilePath() string {
	return filepath.Join(m.WorktreeRoot, "jobs-state.json")
}

// loadPersistedJobs restores durable job history after bridge restarts (TECH-DEBT E8),
// marking any previously active in-flight jobs as failed so approval/audit trails are never lost.
func (m *BridgeManager) loadPersistedJobs() {
	raw, err := os.ReadFile(m.stateFilePath())
	if err != nil || len(raw) == 0 {
		return
	}
	var saved []*DevJob
	if err := json.Unmarshal(raw, &saved); err != nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	dirty := false
	for _, job := range saved {
		if job == nil || strings.TrimSpace(job.ID) == "" {
			continue
		}
		if job.Status == JobQueued || job.Status == JobPlanning || job.Status == JobRunning {
			job.Status = JobFailed
			if strings.TrimSpace(job.ErrorText) == "" {
				job.ErrorText = "bridge restarted while job was in progress"
			}
			job.UpdatedAt = now
			dirty = true
		}
		m.jobs[job.ID] = job
	}
	if dirty {
		m.persistJobsLocked()
	}
}

func (m *BridgeManager) persistJobsLocked() {
	if strings.TrimSpace(m.WorktreeRoot) == "" {
		return
	}
	if err := os.MkdirAll(m.WorktreeRoot, 0o755); err != nil {
		return
	}
	list := make([]*DevJob, 0, len(m.jobs))
	for _, job := range m.jobs {
		list = append(list, m.cloneJobLocked(job))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	target := m.stateFilePath()
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, target)
}

func newJobID() string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return "job-" + hex.EncodeToString(buf[:])
}

func (m *BridgeManager) ListRunners() []RunnerStatus {
	return DetectRunners(m.RunnerCfg)
}

func (m *BridgeManager) SubmitTask(ctx context.Context, runnerRaw, repoRaw, goal, modeRaw string) (*DevJob, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, &RunnerError{Code: "invalid_goal", Message: "goal 不能为空"}
	}
	mode := strings.ToLower(strings.TrimSpace(modeRaw))
	if mode == "" {
		mode = "plan"
	}
	if mode != "readonly" && mode != "plan" && mode != "edit" {
		return nil, &RunnerError{Code: "invalid_mode", Message: "mode 仅支持 readonly、plan 或 edit"}
	}
	runnerStatus, err := ResolveRunner(runnerRaw, m.DefaultRunner, m.RunnerCfg)
	if err != nil {
		return nil, err
	}
	repoRoot, err := m.Repos.Resolve(repoRaw)
	if err != nil {
		return nil, &RunnerError{Code: "repo_denied", Message: err.Error()}
	}

	jobID := newJobID()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	workDir := repoRoot
	branch := ""
	worktreeUsed := false
	if mode == "edit" {
		branch = fmt.Sprintf("nisoo-bridge/%s-%s", runnerStatus.ID, jobID)
		wtPath, wtErr := runner.CreateIsolatedWorktree(repoRoot, m.WorktreeRoot, branch, jobID)
		if wtErr != nil {
			return nil, &RunnerError{Code: "worktree_failed", Message: wtErr.Error()}
		}
		workDir = wtPath
		worktreeUsed = true
	}

	jobCtx, cancel := context.WithTimeout(context.Background(), m.TaskTimeout)
	doneCh := make(chan struct{})
	job := &DevJob{
		ID:           jobID,
		Runner:       runnerStatus.ID,
		RepoRoot:     repoRoot,
		WorkDir:      workDir,
		Branch:       branch,
		Mode:         mode,
		Goal:         goal,
		Status:       JobQueued,
		CreatedAt:    now,
		UpdatedAt:    now,
		runnerStatus: runnerStatus,
		cancelFn:     cancel,
		doneCh:       doneCh,
		worktreeUsed: worktreeUsed,
	}

	m.mu.Lock()
	m.jobs[jobID] = job
	m.evictOldJobsLocked()
	m.persistJobsLocked()
	snapshot := m.cloneJobLocked(job)
	m.mu.Unlock()

	m.bgWG.Add(1)
	go m.runInitialPhase(jobCtx, cancel, doneCh, snapshot, runnerStatus, worktreeUsed)
	return snapshot, nil
}

func (m *BridgeManager) runInitialPhase(ctx context.Context, cancel context.CancelFunc, doneCh chan struct{}, snap *DevJob, runnerStatus RunnerStatus, worktreeUsed bool) {
	defer m.bgWG.Done()
	defer close(doneCh)
	defer cancel()

	if !m.updateJobIfActive(snap.ID, func(j *DevJob) {
		if j.Mode == "edit" || j.Mode == "plan" {
			j.Status = JobPlanning
		} else {
			j.Status = JobRunning
		}
	}) {
		return
	}

	phase := "execute"
	prompt := snap.Goal
	switch snap.Mode {
	case "edit":
		phase = "plan"
		prompt = "请先做只读分析并给出简洁的执行计划（不要修改文件）：" + snap.Goal
	case "plan":
		phase = "plan"
	}

	res, err := executeRunnerCommand(ctx, runnerStatus, RunnerExecRequest{
		Runner:  snap.Runner,
		WorkDir: snap.WorkDir,
		Mode:    snap.Mode,
		Phase:   phase,
		Prompt:  prompt,
		JobID:   snap.ID,
	})

	if ctx.Err() == context.Canceled {
		m.updateJob(snap.ID, func(j *DevJob) {
			j.Status = JobCancelled
			j.ErrorText = "task cancelled"
		})
		if worktreeUsed && m.claimWorktreeCleanup(snap.ID) {
			runner.RemoveIsolatedWorktree(snap.RepoRoot, snap.WorkDir, snap.Branch)
		}
		return
	}
	if err != nil {
		updated := m.updateJobIfActive(snap.ID, func(j *DevJob) {
			j.Status = JobFailed
			j.ErrorText = err.Error()
			j.Summary = res.Summary
		})
		if worktreeUsed && m.claimWorktreeCleanup(snap.ID) {
			runner.RemoveIsolatedWorktree(snap.RepoRoot, snap.WorkDir, snap.Branch)
		}
		if updated {
			m.notify(snap.Runner, "任务失败", fmt.Sprintf("[%s] 任务 %s 执行失败：%s", snap.Runner, snap.ID, err.Error()))
		}
		return
	}

	if snap.Mode == "edit" {
		if !m.updateJobIfActive(snap.ID, func(j *DevJob) {
			j.Status = JobAwaitingApproval
			j.PlanText = res.Summary
			j.Summary = res.Summary
		}) {
			return
		}
		latest, _ := m.GetTask(snap.ID)
		m.notifyJobEvent("bridge_approval", "方案待批准", fmt.Sprintf("[%s] 任务 %s（分支 %s）已完成规划，请确认是否批准执行：\n%s", snap.Runner, snap.ID, snap.Branch, res.Summary), latest, true)
		return
	}

	if !m.updateJobIfActive(snap.ID, func(j *DevJob) {
		j.Status = JobCompleted
		j.Summary = res.Summary
		if j.Mode == "plan" {
			j.PlanText = res.Summary
		}
	}) {
		return
	}
	latest, _ := m.GetTask(snap.ID)
	m.notifyJobEvent("job_completed", "任务完成", fmt.Sprintf("[%s] 任务 %s 已完成：\n%s", snap.Runner, snap.ID, res.Summary), latest, false)
}

func (m *BridgeManager) ApproveTask(jobID string, allow bool, note string) (*DevJob, error) {
	m.mu.Lock()
	job, ok := m.jobs[strings.TrimSpace(jobID)]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("job %q not found", jobID)
	}
	if job.Status != JobAwaitingApproval {
		cur := job.Status
		m.mu.Unlock()
		return nil, fmt.Errorf("job %q is in status %s (expected awaiting_approval)", jobID, cur)
	}
	if !allow {
		job.Status = JobCancelled
		job.ApprovalNote = strings.TrimSpace(note)
		job.Summary = "已按主人要求驳回并清理隔离工作树"
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if job.cancelFn != nil {
			job.cancelFn()
		}
		repoRoot, wtPath, branch := job.RepoRoot, job.WorkDir, job.Branch
		shouldClean := job.worktreeUsed && !job.worktreeCleaned
		if shouldClean {
			job.worktreeCleaned = true
		}
		prevDone := job.doneCh
		snapshot := m.cloneJobLocked(job)
		m.mu.Unlock()
		if shouldClean {
			if prevDone != nil {
				<-prevDone
			}
			runner.RemoveIsolatedWorktree(repoRoot, wtPath, branch)
		}
		m.notify(snapshot.Runner, "任务已驳回", fmt.Sprintf("[%s] 任务 %s 已按要求取消。", snapshot.Runner, snapshot.ID))
		return snapshot, nil
	}

	if job.cancelFn != nil {
		job.cancelFn()
	}
	execCtx, cancel := context.WithTimeout(context.Background(), m.TaskTimeout)
	doneCh := make(chan struct{})
	job.cancelFn = cancel
	job.doneCh = doneCh
	job.Status = JobRunning
	job.ApprovalNote = strings.TrimSpace(note)
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	runnerStatus := job.runnerStatus
	snapshot := m.cloneJobLocked(job)
	m.mu.Unlock()

	m.bgWG.Add(1)
	go m.runApprovedEdit(execCtx, cancel, doneCh, snapshot, runnerStatus)
	return snapshot, nil
}

func (m *BridgeManager) runApprovedEdit(ctx context.Context, cancel context.CancelFunc, doneCh chan struct{}, snap *DevJob, runnerStatus RunnerStatus) {
	defer m.bgWG.Done()
	defer close(doneCh)
	defer cancel()

	prompt := snap.Goal
	if snap.ApprovalNote != "" {
		prompt += "\n补充审批意见：" + snap.ApprovalNote
	}
	res, err := executeRunnerCommand(ctx, runnerStatus, RunnerExecRequest{
		Runner:  snap.Runner,
		WorkDir: snap.WorkDir,
		Mode:    "edit",
		Phase:   "execute",
		Prompt:  prompt,
		JobID:   snap.ID,
	})
	if ctx.Err() == context.Canceled {
		m.updateJob(snap.ID, func(j *DevJob) {
			j.Status = JobCancelled
			j.ErrorText = "task cancelled"
		})
		return
	}
	if err != nil {
		if m.updateJobIfActive(snap.ID, func(j *DevJob) {
			j.Status = JobFailed
			j.ErrorText = err.Error()
			j.Summary = res.Summary
		}) {
			m.notify(snap.Runner, "任务执行失败", fmt.Sprintf("[%s] 任务 %s 失败：%s", snap.Runner, snap.ID, err.Error()))
		}
		return
	}
	_, diffStat, changed := runner.CollectGitSummary(snap.WorkDir)
	if !m.updateJobIfActive(snap.ID, func(j *DevJob) {
		j.Status = JobCompleted
		j.Summary = res.Summary
		j.ChangedFiles = changed
		j.DiffStat = diffStat
	}) {
		return
	}
	m.notify(snap.Runner, "代码改动已完成", fmt.Sprintf("[%s] 任务 %s 在分支 %s 完成，改动文件：%v\n%s", snap.Runner, snap.ID, snap.Branch, changed, res.Summary))
}

func (m *BridgeManager) CancelTask(jobID string) (*DevJob, error) {
	m.mu.Lock()
	job, ok := m.jobs[strings.TrimSpace(jobID)]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("job %q not found", jobID)
	}
	if job.cancelFn != nil {
		job.cancelFn()
	}
	shouldClean := false
	var repoRoot, wtPath, branch string
	var doneCh chan struct{}
	if job.Status == JobQueued || job.Status == JobPlanning || job.Status == JobAwaitingApproval || job.Status == JobRunning {
		job.Status = JobCancelled
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if job.worktreeUsed && !job.worktreeCleaned {
			job.worktreeCleaned = true
			shouldClean = true
			repoRoot, wtPath, branch = job.RepoRoot, job.WorkDir, job.Branch
			doneCh = job.doneCh
		}
	}
	snapshot := m.cloneJobLocked(job)
	m.mu.Unlock()

	if shouldClean {
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			if doneCh != nil {
				<-doneCh
			}
			runner.RemoveIsolatedWorktree(repoRoot, wtPath, branch)
		}()
	}
	return snapshot, nil
}

func (m *BridgeManager) Shutdown() {
	m.mu.Lock()
	for _, job := range m.jobs {
		if job.cancelFn != nil {
			job.cancelFn()
		}
	}
	m.mu.Unlock()
	m.bgWG.Wait()
	if m.Callback != nil {
		m.Callback.Close()
	}
}

func (m *BridgeManager) GetTask(jobID string) (*DevJob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	job, ok := m.jobs[strings.TrimSpace(jobID)]
	if !ok {
		return nil, fmt.Errorf("job %q not found", jobID)
	}
	return m.cloneJobLocked(job), nil
}

func (m *BridgeManager) ListTasks() []*DevJob {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*DevJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, m.cloneJobLocked(j))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func (m *BridgeManager) IDEContext(repoRaw, actionRaw, jobID string) (map[string]any, error) {
	action := strings.ToLower(strings.TrimSpace(actionRaw))
	if action == "" {
		action = "status"
	}
	targetDir := ""
	var jobSnapshot *DevJob
	if strings.TrimSpace(jobID) != "" {
		j, err := m.GetTask(jobID)
		if err != nil {
			return nil, err
		}
		jobSnapshot = j
		targetDir = j.WorkDir
	} else {
		root, err := m.Repos.Resolve(repoRaw)
		if err != nil {
			return nil, err
		}
		targetDir = root
	}

	switch action {
	case "status", "diff_summary":
		statusText, diffStat, changed := runner.CollectGitSummary(targetDir)
		out := map[string]any{
			"action":       action,
			"workDir":      targetDir,
			"status":       statusText,
			"diffStat":     diffStat,
			"changedFiles": changed,
		}
		if jobSnapshot != nil {
			out["jobId"] = jobSnapshot.ID
			out["runner"] = jobSnapshot.Runner
			out["branch"] = jobSnapshot.Branch
		}
		return out, nil
	case "open_worktree":
		if m.IDECommand == "" {
			return map[string]any{
				"action":  action,
				"opened":  false,
				"workDir": targetDir,
				"note":    "未配置 --ide-cmd（例如 code 或 antigravity），已返回隔离目录路径供手动打开",
			}, nil
		}
		cmd := exec.Command(m.IDECommand, targetDir)
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("failed to launch IDE command %q: %w", m.IDECommand, err)
		}
		go func() { _ = cmd.Wait() }()
		return map[string]any{
			"action":  action,
			"opened":  true,
			"workDir": targetDir,
			"ideCmd":  m.IDECommand,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q (use status, diff_summary, open_worktree)", action)
	}
}

func (m *BridgeManager) updateJob(jobID string, fn func(*DevJob)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job, ok := m.jobs[jobID]; ok {
		fn(job)
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		m.persistJobsLocked()
	}
}

func (m *BridgeManager) updateJobIfActive(jobID string, fn func(*DevJob)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok || job.Status == JobCancelled {
		return false
	}
	fn(job)
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	m.persistJobsLocked()
	return true
}

func (m *BridgeManager) claimWorktreeCleanup(jobID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok || !job.worktreeUsed || job.worktreeCleaned {
		return false
	}
	job.worktreeCleaned = true
	return true
}

func (m *BridgeManager) evictOldJobsLocked() {
	if len(m.jobs) <= maxRetainedJobs {
		return
	}
	type candidate struct {
		id        string
		createdAt string
	}
	var terminal []candidate
	for id, j := range m.jobs {
		if j.Status == JobCompleted || j.Status == JobFailed || j.Status == JobCancelled {
			terminal = append(terminal, candidate{id: id, createdAt: j.CreatedAt})
		}
	}
	sort.Slice(terminal, func(i, j int) bool { return terminal[i].createdAt < terminal[j].createdAt })
	toRemove := len(m.jobs) - maxRetainedJobs
	for i := 0; i < len(terminal) && toRemove > 0; i++ {
		delete(m.jobs, terminal[i].id)
		toRemove--
	}
}

func (m *BridgeManager) cloneJobLocked(job *DevJob) *DevJob {
	cp := *job
	cp.ChangedFiles = append([]string(nil), job.ChangedFiles...)
	cp.PipelineSteps = append([]string(nil), job.PipelineSteps...)
	cp.cancelFn = nil
	cp.doneCh = nil
	return &cp
}

func (m *BridgeManager) notify(runner RunnerID, title, message string) {
	if m.Callback == nil {
		return
	}
	m.Callback.Enqueue("dev_bridge_"+string(runner), title, message)
}

func (m *BridgeManager) notifyJobEvent(eventType, title, message string, job *DevJob, requiresApproval bool) {
	if m.Callback == nil {
		return
	}
	var data map[string]any
	if job != nil {
		data = map[string]any{
			"jobId":            job.ID,
			"runner":           string(job.Runner),
			"status":           string(job.Status),
			"branch":           job.Branch,
			"changedFiles":     job.ChangedFiles,
			"planSummary":      job.PlanText,
			"requiresApproval": requiresApproval,
		}
	}
	m.Callback.EnqueueWithData(eventType, title, message, data)
}

func mustJSONString(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

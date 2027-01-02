package main

import (
	"context"
	"fmt"
	"nisoo/runner"
	"strings"
	"time"
)

// PipelineStep defines one explicit runner invocation inside a sequential dev pipeline.
// Each step MUST explicitly specify a runner; the bridge never substitutes runners silently.
type PipelineStep struct {
	Runner string `json:"runner"`
	Goal   string `json:"goal"`
	Mode   string `json:"mode,omitempty"` // readonly | plan | edit (no intermediate manual pause unless final)
}

// PipelineRequest starts a multi-engine pipeline sharing an isolated git worktree when needed.
type PipelineRequest struct {
	Repo  string         `json:"repo,omitempty"`
	Steps []PipelineStep `json:"steps"`
}

// SubmitPipeline validates EVERY step's explicit runner upfront before allocating resources.
// Missing or unavailable runners immediately return runner_required / runner_unavailable.
func (m *BridgeManager) SubmitPipeline(req PipelineRequest) (*DevJob, error) {
	if len(req.Steps) == 0 {
		return nil, &RunnerError{Code: "invalid_pipeline", Message: "steps 不能为空，至少需要 1 个步骤"}
	}
	if len(req.Steps) > 6 {
		return nil, &RunnerError{Code: "invalid_pipeline", Message: "pipeline 单次最多支持 6 个步骤"}
	}
	repoRoot, err := m.Repos.Resolve(req.Repo)
	if err != nil {
		return nil, &RunnerError{Code: "repo_denied", Message: err.Error()}
	}

	type resolvedStep struct {
		status RunnerStatus
		goal   string
		mode   string
	}
	resolved := make([]resolvedStep, 0, len(req.Steps))
	needsEdit := false
	for idx, st := range req.Steps {
		goal := strings.TrimSpace(st.Goal)
		if goal == "" {
			return nil, &RunnerError{
				Code:    "invalid_goal",
				Message: fmt.Sprintf("第 %d 步 goal 不能为空", idx+1),
			}
		}
		mode := strings.ToLower(strings.TrimSpace(st.Mode))
		if mode == "" {
			mode = "readonly"
		}
		if mode != "readonly" && mode != "plan" && mode != "edit" {
			return nil, &RunnerError{
				Code:    "invalid_mode",
				Message: fmt.Sprintf("第 %d 步 mode 无效（仅支持 readonly/plan/edit）", idx+1),
			}
		}
		if mode == "edit" {
			needsEdit = true
		}
		runnerSt, rErr := ResolveRunner(st.Runner, "", m.RunnerCfg)
		if rErr != nil {
			var typed *RunnerError
			if asRunnerErr(rErr, &typed) {
				return nil, &RunnerError{
					Code:    typed.Code,
					Message: fmt.Sprintf("第 %d 步引擎校验失败：%s", idx+1, typed.Message),
					Detail:  typed.Detail,
				}
			}
			return nil, rErr
		}
		resolved = append(resolved, resolvedStep{status: runnerSt, goal: goal, mode: mode})
	}

	jobID := newJobID()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	workDir := repoRoot
	branch := ""
	worktreeUsed := false
	if needsEdit {
		branch = fmt.Sprintf("nisoo-bridge/pipeline-%s", jobID)
		wtPath, wtErr := runner.CreateIsolatedWorktree(repoRoot, m.WorktreeRoot, branch, jobID)
		if wtErr != nil {
			return nil, &RunnerError{Code: "worktree_failed", Message: wtErr.Error()}
		}
		workDir = wtPath
		worktreeUsed = true
	}

	stepNames := make([]string, len(resolved))
	stepGoals := make([]string, len(resolved))
	for i, rs := range resolved {
		stepNames[i] = string(rs.status.ID)
		stepGoals[i] = fmt.Sprintf("[%s/%s] %s", rs.status.ID, rs.mode, rs.goal)
	}

	jobCtx, cancel := context.WithTimeout(context.Background(), m.TaskTimeout*time.Duration(len(resolved)))
	doneCh := make(chan struct{})
	job := &DevJob{
		ID:            jobID,
		Runner:        RunnerID("pipeline:" + strings.Join(stepNames, "->")),
		RepoRoot:      repoRoot,
		WorkDir:       workDir,
		Branch:        branch,
		Mode:          "pipeline",
		Goal:          strings.Join(stepGoals, " | "),
		Status:        JobQueued,
		PipelineSteps: stepNames,
		CreatedAt:     now,
		UpdatedAt:     now,
		cancelFn:      cancel,
		doneCh:        doneCh,
		worktreeUsed:  worktreeUsed,
	}

	m.mu.Lock()
	m.jobs[jobID] = job
	m.evictOldJobsLocked()
	m.persistJobsLocked()
	snapshot := m.cloneJobLocked(job)
	m.mu.Unlock()

	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		defer close(doneCh)
		defer cancel()

		var reports []string
		prevSummary := ""
		if !m.updateJobIfActive(snapshot.ID, func(j *DevJob) {
			j.Status = JobRunning
		}) {
			return
		}
		for idx, st := range resolved {
			prompt := st.goal
			if prevSummary != "" {
				prompt = fmt.Sprintf("%s\n\n上一步（%s）输出摘要：\n%s", st.goal, resolved[idx-1].status.ID, prevSummary)
			}
			phase := "execute"
			if st.mode == "plan" {
				phase = "plan"
			}
			res, execErr := executeRunnerCommand(jobCtx, st.status, RunnerExecRequest{
				Runner:  st.status.ID,
				WorkDir: snapshot.WorkDir,
				Mode:    st.mode,
				Phase:   phase,
				Prompt:  prompt,
				JobID:   fmt.Sprintf("%s-s%d", snapshot.ID, idx+1),
			})
			if jobCtx.Err() == context.Canceled {
				m.updateJob(snapshot.ID, func(j *DevJob) {
					j.Status = JobCancelled
					j.ErrorText = "pipeline cancelled"
				})
				if worktreeUsed && m.claimWorktreeCleanup(snapshot.ID) {
					runner.RemoveIsolatedWorktree(snapshot.RepoRoot, snapshot.WorkDir, snapshot.Branch)
				}
				return
			}
			if execErr != nil {
				updated := m.updateJobIfActive(snapshot.ID, func(j *DevJob) {
					j.Status = JobFailed
					j.ErrorText = fmt.Sprintf("step %d (%s) failed: %v", idx+1, st.status.ID, execErr)
					j.Summary = strings.Join(reports, "\n\n")
				})
				if worktreeUsed && m.claimWorktreeCleanup(snapshot.ID) {
					runner.RemoveIsolatedWorktree(snapshot.RepoRoot, snapshot.WorkDir, snapshot.Branch)
				}
				if updated {
					latest, _ := m.GetTask(snapshot.ID)
					m.notifyJobEvent("dev_bridge_failed", fmt.Sprintf("接力链第 %d 步失败", idx+1), execErr.Error(), latest, false)
				}
				return
			}
			prevSummary = res.Summary
			reports = append(reports, fmt.Sprintf("### Step %d · %s (%s)\n%s", idx+1, st.status.ID, st.mode, res.Summary))
		}
		_, diffStat, changed := runner.CollectGitSummary(snapshot.WorkDir)
		joined := strings.Join(reports, "\n\n")
		if !m.updateJobIfActive(snapshot.ID, func(j *DevJob) {
			j.Status = JobCompleted
			j.Summary = joined
			j.ChangedFiles = changed
			j.DiffStat = diffStat
		}) {
			return
		}
		latest, _ := m.GetTask(snapshot.ID)
		m.notifyJobEvent("job_completed", "多引擎接力链已完成", fmt.Sprintf("任务 %s（%s）全部 %d 步已完成。\n%s", snapshot.ID, strings.Join(stepNames, " → "), len(resolved), joined), latest, false)
	}()

	return snapshot, nil
}

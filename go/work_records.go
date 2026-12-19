package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"nisoo/runner"
	"regexp"
	"strings"
	"time"
)

var workIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,80}$`)

// Manual checkpoints share durable job identity and history. They are never
// queued by the scheduler, including after a restart or a lost HTTP response.
const workTransport = "nisoo-workspace"

type workRecord struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Goal     string `json:"goal"`
	Status   string `json:"status"`
	Updated  string `json:"updated"`
	workContent
}
type workContent struct {
	DSH                 []workAssistantTurn `json:"dsh,omitempty"`
	Codex               []workAssistantTurn `json:"codex,omitempty"`
	Plan                *workPlan           `json:"plan,omitempty"`
	Receipts            []workPlan          `json:"receipts,omitempty"`
	Project             string              `json:"project"`
	Source              string              `json:"source,omitempty"`
	Result              string              `json:"result,omitempty"`
	Next                string              `json:"next,omitempty"`
	Rule                string              `json:"rule,omitempty"`
	RuleConfirmed       bool                `json:"ruleConfirmed"`
	Holder              string              `json:"holder"`
	StewardPersonaID    string              `json:"stewardPersonaId,omitempty"`
	Subtasks            []workSubtask       `json:"subtasks,omitempty"`
	SwarmMode           string              `json:"swarmMode,omitempty"` // single | parallel_verify | sequential_relay | independent_review
	SwarmReason         string              `json:"swarmReason,omitempty"`
	TaskBudgetLimitUSD  float64             `json:"taskBudgetLimitUsd,omitempty"`
	TaskBudgetReserved  float64             `json:"taskBudgetReservedUsd,omitempty"`
	TaskBudgetSpentUSD  float64             `json:"taskBudgetSpentUsd,omitempty"`
	MissingSources      []string            `json:"missingSources,omitempty"`
	SubmitLeaseHolder   string              `json:"submitLeaseHolder,omitempty"`
	QuarantinedReceipts []swarmReceiptNote  `json:"quarantinedReceipts,omitempty"`
	Offer               *workOffer          `json:"offer,omitempty"`
	Files               []workFile          `json:"files,omitempty"`
}
type workSubtask struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Holder           string   `json:"holder"`
	DependsOn        []string `json:"dependsOn,omitempty"`
	InputRevision    int      `json:"inputRevision"`
	TargetPath       string   `json:"targetPath,omitempty"`
	AuthorizedScopes []string `json:"authorizedScopes,omitempty"`
	EstimatedUSD     float64  `json:"estimatedUsd,omitempty"`
	ReservedUSD      float64  `json:"reservedUsd,omitempty"`
	SpentUSD         float64  `json:"spentUsd,omitempty"`
	MissingSource    string   `json:"missingSource,omitempty"`
	HandoffHistory   []string `json:"handoffHistory,omitempty"`
	Status           string   `json:"status"` // pending | running | done | failed | cancelled | paused_budget | paused_permission | unknown_manual
	Result           string   `json:"result,omitempty"`
	UpdatedAt        string   `json:"updatedAt,omitempty"`
}
type workFile struct {
	Path    string `json:"path"`
	Digest  string `json:"sha256"`
	Checked string `json:"checked"`
}
type workOffer struct {
	Target        string    `json:"target"`
	Expires       time.Time `json:"expires"`
	IncludeResult bool      `json:"includeResult"`
}
type workEdit struct {
	DSH              *runner.LocalProvider `json:"dsh"`
	ProviderRevision int                   `json:"providerRevision"`
	Question         string                `json:"question"`
	Codex            *runner.LocalProvider `json:"codex"`
	NewThread        bool                  `json:"newThread"`
	ID               string                `json:"id"`
	Revision         int                   `json:"revision"`
	Action           string                `json:"action"`
	Goal             string                `json:"goal"`
	Project          string                `json:"project"`
	Source           string                `json:"source"`
	Result           string                `json:"result"`
	Next             string                `json:"next"`
	Rule             string                `json:"rule"`
	Target           string                `json:"target"`
	IncludeResult    bool                  `json:"includeResult"`
	Paths            []string              `json:"paths"`
	StewardPersonaID string                `json:"stewardPersonaId"`
	Subtask          *workSubtask          `json:"subtask"`
	Swarm            *swarmActionRequest   `json:"swarm"`
}

func workConflict() error {
	return &coreAPIError{status: 409, code: "revision_conflict", message: "事务已更新，请比较两个版本后再保存。"}
}
func (a *AgentRuntime) readWork(ctx context.Context, id string) ([]workRecord, error) {
	query := `SELECT j.id,j.goal_cipher,j.status,j.updated_at,c.revision,c.body_cipher
 FROM durable_jobs j JOIN durable_job_checkpoints c ON j.id=c.job_id
 WHERE j.owner_id='admin' AND j.workspace_id='default' AND j.source_transport=? AND (?='' OR j.id=?)
 ORDER BY j.updated_at DESC,j.id`
	if id == "" {
		query += " LIMIT 200"
	}
	rows, err := a.durableJobsReadDatabase().QueryContext(ctx, query, workTransport, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []workRecord{}
	for rows.Next() {
		var v workRecord
		var goal, body []byte
		if err = rows.Scan(&v.ID, &goal, &v.Status, &v.Updated, &v.Revision, &body); err != nil {
			return nil, err
		}
		plain, err := a.decrypt(goal)
		if err != nil {
			if id == "" {
				continue
			}
			return nil, err
		}
		v.Goal = string(plain)
		data, err := a.decrypt(body)
		if err != nil {
			if id == "" {
				continue
			}
			return nil, err
		}
		if err = json.Unmarshal(data, &v.workContent); err != nil {
			if id == "" {
				continue
			}
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) handleWorkRecords(w http.ResponseWriter, r *http.Request) error {
	if a.aead == nil {
		return &coreAPIError{status: 503, code: "work_unavailable", message: "本机加密存储尚未就绪。"}
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if r.Method == http.MethodGet {
		id := r.URL.Query().Get("id")
		if r.URL.Query().Get("view") == "progress" {
			return a.workProgress(ctx, w, id)
		}
		items, err := a.readWork(ctx, id)
		if err != nil {
			return err
		}
		mgmtWriteData(w, 200, items)
		return nil
	}
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var edit workEdit
	if _, err := decodeCoreObject(r, coreFieldSet("id", "revision", "action", "goal", "project", "source", "result", "next", "rule", "target", "includeResult", "paths", "question", "codex", "dsh", "newThread", "providerRevision", "stewardPersonaId", "subtask", "swarm"), "work", &edit); err != nil {
		return err
	}
	if !workIDPattern.MatchString(edit.ID) {
		return coreInvalid("事务编号无效")
	}
	if edit.Action == "codex_stop" || edit.Action == "assistant_stop" {
		return a.stopWorkAssistant(w, r, edit)
	}
	for _, s := range []string{edit.Result, edit.Goal, edit.Next, edit.Rule, edit.Project, edit.Source} {
		if len([]rune(s)) > 8000 {
			return coreInvalid("单项内容最多 8000 字")
		}
	}
	if len([]rune(edit.Project)) > 80 || len(edit.Source) > 180 {
		return coreInvalid("项目或来源过长")
	}
	// An approval commits its checkpoint before touching disk. Do not let a
	// second client finalize that interim state while the writer is active.
	switch edit.Action {
	case "approve", "reconcile", "abandon", "codex_abandon", "dsh_abandon":
		if _, busy := a.workFileActions.LoadOrStore(edit.ID, struct{}{}); busy {
			return workConflict()
		}
		defer a.workFileActions.Delete(edit.ID)
	}
	current, err := a.readWork(ctx, edit.ID)
	if err != nil {
		return err
	}
	var v workRecord
	var pendingUsage *pendingWorkUsageEvent
	if len(current) == 0 {
		if edit.Action != "create" || edit.Revision != 0 {
			return mgmtNotFound("work")
		}
		v = workRecord{ID: edit.ID, Goal: strings.TrimSpace(edit.Goal), Status: durableJobCheckpointed, workContent: workContent{Project: strings.TrimSpace(edit.Project), Source: edit.Source, Holder: "manual", StewardPersonaID: strings.TrimSpace(edit.StewardPersonaID)}}
		if v.Goal == "" || v.Project == "" {
			return coreInvalid("请填写项目和目标")
		}
	} else {
		v = current[0]
		if edit.Action == "create" && v.Goal == strings.TrimSpace(edit.Goal) && v.Project == strings.TrimSpace(edit.Project) && v.Source == edit.Source {
			mgmtWriteData(w, 200, v)
			return nil
		}
		if edit.Revision != v.Revision || edit.Action == "create" {
			return workConflict()
		}
		if edit.Action == "codex_request" || edit.Action == "dsh_request" {
			return a.askWorkAssistant(w, r, v, edit)
		}
		pendingUsage, err = a.editWorkWithContext(ctx, &v, edit)
		if err != nil {
			return err
		}
	}
	previous := ""
	if len(current) > 0 {
		previous = current[0].Status
	}
	v.Revision++
	v.Updated = mgmtNow()
	if err = a.persistWorkWithUsage(ctx, v, previous, edit.Action, pendingUsage); err != nil {
		return err
	}
	if edit.Action == "approve" || edit.Action == "reconcile" {
		if err = a.settleWorkFile(ctx, &v, edit.Action == "approve"); err != nil {
			return err
		}
	}
	mgmtWriteData(w, 200, v)
	return nil
}

func (a *AgentRuntime) editWork(v *workRecord, e workEdit) error {
	_, err := a.editWorkWithContext(context.Background(), v, e)
	return err
}

func (a *AgentRuntime) editWorkWithContext(ctx context.Context, v *workRecord, e workEdit) (*pendingWorkUsageEvent, error) {
	if agent, last := v.pendingAssistant(); last != nil {
		if e.Action != agent+"_abandon" {
			return nil, workConflict()
		}
		last.State = "unknown"
		return nil, nil
	}
	if p := v.Plan; p != nil {
		switch p.State {
		case "proposed":
			if e.Action == "reject" {
				p.State = "rejected"
				return nil, nil
			}
			if e.Action != "approve" || !time.Now().Before(p.Expires) {
				return nil, coreInvalid("计划待确认或已过期，请先取消或重新预览")
			}
			p.State = "unknown"
			v.Status = durableJobWaitingExternal
			return nil, nil
		case "unknown":
			if e.Action == "reconcile" {
				return nil, nil
			}
			if e.Action == "abandon" {
				p.State = "unverified"
				v.Status = durableJobCheckpointed
				return nil, nil
			}
			return nil, coreInvalid("请先核实文件，系统不会重新写入")
		default:
			v.Receipts = append(v.Receipts, *p)
			v.Plan = nil
		}
	}
	if v.Offer != nil {
		switch e.Action {
		case "accept":
			if !time.Now().Before(v.Offer.Expires) || e.Target != v.Offer.Target {
				return nil, coreInvalid("交接已过期或接收方不一致，请先核实。")
			}
			v.Holder = e.Target
		case "decline": // manual confirmation that the recipient did not act
		default:
			return nil, coreInvalid("交接中，先确认接手或核实对方未执行。")
		}
		v.Status = durableJobCheckpointed
		v.Offer = nil
		return nil, nil
	}
	if v.Status == durableJobSucceeded && e.Action != "reopen" && e.Action != "rule" && e.Action != "withdraw" && e.Action != "swarm_late_receipt" {
		return nil, coreInvalid("事务已完成，请先续办。")
	}
	if handled, usage, err := a.editWorkSwarm(ctx, v, e); handled {
		return usage, err
	}
	switch e.Action {
	case "plan":
		return nil, a.planWork(v)
	case "save":
		v.Result = strings.TrimSpace(e.Result)
		v.Next = strings.TrimSpace(e.Next)
		if v.Rule != strings.TrimSpace(e.Rule) {
			v.Rule = strings.TrimSpace(e.Rule)
			v.RuleConfirmed = false
		}
	case "rule":
		if v.Rule == "" {
			return nil, coreInvalid("请先保存经验候选")
		}
		v.RuleConfirmed = true
	case "withdraw":
		v.Rule = ""
		v.RuleConfirmed = false
	case "finish":
		if v.Result == "" && len(v.Files) == 0 {
			return nil, coreInvalid("请先登记成果")
		}
		for i := range v.Subtasks {
			if v.Subtasks[i].Status == "pending" || v.Subtasks[i].Status == "running" {
				v.Subtasks[i].Status = "cancelled"
				v.Subtasks[i].ReservedUSD = 0
				v.Subtasks[i].UpdatedAt = mgmtNow()
			}
		}
		v.TaskBudgetReserved = 0
		v.Status = durableJobSucceeded
	case "assign_steward":
		v.StewardPersonaID = strings.TrimSpace(e.StewardPersonaID)
	case "subtask_upsert":
		if e.Subtask == nil || strings.TrimSpace(e.Subtask.Title) == "" {
			return nil, coreInvalid("请填写子任务标题")
		}
		st := *e.Subtask
		st.Title = truncateRunes(strings.TrimSpace(st.Title), 120)
		st.TargetPath = strings.TrimSpace(st.TargetPath)
		st.Result = truncateRunes(strings.TrimSpace(st.Result), 2000)
		if sensitiveWorkText(st.Title + "\n" + st.Result) {
			return nil, coreInvalid("子任务内容不得包含明文凭据")
		}
		if st.Holder == "" {
			st.Holder = v.Holder
		}
		switch st.Status {
		case "", "pending", "running", "done", "failed", "cancelled":
			if st.Status == "" {
				st.Status = "pending"
			}
		default:
			return nil, coreInvalid("子任务状态无效")
		}
		if st.ID == "" {
			id, err := randomID("sub")
			if err != nil {
				return nil, err
			}
			st.ID = id
		}
		st.InputRevision = v.Revision
		st.UpdatedAt = mgmtNow()
		idx := -1
		runningCount := 0
		for i, cur := range v.Subtasks {
			if cur.ID == st.ID {
				idx = i
				continue
			}
			if cur.Status == "running" {
				runningCount++
				if st.Status == "running" && st.TargetPath != "" && cur.TargetPath == st.TargetPath {
					return nil, coreInvalid("同一目标文件已有运行中子任务，请串行等待后再启动。")
				}
			}
		}
		if st.Status == "running" && runningCount >= 2 {
			return nil, coreInvalid("单条事务最多同时运行 2 个并发子任务，请等待现有子任务完成。")
		}
		if idx >= 0 {
			v.Subtasks[idx] = st
		} else {
			if len(v.Subtasks) >= 12 {
				return nil, coreInvalid("单条事务子任务数量已达上限（12）")
			}
			v.Subtasks = append(v.Subtasks, st)
		}
	case "reopen":
		if v.Status != durableJobSucceeded {
			return nil, coreInvalid("仅完成后可续办")
		}
		v.Status = durableJobCheckpointed
	case "offer":
		if e.Target == v.Holder || (e.Target != "codex" && e.Target != "dsh" && e.Target != "manual") {
			return nil, coreInvalid("请选择另一位接收方")
		}
		if v.Next == "" {
			return nil, coreInvalid("请先保存下一步")
		}
		if sensitiveWorkText(v.Goal+"\n"+v.Next) || e.IncludeResult && sensitiveWorkText(v.Result) {
			return nil, coreInvalid("交接内容可能包含凭据，请移除敏感信息。")
		}
		v.Offer = &workOffer{Target: e.Target, Expires: time.Now().UTC().Add(24 * time.Hour), IncludeResult: e.IncludeResult}
		v.Status = durableJobWaitingExternal
	case "verify":
		if len(e.Paths) < 1 || len(e.Paths) > 2 {
			return nil, coreInvalid("每次可核对一到两份资料")
		}
		eng, _, err := a.personalSpaceEngineAndConfig()
		if err != nil {
			return nil, err
		}
		type check struct {
			file workFile
			ok   bool
		}
		ch := make(chan check, len(e.Paths))
		for _, path := range e.Paths {
			go func() {
				note, err := eng.ReadNote(path, false)
				if err != nil {
					ch <- check{}
					return
				}
				ch <- check{workFile{Path: note.Path, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(note.Content))), Checked: mgmtNow()}, true}
			}()
		}
		files := []workFile{}
		for range e.Paths {
			c := <-ch
			if !c.ok {
				return nil, coreInvalid("资料无法读取或仅限本人，原记录已保留。")
			}
			files = append(files, c.file)
		}
		if len(files) == 2 && files[0].Path == files[1].Path {
			return nil, coreInvalid("请勿重复选择同一资料")
		}
		if len(files) == 2 && files[0].Path > files[1].Path {
			files[0], files[1] = files[1], files[0]
		}
		v.Files = files
	default:
		return nil, coreInvalid("不支持的事务操作")
	}
	return nil, nil
}
func sensitiveWorkText(s string) bool {
	if containsSensitiveMemory(s) {
		return true
	}
	for _, field := range strings.Fields(s) {
		if looksLikeProSyncSecretValue(field) {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) persistWork(ctx context.Context, v workRecord, previous, action string) error {
	return a.persistWorkWithUsage(ctx, v, previous, action, nil)
}

func (a *AgentRuntime) persistWorkWithUsage(ctx context.Context, v workRecord, previous, action string, usage *pendingWorkUsageEvent) error {
	data, err := json.Marshal(v.workContent)
	if err != nil {
		return err
	}
	body, err := a.encrypt(data)
	if err != nil {
		return err
	}
	if usage != nil && a.configStore != nil && a.configStore.db != nil {
		if err = ensureProviderUsageTable(a.configStore.db); err != nil {
			return err
		}
	}
	workDB := a.durableJobsDatabase()
	tx, err := workDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	label := map[string]string{durableJobWaitingExternal: "等待人工确认交接", durableJobCheckpointed: "等待人工续办", durableJobSucceeded: "已确认完成"}[v.Status]
	if v.Plan != nil && v.Plan.State == "proposed" {
		label = "等待批准写入个人空间"
	}
	if v.Plan != nil && v.Plan.State == "unknown" {
		label = "待核实写入结果"
	}
	if agent, last := v.pendingAssistant(); last != nil {
		label = "等待 Codex 回执"
		if agent == "dsh" {
			label = "等待 DSH 回执"
		}
	}
	if action == "create" {
		goal, err := a.encrypt([]byte(v.Goal))
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO durable_jobs(id,owner_id,workspace_id,source_transport,goal_cipher,status,next_action,created_at,updated_at) VALUES (?,'admin','default',?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, v.ID, workTransport, goal, v.Status, label, v.Updated, v.Updated)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return workConflict()
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO durable_job_checkpoints(job_id,revision,body_cipher) VALUES(?,?,?)`, v.ID, v.Revision, body); err != nil {
			return err
		}
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE durable_job_checkpoints SET revision=?,body_cipher=? WHERE job_id=? AND revision=?`, v.Revision, body, v.ID, v.Revision-1)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return workConflict()
		}
		res, err = tx.ExecContext(ctx, `UPDATE durable_jobs SET status=?,next_action=?,updated_at=?,finished_at=CASE WHEN ?='succeeded' THEN COALESCE(finished_at,?) ELSE NULL END WHERE id=? AND status=? AND source_transport=?`, v.Status, label, v.Updated, v.Status, v.Updated, v.ID, previous, workTransport)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return workConflict()
		}
	}
	meta := map[string]any{"revision": v.Revision, "holder": v.Holder}
	if v.Offer != nil {
		meta["target"] = v.Offer.Target
		meta["expires"] = v.Offer.Expires
	}
	if err = a.appendDurableJobEvent(ctx, tx, v.ID, "work_"+action, previous, v.Status, "", label, "admin", meta); err != nil {
		return err
	}
	// Commit swarm usage billing atomically inside the same SQLite transaction so
	// 409 revision conflicts never ghost-bill.
	sameUsageDB := usage != nil && a.configStore != nil && a.configStore.db != nil && a.configStore.db == workDB
	if sameUsageDB {
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO model_usage_events(
				id, run_id, endpoint_id, provider, model,
				prompt_tokens, completion_tokens, total_tokens,
				estimated_cost, source, created_at,
				usage_source, project_id, task_id
			) VALUES(?, '', ?, ?, ?, 0, 0, 0, ?, ?, ?, ?, ?, ?)`,
			usage.ID, usage.EndpointID, usage.Provider, usage.Model,
			usage.EstimatedCost, usage.Source, usage.CreatedAt,
			usage.UsageSource, usage.ProjectID, usage.TaskID,
		); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if usage != nil && !sameUsageDB && a.configStore != nil && a.configStore.db != nil {
		if _, err = a.configStore.db.ExecContext(ctx, `
			INSERT INTO model_usage_events(
				id, run_id, endpoint_id, provider, model,
				prompt_tokens, completion_tokens, total_tokens,
				estimated_cost, source, created_at,
				usage_source, project_id, task_id
			) VALUES(?, '', ?, ?, ?, 0, 0, 0, ?, ?, ?, ?, ?, ?)`,
			usage.ID, usage.EndpointID, usage.Provider, usage.Model,
			usage.EstimatedCost, usage.Source, usage.CreatedAt,
			usage.UsageSource, usage.ProjectID, usage.TaskID,
		); err != nil {
			return err
		}
	}
	return nil
}

// Progress is an admin-only projection. No message content, attachment paths,
// work result, private note or approval token enters the conversation history.
func (a *AgentRuntime) workProgress(ctx context.Context, w http.ResponseWriter, id string) error {
	if id == "" {
		return coreInvalid("请选择一项事务")
	}
	items, err := a.readWork(ctx, id)
	if err != nil {
		return err
	}
	if len(items) != 1 {
		return mgmtNotFound("work")
	}
	v := items[0]
	rows, err := a.durableJobsDatabase().QueryContext(ctx, `SELECT id,event_type,created_at FROM durable_job_events WHERE job_id=? AND event_type GLOB 'work_*' AND json_extract(payload_json,'$.revision')<=? ORDER BY id DESC LIMIT 12`, id, v.Revision)
	if err != nil {
		return err
	}
	defer rows.Close()
	type event struct {
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
		At   string `json:"at"`
	}
	events := []event{}
	for rows.Next() {
		var ev event
		if err = rows.Scan(&ev.ID, &ev.Kind, &ev.At); err != nil {
			return err
		}
		events = append(events, ev)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	state := v.Status
	if agent, last := v.pendingAssistant(); last != nil {
		state = agent + "_pending"
	}
	if v.Plan != nil {
		state = v.Plan.State
		if state == "proposed" && !time.Now().Before(v.Plan.Expires) {
			state = "expired"
		}
	} else if v.Offer != nil {
		state = "handoff"
		if !time.Now().Before(v.Offer.Expires) {
			state = "expired"
		}
	}
	mgmtWriteData(w, 200, map[string]any{"revision": v.Revision, "goal": v.Goal, "state": state, "events": events})
	return nil
}

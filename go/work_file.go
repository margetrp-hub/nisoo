package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"erdai-agent-core/internal/workbench"
)

// A plan is part of the encrypted checkpoint. Only the revision winner can
// create a file. Recovery is observational: never replay a write on startup.
type workPlan struct {
	Path     string    `json:"path"`
	Root     string    `json:"root"`
	Digest   string    `json:"sha256"`
	Expires  time.Time `json:"expires"`
	State    string    `json:"state"`
	Revision int       `json:"revision"`
}

func workMarkdown(v workRecord) []byte {
	return []byte("---\nprivacy: local_only\n---\n\n# " + v.Goal + "\n\n## 成果\n\n" + v.Result + "\n\n## 下一步\n\n" + v.Next + "\n")
}
func (a *AgentRuntime) planWork(v *workRecord) error {
	if v.Result == "" || v.Holder != "manual" || sensitiveWorkText(v.Goal+"\n"+v.Result+"\n"+v.Next) {
		return coreInvalid("请由本人接手并确认成果不包含凭据")
	}
	cfg, err := a.configStore.loadPersonalSpaceConfig(a.defaultPersonalSpaceDir())
	if err != nil {
		return err
	}
	root, err := filepath.Abs(cfg.ResolvedDir)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("nisoo-%x-v%d.md", sha256.Sum256([]byte(v.ID)), v.Revision)
	_, rel, err := workbench.SafeResolveWriteNotePath(root, "notes", id)
	if err != nil {
		return err
	}
	v.Plan = &workPlan{Root: root, Path: rel, State: "proposed", Revision: v.Revision, Digest: fmt.Sprintf("%x", sha256.Sum256(workMarkdown(*v))), Expires: time.Now().UTC().Add(10 * time.Minute)}
	return nil
}
func (a *AgentRuntime) inspectWorkFile(v workRecord, write bool) string {
	p := v.Plan
	cfg, err := a.configStore.loadPersonalSpaceConfig(a.defaultPersonalSpaceDir())
	if err != nil {
		return "unknown"
	}
	dir, err := filepath.Abs(cfg.ResolvedDir)
	if err != nil || dir != p.Root {
		return "unknown"
	}
	data := workMarkdown(v)
	if fmt.Sprintf("%x", sha256.Sum256(data)) != p.Digest {
		return "unknown"
	}
	if write {
		if !time.Now().Before(p.Expires) {
			return "expired"
		}
		if err = os.MkdirAll(dir, 0700); err != nil {
			return "failed"
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "unknown"
	}
	defer root.Close()
	if write {
		if err = root.Mkdir("notes", 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "failed"
		}
		f, err := root.OpenFile(p.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, os.ErrExist) {
			return "occupied"
		}
		if err != nil {
			return "failed"
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return "unknown"
		}
		a.workbenchMu.Lock()
		if a.workbenchEng != nil {
			a.workbenchEng.Invalidate()
		}
		a.workbenchMu.Unlock()
	}
	f, err := root.Open(p.Path)
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
		return "unknown"
	}
	body, err := io.ReadAll(io.LimitReader(f, int64(len(data)+1)))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(body)) != p.Digest {
		return "unknown"
	}
	return "verified"
}
func (a *AgentRuntime) settleWorkFile(ctx context.Context, v *workRecord, write bool) error {
	v.Plan.State = a.inspectWorkFile(*v, write)
	if v.Plan.State != "unknown" {
		v.Status = durableJobCheckpointed
	}
	v.Revision++
	v.Updated = mgmtNow()
	return a.persistWork(ctx, *v, durableJobWaitingExternal, "receipt_"+v.Plan.State)
}

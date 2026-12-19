package runner

import (
	"context"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

// Both legacy jobs and native protocol probes use the same cancellation and window policy.
func command(ctx context.Context, path, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	configureWindow(cmd)
	return cmd
}

type Result struct {
	Summary, Stdout, Stderr string
	ExitCode                int
}

func Run(ctx context.Context, path, dir string, args ...string) (Result, error) {
	cmd := command(ctx, path, dir, args...)
	out, diagnostic := newPreview(4000), newPreview(2000)
	cmd.Stdout, cmd.Stderr = out, diagnostic
	err := cmd.Run()
	res := Result{Stdout: out.String(), Stderr: diagnostic.String(), ExitCode: -1}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	res.Summary = res.Stdout
	if res.Summary == "" {
		res.Summary = res.Stderr
	} else if err != nil && res.Stderr != "" {
		res.Summary += "\n[stderr]\n" + res.Stderr
	}
	return res, err
}

// Stage the current terminal line separately so a carriage return can replace
// a progress frame even when the overall preview has already wrapped.
type preview struct {
	output, line window
	cr           bool
}

type window struct {
	head, tail []byte
	next       int
	omitted    bool
}

func newPreview(limit int) *preview {
	newWindow := func() window { return window{head: make([]byte, 0, limit/3), tail: make([]byte, 0, limit-limit/3)} }
	return &preview{output: newWindow(), line: newWindow()}
}

func (w *window) push(c byte) {
	if len(w.head) < cap(w.head) {
		w.head = append(w.head, c)
		return
	}
	if len(w.tail) < cap(w.tail) {
		w.tail = append(w.tail, c)
		return
	}
	w.omitted = true
	w.tail[w.next] = c
	w.next = (w.next + 1) % len(w.tail)
}

func (p *preview) flush() {
	w := &p.line
	for _, data := range [][]byte{w.head, w.tail[w.next:], w.tail[:w.next]} {
		for _, c := range data {
			p.output.push(c)
		}
	}
	p.output.omitted = p.output.omitted || w.omitted
	w.reset()
}

func (w *window) reset() {
	w.head, w.tail = w.head[:0], w.tail[:0]
	w.next, w.omitted = 0, false
}

func (p *preview) Write(data []byte) (int, error) {
	for _, c := range data {
		if p.cr && c != '\n' {
			p.line.reset()
		}
		p.cr = c == '\r'
		if p.cr {
			continue
		}
		p.line.push(c)
		if c == '\n' {
			p.flush()
		}
	}
	return len(data), nil
}

// String finalizes the last line after the subprocess exits.
func (preview *preview) String() string {
	preview.flush()
	p := &preview.output

	if !p.omitted {
		return strings.TrimSpace(strings.ToValidUTF8(string(p.head)+string(p.tail), "�"))
	}
	h, t := p.head, append(append([]byte(nil), p.tail[p.next:]...), p.tail[:p.next]...)
	for i := 0; i < 3 && len(h) > 0; i++ {
		r, size := utf8.DecodeLastRune(h)
		if r != utf8.RuneError || size != 1 {
			break
		}
		h = h[:len(h)-1]
	}
	for len(t) > 0 && !utf8.RuneStart(t[0]) {
		t = t[1:]
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(h)+"\n… [中间输出已省略] …\n"+string(t), "�"))
}

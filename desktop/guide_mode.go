package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// DesktopAssistMode governs desktop companion collaboration risk levels.
// Nisoo v1.5 intentionally exposes only non-actuating modes ("off", "dry_run", "guide")
// and hard-refuses OS mouse/keyboard synthesis ("drive").
type DesktopAssistMode string

const (
	AssistModeOff    DesktopAssistMode = "off"
	AssistModeDryRun DesktopAssistMode = "dry_run"
	AssistModeGuide  DesktopAssistMode = "guide"

	maxGuideAnnotations = 16
)

var (
	ErrUnsupportedAssistMode  = errors.New("unsupported_assist_mode: 当前桌面端仅开放 off / dry_run / guide（只读引导），禁止启用 drive 键鼠接管")
	ErrGuideModeActionRefused = errors.New("guide_mode_action_refused: 当前处于非操控模式，已硬拒绝一切键鼠模拟与窗口操控命令")
)

// GuideAnnotation represents a single read-only screen callout drawn over the desktop
// in Guide mode (highlight box, circle, arrow, or floating step label).
type GuideAnnotation struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"` // highlight | circle | arrow | label
	X         float64 `json:"x"`    // normalized [0, 1]
	Y         float64 `json:"y"`    // normalized [0, 1]
	W         float64 `json:"w"`    // normalized [0, 1]
	H         float64 `json:"h"`    // normalized [0, 1]
	Text      string  `json:"text,omitempty"`
	StepIndex int     `json:"stepIndex,omitempty"`
	ExpiresAt string  `json:"expiresAt,omitempty"`
}

// GuideOverlaySnapshot is the thread-safe read model rendered by the desktop overlay/UI.
type GuideOverlaySnapshot struct {
	Mode        DesktopAssistMode `json:"mode"`
	Annotations []GuideAnnotation `json:"annotations"`
	UpdatedAt   string            `json:"updatedAt"`
}

func normalizeAssistMode(raw string) (DesktopAssistMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "off":
		return AssistModeOff, nil
	case "dry_run", "dry-run":
		return AssistModeDryRun, nil
	case "guide":
		return AssistModeGuide, nil
	default:
		return "", ErrUnsupportedAssistMode
	}
}

func isDirectInputAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "click", "double_click", "right_click", "type", "press", "drag", "scroll", "hotkey", "key_down", "mouse_move":
		return true
	default:
		return false
	}
}

func isReadOnlyGuideAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "highlight", "circle", "arrow", "label", "say", "plan":
		return true
	default:
		return false
	}
}

// ValidateAssistCommand enforces the hard refusal boundary between read-only guidance
// and OS-level mouse/keyboard actuation.
func ValidateAssistCommand(mode DesktopAssistMode, action string) error {
	if isDirectInputAction(action) {
		return ErrGuideModeActionRefused
	}
	switch mode {
	case "", AssistModeOff:
		return ErrGuideModeActionRefused
	case AssistModeDryRun:
		if strings.EqualFold(strings.TrimSpace(action), "plan") || strings.EqualFold(strings.TrimSpace(action), "say") {
			return nil
		}
		return ErrGuideModeActionRefused
	case AssistModeGuide:
		if isReadOnlyGuideAction(action) {
			return nil
		}
		return ErrGuideModeActionRefused
	default:
		return ErrUnsupportedAssistMode
	}
}

func validateGuideAnnotations(items []GuideAnnotation) ([]GuideAnnotation, error) {
	if len(items) > maxGuideAnnotations {
		return nil, fmt.Errorf("too many guide annotations: %d > %d", len(items), maxGuideAnnotations)
	}
	out := make([]GuideAnnotation, 0, len(items))
	for i, item := range items {
		kind := strings.ToLower(strings.TrimSpace(item.Kind))
		switch kind {
		case "highlight", "circle", "arrow", "label":
		default:
			return nil, fmt.Errorf("invalid guide annotation kind %q at index %d", item.Kind, i)
		}
		if item.X < 0 || item.X > 1 || item.Y < 0 || item.Y > 1 || item.W < 0 || item.W > 1 || item.H < 0 || item.H > 1 {
			return nil, fmt.Errorf("guide annotation coordinates out of [0,1] bounds at index %d", i)
		}
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = fmt.Sprintf("guide-%d", i+1)
		}
		text := strings.TrimSpace(item.Text)
		if runes := []rune(text); len(runes) > 160 {
			text = string(runes[:160]) + "…"
		}
		out = append(out, GuideAnnotation{
			ID:        id,
			Kind:      kind,
			X:         item.X,
			Y:         item.Y,
			W:         item.W,
			H:         item.H,
			Text:      text,
			StepIndex: item.StepIndex,
			ExpiresAt: strings.TrimSpace(item.ExpiresAt),
		})
	}
	return out, nil
}

// SetAssistMode switches the desktop companion between off, dry_run, and guide.
func (a *App) SetAssistMode(mode string) (GuideOverlaySnapshot, error) {
	normalized, err := normalizeAssistMode(mode)
	if err != nil {
		return GuideOverlaySnapshot{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	a.mu.Lock()
	a.assistMode = normalized
	if normalized == AssistModeOff {
		a.guideAnnotations = nil
	}
	a.guideUpdatedAt = now
	snap := a.guideSnapshotLocked()
	a.mu.Unlock()
	return snap, nil
}

// GetGuideOverlay returns the current read-only guide mode and annotations.
func (a *App) GetGuideOverlay() GuideOverlaySnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.guideSnapshotLocked()
}

// PushGuideAnnotations publishes read-only screen callouts when Guide mode is active.
func (a *App) PushGuideAnnotations(items []GuideAnnotation) (GuideOverlaySnapshot, error) {
	clean, err := validateGuideAnnotations(items)
	if err != nil {
		return GuideOverlaySnapshot{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.assistMode != AssistModeGuide {
		return a.guideSnapshotLocked(), ErrGuideModeActionRefused
	}
	a.guideAnnotations = clean
	a.guideUpdatedAt = now
	return a.guideSnapshotLocked(), nil
}

// ClearGuideAnnotations clears all active read-only annotations immediately.
func (a *App) ClearGuideAnnotations() GuideOverlaySnapshot {
	now := time.Now().UTC().Format(time.RFC3339)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.guideAnnotations = nil
	a.guideUpdatedAt = now
	return a.guideSnapshotLocked()
}

// EvaluateDesktopAction enforces that mouse/keyboard injection commands are refused.
func (a *App) EvaluateDesktopAction(action string) error {
	a.mu.Lock()
	mode := a.assistMode
	a.mu.Unlock()
	return ValidateAssistCommand(mode, action)
}

func (a *App) guideSnapshotLocked() GuideOverlaySnapshot {
	mode := a.assistMode
	if mode == "" {
		mode = AssistModeOff
	}
	copied := make([]GuideAnnotation, len(a.guideAnnotations))
	copy(copied, a.guideAnnotations)
	return GuideOverlaySnapshot{
		Mode:        mode,
		Annotations: copied,
		UpdatedAt:   a.guideUpdatedAt,
	}
}

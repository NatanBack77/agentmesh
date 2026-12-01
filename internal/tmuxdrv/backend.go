// Package tmuxdrv is agentmesh's terminal backend. Its exported functions
// dispatch to one of two implementations:
//
//   - tmux (Linux/macOS, the default there): every agent runs in its own
//     tmux session and tmux does the terminal emulation (tmux.go).
//   - pipes (Windows, the default there): every agent runs headless over
//     plain stdin/stdout pipes — no pseudo-terminal, the way OpenBot runs
//     Claude (see package pipedrv).
//
// AGENTMESH_BACKEND=tmux|pipe overrides the platform default (handy to try
// the pipe backend on Linux). The pipe backend keeps the child processes in
// the memory of the process that spawned them, so it only works inside
// `agentmesh serve`; the CLI talks to it through the HTTP API.
package tmuxdrv

import (
	"os"
	"runtime"
	"strings"

	"github.com/NatanBack77/agentmesh/internal/pipedrv"
)

// UsesPipes reports whether the pipe (no-PTY) backend is active.
func UsesPipes() bool {
	switch strings.ToLower(os.Getenv("AGENTMESH_BACKEND")) {
	case "pipe", "pipes":
		return true
	case "tmux":
		return false
	}
	return runtime.GOOS == "windows"
}

// Available checks that the active backend can run.
func Available() error {
	if UsesPipes() {
		return nil
	}
	return tmuxAvailable()
}

func NewSession(sessionName, cwd, command string, args []string, env []string) error {
	if UsesPipes() {
		return pipedrv.NewSession(sessionName, cwd, command, args, env)
	}
	return tmuxNewSession(sessionName, cwd, command, args, env)
}

func HasSession(sessionName string) bool {
	if UsesPipes() {
		return pipedrv.HasSession(sessionName)
	}
	return tmuxHasSession(sessionName)
}

func KillSession(sessionName string) error {
	if UsesPipes() {
		return pipedrv.KillSession(sessionName)
	}
	return tmuxKillSession(sessionName)
}

// CapturePane returns the visible screen as plain text.
func CapturePane(sessionName string) (string, error) {
	if UsesPipes() {
		return pipedrv.CapturePane(sessionName)
	}
	return tmuxCapturePane(sessionName)
}

func SendLiteral(sessionName, text string) error {
	if UsesPipes() {
		return pipedrv.SendLiteral(sessionName, text)
	}
	return tmuxSendLiteral(sessionName, text)
}

func SendKey(sessionName, key string) error {
	if UsesPipes() {
		return pipedrv.SendKey(sessionName, key)
	}
	return tmuxSendKey(sessionName, key)
}

// TurnState lets the pipe backend answer "is the agent mid-turn?" exactly,
// from the agent's own event stream. native is false when the caller has to
// infer it from the screen (always the case with tmux).
func TurnState(sessionName string) (busy, native bool) {
	if UsesPipes() {
		return pipedrv.TurnState(sessionName)
	}
	return false, false
}

// Output returns the agent's transcript from absolute offset since on (pipe
// backend only; used by `agentmesh attach`). See pipedrv.Output.
func Output(sessionName string, since int) (text string, next int, busy, alive bool, err error) {
	return pipedrv.Output(sessionName, since)
}

// SetStatusBar is tmux-only (a no-op for pipes: there is no footer to draw).
func SetStatusBar(sessionName string) error {
	if UsesPipes() {
		return nil
	}
	return tmuxSetStatusBar(sessionName)
}

// HideStatusBar is tmux-only.
func HideStatusBar(sessionName string) error {
	if UsesPipes() {
		return nil
	}
	return tmuxHideStatusBar(sessionName)
}

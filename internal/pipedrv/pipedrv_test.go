package pipedrv

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIsClaude(t *testing.T) {
	for in, want := range map[string]bool{
		"claude": true, "claude.exe": true, `C:\x\Claude.CMD`: true, "/usr/bin/claude": true,
		"codex": false, "bash": false,
	} {
		if got := IsClaude(in); got != want {
			t.Errorf("IsClaude(%q)=%v want %v", in, got, want)
		}
	}
}

func TestShimTarget(t *testing.T) {
	dir := t.TempDir()
	js := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	if err := os.MkdirAll(filepath.Dir(js), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(js, []byte("//"), 0o644); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "claude.cmd")
	body := "@ECHO off\r\nSETLOCAL\r\n\"%_prog%\"  \"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\cli.js\" %*\r\n"
	if err := os.WriteFile(shim, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := shimTarget(shim); got != js {
		t.Fatalf("shimTarget=%q want %q", got, js)
	}
}

// A fake "claude" speaking the stream-json protocol: proves the whole turn
// cycle (send → busy → result → idle) works over pipes, no PTY involved.
func TestClaudeTurnOverPipes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a sh script as the fake CLI")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
while IFS= read -r line; do
  sleep 0.3
  echo '{"type":"assistant","message":{"content":[{"type":"text","text":"pong"}]}}'
  echo '{"type":"result","subtype":"success","is_error":false,"duration_ms":300,"total_cost_usd":0}'
done
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const id = "t1"
	if err := NewSession(id, dir, "claude", nil, nil); err != nil {
		t.Fatal(err)
	}
	defer KillSession(id)

	if busy, native := TurnState(id); !native || busy {
		t.Fatalf("fresh session: busy=%v native=%v", busy, native)
	}
	if err := SendKey(id, "Enter"); err != nil { // empty Enter must be a no-op
		t.Fatal(err)
	}
	if busy, _ := TurnState(id); busy {
		t.Fatal("empty Enter started a turn")
	}
	if err := SendLiteral(id, "ping"); err != nil {
		t.Fatal(err)
	}
	if err := SendKey(id, "Enter"); err != nil {
		t.Fatal(err)
	}
	if busy, _ := TurnState(id); !busy {
		t.Fatal("expected busy right after submit")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if busy, _ := TurnState(id); !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("turn never finished")
		}
		time.Sleep(50 * time.Millisecond)
	}
	screen, err := CapturePane(id)
	if err != nil || !strings.Contains(screen, "pong") || !strings.HasSuffix(screen, "> ") {
		t.Fatalf("screen=%q err=%v", screen, err)
	}
	if err := KillSession(id); err != nil || HasSession(id) {
		t.Fatalf("kill failed: %v", err)
	}
}

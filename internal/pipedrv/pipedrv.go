// Package pipedrv is agentmesh's terminal backend for platforms with no tmux
// (Windows) — and it needs NO pseudo-terminal at all.
//
// It mirrors how OpenBot talks to Claude Code: instead of driving an
// interactive TUI through a PTY, the agent is started HEADLESS with plain
// stdin/stdout pipes (`claude -p --input-format stream-json --output-format
// stream-json`). Input is one JSON user message per line; output is a stream
// of JSON events. Because the protocol is structured, turn detection is exact
// (a `result` event ends the turn) — no screen scraping, no ConPTY.
//
// Any other command (a shell, codex, ...) runs "raw" over the same pipes:
// lines written to stdin, stdout/stderr captured into the transcript. That is
// best-effort — a program that insists on a real TTY will not work this way.
//
// The package keeps the same surface as the tmux driver (NewSession,
// CapturePane, SendLiteral, SendKey, ...) so the engine does not care which
// backend is underneath.
package pipedrv

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	screenLines = 50
	maxBuf      = 1 << 20
)

var (
	mu       sync.Mutex
	sessions = map[string]*session{}
)

type session struct {
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	claude bool
	done   chan struct{}

	mu      sync.Mutex
	buf     []byte // rendered transcript, bounded by maxBuf
	base    int    // absolute offset of buf[0]
	input   strings.Builder
	pending int // user messages sent but whose turn has not ended yet
	reqSeq  int
}

// IsClaude reports whether command is the Claude Code CLI.
func IsClaude(command string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, `\`, "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base == "claude"
}

func hasFlag(args []string, flags ...string) bool {
	for _, a := range args {
		for _, f := range flags {
			if a == f {
				return true
			}
		}
	}
	return false
}

// NewSession starts command+args headless in cwd with the extra KEY=value
// environment entries, and registers it under sessionName.
func NewSession(sessionName, cwd, command string, args []string, env []string) error {
	mu.Lock()
	if old, ok := sessions[sessionName]; ok && old.alive() {
		mu.Unlock()
		return fmt.Errorf("sessão %q já existe", sessionName)
	}
	mu.Unlock()

	claude := IsClaude(command)
	finalArgs := args
	if claude {
		head := []string{"--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
		if !hasFlag(args, "-p", "--print") {
			head = append([]string{"-p"}, head...)
		}
		finalArgs = append(head, args...)
	}
	path, finalArgs := resolve(command, finalArgs)

	cmd := exec.Command(path, finalArgs...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), env...)
	prepare(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("não consegui iniciar %q: %w", command, err)
	}

	s := &session{name: sessionName, cmd: cmd, stdin: stdin, claude: claude, done: make(chan struct{})}
	mu.Lock()
	sessions[sessionName] = s
	mu.Unlock()

	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); s.readStdout(stdout) }()
	go func() { defer readers.Done(); s.readStderr(stderr) }()
	go func() {
		readers.Wait()
		err := cmd.Wait()
		if err != nil {
			s.appendText(fmt.Sprintf("[processo encerrado: %v]", err))
		} else {
			s.appendText("[processo encerrado]")
		}
		close(s.done)
	}()
	return nil
}

func (s *session) alive() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func get(name string) *session {
	mu.Lock()
	defer mu.Unlock()
	return sessions[name]
}

// HasSession reports whether the agent process is still running.
func HasSession(name string) bool {
	s := get(name)
	return s != nil && s.alive()
}

// KillSession ends the agent and its whole process tree. A session that is
// already gone is not an error.
func KillSession(name string) error {
	mu.Lock()
	s := sessions[name]
	delete(sessions, name)
	mu.Unlock()
	if s == nil {
		return nil
	}
	if s.alive() {
		_ = s.stdin.Close()
		killTree(s.cmd)
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}

// CapturePane returns what a human would see: the last screenLines lines of
// the transcript plus a one-line footer ("✻ Trabalhando…" while a turn runs,
// a "> " prompt when idle). Like tmux, it errors once the process is gone —
// that is how the monitor learns the agent died.
func CapturePane(name string) (string, error) {
	s := get(name)
	if s == nil || !s.alive() {
		return "", fmt.Errorf("sessão %q não existe", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lines := strings.Split(strings.TrimRight(string(s.buf), "\n"), "\n")
	if len(lines) > screenLines {
		lines = lines[len(lines)-screenLines:]
	}
	footer := "> "
	if s.claude && s.pending > 0 {
		footer = "✻ Trabalhando…"
	} else if !s.claude {
		footer = "$ "
	}
	return strings.Join(lines, "\n") + "\n" + footer, nil
}

// TurnState reports whether the agent is mid-turn. native is false when the
// backend cannot know (raw commands) and the caller must fall back to
// reading the screen.
func TurnState(name string) (busy, native bool) {
	s := get(name)
	if s == nil || !s.claude || !s.alive() {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending > 0, true
}

// Output returns the transcript from absolute offset since on, and the
// offset to ask for next. since < 0 returns just the recent tail. busy tells
// whether a turn is running, alive whether the process still is.
func Output(name string, since int) (text string, next int, busy, alive bool, err error) {
	s := get(name)
	if s == nil {
		return "", 0, false, false, fmt.Errorf("sessão %q não existe", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	end := s.base + len(s.buf)
	if since < 0 {
		lines := strings.Split(strings.TrimRight(string(s.buf), "\n"), "\n")
		if len(lines) > 40 {
			lines = lines[len(lines)-40:]
		}
		return strings.Join(lines, "\n") + "\n", end, s.pending > 0, s.alive(), nil
	}
	if since < s.base {
		since = s.base
	}
	if since > end {
		since = end
	}
	return string(s.buf[since-s.base:]), end, s.pending > 0, s.alive(), nil
}

// SendLiteral stages text as the agent's next message (verbatim). It is only
// delivered when a submit key (Enter) arrives, exactly like typing then
// pressing Enter in a terminal.
func SendLiteral(name, text string) error {
	s := get(name)
	if s == nil || !s.alive() {
		return fmt.Errorf("sessão %q não existe", name)
	}
	s.mu.Lock()
	s.input.WriteString(text)
	s.mu.Unlock()
	return nil
}

// SendKey handles the small set of keys agentmesh uses: Enter submits the
// staged text; Escape / C-c interrupt a running Claude turn.
func SendKey(name, key string) error {
	s := get(name)
	if s == nil || !s.alive() {
		return fmt.Errorf("sessão %q não existe", name)
	}
	switch strings.ToLower(key) {
	case "enter", "return", "c-m":
		return s.submit()
	case "escape", "esc", "c-c":
		if !s.claude {
			return errors.New("interromper não é suportado para comandos crus no backend de pipes (sem PTY)")
		}
		return s.interrupt()
	}
	return fmt.Errorf("tecla %q não suportada no backend de pipes (sem PTY)", key)
}

func (s *session) submit() error {
	s.mu.Lock()
	text := strings.TrimRight(s.input.String(), "\r\n")
	s.input.Reset()
	s.mu.Unlock()
	if strings.TrimSpace(text) == "" {
		return nil // an Enter on an empty line is a no-op, like a bare prompt
	}
	if s.claude {
		msg := map[string]any{
			"type": "user",
			"message": map[string]any{
				"role":    "user",
				"content": []map[string]string{{"type": "text", "text": text}},
			},
		}
		line, _ := json.Marshal(msg)
		s.mu.Lock()
		s.pending++
		s.mu.Unlock()
		s.appendText("> " + text)
		if _, err := s.stdin.Write(append(line, '\n')); err != nil {
			s.mu.Lock()
			s.pending--
			s.mu.Unlock()
			return err
		}
		return nil
	}
	eol := "\n"
	if runtime.GOOS == "windows" {
		eol = "\r\n"
	}
	s.appendText("$ " + text)
	_, err := io.WriteString(s.stdin, text+eol)
	return err
}

func (s *session) interrupt() error {
	s.mu.Lock()
	s.reqSeq++
	id := fmt.Sprintf("agentmesh_%d", s.reqSeq)
	s.mu.Unlock()
	line, _ := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request":    map[string]string{"subtype": "interrupt"},
	})
	_, err := s.stdin.Write(append(line, '\n'))
	return err
}

func (s *session) appendText(text string) {
	if text == "" {
		return
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, text...)
	if len(s.buf) > maxBuf {
		cut := len(s.buf) - maxBuf*3/4
		if i := strings.IndexByte(string(s.buf[cut:]), '\n'); i >= 0 {
			cut += i + 1
		}
		s.buf = append([]byte(nil), s.buf[cut:]...)
		s.base += cut
	}
}

func (s *session) readStdout(r io.Reader) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line != "" {
			if s.claude {
				s.handleEvent(line)
			} else {
				s.appendText(line)
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *session) readStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if t := strings.TrimRight(sc.Text(), "\r"); t != "" {
			s.appendText("! " + t)
		}
	}
}

type event struct {
	Type       string  `json:"type"`
	Subtype    string  `json:"subtype"`
	Model      string  `json:"model"`
	Result     string  `json:"result"`
	IsError    bool    `json:"is_error"`
	DurationMS float64 `json:"duration_ms"`
	TotalCost  float64 `json:"total_cost_usd"`
	Message    struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   map[string]any  `json:"input"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}

func (s *session) handleEvent(line string) {
	var ev event
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		s.appendText(line) // not JSON (a warning, banner...): show it as is
		return
	}
	switch ev.Type {
	case "system":
		if ev.Subtype == "init" {
			s.appendText("● sessão iniciada" + suffixIf(ev.Model))
		}
	case "assistant":
		for _, b := range parseBlocks(ev.Message.Content) {
			switch b.Type {
			case "text":
				s.appendText(strings.TrimSpace(b.Text))
			case "tool_use":
				s.appendText("⏺ " + b.Name + "(" + briefInput(b.Input) + ")")
			}
		}
	case "user":
		for _, b := range parseBlocks(ev.Message.Content) {
			if b.Type != "tool_result" {
				continue
			}
			first := firstLine(blockText(b.Content))
			mark := "  ⎿ "
			if b.IsError {
				mark = "  ⎿ ✗ "
			}
			s.appendText(mark + truncate(first, 120))
		}
	case "result":
		s.mu.Lock()
		if s.pending > 0 {
			s.pending--
		}
		s.mu.Unlock()
		if ev.IsError {
			s.appendText("✗ erro: " + truncate(firstLine(ev.Result), 300))
		}
		s.appendText(fmt.Sprintf("── fim do turno (%.1fs · $%.4f) ──", ev.DurationMS/1000, ev.TotalCost))
	}
}

func suffixIf(model string) string {
	if model == "" {
		return ""
	}
	return " (" + model + ")"
}

// parseBlocks accepts content as either a bare string or an array of blocks.
func parseBlocks(raw json.RawMessage) []block {
	if len(raw) == 0 {
		return nil
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return []block{{Type: "text", Text: str}}
	}
	var blocks []block
	_ = json.Unmarshal(raw, &blocks)
	return blocks
}

func blockText(raw json.RawMessage) string {
	var sb strings.Builder
	for _, b := range parseBlocks(raw) {
		if b.Type == "text" {
			sb.WriteString(b.Text)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

func briefInput(in map[string]any) string {
	for _, k := range []string{"command", "file_path", "pattern", "url", "path", "query", "description"} {
		if v, ok := in[k].(string); ok && v != "" {
			return truncate(firstLine(v), 100)
		}
	}
	if len(in) == 0 {
		return ""
	}
	b, _ := json.Marshal(in)
	return truncate(string(b), 100)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

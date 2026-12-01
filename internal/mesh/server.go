package mesh

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/NatanBack77/agentmesh/internal/tmuxdrv"
)

// registerRoutes wires the HTTP API. Every route is loopback-only by virtue
// of the listener binding to 127.0.0.1 in Start.
func (e *Engine) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /dashboard", e.handleDashboard)
	mux.HandleFunc("GET /dashboard/data", e.handleDashboardData)
	mux.HandleFunc("GET /dashboard/events", e.handleDashboardEvents)
	mux.HandleFunc("GET /fs/browse", e.handleFSBrowse)

	mux.HandleFunc("POST /spawn", e.handleSpawn)
	mux.HandleFunc("GET /agents", e.handleListAgents)
	mux.HandleFunc("GET /agents/{id}", e.handleGetAgent)
	mux.HandleFunc("DELETE /agents/{id}", e.handleKill)
	mux.HandleFunc("GET /peers", e.handlePeers)
	mux.HandleFunc("GET /whoami", e.handleWhoami)

	mux.HandleFunc("POST /primitives/handoff", e.handleHandoff)
	mux.HandleFunc("POST /primitives/exec", e.handleExec)
	mux.HandleFunc("POST /primitives/assign", e.handleAssign)
	mux.HandleFunc("POST /primitives/broadcast", e.handleBroadcast)

	mux.HandleFunc("POST /agents/{id}/key", e.handleSendKey)
	mux.HandleFunc("GET /agents/{id}/screen", e.handleScreen)
	mux.HandleFunc("GET /agents/{id}/screen/events", e.handleScreenEvents)
	mux.HandleFunc("GET /agents/{id}/output", e.handleOutput)
}

type agentView struct {
	TerminalID string `json:"terminal_id"`
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Command    string `json:"command"`
	CWD        string `json:"cwd"`
	Status     string `json:"status"`
	ParentID   string `json:"parent_id,omitempty"`
	ChainDepth int    `json:"chain_depth"`
	Attention  bool   `json:"attention"`
	Branch     string `json:"branch,omitempty"` // set only when isolated via git worktree
}

func viewOf(ps *AgentState) agentView {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return agentView{
		TerminalID: ps.TerminalID,
		Name:       ps.AgentName,
		Provider:   ps.Provider.String(),
		Command:    ps.Command,
		CWD:        ps.CWD,
		Status:     ps.Status.String(),
		ParentID:   ps.ParentTerminalID,
		ChainDepth: ps.ChainDepth,
		Attention:  ps.NeedsAttention,
		Branch:     ps.WorktreeBranch,
	}
}

func (e *Engine) handleSpawn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string   `json:"name"`
		Command  string   `json:"command"`
		Args     []string `json:"args"`
		CWD      string   `json:"cwd"`
		Role     string   `json:"role"`
		Worktree bool     `json:"worktree"`
		Branch   string   `json:"branch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := e.Spawn(SpawnRequest{
		Name: req.Name, Command: req.Command, Args: req.Args, CWD: req.CWD, Role: req.Role,
		Worktree: req.Worktree, Branch: req.Branch,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (e *Engine) handleListAgents(w http.ResponseWriter, r *http.Request) {
	all := e.registry.All()
	views := make([]agentView, 0, len(all))
	for _, ps := range all {
		views = append(views, viewOf(ps))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Name < views[j].Name })
	writeJSON(w, http.StatusOK, views)
}

func (e *Engine) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	ps, err := e.primitives.resolveTarget(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, viewOf(ps))
}

func (e *Engine) handleKill(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	opts := KillOptions{
		RemoveWorktree: q.Get("remove_worktree") == "1",
		DeleteBranch:   q.Get("delete_branch") == "1",
		Force:          q.Get("force") == "1",
	}
	if err := e.Kill(r.PathValue("id"), opts); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

// handlePeers lists every OTHER registered agent — the flat mesh: every
// agent is a peer of every other, no link-drawing step required.
func (e *Engine) handlePeers(w http.ResponseWriter, r *http.Request) {
	self := r.Header.Get("X-AgentMesh-Terminal-ID")
	all := e.registry.All()
	views := make([]agentView, 0, len(all))
	for _, ps := range all {
		ps.mu.Lock()
		id := ps.TerminalID
		ps.mu.Unlock()
		if id == self {
			continue
		}
		views = append(views, viewOf(ps))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Name < views[j].Name })
	writeJSON(w, http.StatusOK, views)
}

func (e *Engine) handleWhoami(w http.ResponseWriter, r *http.Request) {
	self := r.Header.Get("X-AgentMesh-Terminal-ID")
	ps, ok := e.registry.ByID(self)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no X-AgentMesh-Terminal-ID header matched a registered agent"})
		return
	}
	writeJSON(w, http.StatusOK, viewOf(ps))
}

func (e *Engine) handleHandoff(w http.ResponseWriter, r *http.Request) {
	var req handoffRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, handoffResponse{Error: err.Error()})
		return
	}
	callerID := r.Header.Get("X-AgentMesh-Terminal-ID")
	resp, code := e.primitives.DoHandoff(r.Context(), callerID, req)
	writeJSON(w, code, resp)
}

func (e *Engine) handleExec(w http.ResponseWriter, r *http.Request) {
	var req handoffRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, handoffResponse{Error: err.Error()})
		return
	}
	callerID := r.Header.Get("X-AgentMesh-Terminal-ID")
	resp, code := e.primitives.DoExec(r.Context(), callerID, req)
	writeJSON(w, code, resp)
}

func (e *Engine) handleAssign(w http.ResponseWriter, r *http.Request) {
	var req assignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, assignResponse{Error: err.Error()})
		return
	}
	callerID := r.Header.Get("X-AgentMesh-Terminal-ID")
	resp, code := e.primitives.DoAssign(callerID, req)
	writeJSON(w, code, resp)
}

func (e *Engine) handleBroadcast(w http.ResponseWriter, r *http.Request) {
	var req broadcastRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, broadcastResponse{})
		return
	}
	callerID := r.Header.Get("X-AgentMesh-Terminal-ID")
	resp, code := e.primitives.DoBroadcast(callerID, req)
	writeJSON(w, code, resp)
}

// handleSendKey sends one named tmux key (Enter, C-c, Escape, ...) or a
// literal text string straight into an agent's session, bypassing every
// turn-status gate assign/handoff have. Named keys script past interactive
// first-run screens (theme picker, trust prompt) that block before an
// agent ever reaches a detectable idle prompt the normal primitives could
// target; literal text is what the dashboard's live terminal view uses to
// let a human type a command/message directly into a running agent.
func (e *Engine) handleSendKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key    string `json:"key"`
		Text   string `json:"text"`
		Submit bool   `json:"submit"` // press Enter right after typing Text
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Key == "" && req.Text == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "key or text is required"})
		return
	}
	ps, err := e.primitives.resolveTarget(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	if req.Text != "" {
		if err := tmuxdrv.SendLiteral(ps.TerminalID, req.Text); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if req.Submit {
			if err := tmuxdrv.SendKey(ps.TerminalID, "Enter"); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	if err := tmuxdrv.SendKey(ps.TerminalID, req.Key); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

// handleScreen returns the agent's current visible tmux pane as plain text.
func (e *Engine) handleScreen(w http.ResponseWriter, r *http.Request) {
	ps, err := e.primitives.resolveTarget(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	text, err := tmuxdrv.CapturePane(ps.TerminalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// handleOutput serves the agent's transcript from byte offset ?since= on
// (negative or absent = the recent tail). It is what `agentmesh attach`
// follows when there is no tmux to attach to (pipe backend, e.g. Windows).
func (e *Engine) handleOutput(w http.ResponseWriter, r *http.Request) {
	if !tmuxdrv.UsesPipes() {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "output só existe no backend de pipes; com tmux use `agentmesh attach`"})
		return
	}
	ps, err := e.primitives.resolveTarget(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	since := -1
	if v := r.URL.Query().Get("since"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			since = n
		}
	}
	text, next, busy, alive, err := tmuxdrv.Output(ps.TerminalID, since)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text, "next": next, "busy": busy, "alive": alive})
}

// writePeersFile drops a plain-text peer list into every registered agent's
// CWD (.agentmesh/peers.md) so any agent — regardless of provider — can
// discover who else is running just by reading a file, no MCP/tool wiring
// required. Best-effort: spawn still succeeds if a CWD isn't writable.
func (e *Engine) writePeersFile() {
	all := e.registry.All()
	views := make([]agentView, 0, len(all))
	for _, ps := range all {
		views = append(views, viewOf(ps))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Name < views[j].Name })

	var sb strings.Builder
	sb.WriteString("# Agentes no mesh (agentmesh)\n\n")
	if len(views) == 0 {
		sb.WriteString("Nenhum agente rodando.\n")
	}
	for _, v := range views {
		sb.WriteString("- **" + v.Name + "** (" + v.Provider + ", status " + v.Status + ") — id " + v.TerminalID + "\n")
	}
	sb.WriteString("\nComandos: `agentmesh peers` · `agentmesh send <peer> \"msg\"` · `agentmesh handoff <peer> \"tarefa\"` · `agentmesh exec <peer> \"comando\"` · `agentmesh whoami`\n")
	content := []byte(sb.String())

	for _, ps := range all {
		ps.mu.Lock()
		cwd := ps.CWD
		ps.mu.Unlock()
		dir := filepath.Join(cwd, ".agentmesh")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(dir, "peers.md"), content, 0o644)
	}
}

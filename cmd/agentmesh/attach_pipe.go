package main

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// attachPipe is `attach`/`watch` for the pipe backend (Windows by default):
// there is no tmux session to hand the terminal over to, so this follows the
// agent's transcript over the engine's HTTP API and, unless readOnly, turns
// every line typed here into a message for the agent. Plain stdin/stdout —
// no raw mode, no pseudo-terminal — so it works in cmd.exe, PowerShell and
// Windows Terminal alike.
func attachPipe(name string, readOnly bool) error {
	var v agentView
	if err := apiRequest("GET", "/agents/"+name, nil, &v); err != nil {
		return err
	}
	id := url.PathEscape(v.Name)

	if readOnly {
		fmt.Fprintf(os.Stderr, "── watch %s (somente leitura · Ctrl+C sai) ──\n", v.Name)
	} else {
		fmt.Fprintf(os.Stderr, "── attach %s · digite uma mensagem + Enter · /interrupt interrompe · /detach (ou Ctrl+C) sai ──\n", v.Name)
	}

	var (
		wg      sync.WaitGroup
		stop    = make(chan struct{})
		stopped sync.Once
	)
	quit := func() { stopped.Do(func() { close(stop) }) }

	wg.Add(1)
	go func() {
		defer wg.Done()
		since := -1
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			var out struct {
				Text  string `json:"text"`
				Next  int    `json:"next"`
				Alive bool   `json:"alive"`
			}
			if err := apiRequest("GET", fmt.Sprintf("/agents/%s/output?since=%d", id, since), nil, &out); err != nil {
				fmt.Fprintln(os.Stderr, "agentmesh:", err)
				quit()
				return
			}
			if out.Text != "" {
				fmt.Print(out.Text)
			}
			since = out.Next
			if !out.Alive {
				fmt.Fprintln(os.Stderr, "── o agente encerrou ──")
				quit()
				return
			}
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()

	if !readOnly {
		go func() {
			sc := bufio.NewScanner(os.Stdin)
			sc.Buffer(make([]byte, 64*1024), 1<<20)
			for sc.Scan() {
				line := strings.TrimRight(sc.Text(), "\r")
				switch line {
				case "/detach", "/quit":
					quit()
					return
				case "/interrupt":
					_ = sendKey(id, "Escape")
					continue
				case "":
					continue
				}
				if err := apiRequest("POST", "/agents/"+id+"/key", map[string]any{"text": line, "submit": true}, nil); err != nil {
					fmt.Fprintln(os.Stderr, "agentmesh:", err)
				}
			}
			quit() // stdin closed
		}()
	}

	<-stop
	wg.Wait()
	return nil
}

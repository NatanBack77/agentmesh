package pipedrv

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// npmShim matches the line of an npm-generated .cmd wrapper that launches the
// real program: `"%dp0%\node_modules\...\cli.js" %*`. OpenBot unwraps the
// Claude shim the same way, so the real program gets its arguments verbatim
// instead of going through cmd.exe's quoting rules (which mangle long
// multi-line args such as --append-system-prompt).
var npmShim = regexp.MustCompile(`(?i)"%dp0%\\([^"%]+\.(?:exe|js))"\s+%\*`)

// resolve turns a command name into what CreateProcess/exec can start
// without a shell. On Unix it is a no-op beyond PATH lookup.
func resolve(command string, args []string) (string, []string) {
	path, err := exec.LookPath(command)
	if err != nil {
		return command, args // let Start report the real "not found"
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" {
		return path, args
	}
	if target := shimTarget(path); target != "" {
		if strings.EqualFold(filepath.Ext(target), ".js") {
			if node, err := exec.LookPath("node"); err == nil {
				return node, append([]string{target}, args...)
			}
		} else {
			return target, args
		}
	}
	// Unknown wrapper: last resort is cmd.exe. Args with newlines may not
	// survive this path; install the native Claude binary to avoid it.
	return "cmd.exe", append([]string{"/c", path}, args...)
}

func shimTarget(wrapper string) string {
	data, err := os.ReadFile(wrapper)
	if err != nil {
		return ""
	}
	m := npmShim.FindSubmatch(data)
	if m == nil {
		return ""
	}
	rel := strings.ReplaceAll(string(m[1]), `\`, string(filepath.Separator))
	target := filepath.Join(filepath.Dir(wrapper), rel)
	if _, err := os.Stat(target); err != nil {
		return ""
	}
	return target
}

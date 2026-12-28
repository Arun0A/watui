//go:build linux || darwin

package ui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

func isSSHOrHeadlessTerminal() bool {
	return os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != ""
}

// checkTmuxPaneFocused reports whether the current tmux pane and window are both active.
// Returns (true, false) outside tmux or if tmux cannot be queried.
func checkTmuxPaneFocused() (focused bool, ok bool) {
	if os.Getenv("TMUX") == "" {
		return true, false
	}
	pane := os.Getenv("TMUX_PANE")
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return true, false
	}
	args := []string{"display-message", "-p"}
	if pane != "" {
		args = append(args, "-t", pane)
	}
	args = append(args, "#{pane_active} #{window_active}")

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, tmuxPath, args...).Output()
	if err != nil {
		return true, false
	}
	return parseTmuxActiveOutput(string(out))
}

func parseTmuxActiveOutput(out string) (focused bool, ok bool) {
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return true, false
	}
	return fields[0] == "1" && fields[1] == "1", true
}

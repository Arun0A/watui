//go:build linux || darwin

package ui

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func isSSHOrHeadlessTerminal() bool {
	return os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != ""
}

type tmuxFocusState struct {
	inTmux      bool
	paneActive  bool
	sessionName string
	clientPIDs  []int
}

// queryTmuxFocusState checks whether the current tmux pane/window are active
// and returns the attached tmux client PIDs for that session.
func queryTmuxFocusState() tmuxFocusState {
	if os.Getenv("TMUX") == "" {
		return tmuxFocusState{}
	}
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return tmuxFocusState{}
	}
	pane := os.Getenv("TMUX_PANE")
	args := []string{"display-message", "-p"}
	if pane != "" {
		args = append(args, "-t", pane)
	}
	args = append(args, "#{pane_active} #{window_active} #{session_name}")

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	out, err := exec.CommandContext(ctx, tmuxPath, args...).Output()
	cancel()
	if err != nil {
		return tmuxFocusState{}
	}
	paneActive, sessName, ok := parseTmuxPaneState(string(out))
	if !ok {
		return tmuxFocusState{}
	}
	state := tmuxFocusState{
		inTmux:      true,
		paneActive:  paneActive,
		sessionName: sessName,
	}
	if !paneActive {
		return state
	}

	cArgs := []string{"list-clients"}
	if sessName != "" {
		cArgs = append(cArgs, "-t", sessName)
	}
	cArgs = append(cArgs, "-F", "#{client_pid}")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	cOut, err := exec.CommandContext(ctx2, tmuxPath, cArgs...).Output()
	cancel2()
	if err == nil {
		state.clientPIDs = parseTmuxClientPIDs(string(cOut))
	}
	return state
}

func parseTmuxPaneState(out string) (active bool, sessionName string, ok bool) {
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return true, "", false
	}
	if len(fields) >= 3 {
		sessionName = fields[2]
	}
	return fields[0] == "1" && fields[1] == "1", sessionName, true
}

func parseTmuxClientPIDs(out string) []int {
	var pids []int
	for _, line := range strings.Fields(out) {
		if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids
}

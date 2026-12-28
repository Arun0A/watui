//go:build linux

package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	linuxAncestorsOnce sync.Once
	linuxAncestorPIDs  map[int]bool
)

func parseProcStatPPID(statLine string) (int, bool) {
	rparen := strings.LastIndexByte(statLine, ')')
	if rparen == -1 || rparen+1 >= len(statLine) {
		return 0, false
	}
	fields := strings.Fields(statLine[rparen+1:])
	// fields[0] is process state char, fields[1] is ppid
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil || ppid <= 0 {
		return 0, false
	}
	return ppid, true
}

func addLinuxAncestors(dst map[int]bool, startPID int) {
	pid := startPID
	for pid > 1 && !dst[pid] {
		dst[pid] = true
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			break
		}
		ppid, ok := parseProcStatPPID(string(data))
		if !ok {
			break
		}
		pid = ppid
	}
}

func getLinuxAncestorPIDs(extraPIDs []int) map[int]bool {
	linuxAncestorsOnce.Do(func() {
		linuxAncestorPIDs = make(map[int]bool)
		addLinuxAncestors(linuxAncestorPIDs, os.Getpid())
	})
	if len(extraPIDs) == 0 {
		return linuxAncestorPIDs
	}
	merged := make(map[int]bool, len(linuxAncestorPIDs)+len(extraPIDs)*4)
	for k, v := range linuxAncestorPIDs {
		merged[k] = v
	}
	for _, p := range extraPIDs {
		addLinuxAncestors(merged, p)
	}
	return merged
}

func parseXPropWindowID(out string) (winID string, hasWindow bool, ok bool) {
	idx := strings.LastIndex(out, "0x")
	if idx == -1 {
		return "", false, false
	}
	token := strings.Fields(out[idx:])[0]
	token = strings.TrimRight(token, ",")
	if token == "0x0" {
		return token, false, true
	}
	return token, true, true
}

func parseXPropPID(out string) (int, bool) {
	eq := strings.LastIndexByte(out, '=')
	if eq == -1 {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out[eq+1:]))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// osTerminalFocused checks active pane focus in tmux and, on non-Wayland X11 sessions,
// compares _NET_ACTIVE_WINDOW's PID against process ancestry (including attached tmux clients).
// On Wayland and SSH, DECSET 1004 (tea.FocusMsg / tea.BlurMsg) remains authoritative.
func osTerminalFocused() (focused bool, ok bool) {
	tmuxState := queryTmuxFocusState()
	if tmuxState.inTmux {
		if !tmuxState.paneActive || len(tmuxState.clientPIDs) == 0 {
			return false, true
		}
	}
	if isSSHOrHeadlessTerminal() || os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") == "" {
		return true, false
	}
	xpropPath, err := exec.LookPath("xprop")
	if err != nil {
		return true, false
	}

	ctx1, cancel1 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel1()
	rootOut, err := exec.CommandContext(ctx1, xpropPath, "-root", "_NET_ACTIVE_WINDOW").Output()
	if err != nil {
		return true, false
	}
	winID, hasWin, parsed := parseXPropWindowID(string(rootOut))
	if !parsed {
		return true, false
	}
	if !hasWin {
		return false, true
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel2()
	pidOut, err := exec.CommandContext(ctx2, xpropPath, "-id", winID, "_NET_WM_PID").Output()
	if err != nil {
		return true, false
	}
	fgPID, ok := parseXPropPID(string(pidOut))
	if !ok {
		return true, false
	}
	return getLinuxAncestorPIDs(tmuxState.clientPIDs)[fgPID], true
}

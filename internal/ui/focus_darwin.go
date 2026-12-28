//go:build darwin

package ui

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	darwinAncestorsOnce sync.Once
	darwinAncestorPIDs  map[int]bool
)

func addDarwinAncestors(dst map[int]bool, startPID int) {
	pid := startPID
	for pid > 1 && !dst[pid] {
		dst[pid] = true
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		out, err := exec.CommandContext(ctx, "/bin/ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		cancel()
		if err != nil {
			break
		}
		ppid, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || ppid <= 0 {
			break
		}
		pid = ppid
	}
}

func getDarwinAncestorPIDs(extraPIDs []int) map[int]bool {
	darwinAncestorsOnce.Do(func() {
		darwinAncestorPIDs = make(map[int]bool)
		addDarwinAncestors(darwinAncestorPIDs, os.Getpid())
	})
	if len(extraPIDs) == 0 {
		return darwinAncestorPIDs
	}
	merged := make(map[int]bool, len(darwinAncestorPIDs)+len(extraPIDs)*4)
	for k, v := range darwinAncestorPIDs {
		merged[k] = v
	}
	for _, p := range extraPIDs {
		addDarwinAncestors(merged, p)
	}
	return merged
}

func parseLsappinfoPID(out string) (int, bool) {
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

// osTerminalFocused checks active tmux pane focus and falls back to macOS LaunchServices
// (lsappinfo) to detect whether the frontmost GUI app owns this terminal or tmux client.
func osTerminalFocused() (focused bool, ok bool) {
	tmuxState := queryTmuxFocusState()
	if tmuxState.inTmux {
		if !tmuxState.paneActive || len(tmuxState.clientPIDs) == 0 {
			return false, true
		}
	}
	if isSSHOrHeadlessTerminal() {
		return true, false
	}

	ctx1, cancel1 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel1()
	asnOut, err := exec.CommandContext(ctx1, "/usr/bin/lsappinfo", "front").Output()
	if err != nil {
		return true, false
	}
	asn := strings.TrimSpace(string(asnOut))
	if asn == "" {
		return true, false
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel2()
	pidOut, err := exec.CommandContext(ctx2, "/usr/bin/lsappinfo", "info", "-only", "pid", asn).Output()
	if err != nil {
		return true, false
	}
	fgPID, ok := parseLsappinfoPID(string(pidOut))
	if !ok {
		return true, false
	}
	return getDarwinAncestorPIDs(tmuxState.clientPIDs)[fgPID], true
}

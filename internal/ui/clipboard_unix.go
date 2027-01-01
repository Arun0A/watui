//go:build !windows

package ui

import (
	"os/exec"
	"syscall"
)

// detachClipboardCmd runs Linux/Unix clipboard owner tools (xclip, xsel, wl-copy)
// in their own session so closing watui or its terminal PTY does not kill the
// background clipboard selection owner via SIGHUP/SIGINT.
func detachClipboardCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
}

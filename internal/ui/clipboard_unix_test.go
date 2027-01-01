//go:build !windows

package ui

import (
	"os/exec"
	"testing"
)

func TestDetachClipboardCmd(t *testing.T) {
	cmd := exec.Command("echo", "ok")
	detachClipboardCmd(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Errorf("expected Setsid=true on Unix clipboard command, got %+v", cmd.SysProcAttr)
	}
}

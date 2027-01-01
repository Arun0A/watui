//go:build windows

package ui

import "os/exec"

func detachClipboardCmd(_ *exec.Cmd) {}

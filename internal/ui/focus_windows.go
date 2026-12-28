//go:build windows

package ui

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	focusKernel32                = syscall.NewLazyDLL("kernel32.dll")
	focusUser32                  = syscall.NewLazyDLL("user32.dll")
	procGetConsoleWindow         = focusKernel32.NewProc("GetConsoleWindow")
	procGetForegroundWindow      = focusUser32.NewProc("GetForegroundWindow")
	procIsWindowVisible          = focusUser32.NewProc("IsWindowVisible")
	procGetWindowThreadProcessId = focusUser32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW            = focusUser32.NewProc("GetClassNameW")

	ancestorPIDsOnce sync.Once
	ancestorPIDs     map[uint32]bool
)

func getWindowClassName(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func getAncestorPIDs() map[uint32]bool {
	ancestorPIDsOnce.Do(func() {
		ancestorPIDs = make(map[uint32]bool)
		snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
		if err != nil {
			return
		}
		defer windows.CloseHandle(snap)

		parents := make(map[uint32]uint32)
		names := make(map[uint32]string)
		var entry windows.ProcessEntry32
		entry.Size = uint32(unsafe.Sizeof(entry))
		if err := windows.Process32First(snap, &entry); err != nil {
			return
		}
		for {
			parents[entry.ProcessID] = entry.ParentProcessID
			names[entry.ProcessID] = strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
			if err := windows.Process32Next(snap, &entry); err != nil {
				break
			}
		}

		pid := uint32(os.Getpid())
		seen := make(map[uint32]bool)
		for pid != 0 && !seen[pid] {
			seen[pid] = true
			name := names[pid]
			switch name {
			case "explorer.exe", "sihost.exe", "services.exe", "wininit.exe", "svchost.exe", "winlogon.exe", "csrss.exe", "smss.exe":
				return
			}
			ancestorPIDs[pid] = true
			pid = parents[pid]
		}
	})
	return ancestorPIDs
}

// osTerminalFocused checks live terminal window focus on Windows.
// Bubble Tea v1.3.10 ignores native coninput.FocusEventRecord events on Windows,
// so DECSET 1004 BlurMsg/FocusMsg never fire there without a Win32 check.
func osTerminalFocused() (focused bool, ok bool) {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return false, true
	}

	// Classic conhost.exe (cmd.exe / PowerShell without Windows Terminal).
	consoleHwnd, _, _ := procGetConsoleWindow.Call()
	if consoleHwnd != 0 {
		visible, _, _ := procIsWindowVisible.Call(consoleHwnd)
		if visible != 0 && os.Getenv("WT_SESSION") == "" {
			return fg == consoleHwnd, true
		}
	}

	// Windows Terminal hosts tabs inside CASCADIA_HOSTING_WINDOW_CLASS.
	if os.Getenv("WT_SESSION") != "" {
		if getWindowClassName(fg) == "CASCADIA_HOSTING_WINDOW_CLASS" {
			return true, true
		}
	}

	// Other terminal emulators / integrated terminals (WezTerm, Alacritty, VS Code, Mintty, etc.).
	var fgPID uint32
	procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&fgPID)))
	if fgPID != 0 && getAncestorPIDs()[fgPID] {
		return true, true
	}

	return false, true
}

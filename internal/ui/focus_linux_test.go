//go:build linux

package ui

import "testing"

func TestLinuxFocusParsers(t *testing.T) {
	// Handles spaces and parens inside comm field
	ppid, ok := parseProcStatPPID("1234 (watui (test) helper) S 999 1234 999 0 -1")
	if !ok || ppid != 999 {
		t.Errorf("parseProcStatPPID() = (%d, %v), want (999, true)", ppid, ok)
	}

	winID, hasWin, parsed := parseXPropWindowID("_NET_ACTIVE_WINDOW(WINDOW): window id # 0x420000a\n")
	if !parsed || !hasWin || winID != "0x420000a" {
		t.Errorf("parseXPropWindowID active = (%q, %v, %v)", winID, hasWin, parsed)
	}

	_, hasWinZero, parsedZero := parseXPropWindowID("_NET_ACTIVE_WINDOW(WINDOW): window id # 0x0\n")
	if !parsedZero || hasWinZero {
		t.Errorf("expected 0x0 window to report parsed=true, hasWin=false; got (%v, %v)", hasWinZero, parsedZero)
	}

	fgPID, pidOK := parseXPropPID("_NET_WM_PID(CARDINAL) = 54321\n")
	if !pidOK || fgPID != 54321 {
		t.Errorf("parseXPropPID() = (%d, %v), want (54321, true)", fgPID, pidOK)
	}
}

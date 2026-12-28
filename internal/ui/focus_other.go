//go:build !windows && !linux && !darwin

package ui

// osTerminalFocused is a no-op on platforms without a native foreground window fallback,
// relying on Bubble Tea's DECSET 1004 focus reporting (tea.FocusMsg / tea.BlurMsg).
func osTerminalFocused() (focused bool, ok bool) {
	return true, false
}

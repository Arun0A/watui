//go:build !windows

package ui

// osTerminalFocused is a no-op on macOS and Linux, where Bubble Tea's
// DECSET 1004 focus reporting (tea.FocusMsg / tea.BlurMsg) works natively.
func osTerminalFocused() (focused bool, ok bool) {
	return true, false
}

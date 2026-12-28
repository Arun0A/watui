//go:build linux || darwin

package ui

import "testing"

func TestParseTmuxActiveOutput(t *testing.T) {
	cases := []struct {
		out         string
		wantFocused bool
		wantOK      bool
	}{
		{"1 1\n", true, true},
		{"0 1\n", false, true},
		{"1 0\n", false, true},
		{"0 0\n", false, true},
		{"bad", true, false},
		{"", true, false},
	}
	for _, tc := range cases {
		gotFocused, gotOK := parseTmuxActiveOutput(tc.out)
		if gotFocused != tc.wantFocused || gotOK != tc.wantOK {
			t.Errorf("parseTmuxActiveOutput(%q) = (%v, %v), want (%v, %v)",
				tc.out, gotFocused, gotOK, tc.wantFocused, tc.wantOK)
		}
	}
}

//go:build linux || darwin

package ui

import "testing"

func TestParseTmuxFocusHelpers(t *testing.T) {
	cases := []struct {
		out         string
		wantActive  bool
		wantSession string
		wantOK      bool
	}{
		{"1 1 main\n", true, "main", true},
		{"0 1 main\n", false, "main", true},
		{"1 0 4\n", false, "4", true},
		{"bad", true, "", false},
		{"", true, "", false},
	}
	for _, tc := range cases {
		gotActive, gotSess, gotOK := parseTmuxPaneState(tc.out)
		if gotActive != tc.wantActive || gotSess != tc.wantSession || gotOK != tc.wantOK {
			t.Errorf("parseTmuxPaneState(%q) = (%v, %q, %v), want (%v, %q, %v)",
				tc.out, gotActive, gotSess, gotOK, tc.wantActive, tc.wantSession, tc.wantOK)
		}
	}

	pids := parseTmuxClientPIDs("8538\n94251\ninvalid\n")
	if len(pids) != 2 || pids[0] != 8538 || pids[1] != 94251 {
		t.Errorf("parseTmuxClientPIDs() = %v, want [8538 94251]", pids)
	}
}

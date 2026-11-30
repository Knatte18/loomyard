// strayfiles_test.go covers the text of the stray-file line.

package gaterun

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStrayLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		stray []string
		// wantNamed are the quoted names the line holds, joined as the line joins them.
		wantNamed string
		wantRest  string
	}{
		{name: "OneFile", stray: []string{"a.lock"}, wantNamed: `"a.lock"`},
		{name: "ANameWithACommaAndANewlineIsEscaped", stray: []string{"a,b", "c\nd"}, wantNamed: `"a,b", "c\nd"`},
		{
			name:      "FilesPastTheCapAreCounted",
			stray:     []string{"f00", "f01", "f02", "f03", "f04", "f05", "f06", "f07", "f08", "f09", "f10", "f11"},
			wantNamed: `"f00", "f01", "f02", "f03", "f04", "f05", "f06", "f07", "f08", "f09"`,
			wantRest:  " and 2 more",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := "gate test: tier1 left new untracked files in the worktree: " + tt.wantNamed + tt.wantRest + "; "

			got := strayFilesLine("tier1", tt.stray)

			if !strings.HasPrefix(got, want) || !strings.Contains(got, "; way forward: ") || strings.Contains(got, "\n") {
				t.Errorf("strayFilesLine() = %q; want one line opening %q with a way forward", got, want)
			}
		})
	}
}

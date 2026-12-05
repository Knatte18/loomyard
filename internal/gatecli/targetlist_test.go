// targetlist_test.go covers how a stderr line names a list of targets: whole when short, counted by directory when long.

package gatecli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenderTargetList(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		targets   []string
		separator string
		want      string
	}{
		{
			name:      "ShortList_JoinedWhole",
			targets:   []string{"./a", "./b/..."},
			separator: ", ",
			want:      "./a, ./b/...",
		},
		{
			name:      "LimitReached_JoinedWhole",
			targets:   []string{"./a", "./b", "./c", "./d", "./e", "./f", "./g", "./h"},
			separator: " ",
			want:      "./a ./b ./c ./d ./e ./f ./g ./h",
		},
		{
			name: "LongList_CountedPerDirectoryBelowTheCommonOne",
			targets: []string{
				"./internal/a", "./internal/b/...", "./cmd/lym", "./internal/c", "./internal/d",
				"./internal/e/f", "./cmd/lymfarm", "./internal/g", "./internal/h",
			},
			separator: " ",
			want:      "9 targets (2 under ./cmd, 7 under ./internal)",
		},
		{
			name: "ImportPaths_CountedBelowTheirModule",
			targets: []string{
				"example.com/m/internal/a", "example.com/m/internal/b", "example.com/m/internal/c",
				"example.com/m/internal/d", "example.com/m/internal/e", "example.com/m/internal/f",
				"example.com/m/internal/g", "example.com/m/cmd/x", "example.com/m",
			},
			separator: ", ",
			want:      "9 targets (1 under example.com/m, 1 under example.com/m/cmd, 7 under example.com/m/internal)",
		},
		{
			name: "TooManyDirectories_CountedUnderTheCommonOne",
			targets: []string{
				"./internal/a", "./internal/b", "./internal/c", "./internal/d", "./internal/e",
				"./internal/f", "./internal/g", "./internal/h", "./internal/i",
			},
			separator: " ",
			want:      "9 targets under ./internal",
		},
		{
			name:      "NoCommonDirectory_CountAlone",
			targets:   []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"},
			separator: " ",
			want:      "9 targets",
		},
		{
			name: "AbsoluteTargetsInManyTopDirectories_CountAlone",
			targets: []string{
				"/a/x", "/b/x", "/c/x", "/d/x", "/e/x", "/f/x", "/g/x", "/h/x", "/i/x",
			},
			separator: " ",
			want:      "9 targets",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := renderTargetList(tt.targets, tt.separator, "targets"); got != tt.want {
				t.Errorf("renderTargetList(%q, %q) = %q; want %q", tt.targets, tt.separator, got, tt.want)
			}
		})
	}
}

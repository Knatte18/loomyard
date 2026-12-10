// launch_test.go pins the arguments of the "code" command that Launch runs.

package vscode

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLaunchArgumentsCarryNoFlag pins that a launch passes the target and its files alone,
// so no flag such as --disable-workspace-trust lifts VS Code's restricted mode on an untrusted folder.
func TestLaunchArgumentsCarryNoFlag(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		target string
		files  []string
		want   []string
	}{
		{"FolderAlone", "/hub/task/src", nil, []string{"/hub/task/src"}},
		{"FolderWithFiles", "/hub/task/src", []string{"/hub/task/src/a.md", "/hub/task/src/b.md"}, []string{"/hub/task/src", "/hub/task/src/a.md", "/hub/task/src/b.md"}},
		{"WorkspaceFile", "/hub/repo.code-workspace", nil, []string{"/hub/repo.code-workspace"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := launchArguments(tt.target, tt.files); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("launchArguments(%q, %q) = %q; want %q", tt.target, tt.files, got, tt.want)
			}
		})
	}
}

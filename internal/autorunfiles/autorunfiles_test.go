// autorunfiles_test.go pins the match of repository paths against the autorun file list.

package autorunfiles_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/autorunfiles"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTouched pins which repository paths count as autorun files, at the root and nested, and which do not.
func TestTouched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		paths []string
		want  []string
	}{
		{"RootFiles", []string{".vscode/tasks.json", ".vscode/settings.json", ".envrc"}, []string{".vscode/tasks.json", ".vscode/settings.json", ".envrc"}},
		{"NestedFiles", []string{"web/.vscode/tasks.json", "tools/app/.envrc"}, []string{"web/.vscode/tasks.json", "tools/app/.envrc"}},
		{"IdeaDirectoryAtAnyDepth", []string{".idea/runConfigurations/app.xml", "svc/.idea/workspace.xml"}, []string{".idea/runConfigurations/app.xml", "svc/.idea/workspace.xml"}},
		{"CaseInsensitive", []string{".VSCode/Tasks.json", ".EnvRC"}, []string{".VSCode/Tasks.json", ".EnvRC"}},
		{"DirectoryOfAFilePattern", []string{".vscode", "web/.VSCode"}, []string{".vscode", "web/.VSCode"}},
		{"OrderKept", []string{"main.go", ".envrc", "README.md", ".vscode/settings.json"}, []string{".envrc", ".vscode/settings.json"}},
		{"Lookalikes", []string{".vscode/extensions.json", ".vscode/launch.json", "docs/envrc", ".envrc.example", "my.idea/x.xml", "vscode/tasks.json", "tasks.json"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := autorunfiles.Touched(tt.paths); !slices.Equal(got, tt.want) {
				t.Errorf("Touched(%q) = %q; want %q", tt.paths, got, tt.want)
			}
		})
	}
}

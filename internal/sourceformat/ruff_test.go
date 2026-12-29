// ruff_test.go covers which ruff the ruff-format formatter kind picks for each file, and the skips it names.

package sourceformat

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRuffRuns is not parallel, since each case sets PATH.
func TestRuffRuns(t *testing.T) {
	tiergate.Require(t, 0)
	venvRuff, pathRuff := ".venv/bin/ruff", "ruff"
	if runtime.GOOS == "windows" {
		venvRuff, pathRuff = ".venv/Scripts/ruff.exe", "ruff.exe"
	}
	// run is one expected run; its program is a slash path under the worktree, or empty for the ruff on PATH.
	type run struct {
		program string
		files   []string
	}
	tests := []struct {
		name string
		// present are the files the worktree holds beside the formatted ones.
		present   []string
		onPath    bool
		files     []string
		wantRuns  []run
		wantSkips []toolSkip
	}{
		{
			name:    "EachFile_TakesTheRuffOfItsNearestProject",
			present: []string{venvRuff, "a/pyproject.toml", "a/" + venvRuff, "b/pyproject.toml", "b/" + venvRuff},
			onPath:  true,
			files:   []string{"a/src/x.py", "top.py", "b/y.py", "a/z.py"},
			wantRuns: []run{
				{"a/" + venvRuff, []string{"a/src/x.py", "a/z.py"}},
				{venvRuff, []string{"top.py"}},
				{"b/" + venvRuff, []string{"b/y.py"}},
			},
		},
		{
			name:     "AWorkspaceMember_TakesTheRuffOfTheProjectAboveIt",
			present:  []string{"ws/pyproject.toml", "ws/" + venvRuff, "ws/member/pyproject.toml"},
			onPath:   true,
			files:    []string{"ws/member/x.py"},
			wantRuns: []run{{"ws/" + venvRuff, []string{"ws/member/x.py"}}},
		},
		{
			name:     "AProjectWithNoVenv_BesideARootVenvWithoutAProject_TakesTheRuffOnPath",
			present:  []string{"a/pyproject.toml", ".venv/pyvenv.cfg"},
			onPath:   true,
			files:    []string{"a/x.py"},
			wantRuns: []run{{"", []string{"a/x.py"}}},
		},
		{
			name:      "AProjectWithNoVenv_AndNoRuffOnPath_IsSkipped",
			present:   []string{"a/pyproject.toml"},
			files:     []string{"a/x.py", "a/y.py"},
			wantSkips: []toolSkip{{reason: "a/" + venvRuff + " is absent and no ruff program is on PATH", files: 2}},
		},
		{
			name:    "AVenvWithoutRuff_AndAFileOutsideAnyProject_LeaveTheRuffOnPathUnused",
			present: []string{"a/pyproject.toml", "a/.venv/pyvenv.cfg"},
			onPath:  true,
			files:   []string{"a/x.py", "top.py"},
			wantSkips: []toolSkip{
				{reason: "a/" + venvRuff + " is absent", files: 1},
				{reason: venvRuff + " is absent", files: 1},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, pathDir := t.TempDir(), t.TempDir()
			write := func(full string) {
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
				if err := os.WriteFile(full, nil, 0o755); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}
			for _, name := range tt.present {
				write(filepath.Join(root, filepath.FromSlash(name)))
			}
			if tt.onPath {
				write(filepath.Join(pathDir, pathRuff))
			}
			t.Setenv("PATH", pathDir)
			var wantRuns []toolRun
			for _, want := range tt.wantRuns {
				program := filepath.Join(pathDir, pathRuff)
				if want.program != "" {
					program = filepath.Join(root, filepath.FromSlash(want.program))
				}
				wantRuns = append(wantRuns, toolRun{program: program, args: []string{"format", "--force-exclude"}, files: want.files})
			}

			runs, skips := ruffRuns(root, tt.files)

			if !reflect.DeepEqual(runs, wantRuns) {
				t.Errorf("ruffRuns(%q) runs = %v; want %v", tt.files, runs, wantRuns)
			}
			if !reflect.DeepEqual(skips, tt.wantSkips) {
				t.Errorf("ruffRuns(%q) skips = %v; want %v", tt.files, skips, tt.wantSkips)
			}
		})
	}
}

//go:build !windows

// prebuild_integration_test.go drives PrebuildLym with real go runs over a module of its own.
// A wrapper logs each go subcommand and passes it on, so the test shows which changes make the store build again.

package gaterun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPrebuildLymKeyedBySource(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	// writeFiles writes each file of files, keyed by its path relative to root.
	writeFiles := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for name, content := range files {
			path := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	const mainSource = "package main\n\nimport (\n\t_ \"embed\"\n\t\"fmt\"\n)\n\n//go:embed stamp.txt\nvar stamp string\n\nfunc main() { fmt.Print(stamp) }\n"
	const firstStamp = "abc123 modified=false"
	tests := []struct {
		name string
		// changed are the files written between the two prebuilds, keyed by their path relative to the module root.
		changed map[string]string
		// stamp is the second prebuild's stamp.
		stamp string
		// wantBuild reports whether the second prebuild runs go build.
		wantBuild bool
		// editsDuringFirstBuild makes the wrapper append a declaration to the compiled file as the first build starts.
		editsDuringFirstBuild bool
	}{
		{name: "UnchangedSourceReusesTheBuild", stamp: firstStamp},
		{name: "EditedTestFileReusesTheBuild", changed: map[string]string{"cmd/lym/main_test.go": "package main\n"}, stamp: firstStamp},
		{name: "EditedSourceBuildsAgain", changed: map[string]string{"cmd/lym/main.go": mainSource + "\nvar unused int\n"}, stamp: firstStamp, wantBuild: true},
		{name: "EditedEmbeddedFileBuildsAgain", changed: map[string]string{"cmd/lym/stamp.txt": "two"}, stamp: firstStamp, wantBuild: true},
		{name: "OtherStampBuildsAgain", stamp: "def456 modified=true", wantBuild: true},
		{name: "UnknownStampBuildsAgain", wantBuild: true},
		// The edit is undone before the second prebuild, which then has the first key's source again.
		{name: "SourceEditedDuringTheBuildIsNotIndexed", editsDuringFirstBuild: true, changed: map[string]string{"cmd/lym/main.go": mainSource}, stamp: firstStamp, wantBuild: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeFiles(t, root, map[string]string{"go.mod": "module prebuildfixture\n\ngo 1.22\n", "cmd/lym/main.go": mainSource, "cmd/lym/stamp.txt": "one"})
			calls := filepath.Join(t.TempDir(), "calls")
			wrapper := filepath.Join(t.TempDir(), "go")
			script := "#!/bin/sh\necho \"$1\" >> '" + calls + "'\n"
			if tt.editsDuringFirstBuild {
				marker := filepath.Join(t.TempDir(), "edited")
				script += "if [ \"$1\" = build ] && [ ! -e '" + marker + "' ]; then\n" +
					"touch '" + marker + "'\nprintf '\\nvar unused int\\n' >> '" + filepath.Join(root, "cmd", "lym", "main.go") + "'\nfi\n"
			}
			script += "exec '" + goBinary + "' \"$@\"\n"
			// No process forks while the wrapper is open for writing:
			// a child forked then holds the write until it execs, and a start of the wrapper fails with "text file busy".
			syscall.ForkLock.RLock()
			err := os.WriteFile(wrapper, []byte(script), 0o755)
			syscall.ForkLock.RUnlock()
			if err != nil {
				t.Fatal(err)
			}
			build := LymBuild{GoBinary: wrapper, Root: root, Parallel: 1, StoreDir: filepath.Join(t.TempDir(), "store"), PipeWait: DefaultPipeWaitDelay, Stamp: firstStamp}

			// held reports whether a run holds the stored binary at path.
			held := func(path string) bool {
				t.Helper()
				guard, free, err := lock.TryAcquireWriteLock(path + PrebuiltHoldSuffix)
				if err != nil {
					t.Fatal(err)
				}
				if !free {
					return true
				}
				if err := guard.Release(); err != nil {
					t.Fatal(err)
				}
				return false
			}

			first, releaseFirst, err := PrebuildLym(context.Background(), build)
			if err != nil {
				t.Fatalf("PrebuildLym() first error = %v", err)
			}
			if !held(first) {
				t.Error("the first PrebuildLym() holds no binary; want its build held until its cleanup")
			}
			writeFiles(t, root, tt.changed)
			if err := os.Remove(calls); err != nil {
				t.Fatal(err)
			}
			build.Stamp = tt.stamp
			second, releaseSecond, err := PrebuildLym(context.Background(), build)
			if err != nil {
				t.Fatalf("PrebuildLym() second error = %v", err)
			}
			releaseFirst()
			if !held(second) {
				t.Error("the second PrebuildLym() holds no binary once the first is cleaned up; want its own hold")
			}
			releaseSecond()
			if held(second) {
				t.Error("the binary is still held after every cleanup; want it free")
			}

			logged, err := os.ReadFile(calls)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			subcommands := strings.Fields(string(logged))
			if built := slices.Contains(subcommands, "build"); built != tt.wantBuild {
				t.Errorf("second PrebuildLym() ran go %q; want a go build %t", subcommands, tt.wantBuild)
			}
			if !tt.wantBuild && second != first {
				t.Errorf("second PrebuildLym() = %q; want the first build's %q", second, first)
			}
		})
	}
}

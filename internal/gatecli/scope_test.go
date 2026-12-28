// scope_test.go covers how a --card scope joins a module's main packages to the cards' packages,
// which watched tests a run skips by name, which of the guard step's it drops when the changes leave them alone,
// and which tests the guard step finds replaying a recording, needing no process and no hub.

package gatecli

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordingTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	replaying := fmt.Sprintf("package a\n\nimport (\n\t\"testing\"\n\n\t%q\n\t\"example.com/m/internal/testkit/tmuxrec\"\n)\n\n"+
		"func TestReplay(t *testing.T) {\n\ttiergate.Require(t, 0)\n\t_ = tmuxrec.Shortname\n}\n\n"+
		"func TestRecordReal(t *testing.T) {\n\ttiergate.Require(t, 2)\n}\n\n"+
		"func TestMain(m *testing.M) {}\n", impactset.RequireImportPath)
	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{
		"a/replay_test.go": replaying,
		"a/plain_test.go":  "package a\n\nimport \"testing\"\n\nfunc TestPlain(t *testing.T) {}\n",
		"b/gh_test.go":     "//go:build tier1\n\npackage b\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/internal/testkit/ghrec\"\n)\n\nfunc TestGitHub(t *testing.T) { _ = ghrec.X }\n",
		"b/bad_test.go":    "package b\n\nfunc (\n",
		"c/replay_test.go": replaying,
		"d/helper_test.go": "package d\n\nimport recording \"example.com/m/internal/testkit/tmuxrec\"\n\nfunc world() { _ = recording.X }\n\nfunc plain() {}\n",
		"d/mid_test.go":    "package d\n\nfunc fixture() { world() }\n",
		"d/user_test.go": "package d\n\nimport \"testing\"\n\nfunc TestCallsTheHelper(t *testing.T) { world() }\n\n" +
			"func TestCallsThroughAnotherHelper(t *testing.T) { fixture() }\n\nfunc TestCallsAPlainHelper(t *testing.T) { plain() }\n",
	})

	got := recordingTests(root, []string{"./a", "./b", "./d", "./gone"})
	want := map[string][]gatecore.GuardTest{
		"a": {{Name: "TestReplay", Tier: 0}},
		"b": {{Name: "TestGitHub", Tier: 1}},
		"d": {{Name: "TestCallsTheHelper", Tier: 0}, {Name: "TestCallsThroughAnotherHelper", Tier: 0}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("recordingTests() = %+v; want %+v", got, want)
	}
}

func TestDropUnconcernedWatched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const root = "/worktree"
	tests := []struct {
		name        string
		guardDir    string
		changesRead bool
		changed     []string
		want        []string
	}{
		{"UnreadChangesKeepEveryGuard", ".", false, nil, []string{"TestPlainGuard", "TestWatchedGuard"}},
		{"RootModuleChangeMatchingTheWatchKeepsIt", ".", true, []string{"p/x_linux.go"}, []string{"TestPlainGuard", "TestWatchedGuard"}},
		{"RootModuleChangeToTheTestFileKeepsIt", ".", true, []string{"p/p_test.go"}, []string{"TestPlainGuard", "TestWatchedGuard"}},
		{"RootModuleChangeOutsideTheWatchDropsIt", ".", true, []string{"docs.md"}, []string{"TestPlainGuard"}},
		{"NestedModuleChangeMatchingTheWatchKeepsIt", "mod", true, []string{"mod/p/x_linux.go"}, []string{"TestPlainGuard", "TestWatchedGuard"}},
		{"NestedModuleChangeOutsideTheWatchDropsIt", "mod", true, []string{"mod/docs.md"}, []string{"TestPlainGuard"}},
		{"ChangeOutsideTheNestedModuleDropsIt", "mod", true, []string{"p/x_linux.go"}, []string{"TestPlainGuard"}},
		{"NoChangeDropsIt", "mod", true, nil, []string{"TestPlainGuard"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			guards := map[string][]gatecore.GuardTest{"p": {{Name: "TestWatchedGuard"}, {Name: "TestPlainGuard"}}}
			watched := map[string][]impactset.WatchedTest{"p": {{Name: "TestWatchedGuard", File: "p/p_test.go", Patterns: []string{"*_linux.go"}}}}
			dropUnconcernedWatched(guards, watched, moduleRelative(root, tt.guardDir, tt.changed), tt.changesRead)
			var names []string
			for _, test := range guards["p"] {
				names = append(names, test.Name)
			}
			slices.Sort(names)
			if !slices.Equal(names, tt.want) {
				t.Errorf("guards after the drop = %q; want %q", names, tt.want)
			}
		})
	}
}

func TestWatchedSkip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const watched = "import \"testing\"\n\n//lym:watch *.sql\nfunc TestShared(t *testing.T) {}\n\n//lym:watch *.sql\nfunc TestAlone(t *testing.T) {}\n"
	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{
		"a/a_test.go": "package a\n\n" + watched,
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {}\n\nfunc TestSharedNot(t *testing.T) {}\n",
		"c/c_test.go": "package c\n\n" + watched,
		"d/d_test.go": "package d\n\nimport \"testing\"\n\n//lym:watch *.md\nfunc TestShared(t *testing.T) {}\n",
		"e/e_test.go": "package e\n\n" + watched,
		// The external test package of the same directory.
		"e/x_test.go": "package e_test\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {}\n",
	})
	tests := []struct {
		name    string
		dirs    []string
		changed []string
		want    []string
	}{
		{"EveryPackageLeavesItsTestAlone", []string{"a", "c"}, []string{"x.go"}, []string{"TestAlone", "TestShared"}},
		{"AnUnmarkedTestOfTheNameInAnotherPackageRuns", []string{"a", "b", "c"}, []string{"x.go"}, []string{"TestAlone"}},
		{"AConcernedTestOfTheNameInAnotherPackageRuns", []string{"a", "d"}, []string{"x.md"}, []string{"TestAlone"}},
		{"APackageOutsideTheRunDoesNotCount", []string{"a"}, []string{"x.go"}, []string{"TestAlone", "TestShared"}},
		{"AnUnmarkedTestOfTheNameInTheSameDirectorysExternalPackageRuns", []string{"e"}, []string{"x.go"}, []string{"TestAlone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := watchedSkip(root, tt.dirs, tt.changed)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("watchedSkip(%q, %q) = %q, %v; want %q", tt.dirs, tt.changed, got, err, tt.want)
			}
		})
	}
}

func TestWithMainPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		modules []moduleTargets
		dir     string
		mains   []string
		want    []moduleTargets
	}{
		{
			name:    "NoMains",
			modules: []moduleTargets{{dir: ".", targets: []string{"./lib"}}},
			dir:     ".",
			want:    []moduleTargets{{dir: ".", targets: []string{"./lib"}}},
		},
		{
			name:    "AddedToTheModuleTheCardsName",
			modules: []moduleTargets{{dir: ".", targets: []string{"./lib"}}},
			dir:     ".",
			mains:   []string{"./tool"},
			want:    []moduleTargets{{dir: ".", targets: []string{"./lib", "./tool"}}},
		},
		{
			name:    "ListedOnceWhenTheCardsAlreadyNameIt",
			modules: []moduleTargets{{dir: ".", targets: []string{"./tool", "./lib"}}},
			dir:     ".",
			mains:   []string{"./tool", "./cmd/other"},
			want:    []moduleTargets{{dir: ".", targets: []string{"./tool", "./lib", "./cmd/other"}}},
		},
		{
			name:    "ModuleTheCardsLeaveOutJoinsLast",
			modules: []moduleTargets{{dir: "nested", targets: []string{"./n"}}},
			dir:     ".",
			mains:   []string{"./tool"},
			want: []moduleTargets{
				{dir: "nested", targets: []string{"./n"}},
				{dir: ".", targets: []string{"./tool"}},
			},
		},
		{
			name:    "ModuleDirMatchedAfterCleaning",
			modules: []moduleTargets{{dir: "./sub/", targets: []string{"./a"}}},
			dir:     "sub",
			mains:   []string{"./b"},
			want:    []moduleTargets{{dir: "./sub/", targets: []string{"./a", "./b"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := withMainPackages(tt.modules, tt.dir, tt.mains); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("withMainPackages() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

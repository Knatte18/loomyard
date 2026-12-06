// scope_test.go covers how a --card scope joins a module's main packages to the cards' packages.
// It also covers which watched guard tests the guard step drops when the changes leave them alone.
// It needs no process and no hub.

package gatecli

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

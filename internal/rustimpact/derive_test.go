// derive_test.go covers the crates a change selects over a workspace built by hand, and the words that select them.

package rustimpact_test

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/rustimpact"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeriveChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	workspace := rustimpact.Workspace{Root: ".", Members: []rustimpact.Member{
		{Name: "app", Version: "0.1.0", Claims: []string{"src", "tests", "build.rs"}, Dependencies: []string{"shapes"}},
		{Name: "shapes", Version: "0.1.0", Claims: []string{"crates/shapes"}, Dependencies: []string{"units"}},
		{Name: "units", Version: "0.2.0", Claims: []string{"crates/units"}},
		{Name: "tools", Version: "0.1.0", Claims: []string{"crates/tools"}, Dependencies: []string{"units"}},
		{Name: "nested", Version: "0.1.0", Claims: []string{"crates/shapes/nested", "crates/tools/shared/x.rs"}},
	}}
	tests := []struct {
		name    string
		changed []string
		want    rustimpact.Scope
		// wantTargets are the cargo words a narrowed tier's {targets} takes, unchecked when nil.
		wantTargets []string
	}{
		{
			name:    "ALeafCrate_SelectsItAndEveryDependent",
			changed: []string{"crates/units/src/lib.rs"},
			want:    rustimpact.Scope{Packages: []string{"app@0.1.0", "shapes@0.1.0", "tools@0.1.0", "units@0.2.0"}},
			wantTargets: []string{
				"--package=app@0.1.0", "--package=shapes@0.1.0", "--package=tools@0.1.0", "--package=units@0.2.0",
			},
		},
		{name: "ATopCrate_SelectsItAlone", changed: []string{"src/main.rs", "tests/it.rs"}, want: rustimpact.Scope{Packages: []string{"app@0.1.0"}}},
		{name: "ARootBuildScript_SelectsTheRootPackage", changed: []string{"build.rs"}, want: rustimpact.Scope{Packages: []string{"app@0.1.0"}}},
		{
			name:    "AMemberManifestOrFixture_SelectsTheMember",
			changed: []string{"crates/tools/Cargo.toml", "crates/tools/fixtures/data.json"},
			want:    rustimpact.Scope{Packages: []string{"tools@0.1.0"}},
		},
		{name: "ANestedMember_OwnsItsOwnFiles", changed: []string{"crates/shapes/nested/src/lib.rs"}, want: rustimpact.Scope{Packages: []string{"nested@0.1.0"}}},
		{
			name:    "AFileClaimedUnderAnotherMember_SelectsBoth",
			changed: []string{"crates/tools/shared/x.rs"},
			want:    rustimpact.Scope{Packages: []string{"nested@0.1.0", "tools@0.1.0"}},
		},
		{name: "AModuleNamedLikeAToolPath_IsSource", changed: []string{"src/target/mod.rs"}, want: rustimpact.Scope{Packages: []string{"app@0.1.0"}}},
		{
			name:    "TheWorkspaceLock_Whole",
			changed: []string{"src/lib.rs", "Cargo.lock"},
			want:    rustimpact.Scope{Whole: true, Fallback: "Cargo.lock configures the whole workspace"},
		},
		{
			name:    "TheWorkspaceManifest_Whole",
			changed: []string{"Cargo.toml"},
			want:    rustimpact.Scope{Whole: true, Fallback: "Cargo.toml configures the whole workspace"},
		},
		{
			name:    "AFileNoMemberOwns_Whole",
			changed: []string{".cargo/config.toml"},
			want:    rustimpact.Scope{Whole: true, Fallback: ".cargo/config.toml lies in no workspace member"},
		},
		{name: "ToolOutputAndInertFiles_Empty", changed: []string{"target/debug/build/out.rs", "crates/units/README.md"}},
		{name: "AnotherLanguagesFileInNoMember_Empty", changed: []string{"scripts/release.py"}},
		{
			name:    "AnotherLanguagesFileInAMember_SelectsTheMember",
			changed: []string{"scripts/release.py", "crates/tools/generate.py"},
			want:    rustimpact.Scope{Packages: []string{"tools@0.1.0"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := rustimpact.DeriveChanges(workspace, tt.changed, rustRow, testRules)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DeriveChanges(%q) mismatch (-want +got):\n%s", tt.changed, diff)
			}
			if tt.wantTargets != nil && !slices.Equal(got.Targets(), tt.wantTargets) {
				t.Errorf("DeriveChanges(%q).Targets() = %q; want %q", tt.changed, got.Targets(), tt.wantTargets)
			}
		})
	}

	for at, want := range map[string][]string{
		"crates/units":               {"units@0.2.0"},
		"crates/units/src/lib.rs":    {"units@0.2.0"},
		"src":                        {"app@0.1.0"},
		"crates/shapes":              {"nested@0.1.0", "shapes@0.1.0"},
		"crates/shapes/nested/tests": {"nested@0.1.0"},
		"crates/tools/shared/x.rs":   {"nested@0.1.0", "tools@0.1.0"},
		".":                          {"app@0.1.0", "nested@0.1.0", "shapes@0.1.0", "tools@0.1.0", "units@0.2.0"},
		"crates/unit":                nil,
		"docs/guide.md":              nil,
	} {
		if got := workspace.PackagesAt(at).Packages; !slices.Equal(got, want) {
			t.Errorf("PackagesAt(%q).Packages = %q; want %q", at, got, want)
		}
	}
}

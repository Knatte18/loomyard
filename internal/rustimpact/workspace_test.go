// workspace_test.go covers the workspace read from literal `cargo metadata` output, with no cargo.

package rustimpact_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/rustimpact"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestParseMetadata pins each member's version, claims and dependencies as read from cargo's output.
// Its member app keeps a target under shapes' directory, and depends on shapes by name alone and on tools by path.
func TestParseMetadata(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const output = `{"workspace_root": "/repo", "packages": [
		{"name": "app", "version": "0.1.0", "manifest_path": "/repo/app/Cargo.toml",
		 "dependencies": [{"name": "shapes"}, {"name": "tools", "path": "/repo/tools"}, {"name": "serde"}],
		 "targets": [{"src_path": "/repo/app/../shapes/shared/x.rs"}]},
		{"name": "shapes", "version": "0.2.0", "manifest_path": "/repo/shapes/Cargo.toml", "dependencies": [], "targets": []},
		{"name": "tools", "version": "0.3.0", "manifest_path": "/repo/tools/Cargo.toml", "dependencies": [], "targets": []}
	]}`
	want := rustimpact.Workspace{Root: ".", Members: []rustimpact.Member{
		{Name: "app", Version: "0.1.0", Claims: []string{"app", "shapes/shared/x.rs"}, Dependencies: []string{"shapes", "tools"}},
		{Name: "shapes", Version: "0.2.0", Claims: []string{"shapes"}},
		{Name: "tools", Version: "0.3.0", Claims: []string{"tools"}},
	}}
	got, err := rustimpact.ParseMetadata([]byte(output), "/repo")
	if err != nil {
		t.Fatalf("ParseMetadata() error = %v; want nil", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ParseMetadata() mismatch (-want +got):\n%s", diff)
	}
}

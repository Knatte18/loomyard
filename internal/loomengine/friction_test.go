// friction_test.go — untagged Tier-1 unit tests for LoomDurableDir, LoomFrictionDir and the friction archive names.
// They need no live hub or other process and no network.

package loomengine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLoomFrictionPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	l := &lymcwd.Location{
		HubPath:      filepath.Join("home", "user", "repo-LYMHUB"),
		WorktreeName: "repo",
		AnchorRel:    filepath.Join("sub", "dir"),
	}

	wantDurable := filepath.Join(l.AnchorPath(), lymdirs.LymDirName, "loom")
	if got := LoomDurableDir(l); got != wantDurable {
		t.Errorf("LoomDurableDir() = %q; want %q", got, wantDurable)
	}
	if got := LoomDurableDirRel(); got != filepath.Join(lymdirs.LymDirName, "loom") {
		t.Errorf("LoomDurableDirRel() = %q; want %q", got, filepath.Join(lymdirs.LymDirName, "loom"))
	}
	if got := strings.TrimPrefix(LoomDurableDir(l), l.AnchorPath()+string(filepath.Separator)); got != LoomDurableDirRel() {
		t.Errorf("LoomDurableDir() suffix = %q; want LoomDurableDirRel() = %q", got, LoomDurableDirRel())
	}

	wantFriction := filepath.Join(wantDurable, "friction")
	if got := LoomFrictionDir(l); got != wantFriction {
		t.Errorf("LoomFrictionDir() = %q; want %q", got, wantFriction)
	}
	if got := LoomFrictionDir(l); filepath.Dir(got) != LoomDurableDir(l) {
		t.Errorf("LoomFrictionDir() = %q; want its parent to equal LoomDurableDir() = %q", got, LoomDurableDir(l))
	}

	if got, want := LoomFrictionDirRel(), filepath.Join(LoomDurableDirRel(), "friction"); got != want {
		t.Errorf("LoomFrictionDirRel() = %q; want %q", got, want)
	}
	if got := strings.TrimPrefix(LoomFrictionDir(l), l.AnchorPath()+string(filepath.Separator)); got != LoomFrictionDirRel() {
		t.Errorf("LoomFrictionDir() suffix = %q; want LoomFrictionDirRel() = %q", got, LoomFrictionDirRel())
	}
	for name, want := range map[string]bool{
		"friction-20261012-120446":   true,
		"friction-20261012-120446-2": true,
		"friction":                   false,
		"friction-":                  false,
		"plan":                       false,
	} {
		if got := IsLoomFrictionArchive(name); got != want {
			t.Errorf("IsLoomFrictionArchive(%q) = %v; want %v", name, got, want)
		}
	}
}

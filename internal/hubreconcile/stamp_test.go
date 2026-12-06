// stamp_test.go covers the build key, the stamp file round trip, the stamp and lock paths,
// and the stamp's say over whether a walk takes the hub lock, with the warning logged when it times out.

package hubreconcile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBuildKey_DiffersOnEveryInput verifies each input moves the key and equal inputs agree.
func TestBuildKey_DiffersOnEveryInput(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	base := BuildKey(buildvcs.Identity{Revision: "abc", Modified: false}, "fp")
	cases := []struct {
		name string
		id   buildvcs.Identity
		fp   string
		same bool
	}{
		{"equal inputs", buildvcs.Identity{Revision: "abc"}, "fp", true},
		{"changed revision", buildvcs.Identity{Revision: "abd"}, "fp", false},
		{"flipped modified flag", buildvcs.Identity{Revision: "abc", Modified: true}, "fp", false},
		{"changed fingerprint", buildvcs.Identity{Revision: "abc"}, "fq", false},
		{"fields shifted across the boundary", buildvcs.Identity{Revision: "ab"}, "cfp", false},
	}
	for _, tc := range cases {
		if got := BuildKey(tc.id, tc.fp) == base; got != tc.same {
			t.Errorf("%s: key equal to base = %v, want %v", tc.name, got, tc.same)
		}
	}
}

// TestStamp_ReadWrite verifies that an absent stamp is not found without error,
// and that a written stamp round-trips all three fields.
func TestStamp_ReadWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "build-stamp.json")
	if _, found, err := readStamp(path); found || err != nil {
		t.Fatalf("readStamp(absent) = found %v, err %v; want not found, nil", found, err)
	}

	want := stamp{BuildKey: "key", Identity: buildvcs.Identity{Revision: "abc", Modified: true}}
	if err := writeStamp(path, want); err != nil {
		t.Fatalf("writeStamp: %v", err)
	}
	got, found, err := readStamp(path)
	if err != nil || !found {
		t.Fatalf("readStamp = found %v, err %v; want found, nil", found, err)
	}
	if got != want {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

// TestGeometry_Paths verifies the stamp and lock sit side by side under the never-tracked mirror of the config dir.
func TestGeometry_Paths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	geom := Geometry{BoardDir: filepath.Join("hub", fabriclayout.BoltDirName)}
	if got, want := geom.StampPath(), filepath.Join("hub", fabriclayout.BoltDirName, ".lym", "config", "build-stamp.json"); got != want {
		t.Errorf("StampPath = %q, want %q", got, want)
	}
	if got, want := geom.LockPath(), filepath.Join("hub", fabriclayout.BoltDirName, ".lym", "config", "reconcile.lock"); got != want {
		t.Errorf("LockPath = %q, want %q", got, want)
	}
}

// holdHubLock creates the hub lock of geom and holds it until the test ends.
func holdHubLock(t *testing.T, geom Geometry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(geom.LockPath()), 0o755); err != nil {
		t.Fatalf("mkdir lock dir: %v", err)
	}
	held, err := lock.AcquireWriteLock(geom.LockPath())
	if err != nil {
		t.Fatalf("hold lock: %v", err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// TestEnsure_HeldLockTimesOutUnlessTheStampIsCurrent drives Ensure with the hub lock held.
// A stamp naming the running build over every per-worktree module's repo default returns at once, without the lock.
// An absent stamp, another build's stamp or a repo default deleted after the stamp makes the walk wait for the lock.
// That walk times out with *LockTimeoutError naming the lock and leaves the stamp as it was.
// EnsureOrWarn over the same lock logs a warning naming the lock and the way forward.
// The logger's output is process-global, so this test does not call t.Parallel.
func TestEnsure_HeldLockTimesOutUnlessTheStampIsCurrent(t *testing.T) {
	tiergate.Require(t, 0)

	running := runningStamp()
	tests := []struct {
		name        string
		stamp       *stamp
		dropDefault bool
		wantTimeout bool
	}{
		{name: "NoStamp", wantTimeout: true},
		{name: "AnotherBuildsStamp", stamp: &stamp{BuildKey: "an older build"}, wantTimeout: true},
		{name: "ARepoDefaultDeletedAfterTheStamp", stamp: &running, dropDefault: true, wantTimeout: true},
		{name: "TheRunningBuildsStamp", stamp: &running},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			geom := Geometry{BoardDir: t.TempDir(), WorktreePath: t.TempDir()}
			dropped := false
			for _, module := range configreg.Modules() {
				if module.HubWide {
					continue
				}
				if tt.dropDefault && !dropped {
					dropped = true
					continue
				}
				writeConfigFile(t, configengine.ConfigFile(geom.BoardDir, module.Name), configengine.SparseBaseHeader)
			}
			if tt.stamp != nil {
				if err := writeStamp(geom.StampPath(), *tt.stamp); err != nil {
					t.Fatalf("writeStamp() = %v; want nil", err)
				}
			}
			holdHubLock(t, geom)

			err := Ensure(geom, Options{LockWait: 50 * time.Millisecond})

			if !tt.wantTimeout {
				if err != nil {
					t.Errorf("Ensure() over the running build's stamp = %v; want nil without waiting for the lock", err)
				}
				return
			}
			var timeoutErr *LockTimeoutError
			if !errors.As(err, &timeoutErr) || timeoutErr.Path != geom.LockPath() {
				t.Fatalf("Ensure() error = %v; want *LockTimeoutError for %s", err, geom.LockPath())
			}
			got, found, err := readStamp(geom.StampPath())
			if err != nil || found != (tt.stamp != nil) || found && got != *tt.stamp {
				t.Errorf("readStamp() after the timeout = (%+v, found %v, err %v); want the stamp left as it was", got, found, err)
			}
		})
	}

	geom := Geometry{BoardDir: t.TempDir(), WorktreePath: t.TempDir()}
	holdHubLock(t, geom)
	logs := logcapture.Capture(t)
	EnsureOrWarn(geom, Options{LockWait: 50 * time.Millisecond})
	for _, want := range []string{geom.LockPath(), "re-run this verb once the reconcile can finish, or run a start verb to retry it", "`lym beam start`"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("EnsureOrWarn log lacks %q:\n%s", want, logs.String())
		}
	}
}

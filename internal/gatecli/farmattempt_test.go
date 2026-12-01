// farmattempt_test.go covers the request a farm attempt renders for the farm.
// Nothing is spawned.

package gatecli

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmRunRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	const treeDir = "/farm/tree"
	other := t.TempDir()
	env := []string{
		"X=" + filepath.Join(root, "a"),
		"Y=" + other,
		"XDG_RUNTIME_DIR=/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
	}
	identity := buildvcs.Identity{Revision: "abc123", Modified: true}
	run := tierRun{
		number:      1,
		tier:        gateslot.Tier{Command: "go test {targets}", TimeoutMin: 2},
		invocations: []invocation{{dir: "sub", targets: []string{"./a"}}},
	}
	request := testRequest{root: root, timeoutUnit: time.Minute, farmGrace: 30 * time.Second, watching: false}

	got, commands, reason := farmRunRequest(context.Background(), run, env, request, treeDir, identity)

	if reason != "" || len(got.Commands) != 1 || len(commands) != 1 {
		t.Fatalf("farmRunRequest() = %d commands, %q, reason %q; want one command and no reason", len(got.Commands), commands, reason)
	}
	sent := got.Commands[0]
	if sent.Dir != "/farm/tree/sub" || sent.Line != commands[0] {
		t.Errorf("sent command = %q in %q; want %q in /farm/tree/sub", sent.Line, sent.Dir, commands[0])
	}
	wantEnv := []string{"X=/farm/tree/a", "Y=" + other, "GOFLAGS=-count=1"}
	if !slices.Equal(got.Env, wantEnv) {
		t.Errorf("sent env = %q; want %q", got.Env, wantEnv)
	}
	if got.Watching || got.Revision != "abc123" || !got.Modified || got.TimeoutSeconds != 120 || got.GraceSeconds != 30 || got.Tier != "tier1" {
		t.Errorf("request = %+v; want the watchdog off, the identity abc123 modified, timeout 120 s, grace 30 s and tier1", got)
	}

	cacheFlags := []struct {
		name     string
		manual   bool
		runsLive bool
		want     string
	}{
		{"a test_cache tier keeps its results under its own cache key", false, false, "GOFLAGS=-skip=^tier1$"},
		{"a test_cache tier in a call that must start its tests keeps no cache", false, true, "GOFLAGS=-count=1"},
		{"a manual test_cache tier keeps no cache", true, false, "GOFLAGS=-count=1"},
	}
	for _, tt := range cacheFlags {
		cached := run
		cached.tier.TestCache, cached.tier.Manual = true, tt.manual
		live := request
		live.runsLive = tt.runsLive
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _, _ := farmRunRequest(context.Background(), cached, env, live, treeDir, identity)
			if len(got.Env) == 0 || got.Env[len(got.Env)-1] != tt.want {
				t.Errorf("farmRunRequest() sent env = %q; want one that ends with %s", got.Env, tt.want)
			}
		})
	}

	run.invocations = []invocation{{dir: other}}
	got, _, reason = farmRunRequest(context.Background(), run, env, request, treeDir, identity)
	if !strings.Contains(reason, other) || len(got.Commands) != 0 {
		t.Errorf("farmRunRequest(dir outside the worktree) = %d commands, reason %q; want no command and a reason naming %s", len(got.Commands), reason, other)
	}
}

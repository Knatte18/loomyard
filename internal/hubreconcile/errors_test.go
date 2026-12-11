// errors_test.go covers the failure a walk returns, naming its file and way forward.

package hubreconcile

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWorktreeError_NamesTheFileAndTheWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cause := errors.New("bad yaml")
	tests := []struct {
		name string
		err  *WorktreeError
		want string
	}{
		{
			name: "AFailureNamingNoFile",
			err:  worktreeErrorFor("/hub/pair", cause),
			want: "hubreconcile: reconcile config in /hub/pair: bad yaml; re-run this command",
		},
		{
			name: "AWorktreeFile",
			err:  worktreeErrorFor("/hub/pair", &configsync.FileError{Module: "loom", Path: "/hub/pair/_lym/config/loom.yaml", Err: cause}),
			want: `hubreconcile: reconcile config in /hub/pair: /hub/pair/_lym/config/loom.yaml: bad yaml; ` +
				`fix /hub/pair/_lym/config/loom.yaml (or run "lym config loom" on it), then re-run this command`,
		},
		{
			name: "APrimeFileNamesNoConfigCommand",
			err:  &WorktreeError{Worktree: "/hub/prime", File: "/hub/prime/_lym/config/loom.yaml", Module: "loom", Prime: true, Err: cause},
			want: "hubreconcile: reconcile config in /hub/prime: /hub/prime/_lym/config/loom.yaml: bad yaml; " +
				"fix /hub/prime/_lym/config/loom.yaml or delete it, then re-run this command",
		},
		{
			name: "ABoardFileNamesTheDefaultLayerCommand",
			err:  boardErrorFor("/hub/bolt", &configsync.FileError{Module: "fabric", Path: "/hub/bolt/_lym/config/fabric.yaml", Err: cause}),
			want: `hubreconcile: reconcile config in /hub/bolt: /hub/bolt/_lym/config/fabric.yaml: bad yaml; ` +
				`fix /hub/bolt/_lym/config/fabric.yaml (or run "lym config fabric --layer default" from the hub's prime worktree), then re-run this command`,
		},
		{
			name: "ATemplateBaseNamesNoConfigCommand",
			err:  boardErrorFor("/hub/bolt", &configsync.FileError{Module: "profiles", Path: "/hub/bolt/_lym/config/profiles.template-base", Err: cause}),
			want: "hubreconcile: reconcile config in /hub/bolt: /hub/bolt/_lym/config/profiles.template-base: bad yaml; " +
				"fix /hub/bolt/_lym/config/profiles.template-base, then re-run this command",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q; want %q", got, tt.want)
			}
			if !errors.Is(tt.err, cause) {
				t.Errorf("errors.Is(%v, cause) = false; want the cause unwrapped", tt.err)
			}
		})
	}
}

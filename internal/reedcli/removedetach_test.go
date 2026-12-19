// removedetach_test.go pins `reed remove`'s detached and foreground removal through a fake engine seam.
// It spawns nothing and drives no tmux.

package reedcli

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func newFakeCLI(t *testing.T, f *fakeStrandOps) (*reedCLI, *[]string) {
	t.Helper()
	calls := &[]string{}
	f.calls = calls
	c := &reedCLI{strands: f}
	c.spawnRemove = func(guid string, recursive bool) error {
		*calls = append(*calls, "spawn "+guid)
		return nil
	}
	return c, calls
}

func TestRemoveDetach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// spawnErr is what the detached spawn returns; nil means it succeeds.
		spawnErr  error
		markErrs  map[bool]error
		wantCalls []string
		// wantErr is empty for an ok envelope, otherwise the envelope's error must contain it.
		wantErr string
		// wantErrAlso must also appear in the envelope's error.
		wantErrAlso string
	}{
		{
			name:      "MarksRetiringBeforeSpawning",
			wantCalls: []string{"resolve driver", "mark guid-driver true", "spawn guid-driver"},
		},
		{
			name:      "FailedSpawnClearsTheMark",
			spawnErr:  errors.New("no exec"),
			wantCalls: []string{"resolve driver", "mark guid-driver true", "spawn guid-driver", "mark guid-driver false"},
			wantErr:   "no exec",
		},
		{
			name:        "FailedClearIsNamedInTheError",
			spawnErr:    errors.New("no exec"),
			markErrs:    map[bool]error{false: errors.New("state locked")},
			wantCalls:   []string{"resolve driver", "mark guid-driver true", "spawn guid-driver", "mark guid-driver false"},
			wantErr:     "no exec",
			wantErrAlso: "state locked",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, calls := newFakeCLI(t, &fakeStrandOps{markErrs: tt.markErrs})
			c.spawnRemove = func(guid string, recursive bool) error {
				*calls = append(*calls, "spawn "+guid)
				return tt.spawnErr
			}
			cmd := c.removeCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{"--name", "driver", "--detach"})

			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if tt.wantErr == "" {
				envelope.RequireOK(t, out.String())
			} else {
				env := envelope.RequireErr(t, out.String(), tt.wantErr)
				if !strings.Contains(env.Error, tt.wantErrAlso) {
					t.Fatalf("error = %q; want it to contain %q", env.Error, tt.wantErrAlso)
				}
			}
			if got, want := strings.Join(*calls, "|"), strings.Join(tt.wantCalls, "|"); got != want {
				t.Fatalf("calls = %v; want %v", *calls, tt.wantCalls)
			}
		})
	}
}

// TestRemove_ForegroundRemoval swaps the package-level pidAlive in its rows, so it does not call t.Parallel.
func TestRemove_ForegroundRemoval(t *testing.T) {
	tiergate.Require(t, 0)
	unknown := fmt.Errorf("%w %q", reedengine.ErrUnknownStrand, "gone")
	cascade := reedengine.Removed{Strands: []struct{ GUID, Name string }{{GUID: "gone", Name: "a"}, {GUID: "child", Name: "b"}}}
	tests := []struct {
		name      string
		args      []string
		removed   reedengine.Removed
		removeErr error
		// wantRemoved is the length of the ok envelope's removed list; a negative one wants the "unknown strand" error.
		wantRemoved int
		// wantRepaired names the strands whose account links the removal checks.
		wantRepaired []string
	}{
		{name: "WaitPIDIsACleanNoOp", args: []string{"gone", "--wait-pid", "4242"}, removeErr: unknown, wantRepaired: []string{"gone"}},
		{name: "PositionalStillErrors", args: []string{"gone"}, removeErr: unknown, wantRemoved: -1},
		{name: "EachRemovedStrandsLinksAreChecked", args: []string{"gone"}, removed: cascade, wantRemoved: 2, wantRepaired: []string{"gone", "child"}},
	}
	// --wait-pid is the detached child's own flag, so the help must not offer it.
	if !(&reedCLI{}).removeCmd().Flags().Lookup("wait-pid").Hidden {
		t.Error("--wait-pid must be hidden")
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := pidAlive
			t.Cleanup(func() { pidAlive = old })
			pidAlive = func(int) bool { return false }

			c, _ := newFakeCLI(t, &fakeStrandOps{removed: tt.removed, removeErr: tt.removeErr})
			var repaired []string
			c.repairLinks = func(guid string) { repaired = append(repaired, guid) }
			cmd := c.removeCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs(tt.args)

			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if got, want := strings.Join(repaired, "|"), strings.Join(tt.wantRepaired, "|"); got != want {
				t.Errorf("strands whose links were checked = %v; want %v", repaired, tt.wantRepaired)
			}
			if tt.wantRemoved < 0 {
				envelope.RequireErr(t, out.String(), "unknown strand")
				return
			}
			env := envelope.RequireOK(t, out.String())
			removed, ok := env.Raw["removed"].([]any)
			if !ok || len(removed) != tt.wantRemoved {
				t.Fatalf("removed = %#v; want %d strands", env.Raw["removed"], tt.wantRemoved)
			}
		})
	}
}

// tentingrestart_test.go covers the comparison of a running session's confinement with the tenting switch.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunner_TentingChanged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	refusal := errors.Join(tenting.ErrRefused, errors.New("tenter: config directory not approved"))
	tests := []struct {
		name string
		// defaultBefore is the hub's default layer the runner loads, and defaultNow the one it holds by the comparison.
		defaultBefore, defaultNow string
		tenter                    string
		// checkErr is what the check start of tenter fails with.
		checkErr error
		// writablePath is a guarded path the run's record names, which the check reports writable once handed it.
		writablePath string
		// outsideTenter seeds a run record that keeps its session outside tenter.
		outsideTenter bool
		want          bool
		wantErr       error
	}{
		{name: "ASwitchTurnedOnAfterTheLoadIsRead", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n", tenter: "/opt/bin/lym", want: true},
		{name: "AnUnchangedSwitchOffMatchesASessionOutsideTenter", defaultBefore: "tenting: false\n", defaultNow: "tenting: false\n", tenter: "/opt/bin/lym"},
		{name: "NoTenterToRunMatchesASessionOutsideTenter", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n"},
		{
			name: "ASwitchTurnedOnOverARefusingTenterIsTheRefusal", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n", tenter: "/opt/bin/lym",
			checkErr: refusal, wantErr: tenting.ErrRefused,
		},
		{
			name: "ARecordedPathTheSessionCouldWriteIsAnError", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n", tenter: "/opt/bin/lym",
			writablePath: "/home/u/.claude/settings.json",
		},
		{
			name: "ASessionKeptOutsideTenterStaysOutsideWhenTheSwitchTurnsOn", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n", tenter: "/opt/bin/lym",
			outsideTenter: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board := t.TempDir()
			defaultFile := configengine.ConfigFile(board, "shuttle")
			if err := os.MkdirAll(filepath.Dir(defaultFile), 0o755); err != nil {
				t.Fatalf("create the default layer's directory: %v", err)
			}
			if err := os.WriteFile(defaultFile, []byte(tt.defaultBefore), 0o644); err != nil {
				t.Fatalf("write the default layer: %v", err)
			}
			cfg, err := LoadConfig(configengine.Dirs{Board: board}, "shuttle")
			if err != nil {
				t.Fatalf("LoadConfig() error = %v", err)
			}
			fx := newFixture(t, &fakeReed{}, &fakeEngine{}, withConfig(cfg), withTenter(tt.tenter), withTenterCheck(tenting.Check{}, tt.checkErr), withStrand("strand-1"))
			// With a linked worktree, a check start into tenter in a hub needs the hub's host git policy.
			linkedCheckout(t, fx.Worktree)
			hostrunkit.InstallHostGitPolicy(t, hubOfBolt(board))
			if err := os.WriteFile(defaultFile, []byte(tt.defaultNow), 0o644); err != nil {
				t.Fatalf("rewrite the default layer: %v", err)
			}

			if tt.outsideTenter {
				state := RunState{RunID: "run-1", StrandGUID: "strand-1", EventsPath: fx.EventsPath, OutsideTenter: true}
				if err := saveRunState(filepath.Join(fx.RunRoot, "run-1"), state); err != nil {
					t.Fatalf("saveRunState: %v", err)
				}
			}
			if tt.writablePath != "" {
				state := RunState{RunID: "run-1", StrandGUID: "strand-1", EventsPath: fx.EventsPath, GuardedPaths: []string{tt.writablePath}}
				if err := saveRunState(filepath.Join(fx.RunRoot, "run-1"), state); err != nil {
					t.Fatalf("saveRunState: %v", err)
				}
				fx.Runner.tenter.check = func(_ tenting.Confinement, _ string, paths, _ []string) (tenting.Check, error) {
					if slices.Contains(paths, tt.writablePath) {
						return tenting.Check{Writable: []string{tt.writablePath}}, nil
					}
					return tenting.Check{}, nil
				}
			}

			got, err := fx.Runner.TentingChanged("strand-1")
			if tt.writablePath != "" {
				if got || err == nil || !strings.Contains(err.Error(), tt.writablePath) {
					t.Errorf("TentingChanged() = %v, %v; want false and an error naming %q", got, err, tt.writablePath)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("TentingChanged() = %v, %v; want %v and error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

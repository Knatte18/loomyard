// tentingrestart_test.go covers the comparison of a running session's confinement with the tenting switch.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/tenting"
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
		want     bool
		wantErr  error
	}{
		{name: "ASwitchTurnedOnAfterTheLoadIsRead", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n", tenter: "/opt/bin/tenter", want: true},
		{name: "AnUnchangedSwitchOffMatchesASessionOutsideTenter", defaultBefore: "tenting: false\n", defaultNow: "tenting: false\n", tenter: "/opt/bin/tenter"},
		{name: "NoTenterToRunMatchesASessionOutsideTenter", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n"},
		{
			name: "ASwitchTurnedOnOverARefusingTenterIsTheRefusal", defaultBefore: "tenting: false\n", defaultNow: "tenting: true\n", tenter: "/opt/bin/tenter",
			checkErr: refusal, wantErr: tenting.ErrRefused,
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
			if err := os.WriteFile(defaultFile, []byte(tt.defaultNow), 0o644); err != nil {
				t.Fatalf("rewrite the default layer: %v", err)
			}

			got, err := fx.Runner.TentingChanged("strand-1")
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("TentingChanged() = %v, %v; want %v and error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

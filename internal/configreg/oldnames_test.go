// oldnames_test.go — the refusals of old cross-module names on every write path, and the profiles check that reads them.

package configreg

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestOldNamesRefusedOnWrite pins that each write path refuses an old cross-module name naming the new full key,
// and that the profiles check still reads the old name.
func TestOldNamesRefusedOnWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const oldProfiles = "light: {tapestry: {tapestry: {implementer: weaver}}}\n"
	profilesModule, _ := Lookup(runprofile.ModuleName)

	boardWith := func(t *testing.T) configengine.Dirs {
		t.Helper()
		board := t.TempDir()
		writeConfigFile(t, configengine.ConfigFile(board, runprofile.ModuleName), oldProfiles)
		return configengine.Dirs{Board: board}
	}

	tests := []struct {
		name string
		run  func(t *testing.T) error
		want []string
	}{
		{
			name: "a retired module name",
			run:  func(t *testing.T) error { return CheckModuleName("tapestry") },
			want: []string{`"arras"`},
		},
		{
			name: "the arras module's former name",
			run:  func(t *testing.T) error { return CheckModuleName("jacquard") },
			want: []string{`"jacquard"`, `"arras"`},
		},
		{
			name: "a config set of a moved-away key",
			run: func(t *testing.T) error {
				anchor := t.TempDir()
				path := configengine.ConfigFile(anchor, "loom")
				writeConfigFile(t, path, "code:\n  max_bounces: 1\n")
				_, err := configengine.Set(configengine.Dirs{Anchor: anchor}, loomengine.ConfigSpec(), configengine.LayerWorktree,
					[]yamlengine.KV{{Key: "discussion.reviewer_fan", Value: "full"}})
				written, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if string(written) != "code:\n  max_bounces: 1\n" {
					t.Errorf("Set wrote loom.yaml as %q; want it untouched", written)
				}
				return err
			},
			want: []string{"motif.discussion.reviewer_fan", "lym config motif --layer worktree"},
		},
		{
			name: "a profiles write",
			run:  func(t *testing.T) error { return profilesModule.CheckWrite(boardWith(t)) },
			want: []string{`run profile "light", recipe "tapestry"`, "arras.implementer"},
		},
		{
			name: "a recipe row's retired module setting",
			run:  func(t *testing.T) error { return CheckSettingKey("tapestry", "implementer") },
			want: []string{"arras.implementer"},
		},
		{
			name: "a recipe row's moved-away setting",
			run:  func(t *testing.T) error { return CheckSettingKey("loom", "discussion.reviewer_fan") },
			want: []string{"motif.discussion.reviewer_fan"},
		},
		{
			name: "a run setting of a retired module",
			run: func(t *testing.T) error {
				_, err := PrepareRunSettings(map[string]any{"tapestry": map[string]any{"implementer": "weaver"}})
				return err
			},
			want: []string{"arras.implementer"},
		},
		{
			name: "a run setting under a moved-away area names the leaf",
			run: func(t *testing.T) error {
				_, err := PrepareRunSettings(map[string]any{"loom": map[string]any{"discussion": map[string]any{"max_bounces": 1.0}}})
				return err
			},
			want: []string{"motif.discussion.max_bounces"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.run(t)
			if err == nil {
				t.Fatal("error = nil; want a refusal")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q; want it to name %q", err, want)
				}
			}
		})
	}

	t.Run("the profiles check still loads the old name", func(t *testing.T) {
		t.Parallel()
		if err := profilesModule.CheckLoad(boardWith(t)); err != nil {
			t.Errorf("CheckLoad error = %v; want none", err)
		}
	})
}

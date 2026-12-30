// config_test.go verifies the switches tent.yaml gives, their defaults and the values it refuses.
// The test stays spawn-free.

package tentconfig

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLoadConfig_ReadsTheSwitchesAndRefusesInvalidOnes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// hub is the hub file's content; empty writes no file.
		hub  string
		want Config
		// wantInvalid is the full name of the key a refusal names, empty for a file that loads.
		wantInvalid string
	}{
		{name: "NoFileStartsNothingInATent", want: Config{Agents: []agentconfig.Role{}, OutsideTiers: []string{}}},
		{name: "Gates", hub: "gates: true\noutside_tiers: [tier6, tier10]\n", want: Config{Gates: true, Agents: []agentconfig.Role{}, OutsideTiers: []string{"tier6", "tier10"}}},
		{name: "KindsOfAgent", hub: "agents: [burler, pr-reviewer]\n", want: Config{Agents: []agentconfig.Role{agentconfig.RoleBurler, agentconfig.RolePRReviewer}, OutsideTiers: []string{}}},
		{name: "AnUnknownKind", hub: "agents: [burler, reviewer]\n", wantInvalid: `"tent.agents"`},
		{name: "ATierByItsNumber", hub: "outside_tiers: [6]\n", wantInvalid: `"tent.outside_tiers"`},
		{name: "AgentsOnInPlaceOfAList", hub: "agents: true\n", wantInvalid: "tent config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Board: t.TempDir()}
			if tt.hub != "" {
				path := configengine.ConfigFile(dirs.Board, ModuleName)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.hub), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if runtime.GOOS == "windows" && tt.want.On() {
				tt.wantInvalid = `"tent.gates"`
			}

			got, err := LoadConfig(dirs)

			if tt.wantInvalid != "" {
				if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), tt.wantInvalid) {
					t.Errorf("LoadConfig() = %v; want an error marked ErrInvalid that names %s", err, tt.wantInvalid)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("LoadConfig() = %+v, %v; want %+v, nil", got, err, tt.want)
			}
		})
	}

	for name, on := range map[string]Config{"gates": {Gates: true}, "agents": {Agents: []agentconfig.Role{agentconfig.RoleBurler}}} {
		if err := on.check("windows"); err == nil || !strings.Contains(err.Error(), "way forward: ") {
			t.Errorf("check(windows) with %s on = %v; want a refusal with a way forward", name, err)
		}
	}
	if err := (Config{}).check("windows"); err != nil {
		t.Errorf("check(windows) with both switches off = %v; want nil", err)
	}
}

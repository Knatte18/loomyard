// config_test.go verifies the scripts action.yaml gives, their defaults and the entries it refuses.
// The test stays spawn-free.

package actionconfig_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLoadConfig_ReadsScriptsAndRefusesInvalidOnes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// hub is the hub file's content; empty writes no file.
		hub         string
		want        map[string]actionconfig.Script
		wantInvalid string
		// wantDeploy is the deploy script, empty for a config that has none.
		wantDeploy string
	}{
		{name: "NoFileNamesNoScript", want: map[string]actionconfig.Script{}},
		{
			name: "DefaultsFillWhatAnEntryLeavesOut",
			hub:  "scripts:\n  deploy:\n    command: ./deploy.sh\n  publish:\n    command: ./publish.sh\n    timeout_min: 5\n    operator_release: true\n    replaces_lym: true\n    holds_landings: true\n",
			want: map[string]actionconfig.Script{
				"deploy":  {Command: "./deploy.sh", TimeoutMin: 60},
				"publish": {Command: "./publish.sh", TimeoutMin: 5, OperatorRelease: true, ReplacesLym: true, HoldsLandings: true},
			},
			wantDeploy: "publish",
		},
		{name: "NoCommand", hub: "scripts:\n  deploy:\n    timeout_min: 5\n", wantInvalid: `"action.scripts.deploy.command"`},
		{name: "ZeroTimeout", hub: "scripts:\n  deploy:\n    command: ./deploy.sh\n    timeout_min: 0\n", wantInvalid: `"action.scripts.deploy.timeout_min"`},
		{name: "MisspeltKey", hub: "scripts:\n  deploy:\n    command: ./deploy.sh\n    operator_relase: true\n", wantInvalid: `"action.scripts.deploy.operator_relase"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Board: t.TempDir()}
			if tt.hub != "" {
				path := configengine.ConfigFile(dirs.Board, actionconfig.ModuleName)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.hub), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got, err := actionconfig.LoadConfig(dirs)

			if tt.wantInvalid != "" {
				if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), tt.wantInvalid) {
					t.Fatalf("LoadConfig() error = %v; want an ErrInvalid error holding %s", err, tt.wantInvalid)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig() error = %v; want nil", err)
			}
			if !reflect.DeepEqual(got.Scripts, tt.want) {
				t.Errorf("LoadConfig().Scripts = %v; want %v", got.Scripts, tt.want)
			}
			deploy, err := got.DeployScript()
			if deploy != tt.wantDeploy || (err != nil) != (tt.wantDeploy == "") {
				t.Errorf("DeployScript() = %q, %v; want %q", deploy, err, tt.wantDeploy)
			}
		})
	}
}

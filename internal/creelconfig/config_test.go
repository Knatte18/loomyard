// config_test.go covers creelconfig.LoadConfig over a bare board, with no hub and no spawn.

package creelconfig_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoadConfig covers the template's empty lists, a hub's values and malformed YAML returned as an error.
func TestLoadConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		hub            string
		want           []string
		wantDailyBytes int64
		wantSandboxes  []string
		wantErr        bool
	}{
		{name: "TemplateValue", hub: "", want: []string{}, wantDailyBytes: 1048576},
		{
			name:           "HubValue",
			hub:            "trusted_hubs:\n  - Knatte18/loomyard\n  - Knatte18/other\ntented_slack_daily_bytes: 4096\nsandbox_hubs:\n  - lyt\n  - cs\n",
			want:           []string{"Knatte18/loomyard", "Knatte18/other"},
			wantDailyBytes: 4096,
			wantSandboxes:  []string{"lyt", "cs"},
		},
		{name: "MalformedYAML", hub: "trusted_hubs: [ly\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Board: t.TempDir()}
			if tt.hub != "" {
				if err := os.MkdirAll(configengine.ConfigDir(dirs.Board), 0o755); err != nil {
					t.Fatalf("MkdirAll(config dir) = %v; want nil", err)
				}
				if err := os.WriteFile(configengine.ConfigFile(dirs.Board, "creel"), []byte(tt.hub), 0o644); err != nil {
					t.Fatalf("WriteFile hub file = %v; want nil", err)
				}
			}

			got, err := creelconfig.LoadConfig(dirs)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("LoadConfig() error = nil; want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig() error = %v; want nil", err)
			}
			if len(got.TrustedHubs) != len(tt.want) || (len(tt.want) > 0 && !reflect.DeepEqual(got.TrustedHubs, tt.want)) {
				t.Errorf("LoadConfig().TrustedHubs = %v; want %v", got.TrustedHubs, tt.want)
			}
			if got.TentedSlackDailyBytes != tt.wantDailyBytes {
				t.Errorf("LoadConfig().TentedSlackDailyBytes = %d; want %d", got.TentedSlackDailyBytes, tt.wantDailyBytes)
			}
			if len(got.SandboxHubs) != len(tt.wantSandboxes) || (len(tt.wantSandboxes) > 0 && !reflect.DeepEqual(got.SandboxHubs, tt.wantSandboxes)) {
				t.Errorf("LoadConfig().SandboxHubs = %v; want %v", got.SandboxHubs, tt.wantSandboxes)
			}
		})
	}
}

// config_test.go covers selfreportconfig.LoadConfig over a bare board directory.

package selfreportconfig_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLoadConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// hub is the hub file's text; empty leaves the file absent.
		hub  string
		want selfreportconfig.Mode
		// wantErr is a part of the error; empty wants none.
		wantErr string
	}{
		{name: "OffWithNoHubFile", want: selfreportconfig.ModeOff},
		{name: "UnquotedOff", hub: "agent_issues: off\n", want: selfreportconfig.ModeOff},
		{name: "Ask", hub: "agent_issues: ask\n", want: selfreportconfig.ModeAsk},
		{name: "Send", hub: "agent_issues: send\n", want: selfreportconfig.ModeSend},
		{name: "UnknownValueRefused", hub: "agent_issues: always\n", wantErr: `config key "selfreport.agent_issues" holds "always"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Board: t.TempDir()}
			if tt.hub != "" {
				if err := os.MkdirAll(configengine.ConfigDir(dirs.Board), 0o755); err != nil {
					t.Fatalf("MkdirAll(config dir) = %v; want nil", err)
				}
				if err := os.WriteFile(configengine.ConfigFile(dirs.Board, "selfreport"), []byte(tt.hub), 0o644); err != nil {
					t.Fatalf("WriteFile(hub file) = %v; want nil", err)
				}
			}

			got, err := selfreportconfig.LoadConfig(dirs)

			if tt.wantErr != "" {
				if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("LoadConfig() error = %v; want an ErrInvalid error containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got.AgentIssues != tt.want {
				t.Errorf("LoadConfig() = %q, %v; want %q, nil", got.AgentIssues, err, tt.want)
			}
		})
	}
}

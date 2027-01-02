// setup_test.go covers `lym machine setup` through the command built over a hand-made machine.

package machinecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/machinesetup"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setupMachine returns setup seams over a machine with no live hub that holds every program but those in missing.
func setupMachine(missing ...string) machinesetup.Deps {
	return machinesetup.Deps{
		LiveHubs: func() ([]machinesetup.Hub, error) { return nil, nil },
		HubNeeds: func(string) (machinesetup.HubNeeds, error) { return machinesetup.HubNeeds{}, nil },
		LookPath: func(program string) (string, error) {
			for _, name := range missing {
				if name == program {
					return "", errors.New("not found")
				}
			}
			return "/usr/bin/" + program, nil
		},
		Home:           func() (string, error) { return "/home/op", nil },
		IsExecutable:   func(string) bool { return false },
		Run:            func([]string, string, ...string) (string, error) { return "tmux 3.4", nil },
		GitVersionLine: func() (string, error) { return "git version 2.43.0", nil },
		CheckToken:     func() error { return nil },
		Accounts: func() ([]machinesetup.Account, error) {
			return []machinesetup.Account{{Number: 1, LoggedIn: true}}, nil
		},
		Plugins: func() (machinesetup.Plugins, error) {
			return machinesetup.Plugins{ByAccount: map[int][]string{1: {"ly@loomyard", "scribe@scribe"}}}, nil
		},
		Terminal: func() bool { return false },
		Confirm:  func([]string) (string, error) { return "", nil },
		Install:  func([]string, string, ...string) (string, error) { return "", errors.New("no install in this test") },
		Getenv:   func(string) string { return "" },
	}
}

func TestSetup_ExitsNonZeroWhileAnItemIsMissing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		missing  []string
		args     []string
		wantCode int
		// wantItems are the item names the envelope lists, among others.
		wantItems []string
		wantErr   string
	}{
		{name: "EveryItemPresent", args: []string{"--language", "go", "--language", "typescript"}, wantItems: []string{"go", "node", "npm"}},
		{name: "AMissingProgram", missing: []string{"node"}, args: []string{"--language", "typescript"}, wantCode: 1, wantItems: []string{"node"},
			wantErr: "an item is missing, below its floor or refused"},
		{name: "AnUnknownLanguage", args: []string{"--language", "zig"}, wantCode: 1, wantErr: "--language zig is no row of the language table"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			code := clihelp.Execute(newCommand(deps{setup: setupMachine(tt.missing...)}), &out, append([]string{"setup"}, tt.args...))
			if code != tt.wantCode {
				t.Errorf("lym machine setup %q exit = %d; want %d (output %s)", tt.args, code, tt.wantCode, out.String())
			}
			var envelope struct {
				Error string `json:"error"`
				Setup struct {
					Items []machinesetup.Item `json:"items"`
				} `json:"setup"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode envelope %q: %v", out.String(), err)
			}
			if !strings.Contains(envelope.Error, tt.wantErr) {
				t.Errorf("lym machine setup %q error = %q; want one holding %q", tt.args, envelope.Error, tt.wantErr)
			}
			for _, want := range tt.wantItems {
				found := false
				for _, item := range envelope.Setup.Items {
					found = found || item.Name == want
				}
				if !found {
					t.Errorf("lym machine setup %q lists no item %q; want one", tt.args, want)
				}
			}
		})
	}
}

// probe_test.go drives probeCapability's pure decidable core (probe.go) with a fake run closure.
// It covers the healthy path and each of its two failure modes:
// a version below the pinned floor, and a missing required subcommand.
// It never shells out to a real multiplexer binary.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeVersionOutput reports a version comfortably above both minTmuxVersionWindows and minTmuxVersion.
// It holds in both binaries' own -V shapes.
// So the version check passes regardless of the GOOS branch minMultiplexerVersion selects on this host.
const fakeVersionOutput = "psmux 99.0.0 / tmux 99.0\n"

// listedCommands renders every requiredSubcommands and optionalSubcommands entry except missing.
// Each entry is one list-commands line: its name and filler description text, mirroring real psmux/tmux output.
func listedCommands(missing string) string {
	var b strings.Builder
	for _, name := range append(slices.Clone(requiredSubcommands), optionalSubcommands...) {
		if name == missing {
			continue
		}
		b.WriteString(name)
		b.WriteString("               - description\n")
	}
	return b.String()
}

// fakeFullCommandsOutput renders the complete command set, so every required and optional verb is listed.
func fakeFullCommandsOutput() string {
	return listedCommands("")
}

// commandsWithout returns a probe run that reports the healthy version and every required subcommand except missing,
// so the missing-subcommand branch is the only failure hit.
func commandsWithout(missing string) func(args ...string) (string, error) {
	return func(args ...string) (string, error) {
		if args[0] == "-V" {
			return fakeVersionOutput, nil
		}
		return listedCommands(missing), nil
	}
}

// TestProbeCapabilityLocked_RunsVersionThenListCommandsThroughTmuxCmd pins that the probe runs tmux through TmuxCmd.
// TmuxCmd carries the -L socket, so the probe stays off the operator's global default socket.
// A probe that shelled out to the configured binary directly would make no call the recorder sees.
func TestProbeCapabilityLocked_RunsVersionThenListCommandsThroughTmuxCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e := newTestEngine(t)
	fake := installFakeTmux(t, e)
	fake.answer("-V", fakeVersionOutput, nil)
	fake.answer("list-commands", fakeFullCommandsOutput(), nil)

	if err := e.probeCapabilityLocked(); err != nil {
		t.Fatalf("probeCapabilityLocked() = %v, want nil", err)
	}

	if got, want := fake.Sequence(), []string{"-V", "list-commands"}; !slices.Equal(got, want) {
		t.Errorf("probe tmux calls = %q, want %q", got, want)
	}
}

//testtiming:keep pins the capability probe's outcomes with a fake run: healthy, a version below the pin and a missing required subcommand, the last two as *CapabilityError, and a missing optional subcommand passing with one warning; its covering tests run this code without asserting it
func TestProbeCapability(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		run        func(args ...string) (string, error)
		wantErr    bool
		wantCapErr bool
		// wantWarnings is the number of optional-subcommand warnings the probe logs.
		wantWarnings int
	}{
		{
			name: "healthy version and full command set",
			run: func(args ...string) (string, error) {
				if args[0] == "-V" {
					return fakeVersionOutput, nil
				}
				return fakeFullCommandsOutput(), nil
			},
			wantErr:    false,
			wantCapErr: false,
		},
		{
			name: "version below pin",
			run: func(args ...string) (string, error) {
				if args[0] == "-V" {
					return "psmux 0.0.1 / tmux 0.0\n", nil
				}
				return fakeFullCommandsOutput(), nil
			},
			wantErr:    true,
			wantCapErr: true,
		},
		{
			name:       "missing required subcommand",
			run:        commandsWithout("kill-server"),
			wantErr:    true,
			wantCapErr: true,
		},
		{
			name:       "missing new-window",
			run:        commandsWithout("new-window"),
			wantErr:    true,
			wantCapErr: true,
		},
		{
			name:         "missing optional bind-key passes with one warning",
			run:          commandsWithout("bind-key"),
			wantWarnings: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			err := probeCapability(tt.run)
			if (err != nil) != tt.wantErr {
				t.Fatalf("probeCapability() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantCapErr {
				var capErr *CapabilityError
				if !errors.As(err, &capErr) {
					t.Errorf("probeCapability() error = %v, want *CapabilityError", err)
				}
			}
			if got := strings.Count(logs.String(), "optional subcommand"); got != tt.wantWarnings {
				t.Errorf("probeCapability() logged %d optional-subcommand warnings, want %d: %s", got, tt.wantWarnings, logs.String())
			}
		})
	}
}

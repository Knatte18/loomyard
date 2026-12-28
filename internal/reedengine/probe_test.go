// probe_test.go drives probeCapability's pure decidable core (probe.go) with a fake run closure.
// It covers the healthy path and each failure mode:
// a missing required subcommand, and on Windows a psmux version below its floor.
// It never shells out to a real multiplexer binary.
// The unexported test functions are subtests of the verb-family tests in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
)

// fakeVersionOutput reports a version above minTmuxVersionWindows, so the version check passes on Windows too.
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

func testProbeCapabilityRunsThroughTmuxCmd(t *testing.T) {
	e := newTestEngine(t)
	fake := installFakeTmux(t, e)
	// Off Windows the fake is a tmux build without a version number, which the probe admits.
	version := "tmux master\n"
	if onWindows {
		version = fakeVersionOutput
	}
	fake.answer("-V", version, nil)
	fake.answer("list-commands", fakeFullCommandsOutput(), nil)

	if err := e.probeCapabilityLocked(); err != nil {
		t.Fatalf("probeCapabilityLocked() = %v, want nil", err)
	}

	// TmuxCmd carries the -L socket, so the probe stays off the operator's global default socket.
	// A probe that shelled out to the configured binary directly would make no call the recorder sees.
	want := []string{"list-commands"}
	if onWindows {
		want = []string{"-V", "list-commands"}
	}
	if got := fake.Sequence(); !slices.Equal(got, want) {
		t.Errorf("probe tmux calls = %q, want %q", got, want)
	}
}

func testProbeCapability(t *testing.T) {
	type probeCase struct {
		name       string
		run        func(args ...string) (string, error)
		wantErr    bool
		wantCapErr bool
		// wantWarnings is the number of optional-subcommand warnings the probe logs.
		wantWarnings int
	}
	tests := []probeCase{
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
	if onWindows {
		tests = append(tests, probeCase{
			name: "psmux version below its floor",
			run: func(args ...string) (string, error) {
				if args[0] == "-V" {
					return "psmux 0.0.1 / tmux 0.0\n", nil
				}
				return fakeFullCommandsOutput(), nil
			},
			wantErr:    true,
			wantCapErr: true,
		})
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

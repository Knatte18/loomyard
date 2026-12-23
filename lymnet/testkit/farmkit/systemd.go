// systemd.go stands in for systemctl and loginctl with recordings of the real programs.

package farmkit

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The names of the recordings the stand-in answers with.
const (
	systemdNotFound        = "not-found"
	systemdDisabled        = "disabled"
	systemdEnabledInactive = "enabled-inactive"
	systemdActive          = "active"
	systemdLingerYes       = "linger-yes"
	systemdLingerNo        = "linger-no"
	systemdLingerNoSession = "linger-no-session"
	systemdLingerRefused   = "linger-refused"
	systemdNoBus           = "no-bus"
	systemdRestarted       = "restart"
)

// systemdRecordings holds each recording under a `== <name>` line.
// Each is its command, its date and version, its exit status and then what it wrote.
//
//go:embed testdata/systemd.txt
var systemdRecordings string

// Systemd answers the commands of a user's systemd manager from recordings.
// It keeps each unit's state, which starts as not found, and answers each call with the recording of that state.
// It is not safe for concurrent use.
type Systemd struct {
	// Calls holds each command run, its program and arguments joined by spaces.
	Calls []string

	t             testing.TB
	units         map[string]string
	lingers       bool
	refusesLinger bool
	loggedOut     bool
	noBus         bool
}

// NewSystemd returns a manager that knows no unit and whose user does not linger.
func NewSystemd(t testing.TB) *Systemd {
	return &Systemd{t: t, units: map[string]string{}}
}

// SetState puts the unit name in the state the recording of that name holds.
func (s *Systemd) SetState(name, recording string) {
	s.units[name] = recording
}

// RefuseLinger makes the manager refuse to let the user linger.
func (s *Systemd) RefuseLinger() {
	s.refusesLinger = true
}

// LogOut leaves the user with no session, of whom the manager answers only once the user lingers.
func (s *Systemd) LogOut() {
	s.loggedOut = true
}

// NoBus makes every `systemctl --user` command fail to reach the manager's bus.
func (s *Systemd) NoBus() {
	s.noBus = true
}

// Run answers program, systemctl or loginctl, run with args.
// A start, a restart, an enable or a disable moves the unit's state, and enabling lingering moves the user's.
func (s *Systemd) Run(_ context.Context, program string, args ...string) ([]byte, error) {
	call := strings.Join(append([]string{program}, args...), " ")
	s.Calls = append(s.Calls, call)
	last := args[len(args)-1]
	switch {
	case program == "systemctl" && s.noBus:
		return s.replay(systemdNoBus)
	case program == "systemctl" && slices.Contains(args, "show"):
		state, ok := s.units[last]
		if !ok {
			state = systemdNotFound
		}
		return s.replay(state)
	case program == "systemctl" && slices.Contains(args, "daemon-reload"):
		return nil, nil
	case program == "systemctl" && slices.Contains(args, "enable"):
		if s.units[last] != systemdActive {
			s.units[last] = systemdEnabledInactive
		}
		return nil, nil
	case program == "systemctl" && slices.Contains(args, "disable"):
		s.units[last] = systemdDisabled
		return nil, nil
	case program == "systemctl" && slices.Contains(args, "start"):
		s.units[last] = systemdActive
		return nil, nil
	case program == "systemctl" && slices.Contains(args, "restart"):
		s.units[last] = systemdActive
		return s.replay(systemdRestarted)
	case program == "loginctl" && args[0] == "show-user":
		if s.lingers {
			return s.replay(systemdLingerYes)
		}
		if s.loggedOut {
			return s.replay(systemdLingerNoSession)
		}
		return s.replay(systemdLingerNo)
	case program == "loginctl" && args[0] == "enable-linger":
		if s.refusesLinger {
			return s.replay(systemdLingerRefused)
		}
		s.lingers = true
		return nil, nil
	}
	s.t.Errorf("farmkit: the systemd stand-in has no answer for %q", call)
	return nil, fmt.Errorf("farmkit: no answer for %q", call)
}

// replay returns what the recording name wrote, and an error when it exited with another status than 0.
func (s *Systemd) replay(name string) ([]byte, error) {
	_, rest, found := strings.Cut("\n"+systemdRecordings, "\n== "+name+"\n")
	if !found {
		s.t.Errorf("farmkit: no recording named %q", name)
		return nil, fmt.Errorf("farmkit: no recording named %q", name)
	}
	rest, _, _ = strings.Cut(rest, "\n== ")
	lines := strings.SplitAfter(strings.TrimSuffix(rest, "\n")+"\n", "\n")
	// The two source lines precede the exit status.
	status, output := strings.TrimSpace(lines[2]), strings.Join(lines[3:], "")
	if status != "exit 0" {
		return []byte(output), fmt.Errorf("farmkit: the recorded command ended with %s", status)
	}
	return []byte(output), nil
}

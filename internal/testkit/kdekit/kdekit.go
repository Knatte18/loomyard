// Package kdekit stands in for the KDE Plasma desktop session a terminal window opens from.
//
// A recording holds what a real Plasma session answered to the checks that decide whether a window is placed:
// the values of the environment variables those checks read, and the paths of the programs they look up.
// It names the command, date, machine and Plasma and KWin versions it was recorded with.
// Session answers those checks from one recording, so kwinplace decides from recorded facts, not the test's own session.
//
// Recordings live in this package's testdata directory, one file per session.
// The package's tier0 test runs kwinplace's checks over every recording.
// Its tier3 test compares a recording with the live desktop session it runs in.
package kdekit

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/kwinplace"
)

// PlasmaWayland names the recording of a Plasma 6 Wayland session, which places a window.
const PlasmaWayland = "neve-plasma6-wayland"

//go:embed testdata/*.json
var recordings embed.FS

// Source names where a recording came from.
type Source struct {
	Command string `json:"command"`
	Date    string `json:"date"`
	Machine string `json:"machine"`
	Plasma  string `json:"plasma"`
	KWin    string `json:"kwin"`
}

// Recording is what one desktop session answered to the placement checks.
type Recording struct {
	Source Source `json:"source"`
	// Env maps each environment variable the checks read to its value in the session.
	Env map[string]string `json:"env"`
	// Programs maps each program the checks look up to its path on the session's PATH.
	Programs map[string]string `json:"programs"`
}

// Names returns the name of every recording the package holds.
func Names() ([]string, error) {
	entries, err := recordings.ReadDir("testdata")
	if err != nil {
		return nil, fmt.Errorf("kdekit: list the recordings: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), path.Ext(entry.Name())))
	}
	return names, nil
}

// Embedded returns the package's recording named name.
func Embedded(name string) (Recording, error) {
	data, err := recordings.ReadFile("testdata/" + name + ".json")
	if err != nil {
		return Recording{}, fmt.Errorf("kdekit: no recording named %s: %w", name, err)
	}
	var rec Recording
	if err := json.Unmarshal(data, &rec); err != nil {
		return Recording{}, fmt.Errorf("kdekit: decode recording %s: %w", name, err)
	}
	return rec, nil
}

// Session returns the session that answers from the package's recording named name.
// A variable the recording does not hold reads as unset.
// A program it does not hold is not on PATH, with an error naming the recording.
func Session(tb testing.TB, name string) kwinplace.Session {
	tb.Helper()
	rec, err := Embedded(name)
	if err != nil {
		tb.Fatalf("%v", err)
	}
	return SessionOf(name, rec)
}

// SessionOf returns the session that answers from rec, so a test can answer from a cut copy of a recording.
// A variable rec does not hold reads as unset.
// A program it does not hold is not on PATH, with an error naming the recording as name.
func SessionOf(name string, rec Recording) kwinplace.Session {
	return kwinplace.Session{
		Getenv: func(key string) string { return rec.Env[key] },
		LookPath: func(program string) (string, error) {
			if found, ok := rec.Programs[program]; ok {
				return found, nil
			}
			return "", fmt.Errorf("kdekit: recording %s holds no path for %s", name, program)
		},
	}
}

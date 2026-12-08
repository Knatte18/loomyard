//go:build linux

// hostexits_test.go drives the window the supervisor opens on the host.
// Stand-ins for Konsole and lym record their arguments.
// The tests set PATH, a process-global variable, so none of them runs in parallel.

package areacli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordWait bounds the wait for a stand-in to record its arguments.
const recordWait = time.Minute

// eventually waits until done holds, and fails the test once recordWait is spent.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(recordWait)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", recordWait, what)
		}
		<-tick.C
	}
}

// recordingProgram writes an executable at path that writes its arguments, one per line, to the file record.
func recordingProgram(t *testing.T, path, record string) {
	t.Helper()
	writeFile(t, path, "#!/bin/sh\nfor argument in \"$@\"; do printf '%s\\n' \"$argument\" >> '"+record+".tmp'; done\nmv '"+record+".tmp' '"+record+"'\n")
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// recordedArguments waits for the record file of a recordingProgram and answers its arguments.
func recordedArguments(t *testing.T, record string) []string {
	t.Helper()
	var data []byte
	eventually(t, "the program to record its arguments in "+record, func() bool {
		var err error
		data, err = os.ReadFile(record)
		return err == nil
	})
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestHostWindow(t *testing.T) {
	tiergate.Require(t, 1)
	bin := t.TempDir()
	konsoleRecord := filepath.Join(bin, "konsole.arguments")
	recordingProgram(t, filepath.Join(bin, "konsole"), konsoleRecord)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	hub := t.TempDir()
	// A name with ";" and "=", which Konsole reads as syntax in a profile setting.
	const name = "a;b=c"
	title := areaengine.WindowTitle(name)
	config := func(lym string) areaengine.SuperviseConfig {
		return areaengine.SuperviseConfig{HubRoot: hub, HubKey: "hubkey", StateDir: t.TempDir(), LymBinary: lym}
	}

	t.Run("KonsoleAndThePlacementChildTakeTheTitleAndTheName", func(t *testing.T) {
		placeRecord := filepath.Join(bin, "place.arguments")
		lym := filepath.Join(bin, "lym")
		recordingProgram(t, lym, placeRecord)
		if err := areacli.OpenHostWindow(config(lym), "next", name, title); err != nil {
			t.Fatal(err)
		}

		wantKonsole := []string{
			"--separate", "-p", "tabtitle=abc", "-e", lym,
			areacli.HostAttachCommand, areacli.HostAttachVerb,
			"--" + areacli.HostAttachHubFlag, hub, "--" + areacli.HostAttachHubKeyFlag, "hubkey", "--" + areacli.HostAttachWorktreeFlag, name,
		}
		if got := recordedArguments(t, konsoleRecord); !slices.Equal(got, wantKonsole) {
			t.Errorf("Konsole's arguments = %q; want %q", got, wantKonsole)
		}
		got := recordedArguments(t, placeRecord)
		if len(got) != 10 || got[2] != "--pid" {
			t.Fatalf("the placement child's arguments = %q; want area place-window --pid <pid> --worktree <name> --title <title> --placement <mode>", got)
		}
		got[3] = "<pid>"
		wantPlace := []string{"area", "place-window", "--pid", "<pid>", "--worktree", name, "--title", "abc", "--placement", "next"}
		if !slices.Equal(got, wantPlace) {
			t.Errorf("the placement child's arguments = %q; want %q", got, wantPlace)
		}
	})

	t.Run("PlacementRequestTakesItsModeFromTheFlag", func(t *testing.T) {
		request := areacli.HostPlacementRequest(t.TempDir(), areacli.PlacedWindow(1, "w", "t", "next"))
		if request.Mode != "next" {
			t.Errorf("request.Mode = %q; want %q", request.Mode, "next")
		}
		mode, err := request.ModeOf("other")
		if mode != "next" || err != nil {
			t.Errorf("request.ModeOf(\"other\") = %q, %v; want %q, nil", mode, err, "next")
		}
	})

	t.Run("WindowStaysOpenWhenThePlacementChildDoesNotStart", func(t *testing.T) {
		missing := filepath.Join(bin, "no-such-lym")
		if err := os.Remove(konsoleRecord); err != nil {
			t.Fatal(err)
		}
		if err := areacli.OpenHostWindow(config(missing), "next", name, title); err != nil {
			t.Errorf("OpenHostWindow() = %v; want nil, since Konsole started", err)
		}
		recordedArguments(t, konsoleRecord)
	})
}

// areahubrefusal_integration_test.go drives a built lym over a hub with an area file, its switch on and no area running.
// It checks that lym refuses over the hub from outside, wherever the hub comes from, and writes nothing under it.

package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The subtests run in sequence over one area hub, each over the files the ones before it left.
func TestAreaHubRefusal(t *testing.T) {
	tiergate.Require(t, 1)
	if _, err := os.Stat("/proc/self/cgroup"); err != nil {
		t.Skip("an area runs on Linux alone")
	}
	t.Parallel()

	lymExe := lymbin.Build(t)
	area := hubforge.NewHub(t, ".")
	base := t.TempDir()
	configHome, stateHome := filepath.Join(base, "config"), filepath.Join(base, "state")
	temp, outside := filepath.Join(base, "tmp"), filepath.Join(base, "outside")
	for _, dir := range []string{configHome, stateHome, temp, outside, filepath.Join(base, "home")} {
		makeDir(t, dir)
	}
	// A verb that writes a board starts a detached pusher, which would still write into the hub as the test removes it.
	env := []string{
		"HOME=" + filepath.Join(base, "home"), "XDG_CONFIG_HOME=" + configHome, "XDG_STATE_HOME=" + stateHome,
		"XDG_DATA_HOME=" + filepath.Join(base, "data"), "TMPDIR=" + temp, agentname.StrandNameEnv + "=",
		"FABRIC_SKIP_PUSH=1",
	}
	areaFile := areaengine.AreaFilePath(filepath.Join(configHome, "lym"), areaengine.HubKey(area.Path))
	makeDir(t, filepath.Dir(areaFile))
	if err := areaengine.WriteFile(areaFile, areaengine.File{Shortname: hubforge.TestShortname}); err != nil {
		t.Fatal(err)
	}
	writeText(t, configengine.ConfigFile(fabriclayout.BoltDir(area.Path), areaengine.ConfigModule), areaengine.EnabledKey+": true\n")

	run := func(t *testing.T, dir string, args ...string) (string, int) {
		t.Helper()
		output, code, err := lymbin.RunWithEnv(lymExe, dir, env, time.Minute, args...)
		if err != nil {
			t.Fatalf("lym %v: %v", args, err)
		}
		return output, code
	}
	refuses := func(t *testing.T, dir, wayForward string, args ...string) {
		t.Helper()
		before := snapshot(t, area.Path)
		output, code := run(t, dir, args...)
		if code != 1 || !strings.Contains(output, wayForward) {
			t.Errorf("lym %v in %s exited %d: %s; want a refusal holding %q", args, dir, code, output, wayForward)
		}
		if after := snapshot(t, area.Path); !maps.Equal(before, after) {
			t.Errorf("lym %v changed the hub: %v, was %v", args, after, before)
		}
	}
	const hubWayForward = "from a host shell, run `lym s`, `lym beam start` or `lym reed attach`, which run inside the area"
	prime := area.PrimeWorktree()

	t.Run("AVerbInTheHubRefusesAndWritesNothing", func(t *testing.T) {
		refuses(t, prime, hubWayForward, "board", "list")
	})

	t.Run("ADirectoryWithItsOwnGitUnderTheHubIsNoHubOfItsOwn", func(t *testing.T) {
		nested := filepath.Join(area.Path, "x")
		worktree := filepath.Join(nested, "wt")
		makeDir(t, worktree)
		gitkit.Git(t, worktree, "init", "--separate-git-dir", filepath.Join(base, "nested.git"))
		script, marker := markerScript(t, base, "nested-tmux")
		bolt := fabriclayout.BoltDir(nested)
		writeText(t, configengine.ConfigFile(bolt, "reed"), "tmux: "+script+"\n")
		refuses(t, worktree, hubWayForward, "reed", "up")
		wantNoMarker(t, marker)
	})

	t.Run("AWindowOnAWorktreeOfTheHubRunsNoCommand", func(t *testing.T) {
		script, marker := markerScript(t, base, "window")
		writeText(t, configengine.MachineFile(fabriclayout.BoltDir(area.Path), "desktop"), "window_command: "+script+"\nwindow_wait_ms: 0\n")
		refuses(t, outside, hubWayForward, "reed", "window", prime)
		wantNoMarker(t, marker)
	})

	t.Run("AnExemptVerbRunsAndWritesNothingUnderTheHub", func(t *testing.T) {
		before := snapshot(t, area.Path)
		if output, code := run(t, prime, "area", "show"); code != 0 {
			t.Errorf("lym area show exited %d: %s", code, output)
		}
		if after := snapshot(t, area.Path); !maps.Equal(before, after) {
			t.Errorf("lym area show changed the hub: %v, was %v", after, before)
		}
	})

	t.Run("EveryVerbUnderAnAreaRootRefuses", func(t *testing.T) {
		root := filepath.Join(temp, fmt.Sprintf("lyma-%d-x", os.Getuid()))
		makeDir(t, root)
		refuses(t, root, "run it from a directory outside every area root", "area", "show")
	})

	t.Run("AHubToldOnAFlagIsRefused", func(t *testing.T) {
		refuses(t, outside, hubWayForward, "reed", "watchdog", "--hub-path", area.Path, "--tmux", "/bin/false")
		refuses(t, outside, hubWayForward, "creel", "daemon", "--hub-path", area.Path)
	})

	t.Run("AStandaloneRunToldAPlanDirectoryUnderTheHubIsRefused", func(t *testing.T) {
		plan := filepath.Join(area.Path, "plan")
		writeText(t, filepath.Join(plan, "00-overview.md"), "# plan\n")
		target := filepath.Join(base, "standalone")
		makeDir(t, target)
		gitkit.Git(t, target, "init")
		refuses(t, target, hubWayForward, "webster", "status", "--plan-dir", plan)
	})

	t.Run("MachineStartSkipsTheAreaHub", func(t *testing.T) {
		other := hubforge.NewHub(t, ".")
		records := hubregistry.Records{StateDir: filepath.Join(stateHome, "lym"), AreaOff: func() hubregistry.AreaCheck {
			return func(string) (bool, error) { return false, nil }
		}}
		if err := records.RecordArea(hubregistry.Entry{HubPath: area.Path, Shortname: hubforge.TestShortname}); err != nil {
			t.Fatal(err)
		}
		fetchHead := filepath.Join(prime, ".git", "FETCH_HEAD")
		if err := os.Remove(fetchHead); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		output, code := run(t, other.PrimeWorktree(), "machine", "start")
		if code != 0 || !strings.Contains(output, "the area hub "+area.Path+" is skipped") {
			t.Errorf("lym machine start exited %d: %s; want the notice naming %s", code, output, area.Path)
		}
		if _, err := os.Stat(fetchHead); !os.IsNotExist(err) {
			t.Errorf("lym machine start fetched in the area hub's prime: %v", err)
		}
	})
}

// snapshot maps every path under root to its modification time, following no link.
func snapshot(t *testing.T, root string) map[string]time.Time {
	t.Helper()
	times := map[string]time.Time{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		times[path] = info.ModTime()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return times
}

// markerScript writes an executable script called name under dir, which leaves a marker file when it runs.
func markerScript(t *testing.T, dir, name string) (script, marker string) {
	t.Helper()
	script = filepath.Join(dir, name+".sh")
	marker = filepath.Join(dir, name+".ran")
	writeText(t, script, "#!/bin/sh\necho ran >> '"+marker+"'\n")
	if err := os.Chmod(script, 0o700); err != nil {
		t.Fatal(err)
	}
	return script, marker
}

// wantNoMarker fails the test when the marker file exists.
func wantNoMarker(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("the script left %s: %v; want it never run", marker, err)
	}
}

// makeDir creates dir with its parents.
func makeDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

// writeText writes content to path, creating its directory.
func writeText(t *testing.T, path, content string) {
	t.Helper()
	makeDir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

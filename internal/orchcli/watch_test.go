// watch_test.go covers the watch verb and its production session adapter with a fake strandOps and no real reed.

package orchcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestRunnerSession_StrandPresence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeStrands{strands: []reedengine.StrandStatus{
		{GUID: "live", Name: "ly:orch", Live: true},
		{GUID: "dead", Down: reedengine.DownPaneDead},
		{GUID: "shell", Down: reedengine.DownStartShell},
		{GUID: "held", Down: reedengine.DownPaneDead, Held: true},
		{GUID: "retiring", Down: reedengine.DownPaneDead, Retiring: true},
		{GUID: "elsewhere", Down: reedengine.DownPaneElsewhere},
		{GUID: "unlisted", Down: reedengine.DownPaneUnlisted},
	}}
	s := runnerSession{strands: fake}

	for _, tc := range []struct {
		guid string
		want orchengine.StrandPresence
	}{
		{"live", orchengine.StrandLive},
		{"dead", orchengine.StrandExited},
		{"shell", orchengine.StrandExited},
		{"held", orchengine.StrandDown},
		{"retiring", orchengine.StrandDown},
		{"elsewhere", orchengine.StrandDown},
		{"unlisted", orchengine.StrandDown},
		{"absent", orchengine.StrandDown},
	} {
		got, err := s.StrandPresence(tc.guid)
		if err != nil {
			t.Fatalf("StrandPresence(%q): %v", tc.guid, err)
		}
		if got != tc.want {
			t.Errorf("StrandPresence(%q) = %v; want %v", tc.guid, got, tc.want)
		}
	}

	if got, err := s.StrandName("live"); err != nil || got != "ly:orch" {
		t.Errorf("StrandName(live) = %q, %v; want ly:orch", got, err)
	}
	if got, err := s.StrandName("absent"); err == nil || !strings.Contains(err.Error(), `"absent"`) {
		t.Errorf("StrandName(absent) = %q, %v; want an error naming the guid", got, err)
	}
}

func TestWatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		// recorded saves a strand in state and holds the watch lock, as a running watcher would.
		recorded bool
		// wantOK is the envelope's ok value; a refusal is a non-zero exit.
		wantOK bool
		// wantAlreadyRunning is whether the success envelope carries already_running.
		wantAlreadyRunning bool
	}{
		{"refuses without a recorded strand", false, false, false},
		{"reports already running when the lock is held", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := newTestCLI(t, &fakeStrands{})
			reaps := 0
			c.reapInherited = func() { reaps++ }
			c.sleep = func(time.Duration) {}
			// The watch verb tells the watcher the prime's pause record, which needs a prime worktree to tell.
			c.location = &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "prime", AnchorRel: "."}
			if err := os.MkdirAll(filepath.Join(c.location.WorktreePath(), ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.recorded {
				if err := orchengine.SaveState(c.paths, orchengine.State{Strand: "g1"}); err != nil {
					t.Fatal(err)
				}
				held, acquired, err := lock.TryAcquireWriteLock(c.paths.WatchLockPath)
				if err != nil || !acquired {
					t.Fatalf("hold watch lock: acquired=%v err=%v", acquired, err)
				}
				defer held.Release()
			}

			code, env := runVerb(t, c.watchCmd())
			if (code == 0) != tc.wantOK || env["ok"] != tc.wantOK {
				t.Errorf("watch = exit %d, %v; want ok %v", code, env, tc.wantOK)
			}
			if tc.wantAlreadyRunning && env["already_running"] != true {
				t.Errorf("watch = %v; want already_running", env)
			}
			if reaps != 1 {
				t.Errorf("watch reaped inherited children %d times; want once, before it reads its state", reaps)
			}
		})
	}
}

func TestWatch_RecordsTheThresholdsOfTheConfigItLoads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The strand is live at the first tick and gone from the second, which ends the watcher.
	c := newTestCLI(t, &fakeStrands{
		strands: []reedengine.StrandStatus{{GUID: "g1", Live: true}},
		after:   []reedengine.StrandStatus{},
	})
	c.sleep = func(time.Duration) {}
	c.location = &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "prime", AnchorRel: "."}
	if err := os.MkdirAll(filepath.Join(c.location.WorktreePath(), ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The tick reads the strand's run files, which a runner over an empty directory finds none of.
	root := t.TempDir()
	c.runner = shuttleengine.NewRunner(nil, shuttlefake.EngineSet(&shuttlefake.Engine{}), root, root,
		shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	configPath := configengine.ConfigFile(c.location.AnchorPath(), "orch")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	pairs := []yamlengine.KV{{Key: "threshold_tokens", Value: "160000"}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(c.location), orchengine.ConfigSpec(), configengine.LayerWorktree, pairs); err != nil {
		t.Fatal(err)
	}
	if err := orchengine.SaveState(c.paths, orchengine.State{Strand: "g1"}); err != nil {
		t.Fatal(err)
	}

	runVerb(t, c.watchCmd())

	st, err := orchengine.LoadState(c.paths)
	if err != nil {
		t.Fatal(err)
	}
	if st.WatcherThresholdTokens != 160000 {
		t.Errorf("recorded hard threshold = %d; want 160000 from orch.yaml, not the %d the receiver was built with", st.WatcherThresholdTokens, c.cfg.ThresholdTokens)
	}
}

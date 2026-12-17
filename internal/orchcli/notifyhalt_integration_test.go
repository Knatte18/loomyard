// notifyhalt_integration_test.go proves a run's halt notices carry the run's autonomy over a real hub.
// Creel's daemon runs in process on a fake delivery.

package orchcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeBeamAutonomy writes beam.autonomy under anchor as value.
func writeBeamAutonomy(t *testing.T, anchor, value string) {
	t.Helper()
	path := configengine.ConfigFile(anchor, "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("autonomy: "+value+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// TestNotifyHalt_CarriesTheRunsAutonomy pins that a halt notice names the autonomy of the run it is about.
// The value is read when the notice is built.
// The cases are the task's own value, a hand edit of it, and a notice sent from the beam for the task.
// It runs without t.Parallel: the strand environment variable is process-global.
func TestNotifyHalt_CarriesTheRunsAutonomy(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "halt-beam", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "halt-task", fabricengine.AddOptions{SkipPush: true, Parent: "halt-beam"})
	beamOrch := hubforge.TestShortname + ":halt-beam:orch"
	startHubOrchDaemon(t, h, beamOrch)
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("halt-beam"))
	if err != nil {
		t.Fatalf("ResolveWorktree(beam): %v", err)
	}
	task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("halt-task"))
	if err != nil {
		t.Fatalf("ResolveWorktree(task): %v", err)
	}
	writeBeamAutonomy(t, beam.AnchorPath(), "off")
	writeBeamAutonomy(t, task.AnchorPath(), "halts")

	if posted, err := NotifyParentHalt(task, "CHECK", "the run halted"); err != nil || !posted {
		t.Fatalf("NotifyParentHalt() = %v, %v; want posted", posted, err)
	}
	writeBeamAutonomy(t, task.AnchorPath(), "off")
	if posted, err := NotifyParentHalt(task, "CHECK", "the run halted again"); err != nil || !posted {
		t.Fatalf("NotifyParentHalt() after the hand edit = %v, %v; want posted", posted, err)
	}
	tags := creelengine.PostTags{Run: "halt-task"}
	if posted, err := NotifyRunFromHalt(beam, "halt-task", "CHECK", tags, "the run halted from the beam"); err != nil || !posted {
		t.Fatalf("NotifyRunFromHalt() = %v, %v; want posted", posted, err)
	}

	want := []string{
		"the run halted; autonomy: halts",
		"the run halted again; autonomy: off",
		"the run halted from the beam; autonomy: off",
	}
	var got []string
	for _, mail := range postedMails(t, h) {
		got = append(got, mail.Subject)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("posted subjects = %q; want %q", got, want)
	}

	// The beam's orch is held, its dobby is live with a fresh tick record, and its autonomy module has read once.
	if err := orchengine.SaveState(orchroute.Paths(beam), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "beam-guid"}); err != nil {
		t.Fatalf("SaveState(beam): %v", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "beam-guid", Name: beamOrch}}}
	if err := reedengine.SaveState(filepath.Join(beam.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState(beam): %v", err)
	}
	dobby, err := hubgeom.DobbyGeometry(h.Location, "halt-beam")
	if err != nil {
		t.Fatalf("DobbyGeometry(halt-beam): %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(dobby.LockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(dobby.LockPath), err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(dobby.LockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%q) = (_, %v, %v); want (_, true, nil)", dobby.LockPath, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
	if err := autonomyengine.WriteTick(autonomyengine.PathsAt(beam.AnchorPath()), time.Now()); err != nil {
		t.Fatalf("WriteTick(beam): %v", err)
	}
	module := hubforge.TestShortname + ":halt-beam:" + autonomyengine.ProgramName
	moduleClient, err := creelcli.NewScopedProgramClient(beam, "halt-beam", autonomyengine.ProgramName)
	if err != nil {
		t.Fatalf("NewScopedProgramClient(module): %v", err)
	}
	if err := moduleClient.ReadAll(func([]creelengine.Message) error { return nil }); err != nil {
		t.Fatalf("module ReadAll(): %v", err)
	}

	notices := []struct {
		name string
		post func() (bool, error)
	}{
		{"NotifyParentHalt", func() (bool, error) { return NotifyParentHalt(task, "CHECK", "a halt") }},
		{"NotifyAsker", func() (bool, error) { return NotifyAsker(task, "halt-task", "CHECK", "a hold") }},
		{"NotifyFrom", func() (bool, error) { return NotifyFrom(beam, "halt-task", "CHECK", "an absent pair") }},
		{"NotifyAskerHalt", func() (bool, error) {
			return NotifyAskerHalt(task, "CHECK", creelengine.PostTags{Run: "halt-task"}, "a stopped session")
		}},
	}
	postNotices := func(t *testing.T) {
		t.Helper()
		for _, notice := range notices {
			if posted, err := notice.post(); err != nil || !posted {
				t.Fatalf("%s() = %v, %v; want posted", notice.name, posted, err)
			}
		}
	}

	writeBeamAutonomy(t, task.AnchorPath(), "halts")
	postNotices(t)
	var rerouted []string
	err = moduleClient.ReadAll(func(messages []creelengine.Message) error {
		for _, message := range messages {
			rerouted = append(rerouted, message.Body+" | "+message.Fallback)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("module ReadAll() after the notices: %v", err)
	}
	wantRerouted := []string{
		"a halt; autonomy: halts | " + beamOrch,
		"a hold | " + beamOrch,
		"an absent pair | " + beamOrch,
		"a stopped session; autonomy: halts | " + beamOrch,
	}
	if strings.Join(rerouted, "\n") != strings.Join(wantRerouted, "\n") {
		t.Errorf("mail of %s at halts = %q; want %q", module, rerouted, wantRerouted)
	}

	before := len(postedMails(t, h))
	writeBeamAutonomy(t, task.AnchorPath(), "off")
	postNotices(t)
	var receivers []string
	for _, mail := range postedMails(t, h)[before:] {
		receivers = append(receivers, mail.To)
	}
	wantReceivers := []string{beamOrch, beamOrch, beamOrch, beamOrch}
	if strings.Join(receivers, "\n") != strings.Join(wantReceivers, "\n") {
		t.Errorf("receivers of the notices at off = %q; want %q", receivers, wantReceivers)
	}
}

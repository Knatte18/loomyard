// rig_integration_test.go holds the helpers the real-hub orch tests share:
// creel daemons, mail readers, the beam autonomy and a refusal check.

package orchcli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
)

// startCreelDaemon runs creel's daemon in process for the hub.
// It listens on a fake delivery that holds each receiver as a live strand.
// The client NotifyPrime builds connects to it, so it spawns no daemon of its own.
func startCreelDaemon(t *testing.T, h *hubforge.Hub, receivers ...string) {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v", err)
	}
	delivery := creelfake.NewDelivery()
	strands := make([]creelengine.Strand, 0, len(receivers))
	for _, receiver := range receivers {
		strands = append(strands, creelfake.LiveStrand(receiver))
	}
	delivery.SetStrands(strands...)
	// Busy, so a posted mail is not carried into the pane and marked read before the test drops or supersedes it.
	for _, receiver := range receivers {
		delivery.SetIdle(receiver, false)
	}
	epoch := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not listen")
	}
}

// startHubOrchDaemon records a prime orch strand for the hub and returns the strand's name.
// It runs creel's daemon in process with that strand live.
func startHubOrchDaemon(t *testing.T, h *hubforge.Hub, alsoLive ...string) string {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v", err)
	}
	receiver := geometry.Shortname + ":orch-held"
	if err := orchengine.SaveState(PrimePaths(h.Location), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	if err := reedengine.SaveState(filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState: %v", err)
	}
	startCreelDaemon(t, h, append([]string{receiver}, alsoLive...)...)
	return receiver
}

// postedMails returns the mails the hub's creel daemon logged as posted.
func postedMails(t *testing.T, h *hubforge.Hub) []creelengine.LogEntry {
	t.Helper()
	reader, err := creelcli.NewProgramClient(h.Location, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient: %v", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log: %v", err)
	}
	var posted []creelengine.LogEntry
	for _, entry := range entries {
		if entry.Event == "posted" {
			posted = append(posted, entry)
		}
	}
	return posted
}

// undeliveredEntries returns the log entry of each message the hub's creel daemon returned undelivered, by message id.
func undeliveredEntries(t *testing.T, h *hubforge.Hub) map[int64]creelengine.LogEntry {
	t.Helper()
	reader, err := creelcli.NewProgramClient(h.Location, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient: %v", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log: %v", err)
	}
	undelivered := map[int64]creelengine.LogEntry{}
	for _, entry := range entries {
		if entry.Event == "undelivered" {
			undelivered[entry.ID] = entry
		}
	}
	return undelivered
}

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

// refusalCase runs verb from cwd and asserts the prime-or-beam refusal.
// Both a task worktree and the prime's records sibling meet that refusal.
// TestRefuseNonPrime asserts the beam verbs the task worktree's refusal names.
// The records sibling's refusal names none.
func refusalCase(t *testing.T, cwd, verb string) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), cwd, &out, []string{verb})

	if code != 1 {
		t.Fatalf("exit code = %d; want 1; output: %s", code, out.String())
	}
	if !strings.Contains(out.String(), "lym orch runs from the hub's prime worktree or a beam") {
		t.Errorf("refusal = %q; want the prime-or-beam wording", out.String())
	}
	if _, err := os.Stat(filepath.Join(cwd, lymdirs.DotLymDirName, orchDirName)); err == nil {
		t.Errorf(".lym/orch was created under %s; the refusal must land first", cwd)
	}
}

// storedstate_test.go seeds the sessions and the stored state of a hub with a pair, and checks where a move took them.

package hubmove_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
)

const (
	// strandGUID names the pair's one strand and its identity record.
	strandGUID = "strand-1"
	// runID names the pair's one run directory.
	runID = "run-1"
	// taskHead is the commit the seeded autorun approval was given at.
	taskHead = "0123456789012345678901234567890123456789"
	// starter is the agent that the seeded identity record says started the strand.
	starter = "tst:orch"
)

// storedKinds counts what a move changes of the state that seedStoredState writes.
func storedKinds() map[string]int {
	return map[string]int{
		"session folders renamed": 2, "strand tables rewritten": 1, "strand identity records moved": 1, "orch states rewritten": 1,
		"run folders with their paths rewritten": 1, "autorun approvals moved": 1, "hub view lists rewritten": 1,
		"dobby states rewritten": 1, "push ledger entries rewritten": 1,
	}
}

// statePath returns the dobby state of the worktree anchored at anchor.
func statePath(anchor string) string {
	return filepath.Join(anchor, lymdirs.DotLymDirName, lymdirs.BeamDirName, dobbyengine.StateFileName)
}

// tidyReportPath returns the report of the tidy that the dobby state of the worktree anchored at anchor names.
func tidyReportPath(anchor string) string {
	return filepath.Join(filepath.Dir(statePath(anchor)), dobbyengine.TidyDirName, "report.md")
}

// inProjects returns the session folder of workdir in the Claude config directory configDir of the test home.
func inProjects(configDir, workdir string) string {
	name := regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(workdir, "-")
	return filepath.Join(os.Getenv("HOME"), configDir, "projects", name)
}

// sessionFolders returns the session folders of the hub at hub: the pair's on account 1, and the prime's on the default.
func sessionFolders(t *testing.T, hub, prime string) map[string]string {
	t.Helper()
	pair := pairAt(t, hub).AnchorPath()
	primeRoot := filepath.Join(hub, prime)
	return map[string]string{pair: inProjects(accountkit.AccountDirName, pair), primeRoot: inProjects(".claude", primeRoot)}
}

// recordSessions appends a line of a session in workdir to the transcript in each folder, as a start or a resume does.
func recordSessions(t *testing.T, folders map[string]string) {
	t.Helper()
	for workdir, folder := range folders {
		transcript := filepath.Join(folder, "session.jsonl")
		earlier, err := os.ReadFile(transcript)
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read %s: %v", transcript, err)
		}
		filekit.Write(t, transcript, string(earlier)+`{"type":"user","cwd":"`+workdir+`","sessionId":"session"}`+"\n")
	}
}

// pairAt returns the pair of the hub at hub.
func pairAt(t *testing.T, hub string) *lymcwd.Location {
	t.Helper()
	pair, err := lymcwd.NamedWorktree(hub, pairSlug)
	if err != nil {
		t.Fatalf("locate the pair in %s: %v", hub, err)
	}
	return pair
}

// userStateDir returns the per-user lym state directory of the test binary.
func userStateDir(t *testing.T) string {
	t.Helper()
	dir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir: %v", err)
	}
	return dir
}

// approvalPath returns the autorun approval record of the worktree anchored at anchor.
func approvalPath(t *testing.T, anchor string) string {
	t.Helper()
	hash, err := standalonestate.Hash8(anchor)
	if err != nil {
		t.Fatalf("Hash8(%s): %v", anchor, err)
	}
	return filepath.Join(userStateDir(t), lymdirs.AutorunApprovalDirName, hash, lymdirs.AutorunApprovalFileName)
}

// identityPath returns the identity record of the pair's strand under anchor.
func identityPath(t *testing.T, anchor string) string {
	t.Helper()
	dir, err := reedengine.StrandIdentityDir(anchor)
	if err != nil {
		t.Fatalf("StrandIdentityDir(%s): %v", anchor, err)
	}
	return filepath.Join(dir, strandGUID)
}

// writeState writes value as the JSON record at path.
func writeState[T any](t *testing.T, path string, value T) {
	t.Helper()
	if err := state.WriteJSON(path, path+".lock", value); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// seedStoredState gives the hub at hub sessions, and the pair the state that lym reads after a start.
// It also writes a settings file of Claude that names the hub.
func seedStoredState(t *testing.T, hub, prime string) {
	t.Helper()
	recordSessions(t, sessionFolders(t, hub, prime))
	filekit.Write(t, filepath.Join(os.Getenv("HOME"), ".claude.json"), `{"projects":{"`+hub+`/task":{"hasTrustDialogAccepted":true}}}`)

	pair := pairAt(t, hub)
	anchor := pair.AnchorPath()
	dotLym := filepath.Join(anchor, lymdirs.DotLymDirName)
	runDir := filepath.Join(dotLym, "shuttle", runID)
	resume := "claude --settings '" + filepath.Join(runDir, "settings.json") + "'"
	table := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: strandGUID, Name: "tst:task:darn", Cmd: resume, ResumeCmd: resume}}}
	if err := reedengine.SaveState(dotLym, table); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	writeState(t, identityPath(t, anchor), reedengine.StrandIdentity{
		GUID: strandGUID, Name: "tst:task:darn", Worktree: anchor, Starter: starter,
		Socket: reedengine.ServerSocketPath(reedengine.ServerName(hub)), Binding: &reedengine.PaneBinding{PaneID: "%1", PanePID: 1},
	})
	if err := orchengine.SaveState(orchroute.Paths(pair), orchengine.State{Phase: orchengine.PhaseIdle, RunDir: runDir}); err != nil {
		t.Fatalf("SaveState of the orch: %v", err)
	}
	writeState(t, filepath.Join(runDir, "run.json"), shuttleengine.RunState{RunID: runID, StrandGUID: strandGUID, EventsPath: filepath.Join(runDir, "events.jsonl")})
	approval := approvalPath(t, anchor)
	if err := landingshed.WriteAutorunApproval(approval, approval+".lock", landingshed.AutorunApproval{TaskHead: taskHead}); err != nil {
		t.Fatalf("WriteAutorunApproval: %v", err)
	}
	view := hubview.Paths(userStateDir(t))
	if err := state.WriteJSON(view.State, view.StateLock, hubview.State{Token: "secret", Hubs: []hubview.HandedHub{{Path: hub}}}); err != nil {
		t.Fatalf("write the hub view's state: %v", err)
	}
	if err := dobbyengine.UpdateState(statePath(anchor), func(s *dobbyengine.State) error {
		s.Tidy = &dobbyengine.TidyState{ReportPath: tidyReportPath(anchor)}
		return nil
	}); err != nil {
		t.Fatalf("write the dobby state: %v", err)
	}
	if err := pushledger.Update(hub, pairSlug, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return pushledger.Entry{Worktree: pair.WorktreePath()}, true, nil
	}); err != nil {
		t.Fatalf("write the push ledger entry: %v", err)
	}
}

// requireStoredState fails the test unless the seeded state stands under the hub at hub, and none of it under former.
func requireStoredState(t *testing.T, hub, former, prime string) {
	t.Helper()
	for workdir, folder := range sessionFolders(t, hub, prime) {
		if _, err := os.Stat(filepath.Join(folder, "session.jsonl")); err != nil {
			t.Errorf("the session of %s is not found: %v", workdir, err)
		}
	}
	pair := pairAt(t, hub)
	anchor := pair.AnchorPath()
	runDir := filepath.Join(anchor, lymdirs.DotLymDirName, "shuttle", runID)
	table, err := reedengine.LoadState(filepath.Join(anchor, lymdirs.DotLymDirName))
	if err != nil || table == nil || len(table.Strands) != 1 {
		t.Fatalf("LoadState() = %+v, %v; want the one strand", table, err)
	}
	if want := "claude --settings '" + runDir + "/settings.json'"; table.Strands[0].ResumeCmd != want {
		t.Errorf("resume line = %s; want %s", table.Strands[0].ResumeCmd, want)
	}
	orch, err := orchengine.LoadState(orchroute.Paths(pair))
	if err != nil || orch.RunDir != runDir {
		t.Errorf("the orch's run directory = %s, %v; want %s", orch.RunDir, err, runDir)
	}
	run, found, err := shuttleengine.FindRun(shuttleengine.Config{}, anchor, strandGUID)
	if err != nil || run.EventsPath != filepath.Join(found, "events.jsonl") || found != runDir {
		t.Errorf("FindRun() = %+v in %s, %v; want the run in %s", run, found, err, runDir)
	}
	approval, found2, err := landingshed.ReadAutorunApproval(approvalPath(t, anchor), approvalPath(t, anchor)+".lock")
	if err != nil || !found2 || approval.TaskHead != taskHead {
		t.Errorf("the autorun approval = %+v, %v, %v; want the one given at %s", approval, found2, err, taskHead)
	}
	socket := reedengine.ServerSocketPath(reedengine.ServerName(hub))
	records, err := reedengine.ScanStrandIdentities(socket)
	if err != nil || len(records) != 1 || records[0].Worktree != anchor || records[0].Starter != starter || records[0].Binding != nil {
		t.Errorf("identity records on %s = %+v, %v; want the strand's own at %s with no pane", socket, records, err, anchor)
	}
	view, _, err := hubview.ReadState(hubview.Paths(userStateDir(t)))
	if err != nil || len(view.Hubs) != 1 || view.Hubs[0].Path != hub || view.Token != "secret" {
		t.Errorf("the hub view's state = %+v, %v; want the hub at %s", view, err, hub)
	}
	dobby, _, err := dobbyengine.ReadState(statePath(anchor))
	if err != nil || dobby.Tidy == nil || dobby.Tidy.ReportPath != tidyReportPath(anchor) {
		t.Errorf("the dobby state's tidy = %+v, %v; want its report at %s", dobby.Tidy, err, tidyReportPath(anchor))
	}
	owed, _, err := pushledger.Read(hub, pairSlug)
	if err != nil || owed.Worktree != pair.WorktreePath() {
		t.Errorf("the push ledger entry's worktree = %s, %v; want %s", owed.Worktree, err, pair.WorktreePath())
	}
	formerAnchor := strings.Replace(anchor, hub, former, 1)
	for _, gone := range []string{filepath.Dir(approvalPath(t, formerAnchor)), filepath.Dir(identityPath(t, formerAnchor))} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("Stat(%s) = %v; want the old place's records gone", gone, err)
		}
	}
}

// trackedState returns what git says of the tracked files in each checkout of the hub at hub, its head included.
func trackedState(t *testing.T, hub, prime string) string {
	t.Helper()
	var all []string
	for _, name := range []string{prime, pairSlug} {
		worktree, err := lymcwd.NamedWorktree(hub, name)
		if err != nil {
			t.Fatalf("locate %s: %v", name, err)
		}
		for _, checkout := range []string{worktree.WorktreePath(), fabricengine.RecordsWorktree(worktree)} {
			all = append(all, gitkit.Git(t, checkout, "rev-parse", "HEAD"), gitkit.Git(t, checkout, "status", "--porcelain"))
		}
	}
	bolt := fabriclayout.BoltDir(hub)
	return strings.Join(append(all, gitkit.Git(t, bolt, "rev-parse", "HEAD"), gitkit.Git(t, bolt, "status", "--porcelain")), "\n")
}

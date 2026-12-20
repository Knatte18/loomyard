// remotecontrol_test.go covers remote control without a live session.
// It covers the name a launch passes and the pane it marks once the session connects.
// It also covers the RC click over a fake inject, and `rc-on --strand` over fake creel and reed seams.

package orchcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// remoteControlTemplate is the template value of orch.remote_control_name.
const remoteControlTemplate = "{machine}::{name}"

// TestStart_LaunchPassesAndMarksRemoteControl pins the name a relaunch passes on the orch spec.
// It also pins the pane mark the relaunch asks for:
// the new strand's guid once the session records its connection past the pre-launch checkpoint, and none otherwise.
func TestStart_LaunchPassesAndMarksRemoteControl(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		switchOn bool
		// noRemoteControl runs the orch on an engine set whose default has no remote control.
		noRemoteControl bool
		// codexDefault runs the orch on an engine set whose default engine is codex and that also holds claude.
		codexDefault bool
		// unlisted launches with no listed orch strand, so the name forms from the worktree's fixed strand name.
		// The harness hub is no git repository, so that name cannot be formed and the launch goes without remote control.
		unlisted bool
		// machineErr fails the machine name the remote session's name carries.
		machineErr error
		// markErr fails the pane mark, which must never fail the launch.
		markErr error
		// recordedSession seeds the orch state with this session id, so the launch resumes it.
		recordedSession string
		// resumeErr fails the resume of recordedSession, so the launch falls back to a fresh session.
		resumeErr error
		// notConnected makes the session record no remote-control connection, as when the provider refuses it.
		notConnected bool
		// checkpointErr fails the read of the record's end before a resume.
		checkpointErr error
		wantName      string
		// wantAwait is the session and checkpoint the connection was awaited from, empty for no wait.
		wantAwait string
		wantMark  bool
	}{
		{name: "SwitchOn", switchOn: true, wantName: "neve::tst:orch", wantAwait: "minted-id@0", wantMark: true},
		{name: "RefusedConnectionLeavesThePaneUnmarked", switchOn: true, notConnected: true, wantName: "neve::tst:orch", wantAwait: "minted-id@0"},
		{name: "FailedMarkStillLaunches", switchOn: true, markErr: errors.New("tmux is gone"), wantName: "neve::tst:orch", wantAwait: "minted-id@0", wantMark: true},
		{name: "SwitchOff"},
		{name: "EngineWithoutRemoteControl", switchOn: true, noRemoteControl: true},
		{name: "CodexDefaultEngineStillTakesTheOrchsPinnedEngine", switchOn: true, codexDefault: true, wantName: "neve::tst:orch", wantAwait: "minted-id@0", wantMark: true},
		{name: "NoListedStrandWithoutAFixedName", switchOn: true, unlisted: true},
		{name: "MachineNameFails", switchOn: true, machineErr: errors.New("no hostname")},
		{name: "ResumedSessionCountsOnlyPastTheCheckpoint", switchOn: true, recordedSession: "sess-1", wantName: "neve::tst:orch", wantAwait: "sess-1@42", wantMark: true},
		{
			name: "ResumeFallingBackToAFreshLaunchCountsTheWholeTranscript", switchOn: true, recordedSession: "sess-1", resumeErr: noTranscriptErr,
			wantName: "neve::tst:orch", wantAwait: "minted-id@0", wantMark: true,
		},
		{name: "UnreadableCheckpointLeavesThePaneUnmarked", switchOn: true, recordedSession: "sess-1", checkpointErr: errors.New("transcript unreadable"), wantName: "neve::tst:orch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var listed []reedengine.StrandStatus
			if !tt.unlisted {
				listed = append(listed, reedengine.StrandStatus{GUID: "old-guid", Name: "tst:orch"})
			}
			h := newStartHarness(t, listed...)
			h.starter.resumeErr = tt.resumeErr
			h.cli.cfg.RemoteControl, h.cli.cfg.RemoteControlName = tt.switchOn, remoteControlTemplate
			h.cli.machineName = func() (string, error) { return "neve", tt.machineErr }
			var marked, awaited []string
			h.cli.markRemoteControl = func(guid string) error {
				marked = append(marked, guid)
				return tt.markErr
			}
			h.cli.remoteControlCheckpoint = func(string) (int64, error) { return 42, tt.checkpointErr }
			h.cli.awaitRemoteControl = func(sessionID string, checkpoint int64) (bool, error) {
				awaited = append(awaited, fmt.Sprintf("%s@%d", sessionID, checkpoint))
				return !tt.notConnected, nil
			}
			if tt.noRemoteControl {
				h.cli.engines = shuttleengine.NewEngineSet("none", nil)
			}
			if tt.codexDefault {
				h.cli.engines = shuttleengine.NewEngineSet("codex", map[string]shuttleengine.Engine{"claude": claudeengine.New()})
			}
			if tt.recordedSession != "" {
				saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old-guid", SessionID: tt.recordedSession})
			}

			if code, env := h.run(t); code != 0 {
				t.Fatalf("beamUp exit %d, env %v; want 0", code, env)
			}

			wantStarts, wantResume := 1, tt.recordedSession
			if tt.resumeErr != nil {
				wantStarts, wantResume = 2, ""
			}
			if len(h.starter.specs) != wantStarts {
				t.Fatalf("started %d sessions; want %d", len(h.starter.specs), wantStarts)
			}
			spec := h.starter.specs[len(h.starter.specs)-1]
			if spec.RemoteControlName != tt.wantName {
				t.Errorf("orch spec RemoteControlName = %q; want %q", spec.RemoteControlName, tt.wantName)
			}
			if spec.ResumeSessionID != wantResume {
				t.Errorf("orch spec ResumeSessionID = %q; want %q", spec.ResumeSessionID, wantResume)
			}
			if got := strings.Join(awaited, "; "); got != tt.wantAwait {
				t.Errorf("awaited the connection from %q; want %q", got, tt.wantAwait)
			}
			var wantMarked []string
			if tt.wantMark {
				wantMarked = []string{"new-guid"}
			}
			if !slices.Equal(marked, wantMarked) {
				t.Errorf("marked strands = %v; want %v", marked, wantMarked)
			}
		})
	}

	t.Run("StrandChoice", func(t *testing.T) {
		t.Parallel()
		choices := []struct {
			facts  remoteStrandFacts
			want   string
			wantOK bool
		}{
			{facts: remoteStrandFacts{listed: true, listedName: "tst:orch"}},
			{facts: remoteStrandFacts{enabled: true, listed: true, listedName: "tst:orch"}, want: "tst:orch", wantOK: true},
			{facts: remoteStrandFacts{enabled: true, fixedName: "tst:slug:orch"}, want: "tst:slug:orch", wantOK: true},
			{facts: remoteStrandFacts{enabled: true, fixedErr: errors.New("no shortname")}},
		}
		for _, tt := range choices {
			if got, ok := remoteControlStrand(tt.facts); got != tt.want || ok != tt.wantOK {
				t.Errorf("remoteControlStrand(%+v) = (%q, %v); want (%q, %v)", tt.facts, got, ok, tt.want, tt.wantOK)
			}
		}
	})
}

// TestRemoteControlOnVerb_QueuesForTheClientsPaneWithoutMarkingIt runs the rc-on verb against a fake tmux script.
// An agent pane gets the command queued and is left unmarked, since only its session's recorded connection lights it,
// and a client whose active pane cannot be read fails the verb naming the client, with nothing queued or marked.
func TestRemoteControlOnVerb_QueuesForTheClientsPaneWithoutMarkingIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the fake tmux is a shell script")
	}
	tests := []struct {
		name string
		// paneReadFails makes the fake tmux fail the list-clients that reads the active pane.
		paneReadFails bool
		wantCode      int
		wantError     string
		wantInject    string
	}{
		{name: "AgentPaneIsQueuedAndLeftUnmarked", wantInject: "tst:orch neve::tst:orch"},
		{name: "UnreadablePaneNamesTheClient", paneReadFails: true, wantCode: 1, wantError: `read the active pane of client "/dev/pts/3"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			log := filepath.Join(dir, "calls.log")
			paneRead := "printf '%s\\t%s\\t%s\\t\\n' '/dev/pts/3' '%7' 'tst:orch'"
			if tt.paneReadFails {
				paneRead = "echo no server >&2; exit 1"
			}
			script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\ncase \"$*\" in\n*'list-clients -F '*) " + paneRead + " ;;\nesac\n"
			tmuxPath := filepath.Join(dir, "tmux")
			if err := os.WriteFile(tmuxPath, []byte(script), 0o755); err != nil {
				t.Fatalf("write the fake tmux: %v", err)
			}
			c := newTestCLI(t, &fakeStrands{})
			c.cfg.RemoteControlName = remoteControlTemplate
			c.machineName = func() (string, error) { return "neve", nil }
			c.pendingRemoteControl = func(string, string) (int64, error) { return 0, nil }
			var injected []string
			c.injectRemoteControl = func(signer, receiver, name string) (int64, error) {
				injected = append(injected, signer+receiver+" "+name)
				return 1, nil
			}

			var out bytes.Buffer
			code := clihelp.Execute(c.remoteControlOnCmd(), &out, []string{"--socket", "/tmp/sock", "--tmux", tmuxPath, "--client", "/dev/pts/3"})

			var env map[string]any
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatalf("output %q is not one JSON object: %v", out.String(), err)
			}
			if code != tt.wantCode {
				t.Errorf("rc-on exit %d, env %v; want %d", code, env, tt.wantCode)
			}
			if got, _ := env["error"].(string); !strings.Contains(got, tt.wantError) {
				t.Errorf("rc-on error = %q; want it to contain %q", got, tt.wantError)
			}
			if got := strings.Join(injected, "; "); got != tt.wantInject {
				t.Errorf("injected %q; want %q", got, tt.wantInject)
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("read the fake tmux's call log: %v", err)
			}
			if strings.Contains(string(calls), "set-option") {
				t.Errorf("tmux calls %q; want the pane mark left alone", calls)
			}
		})
	}
}

// TestTurnOnRemoteControl pins the RC click:
// it queues the command under the name orch.remote_control_name forms for the clicked agent,
// and every refusal queues nothing.
func TestTurnOnRemoteControl(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	injectFailed := errors.New("creel is down")
	tests := []struct {
		name      string
		pane      reedengine.AgentPane
		injectErr error
		// pending is the id of a command with no outcome yet, 0 for none.
		pending int64
		// wantInject is the receiver and name queued, empty for none.
		wantInject string
		wantErr    string
	}{
		{
			name:       "Queues",
			pane:       reedengine.AgentPane{PaneID: "%1", StrandName: "tst:orch"},
			wantInject: "tst:orch neve::tst:orch",
		},
		{
			name:       "ServesAnAgentOtherThanTheOrch",
			pane:       reedengine.AgentPane{PaneID: "%2", StrandName: "tst:slug:darn"},
			wantInject: "tst:slug:darn neve::tst:slug:darn",
		},
		{name: "PaneWithNoAgentRefuses", pane: reedengine.AgentPane{PaneID: "%3"}, wantErr: "runs no agent"},
		{
			name:    "PaneAlreadyMarkedRefuses",
			pane:    reedengine.AgentPane{PaneID: "%1", StrandName: "tst:orch", RemoteControlOn: true},
			wantErr: "already on",
		},
		{
			name:    "PendingCommandRefuses",
			pane:    reedengine.AgentPane{PaneID: "%1", StrandName: "tst:orch"},
			pending: 5, wantErr: "still pending",
		},
		{
			name:    "UnparseableStrandNameFails",
			pane:    reedengine.AgentPane{PaneID: "%4", StrandName: "not-an-agent-name"},
			wantErr: "does not parse",
		},
		{
			name:       "FailedInjectFails",
			pane:       reedengine.AgentPane{PaneID: "%1", StrandName: "tst:orch"},
			injectErr:  injectFailed,
			wantInject: "tst:orch neve::tst:orch", wantErr: injectFailed.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newTestCLI(t, &fakeStrands{})
			c.cfg.RemoteControlName = remoteControlTemplate
			c.machineName = func() (string, error) { return "neve", nil }
			c.pendingRemoteControl = func(string, string) (int64, error) { return tt.pending, nil }
			var injected []string
			c.injectRemoteControl = func(signer, receiver, name string) (int64, error) {
				injected = append(injected, signer+receiver+" "+name)
				return 1, tt.injectErr
			}

			_, err := c.turnOnRemoteControl(tt.pane)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("turnOnRemoteControl() = %v; want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("turnOnRemoteControl() = %v; want an error containing %q", err, tt.wantErr)
			}
			if got := strings.Join(injected, "; "); got != tt.wantInject {
				t.Errorf("injected %q; want %q", got, tt.wantInject)
			}
		})
	}
}

// TestPaneStrandAmong pins that a caller is placed in a pane of whichever listed hub runs it,
// and that an unreadable hub is reported only when no hub's pane holds the caller.
func TestPaneStrandAmong(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name           string
		pid            int
		firstErr       error
		wantStrand     string
		wantUnreadable bool
	}{
		{name: "PaneOfTheSecondHub", pid: 20, wantStrand: "oth:orch"},
		{name: "PaneOfTheSecondHubBehindAnUnreadableFirst", pid: 20, firstErr: errors.New("no listing"), wantStrand: "oth:orch"},
		{name: "NoPane", pid: 30},
		{name: "NoPaneAndAnUnreadableHub", pid: 30, firstErr: errors.New("no listing"), wantUnreadable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hubStrands := func(hubPath string) ([]creelengine.Strand, error) {
				if hubPath == "first" {
					return nil, tt.firstErr
				}
				return []creelengine.Strand{{Name: "oth:orch", Live: true, PanePID: 20}}, nil
			}
			noParent := func(int) (int, bool) { return 0, false }

			strand, unreadable := paneStrandAmong(tt.pid, []string{"first", "second"}, hubStrands, noParent)

			if strand != tt.wantStrand || (unreadable != "") != tt.wantUnreadable {
				t.Errorf("paneStrandAmong(%d) = (%q, %q); want strand %q, unreadable %v", tt.pid, strand, unreadable, tt.wantStrand, tt.wantUnreadable)
			}
		})
	}
}

// remoteControlHub is one hub's fake creel and reed for `rc-on --strand`.
type remoteControlHub struct {
	// running holds the strands a pane runs, and marked those whose pane carries the RC mark.
	running, marked map[string]bool
	// connects marks a strand once its command was taken, as creel does when the session records its connection.
	connects bool
	outcome  creelengine.OutcomeKind
	awaitErr error
	// pending is the id of a remote-control command with no outcome yet, 0 for none.
	pending int64
	// injected logs each command queued as signer|receiver|name, and awaited each inject id waited on.
	injected []string
	awaited  []int64
}

// wire points c's remote-control seams at the hub.
func (h *remoteControlHub) wire(c *orchCLI) {
	c.cfg.RemoteControlName = remoteControlTemplate
	c.machineName = func() (string, error) { return "neve", nil }
	c.strandRemoteControl = func(name string) (bool, bool, error) { return h.running[name], h.marked[name], nil }
	c.pendingRemoteControl = func(string, string) (int64, error) { return h.pending, nil }
	var receiver string
	c.injectRemoteControl = func(signer, to, name string) (int64, error) {
		receiver = to
		h.injected = append(h.injected, signer+"|"+to+"|"+name)
		return 7, nil
	}
	c.awaitInject = func(signer string, id int64, timeout time.Duration) (creelengine.OutcomeKind, error) {
		h.awaited = append(h.awaited, id)
		if h.awaitErr != nil {
			return "", h.awaitErr
		}
		if h.connects {
			h.marked[receiver] = true
		}
		return h.outcome, nil
	}
}

// TestRemoteControlOnStrand runs `rc-on --strand` over fake creel and reed seams.
// It pins who may name which strand and what the command is signed as.
// It also pins that only a caller naming another strand waits, and what the verb reports.
// No refusal queues anything.
func TestRemoteControlOnStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		orch     = "tst:orch"
		darn     = "tst:slug:darn"
		otherOrc = "oth:orch"
	)
	tests := []struct {
		name               string
		caller, unreadable string
		strand             string
		// notRunning leaves the strand without a pane, and alreadyMarked marks its pane before the call.
		notRunning, alreadyMarked bool
		// refused makes the session record no connection, as when the provider refuses it.
		refused bool
		// untrusted makes the hub of otherOrc not trust this one, and pending seeds a command with no outcome yet.
		untrusted bool
		pending   int64
		outcome   creelengine.OutcomeKind
		awaitErr  error
		wantCode  int
		// wantError is a substring of the refusal, empty for success.
		wantError string
		// wantInject is the command queued in the strand's hub, as signer|receiver|name, empty for none.
		wantInject string
		// wantOtherHub expects the command queued in the hub of otherOrc rather than this one.
		wantOtherHub bool
		wantAwait    bool
		wantOutcome  string
		// wantConnected is the reported connection, empty when the report carries none.
		wantConnected string
	}{
		{
			name: "OrchNamingAnotherStrandWaitsAndReportsConnected", caller: orch, strand: darn, outcome: creelengine.OutcomeInjected,
			wantInject: "|" + darn + "|neve::" + darn, wantAwait: true, wantOutcome: "injected", wantConnected: "true",
		},
		{
			name: "RefusedConnectionReportsNotConnected", caller: orch, strand: darn, outcome: creelengine.OutcomeInjected, refused: true,
			wantInject: "|" + darn + "|neve::" + darn, wantAwait: true, wantOutcome: "injected", wantConnected: "false",
		},
		{name: "ProcessOutsideEveryPaneIsRefused", strand: darn, wantCode: 1, wantError: "from an orch's pane"},
		{name: "UntrustedOtherHubIsRefused", caller: orch, strand: otherOrc, untrusted: true, wantCode: 1, wantError: "creel.trusted_hubs"},
		{name: "NumberedOrchNamingAnotherHubIsRefused", caller: "tst:orch-2", strand: otherOrc, wantCode: 1, wantError: "acts on another hub"},
		{name: "StrandOfAnotherHubNamingAThirdIsRefused", caller: "oth:slug:darn", strand: otherOrc, wantCode: 1, wantError: "only for itself"},
		{name: "PendingCommandIsNotQueuedAgain", caller: orch, strand: darn, pending: 5, wantOutcome: "queued"},
		{name: "MarkedStrandNamingItselfReportsConnected", caller: darn, strand: darn, alreadyMarked: true, wantConnected: "true"},
		{name: "EmptyNameIsRefused", caller: orch, strand: "", wantCode: 1, wantError: "does not parse"},
		{
			name: "StrandNamingItselfSignsAsItselfAndDoesNotWait", caller: darn, strand: darn,
			wantInject: darn + "|" + darn + "|neve::" + darn, wantOutcome: "queued",
		},
		{
			name: "OrchNamingItselfSignsAsTheProgramAndDoesNotWait", caller: orch, strand: orch,
			wantInject: "|" + orch + "|neve::" + orch, wantOutcome: "queued",
		},
		{
			name: "AnotherHubsStrandIsQueuedInThatHub", caller: orch, strand: otherOrc, outcome: creelengine.OutcomeInjected,
			wantInject: "|" + otherOrc + "|neve::" + otherOrc, wantOtherHub: true, wantAwait: true, wantOutcome: "injected", wantConnected: "true",
		},
		{
			name: "BusyStrandAtTheTimeoutReportsQueued", caller: orch, strand: darn, awaitErr: creelengine.ErrWaitTimeout,
			wantInject: "|" + darn + "|neve::" + darn, wantAwait: true, wantOutcome: "queued",
		},
		{
			name: "ExpiredCommandFails", caller: orch, strand: darn, outcome: creelengine.OutcomeExpired,
			wantCode: 1, wantError: "expired", wantInject: "|" + darn + "|neve::" + darn, wantAwait: true,
		},
		{name: "StrandNamingAnotherIsRefused", caller: darn, strand: orch, wantCode: 1, wantError: "only for itself"},
		{name: "UnknownPaneIsRefused", unreadable: "the hub's strands cannot be listed", strand: darn, wantCode: 1, wantError: "cannot be told"},
		{name: "StrandNoPaneRunsIsRefused", caller: orch, strand: darn, notRunning: true, wantCode: 1, wantError: "no pane runs"},
		{name: "MarkedStrandIsRefused", caller: orch, strand: darn, alreadyMarked: true, wantCode: 1, wantError: "already on"},
		{name: "UnparseableNameIsRefused", caller: orch, strand: "not-an-agent-name", wantCode: 1, wantError: "does not parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			newHub := func() *remoteControlHub {
				return &remoteControlHub{
					running:  map[string]bool{orch: true, otherOrc: true, darn: !tt.notRunning},
					marked:   map[string]bool{darn: tt.alreadyMarked},
					connects: !tt.refused, outcome: tt.outcome, awaitErr: tt.awaitErr, pending: tt.pending,
				}
			}
			own, other := newHub(), newHub()
			c := newTestCLI(t, &fakeStrands{})
			own.wire(c)
			otherCLI := newTestCLI(t, &fakeStrands{})
			other.wire(otherCLI)
			c.callerStrand = func() (string, string) { return tt.caller, tt.unreadable }
			// Only the hub of otherOrc trusts, and only this one, so swapped arguments are untrusted.
			c.hubTrusts = func(target, sender string) (bool, string, error) {
				return !tt.untrusted && target == "oth" && sender == "tst", "owner/repo", nil
			}
			c.hubOf = func(shortname string) (*orchCLI, error) {
				if shortname == "oth" {
					return otherCLI, nil
				}
				return c, nil
			}

			var out bytes.Buffer
			code := clihelp.Execute(c.remoteControlOnCmd(), &out, []string{"--strand", tt.strand})

			var env map[string]any
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatalf("output %q is not one JSON object: %v", out.String(), err)
			}
			if code != tt.wantCode {
				t.Errorf("rc-on --strand %s exit %d, env %v; want %d", tt.strand, code, env, tt.wantCode)
			}
			if got, _ := env["error"].(string); !strings.Contains(got, tt.wantError) || (tt.wantError == "") != (got == "") {
				t.Errorf("rc-on error = %q; want %q", got, tt.wantError)
			}
			queuedIn, idle := own, other
			if tt.wantOtherHub {
				queuedIn, idle = other, own
			}
			if got := strings.Join(queuedIn.injected, "; "); got != tt.wantInject {
				t.Errorf("queued %q; want %q", got, tt.wantInject)
			}
			if len(idle.injected) != 0 {
				t.Errorf("queued %q in the hub the strand is not of; want nothing", idle.injected)
			}
			if got := len(queuedIn.awaited) > 0; got != tt.wantAwait {
				t.Errorf("waited for the outcome = %v; want %v", got, tt.wantAwait)
			}
			if tt.wantCode != 0 {
				return
			}
			if got, _ := env["outcome"].(string); got != tt.wantOutcome {
				t.Errorf("outcome = %q; want %q", got, tt.wantOutcome)
			}
			gotConnected := ""
			if connected, ok := env["connected"].(bool); ok {
				gotConnected = fmt.Sprint(connected)
			}
			if gotConnected != tt.wantConnected {
				t.Errorf("connected = %q; want %q", gotConnected, tt.wantConnected)
			}
		})
	}
}

//go:build linux

// buttonclick_integration_test.go drives runButtonVia against a real tmux server and attached clients.
// The real process runner runs the click's commands, with a recorder script standing in for the lym binary.

package reedengine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRunButton_StrandNamesTheClickingClientsOwnPane pins which pane {strand} reads.
// It takes the name on the active pane of the clicking client's own session.
// Another client, attached to another session after it, does not change the name.
func TestRunButton_StrandNamesTheClickingClientsOwnPane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	const otherSession = "other"
	if err := e.tmux.run("new-session", "-d", "-s", otherSession); err != nil {
		t.Fatalf("new-session %s: %v", otherSession, err)
	}
	strandNames := map[string]string{e.SessionName(): "tc:orch", otherSession: "tc:a-task:agent"}
	sessions := attachOneClientPerSession(t, e, e.SessionName(), otherSession)
	for _, s := range sessions {
		if err := e.tmux.run("set-option", "-p", "-t", s.paneID, strandNamePaneOption, strandNames[s.name]); err != nil {
			t.Fatalf("set the strand name on %s: %v", s.paneID, err)
		}
	}
	spec := buttonSpec{Shell: "/bin/sh", Flag: "-c", Dir: t.TempDir(), Entries: []buttonSpecEntry{
		{Index: 0, Label: "name", Run: "printf %s {strand}", Strand: true},
	}}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), buttonSpecOption, string(specJSON)); err != nil {
		t.Fatalf("set the spec option: %v", err)
	}
	posix := shell.Posix()

	for _, s := range sessions {
		var scripts []string
		deps := buttonDeps{
			run: func(shellPath, flag, script, dir string) (string, int, error) {
				scripts = append(scripts, script)
				return "", 0, nil
			},
			executablePath: func() (string, error) { return "", errors.New("the entry raises no prompt") },
			anchorOf:       func(dir string) (string, error) { return dir, nil },
			sh:             posix,
		}
		runButtonVia(e.tmux, ButtonRequest{TmuxPath: e.cfg.Tmux, Session: e.SessionName(), Range: "lymbtn0", Client: s.client}, deps)

		if want := []string{"printf %s " + posix.Quote(strandNames[s.name])}; !slices.Equal(scripts, want) {
			t.Errorf("click by the client in session %s ran %q; want %q", s.name, scripts, want)
		}
	}
}

// TestRunButton_RealTmux runs the prompting kinds of spec entry through one real server with an attached client.
// A plain entry runs in the run directory through the real process runner.
// A confirm prompt is answered in the client's terminal and re-enters through the recorder with its hash and session.
// An ask prompt carries every shell and tmux metacharacter of the answer into the file intact.
// Escape at it runs nothing and leaves the answer option alone.
func TestRunButton_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	runDir := filepath.Join(t.TempDir(), "run dir")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	recordPath := filepath.Join(t.TempDir(), "recorded-args")
	recorder := filepath.Join(t.TempDir(), "lym-recorder")
	script := "#!/bin/sh\ncase \"$1\" in slack|orch|fabric|beam) exit 0;; esac\nprintf '%s\\n' \"$@\" > " + recordPath + "\n"
	if err := os.WriteFile(recorder, []byte(script), 0o755); err != nil {
		t.Fatalf("write recorder script: %v", err)
	}

	e := newIntegrationEngine(t, "on")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	pty := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(bindingsClientCols, bindingsClientRows)...), bindingsClientCols, bindingsClientRows)
	waitForClientAttached(t, e, 15*time.Second)
	client := strings.TrimSpace(mustTmuxOutput(t, e, "list-clients", "-t", exactSessionTarget(e.SessionName()), "-F", "#{client_name}"))

	spec := buttonSpec{Shell: "/bin/sh", Flag: "-c", Dir: runDir, Entries: []buttonSpecEntry{
		{Index: 0, Label: "where", Run: "pwd > out"},
		{Index: 1, Label: "ask", Run: "touch confirmed", Confirm: "go?"},
		{Index: 3, Label: "say", Run: "printf %s {answer} > answer", Ask: "Say what:", AskDefault: "dflt"},
	}}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), buttonSpecOption, string(specJSON)); err != nil {
		t.Fatalf("set the spec option: %v", err)
	}
	posix := shell.Posix()
	deps := buttonDeps{
		run:            runButtonScript,
		executablePath: func() (string, error) { return recorder, nil },
		anchorOf:       func(dir string) (string, error) { return dir, nil },
		sh:             posix,
	}
	request := func(rangeName, clickingClient string) ButtonRequest {
		return ButtonRequest{TmuxPath: e.cfg.Tmux, SocketPath: "", Session: e.SessionName(), Range: rangeName, Client: clickingClient}
	}

	runButtonVia(e.tmux, request("lymbtn0", client), deps)
	where, err := os.ReadFile(filepath.Join(runDir, "out"))
	if err != nil {
		t.Fatalf("read out: %v", err)
	}
	gotDir, _ := filepath.EvalSymlinks(strings.TrimSpace(string(where)))
	wantDir, _ := filepath.EvalSymlinks(runDir)
	if gotDir != wantDir {
		t.Errorf("the plain entry ran in %q, want the run directory %q", gotDir, wantDir)
	}

	// confirm-before returns only once the prompt is answered, so the click runs beside the answer.
	// A "y" typed before the prompt opens lands in the pane harmlessly, so the answer is repeated until the click returns.
	prompted := make(chan struct{})
	go func() {
		defer close(prompted)
		runButtonVia(e.tmux, request("lymbtn1", client), deps)
	}()
	waitUntil(t, 10*time.Second, "the click never returned after a y was typed", func() bool {
		select {
		case <-prompted:
			return true
		default:
		}
		if _, err := pty.master.WriteString("y"); err != nil {
			t.Fatalf("answer the prompt: %v", err)
		}
		return false
	})
	var recorded []string
	waitUntil(t, 10*time.Second, "the confirmed line never ran the recorder", func() bool {
		raw, err := os.ReadFile(recordPath)
		recorded = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		return err == nil && len(recorded) > 1
	})
	for _, want := range []string{"--confirmed", buttonRunHash("touch confirmed"), e.SessionName()} {
		if !containsArg(recorded, want) {
			t.Errorf("recorded arguments = %q, want them to carry %q", recorded, want)
		}
	}

	// The rows share one client and one session option, so they run in order.
	// The Escape row comes last, so a row that wrongly ran its template would overwrite the stale value seeded before it.
	const askRun = "printf %s {answer} > answer"
	answerPath := filepath.Join(runDir, "answer")
	answerTarget := exactSessionWindowTarget(e.SessionName())
	typeAnswer := func(typed string) {
		t.Helper()
		for _, path := range []string{answerPath, recordPath} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatalf("clear %s: %v", path, err)
			}
		}
		pty.forget()
		returned := make(chan struct{})
		go func() {
			defer close(returned)
			runButtonVia(e.tmux, request("lymbtn3", client), deps)
		}()
		waitUntil(t, 10*time.Second, "the ask prompt never drew", func() bool { return pty.drew("Say what:") })
		if _, err := pty.master.WriteString(typed); err != nil {
			t.Fatalf("type the answer: %v", err)
		}
		waitUntil(t, 10*time.Second, "the click never returned after the answer was typed", func() bool {
			select {
			case <-returned:
				return true
			default:
				return false
			}
		})
	}

	const typedAnswer = "it's \"q\" \\ $HOME ; ~ #{session_name} a  b"
	typeAnswer(typedAnswer + "\r")
	waitUntil(t, 10*time.Second, "the answered line never ran the recorder", func() bool {
		_, err := os.Stat(recordPath)
		return err == nil
	})
	answered := request("lymbtn3", client)
	answered.Answered, answered.Hash = true, buttonRunHash(askRun)
	runButtonVia(e.tmux, answered, deps)
	got, err := os.ReadFile(answerPath)
	if err != nil {
		t.Fatalf("read answer: %v", err)
	}
	if string(got) != typedAnswer {
		t.Errorf("the ask entry wrote %q, want %q", got, typedAnswer)
	}

	if err := e.tmux.run("set-option", "-t", answerTarget, buttonAnswerOption, "stale"); err != nil {
		t.Fatalf("seed the answer option: %v", err)
	}
	typeAnswer("\x1b")
	if _, err := os.Stat(recordPath); err == nil {
		t.Errorf("an answered line ran after Escape, want no re-entry")
	}
	if got := strings.TrimSpace(mustTmuxOutput(t, e, "show-options", "-qv", "-t", answerTarget, buttonAnswerOption)); got != "stale" {
		t.Errorf("the answer option = %q after Escape, want it left at %q", got, "stale")
	}
}

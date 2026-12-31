// tent_linux_test.go follows a session launched in a tent by the process around it, for which a sleep stands in.

package claudeengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// inTentEngine is Claude whose every launch is in a tent, keeping the latest one.
type inTentEngine struct {
	*Claude
	launch *shuttleengine.Launch
}

func (e inTentEngine) Prepare(runDir string, spec shuttleengine.Spec, cfg shuttleengine.Config) (shuttleengine.Launch, error) {
	spec.InTent = true
	launch, err := e.Claude.Prepare(runDir, spec, cfg)
	// No hook runs behind the fake pane, so the start is not to wait for a session-start line.
	launch.RecordsSessionStarts = false
	*e.launch = launch
	return launch, err
}

// startInTent starts a run of engine in workdir over a pane that reads idle, and returns its launch and run directory.
func startInTent(t *testing.T, engine *Claude, workdir, output string) (shuttleengine.Launch, string) {
	t.Helper()
	idle, err := os.ReadFile(filepath.Join("testdata", "pane-idle-eol-mark.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	capture := func(string) (string, error) { return string(idle), nil }
	reed := &shuttlefake.Reed{CapturePaneFn: capture, CapturePaneStyledFn: capture}
	reed.AddStrandFn = func(spec reedengine.AddSpec) (reedengine.Strand, error) {
		strand := reedengine.Strand{GUID: "tent-test-guid", Name: spec.Role, SessionID: spec.SessionID}
		reed.Strands = append(reed.Strands, reedengine.StrandStatus{GUID: strand.GUID, Name: strand.Name, Live: true})
		return strand, nil
	}
	launch := &shuttleengine.Launch{}
	cfg := shuttleengine.Config{PollIntervalMS: 1000, LivenessEveryNPolls: 10, RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)}
	engines := shuttleengine.NewEngineSet(engineName, map[string]shuttleengine.Engine{engineName: inTentEngine{Claude: engine, launch: launch}})
	runner := shuttleengine.NewRunner(reed, engines, workdir, workdir, cfg)
	runner.SetClock(&virtualClock{now: time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)})
	run, err := runner.StartGated(shuttleengine.Spec{
		Prompt: "review", PromptEngine: engineName, Role: "tent-test", OutputFiles: []string{output},
		// A kind without a config role loads no skills, so the start types nothing into the pane.
		TentKind: agentconfig.RoleBurler, Timeout: time.Hour,
	}, nil)
	if err != nil {
		t.Fatalf("StartGated() = %v", err)
	}
	return *launch, run.RunDir()
}

func TestClaude_ASessionInATentLivesAsLongAsTheProcessAroundIt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: t.TempDir()}
	engine, _ := engineWithAccounts(t, "", worktree, registeredOneTwo...)
	loginAccounts(t, engine.home, 1, 2)
	if err := engine.SetAccount("B"); err != nil {
		t.Fatal(err)
	}
	workdir, output := t.TempDir(), filepath.Join(t.TempDir(), "review.md")
	launch, runDir := startInTent(t, engine, workdir, output)
	marker := launch.SessionID + " 0 " + runDir
	start := fmt.Sprintf("LYM_TENT_RUN='%s' '%s' 'tent' 'agent' '--engine' 'claude' '--kind' 'burler' '--write' '%s' '--write' '%s' '--' 'claude' ",
		marker, testLymPath, filepath.Dir(output), agentdirs.Hooks(runDir))
	if !strings.Contains(launch.Cmd, start) || !strings.Contains(launch.ResumeCmd, start) {
		t.Errorf("launch = %+v; want both lines to start Claude by %q", launch, start)
	}

	// The session took on a new id in the tent, as it does at a /clear.
	// Its events also name a session of another project.
	const cleared, elsewhere = "76543210-89ab-4cde-8f01-23456789abcd", "fedcba98-7654-4cde-8f01-23456789abcd"
	writeClaudeLayer(t, shuttleengine.EventsPath(runDir), fmt.Sprintf(
		`{"hook_event_name":"Stop","session_id":%q}`+"\n"+`{"hook_event_name":"Stop","session_id":%q}`+"\n", elsewhere, cleared))
	projects := filepath.Join(numberedConfigDir(engine.home, 2), projectsDirName)
	for _, id := range []string{launch.SessionID, cleared, resumeTestID} {
		writeClaudeLayer(t, filepath.Join(projectDirUnder(projects, workdir), id+".jsonl"), "{}\n")
	}
	writeClaudeLayer(t, filepath.Join(projectDirUnder(projects, t.TempDir()), elsewhere+".jsonl"), "{}\n")

	// The sleep in the background inherits the marker and outlives the process that the marker names.
	around := execkit.Command("sh", "-c", `export LYM_TENT_RUN="$1 $$ $2"; sleep 60 & exec sleep 60`, "sh", launch.SessionID, runDir)
	around.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := around.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-around.Process.Pid, syscall.SIGKILL) })
	pollkit.WaitFor(t, time.Minute, 5*time.Millisecond, "both processes carry the marker", func() bool {
		marked, err := proc.PIDsWithEnv(fmt.Sprintf("%s=%s %d %s", shuttleengine.TentRunEnv, launch.SessionID, around.Process.Pid, runDir))
		return err == nil && len(marked) == 2
	})

	check := func(id string, want shuttleengine.Liveness, wantPID int) {
		t.Helper()
		if got := engine.ProcessLiveness(id); got != want {
			t.Errorf("ProcessLiveness(%s) = %v; want %v", id, got, want)
		}
		if pid, held, err := engine.SessionHolder(id); err != nil || pid != wantPID || held != (wantPID != 0) {
			t.Errorf("SessionHolder(%s) = %d, %v, %v; want pid %d", id, pid, held, err, wantPID)
		}
		_, err := engine.CheckResume(id, workdir, "")
		var held *shuttleengine.SessionHeldError
		if wantPID == 0 && err != nil || wantPID != 0 && (!errors.As(err, &held) || held.PID != wantPID) {
			t.Errorf("CheckResume(%s) = %v; want it to name the holder %d", id, err, wantPID)
		}
	}
	check(launch.SessionID, shuttleengine.LivenessAlive, around.Process.Pid)
	check(cleared, shuttleengine.LivenessAlive, around.Process.Pid)
	check(resumeTestID, shuttleengine.LivenessUnproven, 0)

	if err := around.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = around.Wait()
	check(launch.SessionID, shuttleengine.LivenessDead, 0)
	check(cleared, shuttleengine.LivenessDead, 0)
	for id, want := range map[string]bool{launch.SessionID: true, cleared: true, resumeTestID: false, elsewhere: false} {
		if got, err := engine.StartedInTent(id); err != nil || got != want {
			t.Errorf("StartedInTent(%s) = %v, %v; want %v", id, got, err, want)
		}
	}

	own, foreign := filepath.Join(projectDirUnder(projects, workdir), cleared+".jsonl"), filepath.Join(t.TempDir(), "foreign.jsonl")
	writeClaudeLayer(t, foreign, "{}\n")
	for path, want := range map[string]string{own: own, foreign: ""} {
		if got := engine.transcriptNamedBy([]byte(fmt.Sprintf(`{"transcript_path":%q}`, path))); got != want {
			t.Errorf("transcriptNamedBy(%s) = %q; want %q", path, got, want)
		}
	}

	// With a file where the folder of the tent records was, nothing can be read of them.
	tentDir := filepath.Dir(engine.tentSessionsDir())
	if err := os.RemoveAll(tentDir); err != nil {
		t.Fatal(err)
	}
	writeClaudeLayer(t, tentDir, "")
	if got, err := engine.StartedInTent(launch.SessionID); err == nil {
		t.Errorf("StartedInTent() over records that do not read = %v, nil; want an error", got)
	}
	if got := engine.transcriptNamedBy([]byte(fmt.Sprintf(`{"transcript_path":%q}`, foreign))); got != "" {
		t.Errorf("transcriptNamedBy() of a foreign path over records that do not read = %q; want none", got)
	}
}

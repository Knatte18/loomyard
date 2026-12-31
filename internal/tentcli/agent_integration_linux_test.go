// agent_integration_linux_test.go starts a harmless program as an agent through the built lym and the installed tenter.

package tentcli_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stoppedEngine is a real engine whose Prepare records whether the launch is in a tent and ends the start there.
type stoppedEngine struct {
	shuttleengine.Engine
	shuttleengine.TentSessions
	inTent *bool
	stop   error
}

func (e stoppedEngine) Prepare(_ string, spec shuttleengine.Spec, _ shuttleengine.Config) (shuttleengine.Launch, error) {
	*e.inTent = spec.InTent
	return shuttleengine.Launch{}, e.stop
}

func TestAnAgentInATentWritesOnlyWhatItsKindMay(t *testing.T) {
	tiergate.Require(t, 6)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hub, err := filepath.EvalSymlinks(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	testmain.KillPushersOnCleanup(t, hub)
	hubforge.AddPair(t, h, "mine")
	own := h.PairCodeWorktree("mine")
	label := hubforge.TestShortname + ":mine:reviewer"
	review := filepath.Join(own, "_lym", "reviews", "code", "round-1", "reviewer")

	runner := shuttleengine.NewRunner(&shuttlefake.Reed{}, shuttlefake.EngineSet(&shuttlefake.Engine{}), own, own,
		shuttleengine.Config{RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	runner.SetStepTie(shuttleengine.StepTie{StepsDir: filepath.Join(own, "steps"), TraceID: "trace-1"})
	if _, err := runner.Start(shuttleengine.Spec{Prompt: "review", Role: label, OutputFiles: []string{filepath.Join(review, "review.md")}}); err != nil {
		t.Fatal(err)
	}

	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lym := filepath.Join(bin, "lym")
	lymbin.CopyExecutable(t, lymbin.Build(t), lym)
	filekit.WriteTree(t, filepath.Join(hub, "_tenter"), map[string]string{
		"policy.yaml":         "path: ..\nwrite: [.]\nread: ['" + bin + "']\npacks: [git, lym-door]\n",
		"packs/lym-door.yaml": "outside:\n  " + tentengine.DoorCommand + ": {doorman: " + lym + " tent doorman}\n",
	})
	tenter := func(args ...string) error {
		cmd := exec.CommandContext(context.WithoutCancel(t.Context()), "tenter", args...)
		cmd.Dir = hub
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("tenter %q: %w: %s", args, err, out)
		}
		return nil
	}
	if err := tenter("up", "--yes"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tenter("down", "--yes"); err != nil {
			t.Error(err)
		}
	})

	location, err := lymcwd.ResolveWorktree(own)
	if err != nil {
		t.Fatal(err)
	}
	access, err := hubgeom.NewReedAccess(location, shuttleengine.Worktree{})
	if err != nil {
		t.Fatal(err)
	}
	engine, err := access.Engines.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	recorded := filepath.Join(own, ".lym", "shuttle", "recorded")
	if err := os.MkdirAll(shuttleengine.HookDir(recorded), 0o755); err != nil {
		t.Fatal(err)
	}
	launch, err := engine.Prepare(recorded, shuttleengine.Spec{
		Prompt: "review", PromptEngine: "claude", OutputFiles: []string{filepath.Join(review, "recorded.md")},
		ConfigRole: agentconfig.RoleBurler, InTent: true,
	}, access.ShuttleConfig)
	if err != nil {
		t.Fatal(err)
	}
	session := launch.SessionID
	runDir := filepath.Join(own, ".lym", "shuttle", "none")
	// The environment passes into the tent by a file in the run's hook folder, which a launch lists as writable.
	hooks := agentdirs.Hooks(runDir)
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	trace := filepath.Base(t.TempDir()) + "-" + filepath.Base(hub)
	env := []string{
		agentname.StrandNameEnv + "=" + label, agentname.LymBinEnv + "=" + lym, logger.TraceIDEnv + "=" + trace,
		"CLAUDE_ENV_FILE=/an/env/file", "NOT_FOR_THE_TENT=1",
		shuttleengine.TentRunEnv + "=" + shuttleengine.TentMarker{SessionID: session, RunDir: runDir}.String(),
	}

	// With the camp up, a start of a kind the switch names is launched in a tent.
	launched := errors.New("launched")
	var launchedInTent bool
	engines := shuttleengine.NewEngineSet("claude", map[string]shuttleengine.Engine{
		"claude": stoppedEngine{Engine: engine, TentSessions: engine.(shuttleengine.TentSessions), inTent: &launchedInTent, stop: launched},
	})
	config := access.ShuttleConfig
	config.TentAgents = []agentconfig.Role{agentconfig.RoleBurler}
	tented := shuttleengine.NewRunner(&shuttlefake.Reed{}, engines, location.AnchorPath(), location.WorktreePath(), config)
	tented.SetTents(hubgeom.NewAgentTents(location))
	_, err = tented.Start(shuttleengine.Spec{
		Prompt: "review", HandWrittenPrompt: true, TentKind: agentconfig.RoleBurler,
		OutputFiles: []string{filepath.Join(review, "named.md")},
	})
	if !errors.Is(err, launched) || !launchedInTent {
		t.Errorf("Start() of a kind the switch names = %v, in a tent: %v; want a launch in one", err, launchedInTent)
	}
	words := func(kind agentconfig.Role, script string, args ...string) []string {
		agent := shuttleengine.TentAgent{Engine: "claude", Kind: kind, Writable: []string{review, hooks}}
		return append(append(agent.Words("sh"), "-c", script, "sh"), args...)
	}

	const script = `for path in "$@"; do if touch "$path" 2> /dev/null; then echo "open $path"; else echo "closed $path"; fi; done
echo "$CLAUDE_ENV_FILE $LYM_STRAND_NAME ${NOT_FOR_THE_TENT-unset} ${LYM_TENT_RUN-unset}"
"$LYM_BIN" loom output-paths`
	paths := []string{
		"_lym/reviews/code/round-1/reviewer/review.md", ".scratch/note", "main.go", "_lym/status.yaml", "_lym/reviews/code/round-1/x",
		".lym/shuttle/x", "../mine-other", "../" + lymdirs.BoltDirName + "/x",
	}
	for _, tt := range []struct {
		kind agentconfig.Role
		// open are the first paths of the list that the kind may write.
		open int
	}{{agentconfig.RoleBurler, 2}, {"burler-fixer", 3}} {
		stdout, stderr, code, err := lymbin.RunWithEnvSplit(lym, own, env, callTimeout, words(tt.kind, script, paths...)...)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		for i, path := range paths {
			state := "closed "
			if i < tt.open {
				state = "open "
			}
			want += state + path + "\n"
		}
		want += "/an/env/file " + label + " unset unset\n"
		if code != 0 || !strings.HasPrefix(stdout, want) || !strings.Contains(stdout, "review.md") {
			t.Errorf("%s in a tent = exit %d, %s%s\nwant exit 0, %sand its output path", tt.kind, code, stdout, stderr, want)
		}
	}

	// What runs outside for a tent follows the agent's name, so no other kind of agent starts under an orch's.
	asOrch := append(slices.Clone(env), agentname.StrandNameEnv+"="+hubforge.TestShortname+":mine:orch")
	if stdout, _, code, err := lymbin.RunWithEnvSplit(lym, own, asOrch, callTimeout, words("burler-fixer", "echo started")...); err != nil || code == 0 || strings.Contains(stdout, "started") {
		t.Errorf("a fixer under an orch's name = exit %d, %s (%v); want a refusal", code, stdout, err)
	}

	liveness := func() shuttleengine.Liveness {
		return engine.(shuttleengine.SessionProber).ProcessLiveness(session)
	}
	inside := func() []int {
		pids, err := proc.PIDsWithEnv(logger.TraceIDEnv + "=" + trace)
		if err != nil {
			t.Fatal(err)
		}
		return pids
	}
	if got := liveness(); got != shuttleengine.LivenessDead {
		t.Errorf("the liveness of a session whose tent has ended = %v; want dead", got)
	}

	agent := exec.CommandContext(t.Context(), lym, words(agentconfig.RoleBurler, `touch "$1"; sleep 300 & wait`, "_lym/reviews/code/round-1/reviewer/ready")...)
	agent.Dir, agent.Env = own, append(agent.Environ(), env...)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	pollkit.WaitFor(t, time.Minute, 20*time.Millisecond, "the agent runs in its tent", func() bool {
		ready, err := filepath.Glob(filepath.Join(review, "ready"))
		return err == nil && len(ready) == 1
	})
	pid, held, err := engine.(shuttleengine.SessionHolderFinder).SessionHolder(session)
	if err != nil || !held || pid != agent.Process.Pid || liveness() != shuttleengine.LivenessAlive {
		t.Errorf("SessionHolder() = %d, %v, %v and the session is %v; want %d, the started process, and alive", pid, held, err, liveness(), agent.Process.Pid)
	}
	if err := agent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = agent.Wait()
	if got := liveness(); got != shuttleengine.LivenessDead {
		t.Errorf("the liveness after the process around the tent was killed = %v; want dead", got)
	}
	pollkit.WaitFor(t, time.Minute, 20*time.Millisecond, "nothing of the agent outlives the process around its tent", func() bool { return len(inside()) == 0 })
}

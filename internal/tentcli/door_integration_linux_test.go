// door_integration_linux_test.go calls the built lym from a script in a tent of the installed tenter.

package tentcli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	callTimeout = 3 * time.Minute
	calcTests   = `package calc

import "testing"

func TestPasses(t *testing.T) {}

func TestFails(t *testing.T) { t.Fatal("fails") }
`
)

// changing finds what differs between two runs of one command: times, durations and generated ids.
var changing = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ][\d:.]+Z?|\d{8}T?\d{6}\S*|\d+(\.\d+)?m?s\b|"(id|handle|wall_s|elapsed_s)":[^,}]+|[0-9a-f]{12,}`)

func TestAScriptInATentGetsFromLymWhatItGetsOutside(t *testing.T) {
	tiergate.Require(t, 6)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hub, err := filepath.EvalSymlinks(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	testmain.KillPushersOnCleanup(t, hub)
	hubforge.AddPair(t, h, "mine")
	hubforge.AddPair(t, h, "theirs")
	own, records, theirs := h.PairCodeWorktree("mine"), h.PairRecordsSibling("mine"), h.PairCodeWorktree("theirs")
	label := hubforge.TestShortname + ":mine:darn"

	filekit.WriteTree(t, own, map[string]string{
		"go.mod": "module calc\n\ngo 1.21\n", "calc_test.go": calcTests, ".gitignore": "runs.txt\nbody.md\n",
	})
	gitkit.Git(t, own, "add", ".")
	gitkit.Git(t, own, "commit", "-q", "-m", "add the module")
	filekit.Write(t, filepath.Join(own, "body.md"), "The body.\n")
	const goTest = "go test -json -count=1 {targets} {args}', all_targets: ./..., timeout_min: 3, counter: go-json}\n"
	filekit.Write(t, configengine.ConfigFile(h.BoardDir(), "gate"), "slots: 2\nlanguages: {go: {}}\ntiers:\n"+
		"  tier0: {command: '"+goTest+"  tier1: {command: '"+goTest+"  tier2: {command: 'echo run >> runs.txt; sleep 8; "+goTest)
	filekit.Write(t, configengine.ConfigFile(h.BoardDir(), "tent"), "gates: true\noutside_tiers: [tier1]\n")

	runner := shuttleengine.NewRunner(&shuttlefake.Reed{}, shuttlefake.EngineSet(&shuttlefake.Engine{}), own, own,
		shuttleengine.Config{RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	runner.SetStepTie(shuttleengine.StepTie{StepsDir: filepath.Join(own, "steps"), TraceID: "trace-1"})
	if _, err := runner.Start(shuttleengine.Spec{Prompt: "write", Role: label, OutputFiles: []string{filepath.Join(own, "_lym", "landing", "summary.md")}}); err != nil {
		t.Fatal(err)
	}

	// Tenter refuses a doorman that a tent can write, so lym lies outside the hub.
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lym := filepath.Join(bin, "lym")
	lymbin.CopyExecutable(t, lymbin.Build(t), lym)
	filekit.WriteTree(t, filepath.Join(hub, "_tenter"), map[string]string{
		"policy.yaml":         "path: ..\nwrite: [.]\nread: ['" + bin + "']\npacks: [go, lym-door]\n",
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

	type result struct {
		stdout, stderr string
		code           int
	}
	outside := func(args ...string) result {
		t.Helper()
		stdout, stderr, code, err := lymbin.RunWithEnvSplit(lym, own, []string{agentname.StrandNameEnv + "=" + label}, callTimeout, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result{stdout, stderr, code}
	}
	// script runs a shell script in a tent of the agent, with lym as its $LYM and args as its arguments.
	script := func(text string, args ...string) result {
		t.Helper()
		words := append([]string{"run", "--label", label, "--write", own, "--write", records,
			"sh", "-c", agentname.TentEnv + "=1 LYM=" + lym + "; export " + agentname.TentEnv + " LYM; " + text, "sh"}, args...)
		stdout, stderr, code, err := lymbin.RunWithEnvSplit("tenter", own, nil, callTimeout, words...)
		if err != nil {
			t.Fatal(err)
		}
		return result{stdout, stderr, code}
	}
	inside := func(args ...string) result {
		t.Helper()
		return script(`exec "$LYM" "$@"`, args...)
	}

	for _, tt := range []struct {
		name string
		args []string
		code int
	}{
		{"OutputPaths", []string{"loom", "output-paths"}, 0},
		{"ANoteWithItsBodyFromAFile", []string{"board", "upsert", `{"slug":"note-SIDE","kind":"note","title":"A note","labels":["enhancement"]}`, "--body-file", "body.md"}, 0},
		{"APassingGate", []string{"gate", "test", "--tier", "0", "--no-carry", ".", "--", "-run", "TestPasses"}, 0},
		{"AFailingGate", []string{"gate", "test", "--tier", "0", ".", "--", "-run", "TestFails"}, 1},
		{"ARefusedPayload", []string{"board", "upsert", `{"slug":"note-SIDE","nonsense":1}`}, 1},
	} {
		of := func(side string) []string {
			args := make([]string, len(tt.args))
			for i, arg := range tt.args {
				args[i] = strings.ReplaceAll(arg, "SIDE", side)
			}
			return args
		}
		there, here := outside(of("there")...), inside(of("here")...)
		plain := func(text, side string) string {
			return changing.ReplaceAllString(strings.ReplaceAll(text, "note-"+side, "note"), "#")
		}
		if here.code != tt.code || there.code != tt.code || plain(here.stdout, "here") != plain(there.stdout, "there") {
			t.Errorf("%s: in a tent exit %d, %s%s\noutside exit %d, %s%s\nwant exit %d and the same output",
				tt.name, here.code, here.stdout, here.stderr, there.code, there.stdout, there.stderr, tt.code)
		}
	}
	if got := outside("board", "get", "note-here", "--body"); got.stdout != "The body.\n" {
		t.Errorf("the note written from the tent = %s%s; want its body from the file", got.stdout, got.stderr)
	}

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"AnotherTasksWorktree", []string{"gate", "test", "-C", theirs, "--tier", "0"}, "outside your own worktree"},
		{"ATierOutsideTents", []string{"gate", "test", "--tier", "1", "."}, "tier1 runs outside a tent"},
		{"ANotListedCommandAskedForByHand", nil, "not one of the commands"},
	} {
		got := inside(tt.args...)
		if tt.args == nil {
			got = script("tenter outside " + tentengine.DoorCommand + " fabric push < /dev/null")
		}
		if got.code != 1 || !strings.Contains(got.stdout, tt.want) || !strings.Contains(got.stdout, "way forward: ") {
			t.Errorf("%s = exit %d, %s%s; want exit 1 and a refusal that holds %q", tt.name, got.code, got.stdout, got.stderr, tt.want)
		}
	}

	stdout, stderr, code, err := lymbin.RunWithEnvSplit("tenter", h.PrimeWorktree(), nil, callTimeout, "run", "--label", hubforge.TestShortname+":orch",
		"env", agentname.TentEnv+"=1", lym, "gate", "test", "-C", own, "--tier", "1", ".", "--", "-run", "TestPasses")
	if err != nil || code != 0 {
		t.Errorf("an orch's gate in a task's worktree, of a tier outside tents = exit %d, %v, %s%s; want 0", code, err, stdout, stderr)
	}

	// The gate goes on when its call is cut, and the next call joins it.
	slow := []string{"gate", "test", "--tier", "2", ".", "--", "-run", "TestPasses"}
	cut := make(chan result, 1)
	go func() {
		stdout, stderr, code, _ := lymbin.RunWithEnvSplit("tenter", own, nil, callTimeout, append([]string{"run", "--label", label, "--write", own,
			"env", agentname.TentEnv + "=1", "timeout", "5", lym}, slow...)...)
		cut <- result{stdout, stderr, code}
	}()
	pollkit.WaitFor(t, time.Minute, 20*time.Millisecond, "a process outside is known by the tent's label", func() bool {
		processes, err := filepath.Glob("/proc/[0-9]*")
		if err != nil {
			t.Fatal(err)
		}
		for _, process := range processes {
			pid, err := strconv.Atoi(filepath.Base(process))
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := tentengine.DoorLabel(pid); ok && got == label {
				return true
			}
		}
		return false
	})
	if got := <-cut; got.code != 124 {
		t.Fatalf("the gate cut after 5 s = exit %d, %s%s; want 124", got.code, got.stdout, got.stderr)
	}
	joined := inside(slow...)
	runs, err := os.ReadFile(filepath.Join(own, "runs.txt"))
	if joined.code != 0 || err != nil || string(runs) != "run\n" {
		t.Errorf("the second call = exit %d, %s%s, after the runs %q, %v; want 0 and one run", joined.code, joined.stdout, joined.stderr, runs, err)
	}

	if err := tentengine.EnsureCamp(t.Context(), hubgeom.TentGeometry(h.Path)); err != nil {
		t.Errorf("EnsureCamp() with the door open = %v; want nil", err)
	}

	const calls = 10
	count := strconv.Itoa(calls)
	timed := script(`from=$(date +%s%N); for i in $(seq ` + count + `); do "$LYM" loom output-paths > /dev/null || exit; done; echo $((($(date +%s%N) - from) / 1000000))`)
	var tentMillis int64
	if err := json.Unmarshal([]byte(timed.stdout), &tentMillis); err != nil {
		t.Fatalf("the timed calls = exit %d, %s%s: %v", timed.code, timed.stdout, timed.stderr, err)
	}
	from := time.Now()
	for range calls {
		outside("loom", "output-paths")
	}
	t.Logf("%d calls took %d ms from a tent and %d ms outside", calls, tentMillis, time.Since(from).Milliseconds())
}

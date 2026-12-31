// gatetent_integration_linux_test.go runs a gate over a real Go module in and out of a tent of the installed tenter.

package gatecli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// tentedTests is the test file of the fixture module.
// Its TestTentOnly holds only in a tent, and every other test ends the same way in a tent and outside.
const tentedTests = `package calc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestOne(t *testing.T) {
	if One() != 1 {
		t.Fatal("One() is not 1")
	}
}

func TestFails(t *testing.T) { t.Fatal("fails wherever it runs") }

func TestSkips(t *testing.T) {
	if os.Getenv("FROM_THE_TIER") == "set" {
		t.Skip("the tier's variable is set")
	}
}

func TestTmux(t *testing.T) {
	dir := t.TempDir()
	socket, said := filepath.Join(dir, "s"), filepath.Join(dir, "said")
	tmux := func(args ...string) ([]byte, error) {
		return exec.Command("tmux", append([]string{"-S", socket, "-f", "/dev/null"}, args...)...).CombinedOutput()
	}
	if out, err := tmux("new-session", "-d", "echo up > '"+said+"'; exec sleep 60"); err != nil {
		t.Fatalf("tmux new-session: %v: %s", err, out)
	}
	defer tmux("kill-server")
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if data, _ := os.ReadFile(said); len(data) > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the pane wrote nothing")
		}
	}
}

func TestTentOnly(t *testing.T) {
	home := os.Getenv("STAND_IN_HOME")
	if _, err := os.ReadFile(filepath.Join(home, "open")); err != nil {
		t.Errorf("the file the policy opens: %v", err)
	}
	if _, err := os.ReadFile(filepath.Join(home, "login", "token")); err == nil {
		t.Error("the login can be read")
	}
	if err := os.Remove(filepath.Join(home, "open")); err == nil {
		t.Error("a file outside the worktree can be deleted")
	}
	if err := os.WriteFile("written", nil, 0o644); err != nil {
		t.Errorf("a write in the worktree: %v", err)
	}
	if err := os.Remove("written"); err != nil {
		t.Errorf("a removal in the worktree: %v", err)
	}
}
`

// testVerdict finds the verdict line of a test in the log of a verbose run.
var testVerdict = regexp.MustCompile(`--- (?:PASS|FAIL|SKIP): \w+`)

func TestAGateRunsTheSameTestsWithTheSameVerdictInATentAsOutside(t *testing.T) {
	tiergate.Require(t, 6)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	filekit.Write(t, filepath.Join(home, "open"), "open")
	filekit.Write(t, filepath.Join(home, "login", "token"), "secret")

	const command = "command: 'go test -json -count=1 {targets} {args}', all_targets: ./..., timeout_min: 3, counter: go-json"
	env := ", env: {FROM_THE_TIER: set, STAND_IN_HOME: '" + home + "'}}\n"
	prime := seedRedFirstModule(t, h, "slots: 2\nlanguages: {go: {}}\ntiers:\n  tier0: {"+command+env+"  tier1: {"+command+env)
	filekit.Write(t, filepath.Join(prime, "calc", "calc_test.go"), tentedTests)
	gitkit.Git(t, prime, "add", "calc")
	gitkit.Git(t, prime, "commit", "-q", "-m", "add the tests")
	filekit.Write(t, configengine.ConfigFile(h.BoardDir(), "tent"), "gates: true\noutside_tiers: [tier1]\n")

	policy := filepath.Join(h.Path, "_tenter", "policy.yaml")
	openHome := "path: ..\nwrite: [.]\nread: ['" + home + "']\nexclude: ['" + filepath.Join(home, "login") + "']\npacks: [go, tmux]\n"
	filekit.Write(t, policy, openHome)
	filekit.Write(t, filepath.Join(h.Path, "_tenter", "packs", "tmux.yaml"), "commands: [tmux]\n")
	t.Cleanup(func() {
		down := exec.CommandContext(context.WithoutCancel(t.Context()), "tenter", "down", "--yes")
		down.Dir = h.Path
		if out, err := down.CombinedOutput(); err != nil {
			t.Errorf("tenter down = %v: %s", err, out)
		}
	})

	logs := runLogDirOf(h.Location, true)
	// gate runs a gate call and returns its exit code, its output and the records it wrote.
	gate := func(args ...string) (int, string, []gateslot.RunRecord) {
		t.Helper()
		before, err := gateslot.ReadRunRecords(logs)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), prime, &out, append([]string{"test", "--wait"}, args...))
		after, err := gateslot.ReadRunRecords(logs)
		if err != nil {
			t.Fatal(err)
		}
		return code, out.String(), after[len(before):]
	}

	code, out, records := gate("--tier", "0", "--tier", "1", "./calc", "--", "-v", "-skip", "TestTentOnly")
	if len(records) != 2 || !records[0].Tent || records[1].Tent {
		t.Fatalf("the gate = exit %d with records %+v; want tier0 in a tent and tier1 outside: %s", code, records, out)
	}
	written, err := filepath.Glob(filepath.Join(logs, "*.log"))
	if err != nil || len(written) != 2 {
		t.Fatalf("logs = %q, %v; want one per tier", written, err)
	}
	want := []string{"--- FAIL: TestFails", "--- PASS: TestOne", "--- PASS: TestTmux", "--- SKIP: TestSkips"}
	for i, record := range records {
		log, err := os.ReadFile(written[i])
		if err != nil {
			t.Fatal(err)
		}
		got := testVerdict.FindAllString(string(log), -1)
		slices.Sort(got)
		if got = slices.Compact(got); !slices.Equal(got, want) || record.Outcome != "failed" || record.ExitCode != 1 {
			t.Errorf("tier%d (tent %v) = %s, exit %d, with the tests %q; want failed, exit 1, with %q: %s",
				record.Tier, record.Tent, record.Outcome, record.ExitCode, got, want, log)
		}
		t.Logf("tier%d (tent %v) took %.2f s", record.Tier, record.Tent, record.WallSec)
	}

	if code, out, _ := gate("--tier", "0", "./calc", "--", "-run", "TestTentOnly"); code != 0 {
		t.Errorf("the test of what a tent keeps shut = exit %d; want 0: %s", code, out)
	}

	tent, err := hubgeom.GateTent(h.Location)
	if err != nil || tent == nil {
		t.Fatalf("GateTent() = %v, %v; want a tent", tent, err)
	}
	for range 3 {
		cat := exec.CommandContext(t.Context(), "sh", "-c", "pwd; cat")
		cat.Dir, cat.Stdin = filepath.Join(prime, "calc"), strings.NewReader("from stdin")
		var said bytes.Buffer
		cat.Stdout = &said
		start := time.Now()
		stay, err := tent.Enter(t.Context(), cat)
		if err != nil {
			t.Fatal(err)
		}
		if err := stay.End(cat.Run()); err != nil || said.String() != cat.Dir+"\nfrom stdin" {
			t.Errorf("a program in the tent = %q, %v; want its directory and its input", said.String(), err)
		}
		t.Logf("a start in a tent took %.2f s", time.Since(start).Seconds())
	}

	// The plan check reads here the export data a go list in the tent names.
	var named bytes.Buffer
	list := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-f", "{{.Export}}", "./calc")
	list.Dir, list.Stdout = prime, &named
	stay, err := tent.Enter(t.Context(), list)
	if err != nil {
		t.Fatal(err)
	}
	if err := stay.End(list.Run()); err != nil {
		t.Fatalf("go list in the tent: %v", err)
	}
	exports := strings.Fields(named.String())
	if len(exports) == 0 {
		t.Fatal("go list in the tent named no export data")
	}
	for _, export := range exports {
		if _, err := os.ReadFile(export); err != nil {
			t.Errorf("export data named in the tent, read outside it: %v", err)
		}
	}

	// A link in place of the tent's directory would have the next start remove old files at its target.
	target := t.TempDir()
	old := filepath.Join(target, "old")
	filekit.Write(t, old, "kept")
	past := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{`rm -rf "$1"; ln -sfn "$2" "$1"; true`, "true"} {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script, "sh", tent.Dir, target)
		cmd.Dir = prime
		stay, err := tent.Enter(t.Context(), cmd)
		if err != nil {
			t.Fatal(err)
		}
		if err := stay.End(cmd.Run()); err != nil {
			t.Errorf("%q in the tent = %v; want nil", script, err)
		}
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the old file at the target of the link = %v; want it left alone", err)
	}

	// A login in the policy of a running camp makes tenter itself refuse the next start.
	filekit.Write(t, policy, openHome+"network:\n  - address: api.example.com\n    via: EXAMPLE_URL\n    allow: [GET /first]\n    login: {file: ~/login.json, key: token}\n")
	code, out, records = gate("--tier", "0", "./calc", "--", "-run", "TestOne")
	if code != 1 || !strings.Contains(out, "no tent started, so nothing ran") {
		t.Errorf("the gate tenter refuses = exit %d; want 1 and the refusal: %s", code, out)
	}
	for _, record := range records {
		if record.Outcome != gateslot.OutcomeNoVerdict {
			t.Errorf("the refused run's outcome = %q; want no verdict", record.Outcome)
		}
	}

	// While the switch names a kind of agent, a replaced link of the pair is refused before any record behind it is read.
	pairs := []yamlengine.KV{{Key: tentconfig.AgentsKey, Value: "[burler]"}}
	if err := configengine.Set(fabricengine.ConfigDirs(h.Location), tentconfig.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(prime, ".lym")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if code, out, records := gate("--tier", "0", "./calc"); code == 0 || len(records) != 0 || !strings.Contains(out, "the folder of its own pair") {
		t.Errorf("the gate over a replaced link = exit %d with records %+v; want a refusal and no run: %s", code, records, out)
	}
}

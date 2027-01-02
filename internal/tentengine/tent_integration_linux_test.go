// tent_integration_linux_test.go drives the installed tenter over the camp of a hub the test builds.

package tentengine_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentcli"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	plainPolicy = "path: ..\nwrite: [.]\n"
	// loginPolicy uses a login, so tenter asks for a yes before it starts a camp.
	loginPolicy = plainPolicy + `network:
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [GET /first]
    login: {file: ~/login.json, key: token}
`
)

func TestAHubsProgramsStartInItsCampWhichComesBackWhenItDies(t *testing.T) {
	tiergate.Require(t, 6)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hub, err := filepath.EvalSymlinks(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	geometry, prime := hubgeom.TentGeometry(h.Path), h.PrimeWorktree()
	policy := filepath.Join(hub, "_tenter", "policy.yaml")
	writable := filepath.Join(prime, "writable")
	filekit.Write(t, filepath.Join(writable, "kept"), "")
	start := tentengine.Start{Program: []string{"/bin/sh", "-c", "echo in > writable/new; echo out > outside; true"}, Writable: []string{writable}}

	if _, err := tentengine.Command(t.Context(), geometry, start); err == nil || !strings.Contains(err.Error(), "`tenter init ") {
		t.Fatalf("Command() with no policy = %v; want a refusal naming tenter init", err)
	}

	filekit.Write(t, policy, plainPolicy)
	t.Cleanup(func() { stopCamp(t, hub) })
	command, err := tentengine.Command(t.Context(), geometry, start)
	if err != nil {
		t.Fatalf("Command() = %v; want the start of a tent", err)
	}
	run := exec.CommandContext(t.Context(), command[0], command[1:]...)
	run.Dir = prime
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%q = %v; want it to run: %s", command, err, out)
	}
	if _, err := os.Stat(filepath.Join(writable, "new")); err != nil {
		t.Errorf("the file in the writable folder: %v; want it written", err)
	}
	if _, err := os.Stat(filepath.Join(prime, "outside")); !os.IsNotExist(err) {
		t.Errorf("Stat of the file outside the writable folder = %v; want the tent to stop the write", err)
	}

	first := daemonOf(t, hub)
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", first))
	if err != nil {
		t.Fatal(err)
	}
	if proc.MemoryCapCoversTree() && !strings.Contains(string(cgroup), "/lym-tent-camp-") {
		t.Errorf("the camp's cgroup = %s; want a scope of its own", cgroup)
	}
	if err := tentengine.EnsureCamp(t.Context(), geometry); err != nil || daemonOf(t, hub) != first {
		t.Errorf("EnsureCamp() with the camp up = %v; want nil and the same camp", err)
	}
	if out := status(t, prime); !strings.Contains(out, `"state":"running"`) || !strings.Contains(out, `"problems":[]`) || !strings.Contains(out, `"waiting":[]`) || !strings.Contains(out, `"outside":[]`) {
		t.Errorf("lym tent status = %s; want a running camp, nothing that waits and no agent outside", out)
	}

	filekit.Write(t, filepath.Join(hub, "_tenter", "packs", "broken.yaml"), "no-such-key: 1\n")
	for _, broken := range []struct{ packs, want string }{
		{packs: "packs: [no-such-pack]\n", want: "no-such-pack"},
		{packs: "packs: [\n", want: "policy.yaml"},
		{packs: "packs: [broken]\n", want: "no-such-key"},
	} {
		filekit.Write(t, policy, plainPolicy+broken.packs)
		if out := status(t, prime); !strings.Contains(out, `"state":"running"`) || strings.Contains(out, `"problems":[]`) || !strings.Contains(out, broken.want) {
			t.Errorf("lym tent status with %q in the policy = %s; want a running camp and a problem that holds %q", broken.packs, out, broken.want)
		}
		if err := tentengine.EnsureCamp(t.Context(), geometry); err == nil || !strings.Contains(err.Error(), broken.want) {
			t.Errorf("EnsureCamp() with %q in the policy = %v; want a refusal that holds %q", broken.packs, err, broken.want)
		}
	}
	withoutBroken := start
	withoutBroken.WithoutPacks = []string{"broken"}
	if command, err := tentengine.Command(t.Context(), geometry, withoutBroken); err != nil {
		t.Errorf("Command() without the broken pack = %v; want the start of a tent", err)
	} else {
		run := exec.CommandContext(t.Context(), command[0], command[1:]...)
		run.Dir = prime
		if out, err := run.CombinedOutput(); err != nil {
			t.Errorf("%q = %v; want it to run: %s", command, err, out)
		}
	}

	if err := proc.KillPID(first); err != nil {
		t.Fatal(err)
	}
	pollkit.WaitFor(t, 20*time.Second, 50*time.Millisecond, "the camp has died", func() bool { return daemonOf(t, hub) == 0 })
	if out := status(t, prime); !strings.Contains(out, `"state":"crashed"`) || !strings.Contains(out, "no-such-key") {
		t.Errorf("lym tent status = %s; want a crashed camp and the fault in its policy", out)
	}
	filekit.Write(t, policy, plainPolicy)
	if err := tentengine.EnsureCamp(t.Context(), geometry); err != nil || daemonOf(t, hub) == 0 {
		t.Errorf("EnsureCamp() after the camp died = %v; want it started again", err)
	}

	stopCamp(t, hub)
	filekit.Write(t, policy, loginPolicy)
	for range 2 {
		if _, err := tentengine.Command(t.Context(), geometry, start); err == nil || !strings.Contains(err.Error(), "`tenter up "+geometry.HubPath+"`") || strings.Contains(err.Error(), "--yes") {
			t.Fatalf("Command() before the operator's yes = %v; want a refusal naming the operator's command", err)
		}
		if note := yesNote(t, h.Path); boardengine.IsDoneStatus(note.Status) || !slices.Contains(note.Labels, boardengine.UserType) {
			t.Errorf("the operator's step = %+v; want an open user note", note)
		}
	}
	if out := status(t, prime); !strings.Contains(out, `"run":"tenter up `) {
		t.Errorf("lym tent status = %s; want the login that waits for a yes", out)
	}
	filekit.Write(t, policy, plainPolicy)
	if err := tentengine.EnsureCamp(t.Context(), geometry); err != nil {
		t.Fatalf("EnsureCamp() with no login left = %v; want nil", err)
	}
	if note := yesNote(t, h.Path); !boardengine.IsDoneStatus(note.Status) {
		t.Errorf("the operator's step = %+v; want it done once the camp runs", note)
	}
}

// status returns what `lym tent status` prints in the worktree at cwd.
func status(t *testing.T, cwd string) string {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(tentcli.Command(), cwd, &out, []string{"status"}); code != 0 {
		t.Fatalf("lym tent status = exit %d: %s", code, out.String())
	}
	return out.String()
}

// yesNote returns the one note on the board of the hub at hubPath that asks for a yes to a login.
func yesNote(t *testing.T, hubPath string) boardengine.Task {
	t.Helper()
	board, err := boardengine.OpenHub(hubPath)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := board.ListTasksFull()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return strings.HasPrefix(task.Slug, "tent-login-") })
	if index < 0 {
		t.Fatalf("the board holds no step for the operator: %+v", tasks)
	}
	return tasks[index]
}

// daemonOf returns the pid of the daemon of the camp of the hub at hub, 0 for none.
func daemonOf(t *testing.T, hub string) int {
	t.Helper()
	// The daemon hides its links from other processes, but not its command line.
	paths, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		// A process that has ended since the listing does not read.
		line, _ := os.ReadFile(path)
		argv := strings.Split(string(line), "\x00")
		if slices.Contains(argv, "camp-daemon") && slices.Contains(argv, filepath.Join(hub, ".tenter")) {
			pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	return 0
}

// stopCamp stops the camp of the hub at hub, and its tents.
func stopCamp(t *testing.T, hub string) {
	t.Helper()
	down := exec.CommandContext(context.WithoutCancel(t.Context()), "tenter", "down", "--yes")
	down.Dir = hub
	if out, err := down.CombinedOutput(); err != nil {
		t.Errorf("tenter down = %v: %s", err, out)
	}
}

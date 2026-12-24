//go:build linux

// farm_linux_integration_test.go drives the farm panel and its switches of the built `lym view serve`.

package viewcli

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/sshkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// pairFarmMachine turns the hub's farm on and pairs a farm machine with it over SSH, through the real verbs.
// The machine is joined first, and its record links the farm machine as its peer.
// Nothing listens on the machine's port, so the pairing leaves the record of an unreachable machine.
// It returns the machine's name.
func pairFarmMachine(t *testing.T, bin, prime, stateHome string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	installed, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	_, pathEntry := sshkit.Isolated(t, installed)
	home := t.TempDir()

	env := []string{
		standalonestate.StateHomeEnv + "=" + stateHome, agentname.StrandNameEnv + "=",
		"FABRIC_SKIP_PUSH=1", "BOARD_SKIP_GIT=1",
	}
	run := func(env []string, args ...string) {
		t.Helper()
		out, code, err := lymbin.RunWithEnv(bin, prime, env, time.Minute, args...)
		if err != nil || code != 0 {
			t.Fatalf("lym %s = exit %d, %v, %s", strings.Join(args, " "), code, err, out)
		}
	}
	run(env, "config", "gate", "--set", "farm.enabled=true")
	destination := "ssh://lymfarm@127.0.0.1:" + port
	farmkit.WriteSenderRecord(t, filepath.Join(stateHome, "lym"),
		peerengine.Peer{Name: "farm-peer", SSH: destination, Mode: peerengine.ModeFarmUser})
	run(append(env, "HOME="+home, pathEntry), "gate", "farm", "pair", "--ssh", destination)
	return "127.0.0.1-" + port
}

// TestViewFarm_SwitchesRunTheirVerbsAndAHungChildEnds flips each switch of the farm panel of a paired hub.
// It then holds a switch's child on the hub's board lock, to see it refuse and to end it.
func TestViewFarm_SwitchesRunTheirVerbsAndAHungChildEnds(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	// The farm listener binds unix sockets below the hub, so the hub's path stays short.
	hub := hubforge.CopyHub(hubforge.WithShortTempDir(t), hubforge.Shape{Anchor: "."})
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub.Path), "farmed"); err != nil {
		t.Fatal(err)
	}
	runDir := fabriclayout.RunProcDir(hub.Path)
	t.Cleanup(func() {
		if _, err := runproc.EndRole(runDir, runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			t.Errorf("EndRole() error = %v", err)
		}
	})
	stateHome := t.TempDir()
	machine := pairFarmMachine(t, bin, hub.PrimeWorktree(), stateHome)
	stateDir := filepath.Join(stateHome, "lym")
	machines, err := gatecli.FarmMachines(stateDir, hub.Location.HubPath)
	listedAt := slices.IndexFunc(machines, func(listed gatecli.FarmMachine) bool { return listed.Name == machine })
	if err != nil || listedAt < 0 || !machines[listedAt].PairedWithHub {
		t.Fatalf("FarmMachines() = %+v, %v; want the machine %s paired with the hub", machines, err, machine)
	}
	machineDir := machines[listedAt].Dir

	st, _ := startBuiltServer(t, bin, stateHome, []string{agentname.StrandNameEnv + "=ly:orch"}, "--action-wait", "1s")
	if status, body := postAction(t, st, hubview.HubsRoute, url.Values{hubview.HubsPathField: {hub.Path}}); status != http.StatusNoContent {
		t.Fatalf("hand the hub = %d, %s", status, body)
	}
	panel := func() string {
		t.Helper()
		status, body := postAction(t, st, "/h/farmed/p/farm?l=now&w=4&h=3", nil)
		if status != http.StatusOK {
			t.Fatalf("farm panel = %d, %s", status, body)
		}
		return body
	}
	post := func(action string, form url.Values) (int, string) {
		t.Helper()
		return postAction(t, st, "/h/farmed/a/"+action, form)
	}
	// run posts a switch and waits for its child to end, which may outlast the request's own wait.
	run := func(action string, form url.Values) {
		t.Helper()
		if status, body := post(action, form); status != http.StatusOK {
			t.Fatalf("%s %v = %d, %s", action, form, status, body)
		}
		pollUntil(t, "end of "+action, func() bool { return !strings.Contains(panel(), "running "+action) })
		if body := panel(); strings.Contains(body, `class="status"><span class="cause">`) {
			t.Fatalf("panel after %s %v = %s; want no refusal", action, form, body)
		}
	}
	farmEnabled := func() bool {
		t.Helper()
		config, err := gateslot.LoadConfig(fabricengine.ConfigDirs(hub.Location))
		if err != nil {
			t.Fatal(err)
		}
		return config.Farm.Enabled
	}
	gateHost := func() string {
		t.Helper()
		chain, err := hubgeom.TaskSettingChain(hub.Location, hub.Location.WorktreeName)
		if err != nil {
			t.Fatal(err)
		}
		value, err := dobbyengine.LookupGateHost(chain)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}

	before := time.Now()
	run("throttle-on", url.Values{"machine": {machine}, "for": {"2h"}})
	throttle, err := gateslot.ReadFarmThrottle(machineDir)
	if err != nil {
		t.Fatal(err)
	}
	if held := throttle.Until.Sub(before); held < 2*time.Hour || held > 2*time.Hour+2*time.Minute {
		t.Errorf("throttle holds %s past the post; want about 2h", held)
	}
	if body, want := panel(), "throttled until "+throttle.Until.Local().Format("Mon 15:04"); !strings.Contains(body, want) {
		t.Errorf("panel = %s; want it to hold %q", body, want)
	}
	run("farm", url.Values{"farm": {"false"}})
	if farmEnabled() {
		t.Error("farm.enabled after off = true; want false")
	}
	run("farm", url.Values{"farm": {"true"}})
	if !farmEnabled() {
		t.Error("farm.enabled after on = false; want true")
	}
	run("placement", url.Values{"gate_host": {"farm-first"}})
	if got := gateHost(); got != "farm-first" {
		t.Errorf("beam.gate_host = %s; want farm-first", got)
	}

	lockPath, err := fabricengine.BoltLockPath(fabriclayout.BoardDir(hub.Path), fabriclayout.BoardWriteLockFile)
	if err != nil {
		t.Fatal(err)
	}
	holdBoardLock := func() func() {
		t.Helper()
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		released := false
		release := func() {
			if released {
				return
			}
			released = true
			if err := held.Release(); err != nil {
				t.Error(err)
			}
		}
		// Registered after the server's stop, so it runs before it, which waits on the write the lock holds.
		t.Cleanup(release)
		return release
	}
	children := func() []runproc.Record {
		t.Helper()
		records, err := runproc.List(runDir, runproc.HubOwner)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(records, func(record runproc.Record) bool { return record.Role != runproc.RoleViewAction })
	}
	environ := func(pid int) string {
		t.Helper()
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
		if err != nil {
			t.Fatal(err)
		}
		return "\x00" + string(data)
	}
	gateFile, found := configengine.LayerFile(
		fabricengine.ConfigDirs(hub.Location), gateslot.ConfigSpec(), configengine.LayerDefault)
	if !found {
		t.Fatal("LayerFile() found no default-layer gate file")
	}

	release := holdBoardLock()
	heldPost := time.Now()
	status, body := post("farm", url.Values{"farm": {"false"}})
	if status != http.StatusOK || !strings.Contains(body, "running farm since") || !strings.Contains(body, `hx-post="/h/farmed/end"`) {
		t.Fatalf("farm off under the held lock = %d, %s; want 200, still running with its end action", status, body)
	}
	if body := panel(); !strings.Contains(body, `name="farm" value="false" disabled`) ||
		!strings.Contains(body, `name="key" value="farm"`) {
		t.Errorf("panel while the switch runs = %s; want it disabled with its end action", body)
	}
	running := children()
	if len(running) != 1 {
		t.Fatalf("view-action records = %+v; want the switch's child alone", running)
	}
	marker := "\x00" + agentname.StrandNameEnv + "="
	if strings.Contains(environ(running[0].PID), marker) || !strings.Contains(environ(st.PID), marker+"ly:orch\x00") {
		t.Errorf("want %s in the server's environment and not in its child's", agentname.StrandNameEnv)
	}
	if status, body := post("farm", url.Values{"farm": {"false"}}); status != http.StatusUnprocessableEntity {
		t.Errorf("second farm post = %d, %s; want 422", status, body)
	}
	if got := children(); len(got) != 1 {
		t.Errorf("view-action records after the second post = %+v; want one", got)
	}
	permkit.Chmod(t, gateFile, 0)
	release()
	pollUntil(t, "end of the refused child", func() bool { return len(children()) == 0 })
	permkit.Chmod(t, gateFile, 0o644)
	// A process list leaves out an exited child the server has not reaped yet,
	// so the outcome the server writes after reaping it is waited for on its own.
	var outcomes []hubview.ActionOutcome
	var refused hubview.ActionOutcome
	pollUntil(t, "outcome of the refused child", func() bool {
		record, _, err := hubview.ReadState(hubview.Paths(stateDir))
		if err != nil {
			t.Fatal(err)
		}
		outcomes = record.Outcomes
		at := slices.IndexFunc(outcomes, func(outcome hubview.ActionOutcome) bool { return outcome.Key == "farm" })
		if at < 0 || !outcomes[at].Ended.After(heldPost) {
			return false
		}
		refused = outcomes[at]
		return true
	})
	if refused.Refusal == "" {
		t.Fatalf("outcomes = %+v; want the farm child's refusal", outcomes)
	}
	if body := panel(); !strings.Contains(body, refused.Refusal) {
		t.Errorf("panel = %s; want %q on the switch", body, refused.Refusal)
	}

	release = holdBoardLock()
	if status, body := post("placement", url.Values{"gate_host": {"auto"}}); status != http.StatusOK ||
		!strings.Contains(body, "running placement since") {
		t.Fatalf("placement under the held lock = %d, %s; want 200, still running", status, body)
	}
	if status, body := postAction(t, st, "/h/farmed/end", url.Values{"key": {"placement"}}); status != http.StatusOK {
		t.Fatalf("end of the placement switch = %d, %s", status, body)
	}
	pollUntil(t, "end of the ended child", func() bool {
		return len(children()) == 0 && !strings.Contains(panel(), "running placement")
	})
	if body := panel(); !strings.Contains(body, `<select name="gate_host" aria-label="placement">`) {
		t.Errorf("panel after the end = %s; want the placement switch enabled", body)
	}
	release()
}

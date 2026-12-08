// cli_test.go drives the `lym area` verbs of a built lym over a real hub, with no area running.

package areacli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/tenter"
	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// lymTimeout bounds one run of the built lym.
const lymTimeout = 2 * time.Minute

// areaHub is a hub with the built lym and the environment of a user of its own.
type areaHub struct {
	hub  *hubforge.Hub
	lym  string
	home string
	// configDir and stateDir are the user's XDG config and state directories.
	configDir string
	stateDir  string
	// goBuildCache and goModCache are the user's Go caches.
	goBuildCache string
	goModCache   string
	env          []string
}

// newAreaHub builds a hub and the environment of a user.
// The user's home, temp and tmux directories lie under base, which must not hold the hub.
// The config and state directories are the ones under the home directory.
// An area's processes keep HOME alone of the variables that place them.
func newAreaHub(t *testing.T, base string) *areaHub {
	t.Helper()
	home := filepath.Join(base, "h")
	h := &areaHub{
		hub:          hubforge.NewHub(t, "."),
		lym:          lymbin.Build(t),
		home:         home,
		configDir:    filepath.Join(home, ".config"),
		stateDir:     filepath.Join(home, ".local", "state"),
		goBuildCache: filepath.Join(base, "gb"),
		goModCache:   filepath.Join(base, "gm"),
	}
	temp, tmux := filepath.Join(base, "t"), filepath.Join(base, "m")
	for _, dir := range []string{h.home, h.configDir, h.stateDir, h.goBuildCache, h.goModCache, temp, tmux} {
		mkdirAll(t, dir)
	}
	// Go's telemetry would start a process of its own below the fresh config directory.
	writeFile(t, filepath.Join(h.configDir, "go", "telemetry", "mode"), "off")
	// The empty strand name makes each run the operator's, which a hub-wide config write needs.
	h.env = []string{
		"HOME=" + h.home, "XDG_CONFIG_HOME=" + h.configDir, "XDG_STATE_HOME=" + h.stateDir,
		"TMPDIR=" + temp, "TMUX_TMPDIR=" + tmux, "GOCACHE=" + h.goBuildCache, "GOMODCACHE=" + h.goModCache,
		agentname.StrandNameEnv + "=",
	}
	return h
}

// enableArea turns the hub's area.enabled on from the prime.
// It fails the test unless the write says the switch takes effect at the hub's next start.
func (h *areaHub) enableArea(t *testing.T) {
	t.Helper()
	output := h.mustRun(t, h.hub.PrimeWorktree(), "config", areaengine.ConfigModule, "--set", areaengine.EnabledKey+"=true")
	if !strings.Contains(output, "takes effect at the hub's next start") {
		t.Errorf("lym config %s --set %s=true printed %s; want the notice of when it takes effect", areaengine.ConfigModule, areaengine.EnabledKey, output)
	}
}

// addHubGrant adds grant under name to the retired grant list of the hub's own area config, keeping what the file holds.
// No start reads it.
func (h *areaHub) addHubGrant(t *testing.T, name string, grant map[string]any) {
	t.Helper()
	path := configengine.ConfigFile(fabriclayout.BoltDir(h.hub.Path), areaengine.ConfigModule)
	doc := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	grants, _ := doc[areaengine.GrantsKey].(map[string]any)
	if grants == nil {
		grants = map[string]any{}
	}
	grants[name] = grant
	doc[areaengine.GrantsKey] = grants
	data, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data))
}

// run runs the built lym with args in dir under the user's environment.
func (h *areaHub) run(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	output, code, err := lymbin.RunWithEnv(h.lym, dir, h.env, lymTimeout, args...)
	if err != nil {
		t.Fatalf("lym %v: %v", args, err)
	}
	return output, code
}

// mustRun runs the built lym and fails the test unless it succeeds.
func (h *areaHub) mustRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	output, code := h.run(t, dir, args...)
	if code != 0 {
		t.Fatalf("lym %v exited %d: %s", args, code, output)
	}
	return output
}

// refuses fails the test unless lym refuses args in the prime worktree with an output holding every want.
func (h *areaHub) refuses(t *testing.T, args []string, wants ...string) {
	t.Helper()
	output, code := h.run(t, h.hub.PrimeWorktree(), args...)
	if code == 0 {
		t.Fatalf("lym %v succeeded; want a refusal: %s", args, output)
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("lym %v refused with %s; want it to hold %q", args, output, want)
		}
	}
}

// areaFilePath is the path of the hub's area file in the user's config directory.
func (h *areaHub) areaFilePath() string {
	return areaengine.AreaFilePath(filepath.Join(h.configDir, "lym"), areaengine.HubKey(h.hub.Path))
}

// areaFile reads the hub's area file.
func (h *areaHub) areaFile(t *testing.T) areaengine.File {
	t.Helper()
	file, err := areaengine.LoadFile(h.areaFilePath())
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// writeAreaFile writes the hub's area file.
func (h *areaHub) writeAreaFile(t *testing.T, file areaengine.File) {
	t.Helper()
	if err := areaengine.WriteFile(h.areaFilePath(), file); err != nil {
		t.Fatal(err)
	}
}

// nameMarketplaces writes the user's known marketplaces.
// One is a downloaded one in the user's own setup, and one is a local directory one at dir.
func (h *areaHub) nameMarketplaces(t *testing.T, dir string) {
	t.Helper()
	downloaded := filepath.Join(h.home, ".claude", "plugins", "marketplaces", "remote")
	mkdirAll(t, downloaded)
	writeFile(t, filepath.Join(h.home, ".claude", "plugins", "known_marketplaces.json"),
		`{"remote":{"source":{"source":"github"},"installLocation":"`+downloaded+`"},`+
			`"local":{"source":{"source":"directory","path":"`+dir+`"},"installLocation":"`+dir+`"}}`)
}

func mkdirAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	mkdirAll(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The subtests run in sequence, each over the area file the one before it left.
func TestAreaCLI(t *testing.T) {
	tiergate.Require(t, 1)
	if _, err := os.Stat("/proc/self/cgroup"); err != nil {
		t.Skip("an area runs on Linux alone")
	}
	t.Parallel()
	h := newAreaHub(t, t.TempDir())
	prime := h.hub.PrimeWorktree()
	inHub := filepath.Join(h.hub.Path, "marketplace")
	mkdirAll(t, inHub)
	outside := filepath.Join(h.home, "marketplace")
	mkdirAll(t, outside)
	hubOwn := filepath.Join(h.home, "hub-own")
	mkdirAll(t, hubOwn)
	const marketplaceWayForward = "point the marketplace at a clone outside every area hub"

	t.Run("InitRefusesAHubHoldingAMarketplace", func(t *testing.T) {
		h.nameMarketplaces(t, inHub)
		h.refuses(t, []string{"area", "init"}, marketplaceWayForward)
		if _, err := os.Stat(h.areaFilePath()); !os.IsNotExist(err) {
			t.Errorf("the refused init left an area file: %v", err)
		}
	})

	t.Run("InitWritesTheAreaFileOnce", func(t *testing.T) {
		h.nameMarketplaces(t, outside)
		h.mustRun(t, prime, "area", "init")
		file := h.areaFile(t)
		if file.DeployBranch != "main" || file.Shortname != hubforge.TestShortname {
			t.Errorf("init wrote deploy_branch %q and shortname %q; want main and %q", file.DeployBranch, file.Shortname, hubforge.TestShortname)
		}
		if len(file.Write) != 0 || len(file.Connect) != 0 {
			t.Errorf("init wrote write %v and connect %v; want both empty", file.Write, file.Connect)
		}
		for _, row := range slices.Concat(file.Read, file.Exec) {
			setup := filepath.Join(h.home, ".claude")
			if row == "/tmp" || row == h.goBuildCache || row == h.goModCache || row == setup || strings.HasPrefix(row, setup+"/") {
				t.Errorf("init wrote the row %s; want no temp, Go cache or engine setup row", row)
			}
		}
		if !slices.Contains(file.Read, outside) {
			t.Errorf("init wrote read %v; want the local marketplace %s", file.Read, outside)
		}
		h.refuses(t, []string{"area", "init"}, "already has the area file", "lym area stop")
	})

	t.Run("TheAreaIsOnOnceItsSwitchIsOn", func(t *testing.T) {
		h.refuses(t, []string{"area", "start"}, "is an area hub", "--set "+areaengine.EnabledKey+"=true")
		h.enableArea(t)
	})

	t.Run("TheSwitchAloneIsSetFromAHostShellOverAStoppedAreaHub", func(t *testing.T) {
		h.refuses(t, []string{"config", "gate", "--set", "budget=1"}, "is an area hub")
		h.refuses(t, []string{"config", areaengine.ConfigModule, "--layer", "local", "--set", areaengine.EnabledKey + "=false"},
			"is an area hub", "sets "+configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey)+" alone")
		bolt := fabriclayout.BoltDir(h.hub.Path)
		headBefore := gitkit.Git(t, bolt, "rev-parse", "HEAD")
		// The file holds the hub's own settings alone, so what the write adds to it shows.
		writeFile(t, configengine.ConfigFile(bolt, areaengine.ConfigModule), areaengine.EnabledKey+": true\n")
		h.addHubGrant(t, "hub-own", map[string]any{"kind": areaengine.GrantKindPath, "path": hubOwn, "access": []string{"read"}})
		h.mustRun(t, prime, "config", areaengine.ConfigModule, "--set", areaengine.EnabledKey+"=false")
		if headAfter := gitkit.Git(t, bolt, "rev-parse", "HEAD"); headAfter != headBefore {
			t.Errorf("the Bolt checkout's HEAD = %s after the host-shell set; want %s, since the host runs no git", headAfter, headBefore)
		}
		switchFile, err := os.ReadFile(configengine.ConfigFile(bolt, areaengine.ConfigModule))
		if err != nil || !strings.Contains(string(switchFile), areaengine.EnabledKey+": false") {
			t.Errorf("the switch file holds %q, %v; want %s: false", switchFile, err, areaengine.EnabledKey)
		}
		if got := string(switchFile); !strings.Contains(got, "hub-own") || strings.Contains(got, "dev-tty") {
			t.Errorf("the switch file holds %q; want the hub's grant hub-own and no grant of the template", got)
		}
		h.refuses(t, []string{"area", "start"}, "is an area hub", "--set "+areaengine.EnabledKey+"=true")
		h.enableArea(t)
	})

	t.Run("TheGrantListIsSetFromAHostShellOutsideTheHub", func(t *testing.T) {
		extra := filepath.Join(h.home, "extra")
		mkdirAll(t, extra)
		h.mustRun(t, prime, "config", areaengine.ConfigModule,
			"--set", areaengine.GrantsKey+".extra.kind="+areaengine.GrantKindPath,
			"--set", areaengine.GrantsKey+".extra.path="+extra,
			"--set", areaengine.GrantsKey+".extra.access=[read]")
		grants, err := areaengine.LoadGrants(areaengine.GrantsFilePath(filepath.Join(h.configDir, "lym"), areaengine.HubKey(h.hub.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if got := grants["extra"]; got.Kind != areaengine.GrantKindPath || got.Path != extra || !slices.Equal(got.Access, []string{"read"}) {
			t.Errorf("the grant list file holds the grant extra %+v; want a read grant on %s", got, extra)
		}
		shown := h.mustRun(t, prime, "area", "show")
		if !strings.Contains(shown, `"path_grants"`) || !strings.Contains(shown, `"contract"`) {
			t.Errorf("lym area show = %s; want the path grants and the contract of the rules", shown)
		}
		if !strings.Contains(shown, extra) {
			t.Errorf("lym area show = %s; want the grant list file's grant on %s", shown, extra)
		}
		if strings.Contains(shown, hubOwn) {
			t.Errorf("lym area show = %s; want no grant on %s, which the hub's own area config names", shown, hubOwn)
		}
		h.refuses(t, []string{"config", areaengine.ConfigModule, "--set", areaengine.GrantsKey + ".extra.access=[read]", "--set", areaengine.EnabledKey + "=true"},
			"no other key or flag")
		h.refuses(t, []string{"config", areaengine.ConfigModule, "--set", areaengine.GrantsKey + ".extra.access=[own]"}, "grant extra")
		grants, err = areaengine.LoadGrants(areaengine.GrantsFilePath(filepath.Join(h.configDir, "lym"), areaengine.HubKey(h.hub.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if got := grants["extra"].Access; !slices.Equal(got, []string{"read"}) {
			t.Errorf("the grant extra holds the access %v after a refused write; want [read]", got)
		}
	})

	t.Run("StartRefusesAHubHoldingAMarketplace", func(t *testing.T) {
		h.nameMarketplaces(t, inHub)
		h.refuses(t, []string{"area", "start"}, marketplaceWayForward)
		h.nameMarketplaces(t, outside)
	})

	t.Run("StartChecksTheAreaFile", func(t *testing.T) {
		valid := h.areaFile(t)
		t.Cleanup(func() { h.writeAreaFile(t, valid) })

		onHome := valid
		onHome.Write = []string{h.home}
		h.writeAreaFile(t, onHome)
		h.refuses(t, []string{"area", "start"}, "home directory", "way forward")

		missing := valid
		missing.Connect = []string{filepath.Join(h.home, "absent.sock")}
		h.writeAreaFile(t, missing)
		h.refuses(t, []string{"area", "start"}, "absent.sock", "drop the row")
	})

	t.Run("StartRefusesAKernelWithoutTheArea", func(t *testing.T) {
		if tenter.CheckKernel(tenter.LandlockABI()) == nil {
			t.Skip("this kernel runs an area, which TestArea boots")
		}
		h.refuses(t, []string{"area", "start"}, "Linux 7.1")
		stateDir := areaengine.StateDir(filepath.Join(h.stateDir, "lym"), areaengine.HubKey(h.hub.Path))
		if _, found, err := areaengine.ReadRecord(stateDir); found || err != nil {
			t.Errorf("ReadRecord = %v, %v; want no supervisor", found, err)
		}
	})

	t.Run("ASupervisedRelayOfNoSupervisorIsRefused", func(t *testing.T) {
		output, code := h.run(t, h.home, "slack", "relay", "--hub-path", h.hub.Path, "--prime", filepath.Base(prime), "--area-supervised")
		if code == 0 || !strings.Contains(output, "way forward: start the relay through `lym slack start`") {
			t.Errorf("a supervised relay the test started = %d, %s; want a refusal naming the way forward", code, output)
		}
		// The switch write before this step commits through a background push that holds a record of its own while it runs.
		// The owner directory it leaves stays, so only a record of the relay's role counts.
		if records := slackRelayRecordFiles(t, fabriclayout.RunProcDir(h.hub.Path)); len(records) != 0 {
			t.Errorf("the refused relay left the run-process records %v; want none", records)
		}
	})

	t.Run("StopFollowsNoLinkToARecord", func(t *testing.T) {
		outsideRecords := filepath.Join(h.home, "records")
		pid := startSleeper(t, h.home)
		if err := runproc.Register(outsideRecords, "linked", runproc.ChildRecord(pid, runproc.RoleLoop, []string{"sleep"})); err != nil {
			t.Fatal(err)
		}
		recordsDir := fabriclayout.RunProcDir(h.hub.Path)
		mkdirAll(t, recordsDir)
		if err := os.Symlink(filepath.Join(outsideRecords, "linked"), filepath.Join(recordsDir, "linked")); err != nil {
			t.Fatal(err)
		}
		before := fileNames(t, filepath.Join(outsideRecords, "linked"))

		// The exit code is left unread: a machine with no user bus fails the step that stops the scopes.
		output, _ := h.run(t, prime, "area", "stop")

		if !proc.IsRunning(pid) {
			t.Errorf("lym area stop ended the process %d a linked record names: %s", pid, output)
		}
		if after := fileNames(t, filepath.Join(outsideRecords, "linked")); !slices.Equal(before, after) {
			t.Errorf("the directory behind the link holds %v; want %v unchanged", after, before)
		}
	})
}

// slackRelayRecordFiles returns the paths of the Slack relay's record files under dir.
// It looks in every owner directory.
// It reads the files themselves, since a listing drops the record of a process that has ended.
func slackRelayRecordFiles(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var relayRecords []string
	for _, path := range paths {
		// A record of the background push may end, or be caught mid-write, between the glob and the read.
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		record, err := runproc.DecodeRecord(data)
		if err != nil {
			continue
		}
		if record.Role == runproc.RoleSlackRelay {
			relayRecords = append(relayRecords, path)
		}
	}
	return relayRecords
}

// startSleeper starts a process that sleeps in dir, leading its own group, and ends it when the test ends.
func startSleeper(t *testing.T, dir string) int {
	t.Helper()
	cmd := exec.Command("sleep", "600")
	cmd.Dir = dir
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

// fileNames lists the names in dir.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

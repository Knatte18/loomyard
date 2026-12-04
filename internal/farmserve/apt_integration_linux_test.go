// apt_integration_linux_test.go holds the stand-in for apt-get, which answers apt-get's recordings,
// and the tests of the installer and of a farm server's install that run against it.
// It also holds the contract test that runs the real apt-get and compares its answers with their recordings.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// aptRecordingsDir holds apt-get's recorded answers, a directory each.
const aptRecordingsDir = "testdata/apt-get"

// dpkgStatusRecording is Neve's dpkg status, cut so that it lacks jq.
const dpkgStatusRecording = "testdata/dpkg/neve-status"

// standInScript answers each run of apt-get with the next recorded answer of its kind, an update or an install.
// The last answer of a kind answers every later run of it.
// It logs each run's arguments and DEBIAN_FRONTEND, a bar between them.
// @DIR@ is the stand-in's own directory.
const standInScript = `#!/bin/sh
dir='@DIR@'
printf '%s|%s\n' "$*" "$DEBIAN_FRONTEND" >>"$dir/log"
case "$1" in update) kind=update ;; *) kind=install ;; esac
n=$(cat "$dir/$kind.count" 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" >"$dir/$kind.count"
answer=$(sed -n "${n}p" "$dir/$kind.answers")
[ -n "$answer" ] || answer=$(tail -n 1 "$dir/$kind.answers")
cat "$answer/stdout"
cat "$answer/stderr" >&2
exit "$(cat "$answer/exit")"
`

// The log lines of an update and of the install of jq, as the stand-in writes them.
const (
	updateRun     = "update|noninteractive"
	installJqRun  = "-o DPkg::Lock::Timeout=300 install -y --no-install-recommends jq|noninteractive"
	heldLockCause = "E: Could not get lock"
)

// aptStandIn writes a stand-in for apt-get that answers updates with the recordings updates names, in order.
// It answers installs with those installs names.
// It returns the stand-in's program and the log of its runs.
func aptStandIn(t *testing.T, updates, installs []string) (program, log string) {
	t.Helper()
	dir := t.TempDir()
	answers := func(names []string) []byte {
		var lines []string
		for _, name := range names {
			path, err := filepath.Abs(filepath.Join(aptRecordingsDir, name))
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, path+"\n")
		}
		return []byte(strings.Join(lines, ""))
	}
	mustDo(t, os.WriteFile(filepath.Join(dir, "update.answers"), answers(updates), 0o600))
	mustDo(t, os.WriteFile(filepath.Join(dir, "install.answers"), answers(installs), 0o600))
	program = filepath.Join(dir, "apt-get")
	mustDo(t, os.WriteFile(program, []byte(strings.ReplaceAll(standInScript, "@DIR@", dir)), 0o755))
	return program, filepath.Join(dir, "log")
}

// runsOf returns the lines of the stand-in's log, or none when nothing ran.
func runsOf(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// steppedClock is a clock that each wait moves on by the wait's length, at once.
type steppedClock struct {
	mu    sync.Mutex
	at    time.Time
	waits []time.Duration
}

// now tells the clock's time.
func (c *steppedClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

// after records the wait, moves the clock on by it and fires at once.
func (c *steppedClock) after(wait time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits = append(c.waits, wait)
	c.at = c.at.Add(wait)
	fired := make(chan time.Time, 1)
	fired <- c.at
	return fired
}

func TestInstallerWaitsOutAHeldLock(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// Within the bound an update runs at the start and after each retry period; the last retry ends at the bound.
	retries := int(AptLockBound / AptRetryPeriod)
	tests := []struct {
		name              string
		updates, installs []string
		// wantErr is the start of the install's error; empty means none.
		wantErr   string
		wantRuns  []string
		wantWaits int
	}{
		{"AHeldUpdateRunsAgainAfterTheRetryPeriod", []string{"held-update", "update"}, []string{"install"},
			"", []string{updateRun, updateRun, installJqRun}, 1},
		{"ALockHeldPastTheBoundFails", []string{"held-update"}, []string{"install"},
			"apt-get update exited 100: " + heldLockCause, slices.Repeat([]string{updateRun}, retries+1), retries},
		{"AnInstallThatFindsTheLockHeldFails", []string{"update"}, []string{"held-install"},
			"apt-get install exited 100: " + heldLockCause, []string{updateRun, installJqRun}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			program, log := aptStandIn(t, tt.updates, tt.installs)
			clock := &steppedClock{}
			installer := &installer{program: program, after: clock.after, now: clock.now}

			err := installer.install(context.Background(), []string{"jq"})

			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.HasPrefix(err.Error(), tt.wantErr)) {
				t.Errorf("install() error = %v; want one starting %q", err, tt.wantErr)
			}
			if got := runsOf(t, log); !slices.Equal(got, tt.wantRuns) {
				t.Errorf("apt-get runs = %q; want %q", got, tt.wantRuns)
			}
			if want := slices.Repeat([]time.Duration{AptRetryPeriod}, tt.wantWaits); !slices.Equal(clock.waits, want) {
				t.Errorf("waits = %v; want %v", clock.waits, want)
			}
		})
	}
}

func TestInstallerStopsWaitingOutALockWhenItsContextEnds(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	program, log := aptStandIn(t, []string{"held-update"}, []string{"install"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The wait starts once the first update has run; the context ends then, and the wait itself never fires.
	installer := &installer{
		program: program, now: (&steppedClock{}).now,
		after: func(time.Duration) <-chan time.Time {
			cancel()
			return nil
		},
	}

	err := installer.install(ctx, []string{"jq"})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("install() error = %v; want context.Canceled", err)
	}
	if got := runsOf(t, log); !slices.Equal(got, []string{updateRun}) {
		t.Errorf("apt-get runs = %q; want %q", got, []string{updateRun})
	}
}

func TestProvisionInstallsTheLanguagesPackagesAndRefusesAToolStillBelowTheFloor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dpkgStatus, err := filepath.Abs(dpkgStatusRecording)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		git, tmux string
		request   farmwire.Provision
		// noPackageTool gives the machine no package tool.
		noPackageTool bool
		// wantDown is the start of why the farm takes no run; empty means it takes them.
		wantDown string
		// wantInstalled is the packages the install reports.
		wantInstalled []string
	}{
		{"AGitBelowTheFloor", "git version 2.40.1", "tmux 3.6a", farmwire.Provision{Packages: []string{"jq"}},
			false, "the farm's git still fails lym's floor after the install: ", nil},
		{"ATmuxBelowTheFloor", "git version 2.53.0", "tmux 3.3a", farmwire.Provision{Packages: []string{"jq"}},
			false, "the farm's tmux still fails lym's floor after the install: ", nil},
		{"AGitBelowTheFloorWithNoPackageTool", "git version 2.40.1", "tmux 3.6a", farmwire.Provision{Packages: []string{"jq"}},
			true, "the farm's git fails lym's floor, and the farm has no package tool: ", nil},
		{"ADotnetCallerInstallsItsRuntimeLibraries", "git version 2.53.0", "tmux 3.6a",
			farmwire.Provision{Toolchain: farmwire.Toolchain{Language: farmwire.LanguageDotnet}, Packages: []string{"jq"}},
			false, "", []string{"jq", "libunwind8", "libicu-dev"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			program, _ := aptStandIn(t, []string{"update"}, []string{"install"})
			if tt.noPackageTool {
				program = ""
			}
			clock := &steppedClock{}
			m := &machine{
				toolchains: t.TempDir(), dpkgStatus: dpkgStatus,
				readTools: func() (string, string) { return tt.git, tt.tmux },
				installer: &installer{program: program, after: clock.after, now: clock.now},
			}

			installed, down := m.provision(context.Background(), tt.request, nil)

			if !slices.Equal(installed, tt.wantInstalled) {
				t.Errorf("provision() installed = %q; want %q", installed, tt.wantInstalled)
			}
			if tt.wantDown == "" && down != "" {
				t.Errorf("provision() cause = %q; want none", down)
			}
			if tt.wantDown != "" && (!strings.HasPrefix(down, tt.wantDown) || !strings.Contains(down, "way forward")) {
				t.Errorf("provision() cause = %q; want one starting %q with a way forward", down, tt.wantDown)
			}
		})
	}
}

func TestProvisionInstallsAMissingPackageBeforeAnyGrant(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.BuildFarm(t)
	dpkgStatus, err := filepath.Abs(dpkgStatusRecording)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		installs []string
		// wantDown is the start of why the farm takes no run; empty means it takes them.
		wantDown string
	}{
		{"TheInstallSucceeds", []string{"install"}, ""},
		{"AFailedInstallMarksTheFarmDown", []string{"held-install"},
			"the farm could not install jq: apt-get install exited 100: " + heldLockCause},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			program, log := aptStandIn(t, []string{"update"}, tt.installs)
			serve := func(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
				return lymbin.StartFarm(tb, append(argv, "-test-apt-get", program, "-test-dpkg-status", dpkgStatus), stdin, stderr)
			}

			// The recorded dpkg status lacks jq, and this host's git and tmux meet lym's floors.
			farm := farmkit.ConnectFarm(t, lymbin.InstallFarm(t, bin), 1, serve, func(opts *farmlisten.Options) {
				opts.Provision = farmlisten.Provision{Packages: []string{"gcc", "git", "tmux", "jq"}}
			})

			if tt.wantDown == "" {
				leaseOn(t, farm)
				if got, want := runsOf(t, log), []string{updateRun, installJqRun}; !slices.Equal(got, want) {
					t.Errorf("apt-get runs once a lease is granted = %q; want %q", got, want)
				}
				if held := provisioned(t, farm.Paths); !held.Provisioned || held.Down != "" {
					t.Errorf("held farm = %+v; want it provisioned", held)
				}
				return
			}
			if held := provisioned(t, farm.Paths); held.Provisioned || !strings.HasPrefix(held.Down, tt.wantDown) {
				t.Errorf("held farm = %+v; want it down for a cause starting %q", held, tt.wantDown)
			}
			ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
			defer cancel()
			_, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
			var refusal *gateslot.FarmRefusal
			if !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, "takes no run of this hub: "+tt.wantDown) {
				t.Errorf("RequestFarmLease() error = %v; want a refusal naming %q", err, tt.wantDown)
			}
		})
	}
}

// TestAptGetContract runs the real apt-get as root of a user and mount namespace of its own.
// Its state, cache and sources lie in a test directory, with one file source that the test writes.
// It runs an update, and compares the exit code, and whether the output names a held lock, with the recorded answer.
// It then runs a simulated install of a package the sources lack.
// That run's exit code and error lines are compared with its own recorded answer.
func TestAptGetContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	program, err := exec.LookPath(aptGetProgram)
	if err != nil {
		t.Skipf("this host has no %s: %v", aptGetProgram, err)
	}
	dir := t.TempDir()
	for _, sub := range []string{"repo", "parts", "state/lists/partial", "cache/archives/partial"} {
		mustDo(t, os.MkdirAll(filepath.Join(dir, sub), 0o755))
	}
	mustDo(t, os.WriteFile(filepath.Join(dir, "repo", "Packages"), nil, 0o644))
	mustDo(t, os.WriteFile(filepath.Join(dir, "status"), nil, 0o644))
	mustDo(t, os.WriteFile(filepath.Join(dir, "sources.list"),
		[]byte("deb [trusted=yes] file:"+filepath.Join(dir, "repo")+" ./\n"), 0o644))
	// Read before the host's settings, so no hook of the host's apt runs and nothing outside dir is read for sources.
	config := filepath.Join(dir, "apt.conf")
	mustDo(t, os.WriteFile(config, []byte(strings.Join([]string{
		`Dir::State "` + filepath.Join(dir, "state") + `";`,
		`Dir::State::status "` + filepath.Join(dir, "status") + `";`,
		`Dir::Cache "` + filepath.Join(dir, "cache") + `";`,
		`Dir::Etc::sourcelist "` + filepath.Join(dir, "sources.list") + `";`,
		`Dir::Etc::sourceparts "` + filepath.Join(dir, "parts") + `";`,
		`Dir::Etc::parts "` + filepath.Join(dir, "parts") + `";`,
		`APT::Sandbox::User "root";`,
	}, "\n")+"\n"), 0o644))

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runInNamespace := func(args []string) aptAnswer {
		cmd := exec.CommandContext(ctx, program, args...)
		// LC_ALL=C keeps apt-get's messages untranslated, as the recordings hold them, whatever the host's locale.
		cmd.Env = append(aptEnv(os.Environ()), "APT_CONFIG="+config, "LC_ALL=C")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		answer := aptAnswer{}
		var exited *exec.ExitError
		if err := cmd.Run(); errors.As(err, &exited) {
			answer.exit = exited.ExitCode()
		} else if err != nil {
			t.Fatalf("run %s %s in a namespace: %v", program, strings.Join(args, " "), err)
		}
		answer.stdout, answer.stderr = stdout.String(), stderr.String()
		return answer
	}

	got := runInNamespace(aptUpdateArgs())
	recorded := recordedAnswer(t, "update")
	if got.exit != recorded.exit || namesHeldLock(got) != namesHeldLock(recorded) {
		t.Errorf("apt-get update exit %d, held lock %v; want the recording's exit %d, held lock %v\nstdout:\n%s\nstderr:\n%s",
			got.exit, namesHeldLock(got), recorded.exit, namesHeldLock(recorded), got.stdout, got.stderr)
	}

	got = runInNamespace([]string{"-s", "install", "lym-no-such-package"})
	recorded = recordedAnswer(t, "simulate-missing")
	if got.exit != recorded.exit || aptCause(got) != aptCause(recorded) {
		t.Errorf("apt-get -s install exit %d, cause %q; want the recording's exit %d, cause %q\nstdout:\n%s\nstderr:\n%s",
			got.exit, aptCause(got), recorded.exit, aptCause(recorded), got.stdout, got.stderr)
	}
}

// recordedAnswer returns the recorded apt-get answer name.
func recordedAnswer(t *testing.T, name string) aptAnswer {
	t.Helper()
	read := func(file string) string {
		data, err := os.ReadFile(filepath.Join(aptRecordingsDir, name, file))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	exit, err := strconv.Atoi(strings.TrimSpace(read("exit")))
	if err != nil {
		t.Fatal(err)
	}
	return aptAnswer{stdout: read("stdout"), stderr: read("stderr"), exit: exit}
}

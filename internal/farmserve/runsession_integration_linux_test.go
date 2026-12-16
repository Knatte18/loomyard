// runsession_integration_linux_test.go drives run sessions, with the built farm server or a script as their runner,
// and the runs of a built farm server that a listener holds.

package farmserve

import (
	"archive/tar"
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
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sessionDeadline bounds a wait of a test that hangs; no passing wait comes near it.
const sessionDeadline = time.Minute

// plentiful reads a free space no bound is near.
func plentiful() (int64, error) { return 1 << 20, nil }

// atOnce is an After whose waits are over at once.
func atOnce(time.Duration) <-chan time.Time {
	fired := make(chan time.Time, 1)
	fired <- time.Time{}
	return fired
}

// leasedSession is a session whose run holds the one slot of a scheduler.
type leasedSession struct {
	*runSession
	sched *scheduler
}

// newLeasedSession returns a session of runner in a new run directory.
func newLeasedSession(t *testing.T, runner string) leasedSession {
	t.Helper()
	dir, err := (&ramRoot{dir: t.TempDir()}).newRun()
	if err != nil {
		t.Fatal(err)
	}
	sched := newScheduler(1, &fakeRoot{free: 1 << 20}, time.Now)
	sched.request("hub", peerShare{}, farmwire.LeaseRequest{RunID: 1}, func(farmwire.LeaseAnswer) {})
	return leasedSession{
		runSession: &runSession{
			dir: dir, launch: launch{binary: runner, standIns: true}, output: io.Discard, freeMB: plentiful, after: atOnce,
			release: func(bool) { sched.release("hub", 1) },
		},
		sched: sched,
	}
}

// requestOf returns the request of one command with line in the tree of the session.
func (s leasedSession) requestOf(line string) farmwire.RunRequest {
	return commandRequest(filepath.Join(s.dir.path, lymdirs.FarmRunTreeName), line)
}

// commandRequest returns the request of one command with line in tree, with short bounds.
func commandRequest(tree, line string) farmwire.RunRequest {
	return farmwire.RunRequest{
		Tier:           "tier1",
		Toolchain:      farmwire.Toolchain{Language: farmwire.LanguageGo},
		Commands:       []farmwire.TierCommand{{Line: line, Dir: tree}},
		PipeWaitDelay:  100 * time.Millisecond,
		TimeoutSeconds: 1,
		GraceSeconds:   2,
	}
}

// ended is what one call of run returned.
type ended struct {
	result farmwire.RunResult
	ok     bool
}

// runWithin runs request over tree and returns what run returned, failing the test past deadline.
func (s leasedSession) runWithin(t *testing.T, ctx context.Context, deadline time.Duration, request farmwire.RunRequest, tree io.Reader) ended {
	t.Helper()
	returned := make(chan ended, 1)
	go func() {
		result, ok := s.run(ctx, request, tree)
		returned <- ended{result, ok}
	}()
	select {
	case got := <-returned:
		return got
	case <-time.After(deadline):
		t.Fatalf("run did not return within %s", deadline)
	}
	return ended{}
}

// checkCleanedUp checks that the run directory holds only the directories a run works in.
// Each is empty but the home, which holds only the toolchains' home directories.
// It also checks that the run's slot is free.
func (s leasedSession) checkCleanedUp(t *testing.T) {
	t.Helper()
	want := []string{lymdirs.FarmRunHomeName, lymdirs.FarmRunPoolName, lymdirs.FarmRunTmpName, lymdirs.FarmRunTreeName}
	slices.Sort(want)
	entries, err := os.ReadDir(s.dir.path)
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
		if entry.Name() == lymdirs.FarmRunHomeName {
			s.checkHomeHoldsOnlyToolchainDirs(t)
			continue
		}
		if children, err := os.ReadDir(filepath.Join(s.dir.path, entry.Name())); err != nil || len(children) != 0 {
			t.Errorf("the run directory's %s = %v, %v; want it empty", entry.Name(), children, err)
		}
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("run directory entries = %q, %v; want %q", got, err, want)
	}
	if held := s.sched.report("").Holders; len(held) != 0 {
		t.Errorf("holders = %+v; want the slot released", held)
	}
}

// checkHomeHoldsOnlyToolchainDirs fails the test unless the run's home holds exactly the toolchains' home directories.
// Each of them must hold no file.
func (s leasedSession) checkHomeHoldsOnlyToolchainDirs(t *testing.T) {
	t.Helper()
	home := filepath.Join(s.dir.path, lymdirs.FarmRunHomeName)
	want := map[string]bool{}
	for _, dir := range languageHomeDirs() {
		for path := filepath.FromSlash(dir); path != "."; path = filepath.Dir(path) {
			want[path] = true
		}
	}
	got := map[string]bool{}
	err := filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
		if err != nil || path == home {
			return err
		}
		relative, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		got[relative] = entry.IsDir()
		return nil
	})
	if err != nil {
		t.Errorf("walk the run directory's home: %v", err)
	}
	for path, isDir := range got {
		if !want[path] || !isDir {
			t.Errorf("the run directory's home holds %q (directory %v); want only the toolchain directories", path, isDir)
		}
	}
	for path := range want {
		if _, ok := got[path]; !ok {
			t.Errorf("the run directory's home lacks %q; want the toolchain directories kept", path)
		}
	}
}

// tarOf returns a tar stream of entries, a regular one holding "new".
func tarOf(t *testing.T, entries ...tar.Header) *bytes.Reader {
	t.Helper()
	var stream bytes.Buffer
	writer := tar.NewWriter(&stream)
	for _, header := range entries {
		header.Mode = 0o644
		content := ""
		if header.Typeflag == tar.TypeReg {
			content = "new"
		}
		header.Size = int64(len(content))
		if err := writer.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(writer, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(stream.Bytes())
}

// scriptRunner writes a shell script of body as a runner binary and returns its path.
func scriptRunner(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runner.sh")
	// No process forks while the file is open for writing, or the script's start could find it busy.
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// strayingSleep returns a script piece that starts a sleep with no environment, leading a session of its own.
// The piece waits until the sleep has added its pid, as the test's process table numbers it, to pidFile.
// A script runner mounts no /proc of its own, so the /proc it reads is the test's.
func strayingSleep(pidFile string) string {
	return `env -i setsid /bin/sh -c 'read -r pid rest </proc/self/stat; echo $pid >>` + pidFile +
		`; exec sleep 600' >/dev/null 2>&1 &
until [ -s ` + pidFile + ` ]; do :; done
`
}

// ownPID returns a script piece that adds the script's pid, as the test's process table numbers it, to pidFile.
func ownPID(pidFile string) string {
	return "read -r pid rest </proc/self/stat; echo $pid >>" + pidFile + "\n"
}

// startedAs returns a match of the processes whose first argument is argv0.
func startedAs(argv0 string) func(argv []string) bool {
	return func(argv []string) bool { return argv[0] == argv0 }
}

// readMarker waits for the file at path, which a command writes whole by a rename, and returns its first line.
func readMarker(t *testing.T, path string) string {
	t.Helper()
	waitUntil(t, "the marker "+path, func() bool { return exists(path) })
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// waitUntil polls done until it holds, failing the test past the session deadline.
func waitUntil(t testing.TB, what string, done func() bool) {
	t.Helper()
	deadline := time.After(sessionDeadline)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		select {
		case <-deadline:
			t.Fatalf("%s did not happen", what)
		case <-tick.C:
		}
	}
}

// checkGone checks that each process whose pid the file lists has ended.
func checkGone(t *testing.T, pidFile string, want int) {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Fields(string(data))
	if len(pids) != want {
		t.Fatalf("pids = %q; want %d", pids, want)
	}
	for _, field := range pids {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("signal 0 to process %d = %v; want it ended", pid, err)
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestRunSession(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)

	outside := func(t *testing.T) (dir, file string) {
		t.Helper()
		dir = t.TempDir()
		file = filepath.Join(t.TempDir(), "kept")
		if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, file
	}
	for _, tt := range []struct {
		name    string
		entries func(outsideDir, outsideFile string) []tar.Header
	}{
		{"APathThatLeavesTheTree", func(string, string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeReg, Name: "../escape"}}
		}},
		{"AFileBelowASymlink", func(dir, _ string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeSymlink, Name: "link", Linkname: dir}, {Typeflag: tar.TypeReg, Name: "link/file"}}
		}},
		{"AFileOverASymlink", func(_, file string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeSymlink, Name: "link", Linkname: file}, {Typeflag: tar.TypeReg, Name: "link"}}
		}},
		{"AHardLink", func(_, file string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeLink, Name: "hard", Linkname: file}}
		}},
		{"AGitComponent", func(_, file string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeSymlink, Name: ".git/info/exclude", Linkname: file}}
		}},
	} {
		t.Run("RefusedTree_"+tt.name, func(t *testing.T) {
			t.Parallel()
			outsideDir, outsideFile := outside(t)
			started := filepath.Join(t.TempDir(), "started")
			session := newLeasedSession(t, scriptRunner(t, "touch "+started))
			var beside []string
			// The run directory is emptied afterwards, so what lies beside the tree is listed as the unpack ends.
			session.unpack = func(stream io.Reader, dir string) error {
				err := unpackTar(stream, dir)
				entries, listErr := os.ReadDir(filepath.Dir(dir))
				for _, entry := range entries {
					beside = append(beside, entry.Name())
				}
				return errors.Join(err, listErr)
			}

			got := session.runWithin(t, context.Background(), sessionDeadline,
				session.requestOf("true"), tarOf(t, tt.entries(outsideDir, outsideFile)...))

			if got.ok || exists(started) {
				t.Errorf("run = %+v, runner started %v; want no result and no runner", got, exists(started))
			}
			want := []string{lymdirs.FarmRunHomeName, lymdirs.FarmRunPoolName, lymdirs.FarmRunTmpName, lymdirs.FarmRunTreeName}
			slices.Sort(want)
			if !slices.Equal(beside, want) {
				t.Errorf("run directory entries = %q; want %q", beside, want)
			}
			if entries, err := os.ReadDir(outsideDir); err != nil || len(entries) != 0 {
				t.Errorf("outside directory = %v, %v; want it empty", entries, err)
			}
			if content, err := os.ReadFile(outsideFile); err != nil || string(content) != "old" {
				t.Errorf("outside file = %q, %v; want it unchanged", content, err)
			}
			session.checkCleanedUp(t)
		})
	}

	// The streams ahead of the tree are the run language's, when it has one, and then each extra language's.
	const (
		moduleFile  = "example.com/m/@v/v1.0.0.mod"
		packageFile = "newtonsoft.json/13.0.3/lib/x.dll"
	)
	moduleKept := filepath.Join(lymdirs.FarmGoModCacheDirName, "cache", "download", moduleFile)
	packageKept := filepath.Join(lymdirs.FarmNuGetPackagesDirName, packageFile)
	for _, tt := range []struct {
		name string
		// own holds the files of the run language's stream; nil sends no such stream.
		own map[string]string
		// want holds the files kept, by path below the RAM root.
		want map[string]string
	}{
		{"EachDependencyStreamIsKeptInItsLanguagesCache", map[string]string{moduleFile: "module m"},
			map[string]string{moduleKept: "module m", packageKept: "dll"}},
		{"AnExtraStreamAloneIsReadAheadOfTheTree", nil, map[string]string{packageKept: "dll"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			session := newLeasedSession(t, scriptRunner(t, `printf '{"started":true}' >&3`))
			session.root = t.TempDir()
			// The run directory is emptied afterwards, so the tree's file is read as the unpack ends.
			var treeFile []byte
			session.unpack = func(stream io.Reader, dir string) error {
				err := unpackTar(stream, dir)
				content, readErr := os.ReadFile(filepath.Join(dir, "file"))
				treeFile = content
				return errors.Join(err, readErr)
			}
			request := session.requestOf("true")
			var own []byte
			if tt.own != nil {
				own = dependencyStream(t, tt.own)
			}
			extra := dependencyStream(t, map[string]string{packageFile: "dll"})
			request.DependencyBytes = int64(len(own))
			request.ExtraDependencies = []farmwire.DependencyStream{{Language: farmwire.Language("dotnet"), Bytes: int64(len(extra))}}
			sent := io.MultiReader(bytes.NewReader(own), bytes.NewReader(extra),
				tarOf(t, tar.Header{Typeflag: tar.TypeReg, Name: "file"}))

			got := session.runWithin(t, context.Background(), sessionDeadline, request, sent)

			if !got.ok || string(treeFile) != "new" {
				t.Errorf("run = %+v, the tree's file %q; want a result and %q", got, treeFile, "new")
			}
			for name, want := range tt.want {
				content, err := os.ReadFile(filepath.Join(session.root, name))
				if string(content) != want {
					t.Errorf("the kept file %s = %q, %v; want %q", name, content, err, want)
				}
			}
			session.checkCleanedUp(t)
		})
	}

	t.Run("ASpoolThatCannotBeWrittenEndsTheRun", func(t *testing.T) {
		t.Parallel()
		started := filepath.Join(t.TempDir(), "started")
		session := newLeasedSession(t, scriptRunner(t, "touch "+started))
		tree := newSpool(filepath.Join(t.TempDir(), spoolName))
		// A closed file takes no write.
		if err := tree.file.Close(); err != nil {
			t.Fatal(err)
		}
		tree.receive(farmwire.Frame{Type: farmwire.FrameRunData, Body: []byte("part of a tree")})

		got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tree)

		if got.ok || exists(started) {
			t.Errorf("run = %+v, runner started %v; want no result and no runner", got, exists(started))
		}
		session.checkCleanedUp(t)
	})

	t.Run("AnOversizedResultEndsTheRunWithNoResult", func(t *testing.T) {
		t.Parallel()
		checkOversizedResultIsDropped(t, bin)
	})

	t.Run("ACancelEndsTheWaitForTheTree", func(t *testing.T) {
		t.Parallel()
		started := filepath.Join(t.TempDir(), "started")
		session := newLeasedSession(t, scriptRunner(t, "touch "+started))
		tree, writer := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			// The write returns once the unpack reads the pipe.
			if _, err := writer.Write([]byte{0}); err == nil {
				cancel()
			}
		}()

		got := session.runWithin(t, ctx, sessionDeadline, session.requestOf("true"), tree)

		if got.ok || exists(started) {
			t.Errorf("run = %+v, runner started %v; want no result and no runner", got, exists(started))
		}
		session.checkCleanedUp(t)
	})

	t.Run("TheRunnersTimeoutIsInItsResult", func(t *testing.T) {
		t.Parallel()
		session := newLeasedSession(t, bin)
		session.overdueAfter = func(time.Duration) <-chan time.Time { return nil }

		got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("sleep 600"), tarOf(t))

		if !got.ok || !got.result.TimedOut {
			t.Errorf("run = %+v; want a result with the timeout flag", got)
		}
		session.checkCleanedUp(t)
	})

	// Each row's stray sleep clears its environment and leads a session of its own.
	// Only the end of the runner's PID namespace reaches it.
	for _, tt := range []struct {
		name string
		// script adds the pids of its processes to the file it is given.
		script     func(pidFile string) string
		pids       int
		wantResult bool
	}{
		{"AnOverdueRunnerThatIgnoresItsEndIsKilled", func(pidFile string) string {
			return "trap '' TERM\n" + strayingSleep(pidFile) + ownPID(pidFile) + "exec sleep 600"
		}, 2, false},
		{"ARunnerThatEndsWithNoResultLeavesNoProcess", func(pidFile string) string {
			return strayingSleep(pidFile) + "exit 3"
		}, 1, false},
		{"AProcessThatLeftTheRunnersGroupEndsWithTheRun", func(pidFile string) string {
			return strayingSleep(pidFile) + `printf '{"started":true}' >&3`
		}, 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pidFile := filepath.Join(t.TempDir(), "pids")
			session := newLeasedSession(t, scriptRunner(t, tt.script(pidFile)))

			got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tarOf(t))

			if got.ok != tt.wantResult || got.result.Started != tt.wantResult {
				t.Errorf("run = %+v; want a result %v", got, tt.wantResult)
			}
			checkGone(t, pidFile, tt.pids)
			session.checkCleanedUp(t)
		})
	}

	for _, tt := range []struct {
		name    string
		free    int64
		wantLow bool
	}{
		{"APassingCommandGivesItsResult", 1 << 20, false},
		{"ShortFreeSpaceDuringTheRunIsFlagged", 100, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			session := newLeasedSession(t, bin)
			session.freeMB = func() (int64, error) { return tt.free, nil }
			request := session.requestOf("true")
			request.TimeoutSeconds, request.GraceSeconds = 60, 60

			got := session.runWithin(t, context.Background(), sessionDeadline, request, tarOf(t))

			if !got.ok || !got.result.Started || got.result.ExitCode != 0 || got.result.LowFreeSpace != tt.wantLow {
				t.Errorf("run = %+v; want exit 0 with the low-free-space flag %v", got, tt.wantLow)
			}
			session.checkCleanedUp(t)
		})
	}

	t.Run("ACancelEndsTheRunner", func(t *testing.T) {
		t.Parallel()
		marker := filepath.Join(t.TempDir(), "marker")
		session := newLeasedSession(t, bin)
		request := session.requestOf("touch " + marker + "; sleep 600")
		// The grace outlasts the deadline below, so only the cancel can end the runner in time.
		request.TimeoutSeconds, request.GraceSeconds = 60, 60
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		returned := make(chan ended, 1)
		tree := tarOf(t)
		go func() {
			result, ok := session.run(ctx, request, tree)
			returned <- ended{result, ok}
		}()
		waitUntil(t, "the command's start", func() bool { return exists(marker) })

		cancel()

		select {
		case got := <-returned:
			if got.ok {
				t.Errorf("run = %+v; want no result", got)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("run did not return after its cancel")
		}
		session.checkCleanedUp(t)
	})

	t.Run("ARunnerWhoseNestedUserNamespaceIsRefusedRunsInTheServers", func(t *testing.T) {
		t.Parallel()
		farm := farmkit.ConnectFarm(t, lymbin.InstallFarm(t, bin), 1,
			func(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
				// The limit is lowered in the server's own user namespace, so the kernel refuses every one below it.
				lowered := append([]string{"sh", "-c", `echo 0 >/proc/sys/user/max_user_namespaces && exec "$@"`, "sh"}, argv...)
				return lymbin.StartFarm(tb, lowered, stdin, stderr)
			})
		lease := leaseOn(t, farm)
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()

		result, ok, err := lease.Run(ctx, commandRequest(lease.Answer().Tree, "true"), noTree, io.Discard)

		if err != nil || !ok || !result.Started || result.ExitCode != 0 {
			t.Errorf("Run() = %+v, %v, %v; want a result of a command that ran and exited 0", result, ok, err)
		}
	})

	t.Run("AHeldUnpackNeverHoldsBackAnotherRunsCancel", func(t *testing.T) {
		t.Parallel()
		checkHeldUnpackLetsACancelThrough(t, bin)
	})

	t.Run("ALostClientsRunEndsWholeBeforeItsSlotIsGrantedAgain", func(t *testing.T) {
		t.Parallel()
		checkLostClientsRunEndsBeforeTheNextGrant(t, bin)
	})
}

// leaseOn returns a lease of one slot on farm, released with the test.
func leaseOn(t *testing.T, farm farmkit.Farm[*exec.Cmd]) *gateslot.FarmLease {
	t.Helper()
	return leaseThrough(t, farm.Paths)
}

// leaseThrough returns a lease of one slot through the listener of paths, released with the test.
func leaseThrough(t *testing.T, paths farmlisten.Paths) *gateslot.FarmLease {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
	defer cancel()
	lease, err := gateslot.RequestFarmLease(ctx, paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	return lease
}

// connectedServer starts a listener and the farm server binary bin with slots run slots.
func connectedServer(t *testing.T, bin string, slots int) farmkit.Farm[*exec.Cmd] {
	t.Helper()
	return farmkit.ConnectFarm(t, lymbin.InstallFarm(t, bin), slots, lymbin.StartFarm)
}

// leaseEnded is what one call of a lease's Run returned.
type leaseEnded struct {
	ok  bool
	err error
}

// runOn runs request under lease over the tree that tree writes, and returns the outcome to come.
func runOn(lease *gateslot.FarmLease, request farmwire.RunRequest, tree func(io.Writer) error) <-chan leaseEnded {
	returned := make(chan leaseEnded, 1)
	go func() {
		_, ok, err := lease.Run(context.Background(), request, tree, io.Discard)
		returned <- leaseEnded{ok, err}
	}()
	return returned
}

// outcomeOf waits for the end of a run.
func outcomeOf(t *testing.T, returned <-chan leaseEnded) leaseEnded {
	t.Helper()
	select {
	case got := <-returned:
		return got
	case <-time.After(sessionDeadline):
		t.Fatal("the run never ended")
	}
	return leaseEnded{}
}

func noTree(io.Writer) error { return nil }

// checkOversizedResultIsDropped checks that a result that fits no frame ends its run with no result.
// It also checks that the connection to the farm stays up.
func checkOversizedResultIsDropped(t *testing.T, bin string) {
	t.Helper()
	farm := connectedServer(t, bin, 1)
	connected, _, err := farmlisten.ReadState(farm.Paths)
	if err != nil {
		t.Fatal(err)
	}
	lease := leaseOn(t, farm)
	// The memory guard's line of its kill names the whole test filter of the binary it killed.
	request := commandRequest(lease.Answer().Tree, `cp /bin/sh "$TMPDIR/m.test"; "$TMPDIR/m.test" -c 'sleep 600; true' m -test.run="$(head -c 70000 /dev/zero | tr '\0' a)"`)
	request.TimeoutSeconds, request.GraceSeconds = 600, 5
	request.MemoryGuarding, request.MemoryQuitBytes = true, 1

	got := outcomeOf(t, runOn(lease, request, noTree))

	if got.ok || got.err != nil {
		t.Errorf("Run() = %+v; want no result and no error", got)
	}
	again := outcomeOf(t, runOn(leaseOn(t, farm), commandRequest("/", "true"), noTree))
	record, _, err := farmlisten.ReadState(farm.Paths)
	if err != nil || len(record.Farms) != 1 || !record.Farms[0].Since.Equal(connected.Farms[0].Since) || !again.ok {
		t.Errorf("state = %+v, %v, a later run %+v; want the same connection, which runs on", record, err, again)
	}
}

// checkHeldUnpackLetsACancelThrough checks that a run whose tree is still arriving blocks no other run's cancel.
// Both runs share one connection.
func checkHeldUnpackLetsACancelThrough(t *testing.T, bin string) {
	t.Helper()
	farm := connectedServer(t, bin, 2)
	uploading, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	held := leaseOn(t, farm)
	runOn(held, commandRequest(held.Answer().Tree, "true"), func(io.Writer) error {
		close(uploading)
		<-release
		return nil
	})
	select {
	case <-uploading:
	case <-time.After(sessionDeadline):
		t.Fatal("the first run's tree never started")
	}
	second := leaseOn(t, farm)
	marker := filepath.Join(t.TempDir(), "held")
	request := commandRequest(second.Answer().Tree, heldSleep("held", marker)+` wait`)
	request.TimeoutSeconds, request.GraceSeconds = 600, 600
	returned := runOn(second, request, noTree)
	sleeping := startedAs(readMarker(t, marker))
	waitUntil(t, "the second command's start", func() bool { return len(farmkit.ProcessesWhere(t, sleeping)) > 0 })

	if err := second.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}

	waitUntil(t, "the second command's end", func() bool { return len(farmkit.ProcessesWhere(t, sleeping)) == 0 })
	if got := outcomeOf(t, returned); got.ok {
		t.Errorf("Run() = %+v; want no result", got)
	}
}

// heldSleep returns a command piece that runs a shell sleeping in the background, under a path in the run named name.
// The shell, not the sleep, is copied: a multicall sleep refuses to run under another name.
// The piece writes that path to marker by a rename once the copy is made.
// The runner's /proc is its own, so the path, not a pid, is how the test finds the sleep in its process table.
func heldSleep(name, marker string) string {
	return `cp "$(command -v sh)" "$TMPDIR/` + name + `" && echo "$TMPDIR/` + name + `" >'` + marker + `.part' && ` +
		`mv '` + marker + `.part' '` + marker + `' && setsid "$TMPDIR/` + name + `" -c 'sleep 600; true' &`
}

// checkLostClientsRunEndsBeforeTheNextGrant closes a run's gate client socket, as a killed client does.
// It checks that the run ends whole before the farm grants its slot again.
// The runner and a process of the run that left the runner's process group are both gone by then.
func checkLostClientsRunEndsBeforeTheNextGrant(t *testing.T, bin string) {
	t.Helper()
	farm := connectedServer(t, bin, 1)
	lost := leaseOn(t, farm)
	runDir := filepath.Dir(lost.Answer().Tree)
	marker := filepath.Join(t.TempDir(), "stray")
	request := commandRequest(lost.Answer().Tree, heldSleep("stray", marker)+` wait`)
	request.TimeoutSeconds, request.GraceSeconds = 600, 600
	runOn(lost, request, noTree)
	stray := startedAs(readMarker(t, marker))
	waitUntil(t, "the stray's start", func() bool { return len(farmkit.ProcessesWhere(t, stray)) > 0 })
	runner := func(argv []string) bool {
		return len(argv) > 3 && argv[2] == RunnerMode && argv[len(argv)-1] == runDir
	}
	if pids := farmkit.ProcessesWhere(t, runner); len(pids) != 1 {
		t.Fatalf("runners over %s = %v; want one", runDir, pids)
	}
	type granted struct {
		lease *gateslot.FarmLease
		err   error
	}
	next := make(chan granted, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()
		lease, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
		next <- granted{lease, err}
	}()
	farmkit.WaitState(t, farm.Paths, func(s farmlisten.State) bool { return s.Queue != nil && len(s.Queue.Queued) == 1 })

	if err := lost.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}

	got := <-next
	if got.err != nil {
		t.Fatalf("RequestFarmLease() error = %v", got.err)
	}
	t.Cleanup(func() { _ = got.lease.Release() })
	if pids := farmkit.ProcessesWhere(t, stray); len(pids) != 0 {
		t.Errorf("the stray, pids %v, runs once the slot is granted again", pids)
	}
	if pids := farmkit.ProcessesWhere(t, runner); len(pids) != 0 {
		t.Errorf("the runner, pids %v, runs once the slot is granted again", pids)
	}
}

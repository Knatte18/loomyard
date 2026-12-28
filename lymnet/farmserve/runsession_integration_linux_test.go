// runsession_integration_linux_test.go drives run sessions, with an installed farm server or a script as their runner,
// and the leases and runs of an installed farm server through its listener's socket.

package farmserve

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// leasedSession is a session whose run holds the one slot of a scheduler.
type leasedSession struct {
	*runSession
	sched *scheduler
}

// newLeasedSession returns a session of runner in a new run directory.
func newLeasedSession(t *testing.T, runner string) leasedSession {
	t.Helper()
	dir := newRunIn(t, &storageRoot{dir: t.TempDir()})
	sched := newScheduler(1, &fakeRoot{free: 1 << 20}, time.Now)
	sched.request("hub", farmwire.LeaseRequest{RunID: 1}, func(farmwire.LeaseAnswer) {})
	return leasedSession{
		runSession: &runSession{
			dir: dir, launch: launch{binary: runner, standIns: true}, output: io.Discard, freeMB: plentiful, after: atOnce,
			cpus:    noCPUs,
			release: func(bool) { sched.release("hub", 1) },
		},
		sched: sched,
	}
}

// requestOf returns the request of one command with line in the tree of the session.
func (s leasedSession) requestOf(line string) farmwire.RunRequest {
	return commandRequest(filepath.Join(s.dir.view, netdirs.FarmRunTreeName), line)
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
	want := []string{netdirs.FarmRunHomeName, netdirs.FarmRunPoolName, netdirs.FarmRunTmpName, netdirs.FarmRunTreeName}
	slices.Sort(want)
	entries, err := os.ReadDir(s.dir.path)
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
		if entry.Name() == netdirs.FarmRunHomeName {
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

// checkHomeHoldsOnlyToolchainDirs checks that the run's home holds exactly the toolchains' home directories.
// Each of them must hold no file.
func (s leasedSession) checkHomeHoldsOnlyToolchainDirs(t *testing.T) {
	t.Helper()
	home := filepath.Join(s.dir.path, netdirs.FarmRunHomeName)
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

// exists reports whether there is an entry at path; a symlink counts, whatever it points to.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestRunSession(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	bin := farmstart.Install(t)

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
			want := []string{netdirs.FarmRunHomeName, netdirs.FarmRunPoolName, netdirs.FarmRunTmpName, netdirs.FarmRunTreeName}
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
	moduleKept := filepath.Join(netdirs.FarmGoModCacheDirName, "cache", "download", moduleFile)
	packageKept := filepath.Join(netdirs.FarmNuGetPackagesDirName, packageFile)
	for _, tt := range []struct {
		name string
		// own holds the files of the run language's stream; nil sends no such stream.
		own map[string]string
		// want holds the files kept, by path below the peer's caches.
		want map[string]string
	}{
		{"EachDependencyStreamIsKeptInItsLanguagesCache", map[string]string{moduleFile: "module m"},
			map[string]string{moduleKept: "module m", packageKept: "dll"}},
		{"AnExtraStreamAloneIsReadAheadOfTheTree", nil, map[string]string{packageKept: "dll"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			session := newLeasedSession(t, scriptRunner(t, `printf '{"started":true}' >&3`))
			session.stores = t.TempDir()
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
				content, err := os.ReadFile(filepath.Join(session.stores, name))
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
		var allowance time.Duration
		session.overdueAfter = func(allowed time.Duration) <-chan time.Time {
			allowance = allowed
			return nil
		}
		// The farm is held to half its CPUs while the run is under way.
		readings := []farmwire.CPUs{{Allowed: 32, Online: 32}, {Allowed: 16, Online: 32}}
		session.cpus = func() farmwire.CPUs {
			read := readings[0]
			readings = readings[1:]
			return read
		}
		shares := []float64{0.7, 0.2}
		session.busyShare = func(context.Context) float64 {
			read := shares[0]
			shares = shares[1:]
			return read
		}

		request := session.requestOf("sleep 600")
		request.MeasuresLoad = true
		got := session.runWithin(t, context.Background(), sessionDeadline, request, tarOf(t))

		if !got.ok || !got.result.TimedOut || got.result.CPUs.Allowed != 16 || !got.result.CPUs.Held() || got.result.BusyShare != 0.7 {
			t.Errorf("run = %+v; want a result with the timeout flag, the 16 CPUs of 32 the run was left with and the larger busy share, 0.7", got)
		}
		// The commands' timeout counts from their start, which a farm with few CPUs reaches seconds after the runner's.
		commands := time.Duration(request.TimeoutSeconds+2*request.GraceSeconds) * time.Second
		if start := allowance - commands; start < 10*time.Second {
			t.Errorf("the runner has %s to start its commands before it is overdue; want at least 10s", start)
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
			// A script runner readies nothing, so the time a runner gets to start is left out of the wait.
			session.overdueAfter = func(allowed time.Duration) <-chan time.Time { return time.After(allowed - runnerStartAllowance) }

			got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tarOf(t))

			if got.ok != tt.wantResult || got.result.Started != tt.wantResult {
				t.Errorf("run = %+v; want a result %v", got, tt.wantResult)
			}
			checkGone(t, pidFile, tt.pids)
			session.checkCleanedUp(t)
		})
	}

	const emptyObject = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	otherObject := strings.Repeat("ab", 32)
	cgoFault := `vet: $WORK/b595/_cgo_import.go:1:1: expected 'package', found 'EOF'`
	objectFault := "/srv/lf/gocache/ab/" + otherObject + "-d:1:1: syntax error: package statement must be first"
	for _, tt := range []struct {
		name string
		// line is what the runner prints, and exit the exit code of its result.
		line string
		exit int
		// free is the root's free space in MB during the run, and wantLow says the result flags it as too low.
		free    int64
		wantLow bool
		// wantFault is the damaged file's message in the result, and wantKept the build cache's entries after the run.
		wantFault string
		wantKept  []string
	}{
		{"AnEmptyCgoFileDropsTheEntriesOfTheEmptyObject", cgoFault, 1, 1 << 20, false, cgoFault, []string{"new", "old"}},
		{
			"AnEmptyTranslatedGoFileDropsTheEntriesOfTheEmptyObject", "vet: $WORK/b595/binding.cgo1.go:1:1: expected 'package', found 'EOF'", 1, 1 << 20, false,
			"vet: $WORK/b595/binding.cgo1.go:1:1: expected 'package', found 'EOF'", []string{"new", "old"},
		},
		{
			"ABuildEventNamingAnObjectDropsItsEntriesAndTheEmptyObjects",
			`{"ImportPath":"x","Action":"build-output","Output":"` + objectFault + `\n"}`, 1, 1 << 20, false, objectFault, []string{"new"},
		},
		{
			"ACutCgoFileDropsEveryEntry", "/tmp/go-build123/b001/_cgo_gotypes.go:9:2: syntax error: unexpected EOF", 1, 1 << 20, false,
			"/tmp/go-build123/b001/_cgo_gotypes.go:9:2: syntax error: unexpected EOF", nil,
		},
		{
			"ATestThatPrintsTheMessageIsNoFault",
			`{"Package":"x","Action":"output","Output":"` + cgoFault + `\n"}`, 1, 1 << 20, false, "", []string{"empty", "new", "old"},
		},
		{
			"AParseErrorInTheTreeIsNoFault", "vet: ./a.go:1:1: expected 'package', found 'EOF'", 1, 1 << 20, false,
			"", []string{"empty", "new", "old"},
		},
		{"APassingRunHasNoFault", cgoFault, 0, 1 << 20, false, "", []string{"empty", "new", "old"}},
		{"ShortFreeSpaceIsFlaggedAndDropsTheEntriesWrittenDuringTheRun", "ok", 0, 100, true, "", []string{"empty", "old"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			printed := filepath.Join(t.TempDir(), "printed")
			mustDo(t, os.WriteFile(printed, []byte(tt.line+"\n"), 0o644))
			stores := t.TempDir()
			cache := filepath.Join(stores, netdirs.FarmGoCacheDirName, "ab")
			mustDo(t, os.MkdirAll(cache, 0o755))
			earlier := time.Now().Add(-time.Hour)
			for _, entry := range []struct{ name, object string }{
				{"empty", emptyObject},
				{"old", otherObject},
				{"new", strings.Repeat("cd", 32)},
			} {
				line := fmt.Sprintf("v1 %s %s %20d %20d\n", strings.Repeat("0", 64), entry.object, 0, 0)
				mustDo(t, os.WriteFile(filepath.Join(cache, entry.name+"-a"), []byte(line), 0o644))
				mustDo(t, os.Chtimes(filepath.Join(cache, entry.name+"-a"), earlier, earlier))
			}
			// The runner itself dates the new entry, so its time falls in the run however long the run takes to start.
			session := newLeasedSession(t, scriptRunner(t, fmt.Sprintf(`touch %s; cat %s; printf '{"started":true,"exit_code":%d}' >&3`,
				filepath.Join(cache, "new-a"), printed, tt.exit)))
			session.stores = stores
			session.freeMB = func() (int64, error) { return tt.free, nil }

			got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tarOf(t))

			if !got.ok || !got.result.Started || got.result.ExitCode != tt.exit {
				t.Errorf("run = %+v; want a result with exit %d", got, tt.exit)
			}
			if got.result.LowFreeSpace != tt.wantLow || got.result.CacheFault != tt.wantFault {
				t.Errorf("run = %+v; want the low-free-space flag %v and the cache fault %q", got, tt.wantLow, tt.wantFault)
			}
			files, err := os.ReadDir(cache)
			mustDo(t, err)
			var kept []string
			for _, file := range files {
				kept = append(kept, strings.TrimSuffix(file.Name(), "-a"))
			}
			if !slices.Equal(kept, tt.wantKept) {
				t.Errorf("the build cache keeps the entries %v; want %v", kept, tt.wantKept)
			}
			session.checkCleanedUp(t)
		})
	}

	t.Run("ACancelEndsTheRunner", func(t *testing.T) {
		t.Parallel()
		marks := newMarksDir(t)
		marker := filepath.Join(marks, "marker")
		session := newLeasedSession(t, bin)
		session.launch.steps.Writable = []string{marks}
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
		farm := farmkit.ConnectFarm(t, farmstart.Install(t), 1,
			func(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
				// The limit is lowered in the server's own user namespace, so the kernel refuses every one below it.
				lowered := append([]string{"sh", "-c", `echo 0 >/proc/sys/user/max_user_namespaces && exec "$@"`, "sh"}, argv...)
				return farmstart.StartFarm(tb, lowered, stderr)
			}, serverAt)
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
		checkHeldUnpackLetsACancelThrough(t)
	})

	t.Run("ALostClientsRunEndsWholeBeforeItsSlotIsGrantedAgain", func(t *testing.T) {
		t.Parallel()
		checkLostClientsRunEndsBeforeTheNextGrant(t)
	})

	// The rows below lease and run through the listener's unix socket.
	const machine = "farm-test-machine"
	lost := "the connection to the farm on " + machine + " was lost"

	t.Run("ARunReachesTheFarmAndItsOutputAndResultComeBack", func(t *testing.T) {
		t.Parallel()
		farm, marks := startMarkedFarm(t, 1)
		lease := grantedLease(t, farm)
		if got := lease.Answer(); !strings.HasPrefix(got.Tree, farm.TestRoot+"/") || got.Machine != machine || got.Slots != 1 {
			t.Errorf("Answer() = %+v; want the farm's grant", got)
		}
		// The tree's one file is several frames long.
		size := 2*farmwire.MaxFrameBytes + 7
		tree := func(w io.Writer) error {
			writer := tar.NewWriter(w)
			if err := writer.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "big", Mode: 0o644, Size: int64(size)}); err != nil {
				return err
			}
			if _, err := writer.Write(bytes.Repeat([]byte("x"), size)); err != nil {
				return err
			}
			return writer.Close()
		}
		started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
		var output bytes.Buffer

		outcome := runLease(lease, "wc -c < big; "+waitForRelease(started, release)+"; exit 3", tree, &output)

		awaitFile(t, started)
		if record, _, err := farmlisten.ReadState(farm.Paths); err != nil || record.ActiveRuns != 1 {
			t.Errorf("state while the run is relayed = %+v, %v; want 1 active run", record, err)
		}
		if err := os.WriteFile(release, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		got := outcomeOf(t, outcome)
		if got.err != nil || !got.ok || got.result.ExitCode != 3 || strings.TrimSpace(output.String()) != strconv.Itoa(size) {
			t.Errorf("Run() = %+v with output %q; want exit 3 after %d", got, output.String(), size)
		}
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.ActiveRuns == 0 })
	})

	t.Run("AFollowUpRunRunsOnTheSlotsOfItsLease", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		var first, second bytes.Buffer
		if got := outcomeOf(t, runLease(lease, "echo one", noTree, &first)); got.err != nil || !got.ok || strings.TrimSpace(first.String()) != "one" {
			t.Fatalf("first Run() = %+v with output %q; want its result after one", got, first.String())
		}
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		got := outcomeOf(t, runLease(lease, "echo two; exit 4", noTree, &second))

		if got.err != nil || !got.ok || got.result.ExitCode != 4 || strings.TrimSpace(second.String()) != "two" {
			t.Errorf("follow-up Run() = %+v with output %q; want exit 4 after two", got, second.String())
		}
		if err := lease.Release(); err != nil {
			t.Errorf("Release() error = %v", err)
		}
		next := outcomeOf(t, queued)
		if next.Err != nil {
			t.Fatalf("queued RequestFarmLease() error = %v; want the grant once the lease is released", next.Err)
		}
		next.Lease.Release()
	})

	t.Run("AResultsFileReachesTheOutputAsChunksBeforeTheResult", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		// The file is more than two chunks long.
		size := 2*farmwire.MaxChunkBytes + 1000
		var asked, notAsked resultsOutput

		got := outcomeOf(t, runResultsLease(lease, true, size, &asked))

		if got.err != nil || !got.ok || got.result.ExitCode != 0 {
			t.Fatalf("Run() = %+v; want its result with exit 0", got)
		}
		var joined []byte
		for i, chunk := range asked.chunks {
			if chunk.Offset != int64(len(joined)) || len(chunk.Data) > farmwire.MaxChunkBytes || chunk.Last != (i == len(asked.chunks)-1) {
				t.Errorf("chunk %d = offset %d, %d bytes, last %v; want it to follow the %d bytes before it", i, chunk.Offset, len(chunk.Data), chunk.Last, len(joined))
			}
			joined = append(joined, chunk.Data...)
		}
		if want := bytes.Repeat([]byte("x"), size); !bytes.Equal(joined, want) {
			t.Errorf("results file = %d bytes in %d chunks; want %d bytes of x", len(joined), len(asked.chunks), size)
		}

		if got := outcomeOf(t, runResultsLease(lease, false, size, &notAsked)); got.err != nil || !got.ok {
			t.Fatalf("follow-up Run() = %+v; want its result", got)
		}
		if len(notAsked.chunks) != 0 {
			t.Errorf("a run that did not ask for the file received %d chunks; want none", len(notAsked.chunks))
		}
	})

	t.Run("AFailingTreeEndsTheRunWithItsError", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		waitState(t, farm.Paths, holds(1, 0))
		failure := errors.New("the tree cannot be read")

		got := outcomeOf(t, runLease(lease, "true", func(io.Writer) error { return failure }, io.Discard))

		if !errors.Is(got.err, failure) || got.ok {
			t.Errorf("Run() = %+v; want the tree's error and no result", got)
		}
		waitState(t, farm.Paths, holds(0, 0))
	})

	t.Run("APolicyChangeThatRaisesTheSumGrowsThePoolAndGrantsTheLeaseThatWaited", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.Queue != nil && s.Queue.Pool == 1 })
		grantedLease(t, farm)
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		farmkit.WritePolicy(t, farm.PolicyFile, farmkit.PeerPolicy(2))

		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.Queue != nil && s.Queue.Pool == 2 && len(s.Queue.Holders) == 2 })
		got := outcomeOf(t, queued)
		if got.Err != nil {
			t.Fatalf("queued RequestFarmLease() error = %v; want the grant once the pool grew", got.Err)
		}
		got.Lease.Release()
	})

	t.Run("AFarmLostWhileALeaseWaitsFailsTheLease", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		grantedLease(t, farm)
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		lose(t, farm)

		requireRefusal(t, outcomeOf(t, queued).Err, "was lost while the lease waited")
	})

	t.Run("AnEndedContextCancelsAQueuedLease", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		grantedLease(t, farm)
		ctx, cancel := context.WithCancel(context.Background())
		outcome := askLease(ctx, farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		cancel()

		if got := outcomeOf(t, outcome); !errors.Is(got.Err, context.Canceled) {
			t.Errorf("RequestFarmLease() error = %v; want context.Canceled", got.Err)
		}
		waitState(t, farm.Paths, holds(1, 0))
	})

	t.Run("AFarmLostDuringTheUploadRefusesTheRun", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		uploading, dropped := make(chan struct{}), make(chan struct{})
		outcome := runLease(lease, "true", func(w io.Writer) error {
			if _, err := io.WriteString(w, "part of a tree"); err != nil {
				return err
			}
			close(uploading)
			<-dropped
			_, err := io.WriteString(w, "the rest")
			return err
		}, io.Discard)
		outcomeOf(t, uploading)
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.ActiveRuns == 1 })

		lose(t, farm)
		close(dropped)

		requireRefusal(t, outcomeOf(t, outcome).err, lost)
	})

	t.Run("AFarmLostBeforeTheRunRequestRefusesTheRun", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)

		lose(t, farm)

		requireRefusal(t, outcomeOf(t, runLease(lease, "true", noTree, io.Discard)).err, lost)
	})

	t.Run("AReleaseMidRunCancelsTheRunOnTheFarm", func(t *testing.T) {
		t.Parallel()
		farm, marks := startMarkedFarm(t, 1)
		lease := grantedLease(t, farm)
		pidFile := filepath.Join(marks, "pid")
		outcome := runLease(lease, "echo up > '"+pidFile+"'; exec tail -f '"+pidFile+"'", noTree, io.Discard)
		awaitFile(t, pidFile)

		if err := lease.Release(); err != nil {
			t.Errorf("Release() error = %v", err)
		}

		waitUntil(t, "the end of the run's command", func() bool { return len(farmkit.ProcessesNaming(t, pidFile)) == 0 })
		waitState(t, farm.Paths, holds(0, 0))
		if got := outcomeOf(t, outcome); got.ok {
			t.Errorf("Run() = %+v; want no result", got)
		}
	})

	t.Run("AGateCallSocketThatCannotBeListenedOnIsRecordedAndTheFarmStillHeld", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		// A directory that holds something cannot be removed, so it keeps the socket's path taken.
		if err := os.MkdirAll(filepath.Join(paths.Socket, "taken"), 0o700); err != nil {
			t.Fatal(err)
		}

		farm := startFarm(t, 1, func(opts *farmlisten.Options) { opts.Paths = paths })

		record, _, err := farmlisten.ReadState(farm.Paths)
		if err != nil || len(record.Farms) != 1 || !strings.Contains(record.SocketCause, "hub path") {
			t.Errorf("state = %+v, %v; want the farm held and a socket cause naming the hub path", record, err)
		}
	})

	t.Run("ADrainRefusesWhatHasNotRunAndWaitsForWhatHas", func(t *testing.T) {
		t.Parallel()
		const cause = "the test drains it"
		var drain atomic.Bool
		fired := make(chan time.Time)
		close(fired)
		farm, marks := startMarkedFarm(t, 3, func(opts *farmlisten.Options) {
			opts.Draining = func() (bool, string) { return drain.Load(), cause }
			opts.DrainAfter = func(time.Duration) <-chan time.Time { return fired }
		})
		started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
		active := grantedLease(t, farm)
		activeRun := runLease(active, waitForRelease(started, release), noTree, io.Discard)
		awaitFile(t, started)
		uploading := grantedLease(t, farm)
		sent, blocked := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(blocked) })
		t.Cleanup(unblock)
		uploadingRun := runLease(uploading, "true", func(w io.Writer) error {
			_, err := io.WriteString(w, "part of a tree")
			close(sent)
			<-blocked
			return err
		}, io.Discard)
		outcomeOf(t, sent)
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.ActiveRuns == 2 })
		idle := grantedLease(t, farm)
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(3, 1))

		drain.Store(true)

		requireRefusal(t, outcomeOf(t, queued).Err, cause)
		requireRefusal(t, outcomeOf(t, askLease(context.Background(), farm.Paths.Socket)).Err, cause)
		requireRefusal(t, outcomeOf(t, runLease(idle, "true", noTree, io.Discard)).err, cause)
		// The farm was told to give up all but the active run.
		waitState(t, farm.Paths, holds(1, 0))

		if err := os.WriteFile(release, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := outcomeOf(t, activeRun); got.err != nil || !got.ok {
			t.Errorf("active Run() = %+v; want its result", got)
		}
		waitUntil(t, "the end of the drained listener", func() bool {
			held, err := farmlisten.Held(farm.Paths)
			if err != nil {
				t.Fatal(err)
			}
			return !held
		})
		record, _, err := farmlisten.ReadState(farm.Paths)
		if err != nil || !record.Draining || record.DrainCause != cause {
			t.Errorf("state = %+v, %v; want the drain and its cause", record, err)
		}
		unblock()
		requireRefusal(t, outcomeOf(t, uploadingRun).err, cause)
	})
}

// checkHeldUnpackLetsACancelThrough checks that a run whose tree is still arriving blocks no other run's cancel.
// Both runs share one connection.
func checkHeldUnpackLetsACancelThrough(t *testing.T) {
	t.Helper()
	farm, marks := startMarkedFarm(t, 2)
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
	marker := filepath.Join(marks, "held")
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

// checkLostClientsRunEndsBeforeTheNextGrant checks that a run whose gate client socket closes, as a killed client's does,
// ends whole before the farm grants its slot again.
// The runner and a process of the run that left the runner's process group are both gone by then.
func checkLostClientsRunEndsBeforeTheNextGrant(t *testing.T) {
	t.Helper()
	farm, marks := startMarkedFarm(t, 1)
	lost := leaseOn(t, farm)
	runDir := filepath.Dir(lost.Answer().Tree)
	marker := filepath.Join(marks, "stray")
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
	// granted is what one lease request returned.
	type granted struct {
		lease *farmlisten.FarmLease
		err   error
	}
	next := make(chan granted, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()
		lease, err := farmlisten.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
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

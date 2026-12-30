// move_integration_test.go tries every refusal on one real hub with a pair, then moves it by the command and by hand.

package hubmove_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubmove"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pairSlug names the one pair of the moved hub.
const pairSlug = "task"

// realTempDir returns a new temp directory, spelled with its symlinks resolved.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the temp dir: %v", err)
	}
	return dir
}

// linksInto returns every symlink under hub, by its path in the hub, whose own target lies in folder.
func linksInto(t *testing.T, hub, folder string) []string {
	t.Helper()
	var links []string
	err := filepath.WalkDir(hub, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if strings.HasPrefix(target, folder+string(filepath.Separator)) {
			rel, err := filepath.Rel(hub, path)
			links = append(links, rel)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", hub, err)
	}
	return links
}

// requireWhole fails the test unless every link of git and lym in the hub at hub works and none names former.
func requireWhole(t *testing.T, hub, former, prime string, wantLinks int) {
	t.Helper()
	if err := orchcli.RefuseMovedHub(hub); err != nil {
		t.Errorf("RefuseMovedHub(%s) = %v; want a mended hub accepted", hub, err)
	}
	if stale := linksInto(t, hub, former); len(stale) != 0 {
		t.Errorf("links still into %s: %v; want none", former, stale)
	}
	links := linksInto(t, hub, hub)
	if len(links) != wantLinks {
		t.Errorf("links into the hub = %v; want %d", links, wantLinks)
	}
	for _, link := range links {
		if _, err := os.Stat(filepath.Join(hub, link)); err != nil {
			t.Errorf("link %s does not resolve: %v", link, err)
		}
	}
	for _, store := range []string{filepath.Join(hub, prime), hub + "/" + fabriclayout.BoltDirName} {
		entries, err := fabricengine.List(store)
		if err != nil {
			t.Fatalf("List(%s): %v", store, err)
		}
		if len(entries) != 3 {
			t.Errorf("List(%s) = %+v; want three worktrees", store, entries)
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Path, filepath.ToSlash(hub)+"/") {
				t.Errorf("git lists the worktree %s; want it under %s", entry.Path, hub)
				continue
			}
			if got := gitkit.Git(t, filepath.FromSlash(entry.Path), "rev-parse", "--show-toplevel"); got != entry.Path {
				t.Errorf("git in %s works on %s", entry.Path, got)
			}
		}
	}
}

// requireChanged fails the test unless report counts exactly want, by kind, and left nothing.
func requireChanged(t *testing.T, report hubmove.Report, want map[string]int) {
	t.Helper()
	got := map[string]int{}
	for _, change := range report.Changed {
		got[change.Kind] = change.Count
	}
	if len(got) != len(want) {
		t.Errorf("changed = %v; want %v", got, want)
	}
	for kind, count := range want {
		if got[kind] != count {
			t.Errorf("changed %q = %d; want %d", kind, got[kind], count)
		}
	}
	if len(report.Left) != 0 {
		t.Errorf("left = %+v; want nothing left", report.Left)
	}
}

func TestMove_RefusesAHubInUseThenMovesItAndMendsItsLinks(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})
	hubforge.AddPairWith(t, h, pairSlug, fabricengine.AddOptions{SkipPush: true})
	prime := filepath.Base(h.PrimeWorktree())
	// An agent's own worktree lies inside the prime, where no child of the hub shows it.
	gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "--detach", filepath.Join(h.PrimeWorktree(), ".claude", "worktrees", "agent"))
	pair, err := lymcwd.NamedWorktree(h.Path, pairSlug)
	if err != nil {
		t.Fatalf("locate the pair: %v", err)
	}
	outside, second, third := realTempDir(t), realTempDir(t), realTempDir(t)
	name := filepath.Base(h.Path)
	hubforge.RegisterTeardown(t, filepath.Join(third, name))
	links := len(linksInto(t, h.Path, h.Path))
	noServer := func(string, string) (bool, error) { return false, nil }
	deps := hubmove.Deps{ServerAnswers: noServer, Steps: hubmove.Steps()}

	refusals(t, h, pair, outside, second, deps)

	records := openRecords(t)
	if err := records.RecordHub(hubregistry.Entry{HubPath: h.Path, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}); err != nil {
		t.Fatalf("list the hub before the move: %v", err)
	}
	scripts, err := reedengine.LaunchScriptDir(pair.AnchorPath())
	if err != nil {
		t.Fatalf("LaunchScriptDir: %v", err)
	}
	filekit.Write(t, filepath.Join(scripts, "strand.sh"), "true\n")
	seedStoredState(t, h.Path, prime)
	neighbour := h.Path + "-2"
	neighbourSessions := map[string]string{neighbour: inProjects(".claude", neighbour)}
	recordSessions(t, neighbourSessions)
	tracked := trackedState(t, h.Path, prime)

	report, err := hubmove.Move(hubmove.Request{Hub: h.Path, NewParent: second, Cwd: outside}, deps)
	if err != nil {
		t.Fatalf("Move() = %v; want the stopped hub moved", err)
	}
	moved := filepath.Join(second, name)
	if !report.Moved || report.To != moved {
		t.Errorf("report = %+v; want the hub moved to %s", report, moved)
	}
	mended := map[string]int{"worktrees with their git links rewritten": 4, "links into the records made anew": links, "entries in this machine's list of hubs": 1}
	maps.Copy(mended, storedKinds())
	want := map[string]int{"folders of launch scripts deleted": 1}
	for kind, count := range mended {
		want[kind] = count
	}
	requireChanged(t, report, want)
	requireWhole(t, moved, h.Path, prime, links)
	if _, err := os.Stat(scripts); !os.IsNotExist(err) {
		t.Errorf("Stat(%s) = %v; want the old place's launch scripts deleted", scripts, err)
	}
	if _, listed, err := records.Find(moved); err != nil || !listed {
		t.Errorf("Find(%s) = %v, %v; want the moved hub listed", moved, listed, err)
	}
	requireStoredState(t, moved, h.Path, prime)
	if _, err := os.Stat(neighbourSessions[neighbour]); err != nil {
		t.Errorf("the neighbour's session folder: %v; want it untouched", err)
	}
	if got := trackedState(t, moved, prime); got != tracked {
		t.Errorf("tracked files after the move = %s; want them unchanged: %s", got, tracked)
	}
	if settings := filepath.Join(os.Getenv("HOME"), ".claude.json"); !slices.ContainsFunc(report.Warnings, func(warning string) bool { return strings.Contains(warning, settings) }) {
		t.Errorf("warnings = %v; want one naming %s", report.Warnings, settings)
	}

	again, err := hubmove.Move(hubmove.Request{Hub: h.Path, NewParent: second, Cwd: outside}, deps)
	if err != nil || again.Moved {
		t.Fatalf("the same Move() again = %+v, %v; want nothing moved", again, err)
	}
	requireChanged(t, again, nil)

	// A session tells that it is the moved hub's only once it was resumed there.
	recordSessions(t, sessionFolders(t, moved, prime))
	byHand := filepath.Join(third, name)
	if err := os.Rename(moved, byHand); err != nil {
		t.Fatalf("move the hub by hand: %v", err)
	}
	mendCall := hubmove.Request{Hub: moved, NewParent: third, Cwd: outside}
	// The old arguments name a folder the hub left before the last one, so mending by them would miss every link.
	if _, err := hubmove.Move(hubmove.Request{Hub: h.Path, NewParent: third, Cwd: outside}, deps); err == nil || !strings.Contains(err.Error(), "lym hub move "+moved+" "+third) {
		t.Errorf("Move() with a folder the links do not name = %v; want a refusal naming the right call", err)
	}
	report, err = hubmove.Move(mendCall, deps)
	if err != nil || report.Moved {
		t.Fatalf("Move() of a hub moved by hand = %+v, %v; want it mended where it stands", report, err)
	}
	requireChanged(t, report, mended)
	requireWhole(t, byHand, moved, prime, links)
	requireStoredState(t, byHand, moved, prime)
}

// openRecords opens this machine's list of hubs.
func openRecords(t *testing.T) hubregistry.Records {
	t.Helper()
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir: %v", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatalf("open the list of hubs: %v", err)
	}
	return records
}

// refusals tries every refusal on the hub h, and fails the test unless each leaves the hub as it was.
func refusals(t *testing.T, h *hubforge.Hub, pair *lymcwd.Location, outside, newParent string, deps hubmove.Deps) {
	t.Helper()
	name := filepath.Base(h.Path)
	pairScratch := filepath.Join(pair.AnchorPath(), ".lym")
	primeScratch := filepath.Join(h.Location.AnchorPath(), ".lym")
	hubScratch := fabriclayout.HubScratchDir(h.Path)
	stands := hubmove.Request{Hub: h.Path, NewParent: newParent, Cwd: outside}
	taken := realTempDir(t)
	filekit.Write(t, filepath.Join(taken, name, "file"), "taken\n")

	hold := func(path string) func(*testing.T) {
		return func(t *testing.T) {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("make the folder of %s: %v", path, err)
			}
			held, err := lock.AcquireWriteLock(path)
			if err != nil {
				t.Fatalf("hold %s: %v", path, err)
			}
			t.Cleanup(func() { _ = held.Release() })
		}
	}
	listenerLock := filepath.Join(hubScratch, "farm", "listener.lock")
	// The listener writes no holder into its lock, as a shared holder writes none.
	farmListener := func(t *testing.T) {
		if err := os.MkdirAll(filepath.Dir(listenerLock), 0o755); err != nil {
			t.Fatalf("make the folder of %s: %v", listenerLock, err)
		}
		held, err := lock.AcquireReadLock(listenerLock)
		if err != nil {
			t.Fatalf("hold %s: %v", listenerLock, err)
		}
		t.Cleanup(func() { _ = held.Release() })
		record := runproc.SelfRecord(runproc.RoleFarmListener)
		if err := runproc.Register(fabriclayout.RunProcDir(h.Path), runproc.HubOwner, record); err != nil {
			t.Fatalf("register the listener: %v", err)
		}
		t.Cleanup(func() {
			if err := runproc.Remove(fabriclayout.RunProcDir(h.Path), runproc.HubOwner, record); err != nil {
				t.Errorf("remove the listener's record: %v", err)
			}
		})
	}
	run := func(state string) func(*testing.T) {
		return func(t *testing.T) {
			dir := filepath.Join(pair.AnchorPath(), "_lym", "shed", pairSlug)
			filekit.Write(t, filepath.Join(dir, "seed.json"), "{}\n")
			filekit.Write(t, filepath.Join(dir, "status.json"), `{"state":"`+state+`"}`+"\n")
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the run: %v", err)
				}
			})
		}
	}
	runDir := filepath.Join(pairScratch, "shed", pairSlug)
	with := func(change func(*hubmove.Request)) hubmove.Request {
		req := stands
		change(&req)
		return req
	}

	tests := []struct {
		name    string
		prepare func(t *testing.T)
		req     hubmove.Request
		answers bool
		want    string
	}{
		{name: "CalledByAnAgent", req: with(func(r *hubmove.Request) { r.AgentSession = "tst:task:darn" }), want: "outside any lym session"},
		{name: "CalledFromInsideTheHub", req: with(func(r *hubmove.Request) { r.Cwd = pair.AnchorPath() }), want: "from a folder outside"},
		{name: "NoHubInEitherPlace", req: with(func(r *hubmove.Request) { r.Hub = filepath.Join(outside, "gone") }), want: "no hub stands at"},
		{name: "AFolderThatIsNoHub", req: with(func(r *hubmove.Request) { r.Hub = h.PrimeWorktree() }), want: "is no hub"},
		{name: "TheNewPlaceIsTaken", req: with(func(r *hubmove.Request) { r.NewParent = taken }), want: "is taken"},
		{name: "TheNewPlaceIsTheOldOne", req: with(func(r *hubmove.Request) { r.NewParent = filepath.Dir(h.Path) }), want: "already stands"},
		{name: "TheNewPlaceIsInsideTheHub", req: with(func(r *hubmove.Request) { r.NewParent = h.PrimeWorktree() }), want: "lies inside the hub"},
		{name: "TheDobbyRuns", prepare: hold(filepath.Join(primeScratch, "beam", dobbyengine.LockFileName)), req: stands, want: "the dobby of"},
		{name: "TheOrchWatcherRuns", prepare: hold(filepath.Join(primeScratch, "orch", "watch.lock")), req: stands, want: "the orch watcher of"},
		{name: "CreelRuns", prepare: hold(filepath.Join(hubScratch, "creel", "daemon.lock")), req: stands, want: "the creel daemon"},
		{name: "TheSlackRelayRuns", prepare: hold(filepath.Join(hubScratch, "slack", "relay.lock")), req: stands, want: "the Slack relay"},
		{name: "TheReedWatchdogRuns", prepare: hold(filepath.Join(hubScratch, "reed-watchdog.lock")), req: stands, want: "the reed watchdog"},
		{name: "TheFarmListenerRuns", prepare: farmListener, req: stands, want: fmt.Sprintf("the gate farm's listener (%s, held by pid %d ", listenerLock, os.Getpid())},
		{name: "APusherRuns", prepare: hold(filepath.Join(hubScratch, "pusher", "board.lock")), req: stands, want: "a pusher"},
		{name: "AGateRuns", prepare: hold(filepath.Join(gateslot.Dir(h.BoardDir()), "slot-1.lock")), req: stands, want: "a gate run"},
		{name: "ARunOfAPairRuns", prepare: func(t *testing.T) { run("done")(t); hold(filepath.Join(runDir, "run.lock"))(t) }, req: stands, want: "the run task of task"},
		{name: "TheTmuxServerAnswers", req: stands, answers: true, want: "tmux server " + reedengine.ServerName(h.Path)},
		{name: "ARunIsPaused", prepare: run("paused"), req: stands, want: "unfinished runs: task in task"},
		{name: "ARunIsHalted", prepare: run("blocked"), req: stands, want: "unfinished runs: task in task"},
	}
	if runtime.GOOS == "linux" {
		// A rename onto another filesystem fails before it reads the target, so nothing is written under /proc.
		tests = append(tests, tests[0])
		last := &tests[len(tests)-1]
		last.name, last.want = "TheNewPlaceIsOnAnotherFilesystem", "on another filesystem"
		last.req = with(func(r *hubmove.Request) { r.NewParent = "/proc" })
	}
	links := linksInto(t, h.Path, h.Path)
	for _, tt := range tests {
		// The rows share the hub, so they run in sequence.
		t.Run(tt.name, func(t *testing.T) {
			if tt.prepare != nil {
				tt.prepare(t)
			}
			rowDeps := deps
			rowDeps.ServerAnswers = func(string, string) (bool, error) { return tt.answers, nil }

			_, err := hubmove.Move(tt.req, rowDeps)

			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "way forward: ") {
				t.Errorf("Move() = %v; want a refusal with %q and a way forward", err, tt.want)
			}
			if got := linksInto(t, h.Path, h.Path); len(got) != len(links) {
				t.Errorf("links of the refused hub = %v; want %v", got, links)
			}
			if entries, err := os.ReadDir(newParent); err != nil || len(entries) != 0 {
				t.Errorf("ReadDir(%s) = %v, %v; want nothing moved", newParent, entries, err)
			}
		})
	}
}

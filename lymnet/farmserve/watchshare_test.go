// watchshare_test.go covers the farm window's keys and the lines that show the farm's share of the threads.

package farmserve

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestTheFarmWindowsKeysChooseTheCountAndItsLinesShowTheShareReadBack(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dirs := peerengine.Dirs{State: t.TempDir()}
	now := time.Date(2026, 12, 26, 20, 0, 0, 0, time.Local)
	meter := &SliceMeter{root: t.TempDir(), slice: "user.slice/user-7.slice", used: -1}
	slice := filepath.Join(meter.root, meter.slice)
	mustDo(t, os.MkdirAll(slice, 0o755))
	write := func(dir, name, content string) {
		t.Helper()
		mustDo(t, os.WriteFile(filepath.Join(dir, name), []byte(content+"\n"), 0o644))
	}
	write(meter.root, "cpuset.cpus.effective", "0-31")
	write(slice, "cpu.stat", "usage_usec 1000000")

	set := func(change peerengine.GamingChange) peerengine.Record {
		t.Helper()
		record, _, err := peerengine.SetGaming(dirs, change, now, false)
		mustDo(t, err)
		return record
	}
	report := func(program, held string) {
		t.Helper()
		_, err := peerengine.ReportGaming(dirs, farmkit.HostReport(t, program, farmkit.TwoCacheHost(), held), now, false)
		mustDo(t, err)
	}
	view := func() peerengine.ShareView {
		t.Helper()
		view, err := peerengine.ReadShareView(dirs, now)
		mustDo(t, err)
		return view
	}
	keys := &ShareKeys{}
	press := func(pressed string) {
		t.Helper()
		for _, key := range []byte(pressed) {
			if count, chosen := keys.Press(key, now, len(view().Machine)); chosen {
				keys.Note = peerengine.ThreadsNote(count, set(peerengine.GamingChange{Threads: &count}))
			}
		}
	}
	lines := func() []string {
		t.Helper()
		current := view()
		current.Pool = 4
		status := PeerStatus{Serving: true, Runs: []PeerRun{{Slots: []int{1}}, {Slots: []int{2, 3}}}}
		return ShareLines(current, meter.Read(now), status, keys)
	}
	wantLines := func(when string, want ...string) {
		t.Helper()
		got := lines()
		for _, line := range want {
			if !slices.Contains(got, line) {
				t.Errorf("the lines %s =\n%s\nwant among them\n%s", when, strings.Join(got, "\n"), line)
			}
		}
	}

	// A cut file of the host's report counts as no report, and the next report replaces it.
	mustDo(t, os.MkdirAll(filepath.Dir(dirs.HostSharePath()), 0o755))
	mustDo(t, os.WriteFile(dirs.HostSharePath(), []byte(`{"cpus":`), 0o600))
	press("t")
	wantLines("before the host's first report", "The farm's count: every thread of the machine.",
		"The keys work once the farm's script on Windows has named the machine's CPUs.")

	programs, limit := []string{"game.exe"}, "16-31"
	set(peerengine.GamingChange{Programs: &programs, CPUs: &limit})
	report("", "0-31")

	// The host's script learns of a key at once.
	ctx, end := context.WithCancel(context.Background())
	reader, writer := io.Pipe()
	followed := make(chan error, 1)
	firedAt := now
	go func() {
		followed <- followGaming(ctx, dirs, writer, func(wait time.Duration) <-chan time.Time {
			fired := make(chan time.Time, 1)
			if wait == gamingFollowFloor {
				fired <- firedAt
			}
			return fired
		})
	}()
	t.Cleanup(func() {
		end()
		_ = reader.Close()
		<-followed
	})
	told := bufio.NewScanner(reader)
	if !told.Scan() {
		t.Fatalf("the follower wrote no first line: %v", told.Err())
	}
	press("t")
	if !told.Scan() {
		t.Fatalf("the follower wrote no line for a key: %v", told.Err())
	}

	wantLines("before the host followed the key",
		"THIS DIFFERS from what the farm is to have, 24 threads, CPUs 8-31. "+
			`When it stays so, %ProgramData%\lymfarm\farm.log on Windows may name the cause.`)
	report("", "8-31")
	write(slice, "cpuset.cpus.effective", "0-23")
	write(slice, "cpu.stat", "usage_usec 121000000\nuser_usec 1")
	now = now.Add(10 * time.Second)
	want := []string{
		"The farm's count: 24 threads, CPUs 8-31, of the machine's 32.",
		"Gaming mode is off: no listed program runs.",
		"Now on Windows: 24 threads, CPUs 8-31; CPUs 0-7 are left to everything else.",
		"Now in Linux: 24 threads.",
		"In use: about 12 of 24 threads, and 3 of 4 run slots.",
		"",
		"Press a key to change the farm's count, which is marked *:",
		"  a  32 threads, CPUs 0-31",
		"* t  24 threads, CPUs 8-31",
		"  f  20 threads, CPUs 12-31",
		"  h  16 threads, CPUs 16-31",
		"  l  8 threads, CPUs 24-31",
		"  or type another count and press Enter: ",
	}
	if got := lines(); !slices.Equal(got, want) {
		t.Errorf("ShareLines() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	press("q")
	wantLines("after q, which is no key of the window", "* t  24 threads, CPUs 8-31")
	press("t")
	// A terminal sends Alt with a key as Escape and the key at once.
	press("\x1bh\x1b5")
	wantLines("after Alt with h and with 5", "* t  24 threads, CPUs 8-31", "  or type another count and press Enter: ")

	report("game.exe", "16-31")
	wantLines("while a listed program runs", "The farm's count: 24 threads, CPUs 8-31, of the machine's 32.",
		"Gaming mode has lowered it to 16 threads, CPUs 16-31, since game.exe runs.",
		"Now on Windows: 16 threads, CPUs 16-31; CPUs 0-15 are left to everything else.")

	// An arrow key and a Delete key choose and type nothing.
	press("\x1b[A\x1b[3~")
	wantLines("after an arrow key and a Delete key", "  or type another count and press Enter: ")
	// Escape pressed alone drops the 7, and the key pressed after it counts.
	press("7\x1b")
	now = now.Add(time.Second)
	// A corrected digit chooses nothing by itself.
	press("19\x7f1\r")
	wantLines("after a typed count that splits a core", "The farm's count: 10 threads, CPUs 22-31, of the machine's 32.",
		"Gaming mode's CPUs wait: the count was chosen while game.exe runs, and stands until it ends.",
		"a count of 11 would split a core, so the farm's count is 10")

	now = now.Add(4 * time.Minute)
	wantLines("once the host's script fell silent",
		"Now on Windows: cannot be read: the farm's script on Windows last said so at 20:00:10.")

	// A gap in the reports and a feed that starts anew keep the choice, until the program itself starts anew.
	reportRunning := func(seconds int) {
		t.Helper()
		running, err := peerengine.ParseGamingReport(fmt.Appendf(nil, `{"program":"game.exe","held":"22-31","age":%d}`, seconds))
		mustDo(t, err)
		_, err = peerengine.ReportGaming(dirs, running, now, false)
		mustDo(t, err)
	}
	report("", "22-31")
	reportRunning(3600)
	wantLines("once the feed reports the program again",
		"Gaming mode's CPUs wait: the count was chosen while game.exe runs, and stands until it ends.")
	reportRunning(60)
	wantLines("once the program started anew", "Gaming mode is on, since game.exe runs, and leaves the count as it is.")
	// A count chosen before the list changed does not stand over what the list now names.
	set(peerengine.GamingChange{Programs: &programs})
	reportRunning(3600)
	wantLines("after the list changed", "Gaming mode is on, since game.exe runs, and leaves the count as it is.")

	mustDo(t, os.RemoveAll(slice))
	wantLines("while the farm user runs nothing", "Now in Linux: cannot be read: the farm user runs no process now.")
}

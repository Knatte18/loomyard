// farmdata_integration_linux_test.go covers a tier that reads files outside the worktree, run on a real farm.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// farmDataTier is the number of the tier declareFarmDataTier declares.
const farmDataTier = "8"

// declareFarmDataTier declares a tier over the package data that lists ~/share/recordings as its data directory.
// It commits the hub's config, so no `lym` process may be running in the hub.
func (r *farmRig) declareFarmDataTier(t *testing.T) {
	t.Helper()
	r.declareTier(t, "tier"+farmDataTier,
		`command: "go test -count=1 -json {targets}", all_targets: ./data, farm_data: ["~/share/recordings"]`)
	commitHubConfig(t, r.hub)
}

// commitHubConfig commits the config of the hub h as its files stand.
func commitHubConfig(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	board := fabricengine.ConfigDirs(h.Location).Board
	gitkit.Git(t, board, "add", "-A", "_lym/config")
	gitkit.Git(t, board, "commit", "-m", "list the recordings")
}

func TestReadFarmDataTakesTheListOfTheCommittedConfigAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// The directory is missing, so a read that gets past the config fails on it.
	entries := []string{"~/lym-test-absent/recordings"}
	hub := newShortHub(t)
	setGateKey(t, hub, configengine.LayerDefault, "tiers.tier0",
		`{command: "go test {targets}", all_targets: ./..., timeout_min: 5, counter: go-json, farm_data: ["`+entries[0]+`"]}`)
	read := func() string {
		t.Helper()
		data, err := readFarmData(hub.Location, "tier0", entries)
		if err == nil {
			t.Fatalf("readFarmData() = %+v; want an error", data)
		}
		return err.Error()
	}

	if got := read(); !strings.Contains(got, "way forward: commit the hub's gate config") {
		t.Errorf("readFarmData() of an uncommitted list = %q; want the way forward to commit it", got)
	}
	commitHubConfig(t, hub)
	if got := read(); !strings.Contains(got, `the directory "`+entries[0]+`" cannot be sent`) {
		t.Errorf("readFarmData() of a committed list = %q; want it to reach the missing directory", got)
	}
}

// getTheDataDirectoryItLists runs the tier of declareFarmDataTier on the rig's live farm, with a home of its own.
// It checks what each run finds below its home and what it is sent, and that a missing directory refuses the run.
func getTheDataDirectoryItLists(t *testing.T, rig *farmRig) {
	t.Helper()
	home := t.TempDir()
	recordings := filepath.Join(home, "share", "recordings")
	record := func(name, content string) {
		t.Helper()
		path := filepath.Join(recordings, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	record("a.txt", "first")
	record("sub/b.txt", "second")
	record(".env", "DB_PASSWORD=made-up")
	found := filepath.Join(rig.newMarks(t), "found")
	// The run rewrites what it read, which neither the farm's next run nor this machine may see.
	rig.write(t, "data/data_test.go", fmt.Sprintf(`package data

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadsTheRecordings(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, name := range []string{"a.txt", "sub/b.txt"} {
		path := filepath.Join(home, "share", "recordings", name)
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, string(content))
		if err := os.WriteFile(path, []byte("rewritten"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "share", "recordings", ".env")); err == nil {
		t.Error(".env is there; want the file with a secret's name left on the caller's machine")
	}
	if err := os.WriteFile(%q, []byte(strings.Join(found, " ")), 0o644); err != nil {
		t.Fatal(err)
	}
}
`, found))
	call := func() (string, int) {
		t.Helper()
		rig.awaitIdleFarm(t)
		out, code, err := rig.gate(callEnv("HOME="+home), "--tier", farmDataTier, "--no-carry")
		if err != nil {
			t.Fatalf("gate test --tier %s = %v, %s", farmDataTier, err, out)
		}
		return out, code
	}

	if err := os.Rename(recordings, recordings+".away"); err != nil {
		t.Fatal(err)
	}
	refusal, code := call()
	for _, want := range []string{"~/share/recordings", "gate.tiers.tier" + farmDataTier + ".farm_data", "way forward"} {
		if code == 0 || !strings.Contains(refusal, want) {
			t.Errorf("gate test with the directory missing = exit %d, %s; want a refusal holding %q", code, refusal, want)
		}
	}
	if _, err := os.Stat(found); err == nil {
		t.Error("the tier's test ran with the directory missing; want no command run")
	}
	if err := os.Rename(recordings+".away", recordings); err != nil {
		t.Fatal(err)
	}

	runs := []struct {
		name string
		// a is what a.txt holds as the run is sent.
		a    string
		sent []string
	}{
		{"the first run", "first", []string{"~/share/recordings/a.txt", "~/share/recordings/sub/b.txt"}},
		{"a second run, after the first rewrote its files", "first", nil},
		{"a run after a file changed", "changed", []string{"~/share/recordings/a.txt"}},
	}
	for _, run := range runs {
		record("a.txt", run.a)
		out, code := call()
		if code != 0 {
			t.Fatalf("%s = exit %d, %s; want a pass", run.name, code, out)
		}
		records := rig.records(t)
		last := records[len(records)-1]
		slices.Sort(last.SentData)
		if last.Host != rig.machine || !slices.Equal(last.SentData, run.sent) {
			t.Errorf("%s ran on %q and was sent %q; want a run on %s that is sent %q; the gate call printed:\n%s",
				run.name, last.Host, last.SentData, rig.machine, run.sent, out)
		}
		if got, err := os.ReadFile(found); err != nil || string(got) != run.a+" second" {
			t.Errorf("%s found %q, %v; want %q", run.name, got, err, run.a+" second")
		}
		if !strings.Contains(out, `without "~/share/recordings/.env"`) {
			t.Errorf("%s printed %s; want it to name the file with a secret's name", run.name, out)
		}
		if here, err := os.ReadFile(filepath.Join(recordings, "a.txt")); err != nil || string(here) != run.a {
			t.Errorf("after %s this machine's a.txt = %q, %v; want %q", run.name, here, err, run.a)
		}
	}
}

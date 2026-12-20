// sweep_integration_test.go covers `lym machine name <name>` against real hubs:
// the collision check and the sweep over real Bolts, origin and the working directory's hub.

package machinecli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sweepFixture is two hubs and the deps that reach them.
// Hub a is in the machine record; hub b only holds the working directory.
type sweepFixture struct {
	a, b *hubforge.Hub
	// second is a second clone of hub a, which pushes beams that only origin then holds.
	second *hubforge.Hub
	d      deps
	file   string
	// cwd is a subdirectory of hub b's prime worktree.
	cwd string
}

// openBoard opens the board at boardDir for seeding.
func openBoard(t *testing.T, boardDir string) *boardengine.Board {
	t.Helper()
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: boardDir}, "board")
	if err != nil {
		t.Fatalf("load the board config of %s: %v", boardDir, err)
	}
	cfg.Path = boardDir
	return boardengine.New(cfg)
}

// seedBeams upserts a project entry per slug and records machine as the owner of each as a beam.
func seedBeams(t *testing.T, board *boardengine.Board, boardDir, machine string, slugs ...string) {
	t.Helper()
	for _, slug := range slugs {
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "kind": "project", "title": slug, "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed the entry %s: %v", slug, err)
		}
	}
	if _, err := boardengine.SetOwners(boardDir, boardengine.OwnerRequest{Machine: machine, Slugs: slugs, Beam: true, Takeover: true}); err != nil {
		t.Fatalf("record %s as the owner of %v: %v", machine, slugs, err)
	}
}

// recordPrime records machine as the prime owner of the board at boardDir.
func recordPrime(t *testing.T, boardDir, machine string) {
	t.Helper()
	if _, err := boardengine.SetOwners(boardDir, boardengine.OwnerRequest{Machine: machine, Prime: true, Takeover: true}); err != nil {
		t.Fatalf("record %s as the prime owner of %s: %v", machine, boardDir, err)
	}
}

// newSweepFixture builds the hubs, the registry and the machine file's directory of the sweep flow.
// Hub a holds an open beam, a done beam and a beam owned by far, and the prime.
// All but the far beam are under osl-1046.
// Hub b holds the prime under osl-1046.
// A second clone of hub a pushes a beam under neve to origin only.
func newSweepFixture(t *testing.T) sweepFixture {
	t.Helper()
	boardkit.InstallReplay(t)
	a := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	b := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})

	boardA := openBoard(t, a.BoardDir())
	seedBeams(t, boardA, a.BoardDir(), "osl-1046", "a-open", "a-done")
	seedBeams(t, boardA, a.BoardDir(), "far", "a-far")
	done := boardengine.StatusDone
	if err := boardA.SetStatus("a-done", &done); err != nil {
		t.Fatalf("mark a-done done: %v", err)
	}
	// The prime write is last, so its push carries every earlier commit of hub a to origin before the second clone pushes.
	recordPrime(t, a.BoardDir(), "osl-1046")
	recordPrime(t, b.BoardDir(), "osl-1046")

	second := hubforge.CloneSecond(t, a)
	seedBeams(t, openBoard(t, second.BoardDir()), second.BoardDir(), "neve", "o-neve")

	registryDir := t.TempDir()
	records := hubregistry.Records{StateDir: registryDir}
	entry := hubregistry.Entry{HubPath: a.Path, Shortname: hubforge.TestShortname, RecordedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := records.Record(entry); err != nil {
		t.Fatalf("record hub a in the machine record: %v", err)
	}
	cwd := filepath.Join(b.PrimeWorktree(), "sub")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatalf("make the working directory %s: %v", cwd, err)
	}
	file := filepath.Join(t.TempDir(), "machine.json")
	d := productionDeps()
	d.locate = func() (string, string, bool, error) { return file, file + ".lock", true, nil }
	d.hostName = hostNamed("osl-1046")
	d.hubs = func() ([]string, error) { return liveHubs(registryDir) }
	return sweepFixture{a: a, b: b, second: second, d: d, file: file, cwd: cwd}
}

// TestName_SweepsHubs runs one ordered flow over one fixture:
// a refused collision, a rename, then a forget of the former name.
// Each step starts from what the step before left, so a failed step ends the flow.
func TestName_SweepsHubs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	f := newSweepFixture(t)

	if !t.Run("CollisionWithAnOriginOnlyOwnerIsRefused", func(t *testing.T) {
		code, envelope := runName(t, f.d, f.cwd, "neve")

		message, _ := envelope["error"].(string)
		if code == 0 || !strings.Contains(message, "o-neve") || !strings.Contains(message, `"neve"`) {
			t.Errorf("set exit %d, envelope %v; want a refusal naming o-neve and neve, held only by origin before the verb ran", code, envelope)
		}
		if state := fileState(t, f.file); state != "absent" {
			t.Fatalf("machine file after the refusal = %q; want none written", state)
		}
	}) {
		return
	}

	if !t.Run("RenameSweepsEveryHub", func(t *testing.T) {
		// Pushed after the refusal's pull, so only origin holds this beam when the rename runs.
		seedBeams(t, openBoard(t, f.second.BoardDir()), f.second.BoardDir(), "osl-1046", "o-old")

		code, envelope := runName(t, f.d, f.cwd, "osl46")

		if code != 0 {
			t.Fatalf("set exit %d, envelope %v; want ok", code, envelope)
		}
		if outcomes := hubOutcomes(t, envelope); len(outcomes) != 2 {
			t.Errorf("hub outcomes = %v; want hub a from the record and hub b from the working directory", outcomes)
		}
		ownersA, err := boardengine.ReadOwners(f.a.BoardDir())
		if err != nil {
			t.Fatalf("read hub a's owners: %v", err)
		}
		for slug, want := range map[string]string{"a-open": "osl46", "o-old": "osl46", "a-done": "osl-1046", "a-far": "far", "o-neve": "neve"} {
			if got := ownersA.Entries[slug].Owner; got != want {
				t.Errorf("hub a owner of %s = %q; want %q", slug, got, want)
			}
		}
		if ownersA.Prime != "osl46" {
			t.Errorf("hub a prime owner = %q; want osl46", ownersA.Prime)
		}
		ownersB, err := boardengine.ReadOwners(f.b.BoardDir())
		if err != nil {
			t.Fatalf("read hub b's owners: %v", err)
		}
		if ownersB.Prime != "osl46" {
			t.Errorf("hub b prime owner = %q; want osl46, reached through the working directory's subdirectory", ownersB.Prime)
		}

		// A fresh clone of hub a reads what origin holds.
		originOwners, err := boardengine.ReadOwners(hubforge.CloneSecond(t, f.a).BoardDir())
		if err != nil {
			t.Fatalf("read origin's owners: %v", err)
		}
		registered := false
		for _, entry := range originOwners.Registry {
			registered = registered || entry.Name == "osl46" && slices.Equal(entry.Former, []string{"osl-1046"})
		}
		if !registered {
			t.Errorf("origin's registry = %+v; want this machine's entry as osl46 with osl-1046 among its former names", originOwners.Registry)
		}
	}) {
		return
	}

	t.Run("ForgetFormerListsTheBeamsStillRecordedUnderTheDroppedName", func(t *testing.T) {
		seedBeams(t, openBoard(t, f.a.BoardDir()), f.a.BoardDir(), "osl-1046", "late")

		code, envelope := runName(t, f.d, f.cwd, "--forget-former", "osl-1046")

		if code != 0 {
			t.Fatalf("forget exit %d, envelope %v; want ok", code, envelope)
		}
		listed := false
		references, _ := machineOf(t, envelope)["references"].([]any)
		for _, raw := range references {
			reference := raw.(map[string]any)
			wayForward, _ := reference["way_forward"].(string)
			listed = listed || reference["entry"] == "late" && reference["subject"] == "late" && strings.Contains(wayForward, "lym adopt late")
		}
		if !listed {
			t.Errorf("machine.references = %v; want the beam late listed with lym adopt late", references)
		}
		ownersA, err := boardengine.ReadOwners(f.a.BoardDir())
		if err != nil {
			t.Fatalf("read hub a's owners: %v", err)
		}
		for _, entry := range ownersA.Registry {
			if slices.Contains(entry.Former, "osl-1046") {
				t.Errorf("hub a's registry = %+v; want osl-1046 gone from every entry's former names", ownersA.Registry)
			}
		}
	})
}

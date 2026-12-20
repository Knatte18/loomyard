// hubtemplates_integration_test.go holds the real-hub rig the package's tests share.
// It builds the hub templates and runs the in-process creel daemon and the prime orch.
// It also reads posted mail and writes a hub's files.
// Each template is built once per test binary, so a test that copies one starts with its pairs made.

package beamcli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
)

// beamHub is the prime-anchored hub with the unpushed beam "b".
var beamHub = hubforge.Registration{
	Key:  "beamcli-beam",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	},
}

// taskHub is the prime-anchored hub with the pushed task pair "task1".
var taskHub = hubforge.Registration{
	Key:  "beamcli-task",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"task1"}},
}

// startCreelDaemon runs creel's daemon in process for the hub over a fake delivery.
// The delivery holds receiver as a live strand.
// A client built over the hub then connects to it and spawns no daemon of its own.
func startCreelDaemon(t *testing.T, h *hubforge.Hub, receiver string) {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v; want nil", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v; want nil", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v; want nil", err)
	}
	delivery := creelfake.NewDelivery()
	delivery.SetStrands(creelfake.LiveStrand(receiver))
	epoch := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the creel daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the creel daemon did not listen")
	}
}

// rootHoldJSON returns the `holds` member of a board.json holding one adopt hold of machine over the root subject.
// It ends with a comma, so it sits before the next member.
func rootHoldJSON(machine string) string {
	return `"holds":[{"kind":"adopt","machine":"` + machine + `","at":"2026-11-17T09:00:00Z","subjects":[{"subject":"root"}]}],`
}

// writeBoardFile writes content as the hub's board.json, past the board's own writers.
func writeBoardFile(t *testing.T, h *hubforge.Hub, content string) {
	t.Helper()
	writeTextFile(t, filepath.Join(h.BoardDir(), "board.json"), content)
}

// setConfigHome sets the variables the user config directory resolves from, bar HOME, to dir.
func setConfigHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
}

// landingHub returns a hubforge hub holding the beam b, owned by this machine, whose pawl run waits at Beam-Await.
// It also returns the seam set of b's dobby over that hub.
func landingHub(t *testing.T) (*hubforge.Hub, dobbyengine.Deps) {
	t.Helper()
	h := hubforge.CopyRegistered(t, &beamHub)
	boardkit.InstallReplay(t)

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	if _, err := boardengine.New(cfg).UpsertTask(map[string]any{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed the board entry b: %v", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true}); err != nil {
		t.Fatalf("flag b as a beam: %v", err)
	}

	beam, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(h.Location, "b"))
	if err != nil {
		t.Fatalf("resolve the beam worktree: %v", err)
	}
	if err := shedrun.WriteSeed(beam, shedrun.SelfRunID, shedrun.Seed{Recipe: "pawl", Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the pawl run's seed: %v", err)
	}
	lockPath := shedrun.StatusLock(beam, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the status lock directory: %v", err)
	}
	waiting := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: pawlengine.NameBeamAwait}
	if err := state.WriteJSON(shedrun.StatusFile(beam, shedrun.SelfRunID), lockPath, waiting); err != nil {
		t.Fatalf("write the pawl run's status: %v", err)
	}

	geom, err := hubgeom.DobbyGeometry(h.Location, "b")
	if err != nil {
		t.Fatalf("DobbyGeometry(b) = %v; want nil", err)
	}
	deps, err := hubDobbyDeps(h.Location, geom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(b) = %v; want nil", err)
	}
	return h, deps
}

// refusalPrefix opens the dobby's mail telling its orch of run task1's refused value.
// The rest names the setting file's path, so the mail is matched by its opening alone.
const refusalPrefix = "the beam.autonomy of run task1 is refused, so its notices carry autonomy: halts"

// relayMailPrefix opens a run relay's mail about a line.
// The line's kind and slug follow, then a colon and the path of the forward file that holds the line.
const relayMailPrefix = "[relay] "

// postedMail is a mail the creel log shows posted, by its sender and subject.
type postedMail struct{ from, subject string }

// journaledPost is a posted record of creel's journal, which carries the tags the log leaves out.
type journaledPost struct{ Event, Body, Topic, Run string }

// startPrimeOrch makes the prime's orch of hub h a live strand on an in-process creel daemon.
// It returns the hub's shortname.
func startPrimeOrch(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	prime := h.Location
	slack, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		t.Fatalf("SlackGeometry = %v; want nil", err)
	}
	receiver := slack.Shortname + ":orch-held"
	if err := orchengine.SaveState(orchcli.PrimePaths(prime), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatalf("orchengine.SaveState() = %v; want nil", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	if err := reedengine.SaveState(filepath.Join(prime.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState() = %v; want nil", err)
	}
	startCreelDaemon(t, h, receiver)
	return slack.Shortname
}

// writeAutonomy sets value as the beam.autonomy of the run whose code worktree is task.
func writeAutonomy(t *testing.T, task *lymcwd.Location, value string) {
	t.Helper()
	path := configengine.ConfigFile(task.AnchorPath(), "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("autonomy: "+value+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// postedMails returns the mails the creel log of the hub of prime shows posted, in order.
// A refusal mail's subject is cut to refusalPrefix, and a run relay's to its kind and slug.
// A mail that was superseded fails the test, since every mail here must stand unread.
func postedMails(t *testing.T, prime *lymcwd.Location) []postedMail {
	t.Helper()
	reader, err := creelcli.NewProgramClient(prime, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient(CHECK) = %v; want nil", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log() = %v; want nil", err)
	}
	var got []postedMail
	for _, entry := range entries {
		if entry.Event == "posted" {
			subject := entry.Subject
			if strings.HasPrefix(subject, refusalPrefix) {
				subject = refusalPrefix
			}
			if strings.HasPrefix(subject, relayMailPrefix) {
				subject = subject[:strings.Index(subject, ":")+1]
			}
			got = append(got, postedMail{entry.From, subject})
		}
		if entry.Event == "undelivered" && entry.Reason == creelengine.SupersededReason {
			t.Errorf("message %d was superseded; want every mail standing unread", entry.ID)
		}
	}
	return got
}

// journaledPosts returns the posted records of the creel journal of the hub of prime, in order.
// The log shows no tags, so a test that checks them reads the journal.
func journaledPosts(t *testing.T, prime *lymcwd.Location) []journaledPost {
	t.Helper()
	creel, err := hubgeom.CreelGeometry(prime.HubPath, t.TempDir())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v; want nil", err)
	}
	days, err := filepath.Glob(filepath.Join(creel.JournalDir, "*"))
	if err != nil {
		t.Fatalf("Glob(%q) = %v; want nil", creel.JournalDir, err)
	}
	var posts []journaledPost
	for _, day := range days {
		data, err := os.ReadFile(day)
		if err != nil {
			t.Fatalf("ReadFile(%q) = %v; want nil", day, err)
		}
		for line := range strings.Lines(string(data)) {
			var record journaledPost
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("Unmarshal(%q) = %v; want nil", line, err)
			}
			if record.Event == "posted" {
				posts = append(posts, record)
			}
		}
	}
	return posts
}

// postedNotice is one call of the notify seam.
type postedNotice struct {
	worktree, slug, program, line string
}

// readHubWorkspace regenerates the hub workspace file and returns its content.
func readHubWorkspace(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	path, err := fabricengine.RegenerateHubWorkspace(fabricengine.NewMutations(h.Path), h.Location)
	if err != nil {
		t.Fatalf("RegenerateHubWorkspace() error = %v; want nil", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the hub workspace file: %v", err)
	}
	return string(content)
}

// archiveOwnerTagsOnCodeOrigin lists the owner archive tags on the hub's code origin, sorted.
func archiveOwnerTagsOnCodeOrigin(t *testing.T, h *hubforge.Hub) []string {
	t.Helper()

	out := gitkit.Git(t, h.CodeBare, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+"*")
	if out == "" {
		return nil
	}
	tags := strings.Fields(out)
	slices.Sort(tags)
	return tags
}

// commitAnchorMarker commits a .lym-anchor holding anchor, in the pair's records worktree.
// It also commits an empty file under the anchor directory unless anchor starts with `..`.
func commitAnchorMarker(t *testing.T, h *hubforge.Hub, slug, anchor string) {
	t.Helper()

	root := h.PairRecordsSibling(slug)
	if err := os.WriteFile(filepath.Join(root, lymcwd.AnchorFileName), []byte(anchor+"\n"), 0o644); err != nil {
		t.Fatalf("write the marker of %s: %v", slug, err)
	}
	if !strings.HasPrefix(anchor, "..") {
		moved := filepath.Join(root, anchor)
		if err := os.MkdirAll(moved, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", moved, err)
		}
		if err := os.WriteFile(filepath.Join(moved, ".keep"), nil, 0o644); err != nil {
			t.Fatalf("write the placeholder of %s: %v", slug, err)
		}
	}
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-m", "anchor "+slug+" at "+anchor)
}

// seedBattenRun gives slug a batten seed and status under the prime, so a pass reads it as a run of the prime's.
func seedBattenRun(t *testing.T, prime *lymcwd.Location, slug string) {
	t.Helper()

	for path, content := range map[string]string{
		shedrun.SeedFile(prime, slug):   `{"recipe":"batten","driver":"go"}`,
		shedrun.StatusFile(prime, slug): `{}`,
	} {
		writeTextFile(t, path, content)
	}
}

// writeTextFile writes content at path, making the directories above it.
func writeTextFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// dobbyRunFixture is one run of the shared hub: its batten status, and whether it has a pair of its own.
type dobbyRunFixture struct {
	status string
	pair   bool
}

// hubgeom_test.go tests ReedGeometry and BurlerGeometry, guarding the anchor path and worktree root against a swap.
// A swap goes uncaught where the two coincide, so each fixture keeps hub, worktree root and anchor path apart.
// RepoName also differs from every basename, so a field mix-up surfaces instead of passing silently.

package hubgeom

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReedGeometry pins every ReedGeometry field against a fixture whose hub, worktree root and anchor path differ.
// The prime gets no slug, and a task worktree gets its own name as the slug.
//
//testtiming:keep pins the field-by-field geometry of a prime and of an anchored task worktree, which the integration tests covering its blocks only see through a real hub
func TestReedGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		anchorRel string
		isPrime   bool
		wantSlug  string
	}{
		{"subpath-anchored fixture", filepath.Join("sub", "dir"), false, "some-worktree"},
		{"unanchored fixture", ".", false, "some-worktree"},
		{"prime fixture", ".", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			hub := filepath.Join(root, "some-hub-LYMHUB")
			worktreeName := "some-worktree"
			worktreeRoot := filepath.Join(hub, worktreeName)
			anchorPath := filepath.Join(worktreeRoot, tt.anchorRel)

			l := &lymcwd.Location{
				RepoName:     "distinct-repo-name",
				HubPath:      hub,
				WorktreeName: worktreeName,
				AnchorRel:    tt.anchorRel,
			}

			got := reedGeometry(l, tt.isPrime)

			if got.SpawnOrder == nil {
				t.Error("ReedGeometry(l).SpawnOrder = nil, want the hub's spawn-order teller")
			}

			if got.NameSlug != tt.wantSlug {
				t.Errorf("ReedGeometry(l).NameSlug = %q; want %q", got.NameSlug, tt.wantSlug)
			}

			if want := reedengine.ServerName(hub); got.SocketKey != want {
				t.Errorf("ReedGeometry(l).SocketKey = %q; want %q (ServerName(hub))", got.SocketKey, want)
			}
			if want := reedengine.SessionName(worktreeRoot); got.SessionName != want {
				t.Errorf("ReedGeometry(l).SessionName = %q; want %q (SessionName(worktreeRoot))", got.SessionName, want)
			}
			if got.AnchorPath != anchorPath {
				t.Errorf("ReedGeometry(l).AnchorPath = %q; want %q", got.AnchorPath, anchorPath)
			}
			if got.PaneCwd != l.AnchorPath() {
				t.Errorf("ReedGeometry(l).PaneCwd = %q; want %q (l.AnchorPath())", got.PaneCwd, l.AnchorPath())
			}
			if tt.anchorRel != "." && got.PaneCwd == worktreeRoot {
				// Only a subpath-anchored fixture catches a change that points the spawn sites at WorktreeRoot:
				// the two coincide only when AnchorRel is ".".
				t.Errorf("ReedGeometry(l).PaneCwd = %q; want != WorktreeRoot %q", got.PaneCwd, worktreeRoot)
			}
			if got.WorktreeRoot != worktreeRoot {
				t.Errorf("ReedGeometry(l).WorktreeRoot = %q; want %q", got.WorktreeRoot, worktreeRoot)
			}
			if want := fabriclayout.HubLogsDir(hub); got.LogsDir != want {
				t.Errorf("ReedGeometry(l).LogsDir = %q; want %q", got.LogsDir, want)
			}
			if want := filepath.Join(fabriclayout.HubScratchDir(hub), reedengine.DiscoverSignalFileName); got.DiscoverSignalPath != want {
				t.Errorf("ReedGeometry(l).DiscoverSignalPath = %q; want %q", got.DiscoverSignalPath, want)
			}
			if got.WorktreeName != l.WorktreeName {
				t.Errorf("ReedGeometry(l).WorktreeName = %q; want %q", got.WorktreeName, l.WorktreeName)
			}
			if got.HubPath != hub {
				t.Errorf("ReedGeometry(l).HubPath = %q; want %q", got.HubPath, hub)
			}

			pause := PauseGeometryAs(l, tt.isPrime)
			if got.PauseRecordPath != pause.RecordPath {
				t.Errorf("ReedGeometry(l).PauseRecordPath = %q; want %q (the pause geometry's record path)", got.PauseRecordPath, pause.RecordPath)
			}
			if want := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.PauseDirName, pauserecord.RecordFileName); pause.RecordPath != want {
				t.Errorf("PauseGeometryAs(l).RecordPath = %q; want %q", pause.RecordPath, want)
			}
			if pause.Slug != tt.wantSlug {
				t.Errorf("PauseGeometryAs(l).Slug = %q; want %q", pause.Slug, tt.wantSlug)
			}

			if got.Buttons == nil {
				t.Fatal("ReedGeometry(l).Buttons = nil, want the button-context teller")
			}
			buttons, err := got.Buttons()
			if err != nil {
				t.Fatalf("ReedGeometry(l).Buttons() error = %v; want nil", err)
			}
			wantPlace := reedengine.ButtonPlaceTask
			if tt.isPrime {
				wantPlace = reedengine.ButtonPlacePrime
			}
			if buttons.Place != wantPlace {
				t.Errorf("Buttons().Place = %q; want %q", buttons.Place, wantPlace)
			}
			// Buttons().Worktree is the anchor path, not the worktree root; only a subpath-anchored fixture tells them apart.
			if buttons.Worktree != anchorPath {
				t.Errorf("Buttons().Worktree = %q; want %q (the anchor path)", buttons.Worktree, anchorPath)
			}
			if buttons.Slug != worktreeName {
				t.Errorf("Buttons().Slug = %q; want %q", buttons.Slug, worktreeName)
			}
			if want := reedengine.SessionName(worktreeRoot); buttons.Session != want {
				t.Errorf("Buttons().Session = %q; want %q", buttons.Session, want)
			}
			if tt.isPrime {
				beam, err := buttons.Beam()
				if err != nil || beam.Anchor != anchorPath {
					t.Errorf("Buttons().Beam() = %+v, %v; want the anchor path %q with no error", beam, err, anchorPath)
				}
			}
		})
	}
}

// TestReedGeometry_ButtonContext pins how the button-context teller reads the place and the machine's buttons.
// The place comes from the pair's origin record and its board entry, and the buttons come from the desktop machine layer.
func TestReedGeometry_ButtonContext(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// boardWith returns a board file holding the one entry of the given slug with the given kind and beam flag.
	boardWith := func(slug, kind string, beam bool) string {
		return fmt.Sprintf(`{"version":1,"entries":[{"id":0,"slug":%q,"title":"Child","kind":%q,"labels":["bug"],"beam":%t}]}`, slug, kind, beam)
	}
	tests := []struct {
		name      string
		record    string
		board     string
		wantPlace reedengine.ButtonPlace
		wantErr   bool
	}{
		{"BeamMarkReadsBeam", `{"parent_branch":"main","beam":true}`, "", reedengine.ButtonPlaceBeam, false},
		{"NoBeamMarkReadsTask", `{"parent_branch":"main"}`, "", reedengine.ButtonPlaceTask, false},
		{"BoardBeamFlagReadsBeamBeforeTheMark", `{"parent_branch":"main"}`, boardWith("child-task", "project", true), reedengine.ButtonPlaceBeam, false},
		{"BoardProjectWithoutBeamFlagReadsTask", `{"parent_branch":"main"}`, boardWith("child-task", "project", false), reedengine.ButtonPlaceTask, false},
		// Only a hand-edited board holds a beam flag on a non-project entry; the row pins the kind check against it.
		{"BoardNonProjectWithBeamFlagReadsTask", `{"parent_branch":"main"}`, boardWith("child-task", "task", true), reedengine.ButtonPlaceTask, false},
		{"BoardBeamOfAnotherSlugReadsTask", `{"parent_branch":"main"}`, boardWith("other-beam", "project", true), reedengine.ButtonPlaceTask, false},
		{"UnparseableRecordIsAnError", `{`, "", "", true},
		{"UnparseableBoardIsAnError", `{"parent_branch":"main"}`, `{`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := hubWithOrigin(t, tt.record)
			if tt.board != "" {
				writeFile(t, filepath.Join(fabriclayout.BoardDir(l.HubPath), "board.json"), tt.board)
			}

			buttons, err := reedGeometry(l, false).Buttons()
			if tt.wantErr {
				if err == nil {
					t.Fatal("Buttons() error = nil; want the read error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Buttons() error = %v; want nil", err)
			}
			if buttons.Place != tt.wantPlace {
				t.Errorf("Buttons().Place = %q; want %q", buttons.Place, tt.wantPlace)
			}
		})
	}

	// writeMachineButtons gives l's hub a Bolt checkout whose desktop machine layer holds contents.
	// It also gives l's anchor a _lym directory.
	writeMachineButtons := func(t *testing.T, contents string) *lymcwd.Location {
		t.Helper()
		l := hubWithOrigin(t, `{"parent_branch":"main"}`)
		bolt := fabriclayout.BoltDir(l.HubPath)
		for _, dir := range []string{configengine.ScratchDir(bolt), filepath.Join(l.AnchorPath(), lymdirs.LymDirName)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
			}
		}
		if err := os.WriteFile(configengine.MachineFile(bolt, "desktop"), []byte(contents), 0o644); err != nil {
			t.Fatalf("write machine file: %v", err)
		}
		return l
	}

	t.Run("MachineButtonsAreTold", func(t *testing.T) {
		t.Parallel()
		l := writeMachineButtons(t, "buttons: {task: [{label: x, run: y}]}\n")

		buttons, err := reedGeometry(l, false).Buttons()
		if err != nil {
			t.Fatalf("Buttons() error = %v; want nil", err)
		}
		var task struct {
			Task []struct {
				Label string `yaml:"label"`
				Run   string `yaml:"run"`
			} `yaml:"task"`
		}
		if err := buttons.MachineButtons.Decode(&task); err != nil {
			t.Fatalf("decode MachineButtons = %v; want nil", err)
		}
		if len(task.Task) != 1 || task.Task[0].Label != "x" || task.Task[0].Run != "y" {
			t.Errorf("MachineButtons task = %+v; want the one entry x/y", task.Task)
		}
	})

	// This subtest reads the process-global logger output, so it does not run in parallel.
	t.Run("RefusedMachineLayerLeavesTheNodeZeroAndLogsAWarn", func(t *testing.T) {
		logs := logcapture.CaptureVerbose(t)
		l := writeMachineButtons(t, "buttons: {task: {}}\n")

		buttons, err := reedGeometry(l, false).Buttons()
		if err != nil {
			t.Fatalf("Buttons() error = %v; want nil", err)
		}
		if buttons.MachineButtons.Kind != 0 {
			t.Errorf("MachineButtons kind = %d; want the zero node", buttons.MachineButtons.Kind)
		}
		if buttons.Place != reedengine.ButtonPlaceTask {
			t.Errorf("Buttons().Place = %q; want %q, intact", buttons.Place, reedengine.ButtonPlaceTask)
		}
		if !strings.Contains(logs.String(), "desktop config") {
			t.Errorf("log = %q; want a Warn naming the desktop config", logs.String())
		}
	})
}

// TestBurlerGeometry pins BurlerGeometry's roots against a subpath-anchored fixture.
// The fixture's hub, worktree root and anchor path are all distinct.
//
//testtiming:keep pins that WorktreeRoot is the anchor path while RepoRoot stays the worktree path, which the origin-record test covering its blocks never reads
func TestBurlerGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	hub := filepath.Join(root, "some-hub-LYMHUB")
	worktreeName := "some-worktree"
	worktreeRoot := filepath.Join(hub, worktreeName)
	anchorRel := filepath.Join("sub", "dir")
	anchorPath := filepath.Join(worktreeRoot, anchorRel)

	l := &lymcwd.Location{
		RepoName:     "distinct-repo-name",
		HubPath:      hub,
		WorktreeName: worktreeName,
		AnchorRel:    anchorRel,
	}

	boardDir := fabriclayout.BoardDir(hub)
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatalf("MkdirAll board: %v", err)
	}
	if err := os.WriteFile(filepath.Join(boardDir, fabriclayout.ShortnameFileName), []byte("tst\n"), 0o644); err != nil {
		t.Fatalf("write shortname: %v", err)
	}

	var got burlerengine.Geometry = burlerGeometry(l, false)

	if got.Shortname != "tst" || got.Slug != worktreeName {
		t.Errorf("burlerGeometry(l, false) Shortname/Slug = %q/%q; want the recorded shortname and the worktree name, %q/%q", got.Shortname, got.Slug, "tst", worktreeName)
	}
	if prime := burlerGeometry(l, true); prime.Shortname != "tst" || prime.Slug != "" {
		t.Errorf("burlerGeometry(l, true) Shortname/Slug = %q/%q; want the recorded shortname and no slug", prime.Shortname, prime.Slug)
	}

	if got.WorktreeRoot != anchorPath {
		t.Errorf("BurlerGeometry(l).WorktreeRoot = %q; want %q (anchorPath)", got.WorktreeRoot, anchorPath)
	}
	if got.AnchorPath != anchorPath {
		t.Errorf("BurlerGeometry(l).AnchorPath = %q; want %q", got.AnchorPath, anchorPath)
	}
	if got.RepoRoot != worktreeRoot {
		t.Errorf("BurlerGeometry(l).RepoRoot = %q; want %q (l.WorktreePath(), not the anchor path)", got.RepoRoot, worktreeRoot)
	}
	if want := fabriclayout.SpecsDir(hub); got.SpecsDir != want {
		t.Errorf("BurlerGeometry(l).SpecsDir = %q; want %q", got.SpecsDir, want)
	}
	if got.WorktreeRoot == worktreeRoot {
		// Only a subpath-anchored fixture catches a change that repoints the WorktreeRoot fill at l.WorktreePath():
		// the two coincide only when AnchorRel is ".".
		t.Errorf("BurlerGeometry(l).WorktreeRoot = %q; want != WorktreeRoot %q", got.WorktreeRoot, worktreeRoot)
	}
}

// TestBurlerGeometry_ParentNameFromOriginRecord pins ParentName to the parent named by the worktree's origin record.
// ParentName is empty when the record names no parent worktree.
//
//testtiming:keep pins ParentName from a hand-written origin record, which the roots test covering its blocks never builds
func TestBurlerGeometry_ParentNameFromOriginRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	l := hubWithOrigin(t, `{"parent_branch":"main","parent_worktree":"gone-task"}`)
	if got, want := burlerGeometry(l, false).ParentName, "tst:gone-task:orch"; got != want {
		t.Errorf("BurlerGeometry(l).ParentName = %q; want %q", got, want)
	}

	l = hubWithOrigin(t, `{"parent_branch":"main"}`)
	if got := burlerGeometry(l, false).ParentName; got != "" {
		t.Errorf("BurlerGeometry(l).ParentName without a parent worktree = %q; want empty", got)
	}
}

// TestIsPrimeWorktree pins the rule that tells the prime worktree from a task worktree by its .git entry.
// A .git directory, or a gitdir file pointing straight at a git directory, is the main worktree.
// A gitdir file pointing into worktrees/ is a linked one, and anything else is an error.
func TestIsPrimeWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		setup     func(t *testing.T, root string)
		wantPrime bool
		wantErr   bool
	}{
		{"git directory is the prime", func(t *testing.T, root string) {
			mkdir(t, filepath.Join(root, ".git"))
		}, true, false},
		{"gitdir file into worktrees is a task worktree", func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, ".git"), "gitdir: /hub/prime/.git/worktrees/some-task\n")
		}, false, false},
		{"gitdir file to a separate git directory is the prime", func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, ".git"), "gitdir: /elsewhere/repo.git\n")
		}, true, false},
		{"missing entry is an error", func(t *testing.T, root string) {}, false, true},
		{"file without gitdir is an error", func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, ".git"), "not a pointer\n")
		}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			tt.setup(t, root)

			prime, err := isPrimeWorktree(root)
			if (err != nil) != tt.wantErr {
				t.Fatalf("isPrimeWorktree() error = %v; want error %v", err, tt.wantErr)
			}
			if err == nil && prime != tt.wantPrime {
				t.Errorf("isPrimeWorktree() = %v; want %v", prime, tt.wantPrime)
			}
		})
	}
}

// TestReconcileGeometry verifies a hub with a board-level lym dir yields exactly the board dir and worktree root,
// and a layout without one yields the zero value and false.
func TestReconcileGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		boardLymDir  bool
		wantGeometry bool
	}{
		{"hub with a board lym dir", true, true},
		{"layout without a board lym dir", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hub := filepath.Join(t.TempDir(), "some-hub-LYMHUB")
			l := &lymcwd.Location{HubPath: hub, WorktreeName: "some-worktree", AnchorRel: "."}
			mkdir(t, l.WorktreePath())
			if tt.boardLymDir {
				mkdir(t, filepath.Join(fabriclayout.BoardDir(hub), lymdirs.LymDirName))
			} else {
				mkdir(t, fabriclayout.BoardDir(hub))
			}

			got, ok := ReconcileGeometry(l)

			want := hubreconcile.Geometry{}
			if tt.wantGeometry {
				want = hubreconcile.Geometry{BoardDir: fabriclayout.BoardDir(hub), WorktreePath: l.WorktreePath()}
			}
			if ok != tt.wantGeometry || got != want {
				t.Errorf("ReconcileGeometry() = (%+v, %v); want (%+v, %v)", got, ok, want, tt.wantGeometry)
			}
		})
	}
}

// TestCreelGeometry pins every creel geometry field.
// One hub gives one socket path, and two hubs of one shortname get different ones.
// A hub with no shortname record is refused, naming it.
func TestCreelGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	newHub := func(t *testing.T, name, shortname string) string {
		t.Helper()
		hub := filepath.Join(t.TempDir(), name)
		mkdir(t, fabriclayout.BoardDir(hub))
		if shortname != "" {
			writeFile(t, filepath.Join(fabriclayout.BoardDir(hub), fabriclayout.ShortnameFileName), shortname+"\n")
		}
		return hub
	}
	tempRoot := filepath.Join(t.TempDir(), "root")

	hub := newHub(t, "a-LYMHUB", "abc")
	got, err := CreelGeometry(hub, tempRoot)
	if err != nil {
		t.Fatalf("CreelGeometry(%q) = %v", hub, err)
	}
	stateDir := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.CreelDirName)
	want := creelengine.Geometry{
		HubPath:       hub,
		Shortname:     "abc",
		StateDir:      stateDir,
		JournalDir:    filepath.Join(stateDir, "journal"),
		LockPath:      filepath.Join(stateDir, "daemon.lock"),
		SocketPath:    filepath.Join(tempRoot, "creel", creelengine.SocketDirName("abc", hub), "creel.sock"),
		DaemonLogPath: filepath.Join(stateDir, "daemon.log"),
		FlagDir:       filepath.Join(stateDir, lymdirs.CreelFlagDirName),
	}
	if got != want {
		t.Errorf("CreelGeometry(%q) = %+v; want %+v", hub, got, want)
	}
	// A Claude strand's mail hook tests flags in the directory its engine derives from the board directory alone.
	if hookDir := shuttleengine.CreelFlagDir(fabriclayout.BoardDir(hub)); got.FlagDir != hookDir {
		t.Errorf("CreelGeometry(%q).FlagDir = %q; want the Claude hook's %q", hub, got.FlagDir, hookDir)
	}

	again, err := CreelGeometry(hub, tempRoot)
	if err != nil || again.SocketPath != got.SocketPath {
		t.Errorf("CreelGeometry(%q) again = (%q, %v); want socket %q", hub, again.SocketPath, err, got.SocketPath)
	}

	other := newHub(t, "b-LYMHUB", "abc")
	otherGeometry, err := CreelGeometry(other, tempRoot)
	if err != nil {
		t.Fatalf("CreelGeometry(%q) = %v", other, err)
	}
	if otherGeometry.SocketPath == got.SocketPath || filepath.Dir(otherGeometry.SocketPath) == filepath.Dir(got.SocketPath) {
		t.Errorf("two hubs of one shortname share socket path %q or its directory", got.SocketPath)
	}
	if dirName := filepath.Base(filepath.Dir(got.SocketPath)); !strings.HasPrefix(dirName, "abc-") || len(dirName) != len("abc-")+8 {
		t.Errorf("CreelGeometry(%q) socket directory = %q; want the shortname, a dash and 8 hex digits", hub, dirName)
	}

	bare := newHub(t, "c-LYMHUB", "")
	_, err = CreelGeometry(bare, tempRoot)
	if err == nil || !strings.Contains(err.Error(), fabriclayout.ShortnameFileName) || !strings.Contains(err.Error(), bare) {
		t.Errorf("CreelGeometry(no shortname) error = %v; want one naming %s and the hub", err, fabriclayout.ShortnameFileName)
	}
}

// TestSlackGeometry pins every Slack geometry field.
// The token, socket lock, presence and switch paths lie in the credential directory.
// Every other path lies under the hub's Slack directory.
// A hub with no shortname record is refused.
// An area hub's setup, maps and relay files lie in its area state directory, its forwarding file in the hub,
// and its shortname is the area registry's.
// A machine with no per-user config directory is refused, naming the environment variables that decide it.
// The test redirects the credential directory through t.Setenv, which is process-global state,
// so it does not run in parallel.
func TestSlackGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	credentialRoot := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		t.Setenv(name, credentialRoot)
	}
	t.Setenv("XDG_STATE_HOME", credentialRoot)
	newHub := func(name, shortname string) string {
		hub := filepath.Join(t.TempDir(), name)
		mkdir(t, fabriclayout.BoardDir(hub))
		if shortname != "" {
			writeFile(t, filepath.Join(fabriclayout.BoardDir(hub), fabriclayout.ShortnameFileName), shortname+"\n")
		}
		return hub
	}

	hub := newHub("a-LYMHUB", "abc")
	got, err := SlackGeometry(hub)
	if err != nil {
		t.Fatalf("SlackGeometry(%q) = %v", hub, err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machinename.Name() = %v", err)
	}
	dir := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.SlackDirName)
	want := slackengine.Geometry{
		HubPath:        hub,
		Shortname:      "abc",
		Machine:        machine,
		Dir:            dir,
		TokenPath:      filepath.Join(credentialRoot, "lym", lymdirs.CredentialDirName, slackengine.TokenFileName),
		ChannelMapPath: filepath.Join(dir, slackengine.ChannelMapFileName),
		InboxDir:       filepath.Join(dir, slackengine.InboxDirName),
		SocketLockPath: filepath.Join(credentialRoot, "lym", slackengine.SocketLockFileName),
		SetupPath:      filepath.Join(dir, slackengine.SetupFileName),
		PresencePath:   filepath.Join(credentialRoot, "lym", slackengine.PresenceFileName),
		PeersPath:      filepath.Join(credentialRoot, "lym", slackengine.PeersFileName),
		ForwardingPath: filepath.Join(dir, slackengine.ForwardingFileName),
		OutboxPath:     filepath.Join(dir, slackengine.OutboxFileName),
		RelayStatePath: filepath.Join(dir, slackengine.RelayStateFileName),
		LockPath:       filepath.Join(dir, slackengine.RelayLockFileName),
		LogPath:        filepath.Join(dir, slackengine.RelayLogFileName),
		RunProcDir:     fabriclayout.RunProcDir(hub),
		LymExecutable:  executable,

		BridgeMapPath:     filepath.Join(dir, slackengine.BridgeMapFileName),
		BridgeNoticesPath: filepath.Join(dir, slackengine.BridgeNoticesFileName),
		BridgePostsPath:   filepath.Join(dir, slackengine.BridgePostsFileName),
	}
	if got != want {
		t.Errorf("SlackGeometry(%q) = %+v; want %+v", hub, got, want)
	}

	bare := newHub("b-LYMHUB", "")
	_, wantErr := CreelGeometry(bare, "")
	if _, err := SlackGeometry(bare); err == nil || wantErr == nil || err.Error() != wantErr.Error() {
		t.Errorf("SlackGeometry(no shortname) error = %v; want CreelGeometry's %v", err, wantErr)
	}

	if runtime.GOOS == "linux" {
		areaStateHome := t.TempDir()
		t.Setenv("XDG_STATE_HOME", areaStateHome)
		areaHub := newHub("c-LYMHUB", "abc")
		hubKey := areaengine.HubKey(areaHub)
		configDir, ok, err := standalonestate.AbsoluteUserConfigDir()
		if err != nil || !ok {
			t.Fatalf("AbsoluteUserConfigDir() = %q, %v, %v", configDir, ok, err)
		}
		areaFile := areaengine.AreaFilePath(configDir, hubKey)
		mkdir(t, filepath.Dir(areaFile))
		writeFile(t, areaFile, "")
		switchFile := configengine.ConfigFile(fabriclayout.BoltDir(areaHub), areaengine.ConfigModule)
		mkdir(t, filepath.Dir(switchFile))
		writeFile(t, switchFile, areaengine.EnabledKey+": true\n")
		userStateDir, err := standalonestate.UserStateDir()
		if err != nil {
			t.Fatalf("UserStateDir() = %v", err)
		}
		records, err := hubregistry.Open(userStateDir)
		if err != nil {
			t.Fatalf("hubregistry.Open() = %v", err)
		}
		if err := records.RecordArea(hubregistry.Entry{HubPath: areaHub, Shortname: "xyz"}); err != nil {
			t.Fatalf("RecordArea() = %v", err)
		}
		stateDir := filepath.Join(userStateDir, "area", hubKey)
		setupDir := filepath.Join(stateDir, "slack")
		relayDir := filepath.Join(stateDir, "relay")
		wantArea := want
		wantArea.HubPath, wantArea.AreaHub, wantArea.Shortname = areaHub, true, "xyz"
		wantArea.Dir = relayDir
		wantArea.TokenPath = filepath.Join(areaStateHome, "lym", lymdirs.CredentialDirName, slackengine.TokenFileName)
		wantArea.ForwardingPath = filepath.Join(fabriclayout.HubScratchDir(areaHub), lymdirs.SlackDirName, slackengine.ForwardingFileName)
		wantArea.RunProcDir = fabriclayout.RunProcDir(areaHub)
		wantArea.SetupPath = filepath.Join(setupDir, slackengine.SetupFileName)
		wantArea.ChannelMapPath = filepath.Join(setupDir, slackengine.ChannelMapFileName)
		wantArea.BridgeMapPath = filepath.Join(setupDir, slackengine.BridgeMapFileName)
		wantArea.InboxDir = filepath.Join(relayDir, slackengine.InboxDirName)
		wantArea.OutboxPath = filepath.Join(relayDir, slackengine.OutboxFileName)
		wantArea.RelayStatePath = filepath.Join(relayDir, slackengine.RelayStateFileName)
		wantArea.LockPath = filepath.Join(relayDir, slackengine.RelayLockFileName)
		wantArea.LogPath = filepath.Join(relayDir, slackengine.RelayLogFileName)
		wantArea.BridgeNoticesPath = filepath.Join(relayDir, slackengine.BridgeNoticesFileName)
		wantArea.BridgePostsPath = filepath.Join(relayDir, slackengine.BridgePostsFileName)
		if got, err := SlackGeometry(areaHub); err != nil || got != wantArea {
			t.Errorf("SlackGeometry(area hub) = %+v, %v; want %+v", got, err, wantArea)
		}
	}

	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		t.Setenv(name, "")
	}
	_, err = SlackGeometry(hub)
	if err == nil {
		t.Fatal("SlackGeometry with no per-user config directory = nil error; want a refusal")
	}
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("SlackGeometry with no per-user config directory error = %v; want it to name %s", err, name)
		}
	}
}

// TestSlackMachine pins the machine-wide Slack file paths and the refusal on a machine with no per-user directory.
// The token file lies in lym's credential directory, and the other files in its config directory.
// It sets the environment with t.Setenv, which is process-global state, so it does not run in parallel.
//
//testtiming:keep pins the literal slack-presence.json file name of SlackMachine, which TestSlackGeometry reads only through slackengine.PresenceFileName
func TestSlackMachine(t *testing.T) {
	tiergate.Require(t, 0)
	credentialRoot := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		t.Setenv(name, credentialRoot)
	}
	t.Setenv("XDG_STATE_HOME", credentialRoot)

	got, err := SlackMachine()
	if err != nil {
		t.Fatalf("SlackMachine() = %v", err)
	}
	configDir := filepath.Join(credentialRoot, "lym")
	want := slackengine.MachinePaths{
		TokenPath:      filepath.Join(credentialRoot, "lym", "lym-credentials", "slack.json"),
		SocketLockPath: filepath.Join(configDir, slackengine.SocketLockFileName),
		PresencePath:   filepath.Join(configDir, "slack-presence.json"),
		PeersPath:      filepath.Join(configDir, slackengine.PeersFileName),
	}
	if got != want {
		t.Errorf("SlackMachine() = %+v; want %+v", got, want)
	}

	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		t.Setenv(name, "")
	}
	if _, err := SlackMachine(); err == nil {
		t.Fatal("SlackMachine() with no per-user config directory = nil error; want a refusal")
	} else {
		for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("SlackMachine() with no per-user config directory error = %v; want it to name %s", err, name)
			}
		}
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v", path, err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v", path, err)
	}
}

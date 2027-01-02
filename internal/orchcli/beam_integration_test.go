// beam_integration_test.go drives an orch up and down in a beam over one hub.
// It also covers the refusals of the worktrees and config that run none.
// HubOrchs lists a wired beam and skips a pair not yet wired.

package orchcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The permission-mode row goes last, since it writes orch.yaml into the Bolt checkout, the prime's tracked config.
// The test calls t.Parallel as a whole and no row does, since the rows share the one hub.
func TestOrchInBeam(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "b"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "orch-task")
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	if marked, err := fabricengine.MarkBeam(fabricengine.NewMutations(h.Location.HubPath), h.Location, slug); err != nil || !marked {
		t.Fatalf("MarkBeam(%q) = (%v, %v); want (true, nil)", slug, marked, err)
	}
	primeOrchDir := filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName, orchDirName)

	upAndDown := func(t *testing.T) {
		beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree(%q): %v", slug, err)
		}
		c := &orchCLI{}
		if err := wireCLI(c, beam); err != nil {
			t.Fatalf("wireCLI(beam): %v", err)
		}
		// Every seam that starts a process or reaches reed's tmux server is a fake; the rest stays wired to the hub.
		// The copied hub holds no stencils, so the launch prompt reads a seeded set.
		c.stencilsDir = stencilkit.Seed(t)
		strands := &fakeStrands{}
		creel := &fakeCreel{}
		c.strands = strands
		c.starter = &fakeStarter{guid: "new-guid", sessionID: "minted-id"}
		c.newCreel = func() (orchengine.Creel, error) { return creel, nil }
		c.reedUp = func() error { return nil }
		c.spawnWatcher = func() error { return nil }
		c.executable = func() (string, error) { return "/fixed/lym", nil }
		c.currentBuild = func() (statuspane.BuildIdentity, error) {
			return statuspane.BuildIdentity{Path: "/fixed/lym", Size: 1, ModTime: 2}, nil
		}
		c.startDobby = func() (dobbyengine.StartEntry, error) {
			return dobbyengine.StartEntry{Outcome: dobbyengine.OutcomeStarted}, nil
		}
		c.cfg.RemoteControl = false

		up, err := c.beamUp(BeamUpOptions{})

		if err != nil {
			t.Fatalf("beamUp() error = %v; report = %+v", err, up)
		}
		if up.Worktree != slug || up.Dobby != dobbyengine.OutcomeStarted || up.Action != "relaunched" || up.Strand != "new-guid" || up.PromptSource != orchengine.SourceFresh {
			t.Errorf("beamUp() report = %+v; want %q relaunched fresh as new-guid with its dobby started", up, slug)
		}
		geom, err := hubgeom.ReedGeometry(beam)
		if err != nil {
			t.Fatalf("ReedGeometry(%q): %v", slug, err)
		}
		orchName := hubforge.TestShortname + ":" + slug + ":orch"
		if got, err := agentname.Format(geom.NameShortname, geom.NameSlug, agentname.RoleOrch); err != nil || got != orchName {
			t.Errorf("orch strand name in the beam = %q, %v; want %q", got, err, orchName)
		}
		// Reed listed no orch strand, so both withdraw rounds address the beam's own fixed name.
		if want := []string{"withdraw:" + orchName, "withdraw:" + orchName, "release:" + orchName}; !slices.Equal(creel.calls, want) {
			t.Errorf("creel calls = %v; want %v", creel.calls, want)
		}
		stateDir := filepath.Join(beam.AnchorPath(), lymdirs.DotLymDirName, orchDirName)
		if c.paths.Dir != stateDir {
			t.Errorf("orch dir of the beam = %q; want %q", c.paths.Dir, stateDir)
		}
		st, err := orchengine.LoadState(orchPaths(beam))
		if err != nil {
			t.Fatalf("LoadState(beam): %v", err)
		}
		if st.Strand != "new-guid" || st.SessionID != "minted-id" || st.Phase != orchengine.PhaseIdle {
			t.Errorf("saved state = %+v; want idle on new-guid with session minted-id", st)
		}
		orchs, err := HubOrchs(h.Location)
		if err != nil {
			t.Fatalf("HubOrchs() error = %v", err)
		}
		var listed []string
		for _, orch := range orchs {
			listed = append(listed, orch.WorktreeName)
		}
		if want := []string{h.Location.WorktreeName, slug}; !slices.Equal(listed, want) {
			t.Errorf("HubOrchs() = %v; want %v", listed, want)
		}

		strands.strands = []reedengine.StrandStatus{{GUID: "new-guid", Name: orchName, Live: true}}
		down, err := c.beamDown()

		if want := (BeamDownReport{Worktree: slug, OrchRemoved: true, Strand: "new-guid"}); err != nil || down != want {
			t.Errorf("beamDown() = %+v, %v; want %+v", down, err, want)
		}
		if !slices.Equal(strands.removed, []string{"new-guid"}) {
			t.Errorf("removed strands = %v; want the orch strand", strands.removed)
		}
		if _, err := os.Stat(primeOrchDir); err == nil {
			t.Error(".lym/orch was created under the prime; the beam's orch keeps its own")
		}
	}

	dobbyWatched := func(t *testing.T) {
		beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree(%q): %v", slug, err)
		}
		c := &orchCLI{}
		if err := wireCLI(c, beam); err != nil {
			t.Fatalf("wireCLI(beam): %v", err)
		}

		watch, err := c.ownDobbyWatch()
		if err != nil {
			t.Fatalf("ownDobbyWatch() = _, %v; want the beam's dobby watched", err)
		}
		logPath := filepath.Join(beam.AnchorPath(), lymdirs.DotLymDirName, "beam", dobbyengine.LogFileName)
		if watch.Worktree != slug || watch.LogPath != logPath {
			t.Errorf("watch names %q with log %q; want %q with log %q", watch.Worktree, watch.LogPath, slug, logPath)
		}
		boardPath := filepath.Join(h.BoardDir(), "board.json")
		for _, row := range []struct {
			name, fields string
			wantLive     bool
		}{
			{"waiting on its members", `"status":"running · Beam-Await"`, false},
			{"held by its landing", `"status":"running · Finalize"`, true},
			{"root-driven", `"status":"running · Beam-Await","root_driven":true`, true},
		} {
			board := `{"version":1,"entries":[{"id":1,"slug":"` + slug + `","title":"B","kind":"project","beam":true,` + row.fields + `}]}`
			if err := os.WriteFile(boardPath, []byte(board), 0o644); err != nil {
				t.Fatalf("write %s: %v", boardPath, err)
			}
			// No dobby runs here, so only a beam whose dobby is down on purpose reads live.
			if live, err := watch.Live(); err != nil || live != row.wantLive {
				t.Errorf("Live() of a beam %s = %v, %v; want %v, nil", row.name, live, err, row.wantLive)
			}
		}

		primeWatch := orchCLI{location: h.Location, paths: orchPaths(h.Location)}
		ownPrime, err := primeWatch.ownDobbyWatch()
		if err != nil {
			t.Fatalf("ownDobbyWatch() of the prime = _, %v; want none", err)
		}
		if live, err := ownPrime.Live(); err != nil || live {
			t.Errorf("Live() of the prime with no dobby = %v, %v; want false, nil", live, err)
		}
		holdStopLock(t, fabriclayout.HubStopLockPath(h.Path))
		if live, err := ownPrime.Live(); err != nil || !live {
			t.Errorf("Live() of the prime during a hub stop = %v, %v; want its dobby down on purpose", live, err)
		}
	}

	// refused asserts that BeamUp and status refuse cwd by the prime-or-beam rule.
	refused := func(cwd string) func(t *testing.T) {
		return func(t *testing.T) {
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				t.Fatalf("resolve %s: %v", cwd, err)
			}
			_, err = BeamUp(location, BeamUpOptions{Prepare: true})
			if err == nil || !strings.Contains(err.Error(), "lym orch runs from the hub's prime worktree or a beam") {
				t.Errorf("BeamUp from %s = %v; want the prime-or-beam refusal", cwd, err)
			}
			refusalCase(t, cwd, "status")
		}
	}

	movedByHand := func(t *testing.T) {
		link := filepath.Join(h.BoardDir(), ".git")
		standing, err := os.ReadFile(link)
		if err != nil {
			t.Fatalf("read %s: %v", link, err)
		}
		former := filepath.Join(filepath.Dir(h.Path), "gone", filepath.Base(h.Path))
		if err := os.WriteFile(link, bytes.ReplaceAll(standing, []byte(filepath.ToSlash(h.Path)), []byte(filepath.ToSlash(former))), 0o644); err != nil {
			t.Fatalf("write %s: %v", link, err)
		}
		defer func() {
			if err := os.WriteFile(link, standing, 0o644); err != nil {
				t.Fatalf("restore %s: %v", link, err)
			}
		}()

		_, err = BeamUp(h.Location, BeamUpOptions{Prepare: true})

		if want := "`lym hub move " + former + " " + filepath.Dir(h.Path) + "`"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("BeamUp in a hub moved by hand = %v; want a refusal naming %s", err, want)
		}
		if _, err := os.Stat(primeOrchDir); err == nil {
			t.Error(".lym/orch was created under the prime; the refusal must land first")
		}
	}

	permissionMode := func(t *testing.T) {
		hubforge.SeedBoltConfig(t, h, map[string]string{"orch": "permission_mode: prompt\n"})
		// No orch verb reconciles the hub's config, so none writes the build stamp.
		stampPath := hubreconcile.Geometry{BoardDir: h.BoardDir()}.StampPath()
		if err := os.Remove(stampPath); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove stamp: %v", err)
		}

		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), h.Location.AnchorPath(), &out, []string{"status"})

		if code != 1 || !strings.Contains(out.String(), "set orch.permission_mode to bypass or remove the key") {
			t.Errorf("status = exit %d, %q; want exit 1 naming the fix", code, out.String())
		}
		if _, err := os.Stat(primeOrchDir); err == nil {
			t.Error(".lym/orch was created under the prime; the refusal must land first")
		}
		if _, err := os.Stat(stampPath); err == nil {
			t.Error("status wrote the build stamp; no orch verb reconciles")
		}
	}

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ABeamsOrchComesUpAndGoesDown", upAndDown},
		{"ABeamsWatcherChecksItsOwnDobby", dobbyWatched},
		{"ATaskPairIsRefused", refused(h.PairCodeWorktree("orch-task"))},
		{"ThePrimesRecordsSiblingIsRefused", refused(h.PrimeRecords())},
		{"AHubMovedByHandIsRefusedNamingTheMove", movedByHand},
		{"ANonBypassPermissionModeIsRefusedNamingTheFix", permissionMode},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

// It is not parallel: logcapture.CaptureVerbose swaps the process-global logger to read the warnings.
func TestHubOrchs_ListsWiredBeamsAndSkipsUnwiredPairs(t *testing.T) {
	tiergate.Require(t, 1)
	logs := logcapture.CaptureVerbose(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	for _, slug := range []string{"wired", "unwired"} {
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
		if marked, err := fabricengine.MarkBeam(fabricengine.NewMutations(h.Location.HubPath), h.Location, slug); err != nil || !marked {
			t.Fatalf("MarkBeam(%q) = (%v, %v); want (true, nil)", slug, marked, err)
		}
	}
	unwiredLym := filepath.Join(h.Location.HubPath, "unwired", h.Location.AnchorRel, lymdirs.LymDirName)
	if err := fslink.Remove(unwiredLym); err != nil {
		t.Fatalf("Remove(%q): %v", unwiredLym, err)
	}

	hubforge.AddPairWith(t, h, "recordless", fabricengine.AddOptions{SkipPush: true})
	if err := os.Remove(fabricengine.OriginRecordPathFor(h.Location, "recordless")); err != nil {
		t.Fatalf("remove the origin record of recordless: %v", err)
	}

	logs.Reset()
	orchs, err := HubOrchs(h.Location)
	if err != nil {
		t.Fatalf("HubOrchs() error = %v", err)
	}
	var got []string
	for _, orch := range orchs {
		got = append(got, orch.WorktreeName)
	}
	if want := []string{h.Location.WorktreeName, "wired"}; !slices.Equal(got, want) {
		t.Errorf("HubOrchs() = %v; want %v", got, want)
	}
	pairs, err := ListHubPairs(h.Location)
	if err != nil {
		t.Fatalf("ListHubPairs() error = %v", err)
	}
	var tasks []string
	for _, task := range pairs.Tasks {
		tasks = append(tasks, task.WorktreeName)
	}
	slices.Sort(tasks)
	if want := []string{"recordless", "unwired"}; !slices.Equal(tasks, want) || len(pairs.Unreadable) != 0 {
		t.Errorf("ListHubPairs() = tasks %v, unreadable %v; want tasks %v and no unreadable pair", tasks, pairs.Unreadable, want)
	}
	if _, err := os.Lstat(unwiredLym); !os.IsNotExist(err) {
		t.Errorf("Lstat(%q) error = %v; want HubOrchs to leave no _lym in the unwired pair", unwiredLym, err)
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("HubOrchs() logged %q; want no warning for a pair still being wired", logs.String())
	}
}

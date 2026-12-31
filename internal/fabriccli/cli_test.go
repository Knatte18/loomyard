// cli_test.go drives the fabric CLI's clone flow against local bare remotes: the clone, its seam and one reconcile.
// It also holds runFabric.

package fabriccli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/fabrickit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// cloneFlowShortname is the shortname the clone flow records on its new hub.
const cloneFlowShortname = "tst"

// makeCLICloneWarpBare creates a bare warp remote at <dir>/<name>.git.
// It is seeded with a README and a committed "backend" subdirectory.
// A clone with --subpath backend anchors at that subdirectory.
// The subdirectory also holds a directory where the Claude instructions file is rendered,
// so the worktree seam fails on every worktree made from it.
func makeCLICloneWarpBare(t *testing.T, dir, name string) string {
	t.Helper()

	bare := filepath.Join(dir, name+".git")
	if err := os.Mkdir(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare: %v", err)
	}
	gitkit.MustRun(t, bare, "git", "init", "--bare")

	scratch := filepath.Join(dir, "scratch-"+name)
	if err := os.Mkdir(scratch, 0o755); err != nil {
		t.Fatalf("mkdir scratch: %v", err)
	}
	gitkit.MustRun(t, scratch, "git", "init", "-b", "main")
	gitkit.MustRun(t, scratch, "git", "config", "user.email", "test@test.com")
	gitkit.MustRun(t, scratch, "git", "config", "user.name", "Test")
	gitkit.MustRun(t, scratch, "git", "remote", "add", "origin", filepath.ToSlash(bare))

	if err := os.WriteFile(filepath.Join(scratch, "README.md"), []byte("# "+name), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	backendDir := filepath.Join(scratch, "backend")
	blocker := filepath.Join(backendDir, heddleengine.ClaudeLocalInstructionsFile)
	if err := os.MkdirAll(blocker, 0o755); err != nil {
		t.Fatalf("mkdir backend: %v", err)
	}
	if err := os.WriteFile(filepath.Join(backendDir, "marker.txt"), []byte("backend content"), 0o644); err != nil {
		t.Fatalf("write backend marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), []byte("tracked"), 0o644); err != nil {
		t.Fatalf("write the rendered file's blocker: %v", err)
	}

	gitkit.MustRun(t, scratch, "git", "add", "README.md", "backend")
	gitkit.MustRun(t, scratch, "git", "commit", "-m", "init")
	gitkit.MustRun(t, scratch, "git", "push", "-u", "origin", "main")

	return bare
}

// makeCLICloneWeftBare creates a bare weft remote at <dir>/<name>.git with no commits.
// That is the state of a new weft repo before its first clone.
func makeCLICloneWeftBare(t *testing.T, dir, name string) string {
	t.Helper()

	bare := filepath.Join(dir, name+".git")
	gitkit.MustRun(t, dir, "git", "init", "--bare", "-b", "main", bare)
	return bare
}

// TestCommand_CloneFlow runs without t.Parallel because it changes the process's worktree seam, notifier and channel.
//
//testtiming:keep the skipped warp_binding, the binding file left absent and the profiles template base tracked again after a reconcile; coverage of its blocks by other tests does not show an assertion of this
func TestCommand_CloneFlow(t *testing.T) {
	tiergate.Require(t, 1)
	flow := t
	var mailed []string
	t.Cleanup(hubreconcile.InstallNotifier(func(_, line string) (bool, error) {
		mailed = append(mailed, line)
		return true, nil
	}))

	const heal = "lym heddle render"
	const walkRanCheck = "walk ran"

	fixtures := t.TempDir()
	warpBare := filepath.ToSlash(makeCLICloneWarpBare(t, fixtures, "clonecli-warp"))
	weftBare := filepath.ToSlash(makeCLICloneWeftBare(t, fixtures, "clonecli-weft"))
	callerCwd := t.TempDir()
	cloneParent := t.TempDir()
	var hubPath string

	seam := &fabrickit.WorktreeSeamRecorder{
		Inner: heddleengine.Seam{},
		Checks: map[string]func(string, fabriclayout.WorktreeEvent) bool{
			// The hub's build stamp is what the clone's final walk writes.
			walkRanCheck: func(_ string, event fabriclayout.WorktreeEvent) bool {
				_, err := os.Stat(hubreconcile.Geometry{BoardDir: event.BoltDir}.StampPath())
				return err == nil
			},
		},
	}
	t.Cleanup(fabricengine.InstallWorktreeSeam(seam))

	// The clone of a new hub sends no orch mail, since such a hub holds no earlier value.
	// The failing seam never fails the verb.
	// It fires before the hub walk, and seam_warning names the prime and the render verb.
	if !t.Run("CloneDoesEverything", func(t *testing.T) {
		code, output := runFabric(t, callerCwd, "clone", "--shortname", cloneFlowShortname, "--into", cloneParent, "--subpath", "backend",
			weftBare, warpBare)
		if code != 0 {
			t.Fatalf("Execute(clone --subpath backend) = %d; want 0\noutput: %s", code, output)
		}

		result := envelope.RequireOK(t, output)
		hubPath, _ = result.Raw["hub"].(string)
		if hubPath == "" {
			t.Fatalf("Execute(clone) output missing non-empty 'hub' key; got %v", result)
		}
		hubforge.RegisterTeardown(flow, hubPath)
		if rel, err := filepath.Rel(cloneParent, hubPath); err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			t.Errorf("hub %q was not created under %q", hubPath, cloneParent)
		}
		if rel, err := filepath.Rel(callerCwd, hubPath); err == nil && !strings.HasPrefix(rel, "..") {
			t.Errorf("hub %q was created under %q instead of %q", hubPath, callerCwd, cloneParent)
		}
		if anchor, _ := result.Raw["anchor"].(string); anchor != "backend" {
			t.Errorf("Execute(clone) anchor = %q; want %q", anchor, "backend")
		}
		if warp, _ := result.Raw["warp"].(string); warp != warpBare {
			t.Errorf("Execute(clone) warp = %q; want %q", warp, warpBare)
		}
		if recorded, ok := result.Raw["warp_binding_recorded"].(bool); !ok || !recorded {
			t.Errorf("Execute(clone) warp_binding_recorded = %v; want true", result.Raw["warp_binding_recorded"])
		}
		warning, ok := result.Raw["seam_warning"].(string)
		if !ok {
			t.Fatalf("Execute(clone) output = %s; want a seam_warning field", output)
		}
		made := fabrickit.RequireCloneMadeWorktreeEvent(t, seam, cloneParent)
		fabrickit.RequireWorktreeSeamWarning(t, "seam_warning", warning, made.Event.Root, heal)
		if made.Checks[walkRanCheck] {
			t.Errorf("clone made event = %+v; want it fired before the hub walk", made)
		}

		// The prime warp worktree's structural junctions (_lym and .lym) must be wired.
		// .lym is structural (fabriclayout.StructuralNeverCommittedDirs), and every clone wires it regardless of pathspec.
		// So the check uses it, not an optional config-driven name.
		// An empty bare weft clone, with no commits and no fabric.yaml on weft:main, never wires such a name.
		primeCwd := filepath.Join(hubPath, "clonecli-warp", "backend")
		for _, name := range []string{lymdirs.LymDirName, lymdirs.DotLymDirName} {
			link := filepath.Join(primeCwd, name)
			isLink, err := fslink.IsLink(link)
			if err != nil {
				t.Errorf("fslink.IsLink(%s): %v", link, err)
				continue
			}
			if !isLink {
				t.Errorf("%s is not wired as a junction after clone", link)
			}
		}

		// The repo-wide fabric.yaml and warp binding must be committed onto weft:main, the board worktree.
		// Being present on disk is not enough.
		// The .lym-anchor marker is tracked at the root of the prime's weft worktree and absent from the board.
		boardDir := fabriclayout.BoardDir(hubPath)
		tracked := gitkit.LsFiles(t, boardDir)
		for _, relPath := range []string{
			filepath.Join(lymdirs.LymDirName, "config", "fabric.yaml"),
			fabriclayout.WarpBindingFileName,
		} {
			if !slices.Contains(tracked, filepath.ToSlash(relPath)) {
				t.Errorf("%s is not tracked on weft:main at %s", relPath, boardDir)
			}
		}
		for _, module := range configreg.Modules() {
			for _, change := range module.Reinterpretations {
				if marker := filepath.ToSlash(configengine.ReinterpretedMarkerRel(change.ID)); !slices.Contains(tracked, marker) {
					t.Errorf("the board does not track %s after the clone", marker)
				}
			}
		}
		if len(mailed) != 0 {
			t.Errorf("orch mail = %q; want none from the clone of a new hub", mailed)
		}
		primeWeft := weftname.SiblingPath(hubPath, "clonecli-warp")
		if tracked := gitkit.Git(t, primeWeft, "ls-files", "--", lymcwd.AnchorFileName); tracked != lymcwd.AnchorFileName {
			t.Errorf("prime weft tracks %q for the anchor marker; want %q", tracked, lymcwd.AnchorFileName)
		}
		if slices.Contains(tracked, lymcwd.AnchorFileName) {
			t.Errorf("board tracks the anchor marker %s; want none", lymcwd.AnchorFileName)
		}

		// A per-worktree module's repo default (e.g. "loom") must have been seeded on the board;
		// a hub-wide module's file (e.g. "board") has no per-worktree copy under the weft base.
		weftBase := filepath.Join(primeWeft, "backend")
		loomConfigPath := configengine.ConfigFile(boardDir, "loom")
		if _, err := os.Stat(loomConfigPath); err != nil {
			t.Errorf("loom repo default missing at %s: %v", loomConfigPath, err)
		}
		if _, err := os.Stat(configengine.ConfigFile(weftBase, "board")); !os.IsNotExist(err) {
			t.Errorf("per-worktree board config materialized under %s; want it only at the board dir (stat err = %v)", weftBase, err)
		}

		// The board is seeded from nothing, so its hub files are sparse and hold no template unit.
		boardRel, err := filepath.Rel(hubPath, boardDir)
		if err != nil {
			t.Fatalf("Rel(%s, %s): %v", hubPath, boardDir, err)
		}
		mutations, _ := result.Raw["mutations"].([]any)
		// The seed-only profiles file's template base is written and committed by the clone too.
		baseRel := filepath.ToSlash(configengine.TemplateBaseFileRel("profiles"))
		if !slices.Contains(tracked, baseRel) {
			t.Errorf("board does not track the profiles template base %q", baseRel)
		}
		wantBaseTarget := filepath.ToSlash(boardRel) + "/" + baseRel
		baseRecorded := false
		for _, entry := range mutations {
			fields, _ := entry.(map[string]any)
			if fields["kind"] == string(fabriclayout.KindFileWritten) && fields["target"] == wantBaseTarget {
				baseRecorded = true
			}
		}
		if !baseRecorded {
			t.Errorf("mutation record holds no file_written entry for %q\nentries: %v", wantBaseTarget, mutations)
		}
		if fabricYAML, err := os.ReadFile(configengine.ConfigFile(boardDir, "fabric")); err != nil || string(fabricYAML) != configengine.SparseBaseHeader {
			t.Errorf("board fabric.yaml = %q, %v; want the header alone %q", fabricYAML, err, configengine.SparseBaseHeader)
		}

		// A shortname no hub may take is refused before the clone makes anything.
		t.Setenv(standalonestate.StateHomeEnv, t.TempDir())
		stateDir, err := standalonestate.UserStateDir()
		if err != nil {
			t.Fatalf("UserStateDir() error = %v", err)
		}
		const recordedShortname = "rec"
		recordedHub := fabriclayout.HubPath(t.TempDir(), "recorded")
		if err := os.MkdirAll(fabriclayout.BoltDir(recordedHub), 0o755); err != nil {
			t.Fatalf("make the recorded hub: %v", err)
		}
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(recordedHub), recordedShortname); err != nil {
			t.Fatalf("WriteShortname() error = %v", err)
		}
		records, err := hubregistry.Open(stateDir)
		if err != nil {
			t.Fatalf("hubregistry.Open() error = %v", err)
		}
		if err := records.Record(hubregistry.Entry{HubPath: recordedHub, Shortname: recordedShortname}); err != nil {
			t.Fatalf("Record() error = %v", err)
		}
		otherBare := filepath.ToSlash(makeCLICloneWarpBare(t, fixtures, "clonecli-other"))
		otherWeft := filepath.ToSlash(makeCLICloneWeftBare(t, fixtures, "clonecli-other-weft"))
		for _, refused := range []struct {
			shortname, into string
			urls            []string
			want            string
		}{
			{"NetShop", t.TempDir(), []string{"--single-repo", otherBare}, "[a-z][a-z0-9]{1,5}"},
			{cloneFlowShortname, cloneParent, []string{otherWeft, otherBare}, hubPath},
			{recordedShortname, t.TempDir(), []string{otherWeft, otherBare}, recordedHub},
		} {
			args := append([]string{"clone", "--shortname", refused.shortname, "--into", refused.into}, refused.urls...)
			_, output := runFabric(t, callerCwd, args...)
			if made, _ := envelope.RequireErr(t, output, refused.want).Raw["mutations"].([]any); len(made) != 0 {
				t.Errorf("Execute(%q) mutations = %v; want none", args, made)
			}
		}
	}) {
		return
	}

	boardDir := fabriclayout.BoardDir(hubPath)
	primeCwd := filepath.Join(hubPath, "clonecli-warp", "backend")

	// The board is clean before this step.
	// The key is committed, since a dirty board makes the hub-wide heal skip and keep it whatever the heal prunes.
	t.Run("ReconcileLeavesAMissingWarpBindingUnrecorded", func(t *testing.T) {
		baseRel := filepath.ToSlash(configengine.TemplateBaseFileRel("profiles"))
		boardPath := configengine.ConfigFile(boardDir, "board")
		sparseBoard, err := os.ReadFile(boardPath)
		if err != nil {
			t.Fatalf("read board.yaml: %v", err)
		}
		const newerKey = "newer_board_key: 1\n"
		if err := os.WriteFile(boardPath, append(sparseBoard, newerKey...), 0o644); err != nil {
			t.Fatalf("write board.yaml: %v", err)
		}
		gitkit.MustRun(t, boardDir, "git", "rm", fabriclayout.WarpBindingFileName, baseRel)
		gitkit.MustRun(t, boardDir, "git", "commit", "-a", "-m", "test fixture: unbind hub, drop the profiles template base and add a key")

		// A dev build in a hub that is not its sandbox skips the heal the installed build makes below.
		channel := buildinfo.Channel
		t.Cleanup(func() { buildinfo.Channel = channel })
		buildinfo.Channel = buildinfo.ChannelDev
		tip := gitkit.RevParse(t, boardDir, "HEAD")
		devCode, devOutput := runFabric(t, primeCwd, "reconcile")
		buildinfo.Channel = channel
		if devCode != 0 {
			t.Fatalf("Execute(reconcile) of a dev build = %d; want 0\noutput: %s", devCode, devOutput)
		}
		if detail, _ := envelope.RequireOK(t, devOutput).Raw["hub_config_detail"].(string); !strings.Contains(detail, "run the installed lym") {
			t.Errorf("Execute(reconcile) of a dev build hub_config_detail = %q; want it to name the installed lym", detail)
		}
		if got, status := gitkit.RevParse(t, boardDir, "HEAD"), gitkit.GitStatusPorcelain(t, boardDir); got != tip || status != "" {
			t.Errorf("board after a dev build's reconcile: head %s, changes %q; want head %s and none", got, status, tip)
		}

		code, output := runFabric(t, primeCwd, "reconcile")
		if code != 0 {
			t.Fatalf("Execute(reconcile) = %d; want 0\noutput: %s", code, output)
		}

		result := envelope.RequireOK(t, output)
		if binding, _ := result.Raw["warp_binding"].(string); binding != string(fabriclayout.WarpBindingOutcomeSkipped) {
			t.Errorf("Execute(reconcile) warp_binding = %q; want %q", binding, fabriclayout.WarpBindingOutcomeSkipped)
		}
		if detail, _ := result.Raw["warp_binding_detail"].(string); detail == "" {
			t.Errorf("Execute(reconcile) output holds no warp_binding_detail; want the detail of the unrecorded binding")
		}
		if _, present := result.Raw["pairs"]; !present {
			t.Errorf("Execute(reconcile) output missing 'pairs' key; want it present and unchanged in shape")
		}

		tracked := gitkit.LsFiles(t, boardDir)
		if slices.Contains(tracked, fabriclayout.WarpBindingFileName) {
			t.Errorf("%s is tracked on weft:main at %s after the reconcile; want it left unrecorded", fabriclayout.WarpBindingFileName, boardDir)
		}
		if !slices.Contains(tracked, baseRel) {
			t.Errorf("board does not track the profiles template base %q after the reconcile; want it committed again", baseRel)
		}
		if kept, err := os.ReadFile(boardPath); err != nil || !strings.Contains(string(kept), newerKey) {
			t.Errorf("board.yaml = %q, %v after reconcile; want the key the template lacks kept", kept, err)
		}

		// A dev build that joins the hub leaves its config as origin holds it.
		gitkit.MustRun(t, boardDir, "git", "rm", baseRel)
		gitkit.MustRun(t, boardDir, "git", "commit", "-m", "test fixture: drop the profiles template base")
		gitkit.MustRun(t, boardDir, "git", "push", "origin", "HEAD")
		// The join needs the anchor marker on origin, which only the prime's records branch carries.
		gitkit.MustRun(t, weftname.SiblingPath(hubPath, "clonecli-warp"), "git", "push", "origin", "HEAD")
		buildinfo.Channel = buildinfo.ChannelDev

		code, output = runFabric(t, callerCwd, "clone", "--into", t.TempDir(), "--subpath", "backend", weftBare, warpBare)
		if code != 0 {
			t.Fatalf("Execute(clone) of a dev build = %d; want 0\noutput: %s", code, output)
		}

		joined, _ := envelope.RequireOK(t, output).Raw["hub"].(string)
		hubforge.RegisterTeardown(t, joined)
		joinedBoard := fabriclayout.BoardDir(joined)
		if slices.Contains(gitkit.LsFiles(t, joinedBoard), baseRel) {
			t.Errorf("the board a dev build joined tracks %q; want its config left as it stood", baseRel)
		}
		stamp := hubreconcile.Geometry{BoardDir: joinedBoard}.StampPath()
		if _, err := os.Stat(stamp); !os.IsNotExist(err) {
			t.Errorf("Stat(%s) = %v; want no build stamp from a dev build", stamp, err)
		}

		// A new hub gets every per-worktree repo default from the clone, since no later walk of a dev build seeds it.
		newWeft := filepath.ToSlash(makeCLICloneWeftBare(t, fixtures, "devnew-weft"))
		code, output = runFabric(t, callerCwd, "clone", "--shortname", "dev", "--into", t.TempDir(), "--subpath", "backend", newWeft, warpBare)
		if code != 0 {
			t.Fatalf("Execute(clone) of a new hub by a dev build = %d; want 0\noutput: %s", code, output)
		}
		fresh, _ := envelope.RequireOK(t, output).Raw["hub"].(string)
		hubforge.RegisterTeardown(t, fresh)
		freshTracked := gitkit.LsFiles(t, fabriclayout.BoardDir(fresh))
		for _, module := range []string{"beam", "loom"} {
			if rel := filepath.ToSlash(configengine.ConfigFileRel(module)); !slices.Contains(freshTracked, rel) {
				t.Errorf("the board of a dev build's new hub does not track %s", rel)
			}
		}
	})
}

// runFabric runs the fabric CLI from cwd and returns the exit code and the raw output.
func runFabric(t *testing.T, cwd string, args ...string) (int, string) {
	t.Helper()

	var out bytes.Buffer
	code := clihelp.ExecuteIn(fabriccli.Command(), cwd, &out, args)
	return code, out.String()
}

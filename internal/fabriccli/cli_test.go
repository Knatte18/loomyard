// cli_test.go drives the fabric CLI's clone flow against local bare remotes: the clone, its seam and its reconciles.
// It also holds the helpers the package's other integration files share:
// the cwd-fallback subprocess entry point, runFabric, and gitOutputCLI.

package fabriccli_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/fabrickit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// lymFabricCLISubprocessCwdEnv is the env var that gates the re-exec entry point in init.
// When it is set, the process is a subprocess that the cwd-fallback step of TestCommand_CleanHubScenario spawns.
// That step starts it with exec.Command's Dir field set to a target directory.
// This exercises the Getwd fallback of clihelp.Execute for real, without any t.Chdir or os.Chdir call.
// This file is in the cwdmutation guard's subject set (cmd/lym/cwdmutation_test.go) and has no exemption.
const lymFabricCLISubprocessCwdEnv = "LYM_FABRICCLI_SUBPROCESS_CWD"

// init intercepts the subprocess-mode re-exec before testing.Main runs.
// The child's stdout then carries only the JSON output of clihelp.Execute.
// Any "=== RUN" or "--- PASS" line from go test would break the byte-for-byte comparison.
// The cwd-fallback step makes that comparison against the output of clihelp.ExecuteIn.
func init() {
	if os.Getenv(lymFabricCLISubprocessCwdEnv) == "" {
		return
	}
	var out bytes.Buffer
	code := clihelp.Execute(fabriccli.Command(), &out, []string{"pairs"})
	os.Stdout.Write(out.Bytes())
	os.Exit(code)
}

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
// Cloning it through the CLI exercises the orphan Bolt checkout path.
func makeCLICloneWeftBare(t *testing.T, dir, name string) string {
	t.Helper()

	bare := filepath.Join(dir, name+".git")
	gitkit.MustRun(t, dir, "git", "init", "--bare", "-b", "main", bare)
	return bare
}

// TestCommand_CloneFlow clones a new hub from a local two-repo fixture through the CLI, then reconciles it.
// The steps run in order over the one pair of bares:
// a one-URL clone of the unbound weft is refused with the engine's text;
// "fabric clone --subpath backend <weft> <warp>" builds the hub, under a worktree seam that fails on it;
// a second clone whose hub walk fails carries the seam's warning in its error;
// three reconciles then run over the first hub.
// The first leaves a missing warp binding unrecorded, and the second fails on a rejected board push.
// The third reports a skipped heal when the config load fails.
// A last step pulls a copied hub whose prime the seam fails on.
// It runs without t.Parallel because it installs the process-wide worktree seam and notifier and captures the logger.
//
//testtiming:keep the skipped warp_binding, the binding file left absent and the profiles template base tracked again after a reconcile, the non-zero exit on a rejected board push, and the failed fetch named in hub_config_detail; coverage of its blocks by other tests does not show an assertion of this
func TestCommand_CloneFlow(t *testing.T) {
	tiergate.Require(t, 1)
	flow := t
	logs := logcapture.Capture(t)
	var mailed []string
	t.Cleanup(hubreconcile.InstallNotifier(func(_, line string) (bool, error) {
		mailed = append(mailed, line)
		return true, nil
	}))

	const heal = "lym heddle render"
	const walkRanCheck = "walk ran"

	// The pulled hub is copied before the seam is installed.
	pulled := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	pulledBranch := gitkit.CurrentBranch(t, pulled.PrimeWorktree())
	gitkit.Git(t, pulled.PrimeRecords(), "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, pulled.PrimeRecords()))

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

	// A one-positional clone of a weft that records no binding fails with the engine's refusal text, unchanged.
	if !t.Run("OneURLCloneOfAnUnboundWeftIsTheEngineRefusal", func(t *testing.T) {
		_, engineErr := fabricengine.CloneHub(t.TempDir(), fabriclayout.CloneOptions{WeftURL: weftBare})
		if !errors.Is(engineErr, fabricengine.ErrNoWarpBinding) {
			t.Fatalf("CloneHub(%s) error = %v; want errors.Is ErrNoWarpBinding", weftBare, engineErr)
		}
		code, output := runFabric(t, callerCwd, "clone", "--into", t.TempDir(), weftBare)
		if code != 1 {
			t.Fatalf("Execute(clone <weft-url>) = %d; want 1\noutput: %s", code, output)
		}
		if result := envelope.RequireErr(t, output, ""); result.Error != engineErr.Error() {
			t.Errorf("Execute(clone <weft-url>) error = %q; want the engine's %q", result.Error, engineErr.Error())
		}
	}) {
		return
	}

	// The clone does everything:
	// the JSON envelope, with the "warp" and "warp_binding_recorded" keys;
	// the wired warp junctions;
	// the anchor marker;
	// repo-wide config and the warp-binding record committed onto weft:main;
	// every config reinterpretation's marker committed, with no orch mail, since a new hub holds no earlier value;
	// and per-worktree module config reconciliation.
	// With --into the hub lands under that directory, not under the cwd the verb ran from.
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
		// The checks use git ls-files to test tracked-ness directly, not a blanket `git status --porcelain` check.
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
		if tracked := strings.TrimSpace(gitOutputCLI(t, primeWeft, "ls-files", "--", lymcwd.AnchorFileName)); tracked != lymcwd.AnchorFileName {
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
	}) {
		return
	}

	// A second clone of the same bares fails in its hub walk after the seam's failed render.
	// Its error carries the seam's warning.
	// It runs while the weft still records its binding.
	// A directory at the build stamp's path makes the walk's last write fail once the made event has fired.
	t.Run("ACloneWhoseHubWalkFailsCarriesTheSeamWarningInItsError", func(t *testing.T) {
		container := t.TempDir()
		seam.OnMadeDo(func(event fabriclayout.WorktreeEvent) {
			stampPath := hubreconcile.Geometry{BoardDir: event.BoltDir}.StampPath()
			if err := os.MkdirAll(stampPath, 0o755); err != nil {
				t.Errorf("block the build stamp at %s: %v", stampPath, err)
			}
		})
		t.Cleanup(func() { seam.OnMadeDo(nil) })

		_, err := fabriccli.CloneAndWire(container, fabriclayout.CloneOptions{
			WeftURL: weftBare, WarpURL: warpBare, Subpath: "backend", Shortname: cloneFlowShortname,
		})
		// The teardown is registered ahead of the error check, so a clone that wrongly succeeds is still removed.
		// The error is logged first, since a clone that stopped short of its hub walk fails the event check below.
		t.Logf("CloneAndWire() error = %v", err)
		made := fabrickit.RequireCloneMadeWorktreeEvent(t, seam, container)
		hubforge.RegisterTeardown(t, filepath.Dir(made.Event.Root))
		if err == nil {
			t.Fatal("CloneAndWire() with a blocked build stamp error = nil; want the walk to fail the clone")
		}
		fabrickit.RequireWorktreeSeamWarning(t, "CloneAndWire() error", err.Error(), made.Event.Root, heal)
		if _, statErr := os.Stat(made.Event.Root); statErr != nil {
			t.Errorf("prime %s is missing: %v; want the clone left intact", made.Event.Root, statErr)
		}
	})
	boardDir := fabriclayout.BoardDir(hubPath)
	primeCwd := filepath.Join(hubPath, "clonecli-warp", "backend")

	// The step deletes the recorded binding with plain git, adds a board key the template lacks, and commits both;
	// the board is clean beforehand.
	// The key is committed, since a dirty board makes the hub-wide heal skip and keep it whatever the heal prunes.
	// It asserts that reconcile exits 0, reports "skipped", and leaves the binding file untracked.
	// It also asserts that the hub-wide heal commits the deleted profiles template base again and keeps the key.
	// The "pairs" data is still present and unchanged in shape.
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
	})

	// The step commits the deletion of the board's landing config, so the heal seeds it again.
	// It also makes the board origin reject every push while fetches still succeed.
	// It asserts a non-zero exit with the envelope kept:
	// it still carries "pairs", the error names the failed push, and the hub-wide detail names it too.
	// The exit code is the point of the step.
	t.Run("ReconcileFailsWhenTheBoardPushIsRejected", func(t *testing.T) {
		const wantErr = "hub-wide config committed but push failed"
		landingConfig := configengine.ConfigFile(boardDir, "landing")
		if err := os.Remove(landingConfig); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove %s: %v", landingConfig, err)
		}
		gitkit.MustRun(t, boardDir, "git", "commit", "-a", "--allow-empty", "-m", "test fixture: hub-wide config deleted")
		gitkit.MustRun(t, boardDir, "git", "push", "origin", "HEAD")
		hooksDir := filepath.Join(filepath.FromSlash(weftBare), "hooks")
		writeFailingHook(t, hooksDir, "pre-receive")
		t.Cleanup(func() { _ = os.Remove(filepath.Join(hooksDir, "pre-receive")) })

		code, output := runFabric(t, primeCwd, "reconcile")
		if code == 0 {
			t.Fatalf("Execute(reconcile) = 0; want non-zero (a failed board push fails the verb)\noutput: %s", output)
		}

		result := envelope.RequireErr(t, output, wantErr)
		if _, ok := result.Raw["pairs"]; !ok {
			t.Errorf("Execute(reconcile) envelope lacks \"pairs\"; want the envelope kept on failure")
		}
		if hubConfigDetail, _ := result.Raw["hub_config_detail"].(string); !strings.Contains(hubConfigDetail, wantErr) {
			t.Errorf("Execute(reconcile) hub_config_detail = %q; want it to contain %q", hubConfigDetail, wantErr)
		}
	})

	// The step deletes the board's fabric and board configs and points the board origin at a repository that does not exist.
	// The hub-wide heal then skips for the failed fetch, and the strict config load fails on the absent file.
	// It asserts a non-zero exit whose hub_config_detail names the failed fetch, and the configs left absent.
	// It is the last step over this hub, so it restores nothing.
	t.Run("ReconcileReportsTheSkippedHealWhenTheConfigLoadFails", func(t *testing.T) {
		fabricConfig := configengine.ConfigFile(boardDir, "fabric")
		boardConfig := configengine.ConfigFile(boardDir, "board")
		for _, path := range []string{fabricConfig, boardConfig} {
			if err := os.Remove(path); err != nil {
				t.Fatalf("remove %s: %v", path, err)
			}
		}
		gitkit.MustRun(t, boardDir, "git", "add", "-A")
		gitkit.MustRun(t, boardDir, "git", "commit", "-m", "test fixture: hub-wide configs deleted")
		missingOrigin := filepath.ToSlash(filepath.Join(t.TempDir(), "does-not-exist.git"))
		gitkit.MustRun(t, boardDir, "git", "remote", "set-url", "origin", missingOrigin)

		code, output := runFabric(t, primeCwd, "reconcile")
		if code == 0 {
			t.Fatalf("Execute(reconcile) = 0; want non-zero (the strict config load fails)\noutput: %s", output)
		}

		result := envelope.RequireErr(t, output, "")
		if hubConfigDetail, _ := result.Raw["hub_config_detail"].(string); !strings.Contains(hubConfigDetail, "fetching origin") {
			t.Errorf("Execute(reconcile) hub_config_detail = %q; want it to name the failed fetch of origin", hubConfigDetail)
		}
		for _, path := range []string{fabricConfig, boardConfig} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("%s exists after the skipped heal; want it left absent (stat err = %v)", path, err)
			}
		}
	})

	// A failing seam never fails a pull, and its warning reaches the log, the verb's output and the hub pull's prime side.
	t.Run("AFailingSeamNeverFailsAPull", func(t *testing.T) {
		prime, err := lymcwd.ResolveWorktree(pulled.PrimeWorktree())
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) error = %v", pulled.PrimeWorktree(), err)
		}
		rendered := filepath.Join(prime.AnchorPath(), heddleengine.ClaudeLocalInstructionsFile)
		if err := os.RemoveAll(rendered); err != nil {
			t.Fatalf("remove %s: %v", rendered, err)
		}
		if err := os.Mkdir(rendered, 0o755); err != nil {
			t.Fatalf("occupy %s: %v", rendered, err)
		}
		// Only a change to a path the file is rendered from makes the seam render on a take-in.
		moveCode := func(content string) string {
			return gitkit.CommitOnBare(t, pulled.CodeBare, pulledBranch, "AGENTS.md", content, "move AGENTS.md")
		}

		head := moveCode("one")
		logs.Reset()
		code, output := runFabric(t, pulled.PrimeWorktree(), "pull")
		if code != 0 {
			t.Fatalf("fabric pull exit code = %d; output: %s", code, output)
		}
		if got := gitkit.RevParse(t, pulled.PrimeWorktree(), "HEAD"); got != head {
			t.Errorf("prime HEAD after fabric pull = %s; want the warp advanced to %s", got, head)
		}
		if !strings.Contains(output, `"seam_warning"`) || !strings.Contains(output, heal) {
			t.Errorf("fabric pull output = %s; want a seam_warning field naming %q", output, heal)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "log", logs.String(), pulled.PrimeWorktree(), heal)

		moveCode("two")
		hubResult, err := fabricengine.PullHub(prime, fabricengine.SyncOptions{}, func(*lymcwd.Location) (func(), error) { return func() {}, nil })
		if err != nil {
			t.Fatalf("PullHub() error = %v", err)
		}
		var primeSide *fabriclayout.HubPullSide
		for i := range hubResult.Sides {
			if hubResult.Sides[i].Kind == fabriclayout.HubPullPrime {
				primeSide = &hubResult.Sides[i]
			}
		}
		if primeSide == nil {
			t.Fatalf("PullHub() sides = %+v; want a prime side", hubResult.Sides)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "prime side detail", primeSide.Detail, pulled.PrimeWorktree(), heal)
	})
}

// writeFailingHook writes a git hook named name into hooksDir that exits non-zero.
func writeFailingHook(t *testing.T, hooksDir, name string) {
	t.Helper()

	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", hooksDir, err)
	}
	hook := filepath.Join(hooksDir, name)
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho \"rejected by the test's "+name+" hook\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", hook, err)
	}
}

// runFabric runs the fabric CLI through clihelp.ExecuteIn from cwd and returns the exit code and the raw output.
func runFabric(t *testing.T, cwd string, args ...string) (int, string) {
	t.Helper()

	var out bytes.Buffer
	code := clihelp.ExecuteIn(fabriccli.Command(), cwd, &out, args)
	return code, out.String()
}

// gitOutputCLI runs a git command in dir and returns its stdout.
// It fails the test on any error.
func gitOutputCLI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s in %s: %v", strings.Join(args, " "), dir, err)
	}
	return string(out)
}

// cli_test.go covers the fabric CLI's clone and reconcile-backfill verbs against local bare remotes.
// It also holds the helpers the package's other integration files share:
// the cwd-fallback subprocess entry point, runFabric, and gitOutputCLI.

package fabriccli_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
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

// makeCLICloneWarpBare creates a bare warp remote at <dir>/<name>.git.
// It is seeded with a README and a committed "backend" subdirectory.
// A clone with --subpath backend anchors at that subdirectory.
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
	if err := os.Mkdir(backendDir, 0o755); err != nil {
		t.Fatalf("mkdir backend: %v", err)
	}
	if err := os.WriteFile(filepath.Join(backendDir, "marker.txt"), []byte("backend content"), 0o644); err != nil {
		t.Fatalf("write backend marker: %v", err)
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

// TestCommand_CloneAndReconcileOverAClonedHub clones a local two-repo fixture through the CLI, then reconciles it.
// The clone is "fabric clone --subpath backend <weft> <warp>" run from a directory other than its --into target.
// The reconcile steps run over the cloned hub after the clone step:
// a missing warp binding left unrecorded, a rejected board push, and a skipped heal followed by a failing config load.
// The test calls t.Parallel as a whole; no step does.
//
//testtiming:keep the skipped warp_binding, the binding file left absent and the profiles template base tracked again after a reconcile, the non-zero exit on a rejected board push, and the failed fetch named in hub_config_detail; coverage of its blocks by other tests does not show an assertion of this
func TestCommand_CloneAndReconcileOverAClonedHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixtures := t.TempDir()
	warpBare := makeCLICloneWarpBare(t, fixtures, "clonecli-warp")
	weftBare := makeCLICloneWeftBare(t, fixtures, "clonecli-weft")
	callerCwd := t.TempDir()
	cloneParent := t.TempDir()
	var hubPath string

	// The clone does everything:
	// the JSON envelope, with the "warp" and "warp_binding_recorded" keys;
	// the wired warp junctions;
	// the anchor marker;
	// repo-wide config and the warp-binding record committed onto weft:main;
	// and per-worktree module config reconciliation.
	// With --into the hub lands under that directory, not under the cwd the verb ran from.
	// The step checks the CLI orchestration itself, not only the git-level clone that fabricengine.CloneHub performs.
	if !t.Run("CloneDoesEverything", func(t *testing.T) {
		code, output := runFabric(t, callerCwd, "clone", "--shortname", "tst", "--into", cloneParent, "--subpath", "backend",
			filepath.ToSlash(weftBare), filepath.ToSlash(warpBare))
		if code != 0 {
			t.Fatalf("Execute(clone --subpath backend) = %d; want 0\noutput: %s", code, output)
		}

		result := envelope.RequireOK(t, output)
		hubPath, _ = result.Raw["hub"].(string)
		if hubPath == "" {
			t.Fatalf("Execute(clone) output missing non-empty 'hub' key; got %v", result)
		}
		if rel, err := filepath.Rel(cloneParent, hubPath); err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			t.Errorf("hub %q was not created under %q", hubPath, cloneParent)
		}
		if rel, err := filepath.Rel(callerCwd, hubPath); err == nil && !strings.HasPrefix(rel, "..") {
			t.Errorf("hub %q was created under %q instead of %q", hubPath, callerCwd, cloneParent)
		}
		if anchor, _ := result.Raw["anchor"].(string); anchor != "backend" {
			t.Errorf("Execute(clone) anchor = %q; want %q", anchor, "backend")
		}
		if warp, _ := result.Raw["warp"].(string); warp != filepath.ToSlash(warpBare) {
			t.Errorf("Execute(clone) warp = %q; want %q", warp, filepath.ToSlash(warpBare))
		}
		if recorded, ok := result.Raw["warp_binding_recorded"].(bool); !ok || !recorded {
			t.Errorf("Execute(clone) warp_binding_recorded = %v; want true", result.Raw["warp_binding_recorded"])
		}
		// The prime renders under the installed worktree seam, so the field is present and empty.
		if warning, ok := result.Raw["seam_warning"].(string); !ok || warning != "" {
			t.Errorf("Execute(clone) seam_warning = %v; want present and empty for a healthy clone", result.Raw["seam_warning"])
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
		for _, relPath := range []string{
			filepath.Join(lymdirs.LymDirName, "config", "fabric.yaml"),
			fabriclayout.WarpBindingFileName,
		} {
			tracked := strings.TrimSpace(gitOutputCLI(t, boardDir, "ls-files", "--", filepath.ToSlash(relPath)))
			if tracked == "" {
				t.Errorf("%s is not tracked on weft:main at %s", relPath, boardDir)
			}
		}
		primeWeft := weftname.SiblingPath(hubPath, "clonecli-warp")
		if tracked := strings.TrimSpace(gitOutputCLI(t, primeWeft, "ls-files", "--", lymcwd.AnchorFileName)); tracked != lymcwd.AnchorFileName {
			t.Errorf("prime weft tracks %q for the anchor marker; want %q", tracked, lymcwd.AnchorFileName)
		}
		if tracked := strings.TrimSpace(gitOutputCLI(t, boardDir, "ls-files", "--", lymcwd.AnchorFileName)); tracked != "" {
			t.Errorf("board tracks %q for the anchor marker; want none", tracked)
		}

		// A per-worktree module's repo default (e.g. "loom") must have been seeded on the board;
		// a hub-wide module's file (e.g. "board") has no per-worktree copy under the weft base.
		weftBase := filepath.Join(weftname.SiblingPath(hubPath, "clonecli-warp"), "backend")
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
		if tracked := strings.TrimSpace(gitOutputCLI(t, boardDir, "ls-files", "--", baseRel)); tracked != baseRel {
			t.Errorf("board tracks %q for the profiles template base; want %q", tracked, baseRel)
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

		if tracked := strings.TrimSpace(gitOutputCLI(t, boardDir, "ls-files", "--", fabriclayout.WarpBindingFileName)); tracked != "" {
			t.Errorf("%s is tracked on weft:main at %s after the reconcile; want it left unrecorded", fabriclayout.WarpBindingFileName, boardDir)
		}
		if tracked := strings.TrimSpace(gitOutputCLI(t, boardDir, "ls-files", "--", baseRel)); tracked != baseRel {
			t.Errorf("board tracks %q for the profiles template base after the reconcile; want %q committed again", tracked, baseRel)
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
		origin := strings.TrimSpace(gitOutputCLI(t, boardDir, "remote", "get-url", "origin"))
		hooksDir := filepath.Join(filepath.FromSlash(origin), "hooks")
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
	// It is the last step, so it restores nothing.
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

// TestCommand_CloneEngineRefusalReachesEnvelopeUnchanged drives a one-positional clone against a bare weft.
// That weft carries no recorded binding.
// The test requires the envelope's error to equal the engine's refusal text exactly.
func TestCommand_CloneEngineRefusalReachesEnvelopeUnchanged(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fixtures := t.TempDir()
	weftBare := filepath.ToSlash(makeCLICloneWeftBare(t, fixtures, "clonecli-unbound-weft"))

	_, engineErr := fabricengine.CloneHub(t.TempDir(), fabriclayout.CloneOptions{WeftURL: weftBare})
	if !errors.Is(engineErr, fabricengine.ErrNoWarpBinding) {
		t.Fatalf("CloneHub(%s) error = %v; want errors.Is ErrNoWarpBinding", weftBare, engineErr)
	}

	var out bytes.Buffer
	exitCode := clihelp.Execute(fabriccli.Command(), &out, []string{"clone", "--into", t.TempDir(), weftBare})
	if exitCode != 1 {
		t.Fatalf("Execute(clone <weft-url>) = %d; want 1\noutput: %s", exitCode, out.String())
	}

	result := envelope.RequireErr(t, out.String(), "")
	if result.Error != engineErr.Error() {
		t.Errorf("Execute(clone <weft-url>) error = %q; want the engine's %q", result.Error, engineErr.Error())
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

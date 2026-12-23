// signeddeploy_test.go covers the order of a deploy that signs releases, over a real git checkout and a real build.

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
)

// oldContent is what every installed file holds before a deploy.
const oldContent = "old\n"

// gateRun is one run of the release gate: the lym that ran it and whether it was held to this machine.
type gateRun struct {
	lym       string
	hostLocal bool
}

// deployFixture is a machine a signing deploy runs on: a checkout, an installed plugin and an earlier release.
type deployFixture struct {
	deploy    signedDeploy
	dest      string
	pluginDir string
}

// git runs git in the fixture's checkout and returns its trimmed output.
func (f deployFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=deploy", "-c", "user.email=deploy@example.com",
		"-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = f.deploy.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// writeFile writes content to path, making its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newDeployFixture returns a machine holding a release of serial 1 and no bin directory.
// The commit to deploy and the release gate are the caller's to set.
func newDeployFixture(t *testing.T) deployFixture {
	t.Helper()
	base := t.TempDir()
	state := filepath.Join(base, "state")
	f := deployFixture{deploy: signedDeploy{
		root:       filepath.Join(base, "checkout"),
		home:       filepath.Join(base, "home"),
		dirs:       lymrelease.UserDirs(state),
		deployLock: filepath.Join(state, "deploy", "running.lock"),
		buildDir:   t.TempDir(),
		destDir:    filepath.Join(base, "bin"),
		program:    buildProgram{pkg: "./cmd/lym", name: binaryName(), cgoEnabled: "0"},
	}}
	f.dest = filepath.Join(f.deploy.destDir, binaryName())
	ref := lymrelease.PluginRef{Marketplace: "loomyard", Name: "ly", Version: "1.0.0"}
	f.pluginDir = lymrelease.PluginCacheDir(f.deploy.home, ref)

	for rel, content := range map[string]string{
		"go.mod":              "module example.com/checkout\n\ngo 1.24\n",
		"cmd/lym/main.go":     "package main\n\nfunc main() {}\n",
		".gitignore":          "ignored.md\n",
		"plugins/ly/skill.md": "tracked\n",
		".claude-plugin/marketplace.json": `{"name":"loomyard","plugins":[` +
			`{"name":"ly","version":"1.0.0","source":"./plugins/ly"}]}`,
	} {
		writeFile(t, filepath.Join(f.deploy.root, filepath.FromSlash(rel)), content)
	}
	f.git(t, "init", "--quiet", "--initial-branch", "main")
	f.git(t, "add", "--all")
	f.git(t, "commit", "--quiet", "--message", "plugin")
	writeFile(t, filepath.Join(f.deploy.root, "plugins", "ly", "ignored.md"), "ignored\n")

	writeFile(t, filepath.Join(f.pluginDir, "old.md"), oldContent)

	if _, err := lymrelease.EnsureKey(f.deploy.dirs); err != nil {
		t.Fatal(err)
	}
	key, _, err := lymrelease.PrivateKey(f.deploy.dirs)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := lymrelease.Sign(lymrelease.Manifest{
		Commit: "0ld", Serial: 1, Platform: lymrelease.ThisPlatform(), Plugin: ref,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.deploy.dirs.ReleaseDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := lymrelease.WriteRelease(f.deploy.dirs.ReleaseDir(), signed, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	return f
}

// checkUntouched reports, under the name step, every part of the fixture's machine that a deploy changed.
func (f deployFixture) checkUntouched(t *testing.T, step string, lymInstalled bool) {
	t.Helper()
	content, err := os.ReadFile(f.dest)
	if lymInstalled && string(content) != oldContent {
		t.Errorf("%s: installed lym = %q (error %v); want it as it was", step, content, err)
	}
	if !lymInstalled && !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s: read of lym in a bin directory without one: %v; want none installed", step, err)
	}
	if _, err := os.Stat(filepath.Join(f.pluginDir, "old.md")); err != nil {
		t.Errorf("%s: installed plugin: %v; want it as it was", step, err)
	}
	if serial, _, err := lymrelease.ReleaseSerial(f.deploy.dirs.ReleaseDir()); err != nil || serial != 1 {
		t.Errorf("%s: release serial = %d, %v; want the earlier release's 1", step, serial, err)
	}
	if running, err := netstate.DeployRunning(f.deploy.deployLock); err != nil || running {
		t.Errorf("%s: DeployRunning() = %t, %v; want the deploy lock free", step, running, err)
	}
}

// checkReleased reports every part of the fixture's machine that is not the deployed commit's.
func (f deployFixture) checkReleased(t *testing.T) {
	t.Helper()
	stamp, err := buildvcs.OfFile(f.dest)
	if err != nil {
		t.Fatalf("read the installed lym's stamp: %v", err)
	}
	if stamp.Revision != f.deploy.commit {
		t.Errorf("installed lym is stamped %q; want %q", stamp.Revision, f.deploy.commit)
	}

	signed, found, err := lymrelease.ReadRelease(f.deploy.dirs.ReleaseDir())
	if err != nil || !found {
		t.Fatalf("ReadRelease() found %t, error %v; want a release", found, err)
	}
	public, err := lymrelease.EnsureKey(f.deploy.dirs)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := lymrelease.Verify(signed, public, lymrelease.ThisPlatform())
	if err != nil {
		t.Fatalf("Verify() error: %v", err)
	}
	if manifest.Commit != f.deploy.commit {
		t.Errorf("release names commit %s; want %s", manifest.Commit, f.deploy.commit)
	}
	if want := (lymrelease.PluginRef{Marketplace: "loomyard", Name: "ly", Version: "1.0.0"}); manifest.Plugin != want {
		t.Errorf("release names plugin %+v; want %+v", manifest.Plugin, want)
	}

	pluginTar, err := os.Open(filepath.Join(f.deploy.dirs.ReleaseDir(), netdirs.ReleasePluginTarFileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pluginTar.Close() })
	unpacked := t.TempDir()
	if _, err := lymrelease.ExtractPluginTar(pluginTar, unpacked); err != nil {
		t.Fatalf("ExtractPluginTar() error: %v", err)
	}
	for place, dir := range map[string]string{"released": unpacked, "installed": f.pluginDir} {
		tree, err := lymrelease.DiskTree(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(tree) != 1 || tree[0].Path != "skill.md" {
			t.Errorf("%s plugin = %+v; want the tracked skill.md alone", place, tree)
		}
		if content, _ := os.ReadFile(filepath.Join(dir, "skill.md")); string(content) != "tracked\n" {
			t.Errorf("%s skill.md = %q; want %q", place, content, "tracked\n")
		}
	}
}

func TestSignedDeploy_InstallsAndSignsOnlyAfterAGreenReleaseGate(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	f := newDeployFixture(t)
	skill := filepath.Join(f.deploy.root, "plugins", "ly", "skill.md")
	// The steps deploy to one machine in turn, and only the last one may change it.
	steps := []struct {
		name         string
		lymInstalled bool
		// duringGate changes the checkout while the release gate runs.
		duringGate  func()
		gateErr     error
		wantErr     string
		wantRelease bool
	}{
		{name: "red gate with no lym installed", gateErr: errors.New("exit status 1"), wantErr: "nothing was installed"},
		{name: "HEAD moved during the gate", lymInstalled: true, duringGate: func() {
			f.git(t, "commit", "--quiet", "--allow-empty", "--message", "landed")
		}},
		{name: "tree changed during the gate", lymInstalled: true, duringGate: func() {
			writeFile(t, skill, "edited\n")
		}, wantErr: "nothing was installed"},
		{name: "green gate with no bin directory", wantRelease: true},
	}
	for _, step := range steps {
		writeFile(t, skill, "tracked\n")
		f.deploy.commit = f.git(t, "rev-parse", "HEAD")
		if step.lymInstalled {
			writeFile(t, f.dest, oldContent)
		} else if err := os.RemoveAll(f.deploy.destDir); err != nil {
			t.Fatal(err)
		}
		var gateRuns []gateRun
		f.deploy.releaseGate = func(lym string, hostLocal bool) error {
			gateRuns = append(gateRuns, gateRun{lym, hostLocal})
			f.checkUntouched(t, step.name+", at the gate", step.lymInstalled)
			if step.duringGate != nil {
				step.duringGate()
			}
			return step.gateErr
		}

		err := f.deploy.run()

		if step.wantErr == "" && err != nil {
			t.Fatalf("%s: run() error: %v", step.name, err)
		}
		if step.wantErr != "" && (err == nil || !strings.Contains(err.Error(), step.wantErr)) {
			t.Fatalf("%s: run() error = %v; want one naming %q", step.name, err, step.wantErr)
		}
		want := gateRun{lym: f.dest}
		if !step.lymInstalled {
			want = gateRun{lym: filepath.Join(f.deploy.buildDir, binaryName()), hostLocal: true}
		}
		if !slices.Equal(gateRuns, []gateRun{want}) {
			t.Errorf("%s: the release gate runs = %+v; want one run %+v", step.name, gateRuns, want)
		}
		if step.wantRelease {
			f.checkReleased(t)
		} else {
			f.checkUntouched(t, step.name, step.lymInstalled)
		}
	}
}

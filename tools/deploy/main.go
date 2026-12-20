// main.go builds and installs lym, mirrors the plugins and gates a production deploy.

package main

import (
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/tools/internal/devbin"
	"github.com/Knatte18/lymnet/lymrelease"
)

func main() {
	dev := flag.Bool("dev", false, "build the working tree as-is into the derived .dev-bin directory instead of deploying to production")
	flag.Parse()

	if err := run(*dev); err != nil {
		fmt.Fprintln(os.Stderr, "deploy:", err)
		os.Exit(1)
	}
}

func run(dev bool) error {
	root, err := devbin.RepoRoot()
	if err != nil {
		return err
	}

	var releaseDirs lymrelease.Dirs
	var signing bool
	var hubs []hubFarm
	var source releaseSource
	if !dev {
		porcelain, err := gitOut(root, "status", "--porcelain")
		if err != nil {
			return fmt.Errorf("git status: %w", err)
		}
		if err := dirtyError(porcelain); err != nil {
			return err
		}
		commit, err := pushedGate(root)
		if err != nil {
			return err
		}
		if err := syncPlugins(root); err != nil {
			return err
		}
		if releaseDirs, err = netstate.ReleaseDirs(); err != nil {
			return err
		}
		if _, signing, err = lymrelease.PrivateKey(releaseDirs); err != nil {
			return err
		}
		if signing {
			// Held from before the install until the deploy ends on any path:
			// a farm call waits out a peer's lack of the installed lym's release only while this lock says one is coming.
			deployLock, err := netstate.DeployLockPath()
			if err != nil {
				return err
			}
			held, err := netstate.HoldDeployLock(deployLock)
			if err != nil {
				return err
			}
			defer held.Release()
			// The hubs are read before the install: a new lym drains every running listener,
			// and a drained listener's record no longer holds its farm.
			if hubs, err = readHubFarms(); err != nil {
				return err
			}
			// The release is read before the build, and signed only while HEAD still names its commit after the release gate.
			// A signed release then names a commit HEAD held both before the build and after the release gate.
			if source, err = readReleaseSource(root, commit); err != nil {
				return err
			}
		}
	}

	destDir, err := resolveDest(dev)
	if err != nil {
		return err
	}

	name := binaryName()
	tag := gitTag(root)

	// Stamp internal/buildinfo.Channel so a dev-installed binary seeds but does not refresh an untouched stencil.
	// Only a production-stamped binary refreshes one.
	ldflags := "-X github.com/Knatte18/loomyard/internal/buildinfo.Channel=production"
	if dev {
		ldflags = "-X github.com/Knatte18/loomyard/internal/buildinfo.Channel=dev"
	}
	program := lymProgram()
	dest := filepath.Join(destDir, program.name)
	err = installBinary(dest, func(out string) error {
		fmt.Printf("Building %s @ %s -> %s\n", program.name, tag, dest)
		build := buildCommand(root, out, ldflags, program)
		build.Stdout, build.Stderr = os.Stdout, os.Stderr
		if err := build.Run(); err != nil {
			return fmt.Errorf("go build %s: %w", program.pkg, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	info, err := os.Stat(dest)
	if err != nil {
		return fmt.Errorf("stat built binary: %w", err)
	}
	fmt.Printf("Deployed %s @ %s  (%d KB)  %s\n", program.name, tag, info.Size()/1024, dest)

	if dev {
		return nil
	}

	pathDirs := filepath.SplitList(os.Getenv("PATH"))
	if !onPath(pathDirs, destDir) {
		fmt.Printf("  WARNING: %s is not on PATH - add it so 'lym' resolves globally.\n", destDir)
	}
	for _, other := range otherLymBinaries(pathDirs, destDir, name, lymMainPackage) {
		fmt.Printf("  WARNING: another %s on PATH: %s - remove it; production lym lives only in %s.\n", name, other, destDir)
	}

	if !signing {
		return nil
	}
	// The release tests run on the installed lym before the release is signed, so a failure leaves no release to send.
	releaseGate := exec.Command(filepath.Join(destDir, name), "gate", "test", "--wait", "--gate", gateslot.ReleaseGateKey)
	releaseGate.Dir = root
	releaseGate.Stdout, releaseGate.Stderr = os.Stdout, os.Stderr
	fmt.Printf("Running the %s gate before signing the release\n", gateslot.ReleaseGateKey)
	if err := releaseGate.Run(); err != nil {
		return fmt.Errorf("lym is installed and no release is written: the %[1]s gate failed: %[2]w; "+
			"way forward: if lym refused the call because the hub's gate.yaml declares no %[3]s, "+
			"declare it from the prime with `lym config gate`; if a test failed, fix it and land the fix; "+
			"then deploy again", gateslot.ReleaseGateKey, err, gateslot.ReleaseGateKeyName())
	}
	head, err := gitOut(root, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("lym is installed and no release is written: git rev-parse HEAD: %w", err)
	}
	err = writeRelease(source, head, releaseDirs, destDir, hubs)
	// A commit landed during the deploy, and failing would halt the caller over a release left to that commit's deploy.
	if errors.Is(err, errCheckoutMoved) {
		fmt.Printf("lym is installed and no release is written: %v\n", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("lym is installed and no release is written: %w", err)
	}
	startListeners(os.Stdout, hubs, func(dir string, argv []string) (string, error) {
		start := exec.Command(filepath.Join(destDir, name), argv...)
		start.Dir = dir
		output, err := start.CombinedOutput()
		return string(output), err
	})
	return nil
}

// buildProgram is the program the deploy installs: its main package, installed file name and CGO_ENABLED value.
// A program with build tags is built with them and with -trimpath, and its link flags follow the deploy's own.
type buildProgram struct {
	pkg        string
	name       string
	cgoEnabled string
	buildTags  string
	linkFlags  string
}

// The build settings that link a cgo program statically.
// The tags keep name and user lookups in Go, since a static C library cannot load the modules those lookups need.
const (
	staticBuildTags = "netgo,osusergo"
	staticLinkFlags = "-linkmode external -extldflags -static"
)

// lymProgram returns the lym build a deploy installs, the same for a production and a dev deploy.
// Either build also serves as the gate farm's server, which runs it on a machine whose C library may differ.
func lymProgram() buildProgram {
	// lym links quarry's tree-sitter grammars through cgo, so cgo is pinned on:
	// an environment that has disabled it must fail at the compiler, not produce a binary silently missing that linkage.
	lym := buildProgram{pkg: "./cmd/lym", name: binaryName(), cgoEnabled: "1"}
	// Apple's linker links no static executable, so a macOS lym links its C library dynamically.
	if runtime.GOOS != "darwin" {
		lym.buildTags, lym.linkFlags = staticBuildTags, staticLinkFlags
	}
	return lym
}

// buildCommand returns the `go build` of program in the module at root, writing the binary to out.
func buildCommand(root, out, ldflags string, program buildProgram) *exec.Cmd {
	args := []string{"build", "-o", out}
	if program.buildTags != "" {
		args = append(args, "-trimpath", "-tags", program.buildTags)
	}
	if program.linkFlags != "" {
		ldflags += " " + program.linkFlags
	}
	build := exec.Command("go", append(args, "-ldflags", ldflags, program.pkg)...)
	build.Dir = root
	build.Env = append(os.Environ(), "CGO_ENABLED="+program.cgoEnabled)
	return build
}

// installBinary has build write the binary to a temporary file beside dest and renames it over dest,
// so a process starting or running the old binary never finds dest open for writing, which exec refuses with ETXTBSY.
// The rename stays on dest's filesystem, where it replaces the directory entry at once,
// and a running process keeps the old file.
// A failed build or rename removes the temporary file and leaves dest as it was.
func installBinary(dest string, build func(out string) error) error {
	tmp := filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".deploy-"+strconv.Itoa(os.Getpid()))
	if err := build(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("install the built binary over %s: %w", dest, err)
	}
	return nil
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "lym.exe"
	}
	return "lym"
}

// dirtyError refuses a production deploy from a working tree with any change git reports:
// production must be exactly a commit.
func dirtyError(porcelain string) error {
	if strings.TrimSpace(porcelain) == "" {
		return nil
	}
	return fmt.Errorf("working tree is dirty; commit or stash before deploying to production:\n%s", porcelain)
}

// workBranch is where all work lands, and the only branch production deploys from.
const workBranch = "main"

// lymMainPackage is the main package path lym's Go build info carries:
// it tells a copy of lym on PATH from a foreign program of the same name.
const lymMainPackage = "github.com/Knatte18/loomyard/cmd/lym"

// pushedGate fetches origin, refuses a HEAD that is not on origin's workBranch, and returns the HEAD it checked;
// production only ever runs pushed work.
func pushedGate(root string) (string, error) {
	if _, err := gitOut(root, "fetch", "--quiet", "origin"); err != nil {
		return "", fmt.Errorf("git fetch origin: %w", err)
	}
	head, err := gitOut(root, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	isAncestor := exec.Command("git", "merge-base", "--is-ancestor", head, "origin/"+workBranch)
	isAncestor.Dir = root
	if isAncestor.Run() != nil {
		return "", fmt.Errorf("HEAD %s is not on origin/%s; push it to %s before deploying to production", head, workBranch, workBranch)
	}
	return head, nil
}

// resolveDest picks the install directory: .dev-bin for dev, the Go bin dir for production.
func resolveDest(dev bool) (string, error) {
	if dev {
		return devbin.Dir()
	}
	return goBinDir()
}

// goBinDir returns the production install directory: GOBIN or GOPATH/bin.
func goBinDir() (string, error) {
	if b := goEnv("GOBIN"); b != "" {
		return b, nil
	}
	gp := goEnv("GOPATH")
	if gp == "" {
		return "", fmt.Errorf("GOBIN and GOPATH both empty; set one with `go env -w`")
	}
	return filepath.Join(filepath.SplitList(gp)[0], "bin"), nil
}

func goEnv(name string) string {
	out, _ := exec.Command("go", "env", name).Output()
	return strings.TrimSpace(string(out))
}

// marketplace is the subset of .claude-plugin/marketplace.json the plugin sync reads.
type marketplace struct {
	Name    string              `json:"name"`
	Plugins []marketplacePlugin `json:"plugins"`
}

// marketplacePlugin is one plugin entry of the marketplace.
type marketplacePlugin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source"`
}

// readMarketplace reads the marketplace of the repository at root.
func readMarketplace(root string) (marketplace, error) {
	data, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "marketplace.json"))
	if err != nil {
		return marketplace{}, err
	}
	return parseMarketplace(data)
}

func parseMarketplace(data []byte) (marketplace, error) {
	var m marketplace
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("parse marketplace.json: %w", err)
	}
	if m.Name == "" {
		return m, fmt.Errorf("marketplace.json has no name")
	}
	return m, nil
}

// syncPlugins mirrors each installed plugin's git-tracked files into its Claude Code cache directory:
// <home>/.claude/plugins/cache/<marketplace>/<plugin>/<version>.
// `/plugin update` is version-gated and skips an unchanged version,
// so this mirrors regardless of version.
// A plugin not yet installed is skipped with the install command to run.
func syncPlugins(root string) error {
	m, err := readMarketplace(root)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	for _, p := range m.Plugins {
		target := lymrelease.PluginCacheDir(home, lymrelease.PluginRef{Marketplace: m.Name, Name: p.Name, Version: p.Version})
		if !dirExists(target) {
			fmt.Printf("Skipped (not installed): %s@%s -- run '/plugin install %s@%s' first.\n", p.Name, m.Name, p.Name, m.Name)
			continue
		}
		sourceRel := filepath.ToSlash(filepath.Clean(p.Source))
		listing, err := gitOut(root, "ls-files", "-z", "--", sourceRel)
		if err != nil {
			return fmt.Errorf("git ls-files %s: %w", sourceRel, err)
		}
		files := strings.FieldsFunc(listing, func(r rune) bool { return r == 0 })
		if err := lymrelease.MirrorFiles(root, sourceRel, files, target); err != nil {
			return fmt.Errorf("sync %s: %w", p.Name, err)
		}
		fmt.Printf("Synced plugin: %s@%s (%s)\n", p.Name, m.Name, p.Version)
	}
	return nil
}

// otherLymBinaries returns the files called name on PATH whose Go build info names mainPackage, in PATH order.
// It leaves out destDir and the production binary itself.
// A copy that shadows or is shadowed by the production binary is a stale install waiting to be run by mistake.
// A foreign program of the same name is skipped.
// A file reached through a linked directory is reported once, under the first PATH entry that reaches it.
// The production binary is never reported, even when a linked directory reaches it.
func otherLymBinaries(pathDirs []string, destDir, name, mainPackage string) []string {
	var found []string
	seenDirs := map[string]bool{normDir(destDir): true}
	seenFiles := map[string]bool{}
	if resolved, err := filepath.EvalSymlinks(filepath.Join(destDir, name)); err == nil {
		seenFiles[resolved] = true
	}
	for _, d := range pathDirs {
		key := normDir(d)
		if d == "" || seenDirs[key] {
			continue
		}
		seenDirs[key] = true
		p := filepath.Join(d, name)
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil || seenFiles[resolved] {
			continue
		}
		seenFiles[resolved] = true
		if bi, err := buildinfo.ReadFile(p); err == nil && bi.Path == mainPackage {
			found = append(found, p)
		}
	}
	return found
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// gitTag returns the short HEAD SHA, suffixed " (dirty)" if tree is dirty.
func gitTag(root string) string {
	sha, err := gitOut(root, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "unknown"
	}
	if st, _ := gitOut(root, "status", "--porcelain"); st != "" {
		sha += " (dirty)"
	}
	return sha
}

func gitOut(root string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// normDir folds case and trailing separators so PATH entries compare the way the OS resolves them.
func normDir(dir string) string {
	return strings.ToLower(strings.TrimRight(dir, `\/`))
}

// onPath reports whether dir is among pathDirs.
func onPath(pathDirs []string, dir string) bool {
	want := normDir(dir)
	for _, p := range pathDirs {
		if normDir(p) == want {
			return true
		}
	}
	return false
}

// main.go builds and installs lym, mirrors the plugins and gates a production deploy.

package main

import (
	"debug/buildinfo"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/tools/internal/devbin"
	"github.com/Knatte18/lymnet/lymrelease"
)

// main deploys to production, or with -dev builds the working tree's lym into the derived .dev-bin directory.
func main() {
	dev := flag.Bool("dev", false, "build the working tree as-is into the derived .dev-bin directory instead of deploying to production")
	flag.Parse()

	if err := run(*dev); err != nil {
		fmt.Fprintln(os.Stderr, "deploy:", err)
		os.Exit(1)
	}
}

// run deploys the repository's checkout to production, or with dev set builds it as-is into the .dev-bin directory.
func run(dev bool) error {
	root, err := devbin.RepoRoot()
	if err != nil {
		return err
	}

	destDir, err := resolveDest(dev)
	if err != nil {
		return err
	}
	// Stamp internal/buildinfo.Channel so a dev-installed binary seeds but does not refresh an untouched stencil.
	// Only a production-stamped binary refreshes one.
	// A dev build also carries the checkout it is made from, which tells it the hubs it may write.
	if dev {
		checkout, err := checkoutFlag(root)
		if err != nil {
			return err
		}
		return buildAndInstall(root, destDir, "-X github.com/Knatte18/loomyard/internal/buildinfo.Channel=dev "+checkout)
	}
	return deployProduction(root, destDir, "-X github.com/Knatte18/loomyard/internal/buildinfo.Channel=production")
}

// checkoutFlag returns the linker flag that stamps a build with the checkout at root, its links resolved.
// The flag is quoted as the linker flag list reads it, so a path holding both quote characters has none.
func checkoutFlag(root string) (string, error) {
	checkout, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve the checkout %s: %w", root, err)
	}
	if !strings.Contains(checkout, "'") {
		return "-X 'github.com/Knatte18/loomyard/internal/buildinfo.Checkout=" + checkout + "'", nil
	}
	if strings.Contains(checkout, `"`) {
		return "", fmt.Errorf("the checkout path %s holds both a single and a double quote, which the build cannot stamp; move the checkout to a path without them", checkout)
	}
	return `-X "github.com/Knatte18/loomyard/internal/buildinfo.Checkout=` + checkout + `"`, nil
}

// deployProduction deploys the checkout at root, which must be clean and pushed, with lym going into destDir.
// It signs a release when this machine holds a release key.
func deployProduction(root, destDir, ldflags string) error {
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
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dirs, err := netstate.ReleaseDirs()
	if err != nil {
		return err
	}
	_, signing, err := lymrelease.PrivateKey(dirs)
	if err != nil {
		return err
	}
	if !signing {
		if err := syncPlugins(root, home); err != nil {
			return err
		}
		if err := buildAndInstall(root, destDir, ldflags); err != nil {
			return err
		}
		warnOfOtherLyms(destDir, binaryName())
		return nil
	}

	deployLock, err := netstate.DeployLockPath()
	if err != nil {
		return err
	}
	defer lymtemp.Remove()
	buildDir, err := lymtemp.MkdirTemp("deploy-")
	if err != nil {
		return err
	}
	return signedDeploy{
		root:        root,
		commit:      commit,
		home:        home,
		dirs:        dirs,
		deployLock:  deployLock,
		buildDir:    buildDir,
		destDir:     destDir,
		program:     lymProgram(),
		ldflags:     ldflags,
		releaseGate: func(lym string, hostLocal bool) error { return runReleaseGate(root, lym, hostLocal) },
	}.run()
}

// buildAndInstall builds lym from the checkout at root with ldflags and installs it in destDir.
func buildAndInstall(root, destDir, ldflags string) error {
	program := lymProgram()
	tag := gitTag(root)
	dest := filepath.Join(destDir, program.name)
	err := installBinary(dest, func(out string) error {
		fmt.Printf("Building %s @ %s -> %s\n", program.name, tag, dest)
		return buildInto(root, out, ldflags, program)
	})
	if err != nil {
		return err
	}
	return reportInstall(tag, dest)
}

// buildInto builds program in the module at root, writes the binary to out and prints what the build prints.
func buildInto(root, out, ldflags string, program buildProgram) error {
	build := buildCommand(root, out, ldflags, program)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("go build %s: %w", program.pkg, err)
	}
	return nil
}

// reportInstall prints that the binary at dest was installed from the commit tag names.
func reportInstall(tag, dest string) error {
	info, err := os.Stat(dest)
	if err != nil {
		return fmt.Errorf("stat built binary: %w", err)
	}
	fmt.Printf("Deployed %s @ %s  (%d KB)  %s\n", filepath.Base(dest), tag, info.Size()/1024, dest)
	return nil
}

// warnOfOtherLyms prints a warning when destDir is not on PATH, and one for each other lym called name there.
func warnOfOtherLyms(destDir, name string) {
	pathDirs := filepath.SplitList(os.Getenv("PATH"))
	if !onPath(pathDirs, destDir) {
		fmt.Printf("  WARNING: %s is not on PATH - add it so 'lym' resolves globally.\n", destDir)
	}
	for _, other := range otherLymBinaries(pathDirs, destDir, name, lymMainPackage) {
		fmt.Printf("  WARNING: another %s on PATH: %s - remove it; production lym lives only in %s.\n", name, other, destDir)
	}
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
// Either build is also for a gate farm's server, on a machine whose C library may differ.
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

// installBinary has build write a binary to the path out and installs that binary as dest.
// A process running the old binary keeps the old file.
// A failure leaves dest as it was.
func installBinary(dest string, build func(out string) error) error {
	// A process starting or running the old binary must never find dest open for writing,
	// which exec refuses with ETXTBSY.
	// The rename stays on dest's filesystem, where it replaces the directory entry at once.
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

// binaryName returns lym's file name on this operating system.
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

// pushedGate fetches origin, refuses a HEAD that is not on origin's work branch, and returns the HEAD it checked;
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

// goEnv returns the Go toolchain's setting called name, or an empty string when there is none.
func goEnv(name string) string {
	out, _ := exec.Command("go", "env", name).Output()
	return strings.TrimSpace(string(out))
}

// marketplace is a subset of .claude-plugin/marketplace.json: its name and its plugins.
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

// parseMarketplace returns the marketplace in data, the content of a marketplace.json that has a name.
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

// syncPlugins mirrors each installed plugin's git-tracked files at root into its Claude Code cache directory:
// <home>/.claude/plugins/cache/<marketplace>/<plugin>/<version>.
// It mirrors regardless of version.
// A plugin not yet installed is skipped with the install command to run.
func syncPlugins(root, home string) error {
	m, err := readMarketplace(root)
	if err != nil {
		return err
	}

	// `/plugin update` is version-gated and skips an unchanged version, so no version is skipped here.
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
// It leaves out destDir.
// A copy that shadows or is shadowed by the production binary is a stale install waiting to be run by mistake.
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

// dirExists reports whether p is a directory.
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

// gitOut runs git with args in root and returns its standard output with surrounding white space trimmed.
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

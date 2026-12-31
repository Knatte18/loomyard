// listing.go lists the packages of a module with `go list`.
// It keeps each listing while the environment and the module's Go source, module and workspace files stay as they were.

package impactset

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/logger"
)

// goListFormat is the `go list -f` template for one NUL-terminated record per package.
// Fields are tab-separated, the list error last,
// and the imports within one field are joined by a semicolon.
const goListFormat = `{{.ImportPath}}{{"\t"}}{{.Dir}}{{"\t"}}{{join .Imports ";"}}{{"\t"}}{{join .TestImports ";"}}{{"\t"}}{{join .XTestImports ";"}}{{"\t"}}{{.Incomplete}}{{"\t"}}{{with .Error}}{{.Err}}{{end}}{{"\x00"}}`

// goListPipeWait bounds the wait for the output of `go list` once the command has ended.
const goListPipeWait = 2 * time.Second

// listedPackage is one package of a module as `go list` reports it under every tier tag.
type listedPackage struct {
	importPath string
	// dir is the absolute directory, empty when the package was not found.
	dir string
	// imports are those of the package's own files, and testImports those of its in-package and external test files.
	imports     []string
	testImports []string
	// incomplete is set when the package or one of its dependencies failed to load.
	incomplete bool
	// listError says why the package itself failed to load, and is empty when it did not.
	listError string
}

// keptListing is a listing in which every package loaded, with the fingerprint of the files it was read from.
type keptListing struct {
	fingerprint uint64
	packages    []listedPackage
}

// listings holds the newest listing of each module directory in which every package loaded.
var listings = struct {
	sync.Mutex
	byDir map[string]keptListing
}{byDir: map[string]keptListing{}}

// fingerprintSeed makes the fingerprints of one process comparable.
var fingerprintSeed = maphash.MakeSeed()

// listModule returns the packages of the module at the absolute directory moduleDir, under the tier tags.
// It also reports whether every one of them loaded; one that did not stays listed.
// The caller changes nothing in the result.
// A cancelled ctx kills a stalled `go list`.
func listModule(ctx context.Context, moduleDir string) (packages []listedPackage, loaded bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	env := gocmdenv.LocalReadOnly(nil)
	before, readable := listingFingerprint(moduleDir, env)
	if readable {
		listings.Lock()
		kept, found := listings.byDir[moduleDir]
		listings.Unlock()
		if found && kept.fingerprint == before {
			return kept.packages, true, nil
		}
	}
	packages, messages, err := runGoList(ctx, moduleDir, env, "-e")
	if err != nil {
		return nil, false, err
	}
	loaded = messages == "" && !slices.ContainsFunc(packages, func(listed listedPackage) bool {
		return listed.dir == "" || listed.incomplete || listed.listError != ""
	})
	if !loaded || !readable {
		return packages, loaded, nil
	}
	// A file written while go read the module leaves it unknown which of the two versions the listing shows.
	if after, readable := listingFingerprint(moduleDir, env); readable && after == before {
		listings.Lock()
		listings.byDir[moduleDir] = keptListing{fingerprint: before, packages: packages}
		listings.Unlock()
	}
	return packages, loaded, nil
}

// listLoadedModule returns the packages of the module at the absolute directory moduleDir, under the tier tags.
// Every one of them loaded.
// The caller changes nothing in the result.
// A cancelled ctx kills a stalled `go list`.
func listLoadedModule(ctx context.Context, moduleDir string) ([]listedPackage, error) {
	if packages, loaded, err := listModule(ctx, moduleDir); err == nil && loaded {
		return packages, nil
	}
	// Without `-e` go itself judges the failure and words its cause.
	packages, _, err := runGoList(ctx, moduleDir, gocmdenv.LocalReadOnly(nil))
	return packages, err
}

// runGoList runs `go list` with flags over every package of the module at moduleDir, in the environment env.
// It returns the packages and what the command wrote to stderr.
func runGoList(ctx context.Context, moduleDir string, env []string, flags ...string) (packages []listedPackage, messages string, err error) {
	args := slices.Concat([]string{"list"}, flags, []string{"-tags", "tier0,tier1,tier2,tier3", "-f", goListFormat, "./..."})
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir, cmd.Env = moduleDir, env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = goListPipeWait
	logger.Info("impactset: spawning go list", "dir", moduleDir)
	err = cmd.Run()
	logger.Info("impactset: go list exited", "dir", moduleDir, "err", err)
	messages = strings.TrimSpace(stderr.String())
	// ErrWaitDelay means go exited 0 and only a program it left behind still held the output.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, messages, fmt.Errorf("%w: %s", err, messages)
		}
		return nil, messages, err
	}
	return parseGoList(stdout.String()), messages, nil
}

// parseGoList reads `go list -f goListFormat` output into packages.
func parseGoList(output string) []listedPackage {
	var packages []listedPackage
	for _, record := range strings.Split(output, "\x00") {
		fields := strings.SplitN(strings.TrimPrefix(record, "\n"), "\t", 7)
		if len(fields) != 7 {
			continue
		}
		packages = append(packages, listedPackage{
			importPath:  fields[0],
			dir:         fields[1],
			imports:     splitImports(fields[2]),
			testImports: append(splitImports(fields[3]), splitImports(fields[4])...),
			incomplete:  fields[5] == "true",
			listError:   strings.TrimSpace(fields[6]),
		})
	}
	return packages
}

// splitImports returns the import paths of a semicolon-joined list, nil when the list is empty.
func splitImports(joined string) []string {
	if joined == "" {
		return nil
	}
	return strings.Split(joined, ";")
}

// listingFingerprint returns a hash of env and of each Go source, module and workspace file under moduleDir.
// It covers their paths and contents, nested modules included.
// Names that open with a dot or an underscore are passed over.
// It reports false when one of those files or a directory cannot be read.
func listingFingerprint(moduleDir string, env []string) (uint64, bool) {
	var hash maphash.Hash
	hash.SetSeed(fingerprintSeed)
	add := func(text string) {
		maphash.WriteComparable(&hash, len(text))
		hash.WriteString(text)
	}
	for _, entry := range env {
		add(entry)
	}
	// The root is opened as a file system, since a walk from a path does not follow a link there.
	tree := os.DirFS(moduleDir)
	err := fs.WalkDir(tree, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if file != "." && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !decidesListing(name) {
			return nil
		}
		content, err := fs.ReadFile(tree, file)
		if err != nil {
			return err
		}
		add(file)
		maphash.WriteComparable(&hash, len(content))
		hash.Write(content)
		return nil
	})
	return hash.Sum64(), err == nil
}

// decidesListing reports whether a file of that base name is a Go source, module or workspace file.
func decidesListing(name string) bool {
	return filepath.Ext(name) == ".go" || slices.Contains([]string{goModFile, "go.sum", "go.work", "go.work.sum"}, name)
}

// agentcache.go creates the agent cache of a hub, one directory under the user's home.
// The hub's tented starts write their build and package caches in it.
// It resolves the variables of the hub's language that place those caches there.
// It follows no link a session could have left there.

package tenting

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// PlaceholderAgentCache is the agent cache of the agent's hub, one directory every start of the hub writes.
const PlaceholderAgentCache = "agent_cache"

// ErrNeedsOperator marks a refusal of a start that only the operator clears.
var ErrNeedsOperator = errors.New("the start waits on the operator")

// AgentCacheDir returns the agent cache of the hub whose Bolt checkout is boltDir, under the home directory home.
// Every start of one hub gets the same directory, and two hubs get two.
// It fails when the hub directory is no absolute path.
func AgentCacheDir(boltDir, home string) (string, error) {
	hash, err := standalonestate.Hash8(filepath.Dir(boltDir))
	if err != nil {
		return "", fmt.Errorf("tenting: name the agent cache of the hub of %s: %w", boltDir, err)
	}
	return filepath.Join(lymdirs.AgentCacheRoot(home), hash), nil
}

// CreateAgentCache creates, when absent, the agent cache of the hub at boltDir, where the hub's policy declares it.
// It also creates each directory in the cache that a tent setting of the hub's language names.
// It serves a caller that lists the folders that exist before it resolves the start's confinement.
// home answers the user's home directory.
// An empty boltDir, for a start outside a hub, creates nothing.
// It fails when the grants file cannot be read or parsed, or when the hub's gate config does not load.
// It also fails when the home cannot be found or a directory cannot be created.
// A link beneath the cache's root is an error matching ErrNeedsOperator, and nothing is created beneath it.
func CreateAgentCache(boltDir string, home func() (string, error)) error {
	if boltDir == "" {
		return nil
	}
	sections, err := readGrantsSections(ConfigDirOf(boltDir))
	if err != nil {
		return err
	}
	if !sections.declared[PlaceholderAgentCache] {
		return nil
	}
	dir, homeDir, err := createHubAgentCache(boltDir, home)
	if err != nil {
		return err
	}
	_, _, err = tentSettings(boltDir, dir, homeDir)
	return err
}

// createHubAgentCache creates, when absent, the agent cache of the hub at boltDir.
// It answers the cache's path and the home directory it lies under, which home answers.
func createHubAgentCache(boltDir string, home func() (string, error)) (dir, homeDir string, err error) {
	homeDir, err = home()
	if err != nil {
		return "", "", fmt.Errorf("tenting: find the home directory the agent cache lies under: %w; way forward: set HOME", err)
	}
	dir, err = AgentCacheDir(boltDir, homeDir)
	if err != nil {
		return "", "", err
	}
	if err := ensureBeneath(lymdirs.AgentCacheRoot(homeDir), dir); err != nil {
		return "", "", err
	}
	return dir, homeDir, nil
}

// tentSettings answers the variables every tented start of the hub at boltDir sets for the hub's language.
// It also answers their names in order.
// cache is the hub's agent cache under the home directory home.
// A setting placed in the cache has its directory created there.
// A setting that names a path under the home is left out while that path does not exist.
// A hub whose gate config is not written has no language, so it answers none.
// It fails when the gate config does not load or a directory in the cache cannot be created.
// A link there is an error matching ErrNeedsOperator, and nothing is created beneath it.
func tentSettings(boltDir, cache, home string) (map[string]string, []string, error) {
	cfg, err := gateslot.LoadConfig(configengine.Dirs{Board: boltDir})
	if errors.Is(err, gateslot.ErrConfigAbsent) {
		return nil, nil, nil
	}
	if err != nil {
		wayForward := ""
		if !strings.Contains(err.Error(), "way forward:") {
			wayForward = "; way forward: fix the gate config file the error names from a host shell, then start again"
		}
		return nil, nil, fmt.Errorf("tenting: read the tent settings from the gate config of the hub at %s: %w%s", boltDir, err, wayForward)
	}
	return RowTentSettings(cfg.Language(), lymdirs.AgentCacheRoot(home), cache, home)
}

// RowTentSettings answers the variables every tented start of a hub of row sets, and their names in order.
// cache is the agent cache the settings place their directories in; it lies beneath cacheRoot.
// A setting placed in the cache has its directory created there, and each missing directory from cacheRoot down.
// A setting that names a path under the home directory home is left out while that path does not exist.
// It fails when a directory in the cache cannot be created.
// A link beneath cacheRoot is an error matching ErrNeedsOperator, and nothing is created beneath it.
func RowTentSettings(row langtable.Row, cacheRoot, cache, home string) (map[string]string, []string, error) {
	settings := row.Tent.Settings
	env := map[string]string{}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		value := settings[name]
		if rest, ok := strings.CutPrefix(value, langtable.AgentCachePlaceholder); ok {
			value = filepath.Join(cache, rest)
			if err := ensureBeneath(cacheRoot, value); err != nil {
				return nil, nil, fmt.Errorf("tenting: create the directory of the tent setting %s: %w", name, err)
			}
		} else if below, ok := strings.CutPrefix(value, "~/"); ok {
			value = filepath.Join(home, below)
			if _, err := os.Stat(value); err != nil {
				continue
			}
		}
		env[name] = value
		names = append(names, name)
	}
	return env, names, nil
}

// ensureBeneath creates dir, which lies beneath root, and each missing directory between the two.
// root is created first where absent, and a link at root or above it is followed.
// The refusals name root as the directory that holds the agent caches.
// Beneath root no link is followed.
// A component that is a link or no directory is an error matching ErrNeedsOperator.
// Nothing is created beneath such a component.
// It panics when dir does not lie beneath root.
func ensureBeneath(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		panic(fmt.Sprintf("tenting: %s does not lie beneath %s", dir, root))
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("tenting: create %s, which holds the agent caches: %w; way forward: make its parent directory writable for this user", root, err)
	}
	path := root
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		path = filepath.Join(path, name)
		// Mkdir follows no link: anything already at the path answers that it exists.
		if err := os.Mkdir(path, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("tenting: create %s in the agent cache: %w; way forward: make its parent directory writable for this user", path, err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("tenting: read %s in the agent cache: %w; way forward: make its parent directory readable for this user", path, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("tenting: %w: %s in the agent cache is a link or no directory; way forward: remove it from a host shell, since a re-approval does not clear it", ErrNeedsOperator, path)
		}
	}
	return nil
}

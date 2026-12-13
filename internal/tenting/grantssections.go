// grantssections.go reads the sections of a grants file that an agent's start acts on before tenter reads the file.
// It also creates the Go caches the file's env section points the started program at.

package tenting

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/tenter"
	"gopkg.in/yaml.v3"
)

// The variables of a grants file's env.set whose values name the Go caches the started program builds with.
const (
	goBuildCacheEnv  = "GOCACHE"
	goModuleCacheEnv = "GOMODCACHE"
)

// grantsSections holds what an agent's start reads from a grants file before tenter reads it.
type grantsSections struct {
	// declared holds the name of each placeholder the file declares.
	declared map[string]bool
	// gitCheck reports that the file holds a `git_check` section; one whose value is null holds none.
	gitCheck bool
	// envSet maps each variable the file's env.set gives the started program to its value, as the file writes it.
	envSet map[string]string
}

// readGrantsSections answers the placeholders, the `git_check` section and the env.set of the grants file in configDir.
// It reads those sections alone and leaves every other check of the file to tenter.
// A missing config directory or grants file declares nothing and holds no section.
// Tenter refuses the start that finds either one missing.
func readGrantsSections(configDir string) (grantsSections, error) {
	path := filepath.Join(configDir, grantsFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return grantsSections{declared: map[string]bool{}}, nil
	}
	if err != nil {
		return grantsSections{}, fmt.Errorf("tenting: read %s: %w; way forward: make the file readable", path, err)
	}
	var file struct {
		Placeholders map[string]yaml.Node `yaml:"placeholders"`
		GitCheck     yaml.Node            `yaml:"git_check"`
		Env          struct {
			Set map[string]string `yaml:"set"`
		} `yaml:"env"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return grantsSections{}, fmt.Errorf("tenting: parse %s: %w; way forward: fix the file, then approve it with %s", path, err, Confinement{ConfigDir: configDir}.ApproveLine())
	}
	declared := make(map[string]bool, len(file.Placeholders))
	for name := range file.Placeholders {
		declared[name] = true
	}
	return grantsSections{
		declared: declared,
		gitCheck: !file.GitCheck.IsZero() && file.GitCheck.ShortTag() != "!!null",
		envSet:   file.Env.Set,
	}, nil
}

// CreateGoCaches creates, when absent, the Go caches the policy of the hub at boltDir points a started program at.
// They are the directories GOCACHE and GOMODCACHE name in the policy's env.set, an opening `~/` standing for the home.
// It serves a caller that lists the folders that exist before it resolves the start's confinement.
// An empty boltDir, for a start outside a hub, creates nothing.
// It fails when the grants file cannot be read or parsed, or a cache cannot be created.
func CreateGoCaches(boltDir string) error {
	if boltDir == "" {
		return nil
	}
	sections, err := readGrantsSections(ConfigDirOf(boltDir))
	if err != nil {
		return err
	}
	return createGoCaches(sections.envSet, os.UserHomeDir)
}

// createGoCaches creates, when absent, the directory each Go cache variable of envSet names.
// tenter gives a grant on a missing path no rule, so go inside the start could not open a cache nobody made.
// A value is expanded as tenter expands it, an opening `~/` standing for the directory home answers.
// A value that is no absolute path once expanded is left to go, which refuses it.
// home is called only when envSet names a Go cache.
// It fails when the home directory cannot be found or a directory cannot be created.
func createGoCaches(envSet map[string]string, home func() (string, error)) error {
	caches := map[string]string{}
	for _, name := range []string{goBuildCacheEnv, goModuleCacheEnv} {
		if value, found := envSet[name]; found {
			caches[name] = value
		}
	}
	if len(caches) == 0 {
		return nil
	}
	homeDir, err := home()
	if err != nil {
		return fmt.Errorf("tenting: find the home directory the policy's Go caches lie under: %w; way forward: set HOME", err)
	}
	expanded := tenter.ExpandEnvSet(tenter.EnvPolicy{Set: caches}, tenter.GrantPlaces{Home: homeDir}).Set
	for _, name := range slices.Sorted(maps.Keys(expanded)) {
		dir := expanded[name]
		if !filepath.IsAbs(dir) {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("tenting: create %s, the Go cache the policy's %s names: %w; way forward: make its parent directory writable for this user", dir, name, err)
		}
	}
	return nil
}

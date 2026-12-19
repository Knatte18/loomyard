// grantssections.go reads the sections of a grants file that lym acts on itself for a start under that file:
// an agent's start, its agent cache included, and a host git child for env.keep.

package tenting

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// grantsSections holds what lym reads from a grants file itself:
// for an agent's start before tenter reads the file, and for a host git child the variables env.keep names.
type grantsSections struct {
	// found reports that the config directory holds a grants file.
	found bool
	// declared holds the name of each placeholder the file declares.
	declared map[string]bool
	// gitCheck reports that the file holds a `git_check` section; one whose value is null holds none.
	gitCheck bool
	// envKeep lists the names, or the prefixes ending in `*`, of the variables the file's env.keep passes on.
	envKeep []string
}

// readGrantsSections reads the grants file in configDir.
// It answers the file's placeholders, its `git_check` section and its env.keep.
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
			Keep []string `yaml:"keep"`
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
		found:    true,
		declared: declared,
		gitCheck: !file.GitCheck.IsZero() && file.GitCheck.ShortTag() != "!!null",
		envKeep:  file.Env.Keep,
	}, nil
}

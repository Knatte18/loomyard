// grantssections.go reads the sections of a grants file that lym acts on itself for an agent's start under that file.

package tenting

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// grantsSections holds what lym reads from a grants file itself, for an agent's start before tenter reads the file.
type grantsSections struct {
	// found reports that the config directory holds a grants file.
	found bool
	// declared holds the name of each placeholder the file declares.
	declared map[string]bool
	// gitCheck reports that the file holds a `git_check` section; one whose value is null holds none.
	gitCheck bool
}

// readGrantsSections reads the grants file in configDir.
// It answers the file's placeholders and its `git_check` section.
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
	}, nil
}

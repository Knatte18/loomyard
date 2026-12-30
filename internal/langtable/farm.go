// farm.go checks a row's own farm block and resolves its kind names.

package langtable

import (
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// parseFarm checks a row's own farm block and resolves its kind names.
func parseFarm(spelled farmFile) (Farm, error) {
	toolchain, err := kindNamed("farm toolchain", ToolchainKinds(), spelled.Toolchain)
	if err != nil {
		return Farm{}, err
	}
	dependencies, err := kindNamed("farm dependencies", DependencyKinds(), spelled.Dependencies)
	if err != nil {
		return Farm{}, err
	}
	if len(spelled.Programs) == 0 || slices.Contains(spelled.Programs, "") {
		return Farm{}, fmt.Errorf("its farm programs are %q; want at least one program name and no empty one", spelled.Programs)
	}
	if spelled.VersionPattern == "" {
		return Farm{}, fmt.Errorf("its farm version_pattern is empty; want a regular expression of a toolchain version")
	}
	versionPattern, err := regexp.Compile(spelled.VersionPattern)
	if err != nil {
		return Farm{}, fmt.Errorf("its farm version_pattern %q does not compile (%v); want a regular expression of a toolchain version", spelled.VersionPattern, err)
	}
	if !fs.ValidPath(spelled.ProgramPath) || spelled.ProgramPath == "." {
		return Farm{}, fmt.Errorf("its farm program_path %q; want a slash path inside a distribution", spelled.ProgramPath)
	}
	known := []string{homePlaceholder, tempPlaceholder, rootPlaceholder, toolchainPlaceholder}
	for _, setting := range spelled.RunSettings {
		if name, _, ok := strings.Cut(setting, "="); !ok || name == "" {
			return Farm{}, fmt.Errorf("its farm run setting %q; want NAME=value", setting)
		}
		for _, placeholder := range placeholderPattern.FindAllString(setting, -1) {
			if !slices.Contains(known, placeholder) {
				return Farm{}, fmt.Errorf("its farm run setting %q holds the placeholder %s; want only %s", setting, placeholder, strings.Join(known, ", "))
			}
		}
	}
	if option := spelled.CommandOption; (option.Option == "") != (len(option.Subcommands) == 0) {
		return Farm{}, fmt.Errorf("its farm command_option holds the option %q for the subcommands %q; want both or neither", option.Option, option.Subcommands)
	}
	return Farm{
		Toolchain: toolchain, Programs: spelled.Programs, VersionPattern: versionPattern, ProgramPath: spelled.ProgramPath,
		RunSettings: spelled.RunSettings, GoFlags: spelled.GoFlags, CommandOption: spelled.CommandOption, Prebuilds: spelled.Prebuilds,
		SystemPackages: spelled.SystemPackages, Dependencies: dependencies,
	}, nil
}

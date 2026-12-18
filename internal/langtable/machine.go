// machine.go declares a row's machine block, the programs a machine needs for a hub of the language, and parses it.

package langtable

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

// Machine is a row's machine block: the programs a machine needs for a hub of the language, in table order.
// A language that needs no program has a block with none.
type Machine struct {
	// Programs are the programs the language needs.
	Programs []MachineProgram
}

// MachineProgram is one program a machine needs on PATH for a hub of a language, with the way to get it.
// It names at most one install route, an apt package or an install command.
// One with no route names the hub fact the program must meet, which no check of its presence judges.
type MachineProgram struct {
	// Name is the program's name, looked up on PATH and in BinDir.
	Name string
	// Docs is the link to the program's install page.
	Docs string
	// Apt is the Debian package that installs the program, empty when an install command or no route does.
	Apt string
	// Install is the shell command that installs the program, empty when an apt package or no route does.
	Install string
	// BinDir is the directory under the user's home directory where Install puts the program, a slash path.
	// It is empty for a program with no install command.
	BinDir string
	// Requires is the hub fact the program must meet, such as the release a hub file names.
	// A program with no route always names one.
	Requires string
	// Probe are the arguments a found program is run with; a found program whose probe exits non-zero is missing.
	// It is nil for a program judged present by being found alone.
	Probe []string
	// ProbeEnv are the NAME=value entries added to the environment of the probe's run.
	// An entry can be the switch that keeps a toolchain proxy from installing a toolchain.
	ProbeEnv []string
}

// machineProgramFile is one machine program as it is spelled.
type machineProgramFile struct {
	Name     string   `yaml:"name"`
	Docs     string   `yaml:"docs"`
	Apt      string   `yaml:"apt"`
	Install  string   `yaml:"install"`
	BinDir   string   `yaml:"bin_dir"`
	Requires string   `yaml:"requires"`
	Probe    []string `yaml:"probe"`
	ProbeEnv []string `yaml:"probe_env"`
}

// debianPackagePattern is the form of a Debian package name, which holds no character a batch or shell line reads.
// It refuses a trailing hyphen, which apt-get reads as a request to remove the package.
var debianPackagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*[a-z0-9+.]$`)

// IsDebianPackageName reports whether name has the form of a Debian package name.
// Such a name holds no character a batch or shell line reads, so it may be written into a script.
func IsDebianPackageName(name string) bool {
	return debianPackagePattern.MatchString(name)
}

// parseMachine checks a row's machine block, nil for a row without one.
// It refuses a program with no name or no docs, and one that names both an apt package and an install command.
// It refuses an install command without a bin_dir, and a bin_dir that is no relative slash path.
// It refuses a program with no route and no requires, and an apt value that is no Debian package name.
// It refuses a probe_env entry that is not NAME=value.
func parseMachine(spelled *[]machineProgramFile) (*Machine, error) {
	if spelled == nil {
		return nil, nil
	}
	var programs []MachineProgram
	for _, program := range *spelled {
		if program.Name == "" {
			return nil, fmt.Errorf("its machine block holds a program with no name; want each program named")
		}
		refusal := func(format string, args ...any) error {
			return fmt.Errorf("its machine program %q "+format, append([]any{program.Name}, args...)...)
		}
		switch {
		case program.Docs == "":
			return nil, refusal("has no docs; want a link to its install page")
		case program.Apt != "" && program.Install != "":
			return nil, refusal("names both an apt package and an install command; want at most one")
		case program.Install != "" && program.BinDir == "":
			return nil, refusal("has an install command but no bin_dir; want the directory under the home directory its installer puts it in")
		case program.BinDir != "" && (!fs.ValidPath(program.BinDir) || program.BinDir == "."):
			return nil, refusal("has the bin_dir %q; want a slash path under the home directory", program.BinDir)
		case program.Apt == "" && program.Install == "" && program.Requires == "":
			return nil, refusal("names no apt package, no install command and no requires; want the hub fact a program with no route must meet")
		case program.Apt != "" && !IsDebianPackageName(program.Apt):
			return nil, refusal("names the apt package %q, which is no Debian package name", program.Apt)
		}
		for _, setting := range program.ProbeEnv {
			if name, _, ok := strings.Cut(setting, "="); !ok || name == "" {
				return nil, refusal("has the probe_env entry %q; want NAME=value", setting)
			}
		}
		programs = append(programs, MachineProgram(program))
	}
	return &Machine{Programs: programs}, nil
}

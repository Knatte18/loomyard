// report.go builds the setup report: the hubs' needs, the items in report order and the report's completeness.

package machinesetup

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// The states an item reads.
const (
	// StatePresent is an item this machine holds.
	StatePresent = "present"
	// StateMissing is an item this machine lacks.
	StateMissing = "missing"
	// StateBelowFloor is a program older than the oldest version lym runs on.
	StateBelowFloor = "below floor"
	// StateRefused is a setting or check its owner refuses, with the way forward the owner names.
	StateRefused = "refused"
	// StateNotApplicable is a kernel item on a kernel that cannot enforce tenter.
	// Sessions there start outside tenter whatever the hubs' switches say, so lym needs nothing more of it.
	StateNotApplicable = "n/a"
)

// LanguageFlag is the name of the flag that adds a language row's programs to the report.
const LanguageFlag = "language"

// lymNeeder names lym in the needed-by list of the items lym itself needs.
const lymNeeder = "lym"

// Hub is one live hub of this machine.
type Hub struct {
	// Shortname is the shortname the hub recorded itself under, which names it in an item's needed-by list.
	Shortname string
	// Path is the absolute path of the hub.
	Path string
}

// HubNeeds are the facts of a hub's config the report reads.
type HubNeeds struct {
	// Scoper names the language row the hub's gate runs.
	Scoper string
	// Toolchains name the rows whose toolchains a tier run of the hub needs besides its own.
	Toolchains []string
	// Tenting reports whether the hub starts its sessions inside tenter or with the git shim.
	// Either needs the kernel items, since the shim's writes run through the host's git, which runs inside tenter.
	Tenting bool
}

// Account is one Claude account the machine-wide registry holds.
type Account struct {
	// Number is the account's number.
	Number int
	// LoggedIn reports whether the account's directory holds a login.
	LoggedIn bool
}

// Deps are the seams of every outside read the report makes and of every install step.
// HostDeps fills those that reach this host; a hand-built Deps sets every field.
type Deps struct {
	// LiveHubs returns the hubs the records of hubs list as live.
	LiveHubs func() ([]Hub, error)
	// HubNeeds loads the config of the prime of the hub at hubPath.
	HubNeeds func(hubPath string) (HubNeeds, error)
	// LookPath returns the path of program on PATH, or an error when PATH holds none.
	LookPath func(program string) (string, error)
	// Home returns the user's home directory.
	Home func() (string, error)
	// IsExecutable reports whether an executable file stands at path.
	IsExecutable func(path string) bool
	// Run runs program with args, waits for it and returns its trimmed standard output.
	// The NAME=value entries of env are added to the program's environment.
	Run func(env []string, program string, args ...string) (string, error)
	// GitVersionLine returns the line `git --version` prints.
	GitVersionLine func() (string, error)
	// CheckToken returns nil when a GitHub token resolves and githubclient.ErrTokenUnresolvable when none does.
	// Any other error is a refusal to look, which names its own way forward.
	CheckToken func() error
	// Accounts returns the Claude accounts the machine-wide registry holds.
	Accounts func() ([]Account, error)
	// LandlockABI returns the kernel's Landlock ABI, or the error the kernel answered.
	LandlockABI func() (int, error)
	// LegacyTIOCSTI returns the trimmed content of the kernel's legacy TIOCSTI setting.
	LegacyTIOCSTI func() (string, error)
	// Terminal reports whether both stdin and stdout are a terminal, which an install needs.
	Terminal func() bool
	// Confirm shows the operator the commands an install would run, asks whether to install them and returns the answer.
	Confirm func(commands []string) (string, error)
	// Install runs one install step, program with args, as the operator's user, waits for it and returns its output.
	// The NAME=value entries of env are added to the program's environment.
	Install func(env []string, program string, args ...string) (string, error)
	// Getenv returns the value of this process's environment variable name, empty when it is unset.
	Getenv func(name string) string
}

// Request is what a report checks besides the live hubs' needs.
type Request struct {
	// Table is the language table the hubs' rows and Languages are read from.
	Table langtable.Table
	// Languages name the rows whose programs the report adds, for hubs not on the machine yet.
	Languages []string
}

// Item is one need of lym or a hub, as the report judged it on this machine.
type Item struct {
	// Name names the program, credential or setting.
	Name string `json:"name"`
	// State is one of StatePresent, StateMissing, StateBelowFloor, StateRefused and StateNotApplicable.
	State string `json:"state"`
	// NeededBy names lym, each hub by its shortname, or the --language flag that adds the item.
	NeededBy []string `json:"needed_by"`
	// Detail says what the check found: a version against its floor, a failed probe or a refusal with its way forward.
	Detail string `json:"detail,omitempty"`
	// Fix is the step that brings the item, such as an install, a login or a repair of a file that does not read.
	// For a program found only in its bin_dir it is a new shell.
	Fix string `json:"fix,omitempty"`
	// Requires is the hub fact a program with no route must meet, which no check judges.
	Requires string `json:"requires,omitempty"`
	// Docs is the link to the item's install page.
	Docs string `json:"docs,omitempty"`
	// Line is the item on one line, which the readable summary prints.
	Line string `json:"line"`

	// apt is the package that installs the item, empty when none does.
	apt string
	// install is the command that installs the item, empty when none does.
	install string
	// binDir is the absolute directory the install command puts the program in, empty without one.
	binDir string
	// candidateFloor judges the upstream version of apt's candidate against lym's floor, nil for an item with no floor.
	candidateFloor func(upstreamVersion string) error
}

// summarize fills the item's line: its state and detail, who needs it, and its fix.
// The docs link shows beside a fix, and beside a requires fact whether the item is present or not.
func (i *Item) summarize() {
	parts := []string{i.State}
	if i.Detail != "" {
		parts = append(parts, i.Detail)
	}
	parts = append(parts, "needed by "+strings.Join(i.NeededBy, ", "))
	if i.Fix != "" {
		parts = append(parts, "fix: "+i.Fix)
	}
	if i.Requires != "" {
		parts = append(parts, "requires: "+i.Requires)
	}
	if i.Docs != "" && (i.State != StatePresent || i.Requires != "") {
		parts = append(parts, "docs: "+i.Docs)
	}
	i.Line = strings.Join(parts, "; ")
}

// Result is the setup report.
type Result struct {
	// Items are lym's own items, the hubs' programs, then the report-only items.
	Items []Item `json:"items"`
	// UncheckedHubs name the live hubs whose config did not load, so their programs and kernel items went unchecked.
	UncheckedHubs []string `json:"unchecked_hubs,omitempty"`
	// Warnings are the needs the report could not check, each with its way forward.
	Warnings []string `json:"warnings,omitempty"`
	// InstallCommands are the commands an install runs for the items that need one and have a route, in order.
	InstallCommands []string `json:"install_commands,omitempty"`
	// InstallSkipped says why no install ran while InstallCommands held commands.
	InstallSkipped string `json:"install_skipped,omitempty"`
	// Installed reports that the install ran.
	// Items are then those of the check after it, and empty when that check failed.
	Installed bool `json:"installed,omitempty"`
	// InstallProblems are the items an install left uninstalled or no route on this machine installs.
	InstallProblems []InstallProblem `json:"install_problems,omitempty"`
}

// Complete reports whether every item is present or not applicable, and every live hub's config loaded.
func (r Result) Complete() bool {
	return len(r.UncheckedHubs) == 0 && !slices.ContainsFunc(r.Items, func(item Item) bool {
		return item.State != StatePresent && item.State != StateNotApplicable
	})
}

// programNeed is one program of a row's machine block with everyone who needs it.
type programNeed struct {
	program  langtable.MachineProgram
	neededBy []string
}

// programNeeds are the programs the rows the report reads name, each once, in the order first named.
type programNeeds []programNeed

// add records that needer needs each program of row's machine block.
func (n *programNeeds) add(row langtable.Row, needer string) {
	if row.Machine == nil {
		return
	}
	for _, program := range row.Machine.Programs {
		index := slices.IndexFunc(*n, func(need programNeed) bool { return need.program.Name == program.Name })
		if index < 0 {
			*n = append(*n, programNeed{program: program, neededBy: []string{needer}})
			continue
		}
		if !slices.Contains((*n)[index].neededBy, needer) {
			(*n)[index].neededBy = append((*n)[index].neededBy, needer)
		}
	}
}

// installs reports whether a program the report checks installs through a command.
func (n programNeeds) installs() bool {
	return slices.ContainsFunc(n, func(need programNeed) bool { return need.program.Install != "" })
}

// Report checks every item lym and the live hubs need on this machine, plus the programs of the rows req names.
// It refuses a row name that is no row of req.Table, naming the rows.
// It also refuses a record of hubs or a home directory that does not read.
// A hub whose config does not load is reported in the result, and the other hubs go on.
func Report(d Deps, req Request) (Result, error) {
	for _, name := range req.Languages {
		if _, ok := req.Table.Lookup(name); !ok {
			return Result{}, fmt.Errorf("--%s %s is no row of the language table; way forward: name one of %s",
				LanguageFlag, name, strings.Join(req.Table.Names(), ", "))
		}
	}
	hubs, err := d.LiveHubs()
	if err != nil {
		return Result{}, fmt.Errorf("read the live hubs: %w; way forward: fix the record it names, then run the command again", err)
	}
	home, err := d.Home()
	if err != nil {
		return Result{}, fmt.Errorf("the home directory does not resolve: %w; way forward: set HOME, then run the command again", err)
	}
	result := Result{Items: []Item{}}
	var needs programNeeds
	var tented []string
	for _, hub := range hubs {
		hubNeeds, err := d.HubNeeds(hub.Path)
		if err != nil {
			result.UncheckedHubs = append(result.UncheckedHubs, hub.Shortname)
			result.Warnings = append(result.Warnings, fmt.Sprintf("hub %s: its config does not load, so its programs and kernel items went unchecked; way forward: %v", hub.Shortname, err))
			continue
		}
		for _, name := range append([]string{hubNeeds.Scoper}, hubNeeds.Toolchains...) {
			row, ok := req.Table.Lookup(name)
			if !ok {
				result.Warnings = append(result.Warnings, fmt.Sprintf("hub %s: the farm toolchain %q is no row of the language table, so its programs went unchecked", hub.Shortname, name))
				continue
			}
			needs.add(row, hub.Shortname)
		}
		if hubNeeds.Tenting {
			tented = append(tented, hub.Shortname)
		}
	}
	for _, name := range req.Languages {
		row, _ := req.Table.Lookup(name)
		needs.add(row, "--"+LanguageFlag+" "+name)
	}

	check := checker{d: d, home: home}
	items := check.ownItems(needs.installs())
	for _, need := range needs {
		items = append(items, check.programItem(need))
	}
	items = append(items, check.claudeItem(), check.tokenItem())
	items = append(items, check.accountItems()...)
	if len(tented) > 0 {
		items = append(items, check.kernelItems(tented)...)
	}
	for i := range items {
		items[i].summarize()
	}
	result.Items = items
	return result, nil
}

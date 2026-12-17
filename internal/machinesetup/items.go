// items.go judges each item: lym's own programs, a language row's programs and the report-only items.

package machinesetup

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/toolfloor"
)

// ownProgram is one program lym itself needs, installed through apt.
type ownProgram struct {
	name string
	apt  string
	docs string
	// versionLine returns the line the program at path prints for its version.
	// It is nil for a program judged by presence alone.
	versionLine func(d Deps, path string) (string, error)
	// checkFloor judges the version line against lym's floor, as toolfloor's checks do.
	checkFloor func(versionLine string) (parsed bool, err error)
	// versionLineOf returns the version line the program prints at version, so checkFloor can judge an apt candidate.
	versionLineOf func(version string) string
	// onlyWithInstall makes the program an item only while a checked program installs through a command.
	onlyWithInstall bool
}

// tmuxVersionFlag is the flag tmux prints its version line for.
const tmuxVersionFlag = "-V"

// ownPrograms are the programs lym itself needs, in report order.
var ownPrograms = []ownProgram{
	{
		name: "git", apt: "git", docs: "https://git-scm.com/download/linux",
		versionLine:   func(d Deps, _ string) (string, error) { return d.GitVersionLine() },
		checkFloor:    toolfloor.CheckGit,
		versionLineOf: func(version string) string { return "git version " + version },
	},
	{
		name: "tmux", apt: "tmux", docs: "https://github.com/tmux/tmux/wiki/Installing",
		versionLine:   func(d Deps, path string) (string, error) { return d.Run(nil, path, tmuxVersionFlag) },
		checkFloor:    toolfloor.CheckTmux,
		versionLineOf: func(version string) string { return "tmux " + version },
	},
	{name: "cc", apt: "build-essential", docs: "https://packages.ubuntu.com/noble/build-essential"},
	{name: "gh", apt: "gh", docs: "https://cli.github.com"},
	{name: "curl", apt: "curl", docs: "https://curl.se/download.html", onlyWithInstall: true},
}

// The report-only items' names, and what they print.
const (
	claudeProgram      = "claude"
	claudeDocs         = "https://code.claude.com/docs/en/setup"
	tokenItemName      = "github token"
	tokenFix           = "run `gh auth login`, or set GH_TOKEN"
	accountsItemName   = "claude accounts"
	accountRegistryFix = "fix the account registry file the error names, then run `lym machine setup` again"
	landlockItemName   = "landlock"
	tiocstiItemName    = "dev.tty.legacy_tiocsti"
	firstAccountNumber = 1
)

// checker judges items against one machine's seams and home directory.
type checker struct {
	d    Deps
	home string
}

// aptFix returns the fix of a program apt installs.
func aptFix(apt string) string {
	return fmt.Sprintf("install it with `sudo apt install %s`", apt)
}

// ownItems returns the items of lym's own programs; curl is one only when withInstall holds.
func (c checker) ownItems(withInstall bool) []Item {
	var items []Item
	for _, program := range ownPrograms {
		if program.onlyWithInstall && !withInstall {
			continue
		}
		item := Item{Name: program.name, NeededBy: []string{lymNeeder}, Docs: program.docs, apt: program.apt}
		if program.checkFloor != nil {
			item.candidateFloor = func(upstreamVersion string) error {
				// A candidate whose version does not parse is admitted, as a found program's is.
				_, err := program.checkFloor(program.versionLineOf(upstreamVersion))
				return err
			}
		}
		path, err := c.d.LookPath(program.name)
		switch {
		case err != nil:
			item.State, item.Fix = StateMissing, aptFix(program.apt)
		case program.versionLine == nil:
			item.State = StatePresent
		default:
			item.State, item.Detail = c.judgeVersion(program, path)
			if item.State != StatePresent {
				item.Fix = aptFix(program.apt)
			}
		}
		items = append(items, item)
	}
	return items
}

// judgeVersion runs a found program for its version line and judges the line against lym's floor.
// A line that does not parse is present and says so, since the floor check admits it.
func (c checker) judgeVersion(program ownProgram, path string) (state, detail string) {
	line, err := program.versionLine(c.d, path)
	if err != nil {
		return StateMissing, fmt.Sprintf("its version does not read: %v", err)
	}
	parsed, err := program.checkFloor(line)
	var floor *toolfloor.FloorError
	switch {
	case errors.As(err, &floor):
		return StateBelowFloor, floor.Error()
	case !parsed:
		return StatePresent, fmt.Sprintf("its version line %q does not parse, so its floor went unjudged", line)
	}
	return StatePresent, ""
}

// programItem judges one program of a language row's machine block.
// The copy in its bin_dir counts before the one on PATH, since the install commands put the bin_dir first.
func (c checker) programItem(need programNeed) Item {
	program := need.program
	item := Item{Name: program.Name, NeededBy: need.neededBy, Requires: program.Requires, Docs: program.Docs,
		apt: program.Apt, install: program.Install}
	found := ""
	onPath, pathErr := c.d.LookPath(program.Name)
	if pathErr == nil {
		found = onPath
	}
	binDir := ""
	if program.BinDir != "" {
		binDir = filepath.Join(c.home, filepath.FromSlash(program.BinDir))
		item.binDir = binDir
		if candidate := filepath.Join(binDir, program.Name); c.d.IsExecutable(candidate) {
			found = candidate
		}
	}
	if found == "" {
		item.State, item.Fix = StateMissing, programFix(program)
		return item
	}
	if len(program.Probe) > 0 {
		if _, err := c.d.Run(program.ProbeEnv, found, program.Probe...); err != nil {
			item.State, item.Fix = StateMissing, programFix(program)
			item.Detail = fmt.Sprintf("%s %s fails: %v", found, strings.Join(program.Probe, " "), err)
			return item
		}
	}
	item.State = StatePresent
	if pathErr != nil {
		item.Fix = fmt.Sprintf("open a new shell, or add %s to PATH", binDir)
	}
	return item
}

// programFix returns the fix of a missing table program: its apt package, its install command, or its install page.
func programFix(program langtable.MachineProgram) string {
	switch {
	case program.Apt != "":
		return aptFix(program.Apt)
	case program.Install != "":
		return fmt.Sprintf("run `%s`", program.Install)
	}
	return "install it as its docs say"
}

// claudeItem judges the claude program, which is reported and never installed.
func (c checker) claudeItem() Item {
	item := Item{Name: claudeProgram, NeededBy: []string{lymNeeder}, State: StatePresent, Docs: claudeDocs}
	if _, err := c.d.LookPath(claudeProgram); err != nil {
		item.State, item.Fix = StateMissing, "install Claude Code as its docs say"
	}
	return item
}

// tokenItem judges whether a GitHub token resolves.
// Only an unresolvable token is missing and takes the login fix; any other refusal names its own way forward.
func (c checker) tokenItem() Item {
	item := Item{Name: tokenItemName, NeededBy: []string{lymNeeder}, State: StatePresent}
	err := c.d.CheckToken()
	switch {
	case errors.Is(err, githubclient.ErrTokenUnresolvable):
		item.State, item.Detail, item.Fix = StateMissing, err.Error(), tokenFix
	case err != nil:
		item.State, item.Detail = StateRefused, err.Error()
	}
	return item
}

// accountItems judges each Claude account the registry holds by its login.
// An empty registry is one missing item naming the registration of a first account.
func (c checker) accountItems() []Item {
	accounts, err := c.d.Accounts()
	if err != nil {
		item := Item{Name: accountsItemName, NeededBy: []string{lymNeeder}, State: StateRefused, Detail: err.Error()}
		// A second way forward would compete with one the error names itself.
		if !strings.Contains(err.Error(), "way forward:") {
			item.Fix = accountRegistryFix
		}
		return []Item{item}
	}
	if len(accounts) == 0 {
		return []Item{{
			Name: accountsItemName, NeededBy: []string{lymNeeder}, State: StateMissing, Detail: "the registry holds no account",
			Fix: fmt.Sprintf("run `lym claude account register %d`, then `lym claude login %d`", firstAccountNumber, firstAccountNumber),
		}}
	}
	items := make([]Item, 0, len(accounts))
	for _, account := range accounts {
		item := Item{Name: fmt.Sprintf("claude account %d", account.Number), NeededBy: []string{lymNeeder}, State: StatePresent}
		if !account.LoggedIn {
			item.State, item.Fix = StateMissing, fmt.Sprintf("run `lym claude login %d`", account.Number)
		}
		items = append(items, item)
	}
	return items
}

// kernelItems judges the kernel settings tenter needs, for the hubs whose tenting switch is on or shim.
// A kernel whose Landlock tenter refuses puts tenting in state n/a, so both items read not applicable:
// sessions there start outside tenter, and tenter's terminal setting goes unjudged.
func (c checker) kernelItems(tented []string) []Item {
	landlock := Item{Name: landlockItemName, NeededBy: tented, State: StatePresent}
	abi, abiErr := c.d.LandlockABI()
	if err := tenter.CheckKernel(abi, abiErr); err != nil {
		landlock.State, landlock.Detail = StateNotApplicable, err.Error()+"; sessions start outside tenter, and tenting reads n/a"
		tiocsti := Item{Name: tiocstiItemName, NeededBy: tented, State: StateNotApplicable,
			Detail: "tenter starts no session on this kernel, so the setting goes unjudged"}
		return []Item{landlock, tiocsti}
	}
	landlock.Detail = fmt.Sprintf("ABI %d", abi)
	tiocsti := Item{Name: tiocstiItemName, NeededBy: tented, State: StatePresent}
	value, err := c.d.LegacyTIOCSTI()
	if err == nil {
		err = tenter.CheckLegacyTIOCSTI(value)
	}
	if err != nil {
		tiocsti.State, tiocsti.Detail = StateRefused, err.Error()
	}
	return []Item{landlock, tiocsti}
}

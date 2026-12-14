// install.go installs what the report finds missing after the operator's yes at a terminal:
// the apt route first, then each install command in table order, then the check of every item again.

package machinesetup

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// The programs and arguments of the apt route and the command route.
const (
	sudoProgram     = "sudo"
	aptGetProgram   = "apt-get"
	aptCacheProgram = "apt-cache"
	aptCachePolicy  = "policy"
	// aptLockOption makes apt-get wait a while for a lock another apt holds.
	aptLockOption = "DPkg::Lock::Timeout=120"
	// aptCacheLocale keeps apt-cache's field names untranslated, so its candidate lines parse.
	aptCacheLocale    = "LC_ALL=C"
	aptCandidateField = "Candidate:"
	// aptNoCandidate is the candidate apt-cache names for a package it knows and cannot install.
	aptNoCandidate = "(none)"
	bashProgram    = "bash"
	pathVariable   = "PATH"
	pathSeparator  = ":"
)

var (
	aptUpdateArgs  = []string{aptGetProgram, "update", "-o", aptLockOption}
	aptInstallArgs = []string{aptGetProgram, "install", "-y", "--no-install-recommends", "-o", aptLockOption}
	// commandShellArgs make a piped install command fail when any part of its pipe fails, such as its download.
	commandShellArgs = []string{"-o", "pipefail", "-c"}
	// yesAnswers are the answers to the install question that install, compared trimmed and in lower case.
	yesAnswers = []string{"y", "yes"}
	// installDirVariables are the variables that move an installer's directory away from its bin_dir.
	installDirVariables = []string{"UV_INSTALL_DIR", "XDG_BIN_HOME", "XDG_DATA_HOME", "CARGO_HOME"}
)

// The reasons an install did not run.
const (
	noTerminalSkip = "stdin or stdout is not a terminal, so nothing was installed; " +
		"way forward: run lym machine setup in a terminal and answer yes"
	declinedSkip = "the answer was not yes, so nothing was installed"
)

// InstallProblem is an item an install left uninstalled, with why.
type InstallProblem struct {
	// Item names the item.
	Item string `json:"item"`
	// Command is the command that failed or left the item missing, empty when none ran for it.
	Command string `json:"command,omitempty"`
	// Detail says what went wrong, such as a step's error or apt's missing or too old candidate.
	// For a command that exited 0 and left the item missing it holds the command's output.
	Detail string `json:"detail"`
	// Docs is the link to the item's install page.
	Docs string `json:"docs,omitempty"`
}

// installStep is one command of the command route.
type installStep struct {
	item    string
	command string
	docs    string
	// pathLead are the directories that lead PATH for the command.
	pathLead []string
}

// installPlan is what an install runs for one report: the apt route's items, then the command route's steps.
type installPlan struct {
	aptItems []Item
	steps    []installStep
	// problems are the items no route on this machine installs.
	problems []InstallProblem
}

// Setup reports what this machine lacks, as Report does, and installs what has a route.
// It installs only while stdin and stdout are a terminal and the operator answers yes to the commands it shows.
// Otherwise the result lists the commands an install would run and why none ran.
// After an install it checks every item again, and the result's items are those of the second check.
// It refuses what Report refuses.
// When the second check fails, the result returned with the error holds the install's commands and problems and no items.
func Setup(d Deps, req Request) (Result, error) {
	result, err := Report(d, req)
	if err != nil {
		return Result{}, err
	}
	plan := planInstall(d, result.Items, req.Table)
	commands := plan.commands()
	result.InstallCommands, result.InstallProblems = commands, plan.problems
	if len(commands) == 0 {
		return result, nil
	}
	if !d.Terminal() {
		result.InstallSkipped = noTerminalSkip
		return result, nil
	}
	answer, err := d.Confirm(commands)
	if err != nil {
		result.InstallSkipped = fmt.Sprintf("the answer did not read, so nothing was installed: %v", err)
		return result, nil
	}
	if !slices.Contains(yesAnswers, strings.ToLower(strings.TrimSpace(answer))) {
		result.InstallSkipped = declinedSkip
		return result, nil
	}
	problems := plan.runApt(d)
	outputs, commandProblems := plan.runCommands(d)
	installProblems := slices.Concat(plan.problems, problems, commandProblems)
	recheck, err := Report(d, req)
	if err != nil {
		// The installs have changed the machine, so what ran and what failed goes back with the error.
		return Result{Items: []Item{}, InstallCommands: commands, Installed: true, InstallProblems: installProblems},
			fmt.Errorf("check again after the install: %w", err)
	}
	recheck.InstallCommands, recheck.Installed = commands, true
	recheck.InstallProblems = installProblems
	for _, step := range plan.steps {
		output, exited := outputs[step.item]
		index := slices.IndexFunc(recheck.Items, func(item Item) bool { return item.Name == step.item })
		if !exited || index < 0 || recheck.Items[index].State == StatePresent {
			continue
		}
		recheck.InstallProblems = append(recheck.InstallProblems, InstallProblem{
			Item: step.item, Command: step.command, Docs: step.docs,
			Detail: fmt.Sprintf("still %s after its install command exited 0; %s; its output: %s",
				recheck.Items[index].State, installDirSettings(d), output),
		})
	}
	return recheck, nil
}

// needsInstall reports whether an install would bring the item.
func needsInstall(item Item) bool {
	return item.State == StateMissing || item.State == StateBelowFloor
}

// planInstall plans the install of every item that needs one and has a route.
// An apt item on a machine without apt-get is a problem and stays out of the plan.
// Each command's PATH is led by the bin_dir of every earlier install entry in table order.
// An entry leads whether it needs an install or not.
func planInstall(d Deps, items []Item, table langtable.Table) installPlan {
	var plan installPlan
	_, aptGetErr := d.LookPath(aptGetProgram)
	var commandItems []Item
	for _, item := range items {
		switch {
		case item.install != "":
			commandItems = append(commandItems, item)
		case item.apt == "" || !needsInstall(item):
			// No route installs it, or it needs no install.
		case aptGetErr != nil:
			plan.problems = append(plan.problems, InstallProblem{
				Item: item.Name, Docs: item.Docs,
				Detail: fmt.Sprintf("this machine has no %s, so the package %s was not installed", aptGetProgram, item.apt),
			})
		default:
			plan.aptItems = append(plan.aptItems, item)
		}
	}
	positions := tablePositions(table)
	slices.SortStableFunc(commandItems, func(a, b Item) int { return positions[a.Name] - positions[b.Name] })
	var lead []string
	for _, item := range commandItems {
		if needsInstall(item) {
			plan.steps = append(plan.steps, installStep{item: item.Name, command: item.install, docs: item.Docs, pathLead: slices.Clone(lead)})
		}
		if !slices.Contains(lead, item.binDir) {
			lead = append(lead, item.binDir)
		}
	}
	return plan
}

// tablePositions returns each machine program's position in table order: rows in order, each row's programs in order.
func tablePositions(table langtable.Table) map[string]int {
	positions := map[string]int{}
	for _, name := range table.Names() {
		row, _ := table.Lookup(name)
		if row.Machine == nil {
			continue
		}
		for _, program := range row.Machine.Programs {
			if _, seen := positions[program.Name]; !seen {
				positions[program.Name] = len(positions)
			}
		}
	}
	return positions
}

// packages returns the apt packages of the plan's apt items, each once.
func (p installPlan) packages() []string {
	var packages []string
	for _, item := range p.aptItems {
		if !slices.Contains(packages, item.apt) {
			packages = append(packages, item.apt)
		}
	}
	return packages
}

// commands returns the commands the plan would run, as the operator reads them.
// They are the apt update and install, then each install command.
// The apt install names every package of the plan, the most it may install.
func (p installPlan) commands() []string {
	var commands []string
	if packages := p.packages(); len(packages) > 0 {
		commands = append(commands, shownCommand(sudoProgram, aptUpdateArgs), shownCommand(sudoProgram, slices.Concat(aptInstallArgs, packages)))
	}
	for _, step := range p.steps {
		commands = append(commands, step.command)
	}
	return commands
}

// shownCommand returns program and args as one line.
func shownCommand(program string, args []string) string {
	return strings.Join(append([]string{program}, args...), " ")
}

// runApt runs the apt route: the update, the candidate query, then one install of every package with a candidate.
// A package without a candidate, or one whose candidate is below lym's floor, is left out and returned as a problem.
// A failed step makes every apt item a problem naming the step's command.
func (p installPlan) runApt(d Deps) []InstallProblem {
	packages := p.packages()
	if len(packages) == 0 {
		return nil
	}
	if _, err := d.Install(nil, sudoProgram, aptUpdateArgs...); err != nil {
		return aptFailed(p.aptItems, shownCommand(sudoProgram, aptUpdateArgs), err)
	}
	candidates, err := aptCandidates(d, packages)
	if err != nil {
		return aptFailed(p.aptItems, shownCommand(aptCacheProgram, append([]string{aptCachePolicy}, packages...)), err)
	}
	var problems []InstallProblem
	var installable []string
	var installed []Item
	for _, item := range p.aptItems {
		candidate, known := candidates[item.apt]
		if !known || candidate == aptNoCandidate {
			problems = append(problems, InstallProblem{Item: item.Name, Docs: item.Docs,
				Detail: fmt.Sprintf("apt has no install candidate for the package %s", item.apt)})
			continue
		}
		if item.candidateFloor != nil {
			if err := item.candidateFloor(debianUpstream(candidate)); err != nil {
				problems = append(problems, InstallProblem{Item: item.Name, Docs: item.Docs,
					Detail: fmt.Sprintf("apt's candidate %s of the package %s is too old: %v", candidate, item.apt, err)})
				continue
			}
		}
		installed = append(installed, item)
		if !slices.Contains(installable, item.apt) {
			installable = append(installable, item.apt)
		}
	}
	if len(installable) == 0 {
		return problems
	}
	args := slices.Concat(aptInstallArgs, installable)
	if _, err := d.Install(nil, sudoProgram, args...); err != nil {
		problems = append(problems, aptFailed(installed, shownCommand(sudoProgram, args), err)...)
	}
	return problems
}

// aptFailed returns a problem for each of items, naming the apt command that failed and its error.
func aptFailed(items []Item, command string, err error) []InstallProblem {
	problems := make([]InstallProblem, 0, len(items))
	for _, item := range items {
		problems = append(problems, InstallProblem{Item: item.Name, Command: command, Detail: err.Error(), Docs: item.Docs})
	}
	return problems
}

// aptCandidates asks apt-cache for the install candidate of each package and returns them by package.
// A package apt does not know is absent, and one it knows and cannot install maps to aptNoCandidate.
func aptCandidates(d Deps, packages []string) (map[string]string, error) {
	out, err := d.Run([]string{aptCacheLocale}, aptCacheProgram, append([]string{aptCachePolicy}, packages...)...)
	if err != nil {
		return nil, err
	}
	candidates := map[string]string{}
	current := ""
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case line != "" && !strings.HasPrefix(line, " ") && strings.HasSuffix(line, ":"):
			current = strings.TrimSuffix(line, ":")
		case current != "" && strings.HasPrefix(trimmed, aptCandidateField):
			candidates[current] = strings.TrimSpace(strings.TrimPrefix(trimmed, aptCandidateField))
		}
	}
	return candidates, nil
}

// debianUpstream returns the upstream part of a Debian version, without its epoch and its Debian revision.
func debianUpstream(version string) string {
	if _, afterEpoch, ok := strings.Cut(version, ":"); ok {
		version = afterEpoch
	}
	if revision := strings.LastIndex(version, "-"); revision >= 0 {
		version = version[:revision]
	}
	return version
}

// runCommands runs each install command through bash with pipefail, with its PATH lead ahead of the inherited PATH.
// A failed command is a problem naming the command, and the next command still runs.
// It returns the output of each command that exited 0, by item.
func (p installPlan) runCommands(d Deps) (map[string]string, []InstallProblem) {
	outputs := map[string]string{}
	var problems []InstallProblem
	for _, step := range p.steps {
		path := step.pathLead
		if inherited := d.Getenv(pathVariable); inherited != "" {
			path = append(slices.Clone(path), inherited)
		}
		env := []string{pathVariable + "=" + strings.Join(path, pathSeparator)}
		output, err := d.Install(env, bashProgram, append(slices.Clone(commandShellArgs), step.command)...)
		if err != nil {
			detail := err.Error()
			if output != "" {
				detail += "; its output: " + output
			}
			problems = append(problems, InstallProblem{Item: step.item, Command: step.command, Detail: detail, Docs: step.docs})
			continue
		}
		outputs[step.item] = output
	}
	return outputs, problems
}

// installDirSettings names the variables set that move an installer's directory, or says none is set.
func installDirSettings(d Deps) string {
	var set []string
	for _, name := range installDirVariables {
		if value := d.Getenv(name); value != "" {
			set = append(set, name+"="+value)
		}
	}
	if len(set) == 0 {
		return fmt.Sprintf("none of %s is set to move the installer's directory", strings.Join(installDirVariables, ", "))
	}
	return "the installer's directory may have moved: " + strings.Join(set, ", ")
}

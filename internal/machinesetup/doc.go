// Package machinesetup checks what this machine lacks for lym and for the live hubs on it.
// It reports one item per need with its state, the hubs that need it and its fix.
//
// An item is a program, a credential or a kernel setting.
// lym's own programs are one named list: git and tmux, each judged against its version floor, a C compiler and gh.
// curl, the downloader of the install commands, joins them while a checked program installs through a command.
// A hub needs the programs of the machine blocks of the language rows its gate scoper and farm toolchains name.
// A caller adds the rows of hubs not on the machine yet.
// A farm toolchain that is no row of the table is a warning naming the hub, and the hub's other items go on.
// A program several hubs need is one item listing every hub.
// A program is present when it is found on PATH or in its bin_dir under the home directory, and its probe passes.
// The probe runs the bin_dir copy when one is there, with the variables the program's probe_env adds.
// One found only in its bin_dir is present, with the hint to open a new shell or add that directory to PATH.
// The report-only items are the claude program, the GitHub token and the Claude accounts the machine-wide registry holds.
// A token that no source yields is missing.
// A token check that refuses to look reads refused, with the way forward the refusal names.
// While a live hub's switch is on or shim, the kernel's Landlock ABI and its legacy TIOCSTI setting are items too.
// tenter judges both, and a refusal carries the way forward its owner names.
// A kernel whose Landlock tenter refuses puts tenting in state n/a: sessions start outside tenter there.
// Both kernel items then read n/a, which leaves the report complete.
// A hub whose config does not load is reported with its load error, and its programs and kernel items go unchecked.
// The other hubs go on.
// The report is complete only while every item is present or n/a and every live hub's config loads.
//
// # Install
//
// Setup builds the report, then installs every item that is missing or below its floor and has a route.
// It installs only while stdin and stdout are a terminal and the operator answers y or yes to the commands it shows.
// No input skips the question.
// Without a terminal, or without a yes, the result lists the commands and installs nothing.
// It installs only what lym's own list and the shipped table name, never a command from any other input.
//
// The apt route runs first: `sudo apt-get update`, then apt-cache's candidate for each package.
// Then one `sudo apt-get install` installs every package with a candidate.
// The commands shown before the question name every package, the most the install may install.
// A package without a candidate is left out and reported.
// So is git or tmux when apt's candidate, judged by its upstream version, is below lym's floor.
// With no package left the install does not run.
// On a machine without apt-get the apt items are reported with their package and not installed.
//
// The command route runs each install command of the table through `bash -o pipefail -c` in table order.
// It runs them as the operator's user.
// Each command's PATH is led by the bin_dir of every earlier install entry in table order, present or not,
// so a toolchain installed under the home directory serves the later commands ahead of a system copy.
// A failed apt step reports every apt item with its command, and the command route still runs.
// A failed command reports its program with its command and docs link, and the next command runs.
// Then every item is checked again.
// A program still missing after its command exited 0 is reported with the command's output.
// The report also names the variables that move an installer's directory.
//
// # Seams
//
// Every outside read and every install step is a seam of Deps, so a test hands in a machine of its own.
// HostDeps fills the seams that reach this host, and the caller adds the hubs, the token and the accounts.
// RunProbe is the one runner of the programs a check starts, and RunInstall the one runner of the install steps.
// Each logs its spawn and end through the logger and waits.
// RunInstall reads the terminal, so sudo asks for its password there, and shows the step's output on standard error.
// The package writes no file of its own.
// Bound: a program with no route reads present when it is found, whatever its version or kind.
// Its item names the fact it must meet, which the operator judges.
// Bound: the terminal test keeps an agent's accidental call from installing.
// It does not stop an agent that runs the verb under a terminal it built.
package machinesetup

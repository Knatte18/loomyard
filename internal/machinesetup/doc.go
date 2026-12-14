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
// While a live hub turns tenting on, the kernel's Landlock ABI and its legacy TIOCSTI setting are items too.
// tenter judges both, and a refusal carries the way forward its owner names.
// A hub whose config does not load is reported with its load error, and its programs and kernel items go unchecked.
// The other hubs go on.
// The report is complete only while every item is present and every live hub's config loads.
//
// Every outside read is a seam of Deps, so a test hands in a machine of its own.
// HostDeps fills the seams that read this host, and the caller adds the hubs, the token and the accounts.
// RunProbe is the one runner of the programs a check starts: it logs each spawn and end through the logger and waits.
// The package installs nothing and writes no file of its own.
// Bound: a program with no route reads present when it is found, whatever its version or kind.
// Its item names the fact it must meet, which the operator judges.
package machinesetup

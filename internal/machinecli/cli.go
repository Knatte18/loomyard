// cli.go builds the `lym machine` cobra group with its `name`, `start`, `setup`, `release` and `restore-bytes` verbs.

package machinecli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/machinesetup"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/termwindow"
	"github.com/Knatte18/loomyard/internal/vscode"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// forgetFormerFlag is the name verb's flag that drops a former name.
const forgetFormerFlag = "forget-former"

// clearPinFlag is the trust verb's flag that removes the release pin.
const clearPinFlag = "clear"

// deps holds the seams the verb runs through, so a test hands in a file path, a hostname and hubs of its own.
// A hand-built deps sets every field the path under test calls.
// The show calls only locate and hostName.
type deps struct {
	// locate returns the machine file's path and its writer's lock's path.
	// It also reports whether a directory resolved, and the error of a relative variable.
	locate func() (file, lock string, ok bool, err error)
	// hostName returns the hostname rule's name of this host.
	hostName func() (string, error)
	// hubs returns the paths of the hubs a sweep reaches through the records of hubs.
	hubs func() ([]string, error)
	// cwdHub returns the hub the directory lies in, and false when it lies in none.
	cwdHub func(dir string) (string, bool)
	// pull brings the board at boardDir level with its upstream and reports a skip with its detail.
	pull func(boardDir string) (fabriclayout.BoltSkip, string, error)
	// unpushed reports whether the board at boardDir holds commits origin lacks.
	unpushed func(boardDir string) (bool, error)
	// readOwners reads the owners the local board at boardDir records.
	readOwners func(boardDir string) (boardengine.Owners, error)
	// setOwners makes the owner write on the board at boardDir.
	setOwners func(boardDir string, req boardengine.OwnerRequest) (boardengine.OwnerWrite, error)
	// register registers a machine in the board at boardDir and reports whether it wrote.
	register func(boardDir string, reg boardengine.Registration) (bool, error)
	// newID returns a new random machine id.
	newID func() (string, error)
	// references lists the records of the hub at hub that still name name.
	references func(hub, name string) ([]formerReference, error)
	// liveHubEntries lists the hubs the records of hubs list as live, with their shortnames.
	liveHubEntries func() ([]hubregistry.Entry, error)
	// lookupHub returns the path of the one hub the records of hubs hold under shortname.
	lookupHub func(shortname string) (string, error)
	// hubStart returns the prime of the hub at hub and the start deps over it, whose owner reads go through the registry.
	hubStart func(hub string) (*lymcwd.Location, dobbyengine.StartDeps, error)
	// identity returns this machine's identity, which reads a recorded machine name as this machine or another.
	identity func() (machinename.Identity, error)
	// lymBinary returns the path of the running lym binary, which the children, the terminals and the launchers run.
	lymBinary func() (string, error)
	// beamStart runs `<lymPath> <args>` as a child in dir and returns the worktree entries its `beam start` envelope reports.
	beamStart func(lymPath, dir string, args []string) ([]beamStartEntry, error)
	// openWorkspace opens the VS Code workspace file at path.
	openWorkspace func(path string) error
	// terminal returns the opener of a terminal window attached to a worktree's reed session, or why none resolves.
	// The opener calls arm before the launch of a window to be placed, to plan its desktop.
	terminal func() (func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error), error)
	// handPlacement hands an opened window of the worktree of the hub at hubPath to the placement child.
	// armed names the script loaded before the window's launch, "" for none.
	handPlacement func(lymPath, hubPath, worktree, title string, pid int, prime bool, armed string) error
	// desktop returns this machine's desktop for the launchers, or why it has none.
	desktop func() (desktoplauncher.Desktop, error)
	// accountNumbers returns the Claude account numbers registered on this machine, in ascending order.
	accountNumbers func() ([]int, error)
	// peerRecord returns this machine's record of the peers it serves and how.
	peerRecord func() (peerengine.Record, error)
	// units returns the operator's systemd user manager.
	units func() (farmserve.UserUnits, error)
	// stateDir returns the per-user lym state directory of the peer record.
	stateDir func() (string, error)
	// setup are the seams of the setup report.
	setup machinesetup.Deps
	// inTent reports whether this process runs inside a tent.
	inTent func() bool
	// releaseDirs returns the directories the release key and pin live in.
	releaseDirs func() (lymrelease.Dirs, error)
}

// productionDeps returns the seams over the per-user machine file, this host's hostname and the real hubs.
func productionDeps() deps {
	return deps{
		locate:   machinename.FilePath,
		hostName: machinename.FromThisHost,
		hubs: func() ([]string, error) {
			dir, err := recordDir()
			if err != nil {
				return nil, err
			}
			return liveHubs(dir)
		},
		cwdHub:     hubOfDir,
		pull:       pullBoard,
		unpushed:   func(boardDir string) (bool, error) { return fabricengine.NewBolt(boardDir).HasUnpushed() },
		readOwners: boardengine.ReadOwners,
		setOwners:  boardengine.SetOwners,
		register:   boardengine.RegisterMachine,
		newID:      machinename.NewID,
		references: hubReferences,
		liveHubEntries: func() ([]hubregistry.Entry, error) {
			dir, err := recordDir()
			if err != nil {
				return nil, err
			}
			return liveHubEntries(dir)
		},
		lookupHub: lookupHub,
		hubStart: func(hub string) (*lymcwd.Location, dobbyengine.StartDeps, error) {
			prime, err := hubgeom.PrimeOfHub(hub)
			if err != nil {
				return nil, dobbyengine.StartDeps{}, err
			}
			return prime, hubgeom.DobbyStart(prime), nil
		},
		identity:      machinename.ReadIdentity,
		lymBinary:     selfexec.LymBinary,
		beamStart:     runBeamStart,
		openWorkspace: func(path string) error { return vscode.Launch(path) },
		terminal: func() (func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error), error) {
			launcher, err := termwindow.Resolve()
			if err != nil {
				return nil, err
			}
			return func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error) {
				return kwinplace.ThisSession().OpenWindow(launcher, dir, title, lymPath, arm)
			}, nil
		},
		handPlacement:  kwinplace.Spawn,
		desktop:        desktoplauncher.Locate,
		accountNumbers: registeredAccountNumbers,
		peerRecord:     readPeerRecord,
		units: func() (farmserve.UserUnits, error) {
			configHome, err := os.UserConfigDir()
			if err != nil {
				return farmserve.UserUnits{}, fmt.Errorf("resolve the operator's config directory: %w", err)
			}
			return farmserve.UserUnitsOf(configHome), nil
		},
		stateDir: func() (string, error) {
			dirs, err := netstate.PeerDirs()
			return dirs.State, err
		},
		setup:       setupDeps(),
		inTent:      tenting.Inside,
		releaseDirs: netstate.ReleaseDirs,
	}
}

// registeredAccounts returns the accounts the machine-wide registry holds.
// It reads them through the engine that keeps accounts.
// With no such engine no account is registered.
func registeredAccounts() ([]shuttleengine.RegisteredAccount, error) {
	keeper, ok := shuttleengines.AccountKeeper(configengine.Dirs{}, shuttleengine.Worktree{})
	if !ok {
		return nil, nil
	}
	return keeper.RegisteredAccounts()
}

// registeredAccountNumbers returns the account numbers the machine-wide registry holds.
func registeredAccountNumbers() ([]int, error) {
	accounts, err := registeredAccounts()
	if err != nil {
		return nil, err
	}
	numbers := make([]int, 0, len(accounts))
	for _, account := range accounts {
		numbers = append(numbers, account.Number)
	}
	return numbers, nil
}

// pullBoard brings the board at boardDir level with its upstream, with the skip options the owner write builds.
func pullBoard(boardDir string) (fabriclayout.BoltSkip, string, error) {
	cfg := boardengine.ApplySkipEnv(boardengine.Config{Path: boardDir})
	opts := fabricengine.SyncOptions{SkipGit: cfg.SkipGit, SkipPush: cfg.SkipPush}
	return fabricengine.NewBolt(boardDir).Pull(opts, fabricengine.NewMutations(filepath.Dir(boardDir)))
}

// Command returns the cobra command for `lym machine`: the bare group and its verbs.
// They are name, start, setup, release and restore-bytes.
func Command() *cobra.Command {
	return newCommand(productionDeps())
}

// newCommand builds the `lym machine` group over d.
func newCommand(d deps) *cobra.Command {
	machine := &cobra.Command{
		Use:   "machine",
		Short: "show or set this machine's name, bring back the hubs it owns, set up what it lacks, or manage release trust",
		Long: `machine shows or sets this machine's name, the name lym records as the owner of
its runs, projects and the hub's prime, brings back the hubs this machine owns
after a crash or a stop, reports and installs what this machine lacks for lym
and its hubs, holds this machine's release key and the release key it trusts,
and measures what a language's first dependency restore sends.`,
		RunE: clihelp.GroupRunE,
	}
	machine.AddCommand(newReleaseCommand(d))
	machine.AddCommand(newRestoreBytesCommands()...)
	start := &cobra.Command{
		Use:         "start [<shortname>]",
		Short:       "bring back every hub this machine owns, or the hub shortname names",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start brings back what this machine owns in every hub the machine record lists
as live, or in the one hub shortname names, from any directory. In each hub it
pulls the board and starts, through lym beam start in the hub's prime, the prime
and every beam this machine owns: the prime with --all when this machine owns it,
else each owned beam by its slug. A prime or beam another machine owns is
skipped, naming that machine, and so is one with no recorded owner: the verb
claims nothing, never runs lym s and resumes no run; the orchs and dobbies take
the runs up.

In each hub where it started a worktree it opens the hub's VS Code workspace file
and, per started worktree, a terminal window running lym reed attach. Where no
terminal launcher resolves, each started worktree carries its attach command in
the result instead. A standing adopt hold is printed with its machine and
subjects, and for this machine's own hold with the lym adopt re-run.

It keeps the desktop launchers that run it, one per hub and one for every hub: a
hub's launcher is written while this machine owns anything in the hub and removed
once it owns nothing there, a launcher whose hub the machine record no longer
lists as live is removed, and the all-hubs launcher goes with the last hub's.
It keeps one launcher per registered Claude account, which runs lym claude login
<n>: a missing one is added and one whose number is no longer registered is
removed.

Once lym peer start has started the peer service it starts that service too, and
while lym peer serve on --own-user is in force and an approved peer has a hub
this machine accepts work for, it also starts the farm server that runs the
peers' gate tier runs as this user, each run confined. A machine that cannot
confine a run serves no peer, and the result names what to check.

A hub that does not read, or a worktree that does not start, makes it exit
non-zero; fix the cause it names and run it again.

Example:
  lym machine start
  lym machine start ly`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			shortname := ""
			if len(args) == 1 {
				shortname = args[0]
			}
			clihelp.SetExit(cmd.Context(), runStart(cmd.OutOrStdout(), d, shortname))
			return nil
		},
	}
	machine.AddCommand(start)
	setup := &cobra.Command{
		Use:         "setup",
		Short:       "report what this machine lacks for lym and its live hubs, and install it after a yes at a terminal",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `setup checks every program, credential and kernel setting that lym and the hubs
the machine record lists as live need on this machine, from any directory. It
prints one line per item: present, missing, below its floor or refused, the hubs
that need it and its fix. A hub needs the programs of the language rows its gate
scoper and farm toolchains name; --language adds a row's programs for a hub not
on this machine yet. A program found only in its install directory is present,
with the hint to open a new shell.

When an item that is missing or below its floor has an install route, it shows
the commands it would run and asks Install? [y/N]. Only when stdin and stdout are
a terminal and the answer is y or yes does it run them: first sudo apt-get
update and one apt-get install of the packages apt has a fit version of, which
asks for sudo's password, then each install command through bash, as your user.
It then checks every item again. No flag skips the question; without a terminal
it lists the commands and installs nothing.

It exits non-zero while an item is missing, below its floor or refused, or a
live hub's config does not load.

Example:
  lym machine setup
  lym machine setup --language rust`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			languages, _ := cmd.Flags().GetStringArray(machinesetup.LanguageFlag)
			clihelp.SetExit(cmd.Context(), runSetup(cmd.OutOrStdout(), d, languages))
			return nil
		},
	}
	setup.Flags().StringArray(machinesetup.LanguageFlag, nil, "add the programs of the language `row`; repeatable")
	machine.AddCommand(setup)
	name := &cobra.Command{
		Use:         "name [<name>]",
		Short:       "show this machine's name, set it and sweep the owners recorded under its former names, or forget a former name",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `name with no argument shows this machine's name, whether it comes from the
machine file or from the hostname, the file's path and the former names the file
records. It writes nothing.

name <name> sets the name in the machine file, keeping the former names and the
machine id, then registers the new name on every live hub of the machine record
and the hub of the working directory, with the old name among the machine's
former names, and rewrites there the owners recorded under those former names to
the new name. It refuses a name that a board records as another machine's owner
and a name another registered machine holds. A hub whose registration or sweep
fails or keeps an owner makes it exit non-zero; re-run it with the same name. The
result lists the recoveries each state needs.

name --forget-former <name> drops a former name the machine file holds: the name
leaves the file's names and joins its forgotten names, the id stays, and this
machine's entry in the registry of every swept hub drops it, so a registration
that another machine's current name refused goes through. It lists every record
it can see that still names the dropped name, each with the lym adopt subject
that takes it back once the registration has landed: the owners on each hub's
local board, and the takeover entries and unfinished cancel intents in the batten
records of the runs whose pair stands on this machine. It changes only this
machine's file and its own registry entry: it writes no other machine's entry and
no owner, so a record under the dropped name reads as the other machine from the
registration on. A hub whose registration fails makes it exit non-zero; re-run it
with the same name.

Example:
  lym machine name
  lym machine name osl46
  lym machine name --forget-former osl-1046`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			forgetName, _ := cmd.Flags().GetString(forgetFormerFlag)
			forgetting := cmd.Flags().Changed(forgetFormerFlag)
			switch {
			case forgetting && len(args) > 0:
				clihelp.SetExit(cmd.Context(), output.Err(out, "name takes either a name to set or --forget-former, not both; way forward: run them as two commands"))
				return nil
			case len(args) == 0 && !forgetting:
				clihelp.SetExit(cmd.Context(), showName(out, d))
				return nil
			}
			cwd, err := lymcwd.CwdFrom(cmd.Context())
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			if forgetting {
				clihelp.SetExit(cmd.Context(), runForget(out, d, cwd, forgetName))
				return nil
			}
			clihelp.SetExit(cmd.Context(), runSet(out, d, cwd, args[0]))
			return nil
		},
	}
	name.Flags().String(forgetFormerFlag, "", "drop `name` from this machine's former names, in its file and its registry entry")
	machine.AddCommand(name)
	return machine
}

// newReleaseCommand builds the `lym machine release` group over d.
func newReleaseCommand(d deps) *cobra.Command {
	release := &cobra.Command{
		Use:   "release",
		Short: "create this machine's release key, or pin the key of the machine whose releases it accepts",
		Long: `release holds the two sides of a signed lym release: the key this machine signs
with and the pin of the key it accepts. A machine that holds a pin trusts only
the pinned key; a machine that holds a key and no pin trusts its own.`,
		RunE: clihelp.GroupRunE,
	}
	key := &cobra.Command{
		Use:         "key",
		Short:       "create this machine's release key when it has none and print its public key",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `key creates this machine's release key when it has none and prints its public
key, which lym machine release trust takes on a receiving machine. It refuses on
a machine that pins another machine's key, and inside a tent.

Example:
  lym machine release key`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runReleaseKey(cmd.OutOrStdout(), d))
			return nil
		},
	}
	release.AddCommand(key)
	trust := &cobra.Command{
		Use:         "trust [<machine>] [<public-key>]",
		Short:       "pin the release key of the machine whose releases this machine accepts, or remove the pin",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `trust <machine> <public-key> pins the public key that lym machine release key
printed on machine. It replaces an earlier pin and forgets the refused release.
trust --clear removes the pin. It refuses inside a tent.

Example:
  lym machine release trust osl46 <public-key>
  lym machine release trust --clear`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			clear, _ := cmd.Flags().GetBool(clearPinFlag)
			switch {
			case clear && len(args) == 0:
				clihelp.SetExit(cmd.Context(), runReleaseTrust(out, d, "", "", true))
			case !clear && len(args) == 2:
				clihelp.SetExit(cmd.Context(), runReleaseTrust(out, d, args[0], args[1], false))
			default:
				clihelp.SetExit(cmd.Context(), output.Err(out, "trust takes a machine and its public key, or --clear alone; "+
					"way forward: run trust <machine> <public-key> or trust --clear"))
			}
			return nil
		},
	}
	trust.Flags().Bool(clearPinFlag, false, "remove the pin")
	release.AddCommand(trust)
	return release
}

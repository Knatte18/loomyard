// machine.go builds the machine-wide `lym claude` verbs:
// account register and unregister with their desktop launchers, and login and run on one account.

package claudecli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// The launcher actions register and unregister report.
const (
	launcherAdded   = "added"
	launcherRemoved = "removed"
)

// parseAccountNumber returns the account number text spells, refusing any other text with the way forward.
func parseAccountNumber(text string) (int, error) {
	number, err := strconv.Atoi(text)
	if err != nil || number < 1 || strconv.Itoa(number) != text {
		return 0, fmt.Errorf("%q is no account number; way forward: give a positive integer such as 2", text)
	}
	return number, nil
}

// accountRegisterCmd returns the `claude account register` verb.
func accountRegisterCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "register <n>",
		Short:       "register a Claude account number on this machine, with its desktop launcher",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `register adds account n to this machine's account registry, for every hub, and
writes its desktop launcher, which runs lym claude login n. Account n is the login
in ~/.claude-account<n>. When that directory is absent it is created. Each of
settings.json, plugins and CLAUDE.md that ~/.claude holds and that directory lacks
is linked into it, and an entry already there is never replaced. On Windows a
file cannot be linked, so register refuses while that directory lacks
settings.json or CLAUDE.md and ~/.claude holds it; copy the file into
~/.claude-account<n> by hand, then run register again. It refuses a
number whose directory resolves to ~/.claude or is no directory. A launcher that
does not write is a warning.

Example:
  lym claude account register 3`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withMachineKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				number, err := parseAccountNumber(args[0])
				if err != nil {
					return output.Err(out, err.Error())
				}
				if err := keeper.RegisterAccount(number); err != nil {
					return output.Err(out, err.Error())
				}
				return launcherResult(out, "register", number, addAccountLauncher(number))
			})
		},
	}
}

// accountUnregisterCmd returns the `claude account unregister` verb.
func accountUnregisterCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "unregister <n>",
		Short:       "remove a Claude account number from this machine, with its desktop launcher",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `unregister removes account n from this machine's account registry and removes its
desktop launcher. It leaves ~/.claude-account<n> and its login as they are, so
registering n again needs no new login. A launcher that does not go is a warning.

Example:
  lym claude account unregister 3`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withMachineKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				number, err := parseAccountNumber(args[0])
				if err != nil {
					return output.Err(out, err.Error())
				}
				if err := keeper.UnregisterAccount(number); err != nil {
					return output.Err(out, err.Error())
				}
				return launcherResult(out, "unregister", number, removeAccountLauncher(number))
			})
		},
	}
}

// launcherOutcome is what a verb did with an account's desktop launcher: an action, or a warning saying why it did none.
type launcherOutcome struct {
	action  string
	warning string
}

// launcherResult prints the envelope of verb on account number with its launcher outcome, and returns exit code 0.
func launcherResult(out io.Writer, verb string, number int, launcher launcherOutcome) int {
	fields := map[string]any{verb: map[string]any{"account": number, "launcher": launcher.action}}
	if launcher.warning != "" {
		fields["warnings"] = []string{launcher.warning}
	}
	return output.Ok(out, fields)
}

// addAccountLauncher writes the desktop launcher of account number, running the current lym binary.
func addAccountLauncher(number int) launcherOutcome {
	desktop, err := desktoplauncher.Locate()
	if err != nil {
		return launcherOutcome{warning: fmt.Sprintf("no desktop launcher is written: %v", err)}
	}
	lymPath, err := selfexec.LymBinary()
	if err != nil {
		return launcherOutcome{warning: fmt.Sprintf("no desktop launcher is written, since the running lym binary does not resolve: %v; way forward: lym machine start writes it", err)}
	}
	if err := desktop.AddAccount(lymPath, number); err != nil {
		return launcherOutcome{warning: fmt.Sprintf("the desktop launcher was not written: %v", err)}
	}
	return launcherOutcome{action: launcherAdded}
}

// removeAccountLauncher removes the desktop launcher of account number.
func removeAccountLauncher(number int) launcherOutcome {
	desktop, err := desktoplauncher.Locate()
	if err != nil {
		return launcherOutcome{warning: fmt.Sprintf("no desktop launcher is kept: %v", err)}
	}
	if err := desktop.RemoveAccount(number); err != nil {
		return launcherOutcome{warning: fmt.Sprintf("the desktop launcher was not removed: %v", err)}
	}
	return launcherOutcome{action: launcherRemoved}
}

// loginCmd returns the `claude login` verb.
func loginCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "login [<account>]",
		Short:       "start Claude on a registered account in this terminal, to log it in",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `login starts Claude in this terminal on an account, with its directory exported as
CLAUDE_CONFIG_DIR, so you type /login there; lym types nothing. The account is a
letter of the hub, which this machine maps to its number through
claude.account_numbers, or an account number n. It starts an account that holds
no login, since logging in is its purpose. Given no account it lists the
registered accounts, each with the hub letters that map to it and whether it holds
a login, and asks which one; on a standard input that is no terminal it refuses.
It refuses an account whose number this machine does not register. It always runs
outside tenter, since the login it stores belongs in the account's own directory,
which no session inside tenter reaches.

Example:
  lym claude login B
  lym claude login 3`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runOperatorSession(cmd, "login", args, nil, false, false)
		},
	}
}

// runCmd returns the `claude run` verb.
func runCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "run [<account>] [<claude-arg>...]",
		Short:       "start your own Claude session on a registered account in this terminal",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `run starts your own Claude session in this terminal on an account, with its
directory exported as CLAUDE_CONFIG_DIR, and passes the words after -- to claude.
The account is a letter of the hub, which this machine maps to its number through
claude.account_numbers, or an account number n. It refuses an account that holds
no login, naming lym claude login. Given no account it lists the registered
accounts and asks which one; on a standard input that is no terminal it refuses.
It refuses an account whose number this machine does not register.
While shuttle.tenting is on, it refuses to start from inside a tent.

Example:
  lym claude run B
  lym claude run 2 -- --continue`,
		Args: func(cmd *cobra.Command, args []string) error {
			if before := accountArgs(cmd, args); len(before) > 1 {
				return fmt.Errorf("run takes at most one account before --, got %d; way forward: name one account before --, as in `lym claude run B -- --continue`", len(before))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			before := accountArgs(cmd, args)
			return runOperatorSession(cmd, "run", before, args[len(before):], true, true)
		},
	}
}

// accountArgs returns the arguments of cmd that come before `--`.
func accountArgs(cmd *cobra.Command, args []string) []string {
	if dash := cmd.ArgsLenAtDash(); dash >= 0 {
		return args[:dash]
	}
	return args
}

// runOperatorSession starts the operator's own Claude session for verb on the account given, or the one chosen.
// It passes claudeArgs to claude and sets the exit code to the session's.
// requireLogin refuses an account that holds no login.
// mayConfine lets the session start inside tenter while tenting is on; without it the session always starts outside.
// A refusal is printed through output.Err.
func runOperatorSession(cmd *cobra.Command, verb string, given, claudeArgs []string, requireLogin, mayConfine bool) error {
	return withMachineKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
		number, err := chosenAccount(cmd, verb, given, keeper)
		if err != nil {
			return output.Err(out, err.Error())
		}
		launch, err := keeper.OperatorLaunch(number, requireLogin, claudeArgs)
		if err != nil {
			return output.Err(out, err.Error())
		}
		if mayConfine {
			launch, err = operatorLaunchInTenter(launch, workingLocation(), cmd.ErrOrStderr())
			if err != nil {
				return output.Err(out, err.Error())
			}
		}
		code, err := startOperatorSession(launch, number, cmd.InOrStdin(), clihelp.TerminalWriter(cmd.OutOrStdout()), cmd.ErrOrStderr())
		if err != nil {
			return output.Err(out, err.Error())
		}
		return code
	})
}

// accountNumberOf returns the account number text names.
// A number in decimal names itself, and a hub letter names the number this machine maps it to.
func accountNumberOf(text string, keeper shuttleengine.AccountKeeper) (int, error) {
	if _, err := strconv.Atoi(text); err == nil {
		return parseAccountNumber(text)
	}
	if _, form := beamsetting.ReadAccount(text); form == beamsetting.AccountFormAuto {
		return 0, fmt.Errorf("%q names no account to start a session on; way forward: name a hub letter or an account number, as in `lym claude login B` or `lym claude login 2`", text)
	}
	pick, err := keeper.ResolveAccount(text)
	if err != nil {
		return 0, err
	}
	return pick.Number, nil
}

// chosenAccount returns the account number given names, or, with none given, the one the operator chooses.
// The chooser lists the registered accounts on cmd's error output, each with the hub letters that map to it.
// It reads a letter or a number from its standard input.
// A standard input that is no terminal is refused, naming the forms that pass an account.
func chosenAccount(cmd *cobra.Command, verb string, given []string, keeper shuttleengine.AccountKeeper) (int, error) {
	if len(given) == 1 {
		return accountNumberOf(given[0], keeper)
	}
	in := cmd.InOrStdin()
	if !stdinIsTerminal(in) {
		return 0, fmt.Errorf("lym claude %s was given no account, and standard input is no terminal to choose one on; way forward: name the account, as in `lym claude %s B` or `lym claude %s 2`", verb, verb, verb)
	}
	accounts, err := keeper.RegisteredAccounts()
	if err != nil {
		return 0, err
	}
	if len(accounts) == 0 {
		return 0, errors.New("no account is registered on this machine; way forward: register one with `lym claude account register <n>`")
	}
	prompt := cmd.ErrOrStderr()
	fmt.Fprintln(prompt, "Registered Claude accounts:")
	numbers := make([]int, 0, len(accounts))
	for _, account := range accounts {
		login := "no login"
		if account.LoggedIn {
			login = "logged in"
		}
		letters := "no hub letter"
		if len(account.Letters) > 0 {
			letters = "letters " + strings.Join(account.Letters, ", ")
		}
		fmt.Fprintf(prompt, "  %d  %s  %s  (%s)\n", account.Number, letters, account.Dir, login)
		numbers = append(numbers, account.Number)
	}
	fmt.Fprint(prompt, "Account letter or number: ")
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, fmt.Errorf("read the chosen account: %w", err)
	}
	number, err := accountNumberOf(strings.TrimSpace(line), keeper)
	if err != nil {
		return 0, err
	}
	if !slices.Contains(numbers, number) {
		return 0, fmt.Errorf("account %d is not registered on this machine; way forward: choose one of the listed accounts, or register it with `lym claude account register %d`", number, number)
	}
	return number, nil
}

// stdinIsTerminal reports whether in is an *os.File whose descriptor is a terminal; any other reader is not one.
func stdinIsTerminal(in io.Reader) bool {
	file, ok := in.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

// operatorLaunchInTenter returns launch run inside tenter while tenting is on at location.
// The switch is read through the worktree's config layers.
// A nil location has no layers to turn the switch on, so it keeps its default, off, and launch is returned unchanged.
// In tenting state n/a, on a kernel that cannot enforce tenter's grants, launch is returned unchanged with no warning.
// With the switch on, a call made from inside a tent is an error, and no session starts:
// the account's login and config directory are out of reach there.
// Inside tenter the launch's variables are set again, since tenter passes on only the variables its policy keeps.
// The variables the launch names for a start inside tenter are set there too.
// The session runs on the launch's account as a start inside tenter runs on it:
// its confined config directory and real login file fill the policy's account placeholders,
// and its own variables, which point Claude at the confined directory, win over the launch's.
// The launch is marked as a session, so a lym verb it runs knows it runs inside the tent.
// lym waits on the session, so its temp directory lasts as long as this process's own run directory.
// With the switch on and no tenter to run, it prints a warning to stderr.
// It then returns launch unchanged, so the session starts without tenter.
// A switch that cannot be read is an error naming the way forward, and no session starts, since the switch may be on.
// With the switch on and tenter found, a policy that cannot be read or resolved is an error, and no session starts.
func operatorLaunchInTenter(launch shuttleengine.OperatorLaunch, location *lymcwd.Location, stderr io.Writer) (shuttleengine.OperatorLaunch, error) {
	if location == nil {
		return launch, nil
	}
	switchName := configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey)
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(location), shuttleengine.ConfigSpec().Name)
	if err != nil {
		return shuttleengine.OperatorLaunch{}, fmt.Errorf("the session does not start: %w", shuttleengine.TentingUnreadable(err))
	}
	if cfg.TentingState() != shuttleengine.TentingOn {
		return launch, nil
	}
	if tenting.Inside() {
		return shuttleengine.OperatorLaunch{}, errors.New("the session does not start from inside a tent, since the account's login and config directory are out of reach there; way forward: run the command from a host shell, outside the tent")
	}
	tenterPath := tenting.Look()
	if tenterPath == "" {
		warnOperatorUnconfined(stderr, fmt.Sprintf("%s is on but %s", switchName, tenting.Absence()))
		return launch, nil
	}
	binary := launch.Binary
	// Inside tenter a bare name is looked up on the PATH the policy keeps, so it is resolved on this process's PATH first.
	if resolved, err := exec.LookPath(binary); err == nil {
		binary = resolved
	}
	var account shuttleengine.TentAccount
	placeholders := func() (tenting.Account, error) {
		if launch.Tent == nil {
			return tenting.Account{}, nil
		}
		var err error
		account, err = launch.Tent()
		return tenting.Account{ConfigDir: account.Dir, LoginFile: account.LoginFile}, err
	}
	sessionOwner, err := lymtemp.Dir()
	if err != nil {
		return shuttleengine.OperatorLaunch{}, fmt.Errorf("%s is on but this process's run directory, whose life bounds the session's temp directory, cannot be created, so the session does not start: %w; way forward: fix what it names", switchName, err)
	}
	confinement, err := shuttleengine.AgentConfinement(tenterPath, cfg.BoltDir, location.WorktreePath(), cfg.RecordsDir, sessionOwner, placeholders, nil)
	if err != nil {
		return shuttleengine.OperatorLaunch{}, fmt.Errorf("%s is on but the policy the session starts under cannot be resolved, so the session does not start: %w; way forward: fix what it names, or turn %s off", switchName, err, switchName)
	}
	confinement.Session = true
	maps.Copy(confinement.Env, launch.TentEnv)
	inside := maps.Clone(launch.Env)
	if inside == nil {
		inside = map[string]string{}
	}
	maps.Copy(inside, account.Env)
	launch.Binary, launch.Args = confinement.Argv(binary, launch.Args, inside)
	if confinement.ConfigDir != "" {
		// The config directory is tenter's own variable, set on the process the launch starts, which is tenter.
		env := maps.Clone(launch.Env)
		if env == nil {
			env = map[string]string{}
		}
		env[tenting.ConfigDirEnv] = confinement.ConfigDir
		launch.Env = env
	}
	return launch, nil
}

// warnOperatorUnconfined prints and logs the warning that the operator's session starts outside tenter because of cause.
func warnOperatorUnconfined(stderr io.Writer, cause string) {
	line := "lym claude: " + cause + ", so the session starts without tenter"
	logger.Warn(line)
	fmt.Fprintln(stderr, line)
}

// startOperatorSession runs launch in the foreground on in, out and errOut, and waits for it.
// The session takes this process's environment with launch's variables set, and an empty one removed.
// It returns the session's exit code; a session that does not start is an error.
func startOperatorSession(launch shuttleengine.OperatorLaunch, number int, in io.Reader, out, errOut io.Writer) (int, error) {
	child := exec.Command(launch.Binary, launch.Args...)
	child.Stdin, child.Stdout, child.Stderr = in, out, errOut
	child.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		_, replaced := launch.Env[name]
		return replaced
	})
	for name, value := range launch.Env {
		if value != "" {
			child.Env = append(child.Env, name+"="+value)
		}
	}
	logger.Info("claudecli: spawning the operator's Claude session", "exe", launch.Binary, "args", launch.Args, "account", number)
	err := child.Run()
	logger.Info("claudecli: the operator's Claude session ended", "account", number, "error", err)
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exitErr):
		// ExitCode is -1 for a child a signal ended, which is no exit code to hand on.
		return max(exitErr.ExitCode(), 1), nil
	}
	return 0, fmt.Errorf("start %s on account %d: %w; way forward: install Claude Code, or set claude.binary to its path", launch.Binary, number, err)
}

// cli.go assembles the cobra command tree for the gate module.
// It holds the flags of `lym gate test` and the judge of a run agent's call from its words.
// It also holds the refusal for a failed guard scan.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// SlotBusyExit is the exit code of a capped `lym gate test` call whose run goes on past the caller's keep-warm cap.
// It is EX_TEMPFAIL, not a failure.
// The caller runs the same command again and can tell a run still going from a failing test run.
const SlotBusyExit = 75

// defaultGoBinary is the go command `lym gate test` builds `lym` with.
const defaultGoBinary = "go"

// defaultPipeWaitDelay is how long a tier's or the build's output is still read after its shell exits.
const defaultPipeWaitDelay = gaterun.DefaultPipeWaitDelay

// enclosingGateEnv carries the pid of the `lym gate test` that started go test.
const enclosingGateEnv = gaterun.EnclosingGateEnv

// defaultSamplePeriod is how often the CPU watchdog samples a tier's process tree.
const defaultSamplePeriod = gaterun.DefaultSamplePeriod

// defaultPreTierCeiling bounds the work before a call's first tier.
const defaultPreTierCeiling = 10 * time.Minute

// defaultRerunDelay is how long a tier waits before its one rerun.
// The tier failed on a resource shortage or crashed its test runner.
// The delay is long enough for a burst of short-lived processes elsewhere to end.
const defaultRerunDelay = 10 * time.Second

// defaultFarmGrace is how much longer than a tier's timeout the farm waits before it ends a run.
const defaultFarmGrace = 30 * time.Second

// defaultFarmSetup is what a farm attempt's deadline allows the farm to unpack the tree and set up its repository.
const defaultFarmSetup = 2 * time.Minute

// defaultFarmDependencies bounds a farm attempt's gathering of the dependencies the farm lacks.
// The bound covers its fetches and toolchain programs.
const defaultFarmDependencies = 10 * time.Minute

// Command builds the cobra command tree for the gate module.
func Command() *cobra.Command {
	return newCommand(defaultGoBinary, defaultSamplePeriod, defaultPreTierCeiling, time.Minute, defaultRerunDelay, defaultPipeWaitDelay, defaultDetachSeams())
}

// newCommand builds the gate command tree from its parameters.
// goBinary is the go command a prebuilding tier builds `lym` with;
// samplePeriod is how often the CPU watchdog samples a tier's process tree;
// preTierCeiling bounds the work before the first tier;
// timeoutUnit is the length of one `gate.tiers.<tier>.timeout_min` minute;
// rerunDelay is how long a tier waits before its one rerun after a resource shortage or a crashed test runner;
// pipeWaitDelay is how long a tier's or the build's output is still read after its shell exits;
// seams holds the bounds and launcher of a capped call's front, and the slot poll and load probe of a `test` call.
func newCommand(goBinary string, samplePeriod, preTierCeiling, timeoutUnit, rerunDelay, pipeWaitDelay time.Duration, seams detachSeams) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gate",
		Short: "run the hub's test tiers inside the hub's gate-slot pool",
		// ArbitraryArgs lets this group, as the cobra root of a standalone run, reach GroupRunE.
		// Without it, cobra answers with its own unknown-command error.
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.GroupRunE,
	}

	var dir, tags, base, gate, tier0Base, host string
	var tiers []int
	var upto, copies int
	var cards []string
	var all, guards, wait, mainPackages, stopOnFail, noCarry, diff, restart bool
	testCmd := &cobra.Command{
		Use:         "test [<targets>...]",
		Short:       "run the hub's test tiers once their gate slots are free",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `test runs the tiers of gate.tiers in ascending order, going on past a failed one unless --stop-on-fail.
--gate K runs the tiers and the scope that key K of ` + keyName(gatesKey) + ` names.
Scope card needs --card <id> per card, all runs every tier whole bar --diff, --tier0-base, ` + tierKeyName("<tier>", tierDiffOnlyLeaf) + ` and, on ` + gateslot.FinalizeGateKey + `, a change inside ` + gateslot.RiskLowPathsKeyName() + `, diff the diff scope, own the changed packages alone.
Scope marked runs only the key's //lym:only tests.
While ` + keyName(scoperKey) + ` is go, a --gate call skips other keys' //lym:only tests.
<targets> beside --gate replace the scope, or narrow scope marked.
--tier N names a tier and may repeat; default tier0 without --upto or --gate.
--upto N adds every declared tier from 0 through N, bar a manual one, which --tier alone runs.
Each tier takes the gate slots it asks for, bounded by its ` + tierKeyName("<tier>", tierTimeoutMinLeaf) + `.
Without --wait, an agent strand's call runs in a detached runner it starts or joins and answers done false with exit 75 once its keep-warm cap passes:
run the same command again in a turn that does nothing else, so the prompt cache stays warm; it then prints the result.
After an edit a running run is joined, its result for the earlier tree, unless --restart; an ended one starts over.
With --wait, and with no strand, tiers run in this process.
The exit code is the first failing run's own, or 0.
Without --gate the scope is the explicit <targets>, --all, --card <id>, --base <rev>, or the diff from the pair's parent branch merge base.
Arguments after "--" fill each tier's {args}.
A --filter among them replaces the tier's filter where the command holds {filter}.
--guards, and a narrower scope while ` + keyName(scoperKey) + ` is go, also run the //lym:guard tests outside the scope;
a --gate card call without --guards runs only those of the tiers it lists or they cover.

Examples:

  lym gate test --wait ./internal/foo
  lym gate test --wait --gate card --card 3
  lym gate test ./... -- -run TestSomething -count=1`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			request := testRequest{
				goBinary: goBinary, samplePeriod: samplePeriod, preTierCeiling: preTierCeiling, timeoutUnit: timeoutUnit, rerunDelay: rerunDelay, pipeWaitDelay: pipeWaitDelay,
				farmGrace: defaultFarmGrace, farmSetup: defaultFarmSetup, slotPoll: seams.slotPoll, hostLoad: seams.hostLoad,
				stderr: cmd.ErrOrStderr(), dir: dir, tags: tags, gate: gate, tiers: tiers, cards: cards, mainPackages: mainPackages, base: base, all: all, guards: guards, targets: args,
				upto: upto, uptoGiven: cmd.Flags().Changed("upto"), stopOnFail: stopOnFail, copies: copies, noCarry: noCarry, diff: diff, tier0Base: tier0Base, host: host, restart: restart,
				phase: phaseFrom(cmd.Context()), frontTree: frontTreeFrom(cmd.Context()), runAgent: os.Getenv(agentname.StrandNameEnv) != "",
			}
			if dash := cmd.ArgsLenAtDash(); dash >= 0 {
				request.targets, request.args = args[:dash], args[dash:]
			}
			if call, capped := cappedCall(cmd.Context(), request, wait, seams); capped {
				clihelp.SetExit(cmd.Context(), runFront(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), call, seams))
				return nil
			}
			clihelp.SetExit(cmd.Context(), runTest(cmd.Context(), cmd.OutOrStdout(), request))
			return nil
		},
	}
	testCmd.Flags().StringVarP(&dir, "dir", "C", "", "directory the tiers run in, with explicit targets only; defaults to each tier's own dir, where a target path that names nothing is read from the worktree root")
	testCmd.Flags().StringVar(&tags, "tags", "", "refused: name the tier that compiles the tags with --tier")
	testCmd.Flags().StringVar(&gate, "gate", "", "key of "+keyName(gatesKey)+" whose tiers and scope the call runs; goes with none of --tier, --upto, --all and --base")
	testCmd.Flags().Var(&tierFlagValue{numbers: &tiers}, "tier", "tier number to run, such as 3 for tier3; repeatable, default 0")
	testCmd.Flags().IntVar(&upto, "upto", 0, "run every declared tier numbered 0 through N but the manual ones")
	testCmd.Flags().StringArrayVar(&cards, "card", nil, "plan card id whose packages, and the packages that depend on them, are the scope; under --gate card every tier runs the cards' packages alone, and the guard step only the guard tests of the tiers the key lists or they cover; under --gate batch a tier above tier0 that does not cover tier0 runs the cards' packages alone; repeatable")
	testCmd.Flags().BoolVar(&mainPackages, gateslot.MainPackagesFlag, false, "with --card under the go scoper, add every package main of tier0's module to the scope")
	testCmd.Flags().StringVar(&base, "base", "", "revision whose diff to the working tree is the scope")
	testCmd.Flags().BoolVar(&all, "all", false, "run every tier over its all_targets")
	testCmd.Flags().BoolVar(&guards, "guards", false, "after the listed tiers, run every //lym:guard test of the module under the tier its file belongs to")
	testCmd.Flags().BoolVar(&stopOnFail, gateslot.StopOnFailFlag, false, "end the call at its first failed run, so no later tier, vet or guard run starts")
	testCmd.Flags().BoolVar(&noCarry, gateslot.NoCarryFlag, false, "run every tier of the call even where its last green run covers the unchanged tree")
	testCmd.Flags().BoolVar(&diff, gateslot.DiffFlag, false, "with --gate naming a key of scope all, run its tiers over the diff from the merge base with the parent branch instead of the whole tree")
	testCmd.Flags().StringVar(&tier0Base, gateslot.Tier0BaseFlag, "", "with --gate naming a key of scope all, run tier0 over the diff from this revision to the working tree and the key's other tiers whole")
	testCmd.Flags().IntVar(&copies, "copies", 0, "with --gate and explicit targets, run this many copies of the key's one tier side by side inside one slot lease; 0 is off")
	testCmd.Flags().StringVar(&host, hostFlag, "", "where the call's tier runs go, auto, local, farm or farm-first, in place of "+gateHostKeyName())
	testCmd.Flags().BoolVar(&wait, "wait", false, "run the tiers in this process and block until they end, instead of in the detached runner an agent call starts or joins")
	testCmd.Flags().BoolVar(&restart, gatecore.RestartFlag, false, "abandon the detached run an earlier agent call of the same command started when HEAD's tree or the dirty paths changed since, and start a fresh one over the current tree; without it the call joins that run while it goes on")
	cmd.AddCommand(testCmd)
	cmd.AddCommand(statusCmd())
	cmd.AddCommand(timedHostRuleCmd())
	cmd.AddCommand(farmCmd())
	cmd.AddCommand(reportCmd())
	cmd.AddCommand(baselineCmd())
	cmd.AddCommand(cardVerifyCmd(seams))
	cmd.AddCommand(redFirstCmd(goBinary, samplePeriod, preTierCeiling, timeoutUnit, rerunDelay, pipeWaitDelay))
	cmd.AddCommand(runnerCmd(func() *cobra.Command {
		return newCommand(goBinary, samplePeriod, preTierCeiling, timeoutUnit, rerunDelay, pipeWaitDelay, seams)
	}, seams))

	return cmd
}

// tierFlagValue is the value of the repeatable --tier flag: the tier numbers in the order typed.
// Each comma-separated word must be a number;
// any other word, such as a tier's name, is refused with the number form as its way forward,
// so a caller who typed the name succeeds on the next try.
type tierFlagValue struct {
	numbers *[]int
}

// Set implements pflag.Value by appending the numbers of one --tier value.
func (v *tierFlagValue) Set(value string) error {
	words := strings.Split(value, ",")
	parsed := make([]int, 0, len(words))
	for _, word := range words {
		number, err := strconv.Atoi(strings.TrimSpace(word))
		if err != nil {
			return errors.New(tierNumberRefusal(strings.TrimSpace(word)))
		}
		parsed = append(parsed, number)
	}
	*v.numbers = append(*v.numbers, parsed...)
	return nil
}

// String implements pflag.Value.
func (v *tierFlagValue) String() string {
	words := make([]string, len(*v.numbers))
	for i, number := range *v.numbers {
		words[i] = strconv.Itoa(number)
	}
	return "[" + strings.Join(words, ",") + "]"
}

// Type implements pflag.Value.
func (v *tierFlagValue) Type() string {
	return "intSlice"
}

// RefusesRunAgentCall reports whether cfg's gate refuses a run agent's `lym gate test` call of words.
// Such a call is refused for starting every tmux test of its scope.
// words are the call's words after `test`, flags and targets as typed;
// words that do not parse as the verb's flags refuse nothing.
func RefusesRunAgentCall(cfg gateslot.Config, words []string) bool {
	testCmd, _, err := Command().Find([]string{"test"})
	if err != nil {
		panic(fmt.Sprintf("gate: the gate command tree holds no test command: %v", err))
	}
	if testCmd.ParseFlags(words) != nil {
		return false
	}
	flags := testCmd.Flags()
	request := testRequest{runAgent: true, targets: flags.Args(), uptoGiven: flags.Changed("upto")}
	if dash := flags.ArgsLenAtDash(); dash >= 0 {
		request.targets = request.targets[:dash]
	}
	request.tiers = *flags.Lookup("tier").Value.(*tierFlagValue).numbers
	request.upto, _ = flags.GetInt("upto")
	return tmuxTierRefusal(cfg, request) != ""
}

// tierNumberRefusal is the refusal for a --tier word that is no number.
// A word that is a tier's name gets that tier's number in its example, and any other word tier0's.
func tierNumberRefusal(word string) string {
	example := 0
	if number, err := strconv.Atoi(strings.TrimPrefix(word, tierNamePrefix)); err == nil {
		example = number
	}
	return fmt.Sprintf("--tier takes a tier number, and %q is none; way forward: pass the number alone, as in --tier %d for %s, then re-run the same command", word, example, tierName(example))
}

// testRequest is one `lym gate test` invocation after flag parsing.
type testRequest struct {
	// goBinary is the go command a prebuilding tier builds `lym` with.
	goBinary string
	// samplePeriod is how often the CPU watchdog samples a tier's process tree.
	samplePeriod time.Duration
	// preTierCeiling bounds the work before the first tier.
	preTierCeiling time.Duration
	// timeoutUnit is the length of one `gate.tiers.<tier>.timeout_min` minute.
	timeoutUnit time.Duration
	// rerunDelay is how long a tier waits before its one rerun after a resource shortage or a crashed test runner.
	rerunDelay time.Duration
	// hostLoad reads the busy share of this machine's CPU time that a budget re-run on it is judged against;
	// nil reads none, so no re-run counts as loaded.
	hostLoad hostLoadProbe
	// pipeWaitDelay is how long a tier's or the build's output is still read after its shell exits.
	pipeWaitDelay time.Duration
	// farmGrace is how much longer than a tier's timeout the farm waits before it ends a run.
	farmGrace time.Duration
	// farmSetup is what a farm attempt's deadline allows the farm to unpack the tree and set up its repository.
	farmSetup time.Duration
	// farmDependencies bounds a farm attempt's gathering of the dependencies the farm lacks;
	// zero takes defaultFarmDependencies.
	farmDependencies time.Duration
	// slotPoll is the pause between slot acquire attempts while every slot is held; zero takes the pool's own.
	slotPoll time.Duration
	// niceness is the nice value of a tier's or the build's shell on Unix; 0 is the default.
	niceness int
	// stderr receives the verb's lines beside its output:
	// the CPU watchdog's quit, the memory guard's kills, a tier's timeout or memory cap, and each tier's summary.
	stderr io.Writer
	// dir is the -C value as typed; empty means the tier's own dir.
	dir  string
	tags string
	// gate is the --gate key: its tiers run and its scope form applies; empty for a call with manual flags.
	gate string
	// tiers are the --tier values as typed; empty means tier0 unless uptoGiven.
	tiers []int
	// upto is the --upto value, read only when uptoGiven.
	upto      int
	uptoGiven bool
	// cards are the --card values.
	cards []string
	// mainPackages is the --main-packages flag: a --card scope under the go scoper adds the module's main packages.
	mainPackages bool
	// base is the --base revision.
	base string
	// all is the --all flag: every listed tier runs over its all_targets.
	all bool
	// guards is the --guards flag: run the guard step after the listed tiers.
	guards bool
	// stopOnFail is the --stop-on-fail flag: the call ends at its first failed run, bar one that judged no code.
	stopOnFail bool
	// noCarry is the --no-carry flag: every tier of the call runs as a carry: false tier does, so no green record is carried.
	noCarry bool
	// diff is the --diff flag: a --gate key of scope all runs its tiers over the computed scope instead of the whole tree.
	diff bool
	// tier0Base is the --tier0-base revision.
	// A --gate key of scope all then runs tier0 over the diff from it, and its other tiers whole.
	tier0Base string
	// copies is the --copies value: how many copies of the gate key's one tier run side by side; 0 is off.
	copies int
	// host is the --host value: auto, local, farm or farm-first.
	// In the hub's own worktree with the farm on, empty places an upkeep call as farm and reads beam.gate_host for any other.
	// Elsewhere empty places as auto.
	host string
	// restart is the --restart flag: a capped call abandons its key's run over a changed tree and starts a fresh one.
	// It is no word of the call, so it keeps the key of the run it abandons.
	restart bool
	// runsLive is set for a call whose every run, guard steps included, must start its tests:
	// a --no-carry call, a --copies call and one whose gate key sets `gate.gates.<key>.reuse` to false.
	runsLive bool
	// copiesRun is how many copies the tier run in progress runs; 0 runs the tier once.
	// runWithSlots sets it once the lease is held.
	copiesRun int
	// runAgent is true when the call comes from a run agent's session, which the strand name in its environment shows.
	// Only the verb's flag parsing sets it.
	runAgent bool
	// targets are the arguments before `--`.
	targets []string
	// args are the arguments after `--`, which fill each tier's {args}.
	args []string
	// terms are the class filter terms each invocation of explicit targets runs under; only `lym gate red-first` sets them.
	terms []string
	// checkoutRoot, when set, replaces the worktree root that the tiers' dirs and the build's dir resolve against.
	// `lym gate red-first` sets it to a checkout of the base, so the hub's tiers build and run that code.
	checkoutRoot string
	// junitFile, when set, is the JUnit XML file a `results: junit` tier writes, and it stays after counting.
	// `lym gate red-first` sets it for a call of one tier and one invocation, and judges the tests from the file.
	junitFile string

	// The fields below are filled by runTest once the hub is resolved and the config loaded, and read by the tier runs.

	// hubEnv is the hub's env.yaml variables, which the call's children run with.
	hubEnv envconfig.Config
	// confinement is the tenter the call's local tier commands and build step run inside.
	// confinementResolved is set once it is resolved, so a call resolves it, and checks a start of tenter, once.
	confinement         tenting.Confinement
	confinementResolved bool
	// sessionEnv is the environment of the session that started the call, against which each tier's env is compared.
	sessionEnv []string
	// root is the worktree root the tiers' dirs and a prebuild are relative to.
	root string
	// prebuiltStore is the hub's store of prebuilt `lym` binaries; empty outside a hub.
	prebuiltStore string
	// lymStamp names the VCS identity a `lym` built from root carries, as gaterun.BuildStamp renders it.
	// It is empty when the call did not read the tree it starts on, so every prebuild builds.
	lymStamp string
	// tierTestsUnread is set when the scope kind of the hub's language row reads no Go test files of a tier run's targets.
	// Its {test_targets} then takes every target, and a tier asking for a prebuilt `lym` always builds it.
	tierTestsUnread bool
	// busyQuit is the CPU watchdog's busy window; 0 turns it off.
	busyQuit time.Duration
	// watching is whether the CPU watchdog applies to this run.
	watching bool
	// memoryQuit is the bytes a test binary's tree may hold before the memory guard kills it.
	memoryQuit int64
	// memoryGuarding is whether the memory guard applies to this run.
	memoryGuarding bool
	// goNotices is set when the hub's language row takes Go's extras.
	// Only then does a tier run log and print its `-trimpath` line, and print its started line.
	goNotices bool
	// held are the sorted names of the `//lym:only` tests whose marker does not name the call's --gate key.
	// Every listed tier run skips them and the guard step leaves them out; empty without --gate or under another scoper.
	held []string
	// marked holds the `//lym:only` tests whose marker names the call's --gate key.
	// It groups them by their file's tier, then by package directory relative to the scanned module;
	// a key of scope marked runs them in its guard step.
	marked map[int]map[string][]string
	// observer hears each tier start and end; its zero value observes nothing.
	observer TierObserver
	// phase, when set, hears where the call stands as each tier waits for slots and runs; only a detached runner sets it.
	phase func(runPhase)
	// frontTree is the tree identity the front of a detached run read before it started the runner; nil for any other call.
	frontTree *treeRecord
	// processCapFor runs the process cap over a tier run's marker; nil means the production cap.
	// A test replaces it so the cap trips without a runaway.
	processCapFor func(ctx context.Context, marker string) string
	// memoryGuardFor runs the memory guard over a tier run's command; nil means the production guard.
	// A test replaces it so the guard kills without a runaway.
	memoryGuardFor func(ctx context.Context, pid int) []gaterun.GuardKill
}

// absoluteDir returns the directory a request runs in: dir made absolute against cwd, or cwd when dir is empty.
// It fails when a named directory does not exist or is not a directory.
func absoluteDir(cwd, dir string) (string, error) {
	if dir == "" {
		return cwd, nil
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	dir = filepath.Clean(dir)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("gate test: -C directory %q does not exist; way forward: pass an existing directory to -C", dir)
	}
	return dir, nil
}

// guardScanRefusal is the refusal text for a failed module guard scan of moduleDir.
// A guard-scan error names its file, and its line when it has one, with the way forward its kind gives;
// any other error names the module directory.
func guardScanRefusal(moduleDir string, err error) string {
	facts := gatecore.ScanFacts{Kind: gatecore.ScanFailed, Message: err.Error(), ModuleDir: moduleDir}
	var scanErr *impactset.GuardScanError
	if errors.As(err, &scanErr) {
		facts.File, facts.Line = scanErr.File, scanErr.Line
		switch scanErr.Kind {
		case impactset.GuardMisplaced, impactset.WatchMalformed:
			facts.Kind = gatecore.ScanMarker
		case impactset.GuardWrongTier:
			facts.Kind = gatecore.ScanWrongTier
		default:
			facts.Kind = gatecore.ScanUnparsed
		}
	}
	return gatecore.GuardScanRefusal(facts)
}

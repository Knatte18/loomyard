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
)

// SlotBusyExit is the exit code of a capped `lym gate test` call whose run goes on past its keep-warm cap.
// It is EX_TEMPFAIL, not a test failure.
// It tells a run still going apart from a failing test run.
const SlotBusyExit = 75

// defaultGoBinary is the go command that builds `lym`.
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
// The delay is long enough for a burst of short-lived processes elsewhere to end.
const defaultRerunDelay = 10 * time.Second

// defaultFarmGrace is how much longer than a tier's timeout the farm waits before it ends a run.
const defaultFarmGrace = 30 * time.Second

// defaultFarmSetup is the time a farm attempt's deadline allows the farm to set up its repository.
const defaultFarmSetup = 2 * time.Minute

// defaultFarmDependencies bounds a farm attempt's gathering of one language's dependencies the farm lacks.
const defaultFarmDependencies = 10 * time.Minute

// Command returns the command tree of the gate module.
func Command() *cobra.Command {
	return newCommand(defaultGoBinary, defaultSamplePeriod, defaultPreTierCeiling, time.Minute, defaultRerunDelay, defaultPipeWaitDelay, defaultDetachSeams())
}

// newCommand returns the gate command tree that the given values configure.
// The go command is the one a prebuilding tier builds `lym` with.
// The sample period sets how often the CPU watchdog samples a tier's process tree,
// and the pre-tier ceiling bounds the work before the first tier.
// The timeout unit is the length of one minute of a tier's configured timeout.
// The rerun delay is how long a tier waits before its one rerun after a resource shortage or a crashed test runner,
// and the pipe wait delay is how long a tier's or the build's output is still read after its shell exits.
// The seams hold the bounds and launcher of a capped call's front, and the slot poll and load probe of a `test` call.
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
	var all, guards, guardsOnly, wait, mainPackages, stopOnFail, noCarry, diff, restart bool
	testCmd := &cobra.Command{
		Use:         "test [<targets>...]",
		Short:       "run the hub's test tiers once their gate slots are free",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `Can be used to prove that a change passes the hub's tests without overloading the machine.
It runs the tiers of gate.tiers in ascending order, going on past a failed one.
Scope card needs --card <id> per card, all runs every tier whole bar --diff, --tier0-base, ` + tierKeyName("<tier>", tierDiffOnlyLeaf) + ` and, on ` + gateslot.FinalizeGateKey + `, a change inside ` + gateslot.RiskLowPathsKeyName() + `, diff the diff scope, own the changed packages and the readers of a changed embed.
Scope marked runs only the key's //lym:only tests.
A --gate call skips other keys' //lym:only tests of its Go tiers, bar one whose name another package's test shares.
<targets> beside --gate replace the scope, or narrow scope marked.
Each tier is bounded by its ` + tierKeyName("<tier>", tierTimeoutMinLeaf) + `.
Without --wait, an agent strand's call runs in a detached runner it starts or joins and answers done false with exit 75 once its keep-warm cap passes:
run the same command again in a turn that does nothing else; it then prints the result.
After an edit a running run is joined, its result for the earlier tree, unless --restart; an ended one starts over.
A red --gate card call of an agent may run a cold fixer, which commits on your branch as "fix: <summary>" before the call answers.
The exit code is the first failing run's own, or 0.
Without --gate the scope is the explicit <targets>, --all, --card <id>, --base <rev>, or the diff from the parent merge base.
Arguments after "--" fill each tier's {args}.
A --filter among them replaces the tier's filter where the command holds {filter}.
A tier that takes no targets selects tests by a filter there.
VSTest shows a passing test's output only with --logger "console;verbosity=detailed" there.
--guards, and a narrower Go tier scope, also run the //lym:guard tests outside the scope and, bar --all, the //lym:seam tests over edited packages;
a --gate card call without --guards runs only those of the tiers it lists or they cover.

Examples:

  lym gate test --wait ./internal/foo
  lym gate test ./... -- -run TestSomething`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			request := testRequest{
				goBinary: goBinary, samplePeriod: samplePeriod, preTierCeiling: preTierCeiling, timeoutUnit: timeoutUnit, rerunDelay: rerunDelay, pipeWaitDelay: pipeWaitDelay,
				farmGrace: defaultFarmGrace, farmSetup: defaultFarmSetup, slotPoll: seams.slotPoll, hostLoad: seams.hostLoad,
				stderr: cmd.ErrOrStderr(), dir: dir, tags: tags, gate: gate, tiers: tiers, cards: cards, mainPackages: mainPackages, base: base, all: all, guards: guards, guardsOnly: guardsOnly, targets: args,
				upto: upto, uptoGiven: cmd.Flags().Changed("upto"), stopOnFail: stopOnFail, copies: copies, noCarry: noCarry, diff: diff, tier0Base: tier0Base, host: host, restart: restart,
				phase: phaseFrom(cmd.Context()), frontTree: frontTreeFrom(cmd.Context()), runAgent: os.Getenv(agentname.StrandNameEnv) != "",
				orch: strandRole(os.Getenv(agentname.StrandNameEnv)) == agentname.RoleOrch, ownCall: os.Getenv(gateslot.OwnCallEnv) != "",
			}
			if dash := cmd.ArgsLenAtDash(); dash >= 0 {
				request.targets, request.args = args[:dash], args[dash:]
			}
			// A detached runner gets no strand name, so the scope a run agent's call takes is set here, in its words.
			request = overWholeTier(cmd.Context(), request)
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
	testCmd.Flags().Var(&tierFlagValue{numbers: &tiers}, "tier", "tier to run, by number or name, such as 3 or tier3; repeatable, default 0 without --upto or --gate, and beside it, in a call that names no scope either, the lowest tier of each other language and folder the diff touches")
	testCmd.Flags().IntVar(&upto, "upto", 0, "run every declared tier numbered 0 through N but the manual ones")
	testCmd.Flags().StringArrayVar(&cards, "card", nil, "plan card id whose packages, and the packages that depend on them, are the scope; under --gate card every tier runs the cards' packages alone, and the guard step only the guard tests of the tiers the key lists or they cover; under --gate batch a Go tier above the lowest Go tier that does not cover that tier runs the cards' packages alone; repeatable")
	testCmd.Flags().BoolVar(&mainPackages, gateslot.MainPackagesFlag, false, "with --card, add every package main of tier0's module to the scope of the go tiers")
	testCmd.Flags().StringVar(&base, "base", "", "revision whose diff to the working tree is the scope")
	testCmd.Flags().BoolVar(&all, "all", false, "run every tier over its all_targets")
	testCmd.Flags().BoolVar(&guards, gateslot.GuardsFlag, false, "after the listed tiers, run every //lym:guard test of the module, and without --all the //lym:seam tests over edited packages, under the tier its file belongs to")
	testCmd.Flags().BoolVar(&guardsOnly, gateslot.GuardsOnlyFlag, false, "with --gate, run no listed tier, only the module's //lym:guard tests and the //lym:seam tests over edited packages, for a change that no package's own tests cover")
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
	cmd.AddCommand(testsJudgedCmd())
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
// Each comma-separated word is a number, such as 2, or a tier's name as the gate prints it, such as tier2.
type tierFlagValue struct {
	numbers *[]int
}

// Set implements pflag.Value by appending the numbers of one --tier value.
func (v *tierFlagValue) Set(value string) error {
	words := strings.Split(value, ",")
	parsed := make([]int, 0, len(words))
	for _, word := range words {
		word = strings.TrimSpace(word)
		number, err := strconv.Atoi(strings.TrimPrefix(word, tierNamePrefix))
		if err != nil {
			return errors.New(tierNumberRefusal(word))
		}
		parsed = append(parsed, number)
	}
	*v.numbers = append(*v.numbers, parsed...)
	return nil
}

// String implements pflag.Value and returns the tier numbers as a bracketed, comma-separated list.
func (v *tierFlagValue) String() string {
	words := make([]string, len(*v.numbers))
	for i, number := range *v.numbers {
		words[i] = strconv.Itoa(number)
	}
	return "[" + strings.Join(words, ",") + "]"
}

// Type implements pflag.Value and returns `intSlice`.
func (v *tierFlagValue) Type() string {
	return "intSlice"
}

// RefusesRunAgentCall reports whether cfg's gate refuses a run agent's `lym gate test` call of words.
// Such a call would start every tmux test of its scope, or names no single test of a tier3 that is not billed.
// words are the call's words after `test`, flags and targets as typed; a word may keep its shell quotes.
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
	request := testRequest{runAgent: true, uptoGiven: flags.Changed("upto")}
	unquote := strings.NewReplacer("'", "", `"`, "")
	for _, word := range flags.Args() {
		request.targets = append(request.targets, unquote.Replace(word))
	}
	if dash := flags.ArgsLenAtDash(); dash >= 0 {
		request.targets, request.args = request.targets[:dash], request.targets[dash:]
	}
	request.tiers = *flags.Lookup("tier").Value.(*tierFlagValue).numbers
	request.upto, _ = flags.GetInt("upto")
	request.gate, _ = flags.GetString("gate")
	request.gate = unquote.Replace(request.gate)
	return runAgentRefusal(cfg, request) != ""
}

// tierNumberRefusal returns the refusal for a --tier word that is neither a tier number nor a tier's name.
func tierNumberRefusal(word string) string {
	return fmt.Sprintf("--tier takes a tier number or a tier's name, and %q is neither; way forward: pass one of them, as in --tier 0 or --tier %s, then re-run the same command", word, tierName(0))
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
	// rerunDelay is how long a tier waits before its one rerun.
	rerunDelay time.Duration
	// hostLoad reads the load that a budget re-run on this machine is judged against.
	// A nil hostLoad reads none, so no re-run counts as loaded.
	hostLoad hostLoadProbe
	// pipeWaitDelay is how long a tier's or the build's output is still read after its shell exits.
	pipeWaitDelay time.Duration
	// quietAfter is how long a tier's command prints nothing before the verb names what it still runs.
	// Zero takes defaultQuietAfter.
	quietAfter time.Duration
	// farmGrace is how much longer than a tier's timeout the farm waits before it ends a run.
	farmGrace time.Duration
	// farmSetup is the time a farm attempt's deadline allows the farm to set up its repository.
	farmSetup time.Duration
	// farmDependencies bounds a farm attempt's gathering of one language's dependencies the farm lacks.
	// Zero takes defaultFarmDependencies.
	farmDependencies time.Duration
	// slotPoll is the pause between slot acquire attempts while every slot is held.
	// Zero takes the pool's own.
	slotPoll time.Duration
	// niceness is the nice value of a tier's or the build's shell on Unix.
	// 0 is the default.
	niceness int
	// stderr receives the verb's lines beside its output:
	// the CPU watchdog's quit, the memory guard's kills, a tier's timeout or memory cap, and each tier's summary.
	stderr io.Writer
	// dir is the -C value as typed.
	// Empty means the tier's own dir.
	dir  string
	tags string
	// gate is the --gate key: its tiers run and its scope form applies.
	// It is empty for a call with manual flags.
	gate string
	// tiers are the --tier values as typed.
	// Empty means tier0 unless uptoGiven.
	tiers []int
	// upto is the --upto value, read only when uptoGiven.
	upto      int
	uptoGiven bool
	// cards are the --card values.
	cards []string
	// mainPackages is the --main-packages flag: a --card scope of the go tiers adds the module's main packages.
	mainPackages bool
	// base is the --base revision.
	base string
	// all is the --all flag: every listed tier runs over its all_targets.
	all bool
	// guards is the --guards flag: run the guard step after the listed tiers.
	guards bool
	// guardsOnly is the --guards-only flag: no listed tier of the --gate key runs a command, and the guard step runs.
	guardsOnly bool
	// stopOnFail is the --stop-on-fail flag: the call ends at its first failed run, bar one that judged no code.
	stopOnFail bool
	// noCarry is the --no-carry flag: every tier of the call runs as a carry: false tier does, so no green record is carried.
	noCarry bool
	// diff is the --diff flag: a --gate key of scope all runs its tiers over the computed scope instead of the whole tree.
	diff bool
	// tier0Base is the --tier0-base revision.
	// A --gate key of scope all then runs tier0 over the diff from it, and its other tiers whole.
	tier0Base string
	// copies is the --copies value: how many copies of the gate key's one tier run side by side.
	// 0 is off.
	copies int
	// host is the --host value: auto, local, farm or farm-first.
	// In the hub's own worktree with the farm on, empty places an upkeep call as farm and reads beam.gate_host for any other.
	// A finalize call so placed by auto goes farm-first.
	// Elsewhere empty places as auto.
	host string
	// restart is the --restart flag: a capped call abandons its key's run over a changed tree and starts a fresh one.
	// It is no word of the call, so it keeps the key of the run it abandons.
	restart bool
	// runsLive is set for a call whose every run, guard steps included, must start its tests:
	// a --no-carry call, a --copies call and one whose gate key sets `gate.gates.<key>.reuse` to false.
	runsLive bool
	// copiesRun is how many copies the tier run in progress runs.
	// 0 runs the tier once.
	// It is set once the lease is held.
	copiesRun int
	// runAgent is true when the call comes from a run agent's session, which the strand name in its environment shows.
	// Only the verb's flag parsing sets it.
	runAgent bool
	// orch is true when that session is an orch's.
	// An orch may run the whole tmux tier, and more than one test of a tier3 that is not billed.
	orch bool
	// ownCall is true when lym starts the call itself, so no agent's session gives it an account.
	ownCall bool
	// targets are the arguments before `--`.
	targets []string
	// siteNote, when set, ends the site label of the call's slot waits and holder records.
	siteNote string
	// args are the arguments after `--`, which fill each tier's {args}.
	args []string
	// terms are the class filter terms each invocation of explicit targets runs under.
	terms []string
	// checkoutRoot, when set, replaces the worktree root that the tiers' dirs and the build's dir resolve against.
	checkoutRoot string
	// junitFile, when set, is the JUnit XML file a `results: junit` tier writes,
	// and it stays after counting.
	junitFile string
	// trxDir, when set, is an existing directory in which the TRX files of the tier runs stay after counting.
	trxDir string

	// The fields below are filled once the hub is resolved and the config loaded,
	// except the observer, the phase, the front tree and the two production seams at the end.

	// hubEnv is the hub's env.yaml variables.
	hubEnv envconfig.Config
	// tents says which tier runs of the call run in a tent.
	tents gateTents
	// sessionEnv is the environment of the session that started the call.
	sessionEnv []string
	// machineZone names this machine's time zone, which a farm run of a call without TZ gets; empty when it is not known.
	machineZone string
	// root is the worktree root the tiers' dirs and a prebuild are relative to.
	root string
	// prebuiltStore is the hub's store of prebuilt `lym` binaries.
	// It is empty outside a hub.
	prebuiltStore string
	// lymStamp names the VCS identity a `lym` built from root carries.
	// It is empty when the call did not read the tree it starts on, so every prebuild builds.
	lymStamp string
	// lymBuildFlags are further flags of the `go build` of a prebuilt `lym`.
	// A call that sets one builds at every prebuild.
	lymBuildFlags []string
	// tierTestsUnread is set when no scope kind of the hub's languages reads the Go test files of a tier run's targets.
	// Its {test_targets} then takes every target,
	// and a tier asking for a prebuilt `lym` always builds it.
	tierTestsUnread bool
	// busyQuit is the CPU watchdog's busy window.
	// 0 turns it off.
	busyQuit time.Duration
	// watching is whether the CPU watchdog applies to this run.
	watching bool
	// memoryQuit is the bytes a test binary's tree may hold before the memory guard kills it.
	memoryQuit int64
	// memoryGuarding is whether the memory guard applies to this run.
	memoryGuarding bool
	// farmSendings holds what the call's farm runs were sent.
	// Nil gives each run one of its own.
	farmSendings *farmSendings
	// goNotices is set when the row of one of the hub's languages takes Go's extras.
	// Only then does a run of a tier of that language log and print its `-trimpath` line, and print its started line.
	goNotices bool
	// held are the sorted names of the `//lym:only` tests whose marker does not name the call's --gate key.
	// Every listed tier run skips them,
	// and the guard step leaves them out.
	// Empty without --gate or under another scoper.
	held []string
	// marked holds the `//lym:only` tests whose marker names the call's --gate key.
	// It groups them by their file's tier, then by package directory relative to the scanned module.
	// A key of scope marked runs them in its guard step.
	marked map[int]map[string][]string
	// observer hears each tier start and end.
	// Its zero value observes nothing.
	observer TierObserver
	// phase, when set, hears where the call stands as each tier waits for slots and runs.
	phase func(runPhase)
	// turn has one run at a time hold slots of this machine while the call's runs go in two lanes.
	// Nil while they go in turn.
	turn *machineTurn
	// frontTree is the tree identity of a detached run, read before its runner started.
	// Nil for any other call.
	frontTree *treeRecord
	// processCapFor runs the process cap over a tier run's marker.
	// Nil means the production cap.
	processCapFor func(ctx context.Context, marker string) string
	// memoryGuardFor runs the memory guard over a tier run's command.
	// Nil means the production guard.
	memoryGuardFor func(ctx context.Context, pid int) gaterun.GuardReport
	// memoryRoom returns the bytes a tier run that starts now may take, given the tier's own memory limit in bytes.
	// Either is 0 for no known limit.
	// Nil means this machine's.
	memoryRoom func(tierLimit int64) int64
	// earlierPeaks returns the most memory, in bytes, each package held in earlier runs of a tier.
	// Nil knows of none.
	earlierPeaks func(tier int) map[string]int64
}

// absoluteDir returns the directory a request runs in: dir made absolute against cwd, or cwd when dir is empty.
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

// guardScanRefusal returns the refusal text for a failed module guard scan of moduleDir.
func guardScanRefusal(moduleDir string, err error) string {
	facts := gatecore.ScanFacts{Kind: gatecore.ScanFailed, Message: err.Error(), ModuleDir: moduleDir}
	var scanErr *impactset.GuardScanError
	if errors.As(err, &scanErr) {
		facts.File, facts.Line = scanErr.File, scanErr.Line
		switch scanErr.Kind {
		case impactset.GuardMisplaced, impactset.SeamMalformed, impactset.WatchMalformed:
			facts.Kind = gatecore.ScanMarker
		case impactset.GuardWrongTier:
			facts.Kind = gatecore.ScanWrongTier
		default:
			facts.Kind = gatecore.ScanUnparsed
		}
	}
	return gatecore.GuardScanRefusal(facts)
}

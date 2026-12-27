// pusher.go implements the hidden `pusher` loom verb, the process of a target's background pusher.
// A pair's pusher runs loom's pre-push check, which is why the verb lives here.

package loomcli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/spf13/cobra"
)

// pusherResolveWayForward ends the refusal of a pusher whose --worktree names no code worktree.
const pusherResolveWayForward = "; way forward: run lym loom pusher --worktree with the path of an existing code worktree; the next commit, dobby tick or resume starts the pusher again"

// pusherHubWayForward ends the refusal of a board or landing pusher whose hub has no readable prime.
const pusherHubWayForward = "; way forward: run lym loom pusher with --worktree naming a worktree of a hub whose prime stands; the next commit or dobby tick starts the pusher again"

// pusherDeclinedField is the output field naming why the pusher left a push unpushed.
const pusherDeclinedField = "declined"

// pusherCmd builds the hidden `pusher` subcommand.
// It resolves the worktree its --worktree flag names, never the cwd, since the pusher starts in the hub's Bolt directory.
func (c *loomCLI) pusherCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:         "pusher",
		Hidden:      true,
		Short:       "bring one worktree's records, the board or the landing target to origin (started by commits and resumes)",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled, clihelp.SharedTraceAnnotation: clihelp.SharedTracePerCommand},
		Long: `pusher is the background process that brings one target's commits to origin in order.
A commit of a run's records, a board write and a resume start it, never an operator.
It takes the target's pusher lock and exits at once when another pusher holds it,
unless that pusher left the owed push overdue for over an hour:
then it ends that pusher, if registered with the hub, and takes over.
With --board or --landing the target is the hub's, and --worktree names any directory directly in the hub.
With --push-now it first marks the target to push without waiting out the interval.
A pair's pusher runs the pre-push check before each push, under a pause of its run too; the others run none.
Where origin cannot take a pair's branch, as one that diverged or that origin ended, the check pushes the tips
of both the pair's branches to rescue branches on origin instead, pauses nothing and alarms the orch once per rescue branch.
A rescue that fails alarms the orch once per divergence; one deferred by an unreachable origin or a held lock does not.
A records target pushes at the hub's milestones, a row's end, a landing, a stop, a takeover or a board change,
or once its owed work reaches its max age; the board and the landing target push at once.
It retries an owed push, a rescued one too, once per interval in force, quietly;
a network failure waits out the machine's wait on the host instead of a longer interval.
With --round-window, which every start of a detached pusher passes, each push waits a few seconds at its repository's push round
for the round's other pushes: one push carries many of its repository's queued branches.
It stops on a refused push, a hand-over, a Bolt hold of its run or another machine's ownership of it,
and once its lym binary is replaced on disk, so the next start runs the new build.
A pause of the hub or of its run stops it not; only the board's pusher yields to a pause of the hub.
When it leaves a push unpushed it prints why, and logs it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if clihelp.ShouldAbort(ctx) {
				return nil
			}
			out := cmd.OutOrStdout()
			worktree, _ := cmd.Flags().GetString(runpusher.WorktreeFlag)
			slug, _ := cmd.Flags().GetString(runpusher.SlugFlag)
			board, _ := cmd.Flags().GetBool(fabriclayout.PusherBoardFlag)
			landing, _ := cmd.Flags().GetBool(fabriclayout.PusherLandingFlag)
			pushNow, _ := cmd.Flags().GetBool(fabriclayout.PusherPushNowFlag)
			roundWindow, _ := cmd.Flags().GetBool(fabriclayout.PusherRoundWindowFlag)

			var target runpusher.Target
			var prime *lymcwd.Location
			if board || landing {
				hubPrime, err := primeOfHubHolding(worktree)
				if err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()+pusherHubWayForward))
					return nil
				}
				prime = hubPrime
				target = runpusher.LandingTarget(prime)
				if board {
					target = runpusher.BoardTarget(prime)
				}
			} else {
				location, err := lymcwd.ResolveWorktree(worktree)
				if err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()+pusherResolveWayForward))
					return nil
				}
				target, err = runpusher.TargetOf(location, slug)
				if err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
				prime, err = primeOfHub(location)
				if err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
			}
			// The background context carries no gate, so the push calls go through the process's installed gate.
			deps := pusherVerbDeps(prime, target, pushRunRecords, context.Background())
			if pushNow {
				// Set before the lock is tried, so the pusher holding it wakes on the mark.
				if err := markPushNow(deps, target); err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
			}
			defer exemptPusherFromPauseGate(target.Kind)()
			// The window is process-wide, so only a process whose pushes are its pusher's sets it here;
			// a process that hosts its pushers sets it when it installs its host.
			if roundWindow {
				gitrepo.SetPushRoundWindow(runpusher.RoundWindow)
			}
			declined, err := runpusher.Run(ctx, target, deps)
			switch {
			case err != nil:
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
			case declined != "":
				output.Ok(out, map[string]any{pusherDeclinedField: declined})
			}
			return nil
		},
	}
	cmd.Flags().String(runpusher.WorktreeFlag, "", "the code worktree whose records the pusher pushes")
	cmd.Flags().String(runpusher.SlugFlag, "", "the run slug of a pair; the prime names none")
	cmd.Flags().Bool(fabriclayout.PusherBoardFlag, false, "push the board's branch")
	cmd.Flags().Bool(fabriclayout.PusherLandingFlag, false, "serve the landing target of the prime's code branch")
	cmd.Flags().Bool(fabriclayout.PusherPushNowFlag, false, "push without waiting out the interval")
	cmd.Flags().Bool(fabriclayout.PusherRoundWindowFlag, false, "wait in each push round for the round's other pushes to queue")
	_ = cmd.MarkFlagRequired(runpusher.WorktreeFlag)
	return cmd
}

// startRunPusher starts the pusher of the worktree at location for the run slug through start.
// A failed start logs one warning per episode and never fails the caller.
// The prime's target names no slug, whatever slug is passed.
func startRunPusher(location *lymcwd.Location, slug string, start func(runpusher.Target) (bool, error)) {
	runpusher.RestartPusher(func() (bool, error) {
		target, err := runpusher.TargetOf(location, slug)
		if err != nil {
			return false, err
		}
		return start(target)
	}, location.WorktreePath())
}

// exemptPusherFromPauseGate lets a pusher of kind pass the pause gate when it may, and returns the restore.
// A hibernate's pause of the hub holds no such pusher either.
func exemptPusherFromPauseGate(kind runpusher.TargetKind) (restore func()) {
	if !loomcore.PusherPassesPauseGate(kind == runpusher.KindBoard) {
		return func() {}
	}
	return pauserecord.SetGateExemptAll()
}

// primeOfHubHolding returns the prime of the hub whose directory holds worktree, which may be the board directory.
func primeOfHubHolding(worktree string) (*lymcwd.Location, error) {
	abs, err := filepath.Abs(worktree)
	if err != nil {
		return nil, fmt.Errorf("locate the hub of %s: %w", worktree, err)
	}
	boardDir := fabriclayout.BoardDir(filepath.Dir(abs))
	entries, err := fabricengine.List(boardDir)
	if err != nil {
		return nil, fmt.Errorf("read the worktrees of the board at %s: %w", boardDir, err)
	}
	for _, entry := range entries {
		if !entry.Main {
			continue
		}
		prime, err := lymcwd.ResolveWithin(filepath.FromSlash(entry.Path))
		if err != nil {
			return nil, fmt.Errorf("locate the hub's prime from %s: %w", entry.Path, err)
		}
		return prime, nil
	}
	return nil, fmt.Errorf("the board at %s lists no main worktree", boardDir)
}

// markPushNow asks the pusher of t to push without waiting out its interval.
func markPushNow(deps runpusher.Deps, t runpusher.Target) error {
	return pushledger.Update(deps.HubPath, deps.Key, func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
		entry.PushNow = true
		if t.Kind == runpusher.KindRecords {
			entry.Worktree = t.Location.WorktreePath()
			entry.Slug = t.Slug
		}
		return entry, true, nil
	})
}

// HostPushersInProcess makes every pusher this process starts from then on run inside it, concurrently with its other work,
// instead of spawning a `lym loom pusher` process for each start.
// The pushers run until ctx ends.
// Every push round this process opens from then on, those of its other work included,
// waits the pushers' round window for the round's other pushes.
// It returns the function that makes the next starts spawn processes again.
func HostPushersInProcess(ctx context.Context) (uninstall func()) {
	gitrepo.SetPushRoundWindow(runpusher.RoundWindow)
	uninstallHost := runpusher.HostInProcess(ctx, runPusherInProcess)
	// A board write and a records commit start their pushers outside the starter, so each is routed through it here.
	uninstallBoard := boardengine.InstallHostedBoardPusher(startHostedBoardPusher)
	uninstallWorktree := fabricengine.InstallHostedPusher(startHostedWorktreePusher)
	return func() {
		uninstallWorktree()
		uninstallBoard()
		uninstallHost()
	}
}

// startHostedBoardPusher starts the pusher of the board at boardPath when its start conditions hold.
// It logs a failed start as well as returning it.
func startHostedBoardPusher(boardPath string) (err error) {
	defer func() {
		if err != nil {
			logger.Warn("loom pusher: the board's pusher did not start in process", "boardPath", boardPath, "error", err)
		}
	}()
	prime, err := primeOfHubHolding(boardPath)
	if err != nil {
		return err
	}
	_, err = runpusher.Start(runpusher.BoardTarget(prime))
	return err
}

// startHostedWorktreePusher starts the pusher of the worktree flags name when its start conditions hold.
// It logs a failed start as well as returning it.
func startHostedWorktreePusher(flags fabriclayout.PusherFlags) (err error) {
	defer func() {
		if err != nil {
			logger.Warn("loom pusher: the worktree's pusher did not start in process", "worktree", flags.Worktree, "error", err)
		}
	}()
	location, err := lymcwd.ResolveWorktree(flags.Worktree)
	if err != nil {
		return err
	}
	target, err := runpusher.TargetOf(location, flags.Slug)
	if err != nil {
		return err
	}
	_, err = runpusher.Start(target)
	return err
}

// runPusherInProcess runs the pusher of t inside this process, as the pusher verb runs it in a process of its own.
// Its network calls carry a pause gate of their own that lets each pause pass, and they end with ctx.
// The board's gate holds under a pause of the hub instead, and the board's pusher stops while that pause stands.
// A failure that ends it is logged.
func runPusherInProcess(ctx context.Context, t runpusher.Target) {
	prime := t.Location
	if t.Kind == runpusher.KindRecords {
		hubPrime, err := primeOfHub(t.Location)
		if err != nil {
			logger.Warn("loom pusher: the pusher run in process found no prime, so its push waits for the next start",
				"worktree", t.Location.WorktreePath(), "error", err)
			return
		}
		prime = hubPrime
	}
	network := pusherNetworkContext(ctx, prime, t)
	deps := pusherVerbDeps(prime, t, pushRunRecords, network)
	if t.Kind == runpusher.KindBoard {
		deps.PauseHolds = func() (bool, error) { return pauserecord.GateCoveredContext(network), nil }
	}
	if _, err := runpusher.Run(ctx, t, deps); err != nil {
		logger.Info("loom pusher: the pusher run in process ended on a failure", "target", runpusher.LockPath(t), "error", err)
	}
}

// pusherNetworkContext returns ctx carrying the pause gate of the pusher of t inside a host.
// The board's gate reads a pause of the hub as holding, and every other target's gate lets each pause pass.
// Outside a hub with a board-level _lym it returns ctx as it is.
func pusherNetworkContext(ctx context.Context, prime *lymcwd.Location, t runpusher.Target) context.Context {
	slug := ""
	if t.Pair {
		slug = t.Slug
	}
	gate, ok := tendercli.PassGate(prime, slug)
	if !ok {
		return ctx
	}
	gate.ExemptAll = loomcore.PusherPassesPauseGate(t.Kind == runpusher.KindBoard)
	return pauserecord.WithGate(ctx, gate)
}

// pushRunRecords pushes the records of the run of slug in the worktree l of the hub of prime, as push asks.
func pushRunRecords(prime, l *lymcwd.Location, slug string, push pairteardown.RunPush) error {
	_, err := pairteardown.PushRun(prime, l, slug, push)
	return err
}

// pusherVerbDeps fills the seams of the pusher of t with the pre-push check that runs under a pause of the run too.
// Its network calls go out under network, and end with it.
func pusherVerbDeps(prime *lymcwd.Location, t runpusher.Target, pushRun func(prime, l *lymcwd.Location, slug string, push pairteardown.RunPush) error, network context.Context) runpusher.Deps {
	return pusherDeps(prime, t, newPusherPrePushCheck(network, t.Location, shedrun.SelfRunID), pushRun, network)
}

// pusherDeps fills the seams of the pusher of t that the hub's reads leave to loom.
// Each push, fetch, refresh and done write goes out under network, whose gate comes ahead of the installed one.
// The end of network ends such a call that runs.
// A records target pushes through pushRun, with the owed push's failure left unrecorded since the pusher retries it.
// A pair pushes its pair for its slug inside the pair, so a takeover leaves the pair for the parent.
// The prime pushes its own records and names no run, so a takeover of any batten run is handed over.
// A pair's push refused over a secret pauses its run.
// Guard, for a pair only, is the pre-push check that check holds.
// The board target commits and pushes the hub's board.
// The landing target pushes nothing but the landing tips of its parent step, and a beam pair runs both.
// Each push is one transport attempt, since the pusher retries on its own interval.
// The interval comes from the worktree's fabric config, and a config that does not load leaves the defaults.
func pusherDeps(prime *lymcwd.Location, t runpusher.Target, check prePushCheck, pushRun func(prime, l *lymcwd.Location, slug string, push pairteardown.RunPush) error, network context.Context) runpusher.Deps {
	deps := runpusher.NewDeps(network, t, pushTimingOf(t.Location))
	switch t.Kind {
	case runpusher.KindBoard:
		hubBoard := boardengine.New(boardengine.ApplySkipEnv(boardengine.Config{Path: fabriclayout.BoardDir(t.Location.HubPath)}))
		deps.Push = func() error { return hubBoard.PusherSync(network) }
		return deps
	case runpusher.KindLanding:
		deps.Push = func() error { return nil }
		deps.Parent.PushTip = func(tip string) error {
			options := fabricengine.EnvSyncOptions()
			options.OwedUnrecorded = true
			options.Context = network
			return fabricengine.PushPrimeCodeTip(prime, tip, options)
		}
		deps.Parent.HandOver = func(run, owner string) error {
			return pairteardown.HandOverOwnedElsewhere(prime, run, owner, pairteardown.RunPush{Context: network})
		}
		return deps
	}
	push := pairteardown.RunPush{LockWait: fabriclayout.StatusPushLockWait, OwedUnrecorded: true, SingleAttempt: true, Context: network}
	if t.Pair {
		push.TeardownWait = fabriclayout.StatusPushLockWait
		push.InsidePair = true
		deps.Guard = check.guard
	}
	pushTarget := func(push pairteardown.RunPush) error {
		err := pushRun(prime, t.Location, t.Slug, push)
		if t.Pair {
			check.pauseOnSecretFile(err)
		}
		return err
	}
	deps.Push = func() error { return pushTarget(push) }
	if deps.Parent.Fetch != nil {
		deps.Parent.PushTip = func(tip string) error {
			capped := push
			capped.CodeCeiling = tip
			return pushTarget(capped)
		}
		deps.Parent.Refresh = func() error { return pairteardown.RefreshOwners(network, prime, t.Slug) }
		deps.Parent.HandOver = func(run, owner string) error {
			return pairteardown.HandOverOwnedElsewhere(prime, run, owner, pairteardown.RunPush{Context: network})
		}
	}
	return deps
}

// pushTimingOf reads the push timing of the worktree l, zero when its fabric config does not load.
// It logs each value the timing had to raise.
func pushTimingOf(l *lymcwd.Location) fabricengine.PushTiming {
	config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		logger.Warn("loomcli: the fabric config is not loaded, so its push timing counts as unset", "worktree", l.WorktreePath(), "error", err)
		return fabricengine.PushTiming{}
	}
	timing, warnings := config.PushTiming()
	for _, warning := range warnings {
		logger.Warn("loomcli: " + warning)
	}
	return timing
}

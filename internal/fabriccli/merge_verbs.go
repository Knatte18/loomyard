// merge_verbs.go registers the fabric merge, merge-in and merge-stage verbs on the "fabric" parent command.
// merge-stage is not a wrapper over `git add`: git refuses to stage through a wired junction name.
// A conflict under one, such as every `_lym/` conflict, cannot be staged from the visible worktree.

package fabriccli

import (
	"fmt"
	"io"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/spf13/cobra"
)

// The two warnings merge-in reports while an implementer's run is mid-flight in this worktree, one per implementer.
const (
	websterInFlightWarning = "Webster is mid-run in this worktree: `lym webster record-batch` tolerates a clean parent merge commit " +
		"after a fork's commit but refuses a fast-forward past it and a merge whose conflicts were resolved by hand"
	weaverInFlightWarning = "Weaver is mid-run in this worktree: a batch strand's commits sit on the task branch " +
		"and its post-batch checks run against them, so a parent merge that lands mid-run changes what those checks read"
)

// websterInFlightWarnings returns the merge-in warning list for the worktree at l.
// It names the active implementer's run, read through the advisory form of the implementer seam;
// a seam refusal falls back to the `arras.implementer` setting and is logged,
// so a corrupt state never blocks the warning.
// It is nil when no run is in flight.
// An error from the in-flight check degrades to nil plus a logged warning, never a failure.
func websterInFlightWarnings(l *lymcwd.Location) []string {
	lookup := configreg.SettingLookup(fabricengine.ConfigDirs(l))
	implementer, _, fallbackReason := weaverengine.ActiveOrSetting(weaverengine.ActiveDeps{
		AnchorRoot: l.AnchorPath(),
		Setting: func() (string, error) {
			value, err := lookup(loomengine.ArrasModule, "implementer")
			if err != nil {
				return "", err
			}
			return fmt.Sprint(value), nil
		},
	})
	if fallbackReason != "" {
		logger.Warn("fabriccli: merge-in: active implementer unreadable, reading the setting's implementer instead", "reason", fallbackReason)
	}

	runInFlight, warning, name := websterengine.RunInFlight, websterInFlightWarning, "Webster"
	if implementer == weaverengine.ImplementerWeaver {
		runInFlight, warning, name = weaverengine.RunInFlight, weaverInFlightWarning, "Weaver"
	}
	inFlight, err := runInFlight(l.AnchorPath())
	if err != nil {
		logger.Warn("fabriccli: merge-in: in-flight check failed, emitting no warning", "implementer", name, "error", err)
		return nil
	}
	if !inFlight {
		return nil
	}
	logger.Warn("fabriccli: merge-in: merged the parent while a run is in flight", "implementer", name)
	return []string{warning}
}

// writeMergeEnvelope writes a merge lifecycle verb's (res, err) result to out as the shared envelope.
// It returns the envelope's exit code.
// The RunE bodies of merge-in and merge funnel through it, so the envelope mapping lives in one place.
//
// warnings is added to the ok and conflict envelopes only, under a "warnings" key present only when non-empty;
// a hard failure never carries it.
func writeMergeEnvelope(out io.Writer, res fabriclayout.MergeResult, err error, warnings []string) int {
	if err != nil {
		// A failing verb that still knows its conflicted paths reports them under "unresolved", never under "conflicts".
		// Only a conflict result carries "conflicts", which is how a script tells a conflict from a hard failure.
		// MergeContinue's refusal to conclude while conflicts remain names the paths that are still unresolved.
		// Naming them matters because a weft-side path is invisible from the visible worktree.
		if len(res.Conflicts) > 0 {
			return errWithRecordFields(out, res.Mutated(), err, map[string]any{
				"unresolved": res.Conflicts,
			})
		}
		return errWithRecord(out, res.Mutated(), err)
	}
	if len(res.Conflicts) > 0 {
		return errConflictsWithRecord(out, res.Mutated(), res.Conflicts, warnings)
	}
	fields := map[string]any{
		"committed":          res.Committed,
		"already_up_to_date": res.AlreadyUpToDate,
	}
	if len(warnings) > 0 {
		fields["warnings"] = warnings
	}
	return okWithRecord(out, res.Mutated(), fields)
}

// mergeInChecksInFlight reports whether a merge-in's outcome asks for the in-flight implementer check:
// a merge-in that moved HEAD or conflicted does, and an already-up-to-date one or a hard failure does not.
func mergeInChecksInFlight(res fabriclayout.MergeResult, err error) bool {
	return err == nil && (!res.AlreadyUpToDate || len(res.Conflicts) > 0)
}

// addMergeVerbs registers the "merge", "merge-in" and "merge-stage" subcommands on cmd.
// fabric is a getter, not a bound value: the handle is resolved at run time, after every command is registered.
// A value captured at registration would be nil, so every merge verb would nil-panic.
// Each RunE body calls fabric() after the handle is resolved.
//
// loc is a getter for the same reason, returning the location resolved at run time.
// merge-in first reconciles the hub's config there.
// The order matters: a merge may leave the worktree mid-merge, which a reconcile skips.
// It also reads it to check whether an implementer's run is in flight in this worktree.
func addMergeVerbs(cmd *cobra.Command, fabric func() *fabricengine.Fabric, loc func() *lymcwd.Location) {
	mergeInCmd := &cobra.Command{
		Use:         "merge-in <branch>",
		Args:        cobra.ExactArgs(1),
		Short:       "merge a branch into this worktree, surfacing conflicts",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `merge-in merges <branch> into this pair's own warp and weft checkouts and
surfaces any conflicts here for resolution.

Reach for it in the task worktree, before "lym fabric merge", to bring the
parent branch in and resolve its conflicts where the work lives.

Inside a tent the host runs the merge steps, and merge-in merges the task's
parent branch whatever <branch> names.

A conflict leaves the pair mid-merge. Resolve it in three steps, none optional:

  1. edit each path the "conflicts" array listed, removing its markers
  2. lym fabric merge-stage <those same paths>
  3. lym fabric merge --continue

or abandon it with "lym fabric merge --abort". A conflict and a hard failure
both exit 1 with "ok": false; only a conflict result carries the "conflicts"
array of worktree-relative paths.

While a run of the active implementer, Webster or Weaver, is in flight in this
worktree (its state file exists and its outcome is absent, paused or stuck), a
merge-in that moved HEAD or conflicted adds a "warnings" array to its envelope;
the merge itself proceeds.

Example:
  lym fabric merge-in my-task
  lym fabric merge-stage _lym/raddle/notes.md src/app.txt
  lym fabric merge --continue`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			if tenting.InCodeStore(loc().WorktreePath()) {
				return runMergeStepTented(cmd, loc(), fabriclayout.MergeStepIn, nil)
			}
			out := cmd.OutOrStdout()
			hubgeom.ReconcileBeforeLoad(loc())
			res, err := fabric().MergeIn(args[0])
			var warnings []string
			if mergeInChecksInFlight(res, err) {
				warnings = websterInFlightWarnings(loc())
			}
			clihelp.SetExit(cmd.Context(), writeMergeEnvelope(out, res, err, warnings))
			return nil
		},
	}

	mergeCmd := &cobra.Command{
		Use:         "merge [<branch>]",
		Short:       "merge a branch into this worktree, or continue/abort a merge",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `merge merges <branch> into the pair this worktree opens, squash-capable and
expected conflict-free. It brings the target up to date with its own upstream
first, and aborts itself on any conflict: resolve conflicts in the source
branch's own worktree with "lym fabric merge-in", then retry merge here.

Reach for it to bring a branch whose conflicts are already resolved into this
worktree's pair, or to conclude or abandon a merge left in progress.

Two forms take no <branch>, only one of two mutually exclusive flags:

  merge --continue   concludes an in-progress merge once every conflict is
                     edited and marked resolved with "lym fabric merge-stage";
                     while some remain it refuses and lists them in an
                     "unresolved" array
  merge --abort      discards an in-progress merge, restoring both sides to
                     their pre-merge state

--squash applies to the <branch> form only. -m names the conclude-commit, so
it applies to the <branch> form and to --continue, never to --abort.

Example:
  lym fabric merge my-task --squash
  lym fabric merge-stage _lym/raddle/notes.md
  lym fabric merge --continue
  lym fabric merge --abort`,
		Args: func(cmd *cobra.Command, args []string) error {
			continueFlag, _ := cmd.Flags().GetBool("continue")
			abortFlag, _ := cmd.Flags().GetBool("abort")
			if continueFlag || abortFlag {
				if len(args) != 0 {
					return fmt.Errorf("usage: lym fabric merge (--continue | --abort) takes no positional arguments")
				}
				return nil
			}
			if len(args) != 1 {
				return fmt.Errorf("usage: lym fabric merge <branch> [--squash] [-m <message>]")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			squash, _ := cmd.Flags().GetBool("squash")
			continueFlag, _ := cmd.Flags().GetBool("continue")
			abortFlag, _ := cmd.Flags().GetBool("abort")
			message, _ := cmd.Flags().GetString("message")

			if squash && (continueFlag || abortFlag) {
				// Nothing is mutated before this pre-flight check, so `output.Err` carries no record.
				clihelp.SetExit(cmd.Context(), output.Err(out, "usage: --squash cannot be combined with --continue or --abort"))
				return nil
			}
			// -m names the conclude-commit, so it is meaningful for --continue and meaningless for --abort, which discards it.
			// Refusing it is better than silently ignoring a flag the caller passed:
			// the caller cannot tell that from a message that landed.
			if abortFlag && message != "" {
				clihelp.SetExit(cmd.Context(), output.Err(out, "usage: -m cannot be combined with --abort"))
				return nil
			}

			if (continueFlag || abortFlag) && tenting.InCodeStore(loc().WorktreePath()) {
				step := fabriclayout.MergeStepAbort
				if continueFlag {
					step = fabriclayout.MergeStepContinue
				}
				// The request to the host carries no message, and dropping one silently would look like it landed.
				if message != "" {
					clihelp.SetExit(cmd.Context(), output.Err(out, "usage: -m cannot be carried to the host inside a tent; way forward: run `lym fabric merge --continue` without -m"))
					return nil
				}
				return runMergeStepTented(cmd, loc(), step, nil)
			}

			var res fabriclayout.MergeResult
			var err error
			switch {
			case continueFlag:
				res, err = fabric().MergeContinue(message)
			case abortFlag:
				res, err = fabric().MergeAbort()
			default:
				res, err = fabric().Merge(args[0], fabriclayout.MergeOptions{Squash: squash, Message: message})
			}
			clihelp.SetExit(cmd.Context(), writeMergeEnvelope(out, res, err, nil))
			return nil
		},
	}
	mergeStageCmd := &cobra.Command{
		Use:         "merge-stage <path>...",
		Args:        cobra.MinimumNArgs(1),
		Short:       "mark conflicted paths resolved so a merge can continue",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `merge-stage (the engine's MergeStageResolved) marks conflicted paths as
resolved, taking the same worktree-relative paths the "conflicts" array of a
merge-in or merge envelope reported.

It is a required step, not a convenience. "lym fabric merge --continue" gates on
the git INDEX, not on file content, so editing a conflicted file to remove its
markers does not by itself let the merge conclude — the path has to be marked
resolved. For a path in the ordinary source tree "git add" does that. For a path
under one of the fabric-managed directories (anything reached through a wired
junction, such as _lym/) it cannot: git refuses to stage through the junction
with "pathspec is beyond a symbolic link", and this verb is the only way to
resolve such a conflict.

Pass the paths exactly as the conflicts array reported them. A path that is not
conflicted is an error rather than a silent skip, and no path is staged unless
every path passed is conflicted, so a typo fails the whole call instead of
leaving the merge half-resolved. Deleting the file is a legitimate resolution of
a delete/modify conflict and stages as a removal.

Example:
  lym fabric merge-in my-task
  # edit each path the "conflicts" array listed, resolving the markers
  lym fabric merge-stage _lym/raddle/notes.md src/app.txt
  lym fabric merge --continue`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			if tenting.InCodeStore(loc().WorktreePath()) {
				return runMergeStepTented(cmd, loc(), fabriclayout.MergeStepStage, args)
			}
			out := cmd.OutOrStdout()

			res, err := fabric().MergeStageResolved(args)
			if err != nil {
				clihelp.SetExit(cmd.Context(), errWithRecord(out, res.Mutated(), err))
				return nil
			}
			// The staged echo deduplicates (order-preserving) rather than repeating args verbatim:
			// the engine tolerates a path passed twice,
			// but an envelope claiming two stagings for one path would be reporting something that did not happen twice.
			clihelp.SetExit(cmd.Context(), okWithRecord(out, res.Mutated(), map[string]any{
				"staged": uniquePreservingOrder(args),
			}))
			return nil
		},
	}

	mergeCmd.Flags().Bool("squash", false, "squash the merge into a single commit on each side")
	mergeCmd.Flags().Bool("continue", false, "conclude an in-progress merge once conflicts are resolved")
	mergeCmd.Flags().Bool("abort", false, "discard an in-progress merge, restoring both sides")
	mergeCmd.Flags().StringP("message", "m", "", "commit message for the merge commit")
	mergeCmd.MarkFlagsMutuallyExclusive("continue", "abort")

	cmd.AddCommand(mergeInCmd, mergeCmd, mergeStageCmd)
}

// uniquePreservingOrder returns values with repeats dropped, keeping the order of first occurrences,
// so a reported list names each value once.
func uniquePreservingOrder(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, v := range values {
		if seen[v] {
			continue
		}
		seen[v] = true
		unique = append(unique, v)
	}
	return unique
}

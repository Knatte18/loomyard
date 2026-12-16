// chasewait.go builds `lym beam chase-wait`, by which the orch answers a chase with a wait until a stated time.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/spf13/cobra"
)

// chaseWaitResult is what `lym beam chase-wait` prints: the wait it recorded and the worktree whose dobby keeps it.
type chaseWaitResult struct {
	Slug     string `json:"slug"`
	Key      string `json:"key"`
	Until    string `json:"until"`
	Worktree string `json:"worktree"`
}

// chaseWaitCmd returns the `beam chase-wait` verb.
func chaseWaitCmd() *cobra.Command {
	var until string
	cmd := &cobra.Command{
		Use:         "chase-wait <slug> <stall-key> --until <time>",
		Short:       "keep a chased stall of a run quiet until a stated time",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Answers a "[dobby chase]" line with a wait: the stall <stall-key> of the run
<slug>, the key the chase line names after the slug, is neither chased again nor
posted as a knock-off until the --until time. A stall that still stands then is
chased again on the dobby's next probe tick. Under full autonomy a stall already
chased twice is also posted as a knock-off on the first tick after its wait ends
that is an interval past its last chase, so set a new wait before then when it
needs longer. --until takes an RFC 3339 time or a duration from now, such as 90m.
A new wait on the same stall replaces the old one.

Quote the stall key: a gate stall's holds a "|", which the shell reads as a pipe.

It runs from anywhere in the hub, on the machine whose dobby chased the run. It
refuses, naming its way forward, an --until that does not parse or is not after
now, and a stall no dobby here has chased.

Example:
  lym beam chase-wait payments 'idle-Darn-Write-1765900000' --until 90m`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, func(_ context.Context, _ string, prime *lymcwd.Location) (any, error) {
				return recordChaseWait(prime, args[0], args[1], until, time.Now())
			})
		},
	}
	cmd.Flags().StringVar(&until, "until", "", "when the wait ends: an RFC 3339 time, or a duration from now such as 90m")
	_ = cmd.MarkFlagRequired("until")
	return cmd
}

// recordChaseWait records the orch's wait on the chased stall key of the run slug until the time untilText names, at now.
// The wait goes into the state record of the first dobby that keeps a chased stall of that key.
// The dobby of the nearest self-driven worktree above a run drives it.
// So the dobbies are tried from the run's parent up through its ancestors to the prime's.
func recordChaseWait(prime *lymcwd.Location, slug, key, untilText string, now time.Time) (chaseWaitResult, error) {
	until, err := parseChaseWaitUntil(untilText, now)
	if err != nil {
		return chaseWaitResult{}, err
	}
	worktrees, err := dobbyWorktreesAbove(prime, slug)
	if err != nil {
		return chaseWaitResult{}, fmt.Errorf("lym beam chase-wait: read the worktrees above %s: %w", slug, err)
	}
	// A worktree whose dobby cannot be read is passed over, and named should no other dobby take the wait.
	var unread []error
	for _, worktree := range worktrees {
		geom, err := hubgeom.DobbyGeometry(prime, worktree)
		if err != nil {
			unread = append(unread, fmt.Errorf("lym beam chase-wait: read the dobby of %s: %w", worktree, err))
			continue
		}
		err = dobbyengine.RecordChaseWait(geom.StatePath, slug, key, until, now)
		if errors.Is(err, dobbyengine.ErrNoChasedStall) {
			continue
		}
		if err != nil {
			return chaseWaitResult{}, fmt.Errorf("lym beam chase-wait: record the wait in the state record of %s's dobby: %w", worktree, err)
		}
		return chaseWaitResult{Slug: slug, Key: key, Until: until.UTC().Format(time.RFC3339), Worktree: worktree}, nil
	}
	refusal := fmt.Errorf("lym beam chase-wait: no dobby on this machine has chased a stall %s of %s; "+
		"way forward: name the slug and the stall key a `[dobby chase]` line names, on the machine that owns the run", key, slug)
	return chaseWaitResult{}, errors.Join(append([]error{refusal}, unread...)...)
}

// parseChaseWaitUntil reads untilText as an RFC 3339 time, or as a duration from now.
// A text that is neither, or a time not after now, is refused naming the way forward.
func parseChaseWaitUntil(untilText string, now time.Time) (time.Time, error) {
	until, err := time.Parse(time.RFC3339, untilText)
	if err != nil {
		wait, durationErr := time.ParseDuration(untilText)
		if durationErr != nil {
			return time.Time{}, fmt.Errorf("lym beam chase-wait: --until %q is neither an RFC 3339 time nor a duration; "+
				"way forward: pass a time such as 2026-12-16T21:00:00Z or a duration such as 90m", untilText)
		}
		until = now.Add(wait)
	}
	if !until.After(now) {
		return time.Time{}, fmt.Errorf("lym beam chase-wait: --until %s is not after now; way forward: pass a later time", until.UTC().Format(time.RFC3339))
	}
	return until, nil
}

// dobbyWorktreesAbove lists the worktrees whose dobby may drive the run slug, nearest first:
// its parent, each ancestor above that, and the prime.
func dobbyWorktreesAbove(prime *lymcwd.Location, slug string) ([]string, error) {
	var worktrees []string
	seen := map[string]bool{slug: true}
	parent, err := hubgeom.ParentOf(prime, slug)
	for err == nil && parent != "" && !seen[parent] {
		seen[parent] = true
		worktrees = append(worktrees, parent)
		parent, err = hubgeom.ParentOf(prime, parent)
	}
	if err != nil {
		return nil, err
	}
	return append(worktrees, prime.WorktreeName), nil
}

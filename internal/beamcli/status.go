// status.go holds `lym beam status`:
// the dobby, orch, accounts and adopt views of the prime and of every local self-driven beam.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/adoptcli"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/spf13/cobra"
)

// statusResult is the envelope of `beam status`:
// the prime's entry, then one per local self-driven beam, one adopt check item per subject the hub holds a record of,
// and the adopt hold the hub's Bolt records, if there is one.
// It also carries the refusal that keeps every dobby of this machine from starting, when there is one.
// The account block is the one a beam's window draws, absent when no engine keeps accounts.
// The long-held locks are those of the hub meant to be held briefly that have been held for long.
type statusResult struct {
	Dobbies        []statusEntry              `json:"dobbies"`
	Accounts       []string                   `json:"accounts,omitempty"`
	AdoptChecks    []adoptcli.CheckView       `json:"adopt_checks,omitempty"`
	Adopt          *adoptSection              `json:"adopt,omitempty"`
	LongHeldLocks  []dobbyengine.LongHeldLock `json:"long_held_locks,omitempty"`
	MachineRefused string                     `json:"machine_refused,omitempty"`
}

// statusEntry is one beam's view in `beam status`:
// the dobby's structured view and the lines its window draws for it, and the orch's view, or why either did not read.
type statusEntry struct {
	Worktree  string            `json:"worktree"`
	View      *dobbyengine.View `json:"view,omitempty"`
	Lines     []string          `json:"lines"`
	Error     string            `json:"error,omitempty"`
	Orch      *orchView         `json:"orch,omitempty"`
	OrchError string            `json:"orch_error,omitempty"`
}

// buildListingFlag is the `beam status` flag that reads every dobby's runs from their files.
const buildListingFlag = "build-listing"

// statusCmd returns the `beam status` verb.
func statusCmd() *cobra.Command {
	var buildListing bool
	cmd := &cobra.Command{
		Use:         "status",
		Short:       "show the dobby and the orch of the prime and of every local self-driven beam",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see at a glance what runs on this machine and why a released task has not started.

Prints, once, what a beam's window draws for a dobby, for the hub's prime and
for every local self-driven beam: whether the dobby is alive with its
` + maxRunsName() + ` and ` + hubMaxRunsName() + `, each run it
drives with its state, stage and batches, and each released task it has not
started with what the task waits on; a task the dobby is starting shows as
starting until its run is listed. Each entry carries the structured view and its
rendered lines, and the beam's orch: whether its strand and watcher are live and
the session id it recorded.
The accounts section holds the lines a beam's window draws for the hub's Claude
accounts on this machine.
The adopt_checks and adopt sections hold the hub's lym adopt check items and adopt
hold, and machine_refused the refusal that keeps every dobby of this machine from
starting; each is absent when there is none.
The long_held_locks section lists each lock meant to be held briefly that a live
process has held for 10 minutes: who holds it, since when, and who waits.
It starts nothing, and writes only an empty orch directory and what reading the
accounts writes.

A live dobby's runs are drawn from the listing record the dobby saved, and no run is
read; any other dobby's runs are listed from the run files. Each view's runs_from
field says which, "saved" or "built", and runs_listed_at when the dobby wrote the
record; -vv logs both and the record's age.
--` + buildListingFlag + ` is the read to time or debug the run listing.

It runs from the prime and from any beam.

Example:
  lym beam status
  lym beam status -vv --` + buildListingFlag,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVerb(cmd, func(_ context.Context, _ string, prime *lymcwd.Location) (any, error) {
				return dobbyStatus(prime, time.Now(), buildListing)
			})
		},
	}
	cmd.Flags().BoolVar(&buildListing, buildListingFlag, false, "list every dobby's runs from the run files, never from a live dobby's saved listing record")
	return cmd
}

// dobbyStatus reads the dobby and orch views of the prime and of every local self-driven beam at the given time.
// A root-driven beam runs neither, so it has no entry.
// With buildListing every dobby's runs are listed from the run files, a live dobby's saved listing record ignored.
// A view that does not read is reported in its entry and joins the returned error, and the others still read.
// The result carries the refusal of a machine whose identity does not resolve, so it shows while no dobby runs.
func dobbyStatus(prime *lymcwd.Location, now time.Time, buildListing bool) (statusResult, error) {
	var machineRefused string
	if refusal := boardengine.IdentityRefusal(); refusal != nil {
		machineRefused = refusal.Error()
	}
	beams, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return statusResult{MachineRefused: machineRefused}, fmt.Errorf("lym beam status: list the local beams: %w", err)
	}
	pause, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		return statusResult{MachineRefused: machineRefused}, fmt.Errorf("lym beam status: locate the pause record: %w", err)
	}
	cells := battencli.NewDobbyRunCells(prime, pause.RecordPath)
	worktrees := statusWorktrees(statusFacts{prime: prime.WorktreeName, beams: beams})
	result := statusResult{Dobbies: make([]statusEntry, 0, len(worktrees)), MachineRefused: machineRefused}
	var failures []error
	for _, worktree := range worktrees {
		label := worktree
		if worktree == prime.WorktreeName {
			label = dobbyengine.PrimeLabel
		}
		entry := statusEntry{Worktree: label, Lines: []string{}}
		view, err := readDobbyView(prime, worktree, now, buildListing)
		if err != nil {
			entry.Error = err.Error()
			failures = append(failures, fmt.Errorf("%s: %w", label, err))
		} else {
			entry.View = &view
			entry.Lines = battencli.DobbyLines(label, view, cells.Of(view.Runs, now), now)
		}
		orch, err := readOrchView(prime, worktree)
		if err != nil {
			entry.OrchError = err.Error()
			failures = append(failures, fmt.Errorf("%s: orch: %w", label, err))
		} else {
			entry.Orch = &orch
		}
		result.Dobbies = append(result.Dobbies, entry)
	}
	overview, kept, err := hubgeom.ReadAccountOverview(prime)
	switch {
	case err != nil:
		failures = append(failures, fmt.Errorf("accounts: %w", err))
	case kept:
		result.Accounts = battencli.AccountLines(overview, now)
	}
	checks, err := adoptcli.ReadCheckViews(prime.HubPath)
	if err != nil {
		failures = append(failures, fmt.Errorf("adopt checks: %w", err))
	}
	result.AdoptChecks = checks
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		failures = append(failures, fmt.Errorf("adopt hold: %w", err))
	} else if len(owners.Holds) > 0 {
		here, err := machinename.ReadIdentity()
		if err != nil {
			failures = append(failures, fmt.Errorf("adopt hold: read this machine's name: %w", err))
		} else {
			result.Adopt = adoptSectionOf(owners.Holds[0], owners.Registry.ReadsAsHere(owners.Holds[0].Machine, here))
		}
	}
	if result.LongHeldLocks, err = readLongHeldLocks(prime, now); err != nil {
		failures = append(failures, fmt.Errorf("held locks: %w", err))
	}
	if err := errors.Join(failures...); err != nil {
		return result, fmt.Errorf("lym beam status: %w; way forward: fix the cause each names, then run `lym beam status` again", err)
	}
	return result, nil
}

// readLongHeldLocks reads the locks of prime's hub that are held long at now.
// The sleeps the prime's dobby recorded do not count as held.
func readLongHeldLocks(prime *lymcwd.Location, now time.Time) ([]dobbyengine.LongHeldLock, error) {
	geom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		return nil, err
	}
	record, _, err := dobbyengine.ReadState(geom.StatePath)
	if err != nil {
		return nil, fmt.Errorf("read the prime dobby's state record: %w", err)
	}
	return dobbyengine.LongHeldLocks(geom.HubRoot, record.Sleeps, now)
}

// readDobbyView reads the view of the dobby of the worktree named worktree at now.
// With buildListing its runs are listed from the run files even while the dobby is live.
func readDobbyView(prime *lymcwd.Location, worktree string, now time.Time, buildListing bool) (dobbyengine.View, error) {
	reader, err := battencli.NewDobbyViewReader(prime, worktree)
	if err != nil {
		return dobbyengine.View{}, err
	}
	if buildListing {
		reader.IgnoreSavedListing()
	}
	return reader.Read(now)
}

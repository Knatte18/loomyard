// stretch.go implements the `report stretch` verb.
// It gathers a hub's records of one stretch of time and prints the figures computed from them.

package reportcli

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/stretchengine"
	"github.com/spf13/cobra"
)

// stretchCommand returns the `report stretch` verb.
func stretchCommand() *cobra.Command {
	var since, until, format string
	cmd := &cobra.Command{
		Use:         "stretch",
		Short:       "report what the hub did in a stretch of time, hour by hour, and which hours stand out",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to find what held the hub's work back over a while, and which hours to look into.

stretch computes what the hub did in one stretch of time from the records lym
writes: the stops by class, hold and settler, the orch's turns by what started
them, the gate's slots and queue, the runs in flight against the places, the
starts held or refused, the fixes its last build lacked, the events that
woke the orch, and the calls the orch recorded. It marks the hours that stand out from the hours around them. A
record the hub lacks is named, never shown as zero. No message text is printed.

It runs from any worktree of the hub and reads the prime's records. It reads git
history, fetching the archive tags' commits only origin holds.

Example:
  lym report stretch --since 12h --until 2h --format markdown`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			span, err := stretchengine.ParseSpan(since, until, time.Now().UTC())
			if err != nil {
				return fail(fmt.Errorf("report: %w", err))
			}
			if format != formatJSON && format != formatMarkdown {
				return fail(fmt.Errorf("report: --format %q is not a report form: expected %s or %s", format, formatJSON, formatMarkdown))
			}
			prime, err := primeOfHub(ctx)
			if err != nil {
				return fail(err)
			}
			input, err := gatherStretch(ctx, prime, span)
			if err != nil {
				return fail(err)
			}
			report := stretchengine.Compute(input)

			if format == formatMarkdown {
				fmt.Fprint(out, stretchengine.RenderMarkdown(report))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"stretch": report}))
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "an RFC 3339 time, or a duration back from now such as 8h (needed)")
	cmd.Flags().StringVar(&until, "until", "", "the end of the stretch, in the same form (default: now)")
	cmd.Flags().StringVar(&format, "format", formatJSON, "output form: json or markdown")
	return cmd
}

// primeOfHub resolves the prime worktree of the hub the context's cwd lies in.
func primeOfHub(ctx context.Context) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	return orchroute.Prime(location)
}

// gatherStretch reads the records of the hub whose prime is prime that a report of span is computed from.
// A record of one worktree, session or run that does not read becomes a note.
func gatherStretch(ctx context.Context, prime *lymcwd.Location, span reportengine.Interval) (stretchengine.Input, error) {
	input := stretchengine.Input{Span: span}
	var err error
	if input.Timing, err = ComputeTiming(ctx, prime, reportengine.TimingOptions{Since: span.From, By: reportengine.BucketDay}); err != nil {
		return stretchengine.Input{}, err
	}
	geometry, err := PrimeGeometry(prime)
	if err != nil {
		return stretchengine.Input{}, err
	}
	events, err := gatherHistory(geometry, &input)
	if err != nil {
		return stretchengine.Input{}, err
	}
	beam, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return stretchengine.Input{}, fmt.Errorf("report: read the hub's places from the prime worktree: %w", err)
	}
	input.Places = stretchengine.Places{Dobby: beam.MaxRuns, Hub: beam.HubMaxRuns, Host: input.Host}
	if gate, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime)); err != nil {
		input.Notes = append(input.Notes, fmt.Sprintf("Gate slots: %v", err))
	} else {
		input.Places.GateSlots = gate.Slots
	}
	if err := gatherWorktrees(prime, events, &input); err != nil {
		return stretchengine.Input{}, err
	}
	identity := stretchengine.LastBuild(input.Dobbies, span.To)
	if input.Build, err = buildOf(gitrepo.New(geometry.CodeRepo), identity, input.Landings); err != nil {
		return stretchengine.Input{}, err
	}
	return input, nil
}

// gatherHistory reads the landings, the events and the gate records of input's span into input.
// It returns the events of the span.
func gatherHistory(geometry reportengine.Geometry, input *stretchengine.Input) ([]hubevents.Event, error) {
	sources, err := reportengine.Open(geometry)
	if err != nil {
		return nil, err
	}
	convergence, err := reportengine.Compute(sources, reportengine.Options{Since: input.Span.From, SkipFreshness: true})
	if err != nil {
		return nil, err
	}
	// The code repository may lack a commit landed elsewhere.
	input.Landings = slices.DeleteFunc(convergence.Landings, func(landing reportengine.Landing) bool { return landing.Elsewhere })

	board, err := reportengine.BoardTasks(sources)
	if err != nil {
		return nil, err
	}
	events, err := hubevents.ReadSpan(geometry.BoardRepo, input.Span.From)
	if err != nil {
		return nil, fmt.Errorf("report: read the hub's event record: %w", err)
	}
	events.Events = slices.DeleteFunc(events.Events, func(event hubevents.Event) bool { return !event.Time.Before(input.Span.To) })
	input.Digest = reportengine.ComputeDigest(events, board, input.Span.From, false)

	if input.Gate, err = gateslot.ReadRunRecords(gateslot.RunLogDir(gateslot.Dir(geometry.BoardRepo))); err != nil {
		return nil, fmt.Errorf("report: read the gate's run records: %w", err)
	}
	if input.Host, err = machinename.Name(); err != nil {
		input.Host = "this machine"
	}
	return events.Events, nil
}

// buildOf returns the lym build of identity and which of landings its commit holds, judged in repo.
// An identity with no revision gives an unknown build.
func buildOf(repo *gitrepo.Repo, identity buildvcs.Identity, landings []reportengine.Landing) (stretchengine.Build, error) {
	build := stretchengine.Build{Label: identity.Label()}
	revision := identity.Revision
	if revision == "" {
		return build, nil
	}
	known, err := repo.HasCommit(revision)
	if err != nil || !known {
		return build, err
	}
	build.Holds = make(map[string]bool, len(landings))
	for _, landing := range landings {
		held, err := repo.IsAncestor(landing.Commit, revision)
		if err != nil {
			return stretchengine.Build{}, err
		}
		build.Holds[landing.Commit] = held
	}
	return build, nil
}

// gatherWorktrees reads into input the dobby log and the orch sessions of the prime.
// It reads those of each other worktree that has a dobby log too.
// events are the span's, which name the worktrees that are gone.
func gatherWorktrees(prime *lymcwd.Location, events []hubevents.Event, input *stretchengine.Input) error {
	worktrees, err := fabricengine.CodeWorktrees(prime.WorktreePath())
	if err != nil {
		return fmt.Errorf("report: list the hub's code worktrees: %w", err)
	}
	var present []string
	for _, worktree := range worktrees {
		present = append(present, filepath.Base(worktree.Path))
	}
	input.Notes = append(input.Notes, removedWorktreesNote(events, input.Host, present))
	for _, worktree := range worktrees {
		name := filepath.Base(worktree.Path)
		location, err := lymcwd.ResolveWorktree(worktree.Path)
		if err != nil {
			input.Notes = append(input.Notes, fmt.Sprintf("Worktree %s: %v", name, err))
			continue
		}
		entries, err := dobbyengine.ReadLog(filepath.Join(hubgeom.DobbyBeamDir(location), dobbyengine.LogFileName))
		if err != nil {
			input.Notes = append(input.Notes, fmt.Sprintf("Dobby log of %s: %v", name, err))
		}
		if len(entries) == 0 && !worktree.Main {
			continue
		}
		input.Dobbies = append(input.Dobbies, stretchengine.DobbyLog{Worktree: name, Entries: entries})
		gatherOrchs(prime, name, worktree.Path, input)
	}
	return nil
}

// removedWorktreesNote returns the note that only the present worktrees are read.
// It names the beam worktrees that events of the machine host name and that are not present.
func removedWorktreesNote(events []hubevents.Event, host string, present []string) string {
	note := "Worktrees: only those that still exist are read, so the orch turns, held starts and runs in flight of a beam removed since are missing."
	gone := map[string]bool{}
	for _, event := range events {
		if event.Machine == host && event.Beam != "" && !slices.Contains(present, event.Beam) {
			gone[event.Beam] = true
		}
	}
	if len(gone) > 0 {
		note += " The events name these as gone: " + strings.Join(slices.Sorted(maps.Keys(gone)), ", ") + "."
	}
	return note
}

// gatherOrchs reads into input the orch sessions recorded under the worktree at path, which name names.
// A session last written to before the span opened is left out.
func gatherOrchs(prime *lymcwd.Location, name, path string, input *stretchengine.Input) {
	readers := shuttleengines.RecordReaders(fabricengine.ConfigDirs(prime))
	for _, engine := range slices.Sorted(maps.Keys(readers)) {
		transcripts := readers[engine].Transcripts
		if transcripts == nil {
			continue
		}
		sessions, err := transcripts.LocateSessions(path)
		if err != nil {
			input.Notes = append(input.Notes, fmt.Sprintf("Orch turns: the %s sessions of %s: %v", engine, name, err))
			continue
		}
		for _, session := range sessions {
			if session.Modified.Before(input.Span.From) {
				continue
			}
			// The forks are no turns of the orch, and an orch has many.
			session.Forks = nil
			read, err := transcripts.ReadSession(session)
			if err != nil {
				input.Notes = append(input.Notes, fmt.Sprintf("Orch turns: session %s of %s: %v", session.ID, name, err))
				continue
			}
			strand, err := agentname.Parse(read.Main.Name)
			if err == nil && agentname.MatchesRole(strand.Role, agentname.RoleOrch) {
				input.Orchs = append(input.Orchs, stretchengine.OrchSession{Worktree: name, Read: read.Main})
			}
		}
	}
}

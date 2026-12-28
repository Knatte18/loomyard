// triagestart.go holds the board's triage verb group and its start verb.
// The start verb starts the triage agent over one triage line's notes and writes the record its dobby concludes it from.

package boardcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/beamcli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// triageStartShuttle starts the triage agent and reads whether a strand still lives.
type triageStartShuttle interface {
	triageagent.Shuttle
	// StrandLive reports whether the triage strand name, of the beam slug or the prime for the empty slug, still lives.
	StrandLive(slug, name string) (bool, error)
}

// triageStartSeams are what the start verb reaches beyond the hub's files: the agent's window and the nearest orch.
type triageStartSeams struct {
	// shuttle opens the shuttle the agent runs through in the worktree location names.
	shuttle func(location *lymcwd.Location) (triageStartShuttle, error)
	// parent names the nearest live orch of location, empty when there is none.
	parent func(location *lymcwd.Location) (string, error)
	now    func() time.Time
}

// hubTriageStartSeams are the seams of the verb over a real hub.
var hubTriageStartSeams = triageStartSeams{
	shuttle: func(location *lymcwd.Location) (triageStartShuttle, error) {
		return battencli.RoleShuttle(location, triageagent.Role)
	},
	parent: func(location *lymcwd.Location) (string, error) {
		parent, err := orchcli.NoticeDestination(location)
		return parent.Name, err
	},
	now: time.Now,
}

// triageStartPayload holds the keys the payload of `triageStart` must and may carry.
var triageStartPayload = payloadKeys{required: []string{"notes"}, optional: []string{"sweep", "level"}}

// triageStartNotePayload holds the keys one note in the payload of `triageStart` must and may carry.
var triageStartNotePayload = payloadKeys{required: []string{"slug"}, optional: []string{"new", "due"}}

// triageCommand returns the triage command group, which reads the worktree from *location when a command runs.
func triageCommand(location **lymcwd.Location) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "triage",
		Short: "start the triage agent over a triage line's notes",
		Long: `triage starts the triage agent, which bundles a triage line's notes into darn or motif tasks in its own window.
The dobby of the worktree concludes the agent from the triage record start writes.`,
		RunE: clihelp.GroupRunE,
	}
	startCmd := &cobra.Command{
		Use:         "start {notes, sweep?, level?}",
		Short:       "start the triage agent over the notes of one triage line",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator, clihelp.SharedTraceAnnotation: clihelp.SharedTracePerCommand},
		Long: `Start the triage agent in its own window over the notes of one triage line, in the worktree the verb runs in:
the prime or a beam, whose dobby concludes the agent.

Fields:
  "notes" array  — the line's notes, each {"slug", "new"?, "due"?}, new and due marking the note so (required)
  "sweep" bool   — the line is a sweep line, over notes triage did not take (optional)
  "level" string — the line's autonomy level, ` + string(stopclass.LevelOff) + ` or ` + string(stopclass.LevelOn) + `; defaults to the worktree's own (optional)

It reads each note again and leaves out one whose note-to-task row, at the note's own level and cell overrides,
gives the autonomy module no step, one under another beam or no longer an open note, a Sketch, a dossier, a parked note,
a note with outsider text or a triage_skip, a user or setup step, a feature note the operator keeps and a note titled "Decision for <slug>:".
It names the notes it left out under "left_out" and starts the agent over the others.
The prompt opens the release write where the release-draft row gives the orch the release at every note's level.
It writes the triage record naming the strand, the notes with their marks, the level, the start, the deadline,
the attempt directory and the release flag.
Prints {"strand", "report", "listing", "left_out"}.

It refuses while any triage record stands in the worktree, "refusal" naming agent-live while its strand lives
and agent-ended once it has ended, such as one still owing the orch its hand-on.
It refuses a run agent's session, any machine but the worktree's owner machine,
and a payload listing a slug twice.
It refuses a worktree whose own level gives the autonomy module no note-to-task step, "refusal" naming worktree-level.
It refuses when it left out every note, "refusal" naming no-note.

Examples:
  lym board triage start '{"notes":[{"slug":"retry-backoff","new":true}]}'
  lym board triage start '{"notes":[{"slug":"docs-gap","due":true}],"sweep":true,"level":"on"}'`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			return triageStart(out, *location, strandNameFromEnv(), args[0], hubTriageStartSeams)
		}),
	}
	cmd.AddCommand(startCmd)
	return cmd
}

// triageStart starts the triage agent over the notes payload lists, in the worktree of location.
// strand is the calling session's agent name, empty for the operator at a terminal.
// It prints the result to out and returns the exit code.
func triageStart(out io.Writer, location *lymcwd.Location, strand, payload string, seams triageStartSeams) int {
	if location == nil {
		return outputError(out, "the triage agent starts only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
	}
	if boardengine.IsRunAgentSession(strand) {
		return outputError(out, fmt.Sprintf("the run agent's session %s cannot start the triage agent; "+
			"way forward: name the notes to the orch, which starts it or puts them to the operator", strand))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return outputError(out, fmt.Sprintf("the payload does not read: %v", err))
	}
	if err := refuseUnknownKey(triageStartPayload, fields); err != nil {
		return outputError(out, err.Error())
	}
	var request triageagent.StartPayload
	if err := json.Unmarshal([]byte(payload), &request); err != nil {
		return outputError(out, fmt.Sprintf("the payload does not read: %v", err))
	}
	var keyed struct {
		Notes []map[string]json.RawMessage `json:"notes"`
	}
	if err := json.Unmarshal([]byte(payload), &keyed); err != nil {
		return outputError(out, fmt.Sprintf("the payload does not read: %v", err))
	}
	for _, note := range keyed.Notes {
		if err := refuseUnknownKey(triageStartNotePayload, note); err != nil {
			return outputError(out, err.Error())
		}
	}
	if len(request.Notes) == 0 || slices.ContainsFunc(request.Notes, func(note triageagent.PayloadNote) bool { return note.Slug == "" }) {
		return outputError(out, `the payload names no note, or a note with no slug; way forward: list each note as {"slug":"<slug>"}`)
	}
	named := map[string]bool{}
	for _, note := range request.Notes {
		if named[note.Slug] {
			return outputError(out, fmt.Sprintf("the payload lists the note %q twice; way forward: list each note once", note.Slug))
		}
		named[note.Slug] = true
	}
	prime, slug, err := triageWorktree(location)
	if err != nil {
		return outputError(out, err.Error())
	}
	if err := refuseOffWorktreeOwner(prime, slug); err != nil {
		return outputError(out, err.Error())
	}
	reading, refusal := hubgeom.AutonomyWithRefusal(prime, slug)
	if refusal == nil && !reading.Read {
		refusal = errors.New("it does not read")
	}
	if refusal != nil {
		return outputError(out, fmt.Sprintf("the worktree's own autonomy level does not read: %v", refusal))
	}
	if stopclass.Decide(stopclass.ActionNoteToTask, reading) != stopclass.VerdictModule {
		return output.ErrFields(out, fmt.Sprintf("the worktree's own level, %s, gives the autonomy module no note-to-task step, "+
			"so no triage agent starts here; way forward: put the notes to the operator", reading.Level),
			map[string]any{"refusal": triageagent.RefusalWorktreeLevel})
	}
	level := reading.Level
	if request.Level != "" {
		stamped, known := stopclass.ReadStampedLevel(string(request.Level))
		if !known {
			return outputError(out, fmt.Sprintf("the level %q is neither %s nor %s", request.Level, stopclass.LevelOff, stopclass.LevelOn))
		}
		level = stamped
	}

	board, err := beamcli.TriageNotes(prime, location)
	if err != nil {
		return outputError(out, fmt.Sprintf("read the board's notes: %v", err))
	}
	var taken []dobbyengine.NoteView
	var fresh, due []string
	leftOut := []triageagent.LeftOut{}
	for _, listed := range request.Notes {
		at := slices.IndexFunc(board, func(note dobbyengine.NoteView) bool { return note.Slug == listed.Slug })
		why := "it is no open note on the board"
		if at >= 0 {
			why = board[at].StartLeavesOut(slug)
		}
		if why != "" {
			leftOut = append(leftOut, triageagent.LeftOut{Slug: listed.Slug, Why: why})
			continue
		}
		taken = append(taken, board[at])
		if listed.New {
			fresh = append(fresh, listed.Slug)
		}
		if listed.Due {
			due = append(due, listed.Slug)
		}
	}
	if len(taken) == 0 {
		return output.ErrFields(out, "every listed note is left out, so no triage agent starts; "+
			"way forward: the operator takes the notes to tasks by hand, "+
			"and an orch puts them to the operator through the channel the notes' level gives",
			map[string]any{"refusal": triageagent.RefusalNoNote, "left_out": leftOut})
	}

	record, err := startTriageAgent(location, slug, level, taken, fresh, due, request.Sweep, strand, seams)
	var stands *triageagent.StandsError
	if errors.As(err, &stands) {
		return triageStandsRefusal(out, stands.Record, slug, seams.shuttle, location)
	}
	if err != nil {
		return outputError(out, err.Error())
	}
	return output.Ok(out, map[string]any{"strand": record.Strand, "report": record.ReportPath(), "listing": record.Listing, "left_out": leftOut})
}

// startTriageAgent starts the triage agent of the worktree of location, the beam slug or the prime for the empty slug.
// The agent works the taken notes at level.
// fresh and due list the slugs of the notes marked new and due.
// sweep marks a sweep line.
// The model and timeout are the worktree's own, so the caller passes neither.
// The record names strand as the starter, or the operator for an empty strand.
// It returns the record of the started agent.
func startTriageAgent(location *lymcwd.Location, slug string, level stopclass.Level, taken []dobbyengine.NoteView, fresh, due []string, sweep bool, strand string, seams triageStartSeams) (triageagent.Record, error) {
	dirs := fabricengine.ConfigDirs(location)
	cfg, err := dobbyengine.LoadConfig(dirs)
	if err != nil {
		return triageagent.Record{}, fmt.Errorf("load the beam settings for the triage agent's model: %w", err)
	}
	model, err := shuttleengine.LoadModelChoice(dirs, cfg.TriageAgent)
	if err != nil {
		return triageagent.Record{}, fmt.Errorf("the triage agent's model %s does not resolve: %w", cfg.TriageAgent, err)
	}
	parent, err := seams.parent(location)
	if err != nil {
		return triageagent.Record{}, fmt.Errorf("read the nearest live orch: %w", err)
	}
	recordPath, err := hubgeom.TriageRecordPath(location, slug)
	if err != nil {
		return triageagent.Record{}, err
	}
	attempts, err := hubgeom.TriageAgentDirPath(location, slug)
	if err != nil {
		return triageagent.Record{}, err
	}
	shuttle, err := seams.shuttle(location)
	if err != nil {
		return triageagent.Record{}, fmt.Errorf("open the shuttle the triage agent runs through: %w", err)
	}
	if strand == "" {
		strand = agentname.CallerOperator
	}
	notes := make([]triageagent.Note, len(taken))
	for i, note := range taken {
		notes[i] = note.TriageNote()
	}
	return triageagent.Start(shuttle, triageagent.StartRequest{
		RecordPath: recordPath, AttemptsDir: attempts, StencilsDir: fabriclayout.StencilsDir(location.HubPath),
		Parent: parent, Model: model, Timeout: time.Duration(cfg.TriageAgentTimeoutMin) * time.Minute, Starter: strand,
		Level: level, Notes: notes, New: fresh, Due: due, Sweep: sweep, Releases: dobbyengine.TriageReleases(taken), Now: seams.now(),
	})
}

// triageStandsRefusal returns the exit code for refusing a start while record stands in the worktree of slug,
// the prime for the empty slug.
// The refusal names whether the record's strand still lives.
// A record that has not ended counts as live when its strand's liveness does not read;
// so its line is kept rather than mailed.
func triageStandsRefusal(out io.Writer, record triageagent.Record, slug string, open func(*lymcwd.Location) (triageStartShuttle, error), location *lymcwd.Location) int {
	live := !record.Ended
	if live {
		if shuttle, err := open(location); err == nil {
			if read, err := shuttle.StrandLive(slug, record.Strand); err == nil {
				live = read
			}
		}
	}
	stands := (&triageagent.StandsError{Record: record}).Error()
	if live {
		return output.ErrFields(out, stands+"; way forward: wait for its report, which the worktree's dobby concludes",
			map[string]any{"refusal": triageagent.RefusalAgentLive, "strand": record.Strand})
	}
	return output.ErrFields(out, stands+", and its strand has ended; "+
		"way forward: wait for the worktree's dobby to conclude it and mail any hand-on it owes, starting the dobby if it is down",
		map[string]any{"refusal": triageagent.RefusalAgentEnded, "strand": record.Strand})
}

// triageWorktree returns the prime of location's hub and the slug of location's worktree, empty for the prime.
func triageWorktree(location *lymcwd.Location) (*lymcwd.Location, string, error) {
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return nil, "", err
	}
	if location.WorktreeName == prime.WorktreeName {
		return prime, "", nil
	}
	slug := location.WorktreeName
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		return nil, "", err
	}
	if !found || !origin.Beam {
		return nil, "", fmt.Errorf("the worktree %s is no beam, and only the prime's or a beam's dobby concludes a triage agent; "+
			"way forward: run the verb from the prime or the beam the notes belong to", slug)
	}
	return prime, slug, nil
}

// refuseOffWorktreeOwner returns an error when another machine owns the worktree of slug, the prime for the empty slug.
func refuseOffWorktreeOwner(prime *lymcwd.Location, slug string) error {
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return err
	}
	ownership, err := owners.OwnershipOf(slug, here, func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) })
	if err != nil || !ownership.Elsewhere {
		return err
	}
	return fmt.Errorf("the worktree is owned by %s, and only its owner machine starts its triage agent, which its dobby concludes; "+
		"way forward: ask the orch on %s to run `lym board triage start`", ownership.Owner, ownership.Owner)
}

// adopt.go holds the types and helpers the foreground adopt shares.
// It names the request, the outcome and the seams of every step, and resolves the request over the board's entries.
// The ordered steps are in `foreground.go`.

package adoptcli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// reentry is what a refusal before the adopt's first write is followed by.
const reentry = "then re-run lym adopt with the same arguments"

// The run outcomes of a moved run that adopt does not leave to its owner.
const (
	ownedElsewhereRun = "owned elsewhere"
	takenOverRun      = "taken over"
)

// request is what the verb asks for.
// It names the beam project slugs, root and every adoptable project.
// It says whether another machine's hold over the same subjects moves here.
// It also says whether the beam steps leave the orch down.
// The word `root` among the slugs sets Root and is dropped from them.
type request struct {
	Slugs    []string
	Root     bool
	All      bool
	TakeHold bool
	NoOrch   bool
}

// stopError is the error that ends the adopt: what went wrong, and the clause that names what to do next.
type stopError struct {
	err        error
	wayForward string
}

// Error implements error.
func (e *stopError) Error() string { return e.err.Error() + "; " + e.wayForward }

// Unwrap returns what went wrong, without the way forward.
func (e *stopError) Unwrap() error { return e.err }

// stopWith returns the error that stops the adopt with the message format and args describe, followed by wayForward.
func stopWith(wayForward, format string, args ...any) error {
	return &stopError{err: fmt.Errorf(format, args...), wayForward: wayForward}
}

// slugOutcome is what adopt did to one entry:
// an adopted beam project, or a run moved with a project.
// WayForward names the next step of an adopted beam whose orch is left down.
// For a beam whose pawl run holds the landing hold, it also names the way to follow the landing and to resume it.
// Check is the state of the subject's adopt check.
type slugOutcome struct {
	Slug          string            `json:"slug"`
	WayForward    string            `json:"way_forward,omitempty"`
	PairAdded     bool              `json:"pair_added,omitempty"`
	OwnerRecorded bool              `json:"owner_recorded,omitempty"`
	Run           string            `json:"run,omitempty"`
	OwnedBy       string            `json:"owned_by,omitempty"`
	Check         string            `json:"check,omitempty"`
	BeamSteps     *beamStepsOutcome `json:"beam_steps,omitempty"`
	Warning       string            `json:"warning,omitempty"`
	Error         string            `json:"error,omitempty"`
}

// beamStepsOutcome is what the beam steps did for one adopted worktree, including the warnings that did not stop them.
type beamStepsOutcome struct {
	Dobby            string   `json:"dobby,omitempty"`
	DobbyDetail      string   `json:"dobby_detail,omitempty"`
	Action           string   `json:"action,omitempty"`
	PromptSource     string   `json:"prompt_source,omitempty"`
	AbandonedSession string   `json:"abandoned_session,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
}

// beamStepsOf returns the beam steps outcome of report, with the fields adopt reports.
func beamStepsOf(report orchcli.BeamUpReport) *beamStepsOutcome {
	return &beamStepsOutcome{
		Dobby: report.Dobby, DobbyDetail: report.DobbyDetail, Action: report.Action,
		PromptSource: report.PromptSource, AbandonedSession: report.AbandonedSession, Warnings: report.Warnings,
	}
}

// outcome is the verb's envelope: the record of the whole takeover.
// Hold is the hold the adopt wrote, nil once a green check cleared it.
// FixTask is the fix task the check filed or found standing.
// PrimeCheck and each slug's Check hold the subject's check state, and CheckLines the lines the check posted.
// Its warnings name a deploy state that did not read and a workspace file that was not regenerated.
// PrimeBeamWayForward names the next step when the prime's orch is left down.
type outcome struct {
	Hold                *boardengine.Hold
	Deploy              *deployOutcome
	PrimeRecorded       bool
	Slugs               []slugOutcome
	Warnings            []string
	PrimeBeamSteps      *beamStepsOutcome
	PrimeBeamWarning    string
	PrimeBeamWayForward string
	FixTask             string
	PrimeCheck          string
	CheckLines          []string
}

// adoptDeps holds the seam of every step.
// Identity reads this machine's identity, for comparing a recorded owner with this machine;
// a nil Identity reads the name Machine returns alone.
// PullBolt brings the local Bolt level with origin.
// ParentOf names the slug of the pair a slug was forked from, or "" for the prime.
// RunRecord reads the local batten run record of a slug, reporting false when none exists.
// OriginRun reads the run record of slug at the tip of its parent's records branch on origin, parent "" naming the prime.
// LocalPair reports whether this machine holds the slug's whole pair.
// AddPair adds the slug's pair, or completes one whose add was cut short.
// WriteAdopt writes the hold, the owners and this machine's registry entry in one pushed Bolt commit.
// TakeOver moves one run to this machine and pushes its takeover entry.
// CatchUp runs the hub-wide catch-up from origin.
// MoveInProgress reports whether an anchor change stands in the given worktree, "" naming the prime.
// It returns the way forward the change names; nil reads as no record standing.
// DeployState reads the `landing.deploy` command for the prime's branch.
// It also reads the running lym's build and whether the prime's head is ahead of it;
// nil reads as nothing to deploy.
// RunDeploy runs the deploy command in the prime and returns its log's path.
// It returns an error for a deploy that did not end with exit code 0.
// Workspace regenerates the hub's workspace files.
// HoldCheck runs the adopt check over the subjects of this machine's hold, first first, and settles its end.
// With noOrch set the check brings no orch up.
// BeamUp runs the beam steps of the named worktree, its dobby and its orch, with no hub preparation;
// nil runs none.
// With noOrch set it starts the dobby and leaves the orch down.
// OrchLive reports whether the orch of the named worktree is live.
// LandingHeld reports whether the pawl run of the beam slug holds the beam's landing hold.
// The hold keeps the beam's steps from running; nil reads as no hold.
// ResolveAccount resolves afresh the Claude account of a worktree.
// The worktree is one the adopt added or completed a pair for, or takes a task over in.
// It picks among this machine's registered accounts.
// PrimeName is the prime worktree's directory name.
// Now reads the clock the hold is stamped with.
type adoptDeps struct {
	Machine        func() (string, error)
	Identity       func() (machinename.Identity, error)
	ReadOwners     func() (boardengine.Owners, error)
	PullBolt       func() error
	ParentOf       func(slug string) (string, error)
	RunRecord      func(slug string) (shedengine.Status, bool, error)
	OriginRun      func(slug, parent string) (shedengine.Status, bool, error)
	LocalPair      func(slug string) bool
	AddPair        func(slug string) error
	ResolveAccount func(slug string) error
	WriteAdopt     func(req boardengine.AdoptRequest) (boardengine.AdoptWrite, error)
	TakeOver       func(slug, subject string) (fabriclayout.TakeOverResult, error)
	CatchUp        func() error
	MoveInProgress func(worktree string) (wayForward string, standing bool, err error)
	DeployState    func() (deployState, error)
	RunDeploy      func(command string) (logPath string, err error)
	Workspace      func() error
	HoldCheck      func(first string, noOrch bool) (holdCheckResult, error)
	BeamUp         func(worktree string, noOrch bool) (orchcli.BeamUpReport, error)
	OrchLive       func(worktree string) (bool, error)
	LandingHeld    func(slug string) (bool, error)
	PrimeName      string
	HubPath        string
	Now            func() time.Time
}

// hereIdentity returns this machine's identity from the Identity seam, or here alone as a name when the seam is nil.
func (deps adoptDeps) hereIdentity(here string) (machinename.Identity, error) {
	if deps.Identity == nil {
		return machinename.Identity{Name: here}, nil
	}
	return deps.Identity()
}

// rerunOf returns the command that adopts subjects again.
func rerunOf(subjects []string) string {
	return boardengine.AdoptCommand(subjects)
}

// checkSubjects lists the subjects whose adopt check a call runs:
// root first when the prime is a subject, then the adopted beams in write order.
func checkSubjects(primeRecorded bool, adopted []string) []string {
	var subjects []string
	if primeRecorded {
		subjects = append(subjects, boardengine.RootSubject)
	}
	return append(subjects, adopted...)
}

// normalizedRequest returns req with the word `root` among its slugs turned into Root.
func normalizedRequest(req request) request {
	if !slices.Contains(req.Slugs, boardengine.RootSubject) {
		return req
	}
	req.Root = true
	req.Slugs = slices.DeleteFunc(slices.Clone(req.Slugs), func(slug string) bool { return slug == boardengine.RootSubject })
	return req
}

// validateRequest checks req before any step of an adopt.
// It resolves req over the board's owners and returns the beam slugs it adopts and whether it adopts root.
func validateRequest(deps adoptDeps, req request) (slugs []string, root bool, err error) {
	req = normalizedRequest(req)
	if req.All && len(req.Slugs) > 0 {
		return nil, false, errors.New("lym adopt: --all takes no slug: drop the slugs, or drop --all")
	}
	if req.All && req.TakeHold {
		return nil, false, errors.New("lym adopt: the take-hold flag takes no --all, since a hold names its subjects: read them in `lym beam status` and name them")
	}
	if len(req.Slugs) == 0 && !req.Root && !req.All {
		return nil, false, errors.New("lym adopt: name a beam project or `root`, or pass --all: `lym board list` shows the entries")
	}
	owners, err := deps.ReadOwners()
	if err != nil {
		return nil, false, fmt.Errorf("lym adopt: read the board's owners: %w", err)
	}
	return namedEntries(deps, owners, req)
}

// namedEntries resolves the request to the beam project slugs it adopts and whether it adopts root.
// --all names root and every self-driven beam project that is not done;
// a root-driven beam moves with root.
func namedEntries(deps adoptDeps, owners boardengine.Owners, req request) (slugs []string, root bool, err error) {
	if req.All {
		for slug, entry := range owners.Entries {
			if !entry.Done && entry.IsProject && entry.Beam && !entry.RootDriven {
				slugs = append(slugs, slug)
			}
		}
		slices.Sort(slugs)
		return slugs, true, nil
	}
	for _, slug := range req.Slugs {
		entry, held := owners.Entries[slug]
		switch {
		case !held:
			return nil, false, fmt.Errorf("lym adopt: %q is not on the board: `lym board list` shows the entries", slug)
		case !entry.IsTask && !entry.IsProject:
			return nil, false, fmt.Errorf("lym adopt: %q is a note, not a task: `lym board promote %s` makes it a task first", slug, slug)
		case entry.Done:
			return nil, false, doneSubjectError(deps, owners, slug, req.TakeHold)
		case entry.IsTask || !entry.Beam:
			subject, err := owners.AdoptSubject(slug, deps.ParentOf)
			if err != nil {
				return nil, false, fmt.Errorf("lym adopt: read the parent of %s: %w", slug, err)
			}
			if entry.IsTask {
				return nil, false, fmt.Errorf("lym adopt: %q is a task, and a task is moved with its project: `lym adopt %s` moves it", slug, subject)
			}
			return nil, false, fmt.Errorf("lym adopt: %q is a grouping project, not a beam, so there is no pair to take over: `lym adopt %s` moves its tasks, and `lym beam create %s` makes it a beam", slug, subject, slug)
		}
		if !slices.Contains(slugs, slug) {
			slugs = append(slugs, slug)
		}
	}
	return slugs, req.Root, nil
}

// doneSubjectError returns the refusal of the done entry slug.
// For a beam under a standing hold of this machine, it names two commands:
// the one that goes on with that hold, and the resume of the landed run.
// With takeHold set and another machine's hold standing over open subjects, it names the take-over of that hold.
func doneSubjectError(deps adoptDeps, owners boardengine.Owners, slug string, takeHold bool) error {
	here, err := deps.Machine()
	if err != nil {
		return fmt.Errorf("lym adopt: read this machine's name: %w", err)
	}
	identity, err := deps.hereIdentity(here)
	if err != nil {
		return fmt.Errorf("lym adopt: read this machine's identity: %w", err)
	}
	entry := owners.Entries[slug]
	for _, hold := range owners.Holds {
		own := owners.Registry.ReadsAsHere(hold.Machine, identity)
		switch {
		case own && entry.IsProject && entry.Beam:
			return fmt.Errorf("lym adopt: %q is done and already landed, so this machine's hold does not cover it: `%s` goes on with the hold, and `lym tender resume %s` lets a run that landed there go on to Land under its owner pause", slug, rerunOf(holdSubjectNames(hold)), slug)
		case !own && takeHold && len(hold.Subjects) > 0:
			return fmt.Errorf("lym adopt: %q is done and already landed, so there is nothing to adopt in it: `lym adopt --take-hold %s` takes the hold over", slug, strings.Join(holdSubjectNames(hold), " "))
		}
	}
	return fmt.Errorf("lym adopt: %q is done and already landed, so there is nothing to adopt: `lym tender resume %s` lets a run that landed there go on to Land under its owner pause", slug, slug)
}

// openRun is a run under the adopted subjects whose record is not done, with the takeover entry that record holds.
type openRun struct {
	Slug     string
	Takeover *shedengine.Takeover
}

// movedRuns lists, sorted by slug, the open runs under the beams adopted, and under root when rootAdopted.
// A run is open when its entry is an open task or beam project and the record read returns for it is not done:
// it moves with an adopted beam, or with root when root is adopted;
// the pawl run of each adopted beam is listed with it.
// A beam that is a member of an adopted beam, or of root, is listed too, though it keeps its own owner.
// read returns a slug's run record given its parent, reporting false when none exists.
func movedRuns(deps adoptDeps, owners boardengine.Owners, adopted []string, rootAdopted bool, read func(slug, parent string) (shedengine.Status, bool, error)) ([]openRun, error) {
	var runs []openRun
	for slug, entry := range owners.Entries {
		if entry.Done || !(entry.IsTask || (entry.IsProject && entry.Beam)) {
			continue
		}
		parent, err := deps.ParentOf(slug)
		if err != nil {
			return nil, fmt.Errorf("read the parent of %s: %w", slug, err)
		}
		mover, err := movingParent(deps, owners, slug)
		if err != nil {
			return nil, fmt.Errorf("read the parent of %s: %w", slug, err)
		}
		if !slices.Contains(adopted, slug) && !slices.Contains(adopted, mover) && !(mover == "" && rootAdopted) {
			continue
		}
		status, found, err := read(slug, parent)
		if err != nil {
			return nil, fmt.Errorf("read the run record of %s: %w", slug, err)
		}
		if !found || status.State == shedengine.StateDone {
			continue
		}
		runs = append(runs, openRun{Slug: slug, Takeover: status.Takeover})
	}
	slices.SortFunc(runs, func(a, b openRun) int { return strings.Compare(a.Slug, b.Slug) })
	return runs, nil
}

// openRunSlugs returns the slugs of runs in their order.
func openRunSlugs(runs []openRun) []string {
	slugs := make([]string, len(runs))
	for i, run := range runs {
		slugs[i] = run.Slug
	}
	return slugs
}

// projectOf returns the adopted project that moves slug:
// slug itself when it is an adopted beam, else the beam it moves with, else `root` for one moving with the prime.
func projectOf(deps adoptDeps, owners boardengine.Owners, adopted []string, slug string) (string, error) {
	if slices.Contains(adopted, slug) {
		return slug, nil
	}
	parent, err := movingParent(deps, owners, slug)
	if err != nil {
		return "", err
	}
	if parent == "" {
		return boardengine.RootSubject, nil
	}
	return parent, nil
}

// movingParent returns the slug of the parent that slug moves with, "" for the prime.
// It is the nearest parent above slug that is not an open beam owners marks root-driven:
// such a beam records no owner, so it and everything under it move with the worktree above it.
func movingParent(deps adoptDeps, owners boardengine.Owners, slug string) (string, error) {
	parent, err := deps.ParentOf(slug)
	visited := map[string]bool{slug: true}
	for err == nil && parent != "" && !visited[parent] {
		entry := owners.Entries[parent]
		if !entry.RootDriven || entry.Done {
			break
		}
		visited[parent] = true
		parent, err = deps.ParentOf(parent)
	}
	return parent, err
}

// addError words a refused add or completion of slug's pair, whose hold the command rerun adopts again.
// A refusal for a leftover local branch is reworded.
// Its own way forward would drop this machine's unpushed commits on that branch with no archive.
// The reworded text says to keep the tip under an archive tag first,
// and it ends with rerun.
func addError(slug, rerun string, err error) string {
	var exists *fabricengine.ErrBranchExists
	if errors.As(err, &exists) {
		return fmt.Sprintf("the leftover local branch %s may hold commits origin lacks: keep its tip first with `git tag archive/%s/<tip> %s`, then `git branch -D %s`, then re-run `%s`", exists.Branch, slug, exists.Branch, exists.Branch, rerun)
	}
	return err.Error()
}

// ownerWriteError words a refused adopt write with its way forward.
// A hold or registration refusal carries its own way forward;
// any other refusal names rerun.
func ownerWriteError(err error, rerun string) error {
	var holdRefusal *boardengine.HoldRefusal
	var registration *boardengine.RegistrationError
	switch {
	case errors.Is(err, boardengine.ErrOwnerOriginUnreachable):
		return stopWith("re-run `"+rerun+"` once origin answers", "lym adopt: the adopt write needs origin and it was unreachable, so no run moved and no check ran: %w", err)
	case errors.As(err, &holdRefusal), errors.As(err, &registration):
		return fmt.Errorf("lym adopt: %w", err)
	}
	return stopWith("re-run `"+rerun+"`", "lym adopt: the adopt write was refused, so nothing more ran: %w", err)
}

// runBeamSteps runs the beam steps of the prime when root was adopted, then of each adopted beam.
// noOrch starts no orch, and the outcome of each worktree whose orch is then down names `lym beam start`.
// A beam whose pawl run holds the landing hold gets none.
// Its outcome names the way to follow the landing, to resume it by hand and to start the orch.
// When another machine owns its parent, the outcome also names the adopt of the parent.
// A failed step is reported as its worktree's warning, naming `lym beam start`,
// and the other worktrees go on.
func runBeamSteps(deps adoptDeps, here string, owners boardengine.Owners, adopted []string, noOrch bool, result *outcome, outcomes map[string]*slugOutcome) {
	if deps.BeamUp == nil {
		return
	}
	if result.PrimeRecorded {
		report, err := deps.BeamUp(deps.PrimeName, noOrch)
		result.PrimeBeamSteps = beamStepsOf(report)
		if err != nil {
			result.PrimeBeamWarning = fmt.Sprintf("the beam steps of the prime failed (%v); way forward: fix the cause it names, then run `lym beam start root`", err)
		} else if noOrch {
			result.PrimeBeamWayForward = downOrchWayForward(deps, deps.PrimeName, boardengine.RootSubject)
		}
	}
	for _, slug := range adopted {
		out := outcomes[slug]
		if deps.LandingHeld != nil {
			held, err := deps.LandingHeld(slug)
			if err != nil {
				addWarning(out, fmt.Sprintf("whether the landing holds the beam could not be read (%v), so its beam steps did not run; way forward: fix the cause it names, then run `lym beam start %s`", err, slug))
				continue
			}
			if held {
				out.WayForward = heldBeamWayForward(deps, here, owners, slug)
				continue
			}
		}
		report, err := deps.BeamUp(slug, noOrch)
		out.BeamSteps = beamStepsOf(report)
		if err != nil {
			addWarning(out, fmt.Sprintf("the beam steps failed (%v); way forward: fix the cause it names, then run `lym beam start %s`", err, slug))
		} else if noOrch {
			out.WayForward = downOrchWayForward(deps, slug, slug)
		}
	}
}

// downOrchWayForward names the command that starts the orch of worktree, which was brought up without one.
// subject is what that command calls the worktree.
// It is empty when the orch is live already.
// A liveness that does not read names the command too, since it leaves a live orch running.
func downOrchWayForward(deps adoptDeps, worktree, subject string) string {
	live, err := deps.OrchLive(worktree)
	switch {
	case err != nil:
		return fmt.Sprintf("whether its orch is live could not be read (%v): run `lym beam start %s`, which starts the orch when it is down", err, subject)
	case !live:
		return fmt.Sprintf("its orch is down: run `lym beam start %s` to start it", subject)
	}
	return ""
}

// heldBeamWayForward words the outcome of an adopted beam whose pawl run holds the landing hold.
// The beam steps are left to that run, which `lym batten status` follows.
// The landing resumes by hand with `lym loom resume` in the beam's pair.
// `lym beam start` starts the orch alone while the landing holds the beam.
// A parent another machine owns is taken over by its adopt.
func heldBeamWayForward(deps adoptDeps, here string, owners boardengine.Owners, slug string) string {
	text := fmt.Sprintf("its landing holds the beam, so its dobby and orch are not started: run `lym batten status %s` to follow the landing; resume it with `lym loom resume` in its pair; run `lym beam start %s` to start its orch alone", slug, slug)
	owner, subject, err := foreignParent(deps, here, owners, slug)
	switch {
	case err != nil:
		return text + fmt.Sprintf("; the owner of its parent could not be read (%v)", err)
	case owner != "":
		return text + fmt.Sprintf("; machine %s owns its parent, so the landing halts at Finalize here: `lym adopt %s` takes the parent over", owner, subject)
	}
	return text
}

// addWarning appends text to the warning of out, after any warning already there.
func addWarning(out *slugOutcome, text string) {
	if out.Warning != "" {
		out.Warning += "; "
	}
	out.Warning += text
}

// foreignParent returns the machine that owns slug's parent and what `lym adopt` takes to move the parent:
// the nearest beam project above it, `root` for the prime.
// Both are empty when no other machine owns the parent.
func foreignParent(deps adoptDeps, here string, owners boardengine.Owners, slug string) (owner, subject string, err error) {
	parent, err := deps.ParentOf(slug)
	if err != nil {
		return "", "", err
	}
	identity, err := deps.hereIdentity(here)
	if err != nil {
		return "", "", err
	}
	above, err := owners.OwnershipOf(parent, identity, deps.ParentOf)
	if err != nil || !above.Elsewhere {
		return "", "", err
	}
	return above.Owner, above.Subject, nil
}

// collect returns the outcomes of the named slugs in their order, followed by any other entry a step touched, sorted by slug.
func collect(named []string, outcomes map[string]*slugOutcome) []slugOutcome {
	var all []slugOutcome
	for _, slug := range named {
		all = append(all, *outcomes[slug])
	}
	var extra []string
	for slug := range outcomes {
		if !slices.Contains(named, slug) {
			extra = append(extra, slug)
		}
	}
	slices.Sort(extra)
	for _, slug := range extra {
		all = append(all, *outcomes[slug])
	}
	return all
}

// create.go holds the `lym beam create` sequence.
// It judges the named board entry, then claims the root and records the beam flag, root-driven for a new beam.
// It starts the beam's pawl run as a detached first pass, and it skips each step whose result already stands.

package beamcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// createDeps holds the seam of every create step, filled over the hub in production and faked in tests.
// Acting names the worktree the verb runs from, and PrimeName the hub's prime.
// Identity reads this machine's identity, and a nil Identity reads the name Machine returns alone.
// ParentOf names the slug of the pair a slug was forked from, "" for the prime.
// ParentBeam names the beam a board entry belongs to over its project links, "" for the prime.
// PairPresent reports whether this machine holds the slug's pair worktree.
// BranchOnOrigin reports whether the slug's task branch is on origin.
// RunStatus reads the state of the slug's batten run, found false when it has no status file.
// ClearMotifRun removes the slug's batten run records when the run is done and ran the motif recipe;
// it reports whether it did.
// StartRun starts the slug's batten run as a detached first pass recording anchor, and returns that start's envelope.
// ResolveAccount resolves afresh the Claude account the slug's orch runs under, refusing one that resolves to none.
// OrchDown reports whether the slug's pair was brought up as a beam and its orch is not live.
type createDeps struct {
	Acting         string
	PrimeName      string
	Machine        func() (string, error)
	Identity       func() (machinename.Identity, error)
	ReadOwners     func() (boardengine.Owners, error)
	ParentOf       func(slug string) (string, error)
	ParentBeam     func(slug string) (string, error)
	PairPresent    func(slug string) bool
	BranchOnOrigin func(slug string) (bool, error)
	SetOwners      func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error)
	RunStatus      func(slug string) (state shedengine.State, found bool, err error)
	ClearMotifRun  func(slug string) (cleared bool, err error)
	StartRun       func(slug, anchor string) (map[string]any, error)
	ResolveAccount func(slug string) error
	OrchDown       func(slug string) (bool, error)
	WorktreePath   func(slug string) string
}

// createResult is the verb's envelope: what each step did, the beam's worktree, the first pass's envelope and the next step.
type createResult struct {
	Slug          string `json:"slug"`
	Worktree      string `json:"worktree"`
	RootClaimed   bool   `json:"root_claimed,omitempty"`
	OwnerRecorded bool   `json:"owner_recorded,omitempty"`
	// RootDriven reports that the beam is root-driven: the dobby and orch above it drive its tasks.
	RootDriven bool `json:"root_driven,omitempty"`
	// MotifRunCleared reports that the slug's done motif run was removed before the pawl run started.
	MotifRunCleared bool           `json:"motif_run_cleared,omitempty"`
	RunStarted      bool           `json:"run_started,omitempty"`
	RunLive         bool           `json:"run_live,omitempty"`
	FirstPass       map[string]any `json:"first_pass,omitempty"`
	WayForward      string         `json:"way_forward,omitempty"`
}

// create makes the project entry slug a beam on this machine and starts its pawl run, and returns what each step did.
// A non-empty anchor is the directory the beam's pair takes as its anchor, recorded in the run's seed; empty keeps its parent's.
// A refusal before any step runs returns the error with the result gathered so far.
func create(deps createDeps, slug, anchor string) (createResult, error) {
	result := createResult{Slug: slug, Worktree: deps.WorktreePath(slug)}

	if err := refuseCreateHere(deps, deps.Acting, slug); err != nil {
		return result, err
	}
	here, err := deps.Machine()
	if err != nil {
		return result, fmt.Errorf("lym beam create: read this machine's name: %w", err)
	}
	owners, err := deps.ReadOwners()
	if err != nil {
		return result, fmt.Errorf("lym beam create: read the board's owners: %w", err)
	}
	if err := judgeCreateEntry(deps, owners, here, slug); err != nil {
		return result, err
	}
	return result, createSteps(deps, owners, here, slug, anchor, &result)
}

// refuseCreateHere refuses a create run from any worktree but the beam's parent.
// That parent is the prime, or the parent beam the entry belongs to.
// The refusal names that worktree's path and the same command there.
// When the parent beam's pair is absent on this machine, it names the command that brings the pair first:
// its create, or its adopt when its branch is on origin.
func refuseCreateHere(deps createDeps, acting, slug string) error {
	parent, err := deps.ParentBeam(slug)
	if err != nil {
		return fmt.Errorf("lym beam create: read the beam %s belongs to: %w; way forward: fix the cause it names, then run `lym beam create %s` again", slug, err, slug)
	}
	want := deps.PrimeName
	if parent != "" {
		want = parent
	}
	if acting == want {
		return nil
	}
	if parent != "" && !deps.PairPresent(parent) {
		onOrigin, err := deps.BranchOnOrigin(parent)
		if err != nil {
			return fmt.Errorf("lym beam create: read whether the branch of the parent beam %s is on origin: %w; way forward: fix the cause it names, then run `lym beam create %s` again", parent, err, slug)
		}
		command := "lym beam create " + parent
		if onOrigin {
			command = "lym adopt " + parent
		}
		return fmt.Errorf("lym beam create: %s belongs to the beam %s, whose pair is not on this machine; way forward: run `%s`, then run `lym beam create %s` in %s", slug, parent, command, slug, deps.WorktreePath(parent))
	}
	return fmt.Errorf("lym beam create: %s is created from its parent's worktree, %s, and not from %s; way forward: run `lym beam create %s` in %s", slug, deps.WorktreePath(want), acting, slug, deps.WorktreePath(want))
}

// judgeCreateEntry refuses the entry slug unless it is an open project.
// Its beam must not be another machine's, and its parent must not be owned by another machine.
func judgeCreateEntry(deps createDeps, owners boardengine.Owners, here, slug string) error {
	entry, held := owners.Entries[slug]
	switch {
	case !held || (!entry.IsTask && !entry.IsProject):
		return fmt.Errorf("lym beam create: %q is not a project entry, as an absent entry or a note is not; way forward: make one with `lym board upsert` as a project under a slug of its own, then run `lym beam create` on that slug", slug)
	case entry.IsTask:
		return fmt.Errorf("lym beam create: %q is a task, and a beam is made from a project entry; way forward: make a project entry with `lym board upsert` under a slug of its own, then run `lym beam create <that slug>`", slug)
	case entry.Done:
		return fmt.Errorf("lym beam create: the project %q is done and already landed; way forward: make a new project entry with `lym board upsert` under a slug of its own, then run `lym beam create` on it", slug)
	}
	identity, err := identityOrName(deps.Identity, here)
	if err != nil {
		return fmt.Errorf("lym beam create: read this machine's identity: %w", err)
	}
	if entry.Beam && boardengine.OwnedElsewhere(entry.Owner, owners.Registry, identity) {
		return fmt.Errorf("lym beam create: the beam %s is owned by machine %s; way forward: run `lym beam create %s` on %s, or run `lym adopt %s` here to take the beam over and then `lym beam create %s`", slug, entry.Owner, slug, entry.Owner, slug, slug)
	}
	return judgeParentOwner(deps, owners, here, slug)
}

// judgeParentOwner refuses the entry slug when its parent reads as owned by another machine.
// The refusal names the adopt of the parent's subject: the nearest beam above it, else `root`.
func judgeParentOwner(deps createDeps, owners boardengine.Owners, here, slug string) error {
	parent, err := deps.ParentOf(slug)
	if err != nil {
		return fmt.Errorf("lym beam create: read the parent of %s: %w", slug, err)
	}
	owner, subject := owners.Prime, boardengine.RootSubject
	if parent != "" {
		if owner, err = owners.Effective(parent, deps.ParentOf); err != nil {
			return fmt.Errorf("lym beam create: read the owner of %s: %w", parent, err)
		}
		if subject, err = owners.AdoptSubject(parent, deps.ParentOf); err != nil {
			return fmt.Errorf("lym beam create: read what adopting %s takes: %w", parent, err)
		}
	}
	identity, err := identityOrName(deps.Identity, here)
	if err != nil {
		return fmt.Errorf("lym beam create: read this machine's identity: %w", err)
	}
	if boardengine.OwnedElsewhere(owner, owners.Registry, identity) {
		return fmt.Errorf("lym beam create: the parent of %s is owned by machine %s, which owns whatever is made under it; way forward: run `lym adopt %s` here to take it over, then `lym beam create %s`", slug, owner, subject, slug)
	}
	return nil
}

// createSteps runs the three steps in order, each skipped when its result stands, and records what it did on result.
// The root is claimed when the board records no root owner;
// a claim another machine wins is judged again, so a parent that now reads as theirs refuses.
// The owner step writes the beam flag and the project recipe in one write,
// and the write also picks a colour for the beam's VS Code windows when it has none.
// A new beam is marked root-driven and records no owner, so it reads the owner of the worktree above it.
// A project that is a beam already keeps its mark, and a self-driven one records this machine as its owner.
// A beam recorded with no colour, or a self-driven one recorded for no owner here, runs the step again.
// The run is the last step, so a beam's pair is made by the run's own Worktree-Create and marked by its Beam-Up.
// A done run whose pair is gone is first offered to the motif-run clearing step:
// a motif run that wrote the project's decision record leaves a done record under the same slug.
// Any other done run stays until the parent's dobby removes it, and the start refuses it meanwhile.
// Before the run starts, the beam's Claude account is resolved afresh, since the run's Beam-Up launches the orch on it;
// a setting that resolves to no account this machine can run on refuses the create with no run started.
func createSteps(deps createDeps, owners boardengine.Owners, here, slug, anchor string, result *createResult) error {
	rerun := "run `lym beam create " + slug + "` again"

	if owners.Prime == "" {
		write, err := deps.SetOwners(boardengine.OwnerRequest{Machine: here, Prime: true})
		if err != nil {
			return fmt.Errorf("lym beam create: record this machine as the hub's prime owner: %w; way forward: fix the cause it names, then %s", err, rerun)
		}
		if _, lost := write.Lost[boardengine.OwnerWritePrime]; lost {
			if owners, err = deps.ReadOwners(); err != nil {
				return fmt.Errorf("lym beam create: read the board's owners: %w", err)
			}
			if err := judgeParentOwner(deps, owners, here, slug); err != nil {
				return err
			}
		} else {
			result.RootClaimed = true
		}
	}

	identity, err := identityOrName(deps.Identity, here)
	if err != nil {
		return fmt.Errorf("lym beam create: read this machine's identity: %w", err)
	}
	entry := owners.Entries[slug]
	result.RootDriven = entry.RootDriven || !entry.Beam
	recorded := entry.Beam && entry.BeamColor != "" && (entry.RootDriven || owners.Registry.ReadsAsHere(entry.Owner, identity))
	if !recorded {
		write, err := deps.SetOwners(boardengine.OwnerRequest{Machine: here, Slugs: []string{slug}, Beam: true, RootDriven: true, BeamColor: vscode.PickBeamColor, ParentOf: deps.ParentOf})
		if err != nil {
			return fmt.Errorf("lym beam create: record this machine as the owner of %s with the beam flag: %w; way forward: fix the cause it names, then %s", slug, err, rerun)
		}
		if owner, lost := write.Lost[slug]; lost {
			return fmt.Errorf("lym beam create: another machine recorded %s as the owner of %s while this write was in flight; way forward: run `lym adopt %s` to take the beam over, then `lym beam create %s`", owner, slug, slug, slug)
		}
		result.OwnerRecorded = true
	}

	state, found, err := deps.RunStatus(slug)
	if err != nil {
		return fmt.Errorf("lym beam create: read the pawl run of %s: %w; way forward: fix the cause it names, then %s", slug, err, rerun)
	}
	if found && state == shedengine.StateDone && !deps.PairPresent(slug) {
		cleared, err := deps.ClearMotifRun(slug)
		if err != nil {
			return fmt.Errorf("lym beam create: remove the done motif run of %s: %w; way forward: fix the cause it names, then %s", slug, err, rerun)
		}
		result.MotifRunCleared = cleared
	}
	if found && state != shedengine.StateDone {
		result.RunLive = true
	} else {
		if err := deps.ResolveAccount(slug); err != nil {
			return fmt.Errorf("lym beam create: resolve the Claude account the orch of %s runs under: %w; way forward: fix the cause it names, then %s", slug, err, rerun)
		}
		envelope, err := deps.StartRun(slug, anchor)
		if err != nil {
			return fmt.Errorf("lym beam create: start the pawl run of %s: %w; way forward: fix the cause it names, then %s", slug, err, rerun)
		}
		result.FirstPass = envelope
		if ok, _ := envelope["ok"].(bool); !ok {
			return fmt.Errorf("lym beam create: the first pass of %s did not start: %v; way forward: fix the cause it names, then %s", slug, envelope["error"], rerun)
		}
		result.RunStarted = true
	}
	result.WayForward = fmt.Sprintf("run `lym batten status %s` to follow the run", slug) + orchNextStep(deps, slug, *result)
	return nil
}

// orchNextStep returns the clause that names how the beam slug gets its orch, empty when nothing is left to do.
// A root-driven beam runs no orch until an adopt makes it self-driven, and `lym beam start` refuses it before that.
// The bring-up of a self-driven beam starts its orch, so only a live run past that point can leave the orch down.
func orchNextStep(deps createDeps, slug string, result createResult) string {
	if result.RootDriven {
		return fmt.Sprintf("; the beam is root-driven and runs no orch of its own: to give it one, run `lym adopt %s` once the run has brought the beam up, then `lym beam start %s`", slug, slug)
	}
	if !result.RunLive || !deps.PairPresent(slug) {
		return ""
	}
	down, err := deps.OrchDown(slug)
	switch {
	case err != nil:
		return fmt.Sprintf("; whether its orch is live could not be read (%v): run `lym beam start %s`, which starts the orch when it is down", err, slug)
	case down:
		return fmt.Sprintf("; its orch is down: run `lym beam start %s` to start it", slug)
	}
	return ""
}

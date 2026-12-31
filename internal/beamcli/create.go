// create.go implements `lym beam create`: it makes a project entry a beam on this machine, claiming an unclaimed root,
// and starts the beam's pawl run as a detached first pass.
// A new beam is root-driven unless the calling verb asks for a self-driven one.
// A step whose result already stands is skipped.

package beamcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// createVerb is the command line of `lym beam create` without its slug.
const createVerb = "lym beam create"

// createDeps holds the seam of every create step.
// Verb is the command line, without its slug, that every refusal names and tells the reader to run again.
// SelfDriven makes the beam self-driven, a root-driven one included; false makes a new beam root-driven.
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
// ResolveAccount resolves afresh the Claude account the slug's orch runs under.
// OrchDown reports whether the slug's pair was brought up as a beam and its orch is not live.
type createDeps struct {
	Verb           string
	SelfDriven     bool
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
func create(deps createDeps, slug, anchor string) (createResult, error) {
	result := createResult{Slug: slug, Worktree: deps.WorktreePath(slug)}
	owners, here, err := judgeCreate(deps, slug)
	if err != nil {
		return result, err
	}
	return result, createSteps(deps, owners, here, slug, anchor, &result)
}

// judgeCreate refuses a create of the entry slug that may not run here, and changes nothing.
// It returns the board's owners and this machine's name as it read them.
func judgeCreate(deps createDeps, slug string) (owners boardengine.Owners, here string, err error) {
	if err := refuseCreateHere(deps, deps.Acting, slug); err != nil {
		return owners, "", err
	}
	if here, err = deps.Machine(); err != nil {
		return owners, "", fmt.Errorf("%s: read this machine's name: %w", deps.Verb, err)
	}
	if owners, err = deps.ReadOwners(); err != nil {
		return owners, here, fmt.Errorf("%s: read the board's owners: %w", deps.Verb, err)
	}
	return owners, here, judgeCreateEntry(deps, owners, here, slug)
}

// refuseCreateHere refuses a create run from any worktree but the beam's parent.
// That parent is the prime, or the parent beam the entry belongs to.
// The refusal names that worktree's path and the same command there.
// When the parent beam's pair is absent on this machine, it names the command that brings the pair first:
// its create, or its adopt when its branch is on origin.
func refuseCreateHere(deps createDeps, acting, slug string) error {
	verb := deps.Verb
	parent, err := deps.ParentBeam(slug)
	if err != nil {
		return fmt.Errorf("%s: read the beam %s belongs to: %w; way forward: fix the cause it names, then run `%s %s` again", verb, slug, err, verb, slug)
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
			return fmt.Errorf("%s: read whether the branch of the parent beam %s is on origin: %w; way forward: fix the cause it names, then run `%s %s` again", verb, parent, err, verb, slug)
		}
		command := createVerb + " " + parent
		if onOrigin {
			command = "lym adopt " + parent
		}
		return fmt.Errorf("%s: %s belongs to the beam %s, whose pair is not on this machine; way forward: run `%s`, then run `%s %s` in %s", verb, slug, parent, command, verb, slug, deps.WorktreePath(parent))
	}
	return fmt.Errorf("%s: %s is created from its parent's worktree, %s, and not from %s; way forward: run `%s %s` in %s", verb, slug, deps.WorktreePath(want), acting, verb, slug, deps.WorktreePath(want))
}

// judgeCreateEntry refuses the entry slug unless it is an open project whose slug its agents can take in their names.
// Its beam must not be another machine's, and its parent must not be owned by another machine.
func judgeCreateEntry(deps createDeps, owners boardengine.Owners, here, slug string) error {
	verb := deps.Verb
	entry, held := owners.Entries[slug]
	switch {
	case !held || (!entry.IsTask && !entry.IsProject):
		return fmt.Errorf("%s: %q is not a project entry, as an absent entry or a note is not; way forward: make one with `lym board upsert` as a project under a slug of its own, then run `%s` on that slug", verb, slug, verb)
	case entry.IsTask:
		return fmt.Errorf("%s: %q is a task, and a beam is made from a project entry; way forward: make a project entry with `lym board upsert` under a slug of its own, then run `%s <that slug>`", verb, slug, verb)
	case entry.Done:
		return fmt.Errorf("%s: the project %q is done and already landed; way forward: make a new project entry with `lym board upsert` under a slug of its own, then run `%s` on it", verb, slug, verb)
	// A beam takes no rename, so the slug is judged before the project becomes one.
	case !entry.Beam && agentname.ValidateSlug(slug) != nil:
		return fmt.Errorf("%s: the slug %q does not match %s, and a beam names its agents by the slug; way forward: rename the project with `lym board rename '{\"slug\":\"%s\",\"to\":\"<new-slug>\"}'` to a slug of %s, then run `%s <new-slug>`", verb, slug, agentname.SlugGrammar, slug, agentname.SlugRule, verb)
	}
	identity, err := identityOrName(deps.Identity, here)
	if err != nil {
		return fmt.Errorf("%s: read this machine's identity: %w", verb, err)
	}
	if entry.Beam && boardengine.OwnedElsewhere(entry.Owner, owners.Registry, identity) {
		return fmt.Errorf("%s: the beam %s is owned by machine %s; way forward: run `%s %s` on %s, or run `lym adopt %s` here to take the beam over and then `%s %s`", verb, slug, entry.Owner, verb, slug, entry.Owner, slug, verb, slug)
	}
	return judgeParentOwner(deps, owners, here, slug)
}

// judgeParentOwner refuses the entry slug when its parent reads as owned by another machine.
// The refusal names the adopt of the parent's subject: the nearest beam above it, else `root`.
func judgeParentOwner(deps createDeps, owners boardengine.Owners, here, slug string) error {
	verb := deps.Verb
	parent, err := deps.ParentOf(slug)
	if err != nil {
		return fmt.Errorf("%s: read the parent of %s: %w", verb, slug, err)
	}
	identity, err := identityOrName(deps.Identity, here)
	if err != nil {
		return fmt.Errorf("%s: read this machine's identity: %w", verb, err)
	}
	above, err := owners.OwnershipOf(parent, identity, deps.ParentOf)
	if err != nil {
		return fmt.Errorf("%s: %w", verb, err)
	}
	if above.Elsewhere {
		return fmt.Errorf("%s: the parent of %s is owned by machine %s, which owns whatever is made under it; way forward: run `lym adopt %s` here to take it over, then `%s %s`", verb, slug, above.Owner, above.Subject, verb, slug)
	}
	return nil
}

// createSteps makes the entry slug a beam and starts its pawl run, and records what it did on result.
// A step is skipped when its result stands, and the run starts last.
// The root is claimed when the board records no root owner.
// The beam flag and the project recipe are recorded, and the beam's VS Code windows get a colour when they have none.
// A new beam is marked root-driven and records no owner, so it reads the owner of the worktree above it.
// A project that is a beam already keeps its mark, and a self-driven one records this machine as its owner.
// With SelfDriven, the beam is self-driven and owned here, whatever mark it had.
// A beam recorded with no colour, or a self-driven one recorded for no owner here, is recorded again.
// A done run whose pair is gone is removed first when it ran the motif recipe,
// since a motif run that wrote the project's decision record leaves a done record under the same slug.
// Any other done run stays.
// Before the run starts, the beam's Claude account is resolved afresh, since the orch is launched on it.
func createSteps(deps createDeps, owners boardengine.Owners, here, slug, anchor string, result *createResult) error {
	verb := deps.Verb
	rerun := "run `" + verb + " " + slug + "` again"

	if owners.Prime == "" {
		write, err := deps.SetOwners(boardengine.OwnerRequest{Machine: here, Prime: true})
		if err != nil {
			return fmt.Errorf("%s: record this machine as the hub's prime owner: %w; way forward: fix the cause it names, then %s", verb, err, rerun)
		}
		if _, lost := write.Lost[boardengine.OwnerWritePrime]; lost {
			if owners, err = deps.ReadOwners(); err != nil {
				return fmt.Errorf("%s: read the board's owners: %w", verb, err)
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
		return fmt.Errorf("%s: read this machine's identity: %w", verb, err)
	}
	entry := owners.Entries[slug]
	result.RootDriven = !deps.SelfDriven && (entry.RootDriven || !entry.Beam)
	recorded := entry.Beam && entry.BeamColor != "" && entry.RootDriven == result.RootDriven &&
		(entry.RootDriven || owners.Registry.ReadsAsHere(entry.Owner, identity))
	if !recorded {
		write, err := deps.SetOwners(boardengine.OwnerRequest{Machine: here, Slugs: []string{slug}, Beam: true, RootDriven: !deps.SelfDriven, SelfDriven: deps.SelfDriven, BeamColor: vscode.PickBeamColor, ParentOf: deps.ParentOf})
		if err != nil {
			return fmt.Errorf("%s: record this machine as the owner of %s with the beam flag: %w; way forward: fix the cause it names, then %s", verb, slug, err, rerun)
		}
		if owner, lost := write.Lost[slug]; lost {
			return fmt.Errorf("%s: another machine recorded %s as the owner of %s while this write was in flight; way forward: run `lym adopt %s` to take the beam over, then `%s %s`", verb, owner, slug, slug, verb, slug)
		}
		result.OwnerRecorded = true
	}

	state, found, err := deps.RunStatus(slug)
	if err != nil {
		return fmt.Errorf("%s: read the pawl run of %s: %w; way forward: fix the cause it names, then %s", verb, slug, err, rerun)
	}
	if found && state == shedengine.StateDone && !deps.PairPresent(slug) {
		cleared, err := deps.ClearMotifRun(slug)
		if err != nil {
			return fmt.Errorf("%s: remove the done motif run of %s: %w; way forward: fix the cause it names, then %s", verb, slug, err, rerun)
		}
		result.MotifRunCleared = cleared
	}
	if found && state != shedengine.StateDone {
		result.RunLive = true
	} else {
		if err := deps.ResolveAccount(slug); err != nil {
			return fmt.Errorf("%s: resolve the Claude account the orch of %s runs under: %w; way forward: fix the cause it names, then %s", verb, slug, err, rerun)
		}
		envelope, err := deps.StartRun(slug, anchor)
		if err != nil {
			return fmt.Errorf("%s: start the pawl run of %s: %w; way forward: fix the cause it names, then %s", verb, slug, err, rerun)
		}
		result.FirstPass = envelope
		if ok, _ := envelope["ok"].(bool); !ok {
			return fmt.Errorf("%s: the first pass of %s did not start: %v; way forward: fix the cause it names, then %s", verb, slug, envelope["error"], rerun)
		}
		result.RunStarted = true
	}
	result.WayForward = followRun(slug) + orchNextStep(deps, slug, *result)
	return nil
}

// followRun names the command that follows the pawl run of slug.
func followRun(slug string) string {
	return fmt.Sprintf("run `lym batten status %s` to follow the run", slug)
}

// orchNextStep returns the clause that names how the beam slug gets its orch, empty when nothing is left to do.
// A root-driven beam runs no orch until an adopt makes it self-driven, and `lym beam start` refuses it before that.
// A self-driven beam can have its orch down only when its run is live and has brought the beam up.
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

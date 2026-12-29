// describe.go implements dobby's description rewrite after a member landing, for a beam whose pull request is recorded:
// the dobby's own beam, and each root-driven beam whose tasks it drives.
// A describer agent's draft replaces the beam's description once it passes as a change description.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentprompt"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// BeamDescribeRole is the agent-name role of the describer agent's strand.
	BeamDescribeRole = "beam-describe"
	// beamDescribeStencilName is the registered name of the describer agent's opening stencil.
	beamDescribeStencilName = "beam-template-describe"
	// noBeamChanges stands in the prompt for the beam's changes when its line holds no commit its parent lacks.
	noBeamChanges = "- none: the beam holds no commit its parent branch lacks"
	// describeStandsWayForward ends each line that reports a rewrite that recorded nothing.
	describeStandsWayForward = "; the recorded description stands, and the next member landing rewrites it again"
)

// BeamDescribeFacts carries what the describer agent's prompt names about the beam.
type BeamDescribeFacts struct {
	// DescriptionPath is the beam's recorded change description, which the agent reads.
	DescriptionPath string
	// Branch is the beam's branch.
	Branch string
	// ParentBranch is the branch the beam lands on.
	ParentBranch string
	// Changes lists the commits on the beam's line that its parent branch lacks, oldest first, one markdown list item each.
	// A member pull request's merge is listed by its number.
	Changes string
}

// BeamDescribeDeps holds the seams of a beam's description rewrite, which the hub wiring sets for a beam's dobby.
// A nil Record leaves the rewrite off.
type BeamDescribeDeps struct {
	// Shuttle starts and stops the describer agent.
	Shuttle AgentShuttle
	// Model is the resolved model the agent runs on.
	Model shuttleengine.ModelChoice
	// Timeout is how long the agent may run.
	Timeout time.Duration
	// Facts reads what the agent's prompt names about the beam.
	Facts func() (BeamDescribeFacts, error)
	// Findings lists what keeps the draft at path from passing as a change description, none when it passes.
	Findings func(path string) ([]string, error)
	// Record writes the draft at path over the beam's change description, commits it and updates the recorded pull request.
	// recorded reports whether the description was recorded;
	// an error with recorded set means a step after the record failed, the pull request update among them.
	// An error with recorded unset leaves the recorded description standing.
	Record func(ctx context.Context, path string) (recorded bool, err error)
}

// DrivenDescribeDeps holds the seams of the description rewrite of one root-driven beam,
// which runs no dobby of its own.
type DrivenDescribeDeps struct {
	// Describe holds the beam's rewrite seams.
	Describe BeamDescribeDeps
	// PullRequestRecorded reads whether the beam's landing record holds a pull request.
	PullRequestRecorded func() (bool, error)
	// DraftDir is the directory the beam's describer agent writes its drafts in.
	DraftDir string
}

// BeamDescribePromptInput carries what the describer stencil's markers are filled from.
type BeamDescribePromptInput struct {
	// Slug is the beam's slug.
	Slug string
	// DraftPath is the one file the agent writes.
	DraftPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
	// Facts are the beam's recorded description, branches and changes.
	Facts BeamDescribeFacts
}

// BeamDescribePrompt composes the describer agent's launch prompt for the engine named engine,
// from in and the describer stencil in stencilsDir as it reads at call time.
// The parent directive names in.Parent, and the edit directive is the one of engine.
// Empty changes are named as a beam with no commit its parent lacks.
func BeamDescribePrompt(stencilsDir, engine string, in BeamDescribePromptInput) (string, error) {
	directive, err := parentdirective.Directive(stencilsDir, in.Parent, false)
	if err != nil {
		return "", err
	}
	changes := in.Facts.Changes
	if strings.TrimSpace(changes) == "" {
		changes = noBeamChanges
	}
	opening := agentprompt.Opening{
		StencilsDir:     stencilsDir,
		Engine:          engine,
		Stencil:         beamDescribeStencilName,
		ParentDirective: directive,
	}
	prompt, err := agentprompt.Compose(opening, map[string]string{
		"slug":             in.Slug,
		"description_path": in.Facts.DescriptionPath,
		"draft_path":       in.DraftPath,
		"beam_branch":      in.Facts.Branch,
		"parent_branch":    in.Facts.ParentBranch,
		"changes":          changes,
	})
	if err != nil {
		return "", fmt.Errorf("dobby: describer prompt: %w", err)
	}
	return prompt, nil
}

// BeamDescribeSpec composes the shuttle spec the describer agent launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// OutputFiles holds draftPath alone.
// ConfigRole is the describer role, which the agent's skills are configured under.
// Segment is the describe segment, since the agent writes a pull request's description.
func BeamDescribeSpec(prompt, draftPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleDescriber,
		OutputFiles:  []string{draftPath},
		ModelChoice:  model,
		Timeout:      timeout,
		Role:         BeamDescribeRole,
		Segment:      segmentcolor.Describe,
	}
}

// drivenDescriber is the describer agent of the driven beam slug, and the shuttle that stops its strand.
type drivenDescriber struct {
	slug    string
	shuttle AgentShuttle
}

// describeTarget is one beam whose description the dobby rewrites: its own, or a root-driven beam whose tasks it drives.
type describeTarget struct {
	slug string
	// own reports whether the beam is the dobby's own, whose record is the state's LandedSinceDescribe and Describe.
	// A driven beam's record is its entry in the state's DrivenDescribes.
	own                 bool
	seams               BeamDescribeDeps
	pullRequestRecorded func() (bool, error)
	draftDir            string
}

// landed returns the member landings of the target's beam that s holds as not yet described.
func (t describeTarget) landed(s State) []string {
	if t.own {
		return s.LandedSinceDescribe
	}
	return s.DrivenDescribes[t.slug].Landed
}

// inFlight returns the describer agent of the target's beam that s holds, nil when none runs.
func (t describeTarget) inFlight(s State) *DescribeState {
	if t.own {
		return s.Describe
	}
	return s.DrivenDescribes[t.slug].Describe
}

// update applies mutate to the record of the target's beam in s: its landings to describe and its agent in flight.
func (t describeTarget) update(s *State, mutate func(landed *[]string, describe **DescribeState)) {
	if t.own {
		mutate(&s.LandedSinceDescribe, &s.Describe)
		return
	}
	record := s.DrivenDescribes[t.slug]
	mutate(&record.Landed, &record.Describe)
	setDrivenDescribe(s, t.slug, record)
}

// setDrivenDescribe records record as the description rewrite of the driven beam slug in s.
// A record with no landing to describe and no agent in flight is removed.
func setDrivenDescribe(s *State, slug string, record DrivenDescribeState) {
	if len(record.Landed) == 0 && record.Describe == nil {
		delete(s.DrivenDescribes, slug)
		return
	}
	if s.DrivenDescribes == nil {
		s.DrivenDescribes = map[string]DrivenDescribeState{}
	}
	s.DrivenDescribes[slug] = record
}

// describes reports whether this dobby rewrites its own beam's description: a beam's dobby whose rewrite seams are set.
func (d *daemon) describes() bool {
	return d.geom.Slug != "" && d.deps.BeamDescribe.Record != nil && d.deps.PullRequestRecorded != nil && d.deps.RunParent != nil
}

// drivenDescribed lists the root-driven beams whose description this dobby rewrites: each one Deps.DrivenBeams lists.
// It lists none unless Deps.DrivenDescribe and Deps.RunParent are set.
// A list that does not read is logged once per episode, and ok is false.
func (d *daemon) drivenDescribed() (beams []string, ok bool) {
	if d.deps.DrivenDescribe == nil || d.deps.DrivenBeams == nil || d.deps.RunParent == nil {
		return nil, true
	}
	beams, err := d.deps.DrivenBeams()
	if err != nil {
		d.drivenDescribeRead.Fail("dobbyengine: the root-driven beams this dobby drives are unreadable; their descriptions wait", "worktree", d.geom.WorktreeName, "error", err)
		return nil, false
	}
	d.drivenDescribeRead.Recover("dobbyengine: the root-driven beams this dobby drives read again", "worktree", d.geom.WorktreeName)
	return beams, true
}

// describeStep rewrites the description of each beam the dobby describes: its own, and each root-driven beam it drives.
// A rewrite covers the member landings not yet described, one at a time per beam,
// and starts only while the beam has a pull request recorded;
// landings counted while none is recorded are dropped, since no pull request carries the text.
// An agent still in flight keeps the dobby out of its idle backoff.
// An unreadable landing record keeps the landings until it reads, and is logged once per episode.
// A spawn that fails tells the nearest live orch why and then drops the landings, so the next member landing tries again.
// A driven beam the dobby no longer drives has its record dropped, and its agent in flight ends at its timeout.
// A driven beam whose seams do not resolve keeps its record, logged once per episode.
// One beam's failure holds no other beam's step; the failures are returned joined.
func (d *daemon) describeStep(ctx context.Context, now time.Time) error {
	targets, err := d.describeTargets()
	if err != nil {
		return err
	}
	var failures []error
	for _, t := range targets {
		failures = append(failures, d.describeBeam(ctx, now, t))
	}
	return errors.Join(failures...)
}

// describeTargets lists the beams describeStep acts on.
// They are the own beam when the dobby describes it, and each driven beam whose record holds a landing or an agent.
func (d *daemon) describeTargets() ([]describeTarget, error) {
	var targets []describeTarget
	if d.describes() {
		targets = append(targets, describeTarget{
			slug: d.geom.Slug, own: true, seams: d.deps.BeamDescribe, pullRequestRecorded: d.deps.PullRequestRecorded, draftDir: d.geom.DescribeDir,
		})
	}
	if d.deps.DrivenDescribe == nil {
		return targets, nil
	}
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil || len(record.DrivenDescribes) == 0 {
		return targets, err
	}
	driven, ok := d.drivenDescribed()
	if !ok {
		return targets, nil
	}
	for _, slug := range slices.Sorted(maps.Keys(record.DrivenDescribes)) {
		if !slices.Contains(driven, slug) {
			d.dropDrivenDescribe(slug)
			continue
		}
		seams, err := d.deps.DrivenDescribe(slug)
		if err != nil {
			d.drivenDescribeSeams.Fail(slug, "dobbyengine: the description rewrite of a root-driven beam does not resolve; its landings wait", "worktree", d.geom.WorktreeName, "beam", slug, "error", err)
			continue
		}
		d.drivenDescribeSeams.Recover(slug, "dobbyengine: the description rewrite of a root-driven beam resolves again", "worktree", d.geom.WorktreeName, "beam", slug)
		targets = append(targets, describeTarget{slug: slug, seams: seams.Describe, pullRequestRecorded: seams.PullRequestRecorded, draftDir: seams.DraftDir})
	}
	return targets, nil
}

// dropDrivenDescribe removes the description rewrite record of the driven beam slug, which the dobby no longer drives.
// A failed write is logged, and the next tick drops it again.
func (d *daemon) dropDrivenDescribe(slug string) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		delete(s.DrivenDescribes, slug)
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the description rewrite of a beam this dobby no longer drives could not be dropped", "worktree", d.geom.WorktreeName, "beam", slug, "error", err)
		return
	}
	logger.Info("dobbyengine: the description rewrite of a beam this dobby no longer drives is dropped", "worktree", d.geom.WorktreeName, "beam", slug)
}

// describeBeam takes the description step of the beam t: it settles its agent in flight, or spawns one over its landings.
func (d *daemon) describeBeam(ctx context.Context, now time.Time, t describeTarget) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	if describe := t.inFlight(current); describe != nil {
		waiting, err := d.settleDescribe(ctx, now, t, *describe)
		d.busy = d.busy || waiting
		return err
	}
	landed := t.landed(current)
	if len(landed) == 0 {
		return nil
	}
	recorded, err := t.pullRequestRecorded()
	if err != nil {
		d.describePullRequest.Fail(t.slug, "dobbyengine: the beam's landing record is unreadable; the description rewrite waits", "worktree", d.geom.WorktreeName, "beam", t.slug, "error", err)
		return nil
	}
	d.describePullRequest.Recover(t.slug, "dobbyengine: the beam's landing record reads again; the description rewrite goes on", "worktree", d.geom.WorktreeName, "beam", t.slug)
	if !recorded {
		return d.endDescribe(t, landed)
	}
	if err := d.spawnDescribe(now, t, landed); err != nil {
		return d.endFailedSpawn(ctx, now, t, landed, err)
	}
	return nil
}

// endFailedSpawn tells the nearest live orch why a spawn for the beam t failed with cause, then drops landings.
// A post that fails keeps the landings, and the next tick tries the spawn again.
func (d *daemon) endFailedSpawn(ctx context.Context, now time.Time, t describeTarget, landings []string, cause error) error {
	line := fmt.Sprintf("%s: the description rewrite after %s did not start: %v%s", t.slug, strings.Join(landings, ", "), cause, describeStandsWayForward)
	if err := d.postLine(ctx, line); err != nil {
		return errors.Join(cause, err)
	}
	if err := d.endDescribe(t, landings); err != nil {
		return errors.Join(cause, err)
	}
	d.logLine(now, "description rewrite did not start: "+oneLine(cause.Error()))
	return nil
}

// postLine sends line to the nearest live orch.
// A nil Notice posts nothing.
func (d *daemon) postLine(ctx context.Context, line string) error {
	if d.deps.Notice == nil {
		return nil
	}
	if err := d.deps.Notice(ctx, line); err != nil {
		return fmt.Errorf("post the description rewrite's line: %w", err)
	}
	return nil
}

// spawnDescribe starts the describer agent of the beam t over landed and records it in the state record.
// A record that cannot be written ends the agent again, so no unrecorded agent is left running.
func (d *daemon) spawnDescribe(now time.Time, t describeTarget, landed []string) error {
	describe := t.seams
	facts, err := describe.Facts()
	if err != nil {
		return fmt.Errorf("read the beam's facts for the describer agent: %w", err)
	}
	orch, err := d.deps.NearestOrch()
	if err != nil {
		return fmt.Errorf("read the nearest live orch: %w", err)
	}
	if err := os.MkdirAll(t.draftDir, 0o755); err != nil {
		return err
	}
	draftPath := filepath.Join(t.draftDir, now.UTC().Format("20060102T150405Z")+".md")
	engine, err := describe.Shuttle.EngineName(describe.Model)
	if err != nil {
		return fmt.Errorf("resolve the describer agent's engine: %w", err)
	}
	prompt, err := BeamDescribePrompt(d.deps.StencilsDir, engine, BeamDescribePromptInput{Slug: t.slug, DraftPath: draftPath, Parent: orch, Facts: facts})
	if err != nil {
		return err
	}
	launch := func() (string, error) {
		guid, err := describe.Shuttle.Start(BeamDescribeSpec(prompt, draftPath, engine, describe.Model, describe.Timeout))
		if err != nil {
			return "", fmt.Errorf("start the describer agent: %w", err)
		}
		return guid, nil
	}
	record := func(guid string) error {
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			t.update(s, func(_ *[]string, inFlight **DescribeState) {
				*inFlight = &DescribeState{StrandGUID: guid, DraftPath: draftPath, Deadline: now.Add(describe.Timeout), Landings: slices.Clone(landed)}
			})
			return nil
		})
		if err == nil && !t.own {
			d.rememberDrivenDescriber(t.slug, guid, t.seams.Shuttle)
		}
		return err
	}
	if err := d.describerLife(t, "").start(launch, record); err != nil {
		return err
	}
	logger.Info("dobbyengine: the describer agent started", "worktree", d.geom.WorktreeName, "beam", t.slug, "landings", len(landed), "draft", draftPath)
	d.logLine(now, fmt.Sprintf("description rewrite started after %s: %s", strings.Join(landed, ", "), draftPath))
	return nil
}

// settleDescribe ends the agent in flight of the beam t once its draft passes or its deadline has passed.
// The deadline moves out by the time the agent waited at usage limits.
// Before it, an agent whose line never reached its session may be ended, and the next tick starts another.
// It reports whether an agent still runs or is to be started again.
// A passing draft is recorded as the beam's change description.
// A record that fails, and a deadline passed with no passing draft, post one line to the nearest live orch naming why.
// A record that committed the description but not the pull request update names `lym beam pr update` as the way forward.
// Either way the agent's landings then leave the landings to describe,
// so the next member landing rewrites the description.
// Once the deadline has passed, a draft that cannot be read counts as no passing draft.
func (d *daemon) settleDescribe(ctx context.Context, now time.Time, t describeTarget, describe DescribeState) (waiting bool, err error) {
	if describe.OwedLine != "" {
		return d.concludeDescribe(ctx, t, describe, describe.OwedLine)
	}
	landings := strings.Join(describe.Landings, ", ")
	findings, written, readErr := d.draftFindings(t, describe.DraftPath)
	if readErr == nil && written && len(findings) == 0 {
		d.stopDescribeStrand(t, describe.StrandGUID)
		recorded, recordErr := t.seams.Record(ctx, describe.DraftPath)
		line := ""
		switch {
		case recordErr == nil:
			d.logLine(now, "description rewritten after "+landings)
		case recorded:
			d.logLine(now, "description recorded, its pull request not updated: "+oneLine(recordErr.Error()))
			line = fmt.Sprintf("%s: the description rewrite after %s: %v; way forward: run `lym beam pr update %s`", t.slug, landings, recordErr, t.slug)
		default:
			d.logLine(now, "description rewrite not recorded: "+oneLine(recordErr.Error()))
			line = fmt.Sprintf("%s: the description rewrite after %s was not recorded: %v%s", t.slug, landings, recordErr, describeStandsWayForward)
		}
		return d.concludeDescribe(ctx, t, describe, line)
	}
	if now.Before(d.describerLife(t, describe.StrandGUID).deadline(describe.Deadline, now)) {
		if readErr != nil {
			return true, fmt.Errorf("check the describer agent's draft: %w", readErr)
		}
		if written {
			return true, nil
		}
		return true, d.restartUndeliveredDescribe(now, t, describe.StrandGUID)
	}
	d.stopDescribeStrand(t, describe.StrandGUID)
	cause := "no draft written"
	switch {
	case readErr != nil:
		cause = "draft unreadable: " + readErr.Error()
	case written:
		cause = "draft findings: " + strings.Join(findings, "; ")
	}
	d.logLine(now, "description rewrite timed out: "+cause)
	return d.concludeDescribe(ctx, t, describe, fmt.Sprintf("%s: the describer agent gave no valid description after %s by its deadline (%s)%s", t.slug, landings, cause, describeStandsWayForward))
}

// restartUndeliveredDescribe ends the agent guid of the beam t when its line never reached its session.
// Its landings stay to be described, so another agent is due for them at once.
func (d *daemon) restartUndeliveredDescribe(now time.Time, t describeTarget, guid string) error {
	agent := d.describerLife(t, guid)
	watch := watchOf(&d.describeLines, t.slug)
	if !agent.lineLost(now, watch) {
		return nil
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		t.update(s, func(_ *[]string, inFlight **DescribeState) { *inFlight = nil })
		return nil
	})
	if err != nil {
		return err
	}
	d.stopDescribeStrand(t, guid)
	agent.noteLineRestart(now, watch)
	return nil
}

// concludeDescribe posts line to the nearest live orch when it is not empty, then ends the agent and drops its landings.
// A post that fails keeps the agent in flight and its landings, with line stored,
// and the next tick posts the stored line without recording the draft again.
func (d *daemon) concludeDescribe(ctx context.Context, t describeTarget, describe DescribeState, line string) (waiting bool, err error) {
	if line != "" && describe.OwedLine == "" {
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			t.update(s, func(_ *[]string, inFlight **DescribeState) {
				if *inFlight != nil {
					(*inFlight).OwedLine = line
				}
			})
			return nil
		})
		if err != nil {
			return true, err
		}
	}
	if line != "" {
		if err := d.postLine(ctx, line); err != nil {
			return true, err
		}
	}
	return false, d.endDescribe(t, describe.Landings)
}

// draftFindings reports whether the draft at path is written and, when it is, what keeps it from passing.
func (d *daemon) draftFindings(t describeTarget, path string) (findings []string, written bool, err error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	findings, err = t.seams.Findings(path)
	return findings, true, err
}

// endDescribe clears the agent in flight of the beam t and drops landings from its landings to describe.
// A landing counted after the agent started stays, so it gets a rewrite of its own.
func (d *daemon) endDescribe(t describeTarget, landings []string) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		t.update(s, func(landed *[]string, inFlight **DescribeState) {
			*inFlight = nil
			*landed = slices.DeleteFunc(*landed, func(slug string) bool { return slices.Contains(landings, slug) })
		})
		return nil
	})
}

// rememberDrivenDescriber keeps in memory the describer agent guid of the driven beam slug.
// The memory outlives the dobby's state record.
func (d *daemon) rememberDrivenDescriber(slug, guid string, shuttle AgentShuttle) {
	if d.drivenDescribers == nil {
		d.drivenDescribers = map[string]drivenDescriber{}
	}
	d.drivenDescribers[guid] = drivenDescriber{slug: slug, shuttle: shuttle}
}

// describerLife returns the life of the describer agent of the beam t on strand guid, which is empty before its start.
func (d *daemon) describerLife(t describeTarget, guid string) agentLife {
	return agentLife{
		d: d, shuttle: t.seams.Shuttle, guid: guid,
		title: "the describer agent", name: "describer agent " + guid + " of " + t.slug, about: []any{"beam", t.slug},
	}
}

// stopDescribeStrand ends the strand of the describer agent of the beam t.
// The dobby forgets a driven beam's describer once it has stopped.
func (d *daemon) stopDescribeStrand(t describeTarget, guid string) {
	if d.describerLife(t, guid).stop() {
		delete(d.drivenDescribers, guid)
	}
}

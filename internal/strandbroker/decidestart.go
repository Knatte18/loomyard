// decidestart.go decides a start: the target worktree, the typed spec or gated kind, and a live run to join.

package strandbroker

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// displayAnchors are the anchors a typed spec's display may name.
var displayAnchors = []render.Anchor{render.AnchorOwnWindow, render.AnchorOverview, render.AnchorHidden}

// decideStart answers a start of a typed spec or of a named gated kind in a worktree in scope.
func (s callerScope) decideStart(req Request) (Action, error) {
	target, err := s.startWorktree(req)
	if err != nil {
		return Action{}, err
	}
	if req.Gated != "" {
		if err := checkGatedRequest(req, target); err != nil {
			return Action{}, err
		}
		if err := s.admitGatedCaller(req, target); err != nil {
			return Action{}, err
		}
	} else if err := s.checkSpecRequest(req, target); err != nil {
		return Action{}, err
	}
	if err := s.requireTenting(); err != nil {
		return Action{}, err
	}
	action := Action{
		Verb: VerbStart, Worktree: target, Starter: s.record.Name, Owner: ownerOf(target),
		Spec: req.Spec, Prompt: req.Prompt, Gated: req.Gated, Attempt: req.Attempt,
		Step: req.Step, Paths: req.Paths, Batch: req.Batch,
		Envelope: req.Envelope, Report: req.Report,
	}
	if req.Gated != "" {
		action.Join = s.liveRunToJoin(req, target)
	}
	return action, nil
}

// startWorktree finds the worktree a start runs in and checks it against the caller's scope:
// the caller's own worktree, and for an orchestrator's loom driver start a worktree it parents.
func (s callerScope) startWorktree(req Request) (Worktree, error) {
	if req.Target == "" || req.Target == s.own.Name {
		return s.own, nil
	}
	target, found := s.worktreeByName(req.Target)
	if !found {
		return Worktree{}, refuse(RuleTarget, fmt.Sprintf("no worktree named %q is part of the hub", req.Target),
			"name a worktree the hub holds")
	}
	if s.orch && req.Gated == KindLoomDriver && s.worktreeInScope(target) {
		return target, nil
	}
	return Worktree{}, s.outOfScope("a start in the worktree " + target.Name)
}

// checkGatedRequest checks that a gated start names one of the closed kinds and carries no spec and no prompt.
// Only a loom-arbiter names stop files, and each lies inside the target worktree.
func checkGatedRequest(req Request, target Worktree) error {
	switch req.Gated {
	case KindWebster, KindLoomStep, KindLoomArbiter, KindLoomDriver, KindFabricMerge, KindWebsterReset:
	default:
		return refuse(RuleGatedKind, fmt.Sprintf("%q is no gated kind", req.Gated),
			fmt.Sprintf("ask for %s, %s, %s, %s, %s or %s",
				KindWebster, KindLoomStep, KindLoomArbiter, KindLoomDriver, KindFabricMerge, KindWebsterReset))
	}
	if req.Spec != nil || req.Prompt != "" {
		return refuse(RuleGatedBody, fmt.Sprintf("a gated %s start carries no spec and no prompt, since the run's own code composes both", req.Gated),
			"name the kind and its target alone")
	}
	for _, file := range []string{req.Envelope, req.Report} {
		if file == "" {
			continue
		}
		if req.Gated != KindLoomArbiter {
			return refuse(RuleGatedBody, fmt.Sprintf("a gated %s start judges no stop, so it carries no envelope and no report", req.Gated),
				"name the kind and its target alone")
		}
		if !insideWorktree(target.Path, file) {
			return refuse(RuleGatedBody, fmt.Sprintf("the stop file %q lies outside the worktree %s", file, target.Path),
				"name the files of a stop of that worktree's run")
		}
	}
	return checkGatedFields(req)
}

// checkGatedFields checks the step, paths and batch of a gated start against what its kind takes.
func checkGatedFields(req Request) error {
	switch req.Gated {
	case KindFabricMerge:
		return checkMergeFields(req)
	case KindWebsterReset:
		if req.Batch <= 0 || req.Step != "" || len(req.Paths) > 0 {
			return refuse(RuleGatedBody, fmt.Sprintf("a gated %s start carries a batch above 0 and no step or paths", req.Gated),
				"name the kind, its target and the batch alone")
		}
	default:
		if req.Step != "" || len(req.Paths) > 0 || req.Batch != 0 {
			return refuse(RuleGatedBody, fmt.Sprintf("a gated %s start carries no step, no paths and no batch", req.Gated),
				"name the kind and its target alone")
		}
	}
	return nil
}

// checkMergeFields checks the step and paths of a fabric-merge start, which carries no batch.
// The paths are the caller's own text, so each must be local to the worktree.
func checkMergeFields(req Request) error {
	wayForward := fmt.Sprintf("name the step %s, %s, %s or %s, with paths inside the worktree for %s alone and no batch",
		MergeStepIn, MergeStepStage, MergeStepContinue, MergeStepAbort, MergeStepStage)
	switch req.Step {
	case MergeStepIn, MergeStepContinue, MergeStepAbort:
		if len(req.Paths) > 0 {
			return refuse(RuleGatedBody, fmt.Sprintf("the merge step %s takes no paths", req.Step), wayForward)
		}
	case MergeStepStage:
		if len(req.Paths) == 0 {
			return refuse(RuleGatedBody, fmt.Sprintf("the merge step %s names no path to stage", req.Step), wayForward)
		}
		for _, path := range req.Paths {
			if !filepath.IsLocal(path) {
				return refuse(RuleGatedBody, fmt.Sprintf("the path %q is not local to the worktree", path), wayForward)
			}
		}
	default:
		return refuse(RuleGatedBody, fmt.Sprintf("%q is no merge step", req.Step), wayForward)
	}
	if req.Batch != 0 {
		return refuse(RuleGatedBody, fmt.Sprintf("a gated %s start carries no batch", req.Gated), wayForward)
	}
	return nil
}

// admitGatedCaller checks that the caller is the session that runs the gated kind in the target worktree.
// It judges the caller by the name of its identity record alone.
// A kind no single session owns admits every caller.
func (s callerScope) admitGatedCaller(req Request, target Worktree) error {
	switch req.Gated {
	case KindFabricMerge:
		if !darnengine.IsMergeTaskWriter(s.name) {
			return refuse(RuleGatedCaller,
				fmt.Sprintf("%s may not run a merge step: only the writer of a merge task runs them", s.record.Name),
				"leave the step to the merge task's writer, or run the merge from a host shell")
		}
	case KindWebsterReset:
		if s.name.Role != websterengine.MerriamStrandRole || s.name.Slug != target.Slug {
			return refuse(RuleGatedCaller,
				fmt.Sprintf("%s may not reset a batch of %s: only its Master strand runs the reset", s.record.Name, target.Name),
				"leave the reset to Master, or run `lym webster reset --to report-head` from a host shell")
		}
	}
	return nil
}

// checkSpecRequest checks an ungated start: its spec, prompt, role, engine and output files.
// Only a session nobody awaits may carry no prompt.
func (s callerScope) checkSpecRequest(req Request, target Worktree) error {
	spec := req.Spec
	if spec == nil || (req.Prompt == "" && !spec.Unawaited) {
		return refuse(RuleRequest, "an ungated start carries a spec and, for an awaited session, a prompt", "send both, or name a gated kind")
	}
	if fields := setRefusedFields(spec); len(fields) > 0 {
		return refuse(RuleSpecField, fmt.Sprintf("the spec sets %s, which only the broker or lym sets", strings.Join(fields, ", ")),
			"leave the field out of the spec")
	}
	if err := agentname.ValidateRole(spec.Role); err != nil {
		return refuse(RuleStartRole, err.Error(), "name a role of "+agentname.RoleRule)
	}
	if spec.Role == agentname.RoleOrch || spec.Role == agentname.RoleDriver {
		return refuse(RuleStartRole, fmt.Sprintf("a typed spec may not start the %s role", spec.Role),
			"start the strand in another role; only a gated loom-driver start makes the driver")
	}
	if spec.DisplayAnchor != "" && !slices.Contains(displayAnchors, render.Anchor(spec.DisplayAnchor)) {
		return refuse(RuleSpecField, fmt.Sprintf("the spec's display anchor %q is not one reed places", spec.DisplayAnchor),
			fmt.Sprintf("name %s, %s or %s, or leave the anchor out", render.AnchorOwnWindow, render.AnchorOverview, render.AnchorHidden))
	}
	if !slices.Contains(s.facts.ProviderEngines, spec.Engine) {
		return refuse(RuleEngine, fmt.Sprintf("engine %q does not start an LLM provider session", spec.Engine),
			fmt.Sprintf("name one of the provider engines: %s", strings.Join(s.facts.ProviderEngines, ", ")))
	}
	for _, file := range spec.OutputFiles {
		if !insideWorktree(target.Path, file) {
			return refuse(RuleOutputFile, fmt.Sprintf("output file %q lies outside the worktree %s", file, target.Path),
				"name output files inside the target worktree")
		}
	}
	return nil
}

// setRefusedFields names the fields of the spec that only the broker or lym sets and that the request set.
func setRefusedFields(spec *Spec) []string {
	var set []string
	for _, field := range []struct {
		name string
		set  bool
	}{
		{"NameOverride", spec.NameOverride != ""},
		{"Parent", spec.Parent != ""},
		{"ResumeSessionID", spec.ResumeSessionID != ""},
		{"ResumeRunDir", spec.ResumeRunDir != ""},
		{"ContextAfterCompaction", spec.ContextAfterCompaction != ""},
		{"TurnHookCommand", spec.TurnHookCommand != ""},
		{"RemoteControlName", spec.RemoteControlName != ""},
		{"AllowRawTmux", spec.AllowRawTmux},
		{"OutsideTenter", spec.OutsideTenter},
		{"AwaitedShellPrefixes", len(spec.AwaitedShellPrefixes) > 0},
		{"Requires", len(spec.Requires) > 0},
	} {
		if field.set {
			set = append(set, field.name)
		}
	}
	return set
}

// insideWorktree reports whether file, absolute or relative to root, names a path inside root.
func insideWorktree(root, file string) bool {
	if file == "" {
		return false
	}
	if !filepath.IsAbs(file) {
		return filepath.IsLocal(file)
	}
	relative, err := filepath.Rel(root, file)
	return err == nil && filepath.IsLocal(relative)
}

// liveRunToJoin answers the id of a live run with no result that matches the gated start's kind and target.
// For a loom-step the attempt must match too, and for a loom-arbiter the stop envelope.
// For a fabric-merge the step and paths must match, and for a webster-reset the batch.
// It answers empty when none matches.
func (s callerScope) liveRunToJoin(req Request, target Worktree) string {
	for _, run := range s.facts.Runs {
		if run.Kind != req.Gated || run.Target != target.Name || !run.RunnerLive || run.Result != nil {
			continue
		}
		if req.Gated == KindLoomStep && run.Attempt != req.Attempt {
			continue
		}
		if req.Gated == KindLoomArbiter && run.Envelope != req.Envelope {
			continue
		}
		if req.Gated == KindFabricMerge && (run.Step != req.Step || !slices.Equal(run.Paths, req.Paths)) {
			continue
		}
		if req.Gated == KindWebsterReset && run.Batch != req.Batch {
			continue
		}
		return run.ID
	}
	return ""
}

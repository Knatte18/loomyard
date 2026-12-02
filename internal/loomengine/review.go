// review.go resolves the review segments' config into the settings the review rounds run with.
// It resolves each segment's reviewer and fixer model-spec lists and pairs them with the review round timeout.
// It returns no seat table, since the review segment has no seat to build.
// Its prompts are the Bouncer's own stencils, composed inside internal/shedadapters at call time.
// The caller threads ReviewSettings' values onto shedrecipe.Env.

package loomengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ReviewSettings holds the review segment's run-wide model and timeout settings.
// They are resolved once from Config and threaded onto shedrecipe.Env for every review-segment row to fall back to.
type ReviewSettings struct {
	// Models holds the resolved shared reviewer and fixer model lists.
	// They are the fallback of every segment whose own key is empty.
	Models burlerengine.RoundModels
	// Discussion, Plan, Code and Split hold each loom review segment's resolved models.
	// A segment uses its own list where loom.yaml sets one, else the shared list in Models.
	// The split perch's fixer falls back to the loom.raddle.model model instead.
	Discussion burlerengine.RoundModels
	Plan       burlerengine.RoundModels
	Code       burlerengine.RoundModels
	Split      burlerengine.RoundModels
	// DiscussionKeys, PlanKeys, CodeKeys and SplitKeys name the config keys each of those segments' models came from.
	DiscussionKeys SegmentKeys
	PlanKeys       SegmentKeys
	CodeKeys       SegmentKeys
	SplitKeys      SegmentKeys
	// Timeout is one review round's shuttle-run deadline, derived from cfg.ReviewTimeoutMin.
	Timeout time.Duration
	// DiscussionAssist, PlanAssist and CodeAssist hold each loom review segment's resolved assistant reviewer lists.
	DiscussionAssist AssistModels
	PlanAssist       AssistModels
	CodeAssist       AssistModels
}

// AssistModels is one review segment's resolved assistant reviewer lists, with the config keys they came from.
// Models holds one model choice per round, the zero choice for an empty entry; Fans holds the fan list.
type AssistModels struct {
	Models   []shuttleengine.ModelChoice
	Fans     lenses.FanList
	ModelKey shuttleengine.ModelKey
	FanKey   string
}

// CapAssistTimeout returns the assistant reviewer's run bound, capped to fit the chair's timeout.
// The uncapped bound is loom.review.assist_reviewer_timeout_min.
// The cap keeps the assistant's launch and its start retries, its run and one await cap inside the chair's timeout.
// The chair's timeout is loom.review.timeout_min, or shuttle.run_timeout_min when that key is 0.
// startAllowance is what shuttle grants a launch and its start retries; awaitCap is the chair's keep-warm cap.
// A zero loom.review.assist_reviewer_timeout_min takes the whole room,
// so a zero bound never reaches a seat, where it would read as the chair's own timeout.
// A capped bound logs one Warn naming both keys.
// A cap that leaves no time returns a zero bound and a non-empty reason naming both keys, and logs a Warn.
func CapAssistTimeout(cfg Config, runTimeout, startAllowance, awaitCap time.Duration) (time.Duration, string) {
	chair := chairTimeout(cfg, runTimeout)
	room := chair - startAllowance - awaitCap
	want := time.Duration(cfg.Review.AssistReviewerTimeoutMin) * time.Minute
	if room <= 0 {
		reason := fmt.Sprintf("%s leaves the assistant no time: the reviewer's timeout of %s (%s) is spent by the assistant's start allowance of %s and one await cap of %s; raise %s", FullKeyName(reviewAssistTimeoutMinKey), chair, FullKeyName(reviewTimeoutMinKey), startAllowance, awaitCap, FullKeyName(reviewTimeoutMinKey))
		logger.Warn("loom: the assistant reviewer gets no time and does not run", "key", FullKeyName(reviewAssistTimeoutMinKey), "chairKey", FullKeyName(reviewTimeoutMinKey), "chair", chair, "startAllowance", startAllowance, "awaitCap", awaitCap)
		return 0, reason
	}
	if want == 0 {
		return room, ""
	}
	if want > room {
		logger.Warn("loom: "+FullKeyName(reviewAssistTimeoutMinKey)+" is capped to end before the reviewer's own timeout", "key", FullKeyName(reviewAssistTimeoutMinKey), "chairKey", FullKeyName(reviewTimeoutMinKey), "value", want, "capped", room)
		return room, ""
	}
	return want, ""
}

// chairTimeout returns a review chair's timeout: loom.review.timeout_min, or runTimeout when that key is 0.
// runTimeout is shuttle.run_timeout_min.
func chairTimeout(cfg Config, runTimeout time.Duration) time.Duration {
	if cfg.Review.TimeoutMin == 0 {
		return runTimeout
	}
	return time.Duration(cfg.Review.TimeoutMin) * time.Minute
}

// ParentConsolidationMargin is the time a review chair keeps after its wait for the parent orch ends.
// The chair uses it to consolidate the round before its own timeout.
const ParentConsolidationMargin = 5 * time.Minute

// parentReviewTimeout returns the key holding perch's uncapped parent-review wait, and that wait.
// Only the discussion and code perches ask the parent, so any other perch is a wiring fault and panics.
func parentReviewTimeout(cfg Config, perch Perch) (string, time.Duration) {
	switch perch {
	case PerchDiscussion:
		return discussionReviewParentTimeoutKey, time.Duration(cfg.Discussion.ReviewParentTimeoutMin) * time.Minute
	case PerchCode:
		return codeReviewParentTimeoutKey, time.Duration(cfg.Code.ReviewParentTimeoutMin) * time.Minute
	}
	panic(fmt.Sprintf("loomengine: the %s perch asks no parent", perch))
}

// CapParentReviewWait returns the time from a parent-review ask of perch's review round to its deadline.
// The wait is capped so the chair keeps room to consolidate before its own timeout.
// The uncapped wait is the perch's own timeout key.
// That is motif.discussion.review_parent_timeout_min or loom.code.review_parent_timeout_min.
// The room is the chair's timeout less startAllowance, one awaitCap and ParentConsolidationMargin.
// The chair's timeout is loom.review.timeout_min, or runTimeout, shuttle.run_timeout_min, when that key is 0.
// startAllowance is what shuttle grants a launch and its start retries; awaitCap is the chair's keep-warm cap.
// A capped wait logs one Warn naming the perch's timeout key and loom.review.timeout_min.
// A room of zero or less returns a zero wait and a non-empty reason naming both keys, and logs a Warn:
// the round then sends no ask.
func CapParentReviewWait(cfg Config, perch Perch, runTimeout, startAllowance, awaitCap time.Duration) (time.Duration, string) {
	key, want := parentReviewTimeout(cfg, perch)
	return capParentWait(FullKeyName(key), want, chairTimeout(cfg, runTimeout), "reviewer", FullKeyName(reviewTimeoutMinKey), startAllowance, awaitCap)
}

// CapParentJudgeWait returns the time from a parent-review ask made for perch's Bouncer judge to its deadline.
// The judge waits for the parent inside its own session, which shuttle bounds by runTimeout, shuttle.run_timeout_min.
// The wait is capped so the judge keeps room to finish before that timeout.
// The uncapped wait is the perch's own timeout key.
// That is motif.discussion.review_parent_timeout_min or loom.code.review_parent_timeout_min.
// The room is runTimeout less startAllowance, one awaitCap and ParentConsolidationMargin.
// A capped wait logs one Warn naming the perch's timeout key and shuttle.run_timeout_min.
// A room of zero or less returns a zero wait and a non-empty reason naming both keys, and logs a Warn:
// the round then sends no ask.
func CapParentJudgeWait(cfg Config, perch Perch, runTimeout, startAllowance, awaitCap time.Duration) (time.Duration, string) {
	key, want := parentReviewTimeout(cfg, perch)
	return capParentWait(FullKeyName(key), want, runTimeout, "judge", shuttleRunTimeoutName(), startAllowance, awaitCap)
}

// capParentWait returns want, the wait the key names, capped to the room a session bound by timeout leaves.
// session names that session, and timeoutKey the key holding its timeout, in the Warn and the reason.
// A room of zero or less returns a zero wait and a reason.
func capParentWait(key string, want, timeout time.Duration, session, timeoutKey string, startAllowance, awaitCap time.Duration) (time.Duration, string) {
	room := timeout - startAllowance - awaitCap - ParentConsolidationMargin
	if room <= 0 {
		reason := fmt.Sprintf("%s leaves the parent no time: the %s's timeout of %s (%s) is spent by its start allowance of %s, one await cap of %s and the consolidation margin of %s; raise %s", key, session, timeout, timeoutKey, startAllowance, awaitCap, ParentConsolidationMargin, timeoutKey)
		logger.Warn("loom: the parent review gets no time and no ask is sent; raise "+timeoutKey, "key", key, "chairKey", timeoutKey, "chair", timeout, "startAllowance", startAllowance, "awaitCap", awaitCap, "margin", ParentConsolidationMargin)
		return 0, reason
	}
	if want > room {
		logger.Warn("loom: the parent-review wait is capped to leave the "+session+" room to finish before its own timeout", "key", key, "chairKey", timeoutKey, "value", want, "capped", room)
		return room, ""
	}
	return want, ""
}

// SegmentKeys names the config keys one review segment's reviewer and fixer model lists came from.
// Each key is the segment's own key when it is set, else loom.yaml's shared key.
type SegmentKeys struct {
	Review shuttleengine.ModelKey
	Fix    shuttleengine.ModelKey
}

// segmentModelSource is one review segment's own reviewer and fixer model lists with the config keys holding them.
type segmentModelSource struct {
	reviewKey, fixKey shuttleengine.ModelKey
	review, fix       burlerengine.ModelSpecList
}

// loomSegmentModelSource returns the model lists of the review segment named segment.
// They are held by reviewer_model and fixer_model of the segment's area.
// The plan segment's keys live in jacquard.yaml and the discussion segment's in motif.yaml.
// Every other segment's keys live in loom.yaml.
func loomSegmentModelSource(segment string, review, fix burlerengine.ModelSpecList) segmentModelSource {
	module := segmentModule(segment)
	return segmentModelSource{
		reviewKey: shuttleengine.ModelKey{Module: module, Key: segmentKey(segment, leafReviewerModel)},
		fixKey:    shuttleengine.ModelKey{Module: module, Key: segmentKey(segment, leafFixerModel)},
		review:    review,
		fix:       fix,
	}
}

// segmentModule returns the config module that holds the keys of the review segment named segment.
func segmentModule(segment string) string {
	switch Perch(segment) {
	case PerchPlan:
		return JacquardModule
	case PerchDiscussion:
		return MotifModule
	}
	return loomModule
}

// sharedSegmentKeys names loom.yaml's shared reviewer and fixer model keys.
var sharedSegmentKeys = SegmentKeys{
	Review: shuttleengine.ModelKey{Module: loomModule, Key: reviewReviewerModelKey},
	Fix:    shuttleengine.ModelKey{Module: loomModule, Key: reviewFixerModelKey},
}

// BouncerModels is one review segment's resolved seed and judge pair.
// Each is an already-resolved engine, model, effort and version.
type BouncerModels struct {
	Seed  shuttleengine.ModelChoice
	Judge shuttleengine.ModelChoice
}

// JudgeSettings holds each review segment's resolved Bouncer models.
// They are resolved once from Config and threaded onto shedrecipe.Env for each Bouncer row.
// It carries no timeout, since the Bouncer config carries none.
type JudgeSettings struct {
	Discussion BouncerModels
	Plan       BouncerModels
	Code       BouncerModels
	Split      BouncerModels
}

// ResolveJudge resolves each review segment's judge and seed models from cfg.
// The caller threads the returned JudgeSettings onto shedrecipe.Env.
// A segment's judge is its own judge key when non-empty, else loom.review.judge.
// A segment's seed is the first non-empty of its own seed key, loom.review.seed and the segment's resolved judge.
// The split perch has no seed key of its own.
// An error names the key the failing value came from.
func ResolveJudge(cfg Config, reg modelspec.Registry) (JudgeSettings, error) {
	discussion, err := resolveSegmentBouncerModels(areaDiscussion, cfg.Discussion.Judge, cfg.Discussion.Seed, cfg, reg)
	if err != nil {
		return JudgeSettings{}, err
	}
	plan, err := resolveSegmentBouncerModels(areaPlan, cfg.Plan.Judge, cfg.Plan.Seed, cfg, reg)
	if err != nil {
		return JudgeSettings{}, err
	}
	code, err := resolveSegmentBouncerModels(areaCode, cfg.Code.Judge, cfg.Code.Seed, cfg, reg)
	if err != nil {
		return JudgeSettings{}, err
	}
	split, err := resolveSegmentBouncerModels(string(PerchSplit), cfg.Split.Judge, "", cfg, reg)
	if err != nil {
		return JudgeSettings{}, err
	}
	return JudgeSettings{Discussion: discussion, Plan: plan, Code: code, Split: split}, nil
}

// resolveSegmentBouncerModels resolves one segment's judge and seed models.
// The judge falls back to the shared judge key when the segment's is empty.
// The seed falls back to the segment's resolved judge when neither the segment's seed nor the shared seed is set.
// segment is the area of the per-segment key names in an error.
func resolveSegmentBouncerModels(segment, segmentJudge, segmentSeed string, cfg Config, reg modelspec.Registry) (BouncerModels, error) {
	judgeKey, judgeRaw := reviewJudgeKey, cfg.Review.Judge
	if segmentJudge != "" {
		judgeKey, judgeRaw = segmentKey(segment, leafJudge), segmentJudge
	}
	seedKey, seedRaw := judgeKey, judgeRaw
	switch {
	case segmentSeed != "":
		seedKey, seedRaw = segmentKey(segment, leafSeed), segmentSeed
	case cfg.Review.Seed != "":
		seedKey, seedRaw = reviewSeedKey, cfg.Review.Seed
	}

	judge, err := resolveKeyedModelChoice(FullKeyName(judgeKey), judgeRaw, reg)
	if err != nil {
		return BouncerModels{}, err
	}
	seed, err := resolveKeyedModelChoice(FullKeyName(seedKey), seedRaw, reg)
	if err != nil {
		return BouncerModels{}, err
	}
	return BouncerModels{Seed: seed, Judge: judge}, nil
}

// resolveKeyedModelChoice parses and resolves one model-spec through reg, naming key in an error.
func resolveKeyedModelChoice(key, raw string, reg modelspec.Registry) (shuttleengine.ModelChoice, error) {
	spec, err := modelspec.Parse(raw)
	if err != nil {
		return shuttleengine.ModelChoice{}, fmt.Errorf("loom: ResolveJudge: %s role model-spec: %w", key, err)
	}
	resolved, err := reg.Resolve(spec)
	if err != nil {
		return shuttleengine.ModelChoice{}, fmt.Errorf("loom: ResolveJudge: %s role model-spec: %w", key, err)
	}
	return shuttleengine.NewModelChoice(resolved), nil
}

// splitFixerFallbackKey is the loom.yaml key whose model an empty loom.split.fixer_model takes: the raddle agent's.
const splitFixerFallbackKey = raddleModelKey

// ResolveReview resolves every entry of the shared reviewer and fixer model-spec lists through reg.
// It also resolves the list each loom segment sets, and pairs the result with the review round timeout.
// The split perch's fixer list, when unset, is the loom.raddle.model model while that key is set.
// It returns the ReviewSettings the caller threads onto shedrecipe.Env.
// Every entry is resolved at run start, so a bad later-round entry fails before round 1.
func ResolveReview(cfg Config, reg modelspec.Registry) (ReviewSettings, error) {
	review, err := resolveModelChoices(sharedSegmentKeys.Review, cfg.Review.ReviewerModel, reg)
	if err != nil {
		return ReviewSettings{}, err
	}
	fix, err := resolveModelChoices(sharedSegmentKeys.Fix, cfg.Review.FixerModel, reg)
	if err != nil {
		return ReviewSettings{}, err
	}

	settings := ReviewSettings{
		Models:  burlerengine.RoundModels{Review: review, Fix: fix},
		Timeout: time.Duration(cfg.Review.TimeoutMin) * time.Minute,
	}
	split := loomSegmentModelSource(string(PerchSplit), cfg.Split.ReviewerModel, cfg.Split.FixerModel)
	if split.fix.Unset() && cfg.Raddle.Model != "" {
		split.fixKey = shuttleengine.ModelKey{Module: loomModule, Key: splitFixerFallbackKey}
		split.fix = burlerengine.ModelSpecList{cfg.Raddle.Model}
	}
	for _, segment := range []struct {
		source segmentModelSource
		models *burlerengine.RoundModels
		keys   *SegmentKeys
	}{
		{loomSegmentModelSource(areaDiscussion, cfg.Discussion.ReviewerModel, cfg.Discussion.FixerModel), &settings.Discussion, &settings.DiscussionKeys},
		{loomSegmentModelSource(areaPlan, cfg.Plan.ReviewerModel, cfg.Plan.FixerModel), &settings.Plan, &settings.PlanKeys},
		{loomSegmentModelSource(areaCode, cfg.Code.ReviewerModel, cfg.Code.FixerModel), &settings.Code, &settings.CodeKeys},
		{split, &settings.Split, &settings.SplitKeys},
	} {
		*segment.models, *segment.keys, err = resolveSegmentModels(segment.source, settings.Models, reg)
		if err != nil {
			return ReviewSettings{}, err
		}
	}
	for _, assist := range []struct {
		segment string
		models  burlerengine.ModelSpecList
		fans    lenses.FanList
		into    *AssistModels
	}{
		{areaDiscussion, cfg.Discussion.AssistReviewerModel, cfg.Discussion.AssistReviewerFan, &settings.DiscussionAssist},
		{areaPlan, cfg.Plan.AssistReviewerModel, cfg.Plan.AssistReviewerFan, &settings.PlanAssist},
		{areaCode, cfg.Code.AssistReviewerModel, cfg.Code.AssistReviewerFan, &settings.CodeAssist},
	} {
		*assist.into, err = resolveAssistModels(assist.segment, assist.models, assist.fans, reg)
		if err != nil {
			return ReviewSettings{}, err
		}
	}
	return settings, nil
}

// resolveAssistModels resolves one segment's assistant model list through reg.
// It pairs the resolved choices with the segment's assistant fan list and the keys both came from.
// An empty entry resolves to the zero choice, which runs no assistant that round.
func resolveAssistModels(segment string, models burlerengine.ModelSpecList, fans lenses.FanList, reg modelspec.Registry) (AssistModels, error) {
	key := shuttleengine.ModelKey{Module: segmentModule(segment), Key: segmentKey(segment, leafAssistReviewerModel)}
	choices := make([]shuttleengine.ModelChoice, 0, len(models))
	for i, raw := range models {
		if raw == "" {
			choices = append(choices, shuttleengine.ModelChoice{})
			continue
		}
		choice, err := resolveModelEntry(key, i, raw, reg)
		if err != nil {
			return AssistModels{}, err
		}
		choices = append(choices, choice)
	}
	return AssistModels{Models: choices, Fans: fans, ModelKey: key, FanKey: FullKeyName(segmentKey(segment, leafAssistReviewerFan))}, nil
}

// resolveSegmentModels resolves one review segment's reviewer and fixer lists.
// It returns them with the keys they came from.
// Each list falls back independently to shared when its key is unset.
func resolveSegmentModels(source segmentModelSource, shared burlerengine.RoundModels, reg modelspec.Registry) (burlerengine.RoundModels, SegmentKeys, error) {
	models, keys := shared, sharedSegmentKeys
	if !source.review.Unset() {
		review, err := resolveModelChoices(source.reviewKey, source.review, reg)
		if err != nil {
			return burlerengine.RoundModels{}, SegmentKeys{}, err
		}
		models.Review, keys.Review = review, source.reviewKey
	}
	if !source.fix.Unset() {
		fix, err := resolveModelChoices(source.fixKey, source.fix, reg)
		if err != nil {
			return burlerengine.RoundModels{}, SegmentKeys{}, err
		}
		models.Fix, keys.Fix = fix, source.fixKey
	}
	return models, keys, nil
}

// resolveModelChoices parses and resolves each entry of specs, naming key, its file and the 1-based entry index in an error.
func resolveModelChoices(key shuttleengine.ModelKey, specs burlerengine.ModelSpecList, reg modelspec.Registry) ([]shuttleengine.ModelChoice, error) {
	choices := make([]shuttleengine.ModelChoice, 0, len(specs))
	for i, raw := range specs {
		choice, err := resolveModelEntry(key, i, raw, reg)
		if err != nil {
			return nil, err
		}
		choices = append(choices, choice)
	}
	return choices, nil
}

// resolveModelEntry parses and resolves the entry raw at the 0-based index of key's list.
// Its error names key, its file and the 1-based entry index.
func resolveModelEntry(key shuttleengine.ModelKey, index int, raw string, reg modelspec.Registry) (shuttleengine.ModelChoice, error) {
	spec, err := modelspec.Parse(raw)
	if err != nil {
		return shuttleengine.ModelChoice{}, fmt.Errorf("loom: ResolveReview: %s entry %d: %w; set that entry in %s.yaml to a model-spec the registry defines", configengine.KeyName(key.Module, key.Key), index+1, err, key.Module)
	}
	resolved, err := reg.Resolve(spec)
	if err != nil {
		return shuttleengine.ModelChoice{}, fmt.Errorf("loom: ResolveReview: %s entry %d: %w; set that entry in %s.yaml to a model-spec the registry defines", configengine.KeyName(key.Module, key.Key), index+1, err, key.Module)
	}
	return shuttleengine.NewModelChoice(resolved), nil
}

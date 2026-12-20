// review_test.go holds the tier0 table of the model, timeout and parent-wait resolvers.

package loomengine

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestResolveModelsAndTimeouts verifies what each resolver returns for its config rows, or how it refuses them.
// A row whose resolver gives a no-room reason carries it as the error.
func TestResolveModelsAndTimeouts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reg := modelspec.Registry{
		"alpha":  {Engine: "claude", Model: "alpha-model"},
		"beta":   {Engine: "other", Model: "beta-model"},
		"luna":   {Engine: "codex", Model: "luna-model"},
		"opus":   {Engine: "claude", Model: "opus-model"},
		"sonnet": {Engine: "claude", Model: "sonnet-model"},
		"haiku":  {Engine: "claude", Model: "haiku-model"},
	}
	choice := func(engine, model, effort string) shuttleengine.ModelChoice {
		return shuttleengine.ModelChoice{Engine: engine, Model: model, Effort: effort}
	}
	loomKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "loom", Key: key} }
	motifKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "motif", Key: key} }
	tapestryKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "arras", Key: key} }

	driver := func(spec string) func() (any, error) {
		return func() (any, error) { return ResolveDriver(Config{Driver: spec}, reg) }
	}
	review := func(cfg Config) func() (any, error) {
		return func() (any, error) { return ResolveReview(cfg, reg) }
	}
	assists := func(cfg Config) func() (any, error) {
		return func() (any, error) {
			settings, err := ResolveReview(cfg, reg)
			return map[string]AssistModels{"Discussion": settings.DiscussionAssist, "Plan": settings.PlanAssist, "Code": settings.CodeAssist}, err
		}
	}
	judges := func(cfg Config) func() (any, error) {
		return func() (any, error) { return ResolveJudge(cfg, reg) }
	}

	// Discussion sets only its fixer list, Plan only its reviewer list, and Code leaves both unset.
	// Code's unset lists hold one empty entry, as the template loads.
	segmented := Config{
		Review: ReviewConfig{
			ReviewerModel: burlerengine.ModelSpecList{"alpha[effort=high]", "beta[medium]"},
			FixerModel:    burlerengine.ModelSpecList{"alpha[effort=low]"},
			TimeoutMin:    240,
		},
		Discussion: DiscussionConfig{FixerModel: burlerengine.ModelSpecList{"beta[effort=high]"}},
		Plan:       PlanConfig{ReviewerModel: burlerengine.ModelSpecList{"beta[effort=low]", "alpha[effort=high]"}},
		Code:       CodeConfig{ReviewerModel: burlerengine.ModelSpecList{""}, FixerModel: burlerengine.ModelSpecList{""}},
	}
	fanned := segmented
	fanned.Discussion.ReviewerFan = lenses.FanList{"standard"}
	fanned.Plan.ReviewerFan = lenses.FanList{"", "full"}
	fanned.Discussion.FixerFan = lenses.FanList{"fix-discussion"}
	fanned.Code.ReviewerFan = lenses.FanList{"review-code"}
	fanned.Code.FixerFan = lenses.FanList{"fix-code"}

	shared := burlerengine.RoundModels{
		Review: []shuttleengine.ModelChoice{choice("claude", "alpha-model", "high"), choice("other", "beta-model", "medium")},
		Fix:    []shuttleengine.ModelChoice{choice("claude", "alpha-model", "low")},
	}
	noAssist := func(key shuttleengine.ModelKey, fanKey string) AssistModels {
		return AssistModels{Models: []shuttleengine.ModelChoice{}, ModelKey: key, FanKey: fanKey}
	}
	segmentedWant := ReviewSettings{
		Models:           shared,
		Discussion:       burlerengine.RoundModels{Review: shared.Review, Fix: []shuttleengine.ModelChoice{choice("other", "beta-model", "high")}},
		Plan:             burlerengine.RoundModels{Review: []shuttleengine.ModelChoice{choice("other", "beta-model", "low"), choice("claude", "alpha-model", "high")}, Fix: shared.Fix},
		Code:             shared,
		DiscussionKeys:   SegmentKeys{Review: loomKey("review.reviewer_model"), Fix: motifKey("discussion.fixer_model")},
		PlanKeys:         SegmentKeys{Review: tapestryKey("plan.reviewer_model"), Fix: loomKey("review.fixer_model")},
		CodeKeys:         SegmentKeys{Review: loomKey("review.reviewer_model"), Fix: loomKey("review.fixer_model")},
		Timeout:          240 * time.Minute,
		DiscussionAssist: noAssist(motifKey("discussion.assist_reviewer_model"), "motif.discussion.assist_reviewer_fan"),
		PlanAssist:       noAssist(tapestryKey("plan.assist_reviewer_model"), "arras.plan.assist_reviewer_fan"),
		CodeAssist:       noAssist(loomKey("code.assist_reviewer_model"), "loom.code.assist_reviewer_fan"),
	}

	luna, zero := choice("codex", "luna-model", ""), shuttleengine.ModelChoice{}
	emptyAssist := func(key shuttleengine.ModelKey, fanKey string) AssistModels {
		return AssistModels{Models: []shuttleengine.ModelChoice{zero}, ModelKey: key, FanKey: fanKey}
	}

	sonnet, haiku := choice("claude", "sonnet-model", "medium"), choice("claude", "haiku-model", "")
	opus := choice("claude", "opus-model", "")
	pair := func(seed, judge shuttleengine.ModelChoice) BouncerModels {
		return BouncerModels{Seed: seed, Judge: judge}
	}
	allSegments := func(models BouncerModels) JudgeSettings {
		return JudgeSettings{Discussion: models, Plan: models, Code: models}
	}
	judge := func(seed string, discussion DiscussionConfig, plan PlanConfig, code CodeConfig) func() (any, error) {
		return judges(Config{Review: ReviewConfig{Judge: "sonnet[medium]", Seed: seed}, Discussion: discussion, Plan: plan, Code: code})
	}

	assistCap := func(cfg Config, runTimeout, startAllowance, awaitCap time.Duration) func() (any, error) {
		return func() (any, error) {
			got, reason := CapAssistTimeout(cfg, runTimeout, startAllowance, awaitCap)
			return got, reasonError(reason)
		}
	}
	assistCfg := func(reviewMin, assistMin int) Config {
		return Config{Review: ReviewConfig{TimeoutMin: reviewMin, AssistReviewerTimeoutMin: assistMin}}
	}
	assistKeys := []string{"review.assist_reviewer_timeout_min", "review.timeout_min"}

	reviewWait := func(perch Perch, cfg Config, runTimeout, startAllowance, awaitCap time.Duration) func() (any, error) {
		return func() (any, error) {
			got, reason := CapParentReviewWait(cfg, perch, runTimeout, startAllowance, awaitCap)
			return got, reasonError(reason)
		}
	}
	waits := func(reviewMin, discussionMin, codeMin int) Config {
		return Config{
			Review:     ReviewConfig{TimeoutMin: reviewMin},
			Discussion: DiscussionConfig{ReviewParentTimeoutMin: discussionMin},
			Code:       CodeConfig{ReviewParentTimeoutMin: codeMin},
		}
	}
	noRoom := func(key string) []string {
		return []string{key, "loom.review.timeout_min", "raise loom.review.timeout_min"}
	}
	discussionNoRoom := noRoom("motif.discussion.review_parent_timeout_min")

	judgeWait := func(runTimeout time.Duration) func() (any, error) {
		return func() (any, error) {
			cfg := Config{Review: ReviewConfig{TimeoutMin: 240}, Code: CodeConfig{ReviewParentTimeoutMin: 30}}
			got, reason := CapParentJudgeWait(cfg, PerchCode, runTimeout, time.Minute, time.Minute)
			return got, reasonError(reason)
		}
	}

	const minute = time.Minute
	tests := []struct {
		name    string
		resolve func() (any, error)
		// want is nil for a refusal that returns no value worth comparing.
		want    any
		wantErr []string
	}{
		{name: "ResolveDriver resolves alias, effort and version", resolve: driver("alpha[effort=high,v=1]"), want: shuttleengine.ModelChoice{Engine: "claude", Model: "alpha-model", Effort: "high", Version: "1"}},
		{name: "ResolveDriver takes an empty driver as the zero choice", resolve: driver(""), want: zero},
		{name: "ResolveDriver refuses an unknown alias", resolve: driver("not-a-real-alias"), wantErr: []string{"driver", "not-a-real-alias"}},
		{name: "ResolveDriver refuses a malformed spec", resolve: driver("alpha[effort"), wantErr: []string{"driver"}},

		{name: "ResolveReview falls each segment list back on its own, with keys and timeout", resolve: review(segmented), want: segmentedWant},
		{name: "ResolveReview changes no model for a set fan key", resolve: review(fanned), want: segmentedWant},
		{
			name: "ResolveReview gives the zero assistant choice for the default empty entry",
			resolve: assists(Config{
				Discussion: DiscussionConfig{AssistReviewerModel: burlerengine.ModelSpecList{""}},
				Plan:       PlanConfig{AssistReviewerModel: burlerengine.ModelSpecList{""}},
				Code:       CodeConfig{AssistReviewerModel: burlerengine.ModelSpecList{""}},
			}),
			want: map[string]AssistModels{
				"Discussion": emptyAssist(motifKey("discussion.assist_reviewer_model"), "motif.discussion.assist_reviewer_fan"),
				"Plan":       emptyAssist(tapestryKey("plan.assist_reviewer_model"), "arras.plan.assist_reviewer_fan"),
				"Code":       emptyAssist(loomKey("code.assist_reviewer_model"), "loom.code.assist_reviewer_fan"),
			},
		},
		{
			name: "ResolveReview resolves assistant lists round by round with their keys and fans",
			resolve: assists(Config{
				Discussion: DiscussionConfig{AssistReviewerModel: burlerengine.ModelSpecList{"luna", ""}, AssistReviewerFan: lenses.FanList{"review-discussion", ""}},
				Plan:       PlanConfig{AssistReviewerModel: burlerengine.ModelSpecList{"", "luna"}},
				Code:       CodeConfig{AssistReviewerModel: burlerengine.ModelSpecList{"luna"}},
			}),
			want: map[string]AssistModels{
				"Discussion": {Models: []shuttleengine.ModelChoice{luna, zero}, Fans: lenses.FanList{"review-discussion", ""}, ModelKey: motifKey("discussion.assist_reviewer_model"), FanKey: "motif.discussion.assist_reviewer_fan"},
				"Plan":       {Models: []shuttleengine.ModelChoice{zero, luna}, ModelKey: tapestryKey("plan.assist_reviewer_model"), FanKey: "arras.plan.assist_reviewer_fan"},
				"Code":       {Models: []shuttleengine.ModelChoice{luna}, ModelKey: loomKey("code.assist_reviewer_model"), FanKey: "loom.code.assist_reviewer_fan"},
			},
		},
		{name: "ResolveReview refuses a malformed assistant entry", resolve: review(Config{Discussion: DiscussionConfig{AssistReviewerModel: burlerengine.ModelSpecList{"luna", "opus[effort"}}}), wantErr: []string{"motif.discussion.assist_reviewer_model entry 2", "in motif.yaml"}},
		{name: "ResolveReview refuses an unknown assistant alias", resolve: review(Config{Plan: PlanConfig{AssistReviewerModel: burlerengine.ModelSpecList{"ghost"}}}), wantErr: []string{"arras.plan.assist_reviewer_model entry 1", "in arras.yaml"}},
		{name: "ResolveReview refuses a malformed reviewer_model", resolve: review(Config{Review: ReviewConfig{ReviewerModel: burlerengine.ModelSpecList{"opus[effort"}}}), wantErr: []string{"review.reviewer_model"}},
		{name: "ResolveReview refuses a malformed later reviewer_model entry", resolve: review(Config{Review: ReviewConfig{ReviewerModel: burlerengine.ModelSpecList{"sonnet[medium]", "opus[effort"}}}), wantErr: []string{"review.reviewer_model", "entry 2", "in loom.yaml", "a model-spec the registry defines"}},
		{name: "ResolveReview refuses a malformed fixer_model entry", resolve: review(Config{Review: ReviewConfig{FixerModel: burlerengine.ModelSpecList{"opus[medium]", "opus[effort"}}}), wantErr: []string{"review.fixer_model", "entry 2", "a model-spec the registry defines"}},
		{name: "ResolveReview refuses an unknown code.fixer_model alias", resolve: review(Config{Code: CodeConfig{FixerModel: burlerengine.ModelSpecList{"ghost"}}}), wantErr: []string{"code.fixer_model", "entry 1", "in loom.yaml"}},

		{name: "ResolveJudge takes the judge for every pass with all keys empty", resolve: judge("", DiscussionConfig{}, PlanConfig{}, CodeConfig{}), want: allSegments(pair(sonnet, sonnet))},
		{name: "ResolveJudge moves every seed with the shared seed", resolve: judge("haiku", DiscussionConfig{}, PlanConfig{}, CodeConfig{}), want: allSegments(pair(haiku, sonnet))},
		{name: "ResolveJudge moves plan's judge and seed with plan.judge alone", resolve: judge("", DiscussionConfig{}, PlanConfig{Judge: "opus"}, CodeConfig{}), want: JudgeSettings{Discussion: pair(sonnet, sonnet), Plan: pair(opus, opus), Code: pair(sonnet, sonnet)}},
		{name: "ResolveJudge keeps the shared seed off plan.judge", resolve: judge("haiku", DiscussionConfig{}, PlanConfig{Judge: "opus"}, CodeConfig{}), want: JudgeSettings{Discussion: pair(haiku, sonnet), Plan: pair(haiku, opus), Code: pair(haiku, sonnet)}},
		{name: "ResolveJudge keeps plan.seed off plan.judge", resolve: judge("", DiscussionConfig{}, PlanConfig{Judge: "opus", Seed: "haiku"}, CodeConfig{}), want: JudgeSettings{Discussion: pair(sonnet, sonnet), Plan: pair(haiku, opus), Code: pair(sonnet, sonnet)}},
		{name: "ResolveJudge moves only code's seed with code.seed", resolve: judge("", DiscussionConfig{}, PlanConfig{}, CodeConfig{Seed: "haiku"}), want: JudgeSettings{Discussion: pair(sonnet, sonnet), Plan: pair(sonnet, sonnet), Code: pair(haiku, sonnet)}},
		{name: "ResolveJudge lets plan.seed beat the shared seed for plan alone", resolve: judge("haiku", DiscussionConfig{}, PlanConfig{Seed: "opus"}, CodeConfig{}), want: JudgeSettings{Discussion: pair(haiku, sonnet), Plan: pair(opus, sonnet), Code: pair(haiku, sonnet)}},
		{name: "ResolveJudge moves discussion and code with their own judges", resolve: judge("", DiscussionConfig{Judge: "opus"}, PlanConfig{}, CodeConfig{Judge: "haiku"}), want: JudgeSettings{Discussion: pair(opus, opus), Plan: pair(sonnet, sonnet), Code: pair(haiku, haiku)}},
		{name: "ResolveJudge carries each alias's engine", resolve: judges(Config{Review: ReviewConfig{Judge: "alpha"}, Plan: PlanConfig{Seed: "beta"}}), want: JudgeSettings{
			Discussion: pair(choice("claude", "alpha-model", ""), choice("claude", "alpha-model", "")),
			Plan:       pair(choice("other", "beta-model", ""), choice("claude", "alpha-model", "")),
			Code:       pair(choice("claude", "alpha-model", ""), choice("claude", "alpha-model", "")),
		}},
		{name: "ResolveJudge refuses a malformed judge", resolve: judges(Config{Review: ReviewConfig{Judge: "sonnet[medium"}}), wantErr: []string{"review.judge"}},
		{name: "ResolveJudge refuses a malformed seed", resolve: judge("haiku[medium", DiscussionConfig{}, PlanConfig{}, CodeConfig{}), wantErr: []string{"review.seed"}},
		{name: "ResolveJudge refuses a malformed discussion.judge", resolve: judge("", DiscussionConfig{Judge: "opus[medium"}, PlanConfig{}, CodeConfig{}), wantErr: []string{"discussion.judge"}},
		{name: "ResolveJudge refuses a malformed plan.judge", resolve: judge("", DiscussionConfig{}, PlanConfig{Judge: "opus[medium"}, CodeConfig{}), wantErr: []string{"plan.judge"}},
		{name: "ResolveJudge refuses a malformed code.judge", resolve: judge("", DiscussionConfig{}, PlanConfig{}, CodeConfig{Judge: "opus[medium"}), wantErr: []string{"code.judge"}},
		{name: "ResolveJudge refuses a malformed discussion.seed", resolve: judge("", DiscussionConfig{Seed: "opus[medium"}, PlanConfig{}, CodeConfig{}), wantErr: []string{"discussion.seed"}},
		{name: "ResolveJudge refuses a malformed plan.seed", resolve: judge("", DiscussionConfig{}, PlanConfig{Seed: "opus[medium"}, CodeConfig{}), wantErr: []string{"plan.seed"}},
		{name: "ResolveJudge refuses a malformed code.seed", resolve: judge("", DiscussionConfig{}, PlanConfig{}, CodeConfig{Seed: "opus[medium"}), wantErr: []string{"code.seed"}},

		{name: "CapAssistTimeout keeps a bound that fits", resolve: assistCap(assistCfg(240, 60), 30*minute, 3*minute, 5*minute), want: 60 * minute},
		{name: "CapAssistTimeout keeps a bound equal to the room", resolve: assistCap(assistCfg(60, 50), 0, 5*minute, 5*minute), want: 50 * minute},
		{name: "CapAssistTimeout caps a bound past the room", resolve: assistCap(assistCfg(60, 60), 0, 3*minute, 7*minute), want: 50 * minute},
		{name: "CapAssistTimeout gives a zero bound the whole room", resolve: assistCap(assistCfg(60, 0), 0, 3*minute, 7*minute), want: 50 * minute},
		{name: "CapAssistTimeout takes the run timeout as a zero review timeout's chair", resolve: assistCap(assistCfg(0, 120), 100*minute, 10*minute, 5*minute), want: 85 * minute},
		{name: "CapAssistTimeout gives no time when allowance and await cap spend the chair", resolve: assistCap(assistCfg(10, 60), 0, 6*minute, 4*minute), want: time.Duration(0), wantErr: assistKeys},
		{name: "CapAssistTimeout gives no time when the allowance passes the chair", resolve: assistCap(assistCfg(5, 60), 0, 6*minute, 4*minute), want: time.Duration(0), wantErr: assistKeys},

		{name: "CapParentReviewWait takes the code perch's own key", resolve: reviewWait(PerchCode, waits(240, 30, 45), 0, 3*minute, 5*minute), want: 45 * minute},
		{name: "CapParentReviewWait names the code perch's key with no room", resolve: reviewWait(PerchCode, waits(13, 0, 30), 0, 3*minute, 5*minute), want: time.Duration(0), wantErr: noRoom("loom.code.review_parent_timeout_min")},
		{name: "CapParentReviewWait keeps a wait that fits", resolve: reviewWait(PerchDiscussion, waits(240, 30, 0), 0, 3*minute, 5*minute), want: 30 * minute},
		{name: "CapParentReviewWait caps a wait past the room, keeping the margin", resolve: reviewWait(PerchDiscussion, waits(20, 30, 0), 0, 3*minute, 5*minute), want: 7 * minute},
		{name: "CapParentReviewWait takes the run timeout as a zero review timeout's chair", resolve: reviewWait(PerchDiscussion, waits(0, 60, 0), 40*minute, 5*minute, 5*minute), want: 25 * minute},
		{name: "CapParentReviewWait sends no ask with a room of exactly zero", resolve: reviewWait(PerchDiscussion, waits(13, 30, 0), 0, 3*minute, 5*minute), want: time.Duration(0), wantErr: discussionNoRoom},
		{name: "CapParentReviewWait sends no ask when the allowance passes the chair", resolve: reviewWait(PerchDiscussion, waits(5, 30, 0), 0, 6*minute, 4*minute), want: time.Duration(0), wantErr: discussionNoRoom},

		{name: "CapParentJudgeWait keeps a wait that fits, ignoring the review timeout", resolve: judgeWait(120 * minute), want: 30 * minute},
		{name: "CapParentJudgeWait caps a wait to the run timeout's room", resolve: judgeWait(30 * minute), want: 23 * minute},
		{name: "CapParentJudgeWait sends no ask with a room spent to zero", resolve: judgeWait(7 * minute), want: time.Duration(0), wantErr: []string{"loom.code.review_parent_timeout_min", "shuttle.run_timeout_min", "raise shuttle.run_timeout_min"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.resolve()
			if len(tt.wantErr) == 0 && err != nil {
				t.Fatalf("resolve() error = %v; want nil", err)
			}
			if len(tt.wantErr) > 0 && err == nil {
				t.Fatalf("resolve() error = nil; want one holding %q", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("resolve() error = %q; want it to contain %q", err.Error(), want)
				}
			}
			if tt.want != nil && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resolve() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// reasonError returns a resolver's reason as an error, and nil for an empty reason.
func reasonError(reason string) error {
	if reason == "" {
		return nil
	}
	return errors.New(reason)
}

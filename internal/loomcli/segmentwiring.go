// segmentwiring.go wires the review segments of a run: their perches, budgets, assistant bounds and settings.

package loomcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// loomPerches maps each loom Bouncer row's name to the review perch it belongs to.
var loomPerches = map[string]loomengine.Perch{
	loomshed.NameDiscussionBouncer: loomengine.PerchDiscussion,
	loomshed.NamePlanBouncer:       loomengine.PerchPlan,
	loomshed.NameCodeBouncer:       loomengine.PerchCode,
}

// loomSegmentPerches maps each loom review segment's name to its review perch.
// A new loom perch also needs a row in loomPerches, which keys the circling lookup by Bouncer row.
var loomSegmentPerches = map[string]loomengine.Perch{
	"Discussion-Review": loomengine.PerchDiscussion,
	planReviewSegment:   loomengine.PerchPlan,
	codeReviewSegment:   loomengine.PerchCode,
}

// loomSegmentBudgets maps each loom review segment to its perch's resolved soft bounce cap.
func loomSegmentBudgets(cfg loomengine.Config) map[string]int {
	budgets := make(map[string]int, len(loomSegmentPerches))
	for segment, perch := range loomSegmentPerches {
		budgets[segment] = cfg.Caps(perch).Soft
	}

	return budgets
}

// assistBound is the capped run bound of one review segment's assistant reviewer, with the reason it must not start.
// The reason is empty when the assistant may start.
type assistBound struct {
	timeout    time.Duration
	skipReason string
}

// segmentAssistBounds returns each review segment's assistant bound.
// The bound is capped so the assistant ends before that segment's chair does.
func segmentAssistBounds(location *lymcwd.Location, geom burlerengine.Geometry, cfg loomengine.Config, runTimeout, startAllowance time.Duration) map[loomengine.Perch]assistBound {
	bounds := make(map[loomengine.Perch]assistBound, len(loomSegmentPerches))
	for _, perch := range loomSegmentPerches {
		timeout, skipReason := loomengine.CapAssistTimeout(cfg, runTimeout, startAllowance, chairAwaitCap(location, geom, perch))
		bounds[perch] = assistBound{timeout: timeout, skipReason: skipReason}
	}
	return bounds
}

// chairAwaitCap returns the keep-warm await cap of perch's review chair.
// A chair name that cannot be formed leaves the default await cap.
func chairAwaitCap(location *lymcwd.Location, geom burlerengine.Geometry, perch loomengine.Perch) time.Duration {
	chair, err := agentname.Format(geom.Shortname, geom.Slug, burlerengine.ReviewChairRole(string(perch)))
	if err != nil {
		return shuttleengine.DefaultAwaitCap
	}
	return shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), chair).Cap
}

// loomSegmentSettings builds one shedrecipe.SegmentSettings per loom review segment.
// Models and their keys come from review, and the Bouncer pair comes from judge.
// The budget and hard cap, with their keys, come from cfg.Caps.
// The assistant's lists come from review too, and each segment's assistant takes its perch's entry of assistBounds.
// Each segment takes its perch's seat of parentSeats; a segment whose perch has none asks the parent nothing.
func loomSegmentSettings(cfg loomengine.Config, review loomengine.ReviewSettings, judge loomengine.JudgeSettings, assistBounds map[loomengine.Perch]assistBound, parentSeats map[loomengine.Perch]*shedadapters.ParentReviewSeat) map[string]shedrecipe.SegmentSettings {
	assists := map[loomengine.Perch]loomengine.AssistModels{
		loomengine.PerchDiscussion: review.DiscussionAssist,
		loomengine.PerchPlan:       review.PlanAssist,
		loomengine.PerchCode:       review.CodeAssist,
	}
	models := map[loomengine.Perch]burlerengine.RoundModels{
		loomengine.PerchDiscussion: review.Discussion,
		loomengine.PerchPlan:       review.Plan,
		loomengine.PerchCode:       review.Code,
	}
	keys := map[loomengine.Perch]loomengine.SegmentKeys{
		loomengine.PerchDiscussion: review.DiscussionKeys,
		loomengine.PerchPlan:       review.PlanKeys,
		loomengine.PerchCode:       review.CodeKeys,
	}
	bouncers := map[loomengine.Perch]loomengine.BouncerModels{
		loomengine.PerchDiscussion: judge.Discussion,
		loomengine.PerchPlan:       judge.Plan,
		loomengine.PerchCode:       judge.Code,
	}
	settings := make(map[string]shedrecipe.SegmentSettings, len(loomSegmentPerches))
	for segment, perch := range loomSegmentPerches {
		caps := cfg.Caps(perch)
		settings[segment] = shedrecipe.SegmentSettings{
			Models:            models[perch],
			ReviewKey:         keys[perch].Review,
			FixKey:            keys[perch].Fix,
			Bouncer:           shedadapters.BouncerModels(bouncers[perch]),
			MaxBounces:        caps.Soft,
			MaxBouncesKey:     loomengine.FullKeyName(caps.SoftKey),
			HardMaxBounces:    caps.Hard,
			HardMaxBouncesKey: loomengine.FullKeyName(caps.HardKey),
			AmendMaxBounces:   cfg.Review.AmendMaxBounces,
			ConfigFile:        segmentConfigFile(perch),
			Assist: shedadapters.AssistSettings{
				Models:     assists[perch].Models,
				Fans:       []string(assists[perch].Fans),
				ModelKey:   assists[perch].ModelKey,
				FanKey:     assists[perch].FanKey,
				Timeout:    assistBounds[perch].timeout,
				SkipReason: assistBounds[perch].skipReason,
			},
			Parent: parentSeats[perch],
		}
	}
	return settings
}

// segmentConfigFile returns the config file that holds perch's keys:
// arras.yaml for the plan perch, motif.yaml for the discussion perch and loom.yaml for the others.
func segmentConfigFile(perch loomengine.Perch) string {
	switch perch {
	case loomengine.PerchPlan:
		return loomengine.ArrasModule + ".yaml"
	case loomengine.PerchDiscussion:
		return loomengine.MotifModule + ".yaml"
	}
	return "loom.yaml"
}

// runnotices.go words the commit subjects and operator notices a loom run builds from its slug and a few facts.

package loomcore

import (
	"fmt"
	"strings"
)

// RunCommit names a commit loom makes of a run's records.
type RunCommit int

const (
	// RunCommitDiscussion commits the discussion artifacts.
	RunCommitDiscussion RunCommit = iota
	// RunCommitDescription commits the change description.
	RunCommitDescription
	// RunCommitCarryOver commits a review segment's carried-over findings.
	RunCommitCarryOver
	// RunCommitWebster commits webster's run record.
	RunCommitWebster
	// RunCommitPlan commits the plan artifacts, whether the plan is whole or split.
	RunCommitPlan
	// RunCommitParts commits the parts artifacts.
	RunCommitParts
	// RunCommitStatus commits the run's status checkpoint.
	RunCommitStatus
	// RunCommitPullRequestRecord commits the run's pull request record.
	RunCommitPullRequestRecord
	// RunCommitAlignEntries commits the entries a plan re-align records.
	RunCommitAlignEntries
)

// runCommitNouns holds what each RunCommit commits, in the order of the constants.
var runCommitNouns = [...]string{
	RunCommitDiscussion:        "discussion artifacts",
	RunCommitDescription:       "change description",
	RunCommitCarryOver:         "review carry-over",
	RunCommitWebster:           "webster run record",
	RunCommitPlan:              "plan artifacts",
	RunCommitParts:             "parts artifacts",
	RunCommitStatus:            "status checkpoint",
	RunCommitPullRequestRecord: "pull request record",
	RunCommitAlignEntries:      "re-align entries",
}

// RunCommitSubject returns the subject of kind's commit for the run slug.
func RunCommitSubject(kind RunCommit, slug string) string {
	return "loom: " + runCommitNouns[kind] + " for " + slug
}

// DropLandedPullRequestSubject returns the subject of the commit that drops a landed pull request.
// The commit removes it from the landing record of slug.
func DropLandedPullRequestSubject(slug string) string {
	return fmt.Sprintf("loom: drop the landed pull request from the landing record of %s", slug)
}

// BeamYamlWithoutForkedAccountsSubject returns the subject of the commit of a new beam's beam.yaml.
// The file is committed without the accounts it forked with.
// It names the file's state and no removal, since the commit may follow a call that removed nothing.
func BeamYamlWithoutForkedAccountsSubject(slug string) string {
	return fmt.Sprintf("loom: commit the beam.yaml of the new beam %s without the accounts it forked with", slug)
}

// ParentNoticeLine returns line prefixed with the run slug, since the orch reads the notices of every run of the hub.
func ParentNoticeLine(slug, line string) string {
	return fmt.Sprintf("loom %s: %s", slug, line)
}

// SketchRefusedNotice returns the line that tells the parent the finished run's entry slug stays a draft task.
// refusal is the board's refusal text; the line gives the ways forward.
func SketchRefusedNotice(slug, refusal string) string {
	return fmt.Sprintf("loom %s: the finished run's entry stays a draft task with its decision record stored: %s; way forward: correct what the refusal names, then make the entry a Sketch with `lym board upsert '{\"slug\":\"%s\",\"kind\":\"note\",\"labels\":[\"sketch\"],\"status\":null,\"depends_on\":[],\"isolated\":false,\"recipe\":\"\",\"profile\":\"\",\"run_settings\":null}'`, listing after `sketch` in `labels` the entry's labels that are not type labels, or give the task recipe raddle with `lym board upsert '{\"slug\":\"%s\",\"recipe\":\"raddle\",\"depends_on\":[]}'` and release it with `lym board set-status '{\"slug\":\"%s\",\"status\":null}'`", slug, refusal, slug, slug, slug)
}

// BeamUpWarningLine returns the notice of the warnings the bring-up of the beam slug reported.
// It returns the empty string when there are none.
func BeamUpWarningLine(slug string, warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	return fmt.Sprintf("Beam-Up brought the beam %s up with warnings: %s", slug, strings.Join(warnings, "; "))
}

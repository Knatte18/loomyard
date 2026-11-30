// driverprompt.go renders the loom driver session's launch prompt.
// The shed driver stencil is filled with the run-id, the drive report path and the commands the driver runs.
// It also takes the parent and edit directives.

package loomengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// driverStencilName is the registered name of the shed driver stencil.
const driverStencilName = "shed-template-driver"

// driverGuideStencilName is the registered name of the repair guide stencil the driver's one-shot fork reads.
const driverGuideStencilName = "shed-template-driver-guide"

// driverGuideMarker is the driver stencil's marker for the deployed path of the repair guide.
const driverGuideMarker = "guide_path"

// driverNotifyStencilName and driverNotifyWatchedStencilName are the registered names of the parent-notification rules.
// RenderDriverPrompt fills the driver stencil's parent_notify marker with the watched rule when a batten watches the run.
// Otherwise it fills the plain rule.
const (
	driverNotifyStencilName        = "shed-template-driver-notify"
	driverNotifyWatchedStencilName = "shed-template-driver-notify-watched"
)

// driverNotifyMarker is the driver stencil's marker for the parent-notification rule.
const driverNotifyMarker = "parent_notify"

// RenderDriverPrompt composes the driver session's launch prompt from the shed driver stencil, read from stencilsDir.
// The stencil takes the run-id and the report path the session writes at every stop.
// It also takes the park, arbiter and teardown commands and the parent and edit directives.
// The edit directive is the copy of engine, the engine the driver launches on.
// The parent-notification marker takes the watched rule when watched is true, and the plain rule otherwise.
// The guide marker takes the deployed path of the repair guide stencil.
// The fork a driver spawns at a failure stop reads that copy.
// The prompt is the driver's whole procedure, so the session depends on no installed skill.
// At a done run or a busy refusal, the session's last act is the teardown command, after its stop report.
// That command ends the session's own strand.
// At every other stop it parks, leaving the session open for `lym loom start` to resume by typing one line.
// The park and teardown commands reach the driver through this prompt alone.
// They are markers that the recipe-blind stencil body never names.
// On a done child, the batten waits for the driver strand to end before it returns Done.
// The teardown command is what ends that strand.
// It returns the read or fill error when the stencil or the directive cannot be rendered.
func RenderDriverPrompt(stencilsDir, parentName, runID, reportPath string, watched bool, engine string) (string, error) {
	directive, err := parentdirective.Directive(stencilsDir, parentName, false)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	notifyStencilName := driverNotifyStencilName
	if watched {
		notifyStencilName = driverNotifyWatchedStencilName
	}
	notifyTemplate, err := stencilstore.Read(stencilsDir, notifyStencilName)
	if err != nil {
		return "", fmt.Errorf("loom: driver prompt: %w", err)
	}
	notify := strings.TrimRight(stencil.StripLeadingComment(string(notifyTemplate)), "\r\n")
	template, err := stencilstore.Read(stencilsDir, driverStencilName)
	if err != nil {
		return "", fmt.Errorf("loom: driver prompt: %w", err)
	}
	filled, err := stencil.Fill(template, map[string]string{
		"run_id":                   runID,
		"report_path":              reportPath,
		"park_command":             driverParkCommand(reportPath),
		"arbiter_command":          driverArbiterCommand(runID),
		"teardown_command":         driverTeardownCommand,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
		driverNotifyMarker:         notify,
		driverGuideMarker:          stencilstore.Path(stencilsDir, driverGuideStencilName),
	})
	if err != nil {
		return "", fmt.Errorf("loom: driver prompt: fill stencil %q: %w", driverStencilName, err)
	}
	return string(filled), nil
}

// driverRecordsCommand is the command that commits the run records; the park and teardown commands both start with it.
const driverRecordsCommand = "lym loom commit-records"

// driverParkCommand is the command a parking driver runs after its stop report:
// it commits the run records and writes the park marker holding reportPath.
// Go writes the marker rather than the agent.
// A driver that skipped writing it left `lym loom start` refusing to resume.
// The prompt names it so the driver stencil can stay recipe-blind.
func driverParkCommand(reportPath string) string {
	return fmt.Sprintf("%s --park %q", driverRecordsCommand, reportPath)
}

// driverArbiterCommand is the command a driver runs at a stop it cannot settle:
// it spawns the run's arbiter, or returns the verdict of one that already judged the stop.
// The envelope and report paths are angle-bracket placeholders that the driver fills from the stop it holds.
func driverArbiterCommand(runID string) string {
	return fmt.Sprintf("lym loom arbiter %s --envelope <envelope_path> --report <report_path>", runID)
}

// driverTeardownCommand is the end-of-session command a loom-launched driver runs after its stop report.
// It commits the run records first, then removes the driver's own strand.
// The two are joined with `;` rather than `&&` so the strand removal runs even when the commit fails:
// a driver that stayed open on a failed commit would leave its strand alive for a run that has finished.
// It is built from the strand's own name, so the two cannot drift.
const driverTeardownCommand = driverRecordsCommand + "; lym reed remove --name " + LoomDriverStrandName + " --detach"
